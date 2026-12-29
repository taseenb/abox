/**
 * The thread records (`state.threads`, keyed `SOURCE:THREAD`): their shape and their load. `state.ts` re-exports what
 * the rest reads; `daemon/threads.ts` owns the records.
 */
import type { TaskState } from "./contracts.js";

import { changesOf, validChanges, type MemberChange } from "./state-changes.js";
import { validConfirm, type PendingConfirm } from "./state-confirm.js";
import { validExplore, type ExploreEntry } from "./state-explore.js";
import { validInbox, type InboxMessage } from "./state-inbox.js";
import { validInterpret, type InterpretFields } from "./state-interpret.js";
import { validPlan, type TaskPlan } from "./state-plan.js";
import { validPush, type PendingPush } from "./state-push.js";
import type { WaitOn } from "./task.js";
import { recordedUnit, type UnitRef } from "./units.js";

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));

export interface CompletedPull {
  state: "merged" | "closed";
  change: string;
  at: string;
  commented?: boolean;
}

/** A harness's id (`config-harnesses.ts`'s form). */
const HARNESS_ID = /^[a-z0-9]+(-[a-z0-9]+)*$/;
const THREAD_STATES: readonly TaskState[] = ["idle", "queued", "working", "waiting", "paused", "review", "blocked", "cancelled", "done"];

/**
 * A thread as the core holds it (daemon/threads.ts owns it), keyed `SOURCE:THREAD`. `rounds` 0 and no open change: the
 * core holds nothing for it, so a later claim starts afresh.
 */
export interface ThreadRecord extends InterpretFields {
  state: TaskState;
  /** What a `waiting` task waits on; the state a `queued` one goes back to when its start is taken back. */
  on?: WaitOn;
  queued_from?: TaskState;
  /** When it entered its state (ISO). */
  since?: string;
  run_id?: string;
  rounds: number;
  /** The thread's own repository (the origin; a project task's issue is in it): recovery reads it. */
  repo?: string;
  /** A project task's thread: its project. */
  project?: string;
  /** The unit its claim took: its name and layout. */
  unit?: UnitRef;
  /** Its runs' branches (`agent/THREAD_SHORT-SLUG`) and changes per repository: the core knows its changes by them. */
  changes?: MemberChange[];
  /** The thread's change, once it ended (merged or closed): it is not announced twice, and a merged one never runs again. */
  completed?: CompletedPull;
  /** Its last abox message a person may answer or signal from a listed person (ISO): its polling clock. */
  active?: string;
  /**
   * A cancelled task's stop: who stopped it (the source's person id; none: an admin, from the CLI or the web), and the
   * work its run kept for a retry, per repository (`daemon/cancel.ts`).
   */
  stopped_by?: string;
  kept?: KeptWork[];
  /** Messages for the task's next session (`daemon/steerqueue.ts`); an ended task's count of those not used. */
  steers?: QueuedSteer[];
  steers_unused?: number;
  /** Its ended runs' cost, added at each run's end, and its last `MAX_TASK_RUNS` run ids. */
  cost_usd?: number;
  runs?: string[];
  /** Its lead sessions of builds and corrections, counted; its last stored handoff's number. */
  sessions?: number;
  handoff?: number;
  /** A paused task's pause: who (a source's person id, else `admin`), when, and why (`daemon/pause.ts`). */
  paused?: PausedBy;
  /**
   * The task's budget (USD): a start, a retry and a correction set `limit_usd` to the run's cap and `spent_usd` to 0; a
   * pause, a resume and every run of an approved plan carry both (`resume budget=+N` raises the limit). `hit`: the task
   * waits on its budget (`run`) or the day's cap (`day`) until a resume (`daemon/budgetwait.ts`).
   */
  budget?: TaskBudget;
  /** The entries in its decision log (`daemon/decisions.ts`), and its last question round. */
  decisions?: number;
  round?: TaskRound;
  /** A listed person's plain messages on the engaged thread, oldest first, until their batch goes on. */
  inbox?: InboxMessage[];
  /** Its question for the explorer: queued, or answered now (`daemon/explore.ts`). */
  explore?: ExploreEntry;
  /**
   * A `done` task's thread closed at this time (ISO; `daemon/closed.ts`): the task is not engaged any more. A new
   * task's state change forgets it.
   */
  closed?: string;
  /** A change to its decision log waiting for a person's yes or no (`daemon/confirm.ts`). */
  confirm?: PendingConfirm;
  /** The harness its last run started on (`daemon/runharness.ts` `taskHarness`): its id. */
  harness?: string;
  /** Its plan: the stage, the folder, the phases, the approval (`state-plan.ts`). */
  plan?: TaskPlan;
  /**
   * Its change with security-sensitive files, waiting for a person's approval before the push (`daemon/pushwait.ts`).
   */
  push?: PendingPush;
}

/** What a `waiting` task waits on, by its record: the strongest first. */
export function waitOf(record: Pick<ThreadRecord, "confirm" | "budget" | "push" | "plan">): WaitOn {
  if (record.confirm?.held === true) return "confirm";
  if (record.budget?.hit !== undefined) return "budget";
  if (record.push !== undefined) return "push";
  return record.plan?.stage === "approval" ? "approval" : "answers";
}

/** A question round: its number in the task, its questions still open, when it opened and who asked. */
export interface TaskRound {
  n: number;
  open: number[];
  at: string;
  by: "triage" | "lead";
  /** A lead's round closed: its resume is owed (queued for a slot, or refused for now). */
  owed?: true;
}

export interface TaskBudget {
  limit_usd: number;
  spent_usd: number;
  hit?: "run" | "day";
  /** What a resume not settled yet added, and its message's id: the same message read again adds it once. */
  raised?: { by: string; usd: number };
}

const isUsd = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value) && value >= 0;

function validBudget(value: unknown): TaskBudget | undefined {
  if (!isObject(value) || !isUsd(value.limit_usd) || !isUsd(value.spent_usd)) return undefined;
  const { raised } = value;
  return {
    limit_usd: value.limit_usd,
    spent_usd: value.spent_usd,
    ...(value.hit === "run" || value.hit === "day" ? { hit: value.hit } : {}),
    ...(isObject(raised) && isText(raised.by) && isUsd(raised.usd) ? { raised: { by: raised.by, usd: raised.usd } } : {}),
  };
}

export interface PausedBy {
  by: string;
  at: string;
  reason: "person" | "limit";
}

const isPausedBy = (value: unknown): value is PausedBy =>
  isObject(value) && isText(value.by) && isIsoTime(value.at) && (value.reason === "person" || value.reason === "limit");

export const MAX_TASK_RUNS = 20;

const isCount = (value: unknown): value is number => typeof value === "number" && Number.isSafeInteger(value) && value > 0;

function validRound(value: unknown): TaskRound | undefined {
  if (!isObject(value) || !isCount(value.n) || !isIsoTime(value.at) || (value.by !== "triage" && value.by !== "lead")) return undefined;
  if (!Array.isArray(value.open) || !value.open.every(isCount)) return undefined;
  return {
    n: value.n, open: [...value.open], at: value.at, by: value.by,
    ...(value.owed === true ? { owed: true as const } : {}),
  };
}

function isCompleted(value: unknown): value is CompletedPull {
  return (
    isObject(value) &&
    (value.state === "merged" || value.state === "closed") &&
    isText(value.change) &&
    typeof value.at === "string" &&
    (value.commented === undefined || typeof value.commented === "boolean")
  );
}

/**
 * A stopped run's work kept on its branch in a repository's clone. `base`: the commit that run was prepared on, where a
 * retry resumes it (the base branch may have moved on since). `restored`: a restore brought it (`restore.ts`), so the
 * agents' clone may lack its branch.
 */
export interface KeptWork {
  repo: string;
  branch: string;
  base: string;
  restored?: true;
}

function isKeptWork(value: unknown): value is KeptWork {
  return isObject(value) && isText(value.repo) && isText(value.branch) && isText(value.base);
}

/** A steer kept for the task's next session: who said it, what, when, and its place (`ref`, `location`). */
export interface QueuedSteer {
  by: string;
  text: string;
  at: string;
  ref?: string;
  location?: { path: string; line?: number };
  /** An admin's steer from the box (`abox steer`, the web): no person, no place on the thread. */
  via?: "cli" | "web";
}

/** The most steers a task keeps queued; the oldest goes past it. */
export const MAX_QUEUED_STEERS = 20;

/** The record's steers at a load: the well-formed ones, the last `MAX_QUEUED_STEERS`; none: the field goes. */
function validSteers(value: unknown): QueuedSteer[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const steers = value.flatMap((entry): QueuedSteer[] => {
    if (!isObject(entry) || !isText(entry.by) || !isText(entry.text) || !isText(entry.at)) return [];
    const place = isObject(entry.location) && isText(entry.location.path) ? entry.location : undefined;
    return [{
      by: entry.by, text: entry.text, at: entry.at, ...(isText(entry.ref) ? { ref: entry.ref } : {}),
      ...(place ? { location: { path: place.path as string, ...(typeof place.line === "number" ? { line: place.line } : {}) } } : {}),
      ...(entry.via === "cli" || entry.via === "web" ? { via: entry.via } : {}),
    }];
  });
  return steers.length > 0 ? steers.slice(-MAX_QUEUED_STEERS) : undefined;
}

/** A thread's ended change is remembered this long: a mention on the thread after it is a new request. */
export const COMPLETED_KEEP_DAYS = 90;

const DAY_MS = 86_400_000;

/** Forget ended changes older than `COMPLETED_KEEP_DAYS`, and threads left holding nothing. Returns the number forgotten. */
export function ageCompleted(threads: Record<string, ThreadRecord>, nowMs: number): number {
  let aged = 0;
  for (const [key, record] of Object.entries(threads)) {
    const at = Date.parse(record.completed?.at ?? "");
    if (!Number.isFinite(at) || nowMs - at <= COMPLETED_KEEP_DAYS * DAY_MS) continue;
    aged += 1;
    delete record.completed;
    const open = changesOf(record).some((entry) => entry.change !== undefined && entry.ended === undefined);
    // a `done` task stays engaged until its thread closes: only its `completed` ages
    const engagedDone = record.state === "done" && record.closed === undefined;
    if (record.rounds === 0 && !open && record.run_id === undefined && !engagedDone) delete threads[key];
  }
  return aged;
}

/** A malformed field is dropped (a malformed thread is idle, holding nothing); a thread that is not an object is dropped. */
export function validateThreads(raw: unknown): Record<string, ThreadRecord> {
  const threads: Record<string, ThreadRecord> = {};
  if (!isObject(raw)) return threads;
  for (const [key, value] of Object.entries(raw)) {
    if (!isObject(value)) continue;
    const state = THREAD_STATES.includes(value.state as TaskState) ? (value.state as TaskState) : "idle";
    const rounds = typeof value.rounds === "number" && Number.isInteger(value.rounds) && value.rounds >= 0 ? value.rounds : 0;
    const changes = validChanges(value.changes);
    const steers = validSteers(value.steers);
    const budget = validBudget(value.budget);
    const round = validRound(value.round);
    const inbox = validInbox(value.inbox);
    const explore = validExplore(value.explore);
    const confirm = state === "waiting" || state === "working" || state === "queued" ? validConfirm(value.confirm) : undefined;
    const plan = validPlan(value.plan);
    const push = state === "waiting" || state === "working" || state === "queued" ? validPush(value.push) : undefined;
    // the unit is always the one that `project` says
    const unit = recordedUnit({ repo: isText(value.repo) ? value.repo : undefined, project: isText(value.project) ? value.project : undefined });
    threads[key] = {
      state,
      ...(state === "waiting" ? { on: waitOf({ confirm, budget, push, plan }) } : {}),
      ...(state === "queued" && THREAD_STATES.includes(value.queued_from as TaskState) && value.queued_from !== "queued" ? { queued_from: value.queued_from as TaskState } : {}),
      ...(isIsoTime(value.since) ? { since: value.since } : {}),
      ...(typeof value.run_id === "string" && value.run_id ? { run_id: value.run_id } : {}),
      rounds,
      ...(isText(value.repo) ? { repo: value.repo } : {}), ...(isText(value.project) ? { project: value.project } : {}),
      ...(unit ? { unit } : {}), ...(changes ? { changes } : {}),
      ...(isCompleted(value.completed) ? { completed: value.completed } : {}),
      ...(isIsoTime(value.active) ? { active: value.active } : {}), ...(isText(value.stopped_by) ? { stopped_by: value.stopped_by } : {}),
      ...(Array.isArray(value.kept) && value.kept.length > 0 && value.kept.every(isKeptWork) ? { kept: value.kept } : {}),
      ...(steers ? { steers } : {}),
      ...(typeof value.steers_unused === "number" && Number.isInteger(value.steers_unused) && value.steers_unused > 0 ? { steers_unused: value.steers_unused } : {}),
      ...(typeof value.cost_usd === "number" && Number.isFinite(value.cost_usd) && value.cost_usd > 0 ? { cost_usd: value.cost_usd } : {}),
      ...(Array.isArray(value.runs) && value.runs.some(isText) ? { runs: value.runs.filter(isText).slice(-MAX_TASK_RUNS) } : {}),
      ...(isCount(value.sessions) ? { sessions: value.sessions } : {}),
      ...(isCount(value.handoff) ? { handoff: value.handoff } : {}),
      ...(state === "paused" && isPausedBy(value.paused) ? { paused: { by: value.paused.by, at: value.paused.at, reason: value.paused.reason } } : {}),
      ...(budget ? { budget } : {}),
      ...(isCount(value.decisions) ? { decisions: value.decisions } : {}),
      ...(round ? { round } : {}),
      ...(inbox ? { inbox } : {}),
      ...(explore ? { explore } : {}),
      ...(confirm ? { confirm } : {}),
      ...(plan ? { plan } : {}),
      ...(push ? { push } : {}),
      ...(typeof value.harness === "string" && HARNESS_ID.test(value.harness) ? { harness: value.harness } : {}),
      ...(state === "done" && isIsoTime(value.closed) ? { closed: value.closed } : {}),
      // the interpreter's chatter and throttles
      ...validInterpret(value),
    };
  }
  return threads;
}

