import { readdirSync, statSync, type Stats } from "node:fs";
import { DatabaseSync, type StatementSync } from "node:sqlite";

import { errorMessage } from "../util.js";
import type { OwnDir } from "./own.js";
import { foldRun, isRunLine, ledgerPath, parseLedgerLine, providerOf, runDetail as detailOf, runSessions, runSteps, scrub, secs, type LedgerLine } from "./runs.js";
import { readDiff } from "./diff.js";
import { onRepo, putRunRepos, reposOfRun } from "./run-repos.js";
import { SCHEMA } from "./schema.js";
import { putSideSpend, sideTotal, withSideDays, withSideGroups } from "./side-spend.js";
import { cleanRecord, readLocated, recordName, runIdOfTrailFile, scanFile, scanLines, searchText, trailPath, trailsDir, trailState } from "./trail.js";
import type {
  DiffView,
  OverviewDay,
  RunDetail,
  RunRow,
  RunsPage,
  RunsQuery,
  SearchHit,
  SearchPage,
  SearchQuery,
  StatsBy,
  StatsRow,
  TrailPage,
  TrailQuery,
  TrailRecord,
  TrailState,
} from "./types.js";

/**
 * The derived index (`index.sqlite`), built from the ledger and trails (the only source of truth): incremental by byte
 * offset, rebuildable any time. Every full-text query is bound as one quoted phrase.
 */

/** Raise it when the schema or the fold changes: an index of another version is rebuilt. */
export const INDEX_VERSION = 12;
const DB_FILE = "index.sqlite";

export class BadQuery extends Error {}

const PAGE_DEFAULT = 50;
const PAGE_MAX = 200;
export const QUERY_CHARS = 200;
const SNIPPET_CHARS = 200;
/** Short because the server is one thread: 1.5 million records take ~20 s to read. */
const SYNC_BUDGET_MS = 250;

interface IndexOptions {
  stateDir: string;
  dir: OwnDir;
  now?: () => number;
  retentionDays?: () => number | null;
  minSyncMs?: number;
}

type Row = Record<string, string | number | bigint | Uint8Array | null>;
type Param = string | number | null | Record<string, number>;

/** Quotes doubled, so punctuation is never syntax. */
export function phrase(text: string): string {
  const clean = text.replace(/[\x00-\x08\x0b-\x1f\x7f]/g, " ").trim().slice(0, QUERY_CHARS);
  if (clean.length === 0) throw new BadQuery("q is empty");
  return `"${clean.replace(/"/g, '""')}" *`;
}

const clampLimit = (limit: number | undefined): number => {
  if (limit === undefined) return PAGE_DEFAULT;
  if (!Number.isInteger(limit) || limit < 1) throw new BadQuery("limit must be a positive integer");
  return Math.min(limit, PAGE_MAX);
};

const encodeCursor = (parts: unknown[]): string => Buffer.from(JSON.stringify(parts)).toString("base64url");
function decodeCursor(cursor: string, arity: number): unknown[] {
  try {
    const parsed: unknown = JSON.parse(Buffer.from(cursor, "base64url").toString("utf8"));
    if (Array.isArray(parsed) && parsed.length === arity) return parsed;
  } catch {
  }
  throw new BadQuery("not a cursor");
}

const isCorruption = (error: unknown): boolean => /malformed|corrupt|not a database|disk image|file is encrypted/i.test(errorMessage(error));

const SORT_EXPRESSIONS: Record<string, () => string> = {
  started: () => "started",
  cost: () => "COALESCE(cost_usd, -1)",
  duration: () => "(CASE WHEN outcome = 'running' THEN :now - first_s ELSE dur_s END)",
};

const GROUP_COLUMNS: Record<StatsBy, string> = { model: "s.model", provider: "s.provider", role: "s.agent" };
const PERIOD = `r.day >= ? AND r.day <= ? AND (? IS NULL OR ${onRepo("r.run_id")})`;

type SessionGroup = Omit<StatsRow, "median_session_s">;

interface FileRow {
  path: string;
  run_id: string | null;
  size: number;
  off: number;
  mtime_ms: number;
  ino: number;
}

export class Index {
  private readonly options: IndexOptions;
  private db!: DatabaseSync;
  private statements = new Map<string, StatementSync>();
  /** The side spend's reads (side-spend.ts). */
  private readonly read = (sql: string, ...params: Param[]): Row[] => this.all(sql, ...params);
  private lastSync = Number.NEGATIVE_INFINITY;
  private didRebuild = false;
  private behindFlag = false;
  private readonly now: () => number;
  private readonly minSyncMs: number;

  constructor(options: IndexOptions) {
    this.options = options;
    this.now = options.now ?? Date.now;
    this.minSyncMs = options.minSyncMs ?? 1000;
    this.options.dir.ensure();
    try {
      this.connect();
      const version = Number((this.get("PRAGMA user_version") as { user_version: number }).user_version);
      if (version === 0) this.create();
      else if (version !== INDEX_VERSION) throw new Error(`index version ${version} is not ${INDEX_VERSION}`);
    } catch {
      this.rebuild();
    }
  }

  get rebuilt(): boolean {
    return this.didRebuild;
  }

  get path(): string {
    return this.options.dir.path(DB_FILE);
  }

  close(): void {
    try {
      this.db.close();
    } catch {
    }
  }

  private connect(): void {
    this.statements.clear();
    this.db = new DatabaseSync(this.path);
    this.db.exec("PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL;");
  }

  /** The version is written last: a crash in between leaves version 0 and half a schema, which `create` refuses. */
  private create(): void {
    this.db.exec(SCHEMA);
    this.db.exec(`PRAGMA user_version = ${INDEX_VERSION}`);
  }

  rebuild(): void {
    this.close();
    for (const name of [DB_FILE, `${DB_FILE}-wal`, `${DB_FILE}-shm`]) this.options.dir.remove(name);
    this.connect();
    this.create();
    this.didRebuild = true;
    this.lastSync = Number.NEGATIVE_INFINITY;
  }

  private guarded<T>(work: () => T): T {
    try {
      return work();
    } catch (error) {
      if (!isCorruption(error)) throw error;
      this.rebuild();
      return work();
    }
  }

  private statement(sql: string): StatementSync {
    let prepared = this.statements.get(sql);
    if (prepared === undefined) {
      prepared = this.db.prepare(sql);
      this.statements.set(sql, prepared);
    }
    return prepared;
  }

  private all(sql: string, ...params: Param[]): Row[] {
    return this.statement(sql).all(...(params as never[])) as Row[];
  }

  private get(sql: string, ...params: Param[]): Row | undefined {
    return this.statement(sql).get(...(params as never[])) as Row | undefined;
  }

  private write(sql: string, ...params: Param[]): { lastInsertRowid: number | bigint } {
    return this.statement(sql).run(...(params as never[]));
  }

  private transaction(work: () => void): void {
    this.db.exec("BEGIN");
    try {
      work();
      this.db.exec("COMMIT");
    } catch (error) {
      this.db.exec("ROLLBACK");
      throw error;
    }
  }

  /** Measured from the end of a sync, so one that used its whole budget is not followed at once by another. */
  sync(force = false): void {
    if (!force && this.now() - this.lastSync < this.minSyncMs) return;
    try {
      this.guarded(() => {
        const known = new Map((this.all("SELECT path, run_id, size, off, mtime_ms, ino FROM files") as unknown as FileRow[]).map((row) => [row.path, row]));
        this.syncLedger(known);
        this.syncTrails(known);
      });
    } finally {
      this.lastSync = this.now();
    }
  }

  get catchingUp(): boolean {
    return this.behindFlag;
  }

  private putFile(path: string, runId: string | null, st: Stats, off: number): void {
    this.write(
      "INSERT INTO files (path, run_id, size, off, mtime_ms, ino) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (path) DO UPDATE SET size = excluded.size, off = excluded.off, mtime_ms = excluded.mtime_ms, ino = excluded.ino",
      path,
      runId,
      st.size,
      off,
      Math.floor(st.mtimeMs),
      Number(st.ino),
    );
  }

  private resumeAt(known: FileRow | undefined, st: Stats, reset: () => void): number | null {
    let seen = known;
    if (seen && (Number(st.ino) !== seen.ino || st.size < seen.off)) {
      reset();
      seen = undefined;
    }
    if (seen && st.size === seen.size && Math.floor(st.mtimeMs) === seen.mtime_ms) return null;
    return seen?.off ?? 0;
  }

  private clearLedger(path: string): void {
    this.transaction(() => {
      for (const table of ["events", "runs", "run_repos", "run_sessions", "run_steps", "side_spend"]) this.write(`DELETE FROM ${table}`);
      this.write("DELETE FROM files WHERE path = ?", path);
    });
  }

  private syncLedger(known: Map<string, FileRow>): void {
    const file = ledgerPath(this.options.stateDir);
    let st: Stats;
    try {
      st = statSync(file);
    } catch (error) {
      // Anything but ENOENT is a bad moment, not a reason to forget what was read.
      if ((error as NodeJS.ErrnoException).code === "ENOENT" && known.has(file)) this.clearLedger(file);
      return;
    }
    const from = this.resumeAt(known.get(file), st, () => this.clearLedger(file));
    if (from === null) return;
    const touched = new Set<string>();
    this.transaction(() => {
      // a line that is no run's stage (NO_RUN_STAGES) is in no row or detail: the explorer's and the interpreter's spend only
      const next = scanLines(file, from, parseLedgerLine, ({ value, off }) => {
        if (putSideSpend((sql, ...params) => this.write(sql, ...params), value, off) || !isRunLine(value)) return;
        this.write("INSERT OR IGNORE INTO events (run_id, off, ts, json) VALUES (?, ?, ?, ?)", value.run_id, off, value.ts, JSON.stringify(value));
        touched.add(value.run_id);
      });
      for (const runId of touched) this.refold(runId);
      this.putFile(file, null, st, next);
    });
  }

  private eventsOf(runId: string): LedgerLine[] {
    return this.all("SELECT json FROM events WHERE run_id = ? ORDER BY ts, off", runId).map((row) => JSON.parse(String(row.json)) as LedgerLine);
  }

  private refold(runId: string): void {
    const events = this.eventsOf(runId);
    const row = foldRun(events, Math.floor(this.now() / 1000));
    const search = [row.run_id, ...reposOfRun(row), ...(row.project ? [row.project] : []), row.thread, row.title ?? "", row.reason ?? "", row.trigger ?? "", row.outcome, row.models.join(" ")].join(" ").toLowerCase();
    this.write(
      `INSERT INTO runs (run_id, started, day, source, thread, repo, kind, outcome, first_s, dur_s, cost_usd, block_class, retried, tokens_in, tokens_out,
         diff_files, diff_added, diff_removed, diff_stored, search, json)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT (run_id) DO UPDATE SET started = excluded.started, day = excluded.day, source = excluded.source, thread = excluded.thread, repo = excluded.repo, kind = excluded.kind,
         outcome = excluded.outcome, first_s = excluded.first_s, dur_s = excluded.dur_s, cost_usd = excluded.cost_usd, block_class = excluded.block_class,
         tokens_in = excluded.tokens_in, tokens_out = excluded.tokens_out, diff_files = excluded.diff_files, diff_added = excluded.diff_added,
         diff_removed = excluded.diff_removed, diff_stored = excluded.diff_stored, search = excluded.search, json = excluded.json`,
      row.run_id,
      row.started,
      row.day,
      row.source,
      row.thread,
      row.repo,
      row.kind,
      row.outcome,
      secs((events[0] as LedgerLine).ts),
      row.duration_s,
      row.cost_usd,
      row.block_class,
      row.tokens?.input ?? null,
      row.tokens?.output ?? null,
      row.diff?.files ?? null,
      row.diff?.added ?? null,
      row.diff?.removed ?? null,
      row.diff === null ? null : row.diff.stored ? 1 : 0,
      search,
      JSON.stringify(row),
    );
    putRunRepos((sql, ...params) => this.write(sql, ...params), row);
    this.write("DELETE FROM run_sessions WHERE run_id = ?", runId);
    for (const session of runSessions(events)) {
      const tokens = session.tokens;
      this.write(
        `INSERT INTO run_sessions (run_id, session, agent, parent, model, provider, variant, started_at, ended_at, cost_usd, tokens_in, tokens_out,
           tokens_reasoning, tokens_cache_read, tokens_cache_write, unpriced) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        runId,
        session.id,
        session.agent,
        session.parent,
        session.model,
        providerOf(session.model),
        session.variant,
        session.started_at,
        session.ended_at,
        session.cost_usd ?? 0,
        tokens?.input ?? 0,
        tokens?.output ?? 0,
        tokens?.reasoning ?? 0,
        tokens?.cache_read ?? 0,
        tokens?.cache_write ?? 0,
        session.unpriced ? 1 : 0,
      );
    }
    this.write("DELETE FROM run_steps WHERE run_id = ?", runId);
    for (const step of runSteps(events)) {
      this.write("INSERT INTO run_steps (run_id, step, started, ended, ms, outcome) VALUES (?, ?, ?, ?, ?, ?)", runId, step.step, step.started, step.ended, step.ms, step.outcome);
    }
    this.write(
      `UPDATE runs SET retried = CASE WHEN outcome = 'blocked' AND EXISTS
         (SELECT 1 FROM runs later WHERE later.source = runs.source AND later.thread = runs.thread AND later.started > runs.started) THEN 1 ELSE 0 END
       WHERE source = ? AND thread = ?`,
      row.source,
      row.thread,
    );
  }

  private dropTrail(runId: string, path: string): void {
    this.transaction(() => {
      this.write("INSERT INTO trail_fts (trail_fts, rowid, text) SELECT 'delete', id, text FROM trail WHERE run_id = ?", runId);
      this.write("DELETE FROM trail WHERE run_id = ?", runId);
      this.write("DELETE FROM files WHERE path = ?", path);
    });
  }

  private syncTrails(known: Map<string, FileRow>): void {
    let names: string[];
    try {
      names = readdirSync(trailsDir(this.options.stateDir));
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") return; // unreadable for now: keep the index as it is
      names = [];
    }
    // Run ids start with their UTC time: the newest trails come first, so a catch-up shows recent runs before old ones.
    const present = new Map<string, string>();
    for (const name of names.sort().reverse()) {
      const id = runIdOfTrailFile(name);
      if (id !== null) present.set(id, trailPath(this.options.stateDir, id) as string);
    }
    for (const row of known.values()) {
      if (row.run_id !== null && !present.has(row.run_id)) this.dropTrail(row.run_id, row.path);
    }

    const deadline = this.now() + SYNC_BUDGET_MS;
    this.behindFlag = false;
    for (const [runId, path] of present) {
      let st: Stats;
      try {
        st = statSync(path);
      } catch {
        continue; // pruned between the listing and now: the next sync drops it
      }
      const from = this.resumeAt(known.get(path), st, () => this.dropTrail(runId, path));
      if (from === null) continue;
      // The budget is checked only before real work, so a slice always reads at least one file.
      if (this.now() > deadline) {
        this.behindFlag = true;
        return;
      }
      this.transaction(() => {
        const next = scanFile(path, from, ({ value, off, len }) => {
          const text = searchText(value);
          const { lastInsertRowid } = this.write(
            "INSERT INTO trail (run_id, n, ts, session, kind, name, off, len, text) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
            runId,
            value.n,
            value.ts,
            value.session,
            value.kind,
            recordName(value),
            off,
            len,
            text,
          );
          this.write("INSERT INTO trail_fts (rowid, text) VALUES (?, ?)", Number(lastInsertRowid), text);
        });
        this.putFile(path, runId, st, next);
      });
    }
  }

  private toRow(row: Row): RunRow {
    const run = JSON.parse(String(row.json)) as RunRow;
    run.retried = Number(row.retried) === 1;
    if (run.outcome === "running") run.duration_s = Math.max(0, Math.floor(this.now() / 1000) - Number(row.first_s));
    return run;
  }

  runs(query: RunsQuery = {}): RunsPage {
    this.sync();
    return this.guarded(() => {
      const limit = clampLimit(query.limit);
      const where: string[] = [];
      const params: Param[] = [];
      const add = (clause: string, value: string | number): void => {
        where.push(clause);
        params.push(value);
      };
      if (query.repo) add(onRepo("run_id"), query.repo);
      if (query.project) add("json_extract(json, '$.project') = ? COLLATE NOCASE", query.project);
      if (query.thread) add("thread = ?", query.thread);
      if (query.outcome) add("outcome = ?", query.outcome);
      if (query.kind) add("kind = ?", query.kind);
      if (query.from) add("started >= ?", query.from);
      if (query.to) add("started < ?", query.to);
      if (query.q) add("instr(search, ?) > 0", query.q.trim().slice(0, QUERY_CHARS).toLowerCase());

      const sort = query.sort ?? "-started";
      const descending = sort.startsWith("-");
      const key = sort.replace(/^-/, "");
      const expression = Object.hasOwn(SORT_EXPRESSIONS, key) ? (SORT_EXPRESSIONS[key] as () => string)() : undefined;
      if (expression === undefined) throw new BadQuery("sort must be started, cost or duration, with an optional - prefix");
      const named: Param[] = expression.includes(":now") ? [{ now: Math.floor(this.now() / 1000) }] : [];
      if (query.cursor) {
        const [cursorSort, value, runId] = decodeCursor(query.cursor, 3);
        if (cursorSort !== sort || (typeof value !== "number" && typeof value !== "string") || typeof runId !== "string") throw new BadQuery("not a cursor of this sort");
        where.push(`(${expression}, run_id) ${descending ? "<" : ">"} (?, ?)`);
        params.push(value, runId);
      }
      const direction = descending ? "DESC" : "ASC";
      const rows = this.all(
        `SELECT run_id, json, first_s, retried, ${expression} AS sort_value FROM runs ${where.length ? `WHERE ${where.join(" AND ")}` : ""}
         ORDER BY sort_value ${direction}, run_id ${direction} LIMIT ?`,
        ...named,
        ...params,
        limit + 1,
      );
      const page = rows.slice(0, limit);
      const last = page[page.length - 1];
      return {
        runs: page.map((row) => this.toRow(row)),
        next: rows.length > limit && last ? encodeCursor([sort, last.sort_value as number | string, String(last.run_id)]) : null,
      };
    });
  }

  detail(runId: string): RunDetail | null {
    this.sync();
    return this.guarded(() => {
      const row = this.get("SELECT started, retried FROM runs WHERE run_id = ?", runId);
      if (!row) return null;
      const detail = detailOf(this.eventsOf(runId), this.trailOf(runId, String(row.started)), Math.floor(this.now() / 1000));
      detail.run.retried = Number(row.retried) === 1;
      return detail;
    });
  }

  diff(runId: string): DiffView | null {
    this.sync();
    return this.guarded(() => (this.get("SELECT 1 FROM runs WHERE run_id = ?", runId) ? readDiff(this.options.stateDir, runId, this.eventsOf(runId)) : null));
  }

  private trailOf(runId: string, started: string): TrailState {
    const counts = this.get("SELECT count(*) AS records, COALESCE(SUM(kind = 'truncated'), 0) AS cut FROM trail WHERE run_id = ?", runId) as { records: number; cut: number };
    return trailState({
      stateDir: this.options.stateDir,
      runId,
      started,
      retentionDays: this.options.retentionDays?.() ?? null,
      nowMs: this.now(),
      records: Number(counts.records),
      truncated: Number(counts.cut) > 0,
    });
  }

  private recordsAt(runId: string, rows: Row[]): TrailRecord[] {
    const path = trailPath(this.options.stateDir, runId);
    return path === null ? [] : readLocated(path, rows.map((r) => ({ off: Number(r.off), len: Number(r.len) }))).map(cleanRecord);
  }

  trail(runId: string, query: TrailQuery = {}): TrailPage | null {
    this.sync();
    return this.guarded(() => {
      const run = this.get("SELECT started FROM runs WHERE run_id = ?", runId);
      if (!run) return null;
      const limit = clampLimit(query.limit);
      const where = ["run_id = ?"];
      const params: Param[] = [runId];
      const add = (clause: string, value: string | number): void => {
        where.push(clause);
        params.push(value);
      };
      if (query.session) add("session = ?", query.session);
      add(query.kind ? "kind = ?" : "kind NOT IN (?, 'files')", query.kind || "tree"); // what the drawing reads: only when asked for
      if (query.cursor) {
        if (!/^[0-9]{1,12}$/.test(query.cursor)) throw new BadQuery("not a cursor");
        add("n > ?", Number(query.cursor));
      }
      if (query.q !== undefined) {
        const needle = query.q.trim().slice(0, QUERY_CHARS);
        if (needle === "") throw new BadQuery("q is empty");
        add("instr(lower(text), lower(?)) > 0", needle);
      }
      const rows = this.all(`SELECT n, off, len FROM trail WHERE ${where.join(" AND ")} ORDER BY n LIMIT ?`, ...params, limit + 1);
      const page = rows.slice(0, limit);
      const last = page[page.length - 1];
      return {
        records: this.recordsAt(runId, page),
        next: rows.length > limit && last ? String(last.n) : null,
        trail: this.trailOf(runId, String(run.started)),
      };
    });
  }

  after(runId: string, after: number): TrailRecord[] {
    this.sync();
    return this.guarded(() => this.recordsAt(runId, this.all("SELECT off, len FROM trail WHERE run_id = ? AND n > ? ORDER BY n LIMIT ?", runId, after, PAGE_MAX)));
  }

  search(query: SearchQuery): SearchPage {
    this.sync();
    return this.guarded(() => {
      const limit = clampLimit(query.limit);
      const match = phrase(query.q);
      const where = ["trail_fts MATCH ?"];
      const params: Param[] = [match];
      const add = (clause: string, ...values: Array<string | number>): void => {
        where.push(clause);
        params.push(...values);
      };
      if (query.repo) add(onRepo("t.run_id"), query.repo);
      if (query.kind) add("t.kind = ?", query.kind);
      if (query.cursor) {
        const [ts, id] = decodeCursor(query.cursor, 2);
        if (typeof ts !== "string" || typeof id !== "number") throw new BadQuery("not a cursor");
        add("(t.ts, t.id) < (?, ?)", ts, id);
      }
      const rows = this.all(
        `SELECT t.id, t.run_id, t.ts, t.session, t.kind, t.name, t.n FROM trail_fts JOIN trail t ON t.id = trail_fts.rowid
         WHERE ${where.join(" AND ")} ORDER BY t.ts DESC, t.id DESC LIMIT ?`,
        ...params,
        limit + 1,
      );
      const page = rows.slice(0, limit);
      // The snippet is the expensive part of a match: made for the page only.
      const snippets = new Map<number, string>();
      if (page.length > 0) {
        const ids = page.map((r) => Number(r.id));
        const marks = ids.map(() => "?").join(", ");
        for (const r of this.all(`SELECT rowid, snippet(trail_fts, 0, '', '', '…', 24) AS snippet FROM trail_fts WHERE trail_fts MATCH ? AND rowid IN (${marks})`, match, ...ids)) {
          snippets.set(Number(r.rowid), String(r.snippet));
        }
      }
      const last = page[page.length - 1];
      const hits: SearchHit[] = page.map((r) => ({
        run_id: String(r.run_id),
        ts: String(r.ts),
        session: String(r.session),
        kind: String(r.kind),
        name: r.name === null ? null : String(r.name),
        n: Number(r.n),
        snippet: scrub(snippets.get(Number(r.id)) ?? "").slice(0, SNIPPET_CHARS),
      }));
      return { hits, next: rows.length > limit && last ? encodeCursor([String(last.ts), Number(last.id)]) : null };
    });
  }

  overviewData(from: string, to: string): {
    days: OverviewDay[];
    durations: number[];
    models: Array<{ model: string; cost_usd: number; sessions: number }>;
    classes: Array<{ class: string; count: number }>;
    retried: number;
  } {
    this.sync();
    return this.guarded(() => {
      const days = withSideDays(this.read, this.all(
        `SELECT day, count(*) AS runs, SUM(outcome = 'delivered') AS delivered, SUM(outcome = 'blocked') AS blocked, COALESCE(SUM(cost_usd), 0) AS cost,
                COALESCE(SUM(tokens_in), 0) AS tin, COALESCE(SUM(tokens_out), 0) AS tout
         FROM runs WHERE day >= ? AND day <= ? GROUP BY day ORDER BY day`,
        from,
        to,
      ).map((r) => ({
        day: String(r.day),
        runs: Number(r.runs),
        delivered: Number(r.delivered),
        blocked: Number(r.blocked),
        cost_usd: Number(r.cost),
        input_tokens: Number(r.tin),
        output_tokens: Number(r.tout),
      })), from, to);
      const durations = this.all("SELECT dur_s AS d FROM runs WHERE day >= ? AND day <= ? AND outcome != 'running' ORDER BY d", from, to).map((r) => Number(r.d));
      // the statistics' query, so the overview's cost by model and the Statistics page agree
      const models = this.sessionGroups("model", from, to, null).map((group) => ({ model: group.key, cost_usd: group.cost_usd, sessions: group.sessions }));
      const classes = this.all(
        "SELECT block_class AS c, count(*) AS n FROM runs WHERE day >= ? AND day <= ? AND outcome = 'blocked' AND block_class IS NOT NULL GROUP BY block_class ORDER BY n DESC, c",
        from,
        to,
      ).map((r) => ({ class: String(r.c), count: Number(r.n) }));
      const retried = Number((this.get("SELECT count(*) AS n FROM runs WHERE day >= ? AND day <= ? AND retried = 1", from, to) as { n: number }).n);
      return { days, durations, models, classes, retried };
    });
  }

  private sessionGroups(by: StatsBy, from: string, to: string, repo: string | null): SessionGroup[] {
    if (!Object.hasOwn(GROUP_COLUMNS, by)) throw new BadQuery("by must be model, provider or role");
    const groups = this.all(
      `SELECT COALESCE(${GROUP_COLUMNS[by]}, '(unknown)') AS key, count(DISTINCT s.run_id) AS runs, count(*) AS n, COALESCE(SUM(s.cost_usd), 0) AS cost,
              SUM(s.tokens_in) AS tin, SUM(s.tokens_out) AS tout, SUM(s.tokens_reasoning) AS tr, SUM(s.tokens_cache_read) AS tcr,
              SUM(s.tokens_cache_write) AS tcw, SUM(s.unpriced) AS unpriced
       FROM run_sessions s JOIN runs r ON r.run_id = s.run_id WHERE ${PERIOD} GROUP BY key ORDER BY cost DESC, key`,
      from,
      to,
      repo,
      repo,
    ).map((r) => ({
      key: String(r.key),
      runs: Number(r.runs),
      sessions: Number(r.n),
      cost_usd: Number(r.cost),
      tokens: { input: Number(r.tin), output: Number(r.tout), reasoning: Number(r.tr), cache_read: Number(r.tcr), cache_write: Number(r.tcw) },
      unpriced: Number(r.unpriced),
    }));
    return withSideGroups(this.read, groups, by, from, to, repo);
  }

  breakdown(by: StatsBy, from: string, to: string, repo: string | null): {
    groups: SessionGroup[];
    spans: Map<string, number[]>;
    total_usd: number;
    bare: { runs: number; cost_usd: number };
    steps: Array<{ step: string; ms: number; failed: boolean }>;
  } {
    this.sync();
    return this.guarded(() => {
      const groups = this.sessionGroups(by, from, to, repo);
      const spans = new Map<string, number[]>();
      for (const r of this.all(
        `SELECT COALESCE(${GROUP_COLUMNS[by]}, '(unknown)') AS key, (julianday(s.ended_at) - julianday(s.started_at)) * 86400.0 AS d
         FROM run_sessions s JOIN runs r ON r.run_id = s.run_id
         WHERE ${PERIOD} AND s.started_at IS NOT NULL AND s.ended_at IS NOT NULL ORDER BY key, d`,
        from,
        to,
        repo,
        repo,
      )) {
        if (r.d === null || Number(r.d) < 0) continue; // a time SQLite cannot read, or an end before its start
        const key = String(r.key);
        // one pass, each key's list grown in place (a copy per session was quadratic)
        const list = spans.get(key);
        if (list) list.push(Number(r.d));
        else spans.set(key, [Number(r.d)]);
      }
      const total = this.get(`SELECT COALESCE(SUM(r.cost_usd), 0) AS cost FROM runs r WHERE ${PERIOD}`, from, to, repo, repo) as { cost: number };
      const bare = this.get(
        `SELECT count(*) AS n, COALESCE(SUM(r.cost_usd), 0) AS cost FROM runs r
         WHERE ${PERIOD} AND COALESCE(r.cost_usd, 0) > 0 AND NOT EXISTS (SELECT 1 FROM run_sessions s WHERE s.run_id = r.run_id)`,
        from,
        to,
        repo,
        repo,
      ) as { n: number; cost: number };
      const steps = this.all(
        `SELECT st.step AS step, st.ms AS ms, st.outcome AS outcome FROM run_steps st JOIN runs r ON r.run_id = st.run_id
         WHERE ${PERIOD} AND st.ms IS NOT NULL ORDER BY st.step, st.ms`,
        from,
        to,
        repo,
        repo,
      ).map((r) => ({ step: String(r.step), ms: Number(r.ms), failed: r.outcome === "failed" }));
      const side = sideTotal(this.read, from, to, repo);
      return { groups, spans, total_usd: Number(total.cost) + side, bare: { runs: Number(bare.n), cost_usd: Number(bare.cost) }, steps };
    });
  }

  stats(): { version: number; runs: number; trail_records: number; rebuilt: boolean } {
    return this.guarded(() => ({
      version: INDEX_VERSION,
      runs: Number((this.get("SELECT count(*) AS n FROM runs") as { n: number }).n),
      trail_records: Number((this.get("SELECT count(*) AS n FROM trail") as { n: number }).n),
      rebuilt: this.didRebuild,
    }));
  }
}
