/**
 * The control API: `start`, `steer`, `answer`, `stop`, `retry`, `status`, and `pause` and `resume` (`control-pause.ts`)
 * on a task, from a source, the CLI or the web. It decides with the task's table (`task.ts`) and answers accepted,
 * queued or refused, with one sentence a person reads; a refusal names the verb that applies. Each answered call writes
 * one `control` ledger line. A source's `/abox TEXT` is resolved here: the grammar's verb, else what a plain message
 * means in the task's state.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import { renderHelp } from "../run/comments.js";
import { decide, type TaskState, type WaitOn } from "../task.js";
import { admission } from "./admission.js";
import { queueFromMention, workFromMention } from "./control-start.js";
import { AGAIN, answerOn, done, refuseOn, type ControlAnswerKind, type Step } from "./control-step.js";
import { deliveredWhy, NOTHING_TO_STOP, stopFromMention, STOPPED_ANSWERING, stoppedAnswering, stopWithoutRun } from "./control-stop.js";
import type { Deps } from "./deps.js";
import { type Incoming, wordsOf } from "./items.js";
import { disabledText, settle } from "./mentions.js";
import { commandReply } from "./command-reply.js";
import { tasksOf } from "./runstate.js";
import { retryBudgetRefusal, retryFromBox, retryRefusal } from "./control-retry.js";
import { withoutOptions } from "../grammar.js";
import { ownState, pauseFromMention, pauseOn, resumeFromBox, resumeFromMention } from "./control-pause.js";
import { pauserOf } from "./pause.js";
import { steerFromBox } from "./control-steer.js";
import { stopRun } from "./outcome.js";
import { repoFor } from "./context.js";
import type { SkippedSource } from "./cursor.js";
import { answersFromBox, answersFromMention, goRefusal, waitingRound } from "./control-answers.js";
import { confirmReply, confirming } from "./confirm.js";
import { budgetWaitRefusal, planBudgetSpent, waitsOnBudget } from "./budgetwait.js";
import { statusLine } from "./status.js";
import { queueSteer, steerOf } from "./steerqueue.js";
import { isQueued, noteActive, recordOf, resolveThread, threadKey, type ThreadRef } from "./threads.js";
import { stopExplorer } from "./explore.js";
import { closedCommand, closedText, saidBeforeMerge } from "./closed.js";
import { GO_OPTIONS_ELSEWHERE, planModeOf, planRefusal, startsPlan } from "./plan.js";
import { planOverOpen } from "./plan-open.js";
import { approving, revisePlan } from "./plan-revise.js";
import { retryWaitRefusal, retryWaits } from "./plan-retry.js";
import { approvePushFromBox, pushVerb, waitingPush } from "./pushwait.js";
import { approveFromBox, approveFromMention, awaitingApproval, NOTHING_WAITS } from "./approve.js";
// `verbOf` lives beside the check that reads it (stale.ts), out of control.ts's import cycle
export { verbOf } from "./stale.js";
import { verbOf } from "./stale.js";

export type ControlVerb = "start" | "steer" | "answer" | "stop" | "retry" | "status" | "pause" | "resume" | "go" | "plan";

export interface ControlRequest {
  verb: ControlVerb;
  task: ThreadRef | { run: string };
  by: { via: "source" | "cli" | "web"; person?: string };
  /** A retry's or a resume's direction, a steer's text. */
  text?: string;
  /**
   * A resume's `budget`: the USD it adds to the task's budget (1 to 100); `go`'s on a plan: `budget`, `gates`; on a
   * change that waits for its push: `change`, the id its person read (`state-push.ts`).
   */
  options?: { budget?: number; gates?: "phase"; change?: string };
  /** The source's signal, when it came from one: the queue and the 👀 need it. */
  incoming?: Incoming;
}

/** The task as the control API shows it (run-state@1's `tasks` rule: a working task whose run waits shows queued). */
export interface TaskView {
  key: string;
  source: string;
  thread: string;
  repo: string;
  project?: string;
  state: TaskState;
  on?: WaitOn;
  phase?: string;
  run_id?: string;
  position?: number;
  /** The lead's session: its number in the task, its context's tokens and its handoff point. */
  session?: { n: number; tokens: number; point: number };
  /** The task's budget and what it spent (USD). */
  budget?: { limit_usd: number; spent_usd: number };
  /** Who paused the task, when, and why. */
  paused?: { by: string; at: string; reason: string };
  /** The handoffs the task kept. */
  handoffs?: number;
}

export interface ControlAnswer {
  answer: ControlAnswerKind;
  why: string;
  task: TaskView;
  position?: number;
  applied?: "now" | "after-step";
  /** The change a retry corrects (the repo host's id). */
  change?: string;
}

/** The box's `skip` on the control socket: every source's cursor dropped (`cursor.ts`); it names no task. */
export interface SkipRequest {
  verb: "skip";
  by: { via: "cli" | "web" };
}

/** `skip`'s answer: each source whose cursor it dropped, with its last acknowledgement's time (absent: not kept). */
export interface SkipAnswer {
  answer: "done";
  skipped: SkippedSource[];
}


/** The task's view: its record's, by run-state@1's rule (`tasksOf`); `idle` when it has none. */
export function taskViewOf(d: Deps, at: ThreadRef & { repo?: string }, position?: number): TaskView {
  const key = threadKey(at);
  const record = recordOf(d, at);
  const runs = d.store?.list() ?? [];
  const found = record ? tasksOf({ threads: { [key]: record } }, runs, "")[0] : undefined;
  const { since: _since, plan: _plan, ...shown } = found ?? { source: at.source, thread: at.thread, repo: record?.repo ?? at.repo ?? "", state: record?.state ?? "idle", plan: undefined };
  return { key, ...shown, ...(position !== undefined ? { position } : {}) };
}

/** A step's position and a steer's `applied`, for its answer. */
function shownOf(step: Step): Pick<ControlAnswer, "position" | "applied"> {
  return { ...(step.position !== undefined ? { position: step.position } : {}), ...(step.applied !== undefined ? { applied: step.applied } : {}) };
}

/** One `control` ledger line per answered call (the run's id when there is one). */
function noteControl(d: Deps, request: Pick<ControlRequest, "verb" | "by"> & { task?: ControlRequest["task"] }, answer: ControlAnswer): void {
  const named = request.task !== undefined && "run" in request.task ? request.task.run : "";
  d.ledger?.appendEvent({
    run_id: answer.task.run_id ?? named,
    source: answer.task.source,
    thread: answer.task.thread,
    repo: answer.task.repo,
    stage: "control",
    verb: request.verb,
    via: request.by.via,
    ...(request.by.person !== undefined ? { person: request.by.person } : {}),
    answer: answer.answer,
    why: answer.why,
  });
}

/**
 * A source's command on its resolved thread: the verb carried out, the answer shown on the thread. `fromQueue`: a
 * queued start's turn (it routes as the state it left, and one that still waits keeps its place).
 */
export async function controlSource(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread): Promise<Step & { verb: ControlVerb | "help" }> {
  const record = recordOf(d, thread);
  const pending = d.state.data.mentions.pending.findIndex((entry) => entry.source === thread.source && entry.thread === thread.thread);
  const queued = !incoming.fromQueue && pending >= 0;
  // a queued task's message is for its queued start; its turn reads it as the state it left
  const state: TaskState = thread.state === "queued" && !queued ? (record?.queued_from ?? "idle") : queued ? "queued" : thread.state;
  const verb = verbOf(incoming.reserved, state);
  const step = await carry(d, repo, incoming, thread, verb, state, queued ? pending + 1 : null);
  if (!step.held && step.result === "done") {
    const answer: ControlAnswer = { answer: step.answer, why: step.why, task: taskViewOf(d, thread, step.position), ...shownOf(step) };
    if (verb !== "help") noteControl(d, { verb, by: { via: "source", person: incoming.comment.person.name } }, answer);
  }
  return { ...step, verb };
}

async function carry(
  d: Deps,
  repo: RepoConfig,
  incoming: Incoming,
  thread: ResolvedThread,
  verb: ControlVerb | "help",
  state: TaskState,
  position: number | null,
): Promise<Step> {
  const w = wordsOf(d, thread.source);
  const record = recordOf(d, thread);
  if (thread.subject === "foreign-change") return refuseOn(d, incoming, thread, `abox only works on ${w.threads} and on the ${w.changes} it opened itself.`);
  if (verb === "help") return answerOn(d, incoming, thread, renderHelp(d.config.mentions.prefix, w), "The commands were posted.", { kind: "help" });
  // one line, the state and how to follow it: no status lives on the thread
  if (verb === "status") return answerOn(d, incoming, thread, statusLine(d, thread), "The status was posted.", { kind: "status" });
  // a command said before its change merged never claims twice; a closed issue is reopened for a listed person's
  // `PREFIX TEXT`, then goes on as on an idle thread; else refused
  if (saidBeforeMerge(d, incoming, thread)) return refuseOn(d, incoming, thread, closedText(d, thread.source));
  if (!thread.open) {
    const refused = await closedCommand(d, incoming, thread);
    if (refused !== null) return refused;
    state = "idle";
    verb = verbOf(incoming.reserved, state);
  }
  // `plan`, and `go` with its options or on a plan waiting for approval (`plan.ts`)
  const approval = awaitingApproval(d, thread, state);
  const planned = planRefusal(verb, incoming, state, approval ? "approval" : recordOf(d, thread)?.on, d.config.mentions.prefix);
  if (planned !== null) return refuseOn(d, incoming, thread, planned);
  const option = verb === "retry" ? retryBudgetRefusal(incoming.message, d.config.mentions.prefix) : null;
  if (option !== null) return refuseOn(d, incoming, thread, option);
  // a change waiting for its push: `go` pushes it, a message changes it (`pushwait.ts`)
  const push = waitingPush(record, state);
  const pushed = push === undefined ? null : await pushVerb(d, repo, incoming, thread, verb, push);
  if (pushed !== null) return pushed;
  // a plan or a gate waiting for approval: a listed person's `go` approves it (`approve.ts`)
  if (verb === "go" && approval) return approveFromMention(d, repo, incoming, thread);
  // a task waiting on a round: a reply answers it and `go` takes the recommendations (`control-answers.ts`); a closed
  // lead's round resumes the task, a closed triage's re-triages it (below)
  if (verb === "go" || verb === "answer") {
    const answered = await answersFromMention(d, repo, incoming, thread, verb, state);
    if (answered === "retriage") verb = "answer";
    else if (answered !== null) return answered;
    else if (verb === "go") return refuseOn(d, incoming, thread, goRefusal(d.config.mentions.prefix));
  }
  // a task waiting on a confirmation: `PREFIX TEXT` is a yes, a no or neither (a stop still stops it)
  if (confirming(d, thread) && (verb === "answer" || verb === "start" || verb === "steer")) return confirmReply(d, repo, incoming, thread);
  // a paused task's queued resume (its turn) resumes; a plain message on a paused task says how to go on
  if (state === "paused" && verb === "start") {
    if (incoming.fromQueue) return resumeFromMention(d, repo, incoming, thread, state, null);
    return refuseOn(d, incoming, thread, `It is paused. \`${d.config.mentions.prefix} resume\` continues it, and \`${d.config.mentions.prefix} stop\` ends it.`);
  }
  // a task waiting on its budget: its queued resume (its turn) resumes; a plain message says how to go on
  if (state === "waiting" && waitsOnBudget(record) && (verb === "start" || verb === "answer")) {
    if (incoming.fromQueue) return resumeFromMention(d, repo, incoming, thread, state, null);
    return refuseOn(d, incoming, thread, budgetWaitRefusal(d.config.mentions.prefix, record));
  }
  if (verb === "pause") return pauseFromMention(d, incoming, thread, position !== null ? "queued" : state);
  if (verb === "resume") return resumeFromMention(d, repo, incoming, thread, state, position);
  // a stop drops the thread's question, or stops its explorer, then stops the task
  const answering = verb === "stop" && (await stopExplorer(d, thread));
  const run = d.store.forThread(thread.source, thread.thread);
  if (run) {
    if (verb === "stop") return stopFromMention(d, run, incoming, thread);
    if (verb === "retry") return refuseOn(d, incoming, thread, `A run is working on this ${w.thread} now, so there is nothing to retry. Use \`${d.config.mentions.prefix} stop\` to stop it.`);
    // a message for the run in flight: sent to its session, else queued in the task's record
    return d.steer.batchSteer(run, incoming, thread);
  }
  if (verb === "stop") {
    // a queued start taken back; a waiting, paused, review or blocked task cancelled, its work kept
    const stopped = await stopWithoutRun(d, thread, state, position !== null, incoming.comment.person.id);
    if (stopped !== null) return done(await settle(d, incoming), stopped);
    if (answering) return stoppedAnswering(d, incoming);
    return refuseOn(d, incoming, thread, `Nothing is running for this ${w.thread}, so there is nothing to stop.`);
  }
  if (verb === "retry" && "refused" in decide(state, "retry")) return refuseOn(d, incoming, thread, retryRefusal(state, recordOf(d, thread), d.config.mentions.prefix));
  // a retry of a plan that only waits again (for approval, for budget) needs no slot
  const closed = verb === "retry" ? await retryWaitRefusal(d, repo, thread, incoming.message) : null;
  if (closed === "again") return AGAIN;
  if (closed !== null) return refuseOn(d, incoming, thread, closed);
  const waits = verb === "retry" ? await retryWaits(d, thread, state, steerOf({ ...incoming, message: withoutOptions(incoming.message) }), incoming.comment.person.id) : null;
  if (waits !== null) return done(await settle(d, incoming), waits);
  // a plan waiting for approval: a plain message revises it; with the plan's budget used up it waits for budget, and
  // needs no slot
  const revises = (verb === "answer" || verb === "start" || verb === "steer") && approving(d, thread, state);
  if (revises && planBudgetSpent(recordOf(d, thread))) return revisePlan(d, repo, incoming, thread);
  // a message on a queued task: kept for its first session
  if (position !== null && verb === "steer") return queueSteer(d, incoming, thread);
  // a new task's mode, on its record before it queues or claims: `plan`, or `plan_first` never over an open change of
  // an earlier task (`plan-open.ts`)
  const over = startsPlan(d, repo, incoming, thread, verb, state) ? await planOverOpen(d, repo, incoming, thread, verb, state) : null;
  if (over === "again") return AGAIN;
  if (over !== null && over !== "corrects") return refuseOn(d, incoming, thread, over.refused);
  const plans = planModeOf(d, repo, incoming, thread, verb, state, over === "corrects");
  const wait = admission(d, thread.repo, thread);
  if (wait !== null || position !== null) {
    // a queued start whose turn came keeps its place while it still waits
    if (incoming.fromQueue) return { result: "done", answer: "queued", why: "", held: true };
    return queueFromMention(d, incoming, thread, { position: position ?? d.state.data.mentions.pending.length + 1, reason: wait ?? "slots" });
  }
  if (revises) return revisePlan(d, repo, incoming, thread);
  switch (verb) {
    case "answer":
      return workFromMention(d, repo, incoming, thread, "retriage", state);
    case "retry":
      return workFromMention(d, repo, incoming, thread, "retry", state);
    case "steer":
      // a steer on review is a correction; a working task with no run here (its run left it) starts again
      return workFromMention(d, repo, incoming, thread, state === "review" ? "correct" : "claim", state);
    default:
      return workFromMention(d, repo, incoming, thread, plans ? "plan" : "claim", state);
  }
}

/**
 * The one write path. A source's request (`incoming`) is resolved on its thread and shown there; the box's (`cli`,
 * `web`) names a run or a thread (`controlBox`).
 */
export async function control(d: Deps, request: ControlRequest): Promise<ControlAnswer> {
  if (request.incoming !== undefined) {
    const incoming = request.incoming;
    const repo = repoFor(d, incoming.comment.repo);
    const thread = await resolveThread(d, incoming);
    if (!repo) return { answer: "refused", why: `${incoming.comment.repo} is not one of this box's repositories.`, task: taskViewOf(d, thread) };
    // listed, but an admin disabled it: the words a source's refusal gives
    if (!repo.enabled) return { answer: "refused", why: `${disabledText(repo.slug)}.`, task: taskViewOf(d, thread) };
    const step = await controlSource(d, repo, incoming, thread);
    noteActive(d, thread);
    return { answer: step.answer, why: step.why, task: taskViewOf(d, thread, step.position), ...shownOf(step) };
  }
  const answer = await controlBox(d, request);
  return answer ?? { answer: "queued", why: "agentd is busy. It acts on this at its next tick, unless it restarts first.", task: { key: "", source: "", thread: "", repo: "", state: "idle" } };
}

/**
 * A box's request (`cli`, `web`) on a run's task, or on a thread's: `stop` stops its run (with none, the task as a
 * source's stop does), `retry` starts it again (`control-retry.ts`, its text the direction), `steer` sends the text to
 * the run or queues it (`control-steer.ts`), `status` shows it. Null: nothing was answered yet (asked again at the next
 * tick). A retry's queued answer is asked again too: its ledger line waits for the final answer.
 */
export async function controlBox(d: Deps, request: ControlRequest): Promise<ControlAnswer | null> {
  const run = "run" in request.task ? d.store.get(request.task.run) : d.store.forThread(request.task.source, request.task.thread);
  const at = run ?? ("run" in request.task ? d.ledger.runKeys(request.task.run) : request.task);
  const task = at ? taskViewOf(d, at) : { key: "", source: "", thread: "", repo: "", state: "idle" as const };
  let answer: ControlAnswer;
  if (request.verb === "stop") {
    // the thread's question goes first
    const answering = at ? await stopExplorer(d, at) : false;
    // a run whose code was pushed is delivered, not stopped
    if (run?.delivery) answer = { answer: "refused", why: deliveredWhy(d, run), task };
    else if (run) {
      await stopRun(d, run, "admin");
      answer = { answer: "accepted", why: "The run was stopped.", task: taskViewOf(d, run) };
    } else {
      // with no run, as a source's stop: a queued start taken back, a task with no run cancelled (an admin)
      const ref = at ? { source: at.source, thread: at.thread, repo: task.repo } : null;
      const queued = ref !== null && isQueued(d, ref);
      const stopped = ref ? await stopWithoutRun(d, ref, recordOf(d, ref)?.state ?? "idle", queued) : null;
      answer = stopped !== null && ref
        ? { answer: "accepted", why: stopped, task: taskViewOf(d, ref) }
        : answering
          ? { answer: "accepted", why: STOPPED_ANSWERING, task }
          : { answer: "refused", why: NOTHING_TO_STOP, task };
      // the thread hears the stop of its question, as a person's stop says it
      if (stopped === null && answering && ref) await commandReply(d, ref, STOPPED_ANSWERING, undefined);
    }
  } else if (request.verb === "retry") {
    if (!at) {
      answer = { answer: "refused", why: "The run is not in the ledger, so there is nothing to retry.", task };
    } else {
      const repo = "repo" in at && typeof at.repo === "string" ? at.repo : task.repo;
      const done = await retryFromBox(d, { source: at.source, thread: at.thread, repo }, request.by.via === "web" ? "web" : "cli", request.text);
      if (done === null) return null;
      const view = taskViewOf(d, { ...at, repo: task.repo });
      answer = { answer: done.answer, why: done.why, task: view, ...("change" in done && done.change !== undefined ? { change: done.change } : {}) };
      if (answer.answer === "queued") return answer;
    }
  } else if (request.verb === "steer") {
    // a steer goes the way a source's goes: its answer is final, never asked again
    if (!at) answer = { answer: "refused", why: "The run is not in the ledger, so there is nothing to steer.", task };
    else {
      const repo = "repo" in at && typeof at.repo === "string" ? at.repo : task.repo;
      const done = await steerFromBox(d, run, { source: at.source, thread: at.thread, repo }, request.text, request.by.via === "web" ? "web" : "cli");
      answer = { answer: done.answer, why: done.why, task: taskViewOf(d, { ...at, repo }), ...(done.applied !== undefined ? { applied: done.applied } : {}) };
    }
  } else if (request.verb === "go") {
    // the box's approval of a plan or a gate; else, as a source's go, a round's recommended answers
    // (`control-answers.ts`); a busy slot's queued answer is asked again
    const ref = at ? { source: at.source, thread: at.thread, repo: "repo" in at && typeof at.repo === "string" ? at.repo : task.repo } : null;
    const state = ref ? ownState(d, ref) : "idle";
    const via = request.by.via === "web" ? "web" : "cli";
    const approval = ref !== null && awaitingApproval(d, ref, state);
    const push = ref !== null ? waitingPush(recordOf(d, ref), state) : undefined;
    const options = request.options?.budget !== undefined || request.options?.gates !== undefined;
    if (!ref || (!approval && push === undefined && waitingRound(d, ref, state) === undefined)) answer = { answer: "refused", why: NOTHING_WAITS, task };
    // an approval of a change that waits no more approves nothing else
    else if (push === undefined && request.options?.change !== undefined) answer = { answer: "refused", why: NOTHING_WAITS, task };
    else if (!approval && options) answer = { answer: "refused", why: GO_OPTIONS_ELSEWHERE, task };
    else {
      const done = push !== undefined ? await approvePushFromBox(d, ref, push, via, request.options?.change) : approval ? await approveFromBox(d, ref, via, request.options ?? {}) : await answersFromBox(d, ref, via);
      if (done === null) return null;
      answer = { answer: done.answer, why: done.why, task: taskViewOf(d, ref) };
      if (answer.answer === "queued") return answer;
    }
  } else if (request.verb === "status") {
    answer = { answer: "accepted", why: `The task is ${task.state}.`, task };
  } else if (request.verb === "pause" || request.verb === "resume") {
    if (!at) answer = { answer: "refused", why: `The run is not in the ledger, so there is nothing to ${request.verb}.`, task };
    else {
      const repo = "repo" in at && typeof at.repo === "string" ? at.repo : task.repo;
      const ref = { source: at.source, thread: at.thread, repo };
      const done = request.verb === "pause"
        ? await pauseOn(d, ref, ownState(d, ref), pauserOf(undefined))
        : await resumeFromBox(d, ref, request.by.via === "web" ? "web" : "cli", request.text, request.options?.budget);
      if (done === null) return null;
      answer = { answer: done.answer, why: done.why, task: taskViewOf(d, ref) };
      // a resume that waits for a slot is asked again: its ledger line waits for the final answer
      if (request.verb === "resume" && answer.answer === "queued") return answer;
    }
  } else {
    answer = { answer: "refused", why: `A ${request.verb} comes from the task's thread. Comment there.`, task };
  }
  noteControl(d, request, answer);
  return answer;
}
