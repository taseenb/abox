import { appendFileSync, existsSync, mkdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import type { SessionCost } from "../budgets.js";
import { MASKED, MASK_WINDOW_CHARS, maskPreview } from "../mask.js";
import type { AgentRuntime, ContentPart, ErrorInfo, Message, ToolCall } from "../contracts.js";
import { errorText, readPages, type ReadPage } from "../harness/neutral.js";
import { SHARED_DIR_MODE, SHARED_FILE_MODE, atomicWrite, share } from "../shared.js";
import { errorMessage, nowIso, redact, SAFE_NAME } from "../util.js";
import type { TreeFiles } from "../workspace-proto.js";
import { fileOfCall, type TrailTree } from "./trail-file.js";
import { filesRecords, readBack, seenOf, type FilesSeen } from "./trail-files.js";

/** The per-run trail `trails/<run_id>.jsonl`: one masked JSON object per line. Evidence only, never part of a run. */

const SCHEMA_VERSION = 2;

/** At most this much per run file. After it the writer appends one `truncated` record and writes nothing more. */
export const TRAIL_RUN_MAX_BYTES = 8 * 1024 * 1024;

const TRUNCATED_RESERVE_BYTES = 512;

const SESSIONS_MAX = 32;

/** A record holds no run `source`: a synthetic part's own `source` (memory, other) is a record field. */
export interface TrailRun {
  run_id: string;
  thread: string;
  repo: string;
}

/** What `pump` writes for: `tree`, where the run works, so that a tool call can name its file. */
export type TrailedRun = TrailRun & { tree?: TrailTree };

/** `updated`: the session's `time.updated` (ms), when known; a session that has not moved since its last read is not read. */
export type TrailSession = Pick<SessionCost, "id" | "agent" | "parent" | "model"> & {
  title?: string | null;
  updated?: number | null;
};

interface TrailOptions {
  dir: string;
  /** The exact secret values to mask (read at each write, so a rotated key is covered). */
  secrets: () => readonly string[];
  log: (event: Record<string, unknown>) => void;
  maxBytes?: number;
  now?: () => string;
}

type Obj = Record<string, unknown>;

const obj = (value: unknown): Obj => (value && typeof value === "object" && !Array.isArray(value) ? (value as Obj) : {});
const str = (value: unknown): string | null => (typeof value === "string" ? value : null);
const num = (value: unknown): number | null => (typeof value === "number" && Number.isFinite(value) ? value : null);
const isoOf = (ms: number | null, fallback?: string): string => (ms === null ? (fallback ?? nowIso()) : new Date(ms).toISOString());
const span = (from: number | null, to: number | null): number | null => (from !== null && to !== null ? Math.max(0, to - from) : null);
const compact = (value: unknown): string => JSON.stringify(value) ?? "";

interface ReadMark {
  updated: number | null;
  from: string | undefined;
}

interface RunTrail {
  run: TrailRun;
  file: string;
  seen: Set<string>;
  marks: Map<string, ReadMark>;
  known: Map<string, TrailSession>;
  n: number;
  bytes: number;
  truncated: boolean;
  torn: boolean;
  shared: boolean;
  files: FilesSeen;
}

/** What agentd itself saw is of no session. */
const NOBODY: TrailSession = { id: "", agent: null, parent: null, model: null };

function inputText(name: string, input: unknown): string {
  if (typeof input === "string") return input; // a `streaming` call holds its input as text
  const fields = obj(input);
  if (name === "shell" || name === "bash") return str(fields.command) ?? compact(input);
  if (name === "read") return str(fields.path) ?? str(fields.filePath) ?? compact(input);
  if (name === "subagent") {
    const agent = str(fields.agent);
    const description = str(fields.description);
    if (agent !== null && description !== null) return `${agent}: ${description}`;
  }
  return readable(input);
}

// The input of a tool nobody has captured: one `key: value` line per field, strings as they are (as compact JSON a line
// break or a `"password"` behind a backslash would hide from the masking rules).
function readable(input: unknown): string {
  if (!input || typeof input !== "object" || Array.isArray(input)) return compact(input);
  return Object.entries(input as Obj)
    .map(([key, value]) => `${key}: ${typeof value === "string" ? value : compact(value)}`)
    .join("\n");
}

function outputOf(content: readonly ContentPart[]): { text: string; chars: number } {
  let chars = 0;
  let kept = 0;
  const parts: string[] = [];
  const keep = (text: string): void => {
    if (kept >= MASK_WINDOW_CHARS) return;
    parts.push(text);
    kept += text.length;
  };
  for (const part of content) {
    if (part.type === "text") {
      const text = part.text ?? "";
      chars += text.length;
      keep(text);
    } else if (part.type === "file") {
      keep(`[${["file", part.name ?? part.uri ?? "?", part.mime].filter(Boolean).join(" ")}]`);
    } else {
      keep(`[${part.type ?? "content"}]`);
    }
  }
  return { text: parts.join("\n"), chars };
}

const OPEN_TRAILS_MAX = 32;

/** A session read before whose `updated` is known and has not moved since. */
function unmoved(mark: ReadMark | undefined, session: TrailSession): boolean {
  return mark !== undefined && mark.updated !== null && session.updated !== undefined && mark.updated === session.updated;
}

/** The next read's start: the page of the first message not written yet (one not settled), else the last page read. */
function nextFrom(trail: RunTrail, pages: readonly ReadPage[], from: string | undefined): string | undefined {
  const unwritten = (message: Message): boolean => typeof message.id === "string" && !trail.seen.has(message.id);
  const open = pages.find((page) => page.messages.some(unwritten));
  const at = open ?? pages.at(-1);
  return at === undefined ? from : at.from;
}

export class TrailWriter {
  private readonly options: TrailOptions;
  private readonly opened = new Map<string, RunTrail>();
  private errorCount = 0;
  private loggedRun: string | null = null;
  private readonly maxBytes: number;

  constructor(options: TrailOptions) {
    this.options = options;
    this.maxBytes = options.maxBytes ?? TRAIL_RUN_MAX_BYTES;
  }

  get dir(): string {
    return this.options.dir;
  }

  get errors(): number {
    return this.errorCount;
  }

  // Write what the sessions of `run` hold that is not on disk yet; called every tick. With `final` every session is
  // read, and a message that never settled is written (`incomplete`).
  async pump(run: TrailedRun, sessions: readonly TrailSession[], runtime: Pick<AgentRuntime, "messages">, final = false): Promise<void> {
    let trail: RunTrail;
    try {
      trail = this.open(run);
    } catch (error) {
      this.fail(run, error, null);
      return;
    }
    if (trail.truncated) return;

    if (sessions.length > SESSIONS_MAX) this.fail(run, new Error(`the run has ${sessions.length} sessions; the trail follows the first ${SESSIONS_MAX}`), null);
    let wanted = sessions.slice(0, SESSIONS_MAX);
    if (final) wanted = [...wanted, ...[...trail.known.values()].filter((known) => !wanted.some((s) => s.id === known.id))].slice(0, SESSIONS_MAX);
    else wanted = wanted.filter((session) => !unmoved(trail.marks.get(session.id), session));
    // The reads go out together; the writes then run in order, so sequence numbers and the cap stay deterministic.
    const reads = await Promise.all(
      wanted.map((session) =>
        readPages(runtime, session.id, trail.marks.get(session.id)?.from).then(
          (pages) => ({ pages }),
          (error: unknown) => ({ error }),
        ),
      ),
    );
    for (const [i, session] of wanted.entries()) {
      if (trail.truncated) return;
      const read = reads[i] as { pages: ReadPage[] } | { error: unknown };
      try {
        if ("error" in read) throw read.error;
        if (!this.writeSession(trail, session, read.pages.flatMap((page) => page.messages), final, run.tree)) continue;
        const from = nextFrom(trail, read.pages, trail.marks.get(session.id)?.from);
        trail.marks.set(session.id, { updated: session.updated ?? null, from });
      } catch (error) {
        this.fail(run, error, session.id);
      }
    }
  }

  /** Whether the run's trail still lacks the files that the repository starts with. */
  wantsTree(run: TrailRun, member: string): boolean {
    try {
      return !seenOf(this.open(run).files, member).tree;
    } catch {
      return false; // `noteFiles` says why
    }
  }

  /** What is new in the files of one of the run's repositories, as records of their own. */
  noteFiles(run: TrailRun, member: string, found: TreeFiles): void {
    try {
      const trail = this.open(run);
      if (trail.truncated) return;
      const records = filesRecords(trail.files, member, found, (path) => this.mask(path) === path);
      if (records.length > 0) this.append(trail, NOBODY, records.map((record) => ({ ts: this.clock(), ...record })));
    } catch (error) {
      this.opened.get(run.run_id)?.files.delete(member); // not written: all of it goes in the next one
      this.fail(run, error, null);
    }
  }

  /** Keep a run's delivered diff (masked) as `trails/<run_id>.diff`, whole or not at all. False when not written. */
  writeDiff(run: TrailRun, text: string): boolean {
    try {
      if (!SAFE_NAME.test(run.run_id)) throw new Error(`not a run id: ${JSON.stringify(run.run_id)}`);
      mkdirSync(this.options.dir, { recursive: true, mode: 0o700 });
      share(this.options.dir, SHARED_DIR_MODE);
      atomicWrite(join(this.options.dir, `${run.run_id}.diff`), text, { share: SHARED_FILE_MODE });
      return true;
    } catch (error) {
      this.errorCount += 1;
      this.options.log({ level: "warn", msg: "could not keep the delivered diff; the run goes on", run_id: run.run_id, repo: run.repo, thread: run.thread, error: errorMessage(error) });
      return false;
    }
  }

  private fail(run: TrailRun, error: unknown, session: string | null): void {
    this.errorCount += 1;
    if (this.loggedRun === run.run_id) return;
    this.loggedRun = run.run_id;
    this.options.log({
      level: "warn",
      msg: "could not write the trail; the run goes on",
      run_id: run.run_id,
      repo: run.repo,
      thread: run.thread,
      ...(session ? { session_id: session } : {}),
      error: errorMessage(error),
    });
  }

  private open(run: TrailRun): RunTrail {
    const known = this.opened.get(run.run_id);
    if (known) return known;
    if (!SAFE_NAME.test(run.run_id)) throw new Error(`not a run id: ${JSON.stringify(run.run_id)}`);
    mkdirSync(this.options.dir, { recursive: true, mode: 0o700 });
    share(this.options.dir, SHARED_DIR_MODE); // the web server lists the trails through the group
    const file = join(this.options.dir, `${run.run_id}.jsonl`);
    const trail: RunTrail = {
      run, file, seen: new Set(), marks: new Map(), known: new Map(), n: 0, bytes: 0, truncated: false, torn: false, shared: false, files: new Map(),
    };
    if (existsSync(file)) {
      const text = readFileSync(file, "utf8");
      trail.bytes = statSync(file).size;
      for (const line of text.split("\n")) {
        let record: Obj;
        try {
          record = obj(JSON.parse(line));
        } catch {
          continue; // the line a crash cut short, or noise: never a reason to stop
        }
        const msg = str(record.msg);
        if (record.kind !== "tool" && msg !== null) trail.seen.add(msg);
        const id = str(record.session);
        if (record.kind === "session" && id !== null) {
          trail.known.set(id, { id, agent: str(record.agent), parent: str(record.parent), model: str(record.model) });
        }
        readBack(trail.files, record);
        if (record.kind === "truncated") trail.truncated = true;
        trail.n = Math.max(trail.n, num(record.n) ?? 0);
      }
      if (text.length > 0 && !text.endsWith("\n")) {
        appendFileSync(file, "\n", { mode: 0o600 });
        trail.bytes += 1;
      }
    }
    this.opened.set(run.run_id, trail);
    while (this.opened.size > OPEN_TRAILS_MAX) this.opened.delete(this.opened.keys().next().value as string);
    return trail;
  }

  /** False when an append failed or the file reached its cap: the session's mark then stays where it was. */
  private writeSession(trail: RunTrail, session: TrailSession, all: Message[], final: boolean, tree: TrailTree | undefined): boolean {
    if (!trail.known.has(session.id)) {
      // A session's start is its earliest message: the clock is when this writer noticed it, possibly seconds later,
      // which would put "started" after its own messages.
      const first = all.reduce<number | null>((min, message) => {
        const created = message.time.created;
        return created !== null && (min === null || created < min) ? created : min;
      }, null);
      const header = { kind: "session", ts: isoOf(first, this.clock()), model: session.model, ...(session.title ? { title: this.mask(session.title) } : {}) };
      if (!this.append(trail, session, [header])) return false;
      trail.known.set(session.id, session);
    }
    for (const message of all) {
      const id = message.id;
      if (id === "" || trail.seen.has(id)) continue;
      let records: Obj[] | null;
      try {
        records = this.recordsFor(message, id, final, tree);
      } catch (error) {
        this.fail(trail.run, error, session.id);
        trail.seen.add(id);
        continue;
      }
      if (records === null) continue; // not settled yet: read again next tick
      if (records.length > 0 && !this.append(trail, session, records)) return false;
      trail.seen.add(id);
    }
    return true;
  }

  private clock(): string {
    return this.options.now?.() ?? nowIso();
  }

  private mask(text: string): string {
    return maskPreview(text, this.options.secrets());
  }

  private errorField(value: ErrorInfo | null): Obj {
    const text = errorText(value);
    return text === null ? {} : { error: this.mask(text) };
  }

  private line(trail: RunTrail, session: TrailSession, n: number, fields: Obj): string {
    const { kind, ts, agent, ...own } = fields;
    const record = {
      v: SCHEMA_VERSION,
      ts,
      run_id: trail.run.run_id,
      thread: trail.run.thread,
      repo: trail.run.repo,
      session: session.id,
      parent: session.parent,
      agent: str(agent) ?? session.agent,
      n,
      kind,
      ...own,
    };
    // Like the ledger, the whole line goes through `redact` last: no field may carry an exact secret.
    return `${redact(JSON.stringify(record), this.options.secrets(), MASKED)}\n`;
  }

  private append(trail: RunTrail, session: TrailSession, records: Obj[]): boolean {
    let n = trail.n;
    let payload = records.map((fields) => this.line(trail, session, ++n, fields)).join("");
    if (trail.bytes + Buffer.byteLength(payload) > this.maxBytes - TRUNCATED_RESERVE_BYTES) {
      n = trail.n + 1;
      payload = this.line(trail, session, n, { kind: "truncated", ts: this.clock(), reason: "run-cap" });
      trail.truncated = true;
    }
    if (trail.torn) payload = `\n${payload}`;
    try {
      appendFileSync(trail.file, payload, { mode: 0o600 });
    } catch (error) {
      trail.torn = true;
      throw error;
    }
    if (!trail.shared) {
      share(trail.file, SHARED_FILE_MODE); // read by the web server through the group
      trail.shared = true;
    }
    trail.torn = false;
    trail.bytes += Buffer.byteLength(payload);
    trail.n = n;
    return !trail.truncated;
  }

  /** The records one message turns into, or null when not settled yet. */
  private recordsFor(message: Message, msg: string, final: boolean, tree: TrailTree | undefined): Obj[] | null {
    const created = message.time.created;

    if (message.kind === "user") {
      return [{ kind: "user", ts: isoOf(created), msg, chars: message.text.length, preview: this.mask(message.text) }];
    }
    if (message.kind === "synthetic") {
      return [{ kind: "synthetic", ts: isoOf(created), msg, chars: message.text.length, source: message.source ?? "other" }];
    }
    if (message.kind === "idle") {
      return [{ kind: "idle", ts: isoOf(created), msg, outcome: message.outcome ?? null, ...this.errorField(message.error) }];
    }
    if (message.kind === "shell") {
      if (message.status === "running" && !final) return null;
      return [
        {
          kind: "shell",
          ts: isoOf(message.time.completed ?? created),
          msg,
          command_preview: this.mask(message.command ?? ""),
          output_preview: this.mask(message.output ?? ""),
        },
      ];
    }
    if (message.kind === "assistant") return this.assistantRecords(message, msg, final, tree);
    // other message kinds (agent-switched, skill, compaction, ...) are not recorded
    return [];
  }

  private assistantRecords(message: Message, msg: string, final: boolean, tree: TrailTree | undefined): Obj[] | null {
    const created = message.time.created;
    const completed = message.time.completed;
    if (completed === null && !final) return null;
    const ts = isoOf(completed ?? created);
    const usage = message.tokens;

    return [
      ...message.tools.map((part) => this.toolRecord(part, msg, ts, tree)),
      {
        kind: "assistant",
        ts,
        msg,
        ...(message.agent === null ? {} : { agent: message.agent }),
        model: message.model,
        finish: message.finish,
        duration_ms: span(created, completed),
        cost_usd: message.cost,
        tokens:
          usage === null
            ? null
            : { input: usage.input, output: usage.output, reasoning: usage.reasoning, cache_read: usage.cache_read, cache_write: usage.cache_write },
        text_chars: message.text.length,
        preview: this.mask(message.text),
        tool_calls: message.tools.length,
        ...this.errorField(message.error),
        ...(completed === null ? { incomplete: true } : {}),
      },
    ];
  }

  private toolRecord(part: ToolCall, msg: string, fallbackTs: string, tree: TrailTree | undefined): Obj {
    const output = outputOf(part.output);
    const completed = part.time.completed;
    return {
      kind: "tool",
      ts: isoOf(completed ?? part.time.ran ?? part.time.created, fallbackTs),
      msg,
      call: part.id,
      name: this.mask(part.name).slice(0, 80),
      status: part.status,
      duration_ms: span(part.time.ran ?? part.time.created, completed),
      ...this.fileFields(part, tree),
      input_preview: this.mask(inputText(part.name, part.input)),
      output_preview: this.mask(output.text),
      output_chars: output.chars,
      ...(part.status === "error" ? this.errorField(part.error) : {}),
      ...(part.child === null ? {} : { child: part.child }),
    };
  }

  /** `member` and `path`, the file the call is on. A path that holds something to mask is left out, not written with a gap. */
  private fileFields(part: ToolCall, tree: TrailTree | undefined): Obj {
    const file = tree === undefined ? null : fileOfCall(part.name, part.input, tree);
    return file === null || this.mask(file.path) !== file.path ? {} : { member: file.member, path: file.path };
  }
}
