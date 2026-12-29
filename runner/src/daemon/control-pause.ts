/**
 * The `pause` and `resume` verbs, from a source's thread, the CLI and the web. A pause on a build or a correction asks
 * its lead to hand off (`pause.ts`); in a step it waits for the step's end; on a queued or a waiting task it pauses at
 * once. A resume on a paused task starts a new run of it: prepared from the kept branch (the retry's path), no triage,
 * a lead session whose first prompt is the next prompt from the latest handoff, a new direction above it: a correction
 * of abox's change when the thread has it open (the retry's rule), else a build. A busy slot queues it. A task paused
 * while its plan waited for approval goes back to that wait, with no run; words revise the plan. Each verb refused
 * elsewhere names the verb that applies.
 */
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import { baseModelStrings, type RepoConfig } from "../config.js";
import { QUEUE_REASONS, type ResolvedThread } from "../route.js";
import { renderAnswers } from "../run/decisions-prompt.js";
import { buildHandoffPrompt, directionSection } from "../run/handoff-prompt.js";
import type { ThreadView } from "../run/prompts.js";
import type { Verdict } from "../run/verdict.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { TaskState } from "../task.js";
import { withoutOptions } from "../grammar.js";
import { errorMessage, redact, truncate } from "../util.js";
import { pushWaitRefusal } from "../run/held-text.js";
import { admission } from "./admission.js";
import { runChecksGate } from "./checksgate.js";
import { enabledRepo, hostUnread, models, secrets, workspaceOfRun } from "./context.js";
import { queueFromMention, triggerFor } from "./control-start.js";
import { AGAIN, done, refuseOn, type ControlAnswerKind, type Step } from "./control-step.js";
import { deliveredWhy } from "./control-stop.js";
import type { Deps } from "./deps.js";
import { readHandoff } from "./handoffs.js";
import { rotationOf } from "./handoffpoint.js";
import { type Incoming, ledgerKeys, MAX_TRIGGER_MESSAGE, threadContext } from "./items.js";
import { dequeue, settle } from "./mentions.js";
import { findAgentPull, startCorrection, type AgentChange } from "./correction.js";
import { askPause, confirmRefusal, noneHandoff, pauseRun, pauseTask } from "./pause.js";
import { addedUSD, budgetWaitRefusal, raiseBudget, resumeBudgetRefusal, waitsOnBudget } from "./budgetwait.js";
import { runTimeoutMs } from "./project-run.js";
import { beginTurn } from "./session.js";
import { resumedReply } from "./command-reply.js";
import { steerSection } from "./steerqueue.js";
import { decisionsSection, readDecisions } from "./decisions.js";
import { isQueued, recordOf, setState, type ThreadRef } from "./threads.js";
import { startTriage, type ThreadStart } from "./triage.js";
import { draftClosedText, draftRefusal, needsDraft, noDraftText, resumedPhase, resumedRevision, resumedWait, resumesWait, retriedChange, retriedStage, REVISING } from "./plan-retry.js";
import { openPlanResumed, planningDir } from "./plan.js";

export interface VerbOutcome {
  answer: ControlAnswerKind;
  why: string;
}

const refused = (why: string): VerbOutcome => ({ answer: "refused", why });

/** A pause refused in a state: the verb that applies there. */
function pauseRefusal(state: TaskState, p: string): string {
  switch (state) {
    case "paused":
      return `It is paused already. \`${p} resume\` continues it.`;
    case "review":
      return `It is in review. A comment starts a correction, and \`${p} stop\` ends the task.`;
    case "blocked":
      return `It is blocked, so there is nothing to pause. \`${p} retry\` runs it again.`;
    case "cancelled":
      return `It is stopped, so there is nothing to pause. \`${p} retry\` continues it.`;
    default:
      return "Nothing is running here, so there is nothing to pause.";
  }
}

/** A resume refused in a state: the verb that applies there. */
function resumeRefusal(state: TaskState, p: string): string {
  switch (state) {
    case "working":
    case "queued":
      return `It is not paused: it is working. Comment \`${p}\` with a message for the agent, or \`${p} pause\` to pause it.`;
    case "waiting":
      return "It is not paused: it waits for answers. Reply to answer.";
    case "review":
      return `It is in review. A comment starts a correction, and \`${p} stop\` ends the task.`;
    case "blocked":
    case "cancelled":
      return `It is not paused. \`${p} retry\` runs it again.`;
    default:
      return `Nothing is paused here. Comment \`${p}\` with a request to start a task.`;
  }
}

const waitsOnConfirm = (d: Deps, at: ThreadRef, state: TaskState): boolean => state === "waiting" && recordOf(d, at)?.on === "confirm";

/** `pause` on a task: `by` the person's id (none: an admin); `state` the task's own (a queued entry's `queued`). */
export async function pauseOn(d: Deps, at: ThreadRef, state: TaskState, by: string): Promise<VerbOutcome> {
  const p = d.config.mentions.prefix;
  if (waitsOnConfirm(d, at, state)) return refused(confirmRefusal(p));
  // a task waiting on its budget holds no run: a resume with budget continues it
  const record = state === "waiting" ? recordOf(d, at) : undefined;
  if (waitsOnBudget(record)) return refused(budgetWaitRefusal(p, record));
  if (record?.on === "push") return refused(pushWaitRefusal(p));
  const run = d.store.forThread(at.source, at.thread);
  if (run) {
    if (run.delivery) return refused(deliveredWhy(d, at));
    if (run.pause !== undefined) return { answer: run.pause.step ? "queued" : "accepted", why: "A pause was asked already. The task pauses after it hands off." };
    // a run waiting for another holds no session and no slot: it pauses at once
    if (run.phase === "waiting") {
      run.pause = { by, at: new Date(d.now()).toISOString() };
      await pauseRun(d, run, "person");
      return { answer: "accepted", why: "The task was paused." };
    }
    const how = await askPause(d, run, by);
    return how === "asked"
      ? { answer: "accepted", why: "The task pauses after it hands off." }
      : { answer: "queued", why: "The task pauses after this step." };
  }
  if (state === "queued") {
    dequeue(d, (entry) => entry.source === at.source && entry.thread === at.thread);
    await pauseTask(d, at, "queued", by);
    return { answer: "accepted", why: "The task was paused. Its queued start was dropped." };
  }
  if (state === "waiting") {
    await pauseTask(d, at, "waiting", by);
    return { answer: "accepted", why: "The task was paused." };
  }
  return refused(pauseRefusal(state, p));
}

/** A resume's direction: its text without the options, capped and masked as a steer's. */
export function directionOf(d: Deps, text: string | undefined): string {
  return redact(truncate(withoutOptions(text ?? ""), MAX_TRIGGER_MESSAGE), secrets(d));
}

/** The verdict a resumed build keeps (a recovery's build prompt reads it): the handoff's goal and next steps. */
function verdictOf(handoff: Handoff): Verdict {
  return { actionable: true, confidence: 1, summary: handoff.goal, reason: "resumed from a handoff", questions: [], plan: handoff.next, risk: "medium", question: false };
}

/** What a resumed session's first prompt holds above the handoff: a person's new direction, or the answers to a round. */
type Direction = { by?: string; text: string } | { answers: string };

/**
 * The resumed run's lead session (a build's, or a correction's of `change`, which delivers to it): the kept work taken,
 * the checks gate, the first session from the latest handoff.
 */
async function openResumed(d: Deps, active: ActiveRun, repo: RepoConfig, direction: Direction, change?: AgentChange): Promise<void> {
  // the tree holds the kept work now; the task keeps naming it until a delivery or a new task, so a second pause on a
  // clean tree still resumes from it
  const handoff = readHandoff(d, active)?.fields ?? noneHandoff(d, active);
  if (change === undefined) active.verdict = verdictOf(handoff);
  const checks = await runChecksGate(d, active);
  await beginTurn(d, active, {
    phase: change === undefined ? "building" : "correcting",
    agent: "lead",
    directory: workspaceOfRun(d, active),
    title: change === undefined ? `abox build ${active.thread} (resumed)` : `abox correction ${active.thread} ${change.number !== undefined ? `#${change.number}` : change.id} (resumed)`,
    model: models(d, active).lead,
    timeoutMs: runTimeoutMs(d, active, repo),
    builders: true,
    rotates: true,
    prompt: () => {
      const steers = steerSection(d, active);
      const session = rotationOf(active)?.n ?? 1;
      return {
        text: buildHandoffPrompt({
          task: active.thread, session, max: d.config.limits.max_sessions, checks: checks.text, steers: steers.text,
          ...("answers" in direction ? { answers: direction.answers } : { direction }), decisions: decisionsSection(d, active), handoff,
        }),
        taken: steers.taken,
      };
    },
    ledger: (session) => ({
      ...ledgerKeys(active),
      stage: change === undefined ? "build_started" : "correction_started",
      session,
      resumed: true,
      ...(change !== undefined ? { change: change.id } : {}),
      model: baseModelStrings(models(d, active)).lead,
      branch: active.branch,
      checks: checks.pass ? "pass" : "fail",
    }),
  });
}

/** The answers of a closed round whose resume is owed, as a prompt's section; undefined: none. */
function owedAnswers(d: Deps, at: ThreadRef): string | undefined {
  const round = recordOf(d, at)?.round;
  return round?.owed === true ? renderAnswers(readDecisions(d, at), round.n) : undefined;
}

/** Whether a task in `state` resumes: a paused one, or one waiting on its budget. */
function resumable(d: Deps, at: ThreadRef, state: TaskState): boolean {
  return state === "paused" || (state === "waiting" && waitsOnBudget(recordOf(d, at)));
}

/** Why a resume is refused before its slot is asked for: its state, else its budget (the day's cap first); else null. */
function resumeRefused(d: Deps, at: ThreadRef, state: TaskState, text: string | undefined, add: number | undefined): string | null {
  if (waitsOnConfirm(d, at, state)) return confirmRefusal(d.config.mentions.prefix);
  if (state === "waiting" && recordOf(d, at)?.on === "push") return pushWaitRefusal(d.config.mentions.prefix);
  if (!resumable(d, at, state)) return draftClosedText(d, at) ?? resumeRefusal(state, d.config.mentions.prefix);
  return resumeBudgetRefusal(d, at, text, add, !resumesWait(d, at, state, text));
}

/**
 * `resume` on a paused task, or one waiting on its budget (`budget=+N` raises it): a new run, no triage. `start`: the
 * thread's facts for the run; `trigger`: the request's. `retry`: the source or the host waits (asked again). The caller
 * checked the slot (a busy one queues it).
 */
export async function resumeOn(
  d: Deps,
  repo: RepoConfig,
  start: ThreadStart,
  state: TaskState,
  by: { person?: string; text?: string; budget?: number; trigger: RunTrigger; answers?: string; held?: true },
): Promise<VerbOutcome | "retry"> {
  // a closed round's resume (`control-answers.ts`) or a held run's after a yes or a no (`confirm.ts`): no verb, no
  // budget added; only the day's cap holds it
  const verb = by.answers === undefined && by.held !== true;
  const why = !verb ? resumeBudgetRefusal(d, start, undefined, undefined) : resumeRefused(d, start, state, by.text, by.budget);
  if (why !== null) return refused(why);
  if (d.store.forThread(start.source, start.thread)) return refused(resumeRefusal("working", d.config.mentions.prefix));
  const said = { ...(by.person !== undefined ? { by: by.person } : {}), text: directionOf(d, by.text) };
  // a round answered with the plan's budget used up: its answers go to the session this resume opens
  const answers = by.answers ?? owedAnswers(d, start);
  const direction: Direction = answers === undefined ? said : { answers: said.text.trim() === "" ? answers : `${answers}\n\n${directionSection(said)}` };
  // a planning task resumes in a planning session, never in a build or a correction; a revision's on the plan's draft,
  // as it started: a first plan's delivery takes an open draft as it is and pushes nothing
  const plans = planningDir(d, start) !== null;
  const above = "answers" in direction ? direction.answers : direction.text.trim() === "" ? "" : directionSection(direction);
  // the retry's rule: abox's change open on the thread resumes as a correction of it, else as a build
  let change: AgentChange | null;
  try {
    change = retriedChange(d, start, await findAgentPull(d, repo, start));
  } catch (error) {
    if (d.backoff.noteHostFailure("resume", error)) return "retry";
    d.log({ level: "warn", msg: "a resume could not read the repo host", thread: start.thread, error: redact(errorMessage(error), secrets(d)) });
    // a person's resume is answered on the thread: the error's own words are for the admin alone
    return refused(by.trigger.kind === "admin" ? hostUnread(d, error) : "The repo host could not be read. The box's log has the details.");
  }
  // a phase, or a change to the plan, goes on in its draft: with none open it is refused as its retry is, before any
  // budget is added
  const stage = retriedStage(d, start);
  if (change === null && needsDraft(d, start)) return refused(noDraftText(d, start));
  // the budget raised before the start (its first tick reads it); taken back if the start does not begin
  const budget = raiseBudget(d, start, addedUSD(by.text, by.budget), by.trigger.item);
  // a phase's retry that waited for budget: the phase from its prompt, as the retry would have
  const words = "answers" in direction ? "" : direction.text.trim();
  const planned = resumedPhase(d, repo, start, change, by.trigger, words) ?? resumedRevision(d, repo, start, by.trigger, words);
  const open = planned ?? ((active: ActiveRun): Promise<void> =>
    plans ? openPlanResumed(d, active, repo, above) : openResumed(d, active, repo, direction, ...(change !== null ? [change] : [])));
  const started = change !== null
    ? await startCorrection(d, repo, change, start, [], by.trigger, open)
    : await startTriage(d, repo, start, { trigger: by.trigger, resume: open });
  const out = await resumeStarted(d, start, state, started, budget, verb ? { person: by.person ?? "admin", raised: addedUSD(by.text, by.budget) > 0 } : undefined);
  return stage === "approval" && out !== "retry" && out.answer === "accepted" ? { ...out, why: REVISING } : out;
}

/** A resume's start: refused or asked again when it did not begin (the budget raised taken back), else the label goes. */
async function resumeStarted(d: Deps, start: ThreadStart, state: TaskState, started: "started" | "retry" | "blocked", budget?: { undo: () => void; done: () => void }, by?: { person: string; raised: boolean }): Promise<VerbOutcome | "retry"> {
  if (started !== "started") budget?.undo();
  if (started === "retry") return "retry";
  if (started !== "started") return refused("The task could not resume. The block's comment says why.");
  budget?.done();
  // the answers a closed round owed its resume are in the session
  delete recordOf(d, start)?.round?.owed;
  // the resumed run was admitted: the pause's (or the budget's) label goes (its start showed it working)
  const run = d.store.forThread(start.source, start.thread)?.run_id;
  await setState(d, start, "resume", "working", { from: state, ...(run ? { run_id: run } : {}) });
  // the verb's reply; a round's answers or a held run's yes or no: the run's next comment answers
  if (by !== undefined) await resumedReply(d, start, by.person, by.raised);
  return { answer: "accepted", why: "abox resumed the task." };
}

// --- the verbs' callers: a source's thread, the box's request ----------------------------------------------------

/** `pause` from a source's thread (`state`: a queued entry's `queued`). */
export async function pauseFromMention(d: Deps, incoming: Incoming, thread: ResolvedThread, state: TaskState): Promise<Step> {
  const out = await pauseOn(d, thread, state, incoming.comment.person.id);
  if (out.answer === "refused") return refuseOn(d, incoming, thread, out.why);
  return done(await settle(d, incoming), out.why, out.answer);
}

/** `resume` from a source's thread: a busy slot queues it (its turn resumes it); `position`: its queued entry's. */
export async function resumeFromMention(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, state: TaskState, position: number | null): Promise<Step> {
  const why = resumeRefused(d, thread, state, incoming.message, undefined);
  if (why !== null) return refuseOn(d, incoming, thread, why);
  if (resumesWait(d, thread, state, incoming.message)) {
    const closed = await draftRefusal(d, repo, thread);
    if (closed === "again") return AGAIN;
    if (closed !== null) return refuseOn(d, incoming, thread, closed);
    const waits = await resumedWait(d, thread, incoming.comment.person.id, incoming.message, undefined, incoming.item.id);
    if (incoming.fromQueue !== true) delete recordOf(d, thread)?.budget?.raised;
    return done(await settle(d, incoming), waits);
  }
  const wait = admission(d, thread.repo, thread);
  if (wait !== null || position !== null) {
    if (incoming.fromQueue) return { result: "done", answer: "queued", why: "", held: true };
    return queueFromMention(d, incoming, thread, { position: position ?? d.state.data.mentions.pending.length + 1, reason: wait ?? "slots" });
  }
  // the trigger's words without the options: the delivery quotes them (a resume with only options quotes nothing)
  const trigger = { ...triggerFor(incoming, thread), message: truncate(withoutOptions(incoming.message), MAX_TRIGGER_MESSAGE) };
  const out = await resumeOn(d, repo, thread, state, { person: incoming.comment.person.id, text: incoming.message, trigger });
  if (out === "retry") return AGAIN;
  if (out.answer === "refused") return refuseOn(d, incoming, thread, out.why);
  // settled in the same save, the message is never read again (a queued one's entry stays until its turn ends)
  if (incoming.fromQueue !== true) delete recordOf(d, thread)?.budget?.raised;
  return done(await settle(d, incoming), out.why);
}

/** A task's own state for a box's request: `working` while a run works, a queued entry's `queued`, else its record's. */
export function ownState(d: Deps, at: ThreadRef): TaskState {
  if (d.store.forThread(at.source, at.thread)) return "working";
  return isQueued(d, at) ? "queued" : (recordOf(d, at)?.state ?? "idle");
}

/** `resume` from the box (`cli`, `web`): null when the source or the host waits (asked again); a busy slot answers queued. */
export async function resumeFromBox(d: Deps, at: ThreadRef & { repo: string }, via: "cli" | "web", text?: string, budget?: number): Promise<VerbOutcome | null> {
  const state = ownState(d, at);
  const why = resumeRefused(d, at, state, text, budget);
  if (why !== null) return refused(why);
  const repo = enabledRepo(d, at.repo);
  if (!repo) return refused(`${at.repo} is not enabled on this box, so the task cannot resume.`);
  if (resumesWait(d, at, state, text)) {
    let closed: string | null;
    try {
      closed = await draftRefusal(d, repo, at);
    } catch (error) {
      return refused(hostUnread(d, error));
    }
    if (closed === "again") return null;
    if (closed !== null) return refused(closed);
    return { answer: "accepted", why: await resumedWait(d, at, undefined, text, budget) };
  }
  const wait = admission(d, at.repo, at);
  if (wait) return { answer: "queued", why: QUEUE_REASONS[wait] };
  if (d.backoff.sourceWaits(at.source)) return null;
  let detail: ThreadView;
  try {
    detail = await threadContext(d, at);
  } catch (error) {
    if (d.backoff.noteHostFailure("resume", error)) return null;
    return refused(hostUnread(d, error));
  }
  const start: ThreadStart = { ...at, thread_short: detail.thread_short ?? "", ...(detail.number ? { number: detail.number } : {}), title: detail.title, url: detail.url };
  const trigger: RunTrigger = { kind: "admin", via, item: "", author: "", message: truncate(withoutOptions(text ?? ""), MAX_TRIGGER_MESSAGE) };
  const out = await resumeOn(d, repo, start, state, { text: text ?? "", ...(budget !== undefined ? { budget } : {}), trigger });
  return out === "retry" ? null : out;
}
