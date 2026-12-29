import { linkSync, mkdirSync, readFileSync, renameSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";

import { isDayKey, type SessionCost } from "./budgets.js";
import type { PlanStage } from "./state-plan.js";
import type { TaskState } from "./contracts.js";
import type { DiffRecord } from "./run/diff.js";
import type { Feedback } from "./feedback.js";
import type { ProcessedMentions, RefusalThrottle } from "./route.js";
import type { StepStage } from "./observe/types.js";
import type { Finding, ReviewState } from "./run/reviews.js";
import type { Verdict } from "./run/verdict.js";
import { SHARED_FILE_MODE, atomicWrite } from "./shared.js";
import { refusalsAtLoad, type RefusalsState } from "./state-refusals.js";
import { validateSources, type SourceCursor } from "./state-sources.js";
import { validateThreads, type ThreadRecord } from "./state-threads.js";

export { ageCompleted, COMPLETED_KEEP_DAYS, type CompletedPull, type ThreadRecord } from "./state-threads.js";
import type { RunStatus, StatusDoc } from "./status-types.js";
import { recordedUnit, type UnitRef } from "./units.js";
import { nowIso } from "./util.js";

/** `waiting`: the run holds no session and no slot, and keeps its verdict and branch until it may run. */
export type RunPhase = "triaging" | "planning" | "building" | "delivering" | "correcting" | "waiting";

export type { StepStage };
export type { AgentStatus, LastOutcome, ReloadStatus, RunStatus, StatusDoc, StatusServer } from "./status-types.js";

export const STEP_STAGES: readonly StepStage[] = ["starting building", "starting correcting", "verifying", "delivering"];

interface DeliveryValidation { command: string; code: number; ms?: number }

/** A delivery decided but not fully notified: persisted first, so a restart finishes the notifications only. */
export interface DeliveryRecord {
  status: "delivered" | "answered";
  /** The change delivered (the repo host's id), its link and its number at the host (the texts' `#N`). */
  change: string | null;
  change_url: string | null;
  change_number?: number;
  validation: DeliveryValidation[];
  high_risk: string[];
  high_risk_more?: number;
  paths: string[];
  paths_more?: number;
  diff?: DiffRecord;
  thread_commented: boolean;
  change_commented: boolean;
  logged: boolean;
  /** A project run's: each changed member's change, the origin first; the fields above are the first's. */
  members?: DeliveryMember[];
}

/** A project run's member: its repository, its folder in the project's slot, and whether this run pushed it. */
export interface RunMember {
  repo: string;
  folder: string;
  pushed?: true;
}

/** One member's delivered change in a project's `DeliveryRecord`. */
export interface DeliveryMember {
  repo: string;
  change: string;
  change_url: string;
  change_number?: number;
  validation: DeliveryValidation[];
  paths: string[];
  high_risk: string[];
  /** A correction's member whose draft this delivery opened. */
  opened?: boolean;
}

/** The mention that started (or last steered) a run. The message is data from a trusted author, never policy. */
export interface RunTrigger {
  /** `admin`: the admin's `abox retry`, with no item (no author or message). Absent: a mention. */
  kind?: "admin";
  via?: "cli" | "web";
  /** The work item's id; "" for an admin's retry. */
  item: string;
  /** The signal's message id in its channel (its `ref`); absent for none (a body, an admin's retry). */
  ref?: string;
  /** The message's place in a change (an inline review comment's). */
  location?: { path: string; line?: number };
  author: string;
  message: string;
  /** Where a reply to it goes (its source's, opaque); absent: on the thread itself. */
  reply_to?: string;
  /** The change it was said on: another source's (`ResolvedThread.via`); `on_change`: the task's own. */
  via_change?: string;
  on_change?: true;
  /** The run's model override (`model=`/`variant=`, checked by the harness); triage keeps its own. `unpriced`: the harness cannot price it, so the run is unlimited. */
  override?: string;
  unpriced?: boolean;
  /** The harness its work chose when not the default's (the task's `harness=`, its repository's, its project's). */
  harness?: string;
  /** The thread was refused before for its own repository's access: the run's start reads its members past the cache. */
  refused_before?: boolean;
}

/** A trusted item waiting for a run slot, on its run's thread (`thread`) from the item's own (`item_thread`). */
export interface PendingMention extends RunTrigger {
  source: string;
  thread: string;
  repo: string;
  item_thread: string;
  by?: string; account?: string; // the person's id and account at the item's own source (`author` is the name)
  /** The item's own source, when it is not the run's thread's (an item said on a change another source asked for). */
  item_source?: string;
  /** Asked as a retry: at its turn a stopped task would read its text as a new start. None: read by its state. */
  verb?: "retry";
  queued_at: string;
}

interface MentionsState extends RefusalsState {
  processed: ProcessedMentions;
  /** A settled item's text as abox read it (a hash, `daemon/mentions.ts`): an edit is a text other than it. */
  read?: Record<string, string>;
  pending: PendingMention[];
  throttle: RefusalThrottle;
}

const emptyMentions = (): MentionsState => ({ processed: {}, pending: [], throttle: {} });

export interface ActiveRun {
  run_id: string;
  /** The event source and its canonical thread: the run's identity with `repo`. */
  source: string;
  thread: string;
  repo: string;
  number?: number;
  title: string;
  phase: RunPhase;
  session_id: string;
  /** The harness the run started on (agent-harness@1's provider id); none: the default's. */
  harness?: string;
  /** Its harness could not price its models when it started (the model check's `unpriced`): kept off the default. */
  models_unpriced?: true;
  branch: string;
  base: string;
  change: string | null;
  change_number?: number;
  change_url?: string;
  started_at: string;
  timeout_at: string;
  last_idle_ms: number;
  baseline_idle: number;
  last_busy_ms: number | null;
  triage_rounds: number;
  correction: boolean;
  verdict: Verdict | null;
  resume_sent: boolean;
  wake_at: string | null;
  /** The harness's instance the turn started on (`beginTurn`); unset: not asked. A restart wakes a turn of another one (poll.ts). */
  turn_instance?: string;
  /** The lead went idle while sessions under it still worked (`held`); `nudged`: once they finished it was prompted once
   * to report. `idle`: the lead's idle when held. All cleared when a turn starts. */
  children?: { held: boolean; nudged: boolean; idle?: number };
  /** True once the server admitted the turn prompt: with `false` the lead never got it, so startup may re-prompt. */
  prompt_queued?: boolean;
  /** The task's state, and its plan's stage, that the start left: a restart before the first prompt goes back there. */
  left?: { state: TaskState; stage?: PlanStage };
  delivery?: DeliveryRecord;
  slot?: number;
  /** The directories or files the run will modify (a verdict's areas, a correction's PR files); absent in triage. */
  areas?: string[];
  /** `limits.max_builders_per_run` when the lead was first prompted, kept for restarts; absent means 1. */
  builders?: number;
  /** The project whose task this is: the run holds a slot of the project, not of `repo`. */
  project?: string;
  /** A project run's members as it claimed them: its steps read these, never the configuration. */
  members?: RunMember[];
  /** A nested correction's drafts it opened itself (their ids), kept across its delivery's passes for its reply. */
  opened?: string[];
  /** The unit the run claimed: its name and layout (`project`, when nested, is its name too). */
  unit?: UnitRef;
  /** `blocker`: the number of the thread of the run it waits for (the texts' `#N`). */
  waiting?: { reason: string; since: string; blocker?: number; correction?: { change: string; change_number?: number; feedback: Feedback[] } };
  /** The wait a resumed run came from, kept until its session exists: a restart in between re-waits (slot released). */
  resuming?: NonNullable<ActiveRun["waiting"]>;
  /** `/abox stop` arrived during the step (verification, delivery): it ends the run as stopped at its next boundary. */
  stop_requested?: boolean;
  stop_by?: "admin";
  /** The run has ended (ledger line and comments written, slot being released); a restart only finishes that. */
  ending?: boolean;
  trigger?: RunTrigger;
  /** Cost of the run's finished sessions (triage), so a budget can add the in-flight session. Absent means 0. */
  cost_prior_usd?: number;
  cost_prior_sessions?: SessionCost[];
  /** The run's total cost as last measured (settled plus live). Only grows: the daily spend was accrued up to it. */
  cost_usd?: number;
  /** When output tokens or cost last rose (the progress watchdog; see `noteProgress`). */
  last_progress_at?: string;
  output_tokens?: number;
  /** When the agents last acted in the run's tree (the harness's `activity`, a turn's start, a nudge): `daemon/stall.ts` reads it. */
  last_activity_at?: string;
  /** The turn's stall: when it was found; `interrupted` until its outcome starts the nudge; when it was nudged. */
  stall?: { at: string; interrupted?: boolean; nudged_at?: string };
  review?: ReviewState;
  /** Set once the lead was told to stop reviewing (`limits.max_fix_loops`): a restart must not steer twice. */
  review_limit?: ReviewLimitRecord;
  /** Review-limit steers the server refused in a row; after three the lead is interrupted instead. */
  review_steer_failures?: number;
}

interface ReviewLimitRecord {
  steered_at: string;
  rounds: number;
  children: number;
  ticks: number;
  reason: "rounds" | "repeated";
  findings: Finding[];
  stopped?: boolean;
  reached?: boolean;
}

export interface DaemonState {
  schema_version: 1;
  updated_at: string;
  last_repo: string | null;
  /** Each harness's instance (agent-harness@1's health) its runs were last on, by its id; none yet: absent. */
  server_instances: Record<string, string>;
  runs: ActiveRun[];
  threads: Record<string, ThreadRecord>;
  mentions: MentionsState;
  spend: Record<string, number>;
  unpriced_models: Record<string, string>;
  /** Each event source's opaque cursor, passed back as its `after`, and its acknowledgement's time (state-sources.ts). */
  sources?: Record<string, SourceCursor>;
  /** Each repository's newest reconciled `updated_at` for the repo host's `changes` (daemon/finish.ts). */
  changes_seen?: Record<string, string>;
}

export function emptyState(): DaemonState {
  return {
    schema_version: 1,
    updated_at: nowIso(),
    last_repo: null,
    server_instances: {},
    runs: [],
    threads: {},
    mentions: emptyMentions(),
    spend: {},
    unpriced_models: {},
  };
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isIsoTime(value: unknown): value is string {
  return typeof value === "string" && Number.isFinite(Date.parse(value));
}

function isTrigger(value: unknown): value is RunTrigger {
  return (
    isObject(value) &&
    (value.kind === undefined || value.kind === "admin") &&
    typeof value.item === "string" &&
    (value.ref === undefined || typeof value.ref === "string") &&
    (value.location === undefined || (isObject(value.location) && typeof value.location.path === "string")) &&
    typeof value.author === "string" &&
    typeof value.message === "string" &&
    (value.reply_to === undefined || typeof value.reply_to === "string")
  );
}

const isText = (value: unknown): value is string => typeof value === "string" && value !== "";

function isPending(value: unknown): value is PendingMention {
  if (!isTrigger(value)) return false;
  const entry = value as unknown as PendingMention;
  return isText(entry.source) && isText(entry.thread) && isText(entry.repo) && isText(entry.item_thread) && isIsoTime(entry.queued_at);
}

/** A malformed mention entry is dropped; a malformed run trigger fails loudly. */
function validateMentions(raw: unknown): MentionsState {
  const mentions = emptyMentions();
  if (!isObject(raw)) return mentions;
  for (const [field, target] of [
    ["processed", mentions.processed],
    ["throttle", mentions.throttle],
  ] as const) {
    const source = raw[field];
    if (!isObject(source)) continue;
    for (const [key, at] of Object.entries(source)) {
      if (isIsoTime(at)) target[key] = at;
    }
  }
  if (Array.isArray(raw.pending)) mentions.pending = raw.pending.filter(isPending);
  if (isObject(raw.read)) mentions.read = Object.fromEntries(Object.entries(raw.read).filter((entry): entry is [string, string] => isText(entry[1])));
  return { ...mentions, ...refusalsAtLoad(raw) };
}

const isMoney = (value: unknown): value is number =>
  typeof value === "number" && Number.isFinite(value) && value >= 0;

function isSessionCost(value: unknown): value is SessionCost {
  if (!isObject(value) || typeof value.id !== "string" || !value.id) return false;
  const nullableString = (field: unknown): boolean => field === null || typeof field === "string";
  const optional = (field: unknown, ok: (field: unknown) => boolean): boolean => field === undefined || ok(field);
  return (
    nullableString(value.agent) &&
    nullableString(value.parent) &&
    nullableString(value.model) &&
    optional(value.variant, (field) => typeof field === "string") &&
    optional(value.startedAt, isIsoTime) &&
    optional(value.endedAt, isIsoTime) &&
    isMoney(value.costUSD) &&
    isObject(value.tokens) &&
    isMoney(value.tokens.input) &&
    isMoney(value.tokens.output) &&
    optional(value.tokens.reasoning, isMoney) &&
    optional(value.tokens.cacheRead, isMoney) &&
    optional(value.tokens.cacheWrite, isMoney) &&
    typeof value.unpriced === "boolean" &&
    optional(value.state, (field) => field === "active" || field === "idle" || field === "done")
  );
}

function validateSpend(raw: unknown): Record<string, number> {
  const spend: Record<string, number> = {};
  if (!isObject(raw)) return spend;
  for (const [day, amount] of Object.entries(raw)) {
    if (isDayKey(day) && isMoney(amount)) spend[day] = amount;
  }
  return spend;
}

function validateInstances(raw: unknown): Record<string, string> {
  if (!isObject(raw)) return {};
  return Object.fromEntries(Object.entries(raw).filter((entry): entry is [string, string] => isText(entry[1])));
}

function validateUnpriced(raw: unknown): Record<string, string> {
  const seen: Record<string, string> = {};
  if (!isObject(raw)) return seen;
  for (const [model, at] of Object.entries(raw)) {
    if (isIsoTime(at)) seen[model] = at;
  }
  return seen;
}

const VERDICTS = ["approve", "changes_requested", "unknown"];

function isReviewLimitRecord(value: unknown): value is ReviewLimitRecord {
  if (!isObject(value)) return false;
  const count = (field: unknown): boolean => typeof field === "number" && Number.isInteger(field) && field >= 0;
  return (
    isIsoTime(value.steered_at) &&
    count(value.rounds) &&
    count(value.children) &&
    count(value.ticks) &&
    (value.reason === "rounds" || value.reason === "repeated") &&
    Array.isArray(value.findings) &&
    value.findings.every(isFinding) &&
    (value.stopped === undefined || typeof value.stopped === "boolean") &&
    (value.reached === undefined || typeof value.reached === "boolean")
  );
}

function isFinding(value: unknown): boolean {
  return (
    isObject(value) &&
    typeof value.id === "string" &&
    (value.severity === "blocking" || value.severity === "minor") &&
    typeof value.file === "string" &&
    (value.line === null || (typeof value.line === "number" && Number.isInteger(value.line) && value.line > 0)) &&
    typeof value.message === "string"
  );
}

function isReviewState(value: unknown): value is ReviewState {
  if (!isObject(value)) return false;
  return (
    typeof value.rounds === "number" &&
    Number.isInteger(value.rounds) &&
    value.rounds >= 0 &&
    (value.lastVerdict === null || (typeof value.lastVerdict === "string" && VERDICTS.includes(value.lastVerdict))) &&
    Array.isArray(value.blockingIds) &&
    value.blockingIds.every((id) => typeof id === "string") &&
    Array.isArray(value.blocking) &&
    value.blocking.every(isFinding) &&
    typeof value.repeated === "boolean"
  );
}

function validateRunCost(active: ActiveRun): ActiveRun {
  if (active.last_progress_at !== undefined && !isIsoTime(active.last_progress_at)) delete active.last_progress_at;
  if (active.last_activity_at !== undefined && !isIsoTime(active.last_activity_at)) delete active.last_activity_at;
  const stall = active.stall as Record<string, unknown> | undefined;
  const stallOk = (s: Record<string, unknown>) => isIsoTime(s.at) && (s.nudged_at === undefined || isIsoTime(s.nudged_at)) && [undefined, true, false].includes(s.interrupted as boolean);
  if (stall !== undefined && !(isObject(stall) && stallOk(stall))) delete active.stall;
  if (active.output_tokens !== undefined && !(Number.isFinite(active.output_tokens) && active.output_tokens >= 0)) delete active.output_tokens;
  if (active.review !== undefined && !isReviewState(active.review)) delete active.review;
  if (active.review_limit !== undefined && !isReviewLimitRecord(active.review_limit)) delete active.review_limit;
  if (active.children !== undefined && !(isObject(active.children) && typeof active.children.held === "boolean" && typeof active.children.nudged === "boolean")) delete active.children;
  const steerFailures = active.review_steer_failures;
  if (steerFailures !== undefined && !(Number.isInteger(steerFailures) && steerFailures >= 0)) delete active.review_steer_failures;
  if (active.cost_prior_usd !== undefined && !isMoney(active.cost_prior_usd)) delete active.cost_prior_usd;
  if (active.cost_usd !== undefined && !isMoney(active.cost_usd)) delete active.cost_usd;
  if (active.cost_prior_sessions !== undefined) {
    if (Array.isArray(active.cost_prior_sessions)) {
      active.cost_prior_sessions = active.cost_prior_sessions.filter(isSessionCost);
    } else {
      delete active.cost_prior_sessions;
    }
  }
  return active;
}

function validateRun(run: unknown, where: string): ActiveRun {
  if (!isObject(run)) throw new Error(`${where} must be an object`);
  if (typeof run.run_id !== "string" || !run.run_id) throw new Error(`${where}.run_id is missing`);
  if (typeof run.repo !== "string" || !run.repo) throw new Error(`${where}.repo is missing`);
  if (!isText(run.source)) throw new Error(`${where}.source is missing`);
  if (!isText(run.thread)) throw new Error(`${where}.thread is missing`);
  if (run.change === undefined) run.change = null;
  else if (run.change !== null && !isText(run.change)) throw new Error(`${where}.change is malformed`);
  if (run.number !== undefined && !(Number.isSafeInteger(run.number) && (run.number as number) > 0)) delete run.number;
  if (run.change_number !== undefined && !(Number.isSafeInteger(run.change_number) && (run.change_number as number) > 0)) delete run.change_number;
  if (typeof run.session_id !== "string" || !run.session_id) throw new Error(`${where}.session_id is missing`);
  if (typeof run.phase !== "string") throw new Error(`${where}.phase is missing`);
  if (run.trigger !== undefined && !isTrigger(run.trigger)) throw new Error(`${where}.trigger is malformed`);
  if (run.slot !== undefined && !(Number.isInteger(run.slot) && (run.slot as number) >= 0)) delete run.slot;
  if (run.builders !== undefined && !(Number.isInteger(run.builders) && (run.builders as number) > 1)) delete run.builders;
  if (run.project !== undefined && !isText(run.project)) throw new Error(`${where}.project is malformed`);
  if (run.harness !== undefined && !isText(run.harness)) delete run.harness;
  if (run.models_unpriced !== undefined && run.models_unpriced !== true) delete run.models_unpriced;
  // the unit is always the one that `project` says
  run.unit = recordedUnit({ repo: run.repo, project: run.project as string | undefined });
  if (run.members !== undefined && !(Array.isArray(run.members) && run.members.every((member) => isObject(member) && isText(member.repo) && isText(member.folder)))) {
    delete run.members;
  }
  if (run.stop_requested !== undefined && typeof run.stop_requested !== "boolean") delete run.stop_requested;
  if (run.stop_by !== undefined && run.stop_by !== "admin") delete run.stop_by;
  if (run.areas !== undefined && !(Array.isArray(run.areas) && run.areas.every((area) => typeof area === "string"))) delete run.areas;
  if (run.waiting !== undefined && !(isObject(run.waiting) && typeof run.waiting.reason === "string")) delete run.waiting;
  if (run.resuming !== undefined && !(isObject(run.resuming) && typeof run.resuming.reason === "string")) delete run.resuming;
  if (run.turn_instance !== undefined && !isText(run.turn_instance)) delete run.turn_instance;
  return validateRunCost(run as unknown as ActiveRun);
}

function validate(input: unknown): DaemonState {
  if (!isObject(input)) throw new Error("state.json root must be an object");
  if (input.schema_version !== 1) throw new Error(`unsupported state schema_version: ${String(input.schema_version)}`);
  const runs = input.runs === undefined ? [] : input.runs;
  if (!Array.isArray(runs)) throw new Error("state.runs must be an array");
  return {
    schema_version: 1,
    updated_at: typeof input.updated_at === "string" ? input.updated_at : nowIso(),
    last_repo: typeof input.last_repo === "string" ? input.last_repo : null,
    server_instances: validateInstances(input.server_instances),
    runs: runs.map((run, at) => validateRun(run, `state.runs[${at}]`)),
    threads: validateThreads(input.threads),
    mentions: validateMentions(input.mentions),
    spend: validateSpend(input.spend),
    unpriced_models: validateUnpriced(input.unpriced_models),
    ...(input.sources === undefined ? {} : { sources: validateSources(input.sources) }),
    ...(input.changes_seen === undefined ? {} : { changes_seen: validateChangesSeen(input.changes_seen) }),
  };
}

/** A repository whose mark is not a time is left out: its next pass reads every change. */
function validateChangesSeen(raw: unknown): Record<string, string> {
  const seen: Record<string, string> = {};
  if (!isObject(raw)) return seen;
  for (const [slug, mark] of Object.entries(raw)) {
    if (isIsoTime(mark)) seen[slug] = mark;
  }
  return seen;
}

/** `state.json` is the source of truth across restarts, written atomically. Each save first hard-links the current
 * file to `state.json.prev` (temp link renamed over it), so a torn `state.json` falls back to the save before it. */
export class StateStore {
  readonly file: string;
  private readonly log: (entry: Record<string, unknown>) => void;
  /** False after a load fell back: the bad `state.json` is not linked over the good `.prev` by the next save. */
  private keepCurrent = true;
  /** The text this store last wrote: a save of the same state writes nothing. */
  private written: string | undefined;

  constructor(file: string, log: (entry: Record<string, unknown>) => void = () => undefined) {
    this.file = file;
    this.log = log;
  }

  get prev(): string {
    return `${this.file}.prev`;
  }

  /** The state; `state.json.prev` when `state.json` is missing, unreadable or corrupt (one error line); throws when both are. */
  load(): DaemonState {
    const current = readState(this.file);
    if (current.state !== undefined) return current.state;
    const prev = readState(this.prev);
    if (prev.state !== undefined) {
      this.keepCurrent = false;
      this.log({ level: "error", msg: "state.json could not be read; agentd starts from state.json.prev, the save before it", file: this.file, error: current.error ?? "missing" });
      return prev.state;
    }
    if (current.error === undefined && prev.error === undefined) return emptyState(); // a first start
    const also = prev.error === undefined ? "" : `; state.json.prev: ${prev.error}`;
    throw new Error(`state.json is corrupt (${this.file}): ${current.error ?? "missing"}${also}`);
  }

  save(state: DaemonState): void {
    // nothing changed since the last save (its `updated_at` included): nothing to write
    const current = `${JSON.stringify(state, null, 2)}\n`;
    if (current === this.written) return;
    // the text with the new time (ISO text, nothing to escape); `updated_at` is the root's second key: its first match
    const now = nowIso();
    const text = current.replace(`"updated_at": "${state.updated_at}"`, `"updated_at": "${now}"`);
    state.updated_at = now;
    mkdirSync(dirname(this.file), { recursive: true, mode: 0o700 });
    if (this.keepCurrent) {
      const link = `${this.prev}.${process.pid}.tmp`;
      rmSync(link, { force: true });
      try {
        linkSync(this.file, link);
        renameSync(link, this.prev);
      } catch (error) {
        rmSync(link, { force: true });
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error; // the first save has nothing before it
      }
    }
    atomicWrite(this.file, text);
    this.written = text;
    this.keepCurrent = true;
  }
}

/** A state file read and checked: `state` when good, `error` when present but bad, neither when absent. */
function readState(file: string): { state?: DaemonState; error?: string } {
  let text: string;
  try {
    text = readFileSync(file, "utf8");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return {};
    return { error: error instanceof Error ? error.message : String(error) };
  }
  try {
    return { state: validate(JSON.parse(text)) };
  } catch (error) {
    return { error: error instanceof Error ? error.message : String(error) };
  }
}

const AGENTS_MAX = 16;

/** A run's times in status.json: its start, its last progress and its agents' last activity, each its start until known. */
export function runTimes(run: Pick<ActiveRun, "started_at" | "last_progress_at" | "last_activity_at">): Pick<RunStatus, "started_at" | "last_progress_at" | "last_activity_at"> {
  return { started_at: run.started_at, last_progress_at: run.last_progress_at ?? run.started_at, last_activity_at: run.last_activity_at ?? run.started_at };
}

/** A run's agents in their order, `AGENTS_MAX` at most: past it the ones at work stay, and the rest are counted. */
export function agentsOf(sessions: readonly SessionCost[]): Pick<RunStatus, "agents" | "agents_more"> {
  const first = [...sessions.filter((one) => one.state === "active"), ...sessions.filter((one) => one.state !== "active")].slice(0, AGENTS_MAX);
  const agents = sessions.filter((one) => first.includes(one)).map((session) => ({
    session: session.id,
    agent: session.agent,
    parent: session.parent,
    model: session.model,
    state: session.state ?? "idle",
    started_at: session.startedAt ?? null,
    cost_usd: session.costUSD,
  }));
  return { agents, ...(sessions.length > AGENTS_MAX ? { agents_more: sessions.length - AGENTS_MAX } : {}) };
}

export function writeStatus(stateDir: string, view: StatusDoc, path?: string): void {
  const file = path ?? join(stateDir, "status.json");
  try {
    mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    atomicWrite(file, `${JSON.stringify({ pid: process.pid, updated_at: nowIso(), ...view })}\n`, { share: SHARED_FILE_MODE });
  } catch {
    // Status is an operator convenience; losing a heartbeat must not fail a run.
  }
}

export function readStatus(stateDir: string, path?: string): StatusDoc | null {
  try {
    const parsed: unknown = JSON.parse(readFileSync(path ?? join(stateDir, "status.json"), "utf8"));
    return typeof parsed === "object" && parsed !== null && !Array.isArray(parsed) ? (parsed as StatusDoc) : null;
  } catch {
    return null;
  }
}
