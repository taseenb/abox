import { join } from "node:path";

import type { LedgerStage } from "../contracts.js";
import { NO_RUN_STAGES, RECONCILE_RUN_ID } from "../ledger.js";
import { maskPreview } from "../mask.js";
import type { BlockClass } from "../run/blockclass.js";
import type { FileNames, RunDetail, RunRow, RunSession, RunStage, RunStep, StageValue, TrailState } from "./types.js";

/** The ledger fold, re-implementing `abox history`; runner/test/observe-runs.test.ts compares the two. Pure. */

export interface LedgerLine {
  run_id: string;
  ts: string;
  stage?: string;
  [key: string]: unknown;
}

const TS = /^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$/;

const LINE_MAX = 1024 * 1024;

type Obj = Record<string, unknown>;
export const isObj = (value: unknown): value is Obj => typeof value === "object" && value !== null && !Array.isArray(value);
const str = (value: unknown): string | null => (typeof value === "string" ? value : null);
const num = (value: unknown): number | null => (typeof value === "number" && Number.isFinite(value) ? value : null);

export function scrub(text: string): string {
  return text.replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, "?");
}

function cut(text: string, max: number): string {
  const points = [...text];
  return points.length > max ? points.slice(0, max).join("") : text;
}

export function secs(ts: string): number {
  return Math.floor(Date.parse(ts.replace(/\.[0-9]+Z$/, "Z")) / 1000);
}

export function parseLedgerLine(line: string): LedgerLine | null {
  if (line.length === 0 || line.length > LINE_MAX) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(line);
  } catch {
    return null;
  }
  if (!isObj(parsed) || typeof parsed.run_id !== "string" || typeof parsed.ts !== "string" || !TS.test(parsed.ts)) return null;
  // The pattern admits month 13 and second 61: one such line must not stop every later line from being read.
  if (Number.isNaN(Date.parse(parsed.ts))) return null;
  return parsed as LedgerLine;
}

/**
 * Whether the line is a stage of a run: `change_ended` events (run id `reconcile`), the stages in `NO_RUN_STAGES`
 * (control, the interpreter, the explorer) and a line with no run id (a steer kept on a task with no run) are none, as
 * `abox history` leaves them out (noRunLine).
 */
export const isRunLine = (event: LedgerLine): boolean =>
  event.run_id !== "" && event.run_id !== RECONCILE_RUN_ID && !(typeof event.stage === "string" && NO_RUN_STAGES.includes(event.stage));

const lastOf = <T>(events: LedgerLine[], pick: (event: LedgerLine) => T | null): T | null => {
  let found: T | null = null;
  for (const event of events) {
    const value = pick(event);
    if (value !== null) found = value;
  }
  return found;
};

const sessionsOf = (event: LedgerLine): Obj[] | null => (Array.isArray(event.sessions) ? event.sessions.filter(isObj) : null);

export function runSessions(events: LedgerLine[]): RunSession[] {
  const listed = lastOf(events, (event) => sessionsOf(event));
  if (!listed) return [];
  return listed.flatMap((entry) => {
    const id = str(entry.id);
    if (id === null) return [];
    const t = isObj(entry.tokens) ? entry.tokens : null;
    const tokens = t
      ? { input: num(t.input) ?? 0, output: num(t.output) ?? 0, reasoning: num(t.reasoning) ?? 0, cache_read: num(t.cache_read) ?? 0, cache_write: num(t.cache_write) ?? 0 }
      : null;
    return [
      {
        id: scrub(cut(id, 128)),
        agent: str(entry.agent),
        parent: str(entry.parent),
        model: str(entry.model),
        variant: str(entry.variant),
        started_at: timeOf(entry.started_at),
        ended_at: timeOf(entry.ended_at),
        cost_usd: num(entry.cost_usd),
        tokens,
        unpriced: entry.unpriced === true,
      },
    ];
  });
}

const timeOf = (value: unknown): string | null => (typeof value === "string" && TS.test(value) && !Number.isNaN(Date.parse(value)) ? value : null);

const STEPS_MAX = 200;

/** A shortcut's `skipped` end has no start; a start with no end is a step still running (or cut short by a restart). */
export function runSteps(events: LedgerLine[]): RunStep[] {
  const steps: RunStep[] = [];
  const open = new Map<string, RunStep>();
  for (const event of events) {
    if (event.stage !== "step" || steps.length >= STEPS_MAX) continue;
    const name = str(event.step);
    if (name === null) continue;
    const step = scrub(cut(name, 40));
    if (event.phase === "start") {
      const started: RunStep = { step, started: event.ts, ended: null, ms: null, outcome: null };
      steps.push(started);
      open.set(step, started);
    } else if (event.phase === "end") {
      const started = open.get(step);
      open.delete(step);
      const ended = started ?? { step, started: null, ended: null, ms: null, outcome: null };
      if (!started) steps.push(ended);
      ended.ended = event.ts;
      ended.ms = num(event.ms);
      ended.outcome = str(event.outcome) === null ? null : scrub(cut(str(event.outcome) as string, 20));
    }
  }
  return steps;
}

export function providerOf(model: string | null): string | null {
  const slash = model?.indexOf("/") ?? -1;
  return model !== null && slash > 0 ? model.slice(0, slash) : null;
}

const PATHS_MAX = 200;

/** A line about the run's change: a delivery's, or the last one of a run whose change waits for approval to push. */
export const isChangeLine = (event: LedgerLine): boolean =>
  event.stage === "delivery" || event.stage === "correction_delivery" || (event.stage === "paused" && event.reason === "push");

export function runPaths(events: LedgerLine[], key: "paths" | "high_risk" | "guarded" = "paths"): FileNames | null {
  return lastOf(events, (event) => {
    const listed = event[key];
    if (!isChangeLine(event) || !Array.isArray(listed)) return null;
    const paths = listed.filter((path): path is string => typeof path === "string");
    const more = num(event[`${key}_more`]);
    return { list: paths.slice(0, PATHS_MAX).map((path) => scrub(cut(path, 300))), more: (more !== null && more > 0 ? more : 0) + Math.max(0, paths.length - PATHS_MAX) };
  });
}

/** Who approved the push, as the last line about the change says: a hold after an approval has nobody's again. */
function approvedBy(events: LedgerLine[]): string | null {
  const by = str(lastOf(events, (event) => (isChangeLine(event) ? event : null))?.approved_by);
  return by === null || by === "" ? null : scrub(cut(by, 80));
}

/** The run whose held change this one pushes, as its first line says. */
function approvesOf(events: LedgerLine[]): string | null {
  const held = str(events.find((event) => event.stage === "run_started")?.approves);
  return held === null || held === "" ? null : scrub(cut(held, 80));
}

function runDiff(events: LedgerLine[]): { files: number | null; added: number | null; removed: number | null; stored: boolean } | null {
  return lastOf(events, (event) =>
    isChangeLine(event) && isObj(event.diff)
      ? { files: num(event.diff.files), added: num(event.diff.added), removed: num(event.diff.removed), stored: event.diff.stored === true }
      : null,
  );
}

function runTokens(events: LedgerLine[]): { input: number; output: number } | null {
  const listed = runSessions(events);
  if (listed.some((entry) => entry.tokens !== null)) {
    return listed.reduce((sum, entry) => ({ input: sum.input + (entry.tokens?.input ?? 0), output: sum.output + (entry.tokens?.output ?? 0) }), {
      input: 0,
      output: 0,
    });
  }
  return lastOf(events, (event) => (isObj(event.tokens) ? { input: num(event.tokens.input) ?? 0, output: num(event.tokens.output) ?? 0 } : null));
}

/** Every class a `blocked` line may name: a class not here (a forged or a newer line) is the reason's own. */
const BLOCK_CLASSES: Record<BlockClass, true> = {
  stopped: true,
  "budget-run": true,
  "budget-day": true,
  "provider-auth": true,
  "provider-quota": true,
  "provider-rate-limit": true,
  "provider-unavailable": true,
  timeout: true,
  permission: true,
  "no-changes": true,
  secret: true,
  push: true,
  tests: true,
  setup: true,
  "review-limit": true,
  stalled: true,
  workspace: true,
  questions: true,
  other: true,
};

/** The class agentd wrote on the `blocked` line. */
function blockClassOf(blocked: LedgerLine): BlockClass {
  const named = str(blocked.class);
  return named !== null && Object.hasOwn(BLOCK_CLASSES, named) ? (named as BlockClass) : "other";
}

/** Outcome precedence as `abox history`: `blocked`, `cancelled` (or `paused`), verdict, `released`, `running`; `now` dates a run still going. */
export function foldRun(events: LedgerLine[], now: number): RunRow {
  const first = events[0] as LedgerLine;
  const last = events[events.length - 1] as LedgerLine;
  const stage = (name: LedgerStage): LedgerLine | undefined => [...events].reverse().find((event) => event.stage === name);
  const start = events.find((event) => event.stage === "run_started");
  const blocked = stage("blocked");
  const cancelled = stage("cancelled") ?? stage("paused");
  const finished = stage("run_finished");
  const released = stage("claim_released");
  const started = events.filter((event) => ["build_waiting", "build_started", "correction_started"].includes(String(event.stage))).pop();
  const waiting = started?.stage === "build_waiting" ? started : undefined;
  const outcome = blocked ? "blocked" : cancelled ? String(cancelled.stage) : finished ? (str(finished.verdict) ?? "finished") : released ? "released" : waiting ? "waiting" : "running";
  // As `abox history`: no reason is null, one starting with a line break is "".
  const why = blocked ?? cancelled ?? (outcome === "waiting" ? waiting : undefined);
  const reasonText = why ? (str(why.reason) ?? "") : "";
  const reason = reasonText === "" ? null : scrub(cut(reasonText.split("\n")[0] as string, 160));
  // an admin's retry has no author: its face instead
  const author = start && isObj(start.trigger) ? str(start.trigger.author) || adminTrigger(start.trigger) : null;
  const duration = (outcome === "running" || outcome === "waiting" ? now : secs(last.ts)) - secs(first.ts);
  const roundsOf = (event: LedgerLine): number | null => {
    const value = num(event.review_rounds);
    return value !== null && value >= 0 && Number.isInteger(value) ? value : null;
  };
  const word = (key: string) => (event: LedgerLine): string | null => {
    const value = str(event[key]);
    return value === null ? null : scrub(cut(value, 20));
  };
  const models = new Set<string>();
  for (const event of events) {
    const own = str(event.model);
    if (own !== null) models.add(own);
    for (const session of sessionsOf(event) ?? []) {
      const model = str(session.model);
      if (model !== null) models.add(model);
    }
  }
  const title = start ? str(start.title) : null;
  const row: RunRow = {
    run_id: first.run_id,
    started: start?.ts ?? first.ts,
    source: scrub(str(first.source) ?? ""),
    thread: scrub(str(first.thread) ?? ""),
    repo: scrub(str(first.repo) ?? ""),
    ...projectOf(start),
    kind: start?.correction === true ? "correction" : "run",
    trigger: author === null ? null : scrub(author),
    outcome: scrub(outcome),
    reason,
    change: lastOf(events, (event) => {
      const change = str(event.change);
      return change === null ? null : scrub(change);
    }),
    duration_s: Math.max(0, duration),
    cost_usd: lastOf(events, (event) => num(event.cost_total_usd)),
    review_rounds: lastOf(events, roundsOf),
    last_review_verdict: lastOf(events, word("last_review_verdict")),
    review_limit: lastOf(events, word("review_limit")),
    models: [...models].sort().map(scrub),
    ...harnessOf(start),
    ended: last.ts,
    day: first.ts.slice(0, 10),
    title: title === null ? null : scrub(cut(title, 200)),
    thread_url: start ? httpsUrl(start.thread_url) : null,
    tokens: runTokens(events),
    block_class: blocked ? blockClassOf(blocked) : null,
    retried: false,
    diff: runDiff(events),
  };
  return row;
}

/**
 * A run's `project` and `repos` from its `run_started` line: each when the line holds it (a plain run's
 * line has neither).
 */
function projectOf(start: LedgerLine | undefined): Pick<RunRow, "project" | "repos"> {
  const project = start ? str(start.project) : null;
  const repos = Array.isArray(start?.repos) ? start.repos.filter((repo): repo is string => typeof repo === "string").slice(0, 50).map(scrub) : undefined;
  return { ...(project !== null ? { project: scrub(cut(project, 80)) } : {}), ...(repos !== undefined || project !== null ? { repos: repos ?? [] } : {}) };
}

/** A run's harness from its `run_started` line; absent when it names none. */
function harnessOf(start: LedgerLine | undefined): Pick<RunRow, "harness"> {
  const harness = start ? str(start.harness) : null;
  return harness === null || harness === "" ? {} : { harness: scrub(cut(harness, 64)) };
}

function adminTrigger(trigger: Record<string, unknown>): string | null {
  if (trigger.kind !== "admin") return null;
  return trigger.via === "web" || trigger.via === "cli" ? `admin (via ${trigger.via})` : "admin";
}

/** A link from the ledger: an https URL of reasonable length, else null. */
function httpsUrl(value: unknown): string | null {
  const url = str(value);
  return url !== null && /^https:\/\/[^\s]{1,300}$/.test(url) ? url : null;
}

export function ledgerPath(stateDir: string): string {
  return join(stateDir, "runs.jsonl");
}

const BOUND_ITEMS = 50;
const BOUND_KEY_CHARS = 80;

interface Bounds {
  text: (value: string) => string;
  depth: number;
}

/** Bounded before serving: arrays and objects at 50 entries, keys at 80 characters, nesting at `depth`, non-finite dropped. */
export function boundJson(value: unknown, bounds: Bounds, depth = 0): StageValue {
  if (typeof value === "string") return bounds.text(value);
  if (typeof value === "number") return Number.isFinite(value) ? value : null;
  if (typeof value === "boolean" || value === null) return value;
  if (depth >= bounds.depth) return null;
  if (Array.isArray(value)) return value.slice(0, BOUND_ITEMS).map((item) => boundJson(item, bounds, depth + 1));
  if (isObj(value)) {
    const out: Record<string, StageValue> = {};
    for (const key of Object.keys(value).slice(0, BOUND_ITEMS)) out[scrub(cut(key, BOUND_KEY_CHARS))] = boundJson(value[key], bounds, depth + 1);
    return out;
  }
  return null;
}

/** The ledger was redacted by exact value when written: reading it adds the patterns. */
const STAGE_BOUNDS: Bounds = { text: (value) => maskPreview(value, []), depth: 5 };

const STAGES_MAX = 200;
/** A stage whose bounded fields are larger than this is shown as a stub: no event can make a response large. */
const STAGE_FIELDS_MAX_BYTES = 4096;

/** A line's keys that its stage leaves out: the run's own, and the lists that the run's detail has. */
const NOT_FIELDS = new Set(["run_id", "source", "thread", "repo", "project", "repos", "ts", "stage", "sessions", "sessions_more",
  "paths", "paths_more", "high_risk", "high_risk_more", "guarded", "guarded_more"]);

export function runStages(events: LedgerLine[]): RunStage[] {
  return events.filter((event) => event.stage !== "step").slice(0, STAGES_MAX).map((event) => {
    const { ts, stage } = event;
    const fields = Object.fromEntries(Object.entries(event).filter(([key]) => !NOT_FIELDS.has(key)));
    let bounded = boundJson(fields, STAGE_BOUNDS) as Record<string, StageValue>;
    if (JSON.stringify(bounded).length > STAGE_FIELDS_MAX_BYTES) bounded = { truncated: `the fields of this event are larger than ${STAGE_FIELDS_MAX_BYTES} bytes` };
    return { ts, stage: scrub(cut(str(stage) ?? "unknown", 80)), fields: bounded };
  });
}

function testsOf(events: LedgerLine[]): RunDetail["tests"] {
  const listing = (stage: LedgerStage) => [...events].reverse().find((candidate) => candidate.stage === stage && Array.isArray(candidate.validation));
  const event = listing("tests") ?? listing("delivery") ?? listing("correction_delivery");
  if (!event) return null;
  const validation = (event.validation as unknown[]).filter(isObj).slice(0, BOUND_ITEMS).map((entry) => ({
    command: maskPreview(str(entry.command) ?? "", []),
    code: num(entry.code),
    ms: num(entry.ms),
  }));
  return { status: str(event.status), validation };
}

/**
 * In a run that handed off, each lead's session has its number in the task: the first `rotated` line has the number of
 * the second one here (a resumed task's run does not begin at 1). `box.numberLeads` does the same for the CLI.
 */
function numberLeads(sessions: RunSession[], events: LedgerLine[]): RunSession[] {
  const second = num(events.find((event) => event.stage === "rotated")?.number);
  if (second === null || !Number.isInteger(second) || second < 2) return sessions;
  let n = second - 1;
  return sessions.map((session) => (session.agent === "lead" && session.parent === null ? { ...session, session: n++ } : session));
}

export function runDetail(events: LedgerLine[], trail: TrailState, now: number): RunDetail {
  const run = foldRun(events, now);
  const sessions = numberLeads(runSessions(events), events);
  const unpriced = sessions.some((session) => session.unpriced) || events.some((event) => event.cost_unpriced === true);
  return {
    run,
    stages: runStages(events),
    sessions,
    steps: runSteps(events),
    paths: runPaths(events),
    high_risk: runPaths(events, "high_risk"),
    guarded: runPaths(events, "guarded"),
    approved_by: approvedBy(events),
    approves: approvesOf(events),
    tests: testsOf(events),
    change_url: lastOf(events, (event) => httpsUrl(event.change_url)),
    review: { rounds: run.review_rounds, last_verdict: run.last_review_verdict, limit: run.review_limit },
    caveat: unpriced ? "A session reported tokens without a price: its cost counts as $0 and no cost limit applies to it." : null,
    trail,
  };
}
