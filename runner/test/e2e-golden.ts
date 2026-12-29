/**
 * Per-scenario goldens: for every harness a test creates, a recording keeps what agentd did that the outside world can
 * see (ledger events, GitHub writes in order, pushes to the local remote without commit ids, the final status.json),
 * with values that differ between runs normalised away. The scenarios in `FULL` keep the whole recording; every other
 * keeps its projection (`project`): the writes and pushes whole, the ledger's and status's leading keys only, so a new
 * ledger or status key re-records those few cases. Each e2e file calls goldens() once at its top and has one golden
 * file, whose text golden-text.ts describes.
 */
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { appendFileSync, existsSync, mkdirSync, readFileSync, realpathSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { after, afterEach, beforeEach } from "node:test";

import { difference, readGoldens, renderRecording, writeGoldens, type Recording } from "./golden-text.js";

export interface GoldenSource {
  dir: string;
  state: string;
  origin: string;
}

interface Pending {
  title: string;
  file: string;
  harnesses: GoldenSource[];
  recordings: Map<GoldenSource, Recording>;
  bodyDone: boolean;
  passed: boolean;
  settled: boolean;
  started: number;
  agentdStarts: number;
  ghCalls: number;
}

const GOLDEN_DIR = join(import.meta.dirname, "golden", "e2e");
const UPDATE = process.env.ABOX_GOLDEN_UPDATE === "1";
const STATS = process.env.ABOX_E2E_STATS || "";
/** A directory: each harness's GitHub API calls (writes, distinct reads), a file each, to compare two runs with `diff -r`. */
const GH_CALLS = process.env.ABOX_E2E_GH_CALLS || "";
/** A file: `PATH: TITLE` of each golden that a case compares (or records) is appended, for `tests/stale-artifacts.test.sh e2e`. */
const SEEN = process.env.ABOX_GOLDEN_SEEN || "";

const NORMALISED = new Set(["ts", "pid", "updated_at", "heartbeat", "ms", "model_ms"]);

/** The scenarios whose golden keeps the whole recording: together they span every family's shapes. */
const FULL = new Set([
  "T1: a bare /abox becomes a tested draft PR, acknowledged, idempotently",
  "B6: the PR body and the delivered comment show what the whole run cost, broken down by stage",
  "C1: /abox on the pull request starts one correction, answered on the pull request",
  "F1: a run in flight is not blocked by a rejected token: delivery waits, one log line, then it delivers",
  "RL1: at the limit the lead is steered once, obeys, and the draft PR says the review was cut short",
  "RL15: an approval that lands in the tick the lead ends its turn lifts the limit, whatever the turn length",
  "PAR1: two repositories run at once: both claimed in one tick, both delivered, two run stories",
  "SCHED2: an overlap waits, says so once, and builds from its verdict when the first run ends",
  "S1: messages during a build steer it in the order they were said, each command on its own; a stranger's never",
  "M6: the message after /abox reaches triage and the lead as a maintainer instruction",
  "SRC1: an inbox item runs on the box's repository through GitHub's repo host, its replies in the outbox; one for another repository is refused",
  "a server PID change wakes an orphaned turn exactly once and finishes",
  "APP1: in GitHub App mode a mention becomes a draft PR by the App's bot, with tokens narrowed per repository and use",
]);

/** Status keys dropped from one scenario's recording because their value varies from run to run. */
const UNSTABLE: Array<{ title: string; status: string[] }> = [
  // both runs end in their own steps, in either order: the last to end varies
  {
    title: "PAR5b: with two runs in flight, the day reaching its cap blocks both",
    status: ["last_outcome"],
  },
];

/**
 * Scenarios whose claim may be undone at once and taken again, by timing: a back-off that begins while the claim is
 * made undoes it (daemon/triage.ts, `startTriage`), so whether that pair is written is not promised. Their writes drop
 * it (`withoutUndoneClaims`).
 */
const UNDONE_CLAIMS = new Set([
  // the token comes back while the last rejected call's back-off may still be starting
  "F1: a rejected GitHub token stops discovery, shows one error and one log line, and recovers",
]);

const WORKING_LABEL = "agent:working";

let current: Pending | null = null;
const neverDisposed: string[] = [];
/** Runs in flight together (e2e-par-*) interleave by timing: keep each repository's own order. */
let byRepository = false;
/** Like `byRepository`, but groups by run; items of no run first. */
let byRun = false;

export function goldens(onEach?: () => void, options: { byRepository?: boolean; byRun?: boolean } = {}): void {
  byRepository = options.byRepository === true;
  byRun = options.byRun === true;
  beforeEach((t) => {
    if (current && !current.settled) neverDisposed.push(current.title);
    current = {
      title: t.fullName ?? t.name,
      file: goldenFile(t),
      harnesses: [],
      recordings: new Map(),
      bodyDone: false,
      passed: false,
      settled: false,
      started: Date.now(),
      agentdStarts: 0,
      ghCalls: 0,
    };
    onEach?.();
  });
  afterEach((t) => {
    if (!current) return;
    current.bodyDone = true;
    // TestContext.passed (Node 21.7+; not in this @types/node yet)
    current.passed = (t as unknown as { passed?: boolean }).passed ?? true;
    settleIfDone();
  });
  after(() => {
    if (current && !current.settled) neverDisposed.push(current.title);
    if (neverDisposed.length > 0) {
      throw new Error(`goldens: a harness was never disposed in: ${neverDisposed.join("; ")}`);
    }
  });
}

export function registerHarness(source: GoldenSource): void {
  current?.harnesses.push(source);
}

export function countAgentdStart(): void {
  if (current) current.agentdStarts += 1;
}

export function disposeHarness(source: GoldenSource, release: () => void): void {
  const pending = current;
  const tracked = !!pending && pending.harnesses.includes(source) && !pending.recordings.has(source);
  try {
    if (tracked && pending) {
      pending.recordings.set(source, record(source, pending.title));
      pending.ghCalls += lineCount(join(source.dir, "gh-calls.txt"));
      if (GH_CALLS) keepCalls(source, pending);
    }
  } finally {
    release();
  }
  if (tracked) settleIfDone();
}

function settleIfDone(): void {
  const pending = current;
  if (!pending || pending.settled || !pending.bodyDone) return;
  if (pending.harnesses.some((source) => !pending.recordings.has(source))) return;
  pending.settled = true;
  if (STATS) {
    const line = { title: pending.title, ms: Date.now() - pending.started, agentd: pending.agentdStarts, gh: pending.ghCalls };
    appendFileSync(STATS, `${JSON.stringify(line)}\n`);
  }
  if (pending.harnesses.length === 0) return;
  const full = FULL.has(pending.title);
  const actual = pending.harnesses
    .map((source) => {
      const recording = pending.recordings.get(source) as Recording;
      return renderRecording(sorted(full ? recording : project(recording)) as Recording);
    })
    .join("\n");
  const { file, title } = pending;
  const goldens = readGoldens(existsSync(file) ? readFileSync(file, "utf8") : "");
  const expected = goldens.get(title);
  if (SEEN && expected !== undefined) appendFileSync(SEEN, `${realpathSync(file)}: ${title}\n`);
  if (UPDATE) {
    if (!pending.passed) return;
    mkdirSync(GOLDEN_DIR, { recursive: true });
    writeFileSync(file, writeGoldens(goldens.set(title, actual)));
    return;
  }
  if (expected === undefined) throw new Error(`goldens: none for "${title}" in ${file}; record it with ABOX_GOLDEN_UPDATE=1`);
  if (actual !== expected) throw new Error(`goldens: "${title}" differs from ${file} (- the golden, + this run)\n${difference(expected, actual)}`);
}

/** The golden file of the test file that `t` is in: `golden/e2e/t-c.txt` of `e2e-t-c.test.ts`. */
function goldenFile(t: object): string {
  // TestContext.filePath (Node 22.6+; not in this @types/node yet)
  const { filePath } = t as { filePath: string };
  return join(GOLDEN_DIR, `${basename(filePath, ".test.ts").replace(/^e2e-/, "")}.txt`);
}

/** A file name from the full title: titles are unique, their id prefixes are not. */
export function slug(title: string): string {
  const base = title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (base.length <= 120) return base;
  const hash = createHash("sha256").update(title).digest("hex").slice(0, 8);
  return `${base.slice(0, 120).replace(/-+$/, "")}-${hash}`;
}

function record(source: GoldenSource, title: string): Recording {
  const names = new Normaliser(source.dir, byRun || byRepository);
  let ledger = readLines(join(source.state, "runs.jsonl"));
  let writes = readLines(join(source.dir, "gh-writes.jsonl"));
  if (UNDONE_CLAIMS.has(title)) writes = withoutUndoneClaims(writes);
  if (byRun) {
    const issues = commentIssues(source.dir);
    ledger = groupByRepository(ledger, (line) => runOfLine(line as { repo?: unknown; thread?: unknown }));
    writes = groupByRepository(writes, (write) => runOfWrite(write as ApiWrite, issues));
  } else if (byRepository) {
    ledger = groupByRepository(ledger, (line) => (line as { repo?: unknown }).repo);
    writes = groupByRepository(writes, (write) => repositoryOf(write as ApiWrite));
  }
  const statusFile = join(source.state, "status.json");
  const status = existsSync(statusFile) ? (JSON.parse(readFileSync(statusFile, "utf8")) as Record<string, unknown>) : null;
  for (const rule of UNSTABLE) {
    if (title === rule.title && status) for (const key of rule.status) delete status[key];
  }
  return names.value({ ledger, writes, pushes: pushes(source.origin), status }) as Recording;
}

/**
 * A recording's projection: the writes and pushes whole (what GitHub sees); each ledger line but `stage: step` with its
 * `stage`, `run_id`, `thread` and `outcome` (each run's story); the status's `state`, `error`, `queue[].thread`,
 * `runs[].{thread, phase, slot, waiting}`, `last_outcome.{outcome, thread}`, `repo_host.state`, `sources.NAME.state`.
 */
export function project(recording: Recording): Recording {
  return {
    ledger: recording.ledger
      .filter((line) => (line as { stage?: unknown } | null)?.stage !== "step")
      .map((line) => pick(line, ["stage", "run_id", "thread", "outcome"])),
    writes: recording.writes,
    pushes: recording.pushes,
    status: projectStatus(recording.status),
  };
}

function projectStatus(status: unknown): unknown {
  if (!isRecord(status)) return status;
  const out = pick(status, ["state", "error", "queue", "runs", "last_outcome", "repo_host", "sources"]) as Record<
    string,
    unknown
  >;
  const each = (key: string, keys: string[]): void => {
    if (Array.isArray(out[key])) out[key] = (out[key] as unknown[]).map((item) => pick(item, keys));
  };
  each("queue", ["thread"]);
  each("runs", ["thread", "phase", "slot", "waiting"]);
  if ("last_outcome" in out) out.last_outcome = pick(out.last_outcome, ["outcome", "thread"]);
  if ("repo_host" in out) out.repo_host = pick(out.repo_host, ["state"]);
  if (isRecord(out.sources)) {
    const sources = out.sources;
    out.sources = Object.fromEntries(Object.keys(sources).map((name) => [name, pick(sources[name], ["state"])]));
  }
  return out;
}

/** The keys of `value` among `keys`, those it has; a value that is not an object stays as it is. */
function pick(value: unknown, keys: string[]): unknown {
  if (!isRecord(value)) return value;
  return Object.fromEntries(keys.filter((key) => key in value).map((key) => [key, value[key]]));
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function groupByRepository(items: unknown[], repoOf: (item: unknown) => unknown): unknown[] {
  const key = (item: unknown): string => {
    const repo = repoOf(item);
    return typeof repo === "string" ? repo : "";
  };
  return items
    .map((item, at) => ({ item, at, repo: key(item) }))
    .sort((a, b) => (a.repo < b.repo ? -1 : a.repo > b.repo ? 1 : a.at - b.at))
    .map((entry) => entry.item);
}

function runKey(repo: unknown, kind: string, number: unknown): string | null {
  if (typeof repo !== "string") return null;
  const n = typeof number === "number" ? number : typeof number === "string" && /^\d+$/.test(number) ? Number(number) : null;
  return n === null ? repo : `${repo} ${kind} ${String(n).padStart(8, "0")}`;
}

/** A line's run as the writes name it: its repository and its thread's number (GitHub's owner/name#N). */
function runOfLine(line: { repo?: unknown; thread?: unknown }): string | null {
  return runKey(line.repo, "issue", typeof line.thread === "string" ? /#(\d+)$/.exec(line.thread)?.[1] : undefined);
}

/** A GitHub API call as gh-writes.jsonl holds it (`fakeGitHub`), or as a gh-calls.txt line reads (`callOf`). */
interface ApiWrite {
  method?: unknown;
  path?: unknown;
  body?: unknown;
}

/** `writes` without a claim undone at once: an issue's working label added, and the very next write removing it. */
export function withoutUndoneClaims(writes: unknown[]): unknown[] {
  const out: unknown[] = [];
  for (const write of writes) {
    const added = out.at(-1) as ApiWrite | undefined;
    const removed = write as ApiWrite;
    const claim = added?.method === "POST" && typeof added.path === "string" && /\/issues\/\d+\/labels$/.test(added.path) &&
      isRecord(added.body) && Array.isArray(added.body.labels) && added.body.labels.length === 1 && added.body.labels[0] === WORKING_LABEL;
    if (claim && removed?.method === "DELETE" && removed.path === `${added.path as string}/${encodeURIComponent(WORKING_LABEL)}`) {
      out.pop();
      continue;
    }
    out.push(write);
  }
  return out;
}

/** A gh-calls.txt line (`callLine`: METHOD PATH [accept=TYPE] [JSON]) as the call it names. */
function callOf(line: string): ApiWrite {
  const [method = "", path = ""] = line.split(" ");
  const at = line.indexOf(" {");
  let body: unknown = null;
  if (at >= 0) {
    try {
      body = JSON.parse(line.slice(at + 1)) as unknown;
    } catch {
      body = null;
    }
  }
  return { method, path, body };
}

/**
 * A write's run as the writes name it: its repository and the issue its path or its head branch names; a comment's
 * edit (its path names no issue), the issue `issues` (comment id → issue) says.
 */
function runOfWrite(write: ApiWrite, issues: Record<string, number> = {}): string | null {
  const repo = repositoryOf(write);
  if (repo === null) return repo;
  const head = isRecord(write.body) && typeof write.body.head === "string" ? /^agent\/issue-(\d+)/.exec(write.body.head) : null;
  if (head) return runKey(repo, "issue", head[1]);
  const edit = typeof write.path === "string" ? /^\/repos\/[^/]+\/[^/]+\/issues\/comments\/(\d+)$/.exec(write.path) : null;
  if (edit?.[1] !== undefined && issues[edit[1]] !== undefined) return runKey(repo, "issue", issues[edit[1]]);
  const path = typeof write.path === "string" ? /^\/repos\/[^/]+\/[^/]+\/issues\/(\d+)(?:\/|$)/.exec(write.path) : null;
  return path ? runKey(repo, "issue", path[1]) : repo;
}

/** The issue each conversation comment was posted on, by its id (the fake's comment-texts.json). */
function commentIssues(dir: string): Record<string, number> {
  const file = join(dir, "comment-texts.json");
  if (!existsSync(file)) return {};
  const texts = JSON.parse(readFileSync(file, "utf8")) as Record<string, { number?: unknown }>;
  return Object.fromEntries(Object.entries(texts).flatMap(([id, entry]) => (typeof entry.number === "number" ? [[id, entry.number]] : [])));
}

/** A call's repository: its path's (/repos/OWNER/NAME/…), a GraphQL query's variables'. */
function repositoryOf(write: ApiWrite): string | null {
  const path = typeof write.path === "string" ? /^\/repos\/([^/]+\/[^/?]+)/.exec(write.path) : null;
  if (path?.[1]) return path[1];
  const variables = isRecord(write.body) && isRecord(write.body.variables) ? write.body.variables : null;
  return variables && typeof variables.owner === "string" && typeof variables.name === "string" ? `${variables.owner}/${variables.name}` : null;
}

function keepCalls(source: GoldenSource, pending: Pending): void {
  const file = join(source.dir, "gh-calls.txt");
  const index = pending.harnesses.indexOf(source);
  mkdirSync(GH_CALLS, { recursive: true });
  const names = new Normaliser(source.dir, byRun || byRepository);
  const text = existsSync(file) ? readFileSync(file, "utf8") : "";
  const grouping = byRun ? "run" : byRepository ? "repository" : null;
  const out = ghCallsFile(text, grouping, (line) => names.value(line) as string);
  writeFileSync(join(GH_CALLS, `${slug(pending.title)}--${index}.txt`), out);
}

/** A call that only reads: a GET, and a GraphQL query (not a mutation); any other writes. */
export function isApiRead(line: string): boolean {
  const call = callOf(line);
  if (call.method === "GET") return true;
  const query = isRecord(call.body) ? call.body.query : undefined;
  return call.method === "POST" && call.path === "/graphql" && typeof query === "string" && /^query\b/.test(query);
}

/**
 * A harness's GitHub API calls for a comparison of two runs: `# writes`, every call that is not a read,
 * in order, grouped as the goldens group them (by repository or by run, each group's own order kept); then
 * `# reads N`, N the read calls made, followed by the distinct reads, sorted (their order and count are timing).
 * `normalise` runs on the writes in that grouped order first, so masked ids number the same way in every run.
 */
export function ghCallsFile(
  text: string,
  grouping: "repository" | "run" | null,
  normalise: (line: string) => string = (line) => line,
): string {
  const calls = text.split("\n").filter(Boolean);
  const reads: string[] = [];
  let writes: string[] = [];
  for (const call of calls) (isApiRead(call) ? reads : writes).push(call);
  const groupOf = grouping === "run" ? runOfWrite : grouping === "repository" ? repositoryOf : null;
  if (groupOf) writes = groupByRepository(writes, (call) => groupOf(callOf(String(call)))) as string[];
  const out = writes.map(normalise);
  const distinct = [...new Set(reads.map(normalise))].sort();
  return ["# writes", ...out, `# reads ${reads.length}`, ...distinct, ""].join("\n");
}

function lineCount(file: string): number {
  return existsSync(file) ? readFileSync(file, "utf8").split("\n").filter(Boolean).length : 0;
}

function readLines(file: string): unknown[] {
  if (!existsSync(file)) return [];
  return readFileSync(file, "utf8")
    .split("\n")
    .filter((line) => line.trim() !== "")
    .map((line) => JSON.parse(line) as unknown);
}

function pushes(origin: string): Array<{ ref: string; subject: string; tree: string }> {
  if (!existsSync(origin)) return [];
  const refs = execFileSync("git", ["for-each-ref", "--format=%(refname)", "refs/"], { cwd: origin, encoding: "utf8" })
    .split("\n")
    .filter(Boolean)
    .sort();
  return refs.map((ref) => {
    const [subject = "", tree = ""] = execFileSync("git", ["log", "-1", "--format=%s%x00%T", ref], {
      cwd: origin,
      encoding: "utf8",
    })
      .trimEnd()
      .split("\0");
    return { ref, subject, tree };
  });
}

/** Run ids become <run-N> in order of first appearance, so one run's events still share an id. */
class Normaliser {
  private readonly grouped: boolean;
  private readonly dirs: string[];
  private readonly runs = new Map<string, string>();
  private readonly sessions = new Map<string, string>();
  private readonly comments = new Map<string, string>();

  /**
   * `grouped`: sessions and comments are created in a timing-dependent order (two triages ending together, two runs'
   * comments): number them by appearance.
   */
  constructor(
    dir: string,
    grouped = false,
  ) {
    this.grouped = grouped;
    const real = realpathSync(dir);
    // the longest first: /private/var/... before /var/... on macOS
    this.dirs = [...new Set([real, dir])].sort((a, b) => b.length - a.length);
  }

  value(input: unknown, key?: string): unknown {
    if (key !== undefined && NORMALISED.has(key) && input !== null && input !== undefined) return `<${key}>`;
    if (typeof input === "string") return this.string(input);
    if (Array.isArray(input)) return input.map((item) => this.value(item));
    if (input && typeof input === "object") {
      const out: Record<string, unknown> = {};
      for (const [name, item] of Object.entries(input)) out[name] = this.value(item, name);
      return out;
    }
    return input;
  }

  private string(text: string): string {
    let out = text;
    for (const dir of this.dirs) out = out.split(dir).join("<dir>");
    out = out.replace(/\b\d{17}-[0-9a-f]{8}\b/g, (id) => {
      if (!this.runs.has(id)) this.runs.set(id, `<run-${this.runs.size + 1}>`);
      return this.runs.get(id) as string;
    });
    // a short run id (a footer's `run 8d055593`, a block's `abox history 8d055593`) as its run's, once the
    // full id was seen
    out = out.replace(/\b(run|abox history) ([0-9a-f]{8})\b/g, (said, head: string, short: string) => {
      for (const [id, label] of this.runs) if (id.endsWith(`-${short}`)) return `${head} ${label}`;
      return said;
    });
    if (this.grouped) {
      out = out.replace(/\bses_\d+\b/g, (id) => {
        if (!this.sessions.has(id)) this.sessions.set(id, `<ses-${this.sessions.size + 1}>`);
        return this.sessions.get(id) as string;
      });
      out = out.replace(/(\/issues\/comments\/)(\d+)$/, (_, head: string, id: string) => {
        if (!this.comments.has(id)) this.comments.set(id, `<comment-${this.comments.size + 1}>`);
        return `${head}${this.comments.get(id) as string}`;
      });
    }
    // a sealed value's placeholder has the shape of a live key: no golden file holds one
    out = out.replace(/\b(sk_test_ABOXPH)(\w+)/g, (_, head: string, body: string) => `${head}<${body.length}>`);
    out = out.replace(/\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z/g, "<ts>");
    out = out.replace(/\b\d{4}-\d{2}-\d{2}\b/g, "<date>");
    out = out.replace(/^- Duration: \d+s$/gm, "- Duration: <secs>s");
    out = out.replace(/127\.0\.0\.1:\d+/g, "127.0.0.1:<port>");
    return out;
  }
}

function sorted(input: unknown): unknown {
  if (Array.isArray(input)) return input.map(sorted);
  if (input && typeof input === "object") {
    const out: Record<string, unknown> = {};
    for (const name of Object.keys(input).sort()) out[name] = sorted((input as Record<string, unknown>)[name]);
    return out;
  }
  return input;
}
