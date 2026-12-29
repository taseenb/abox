/**
 * Owner of the thread state (`state.threads`, keyed `SOURCE:THREAD`) and of `last_repo`. None of these functions
 * saves: the caller saves once.
 *
 * A thread's state is the core's; its source only shows it. Every change goes through `setState` (sent once);
 * `adopt` takes the channel's state as the core's (an admin's hand), sending nothing. A followed thread has `rounds`
 * or an open change (in `changes`, the record's one shape); the prune and the terminal-change reconciliation read only
 * those, in following order.
 */
import type { Change, TaskState } from "../contracts.js";
import type { ActiveRun, CompletedPull, ThreadRecord } from "../state.js";
import { spendsPlanBudget } from "../state-plan.js";
import { MAX_TASK_RUNS, waitOf, type TaskBudget } from "../state-threads.js";
import { changesOf, endChange, endedChanges, putChange, type ChangeEnd, type MemberChange } from "../state-changes.js";
import { allows, type TaskEvent } from "../task.js";
import { recordedUnit } from "../units.js";
import { errorMessage, nowIso } from "../util.js";
import type { ResolvedThread } from "../route.js";
import type { Deps } from "./deps.js";
import { eventsOf, threadOf, type Incoming } from "./items.js";
import { endSteers } from "./steerrecord.js";
import { removeHandoffs } from "./handoffs.js";
import { removeDecisions } from "./decisions.js";

export interface ThreadRef {
  source: string;
  thread: string;
}

/** A source's name holds no `:`. */
export function threadKey(at: ThreadRef): string {
  return `${at.source}:${at.thread}`;
}

/** A key (`threadKey`) as its thread. */
export function refOfKey(key: string): ThreadRef {
  const at = key.indexOf(":");
  return { source: key.slice(0, at), thread: key.slice(at + 1) };
}

export function recordOf(d: Deps, at: ThreadRef): ThreadRecord | undefined {
  return d.state.data.threads[threadKey(at)];
}

/** Whether a command of this thread waits for a slot. */
export function isQueued(d: Deps, at: ThreadRef): boolean {
  return d.state.data.mentions.pending.some((entry) => entry.source === at.source && entry.thread === at.thread);
}

/** A thread the core follows: rounds run, or a change of its own still open (a project's: any member's). */
export function followed(record: ThreadRecord | undefined): boolean {
  if (record === undefined) return false;
  return record.rounds > 0 || changesOf(record).some((member) => member.change !== undefined && member.ended === undefined);
}

/** The thread's repository, or one of its project's members with a change or a branch recorded. */
function inRepo(record: ThreadRecord, repo: string): boolean {
  return record.repo === repo || changesOf(record).some((member) => member.repo === repo);
}

/** The threads the core follows in `repo` (a project's thread: in each member it recorded), in the order it began to follow them. */
export function followedThreads(d: Deps, repo: string): ThreadRef[] {
  return Object.entries(d.state.data.threads)
    .filter(([key, record]) => key.includes(":") && inRepo(record, repo) && followed(record))
    .map(([key]) => refOfKey(key));
}

/** The threads whose record `want` picks. */
export function threadsWhere(d: Deps, want: (record: ThreadRecord) => boolean): ThreadRef[] {
  return Object.entries(d.state.data.threads).filter(([key, record]) => key.includes(":") && want(record)).map(([key]) => refOfKey(key));
}

/**
 * A recorded branch is the change's head (in the change's repository, when the caller knows it: a plain thread's own,
 * named in any case), or a recorded change is the change.
 */
function memberOf(record: ThreadRecord, change: Pick<Change, "id" | "head"> & { repo?: string }): boolean {
  const plain = record.project === undefined;
  const inRepoOf = (repo: string): boolean =>
    change.repo === undefined || (plain ? repo.toLowerCase() === change.repo.toLowerCase() : repo === change.repo);
  return changesOf(record).some((member) => (member.branch === change.head && inRepoOf(member.repo)) || member.change === change.id);
}

/**
 * The thread an agent's change is for: the one that recorded its branch or change (a project's: a member's), else the
 * host's word. `repo`: the change's repository, when the caller knows it.
 */
export function threadOfChange(d: Deps, source: string, change: Pick<Change, "id" | "head" | "thread"> & { repo?: string }): ThreadRef | null {
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (!key.startsWith(`${source}:`)) continue;
    if (record.completed?.change === change.id || memberOf(record, change)) return refOfKey(key);
  }
  return change.thread ? { source, thread: change.thread } : null;
}

/** The thread's record, made idle when it has none; a ref that names its repository records it (a run's, a thread's). */
export function ensure(d: Deps, at: ThreadRef & { repo?: string }): ThreadRecord {
  const key = threadKey(at);
  const threads = d.state.data.threads;
  threads[key] ??= { state: "idle", rounds: 0 };
  if (at.repo && threads[key].repo === undefined) threads[key].repo = at.repo;
  return threads[key];
}

/**
 * A thread the core begins to follow goes last (a dropped and reclaimed one restarts its place) and records its
 * repository; a followed thread's stays (a later event never rewrites the task's origin).
 */
function follow(d: Deps, at: ThreadRef & { repo: string }): ThreadRecord {
  const key = threadKey(at);
  const threads = d.state.data.threads;
  const record = ensure(d, at);
  if (!followed(record)) {
    delete threads[key];
    threads[key] = record;
    record.repo = at.repo;
  }
  return record;
}

/** The events that start a new run of a task: its budget is set for it (`startBudget`; a resume carries it). */
const FRESH_BUDGET: readonly TaskEvent[] = ["claim", "start", "retry", "answer", "correct", "revision"];

/**
 * A new run's budget: the run's cap afresh. A task whose approved plan is not done goes on with the approved budget,
 * less the cap it hit: its phases, and their retries, never cost more than a person approved.
 */
function startBudget(record: ThreadRecord, cap: number): TaskBudget {
  const { plan, budget } = record;
  if (!spendsPlanBudget(plan) || budget === undefined) return { limit_usd: cap, spent_usd: 0 };
  return { limit_usd: budget.limit_usd, spent_usd: budget.spent_usd };
}

export interface StateChange {
  /** The state the change takes the thread out of: its own by default; null for none (`TriggerSource.status`). */
  from?: TaskState | null;
  /** It takes back a start that did not begin. */
  undo?: boolean;
  /** The run it is about (a `working` thread's: the run holding it). */
  run_id?: string;
}

/**
 * The thread's new state, sent once (none for no change), by `event` (`task.ts`'s table). A change the table does not
 * have is logged and still made: a bug never stops a run. A failed send backs off or is logged; never fatal.
 */
export async function setState(d: Deps, at: ThreadRef, event: TaskEvent, state: TaskState, change: StateChange = {}): Promise<void> {
  const record = ensure(d, at);
  const thread = at.thread;
  const from = change.from === undefined ? record.state : change.from;
  if (from === state && change.undo !== true) return;
  const left = from ?? record.state;
  if (!allows(left, event, state)) d.log({ level: "warn", msg: "a task's change is not in its table", thread, from: left, event, state });
  const was = record.state;
  record.state = state;
  // a new run of the task (a start, a retry, an answer, a correction) gets its budget (`startBudget`); a resume carries
  // it (`daemon/budgetwait.ts`)
  const cap = d.config?.limits?.max_cost_per_run_usd;
  if (state === "working" && change.undo !== true && FRESH_BUDGET.includes(event) && cap !== undefined) record.budget = startBudget(record, cap);
  // a queued task keeps the state it left (its start taken back goes there); a later end forgets it
  if (event === "queue") record.queued_from = left === "queued" ? (record.queued_from ?? "idle") : left === "working" ? "idle" : left;
  else if (state !== "queued" && state !== "working") delete record.queued_from;
  // a cancelled task keeps who stopped it (`noteStopper`): the stop's reply and a retry's prompt read it
  if (state !== "cancelled") delete record.stopped_by;
  if (state !== "paused") delete record.paused;
  if (state !== "done") delete record.closed;
  // the plan's own block ("not written") holds only while the task is blocked
  if (state !== "blocked") delete record.plan?.unwritten;
  // a phase that waits for budget is forgotten once its resume runs, or a stop ends the wait; a pause keeps it: the
  // resume still opens the phase from its prompt
  if (state !== "waiting" && state !== "queued" && state !== "paused") delete record.plan?.retried;
  // a change waiting for a yes or a no goes with the task's end, and a held one when the task leaves its hold
  if (state === "cancelled" || state === "done" || state === "idle" || (record.confirm?.held === true && state !== "waiting" && state !== "queued")) delete record.confirm;
  // a change waits for its push only while the task waits for it, or pushes it
  if (state !== "waiting" && state !== "queued" && state !== "working") delete record.push;
  // a lead's owed resume holds only while the task waits for it (a stop or a retry forgets it)
  if (state !== "waiting" && state !== "queued" && state !== "working") delete record.round?.owed;
  // a delivery pushed the kept work: the task no longer resumes from it
  if (event === "deliver") delete record.kept;
  // an end drops the steers still queued: the end's comment says how many
  endSteers(d, at, record, change.run_id ?? record.run_id);
  if (state === "working" && change.run_id) record.run_id = change.run_id;
  else delete record.run_id;
  entered(d, at, record, was);
  try {
    await eventsOf(d, at.source).status({
      thread,
      state,
      ...(change.run_id ? { run_id: change.run_id } : {}),
      ...(from !== null ? { from } : {}),
      ...(change.undo ? { undo: true } : {}),
    });
  } catch (error) {
    if (d.backoff.noteHostFailure("label update", error)) return;
    d.log({ level: "warn", msg: "could not show the thread's state", thread, state, error: errorMessage(error) });
  }
}

/** A record's state set from `was`: what it waits on, since when, and run-state@1's `task` moment. */
function entered(d: Deps, at: ThreadRef, record: ThreadRecord, was: TaskState): void {
  if (record.state === "waiting") record.on = waitOf(record);
  else delete record.on;
  if (record.state === was) return;
  record.since = nowIso();
  // (a unit test's partial deps may hold no store and no moments)
  const run = d.store?.forThread(at.source, at.thread);
  d.moments?.task({ source: at.source, thread: at.thread, repo: run?.repo ?? record.repo ?? "" }, record.state, was, record.run_id ?? run?.run_id);
}

/** The state a claim's start goes back to when it does not begin: the thread's own (a working one's run is gone). */
export function restOf(d: Deps, at: ThreadRef): TaskState {
  const state = recordOf(d, at)?.state ?? "idle";
  return state === "working" ? "idle" : state;
}

/**
 * The channel's state (an admin's hand) taken as the core's, nothing sent: the table's state for it (a hand's
 * `waiting` waits on answers; a queue the hand did not make is not kept).
 */
export function adopt(d: Deps, at: ThreadRef, state: TaskState): void {
  const record = ensure(d, at);
  const was = record.state;
  record.state = state === "queued" ? "working" : state;
  delete record.queued_from;
  delete record.run_id;
  delete record.stopped_by;
  // a change that waited for its push is an earlier task's now: no later go may push it
  if (state !== "waiting") delete record.push;
  entered(d, at, record, was);
}

/**
 * A claim's triage (a plain or a project task's): its rounds, its unit, and its run's branch as its repository's entry
 * in `changes`. A change recorded before is the previous run's and goes; a project's member changes that ended stay
 * until the task's verdict.
 */
export function noteClaim(d: Deps, at: ThreadRef & { repo: string; project?: string }, rounds: number, branch: string): void {
  const fresh = !followed(recordOf(d, at));
  const record = follow(d, at);
  // a new task's unit is its claim's: a project an earlier task left on the record goes (a project claim sets its own)
  if (fresh) delete record.project;
  if (at.project !== undefined) record.project = at.project;
  // the unit the claim took, in step with `project`
  record.unit = recordedUnit({ repo: at.repo, project: record.project });
  record.rounds = rounds;
  delete record.push;
  keepEnds(record);
  putChange(record, { repo: at.repo, branch });
}

/** The record's member changes cut to those that ended (none: the field goes). */
function keepEnds(record: ThreadRecord): void {
  const ends = endedChanges(record);
  if (ends.length > 0) record.changes = ends;
  else delete record.changes;
}

/** A project member's change ended: its end on the thread's entry; false when not recorded or known already. */
export function noteMemberEnded(d: Deps, at: ThreadRef, repo: string, change: string, ended: ChangeEnd): boolean {
  const record = recordOf(d, at);
  return record !== undefined && endChange(record, repo, change, ended);
}

/** A project run's member branch or change, upserted by repository into the record's `changes`, its only copy. */
export function noteMemberChange(d: Deps, at: ThreadRef & { repo: string; project: string }, member: MemberChange): void {
  const record = follow(d, at);
  // the project recorded at the claim stays
  record.project ??= at.project;
  putChange(record, member);
}

/**
 * A delivery's changes on the thread (a flat unit's one, a nested unit's members), each its repository's entry on the
 * branch; false when every one was known.
 */
export function noteChanges(d: Deps, at: ThreadRef & { repo: string; project?: string }, branch: string, changes: ReadonlyArray<{ repo: string; change: string }>): boolean {
  const known = changesOf(recordOf(d, at) ?? {});
  const missing = changes.filter((entry) => !known.some((was) => was.repo === entry.repo && was.change === entry.change && was.branch === branch));
  if (missing.length === 0) return false;
  const record = follow(d, at);
  // the project recorded at the claim stays
  if (at.project !== undefined) record.project ??= at.project;
  for (const entry of missing) putChange(record, { repo: entry.repo, branch, change: entry.change });
  return true;
}

/** The agent's change for a plain thread (a delivery, a correction) and its branch, as its repository's entry. */
export function noteChange(d: Deps, at: ThreadRef & { repo: string }, change: string, branch: string): void {
  const known = changesOf(recordOf(d, at) ?? {}).find((entry) => entry.repo === at.repo);
  if (known?.change === change && known.branch === branch) return;
  putChange(follow(d, at), { repo: at.repo, branch, change });
}

/**
 * The thread closed, its change ended or its questions were released: the core holds nothing for it any more. A
 * project's member changes that ended stay until the task's verdict; `verdict`: this is it (the thread closed, its
 * changes ended), they go.
 */
export function dropThread(d: Deps, at: ThreadRef, options: { verdict?: boolean } = {}): void {
  const key = threadKey(at);
  const record = d.state.data.threads[key];
  if (!record) return;
  const kept = options.verdict === true ? [] : endedChanges(record);
  // a `done` task stays engaged until its thread closes (`closed.ts` marks it)
  const engagedDone = record.state === "done" && record.closed === undefined;
  if (record.completed === undefined && kept.length === 0 && !engagedDone) {
    delete d.state.data.threads[key];
    removeHandoffs(d, at);
    removeDecisions(d, at);
    return;
  }
  record.rounds = 0;
  delete record.active;
  // the kept work is forgotten; its branch stays in the clone until a prepare of that name resets it
  delete record.kept;
  if (options.verdict === true) delete record.changes;
  else keepEnds(record);
}

/**
 * The thread's polling clock restarts (`polling.ts`): an abox message a person may answer was posted on it, or a listed
 * person's signal came. Only a thread the core keeps a record of: none is made for it. A thread without one may be a
 * change's conversation: its id is the change's, as the core's replies on a change name it (outcome.ts); the record
 * whose `changes` hold that change (in `repo`, when given) is the one restarted.
 */
export function noteActive(d: Deps, at: ThreadRef & { repo?: string }): void {
  const record = recordOf(d, at) ?? recordOfChange(d, at);
  if (record !== undefined) record.active = new Date(d.now()).toISOString();
}

/** The record of `at.source` whose `changes` hold the change `at.thread` names (in `at.repo`, when given); no source call. */
function recordOfChange(d: Deps, at: ThreadRef & { repo?: string }): ThreadRecord | undefined {
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (!key.startsWith(`${at.source}:`)) continue;
    const held = changesOf(record).some((member) =>
      member.change === at.thread && (at.repo === undefined || member.repo.toLowerCase() === at.repo.toLowerCase()));
    if (held) return record;
  }
  return undefined;
}

/** A task that was only queued ended (its start taken back): a record left with nothing in it goes. */
export function dropBare(d: Deps, at: ThreadRef): void {
  const key = threadKey(at);
  const record = d.state.data.threads[key];
  if (record?.state === "idle" && !followed(record) && record.completed === undefined && Object.keys(record).every((field) => field === "state" || field === "rounds")) {
    delete d.state.data.threads[key];
  }
}

/** The thread's change ended (it is remembered: never announced twice, a merged one never runs again). */
export function noteCompleted(d: Deps, at: ThreadRef, completed: CompletedPull): void {
  ensure(d, at).completed = completed;
}

export function noteRepoStarted(d: Deps, slug: string): void {
  d.state.data.last_repo = slug;
}

export function lastRepo(d: Deps): string | null {
  return d.state.data.last_repo;
}

/** The thread an item is on, for routing; a differing channel state (an admin's hand) is adopted here. */
export async function resolveThread(d: Deps, incoming: Incoming): Promise<ResolvedThread> {
  const source = incoming.item.source;
  const context = await eventsOf(d, source).context({ thread: incoming.item.thread, comments: false });
  const found = context.change ? originOf(d, source, context.change) : null;
  // a fork's change, or one whose head is not a branch the origin recorded (a project's: any member's), is not that
  // thread's (a stale record)
  const origin = found && !context.fork && context.head !== undefined && recordedBranch(recordOf(d, found), context.head) ? found : null;
  if (origin && context.change) return resolveOrigin(d, incoming, origin, context.change);
  // another member's change of a project's task: its branch names the origin, which the source cannot map
  const foreign = context.foreign === true && !context.fork ? context.change : undefined;
  const head = context.head !== undefined ? { head: context.head } : {};
  const member = foreign ? memberThreadOf(d, source, { id: foreign, repo: incoming.comment.repo, ...head }) : null;
  if (member && foreign) return resolveMember(d, member, foreign);
  const canonical = { source, thread: context.thread ?? incoming.item.thread, repo: incoming.comment.repo };
  const own = recordOf(d, canonical)?.state ?? "idle";
  const thread = threadOf(incoming.item, channelOf(recordOf(d, canonical), context), own, d.store.forThread(canonical.source, canonical.thread) !== null);
  if (thread.subject !== "foreign-change" && thread.state !== own) {
    adopt(d, canonical, thread.state);
    d.log({ level: "info", msg: "the thread's state as its channel shows it is taken as the admin's", thread: canonical.thread, state: own, shown: thread.state });
  }
  return thread;
}

/**
 * The context a record's state is read against: a record marked closed takes no state from its channel (a mark left on
 * the closed thread is no admin's hand; adopted, it kept `closed` beside a state the prune never asks).
 */
function channelOf<T extends { shown?: TaskState }>(record: ThreadRecord | undefined, context: T): T {
  if (record?.closed === undefined || context.shown === undefined) return context;
  const { shown: _left, ...rest } = context;
  return rest as T;
}

function recordedBranch(record: ThreadRecord | undefined, head: string): boolean {
  return record !== undefined && changesOf(record).some((member) => member.branch === head);
}

/** Another source's thread that recorded `change` as its own: items on that change belong to it; else null. */
export function originOf(d: Deps, source: string, change: string): ThreadRef | null {
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (key.startsWith(`${source}:`)) continue;
    if (changesOf(record).some((member) => member.change === change)) return refOfKey(key);
  }
  return null;
}

/**
 * The source's project thread whose recorded member changes hold `change` (its repository and id, or its recorded
 * branch in that repository); null for none.
 */
export function memberThreadOf(d: Deps, source: string, change: { id: string; repo: string; head?: string }): (ThreadRef & { repo: string }) | null {
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (!key.startsWith(`${source}:`) || record.project === undefined || record.changes === undefined) continue;
    const held = record.changes.some(
      (entry) => entry.repo === change.repo && (entry.change === change.id || (change.head !== undefined && entry.branch === change.head)),
    );
    if (held) return { ...refOfKey(key), repo: record.repo ?? change.repo };
  }
  return null;
}

/** An item on a member's change, routed as its project thread's own change (replies on the thread). */
async function resolveMember(d: Deps, at: ThreadRef & { repo: string }, change: string): Promise<ResolvedThread> {
  const context = await eventsOf(d, at.source).context({ thread: at.thread, comments: false });
  const own = recordOf(d, at)?.state ?? "idle";
  const item = { source: at.source, repo: at.repo, thread: at.thread, thread_short: context.thread_short ?? at.thread, reply_to: at.thread };
  const thread = threadOf(item, { ...channelOf(recordOf(d, at), context), change, foreign: false }, own, d.store.forThread(at.source, at.thread) !== null);
  if (thread.state !== own) adopt(d, at, thread.state);
  return { ...thread, thread: at.thread };
}

/** An item routed as another source's thread (replies there), `via` the change it was said on. */
async function resolveOrigin(d: Deps, incoming: Incoming, origin: ThreadRef, change: string): Promise<ResolvedThread> {
  const context = await eventsOf(d, origin.source).context({ thread: origin.thread, comments: false });
  const at = { ...origin, repo: incoming.comment.repo };
  const own = recordOf(d, at)?.state ?? "idle";
  const item = { source: origin.source, repo: at.repo, thread: origin.thread, thread_short: origin.thread, reply_to: origin.thread };
  const thread = threadOf(item, { ...channelOf(recordOf(d, at), context), change, foreign: false }, own, d.store.forThread(origin.source, origin.thread) !== null);
  if (thread.state !== own) adopt(d, at, thread.state);
  return { ...thread, thread: origin.thread, via: change };
}

/** The task's record keeps the run: its cost added, its id among the last `MAX_TASK_RUNS`. */
export function noteRunEnded(d: Deps, active: ActiveRun): void {
  // (a test's fake holds no state)
  const record = d.state?.data.threads?.[threadKey(active)];
  if (!record) return;
  const cost = (record.cost_usd ?? 0) + (active.cost_usd ?? 0);
  if (cost > 0) record.cost_usd = cost;
  if (!(record.runs ?? []).includes(active.run_id)) record.runs = [...(record.runs ?? []), active.run_id].slice(-MAX_TASK_RUNS);
}

/** The kept work forgotten (`repo`: that repository's alone): a new task starts over, a pushed one goes on from its branch. */
export function forgetKept(d: Deps, at: ThreadRef, repo?: string): void {
  const record = recordOf(d, at);
  if (record?.kept === undefined) return;
  const others = repo === undefined ? [] : record.kept.filter((entry) => entry.repo !== repo);
  if (others.length > 0) record.kept = others;
  else delete record.kept;
  d.state.save();
}
