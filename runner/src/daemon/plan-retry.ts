/**
 * A retry of a task with a plan is never an ordinary correction of its draft. In stage `phases` it runs the phase the
 * record names, from its prompt, the retry's text its direction. In stage `approval` (stopped while the plan waited) a
 * build would be paid for and its code dropped: with no text the task waits for approval again and nothing runs; with a
 * text, the text revises the plan. In stage `planning` with the draft open (a revision that stopped) the planning
 * session opens again. The revision's session is here, for `plan-revise.ts` too. A retry of an approved plan spends
 * what is left of its budget; with nothing left, it waits for budget (`retryWaits`). A resume of a task paused while
 * its plan waited does as that retry: back to the wait (`resumedWait`), or a revision.
 */
import { formatUSD } from "../budgets.js";
import type { RepoConfig } from "../config.js";
import { renderSteerPrompt, type Feedback } from "../feedback.js";
import { withoutOptions } from "../grammar.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { PlanStage } from "../state-plan.js";
import type { QueuedSteer } from "../state-threads.js";
import type { TaskEvent, TaskState } from "../task.js";
import { changesOf } from "../state-changes.js";
import { planInvalidText } from "../run/plan-text.js";
import { addedUSD, budgetResume, budgetWaitText, planBudgetSpent, raiseBudget } from "./budgetwait.js";
import { RESUMED_NOTE } from "./cancelwords.js";
import { commandReply } from "./command-reply.js";
import { findAgentPull, type AgentChange } from "./correction.js";
import type { Deps } from "./deps.js";
import { wordsOf } from "./items.js";
import { beginPhase } from "./phases.js";
import { openPlanResumed } from "./plan.js";
import { keptOnBranch } from "./project-run.js";
import { keepSteer } from "./steerqueue.js";
import { recordOf, setState, type ThreadRef } from "./threads.js";

export const REVISING = "abox started revising the plan.";
const WAITS_AGAIN = "The plan waits for approval again.";
/** A change to an approved plan that waits for budget: what becomes of its words. */
export const CHANGE_KEPT = "The change is kept, and that session revises the plan with it.";

/**
 * Why the plan cannot go on: its draft is no longer open. A stopped task has nothing to stop: a new one
 * starts instead (`state`: the task's, before its queue).
 */
export function noDraftText(d: Deps, at: ThreadRef, state = recordOf(d, at)?.state): string {
  const p = d.config.mentions.prefix;
  const next = state === "cancelled" ? `\`${p}\` starts a new task.` : `\`${p} stop\` ends the task.`;
  return `The plan's ${wordsOf(d, at.source).change} is not open, so abox cannot change it. ${next}`;
}

/** The plan stage a retry goes back to; null: a retry as any other (no plan, or one done). */
export function retriedStage(d: Deps, at: ThreadRef): Exclude<PlanStage, "done"> | null {
  const stage = recordOf(d, at)?.plan?.stage;
  return stage === undefined || stage === "done" ? null : stage;
}

/**
 * Whether what goes on with the plan needs its draft open: a plan to approve, a phase, built on its branch, and a
 * change to a plan that is approved or has a draft: a new branch would have the closed draft's name, so its push fails
 * once paid for. A first plan with no draft yet needs none.
 */
export function needsDraft(d: Deps, at: ThreadRef): boolean {
  const stage = retriedStage(d, at);
  const plan = recordOf(d, at)?.plan;
  return stage === "approval" || stage === "phases" || (stage === "planning" && (plan?.approved !== undefined || plan?.change !== undefined));
}

/** Why a plan that only goes back to a wait is refused: its draft is not open. Null: it is not; `again`: the host waits. */
export async function draftRefusal(d: Deps, repo: RepoConfig, at: ThreadRef): Promise<string | null | "again"> {
  try {
    return retriedChange(d, at, await findAgentPull(d, repo, at)) === null ? noDraftText(d, at) : null;
  } catch (error) {
    if (d.backoff.noteHostFailure("change lookup", error)) return "again";
    throw error;
  }
}

/**
 * Why a retry that would wait, for the approval or for budget, is refused: with the plan's draft not open, the `go` or
 * the resume it would name is refused (`draftRefusal`).
 */
export async function retryWaitRefusal(d: Deps, repo: RepoConfig, at: ThreadRef, text: string): Promise<string | null | "again"> {
  return waitsAgain(d, at, text) || planBudgetSpent(recordOf(d, at)) ? await draftRefusal(d, repo, at) : null;
}

/** A resume of a task that ended with its plan's draft closed: a retry goes on only once it is open again. */
export function draftClosedText(d: Deps, at: ThreadRef): string | null {
  const record = recordOf(d, at);
  const { plan, completed } = record ?? {};
  if ((record?.state !== "blocked" && record?.state !== "cancelled") || plan === undefined || plan.stage === "done") return null;
  if (completed?.state !== "closed" || completed.change !== plan.change) return null;
  const p = d.config.mentions.prefix;
  const w = wordsOf(d, at.source).change;
  const end = record.state === "cancelled" ? `\`${p}\` starts a new task.` : `\`${p} stop\` ends the task.`;
  return `The plan's ${w} was closed, so there is nothing to resume. Open the ${w} again and comment \`${p} retry\` to go on with the plan. Or ${end}`;
}

/** Whether a retry only puts the plan back to its wait: it says nothing to change. */
function waitsAgain(d: Deps, at: ThreadRef, text: string | undefined): boolean {
  return retriedStage(d, at) === "approval" && withoutOptions(text ?? "") === "";
}

/** A retry's open change: for a plan its own draft (or a member's the task opened), never one an earlier task left open. */
export function retriedChange(d: Deps, at: ThreadRef, pull: AgentChange | null): AgentChange | null {
  if (pull === null || retriedStage(d, at) === null) return pull;
  const record = recordOf(d, at);
  const draft = record?.plan?.change;
  const own = draft !== undefined && (draft === pull.id || changesOf(record ?? {}).some((entry) => entry.change === pull.id));
  return own ? pull : null;
}

/**
 * A retry that starts no run: a plan's wait for approval, asked again with no words; a phase or a revision of an
 * approved plan whose budget is used up, which waits for budget (a session would spend past it, by the grace, at each
 * retry). `said`: the retry's words, options out: kept for the session the resume opens. Says what it did, null: the
 * retry starts a run.
 */
export async function retryWaits(d: Deps, at: ThreadRef & { repo?: string }, prior: TaskState, said: QueuedSteer, by: string | undefined): Promise<string | null> {
  if (waitsAgain(d, at, said.text)) {
    await waitAgain(d, at, "retry", prior, by);
    return WAITS_AGAIN;
  }
  const record = recordOf(d, at);
  if (!planBudgetSpent(record)) return null;
  const { plan } = record;
  // the resume opens the phase again (`resumedPhase`), or a revision's planning session, never a build
  const phase = plan.stage === "phases";
  if (phase) plan.retried = true;
  else plan.stage = "planning";
  if (said.text === "") return await budgetWaits(d, at, "retry", "", by, prior);
  keepSteer(d, at, said);
  const kept = phase ? "The direction is kept, and that session builds the phase with it." : CHANGE_KEPT;
  return `${await budgetWaits(d, at, "retry", kept, by, prior)} ${kept}`;
}

/**
 * The task waits for budget, with no session, when its approved plan's is used up; null: it is not. One reply says how
 * to go on, then `note` (`by`: the person, none: an admin). What the caller keeps for the resume's session (a steer, a
 * round's answers, the plan's stage) it puts on the record right before: the first save holds it and the wait.
 */
export async function budgetWaits(d: Deps, at: ThreadRef, event: TaskEvent, note: string, by: string | undefined, from?: TaskState): Promise<string | null> {
  const record = recordOf(d, at);
  if (!planBudgetSpent(record)) return null;
  record.budget = { ...record.budget, hit: "run" };
  // a task waiting already stays so: only what it waits on changes
  if (record.state === "waiting") record.on = "budget";
  else await setState(d, at, event, "waiting", { from: from ?? record.state });
  d.state.save();
  await commandReply(d, at, `${budgetWaitText(d, record)}${note === "" ? "" : ` ${note}`}`, by);
  return `The task waits for budget. ${budgetResume(d.config.mentions.prefix, record)} continues it.`;
}

/**
 * The plan waiting for approval again, with no run; one line says how to go on (`by`: the person, none: an admin): `note`,
 * then the change, and the approval as it would be taken (none for a plan that is not valid, with a total for a budget
 * used up).
 */
async function waitAgain(d: Deps, at: ThreadRef, event: TaskEvent, prior: TaskState, by: string | undefined, note = ""): Promise<void> {
  await setState(d, at, event, "waiting", { from: prior });
  d.state.save();
  const said = by === undefined ? WAITS_AGAIN.replace(/\.$/, ", as an admin asked.") : WAITS_AGAIN;
  const record = recordOf(d, at);
  const go = `${d.config.mentions.prefix} go`;
  const next = record?.plan?.invalid !== undefined
    ? planInvalidText(record.plan.invalid)
    : planBudgetSpent(record)
      ? `Reply to change it, or \`${go} budget=N\` to approve it, with N a new total above the ${formatUSD(record.budget.spent_usd)} spent.`
      : `Reply to change it, or \`${go}\` to approve it.`;
  await commandReply(d, at, `${said}${note} ${next}`, by);
}

/**
 * Whether a resume only puts the plan back to its wait for approval: the task was paused while it waited (the stage
 * says so), and no words ask for a change, the resume's or kept ones. It opens no session and needs no slot.
 */
export function resumesWait(d: Deps, at: ThreadRef, state: TaskState, text: string | undefined): boolean {
  return state === "paused" && waitsAgain(d, at, text) && (recordOf(d, at)?.steers ?? []).length === 0;
}

/**
 * That resume. An approved plan's budget takes what it adds; before the approval there is none to add to (`go` sets it),
 * and the reply says so. `item`: the message that adds it. Says what it did.
 */
export async function resumedWait(d: Deps, at: ThreadRef, by: string | undefined, text: string | undefined, add: number | undefined, item = ""): Promise<string> {
  const record = recordOf(d, at);
  const adds = addedUSD(text, add);
  let note = "";
  if (adds > 0 && record?.plan?.approved === undefined) {
    note = ` The $${adds} was not added: \`${d.config.mentions.prefix} go budget=N\` sets the budget when it approves the plan.`;
  } else if (adds > 0) {
    raiseBudget(d, at, adds, item).done();
    const limit = record?.budget?.limit_usd ?? 0;
    note = limit > 0 ? ` The budget is ${formatUSD(limit)} now.` : " The task has no budget limit, so nothing was added.";
  }
  await waitAgain(d, at, "hold", "paused", by, note);
  return `${WAITS_AGAIN}${note}`;
}

/**
 * What a resume with words opens on a task paused while its plan waited for approval: a revision of the plan with them,
 * never a correction of its draft. The resume moves the task. A plan not approved yet has a run's fresh budget for it,
 * as any change to one; a failure puts the plan back. Undefined: a resume as any other.
 */
export function resumedRevision(d: Deps, repo: RepoConfig, at: ThreadRef, trigger: RunTrigger, text: string): ((active: ActiveRun) => Promise<void>) | undefined {
  const record = recordOf(d, at);
  const plan = record?.plan;
  if (record === undefined || plan?.stage !== "approval") return undefined;
  const direction = directionPrompt(d, at, trigger, text);
  return async (active) => {
    const spent = record.budget;
    plan.stage = "planning";
    if (plan.approved === undefined && spent !== undefined) record.budget = { ...spent, spent_usd: 0 };
    d.state.save();
    try {
      await openPlanResumed(d, active, repo, keptOnBranch(d, active).length > 0 ? RESUMED_NOTE : "", direction ?? "");
    } catch (error) {
      plan.stage = "approval";
      if (spent !== undefined) record.budget = spent;
      throw error;
    }
  };
}

/** A resume's words as a first prompt's direction; undefined: none. */
function directionPrompt(d: Deps, at: ThreadRef, trigger: RunTrigger, text: string): string | undefined {
  if (text === "") return undefined;
  const source = trigger.kind === "admin" ? "admin" : trigger.on_change ? "change" : "thread";
  return renderSteerPrompt([{ id: 0, source, author: trigger.author, body: text, createdAt: new Date(d.now()).toISOString() }], wordsOf(d, at.source));
}

/** What a retry's run opens in place of a correction's session, by the plan's stage; undefined: a correction. */
export function retryOpens(d: Deps, repo: RepoConfig, at: ThreadRef, prior: TaskState, text: string, feedback: Feedback): ((active: ActiveRun) => Promise<void>) | undefined {
  const stage = retriedStage(d, at);
  if (stage === null) return undefined;
  const direction = withoutOptions(text) === "" ? undefined : renderSteerPrompt([feedback], wordsOf(d, at.source));
  if (stage === "phases") return (active) => beginPhase(d, active, repo, direction);
  return (active) => openRevision(d, active, repo, direction ?? "", prior);
}

/**
 * What the resume of a phase that waited for budget before its session opens: the phase from its prompt on its kept
 * work, `text` its direction, as the retry would have. Undefined: a resume as any other (from the handoff), also with
 * no open draft (`change`).
 */
export function resumedPhase(d: Deps, repo: RepoConfig, at: ThreadRef, change: AgentChange | null, trigger: RunTrigger, text: string): ((active: ActiveRun) => Promise<void>) | undefined {
  const plan = recordOf(d, at)?.plan;
  if (change === null || plan?.stage !== "phases" || plan.retried !== true) return undefined;
  const direction = directionPrompt(d, at, trigger, text);
  return (active) => beginPhase(d, active, repo, direction);
}

/**
 * The revision's session, once the correction's start prepared the draft's branch: the plan back to `planning` (its
 * delivery writes it again), the task `working` (a run's fresh cap; at a gate the approved budget: `startBudget`),
 * the planning session opened with the direction. `prior`: the state it leaves (a retry's: blocked or cancelled). A
 * failure puts the plan and the task back there, its mark shown again (the start is tried again); the kept work stays
 * the task's until a delivery.
 */
export async function openRevision(d: Deps, active: ActiveRun, repo: RepoConfig, direction: string, prior: TaskState = "waiting"): Promise<void> {
  const plan = recordOf(d, active)?.plan;
  if (plan === undefined) throw new Error("the task has no plan");
  const { stage } = plan;
  const above = keptOnBranch(d, active).length > 0 ? RESUMED_NOTE : "";
  plan.stage = "planning";
  d.state.save();
  await setState(d, active, prior === "waiting" ? "revision" : "retry", "working", { from: prior, run_id: active.run_id });
  try {
    await openPlanResumed(d, active, repo, above, direction);
  } catch (error) {
    plan.stage = stage;
    await setState(d, active, prior === "waiting" ? "wait" : "release", prior, { from: "working" });
    throw error;
  }
}
