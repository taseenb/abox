/**
 * Approval. A plan waiting for approval (stage `approval`), or a phase's gate (stage `phases`, the task waiting on
 * `approval`), goes on only by a person's act: a listed person's `PREFIX go [budget=N] [gates=phase]` on the thread, or
 * the control API's `go` from the CLI or the web (root only). No plan text, model's answer or interpreter's suggestion
 * approves: the interpreter's suggested `go` is a reply only. A first approval refuses an invalid plan, sets the task's
 * budget (`budget=N`, else the plan's estimate, else the run's cap), records who approved it, when and the budget, and
 * the gates, then starts phase 1: a run on the draft's branch, as a correction is (`phases.ts`: its session, its end).
 * At a gate, `go` starts the phase the record names, and `budget=N` sets the limit again when N is above what the task
 * spent; with the budget used up it must. The day's cap refuses both.
 */
import { dayCapReached, formatUSD } from "../budgets.js";
import type { RepoConfig } from "../config.js";
import { withoutOptions } from "../grammar.js";
import { QUEUE_REASONS, type ResolvedThread } from "../route.js";
import { planInvalidText } from "../run/plan-text.js";
import { goAnswer } from "../run/work-words.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { TaskPlan } from "../state-plan.js";
import type { TaskState } from "../task.js";
import { truncate } from "../util.js";
import { admission } from "./admission.js";
import { dayWaitText, planBudgetSpent } from "./budgetwait.js";
import { mentioned } from "./cancelwords.js";
import { enabledRepo, hostUnread } from "./context.js";
import type { VerbOutcome } from "./control-pause.js";
import { ownState } from "./control-pause.js";
import { triggerFor } from "./control-start.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import { findAgentPull, startCorrection, type AgentChange } from "./correction.js";
import type { Deps } from "./deps.js";
import { type Incoming, MAX_TRIGGER_MESSAGE, saidBefore, threadContext, wordsOf } from "./items.js";
import { settle } from "./mentions.js";
import { beginPhase } from "./phases.js";
import { harnessOfWork, triggerHarness } from "./runharness.js";
import { commandReply } from "./command-reply.js";
import { recordOf, setState, type ThreadRef } from "./threads.js";
import type { ThreadStart } from "./triage.js";

export const NOTHING_TO_APPROVE = "Nothing here waits for approval.";
/** The box's `go` where nothing waits: it approves, else it takes a round's recommended answers. */
export const NOTHING_WAITS = "Nothing here waits for approval or answers.";

/** A person's approval: who (a source's person id, or `admin`), the name its reply shows, the options. */
interface Approval {
  by: string;
  name: string;
  budget?: number;
  gates?: "phase";
}

/**
 * Whether the task waits for a person's approval in `state` (a queued turn's: the state it left): its plan's, or a
 * gate's. A held confirmation or a budget wait goes first.
 */
export function awaitingApproval(d: Deps, at: ThreadRef, state: TaskState): boolean {
  const record = recordOf(d, at);
  if (state !== "waiting" || record?.plan === undefined || record.confirm !== undefined || record.budget?.hit !== undefined || record.push !== undefined) return false;
  return record.plan.stage === "approval" || (record.plan.stage === "phases" && record.on === "approval");
}

/** Why the approval is refused (one sentence a person reads), else null: an invalid plan, the day's cap, a gate's budget
 * (at or below what was spent, or used up and not set again). */
export function approvalRefusal(d: Deps, at: ThreadRef, options: Pick<Approval, "budget">): string | null {
  const record = recordOf(d, at);
  const plan = record?.plan;
  if (plan === undefined) return NOTHING_TO_APPROVE;
  if (plan.stage === "approval" && plan.invalid !== undefined) return planInvalidText(plan.invalid).replace(/\.$/, " first.");
  const { limits } = d.config;
  if (!d.modelsUnpriced && dayCapReached(limits, d.state.data.spend, d.now()) !== null) return dayWaitText(limits.max_cost_per_day_usd);
  const spent = record?.budget?.spent_usd ?? 0;
  if ((plan.stage === "phases" || plan.approved !== undefined) && options.budget !== undefined && options.budget <= spent) {
    return `The task spent ${formatUSD(spent)} already. Give a budget above that.`;
  }
  // a gate's `go` keeps the budget: with nothing left the phase would only be asked to hand off
  if (options.budget === undefined && planBudgetSpent(record)) {
    return `The plan spent ${formatUSD(spent)} of its budget of ${formatUSD(record.budget.limit_usd)}. \`${d.config.mentions.prefix} go budget=N\` goes on, with N a new total above that.`;
  }
  return null;
}

/** An approval written before the plan, or the phase, that it would approve. */
const newerText = (plan: TaskPlan | undefined, p: string): string =>
  `The ${plan?.approved === undefined ? "plan" : "last phase's work"} is newer than this comment. Read it, then comment \`${p} go\` to approve it.`;

/** A first approval's budget (USD): `budget=N`, else the plan's estimate, else the run's cap. */
export function approvalBudget(d: Pick<Deps, "config">, plan: Pick<TaskPlan, "estimate">, budget?: number): number {
  return budget ?? plan.estimate ?? d.config.limits.max_cost_per_run_usd;
}

/** A `go`'s reply: the budget, and who approved unless the reply mentions them. */
export const approvedText = (name: string | undefined, budget: number): string =>
  `Approved${name !== undefined ? ` by ${name}` : ""}, ${budget > 0 ? `budget ${formatUSD(budget)}` : "with no budget limit"}.`;

/**
 * The phase's run, once the correction's start prepared the draft's branch: the plan's stage and approval written, the
 * task `working` with its budget, and the phase's session opened. A failure puts the plan, the budget and the task back
 * (the approval is asked again).
 */
async function openPhase(d: Deps, active: ActiveRun, repo: RepoConfig, approval: Approval): Promise<void> {
  const record = recordOf(d, active);
  const plan = record?.plan;
  if (record === undefined || plan === undefined) throw new Error("the task has no plan");
  const before = { plan: { ...plan }, budget: record.budget };
  // a gate's `go` (the stage `approval` again, `approved` kept): the record's phase, the budget carried
  const first = plan.approved === undefined;
  const spent = first ? 0 : (record.budget?.spent_usd ?? 0);
  const limit = first ? approvalBudget(d, plan, approval.budget) : (approval.budget ?? record.budget?.limit_usd ?? d.config.limits.max_cost_per_run_usd);
  if (first) {
    plan.approved = { by: approval.by, at: new Date(d.now()).toISOString(), budget: limit };
    plan.phase = 1;
  }
  if (approval.gates !== undefined) plan.gates = approval.gates;
  plan.stage = "phases";
  d.state.save();
  await setState(d, active, "go", "working", { from: "waiting", run_id: active.run_id });
  // a `go` is not a fresh run's event: the approval's budget is set here, never the run's cap
  record.budget = { limit_usd: limit, spent_usd: spent };
  d.state.save();
  try {
    await beginPhase(d, active, repo);
  } catch (error) {
    record.plan = before.plan;
    if (before.budget !== undefined) record.budget = before.budget;
    else delete record.budget;
    await setState(d, active, "wait", "waiting", { from: "working" });
    throw error;
  }
  // a person by their mention only, as a stop's and a pause's reply
  await commandReply(d, active, approvedText(mentioned(approval.by) ? undefined : approval.name, limit), approval.by, active);
}

type Approved = { started: string } | "retry" | "blocked" | { refused: string };

/**
 * The approval carried out on the task's draft: phase 1 (or the gate's next phase) started on its branch. Started, it
 * says what started: a first approval phase 1, a later `go` the phase the record names.
 */
async function approve(d: Deps, repo: RepoConfig, start: Omit<ThreadStart, "title" | "url">, approval: Approval, trigger: RunTrigger): Promise<Approved> {
  let pull: AgentChange | null;
  try {
    pull = await findAgentPull(d, repo, start);
  } catch (error) {
    if (d.backoff.noteHostFailure("change lookup", error)) return "retry";
    throw error;
  }
  if (pull === null) {
    const w = wordsOf(d, start.source);
    return { refused: `The plan's ${w.change} is not open, so abox cannot go on. \`${d.config.mentions.prefix} stop\` ends the task.` };
  }
  const answer = goAnswer(recordOf(d, start)?.plan);
  const out = await startCorrection(d, repo, pull, start, [], trigger, (active) => openPhase(d, active, repo, approval));
  return out === "started" ? { started: answer } : out;
}

/**
 * `go` from a source's thread on a task waiting for approval. A busy slot: the `go` is tried again at the next pass, as
 * the box's is asked again (a queued turn keeps only the words, and would read as a revision).
 */
export async function approveFromMention(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  const why = approvalRefusal(d, thread, incoming.go ?? {});
  if (why !== null) return refuseOn(d, incoming, thread, why);
  const record = recordOf(d, thread);
  if (record?.since !== undefined && saidBefore(incoming, record.since)) return refuseOn(d, incoming, thread, newerText(record.plan, d.config.mentions.prefix));
  if (admission(d, thread.repo, thread) !== null) return AGAIN;
  const chosen = await harnessOfWork(d, repo, thread, incoming.message);
  if (chosen.kind === "refused") return refuseOn(d, incoming, thread, chosen.text);
  const trigger = { ...triggerFor(incoming, thread), ...triggerHarness(d, chosen), message: truncate(withoutOptions(incoming.message), MAX_TRIGGER_MESSAGE) };
  const { budget, gates } = incoming.go ?? {};
  const approval: Approval = {
    by: incoming.comment.person.id, name: incoming.comment.person.name, ...(budget !== undefined ? { budget } : {}), ...(gates === "phase" ? { gates } : {}),
  };
  const out = await approve(d, repo, thread, approval, trigger);
  if (out === "retry") return AGAIN;
  if (out === "blocked") return done(await settle(d, incoming), "The phase could not start. The block's comment says why.");
  if ("refused" in out) return refuseOn(d, incoming, thread, out.refused);
  return done(await settle(d, incoming), out.started);
}

/** `go` from the box (`cli`, `web`): only on a task waiting for approval. Null when the source or the host waits. */
export async function approveFromBox(d: Deps, at: ThreadRef & { repo: string }, via: "cli" | "web", options: Pick<Approval, "budget" | "gates"> = {}): Promise<VerbOutcome | null> {
  const refused = (why: string): VerbOutcome => ({ answer: "refused", why });
  if (!awaitingApproval(d, at, ownState(d, at))) return refused(NOTHING_TO_APPROVE);
  const why = approvalRefusal(d, at, options);
  if (why !== null) return refused(why);
  const repo = enabledRepo(d, at.repo);
  if (!repo) return refused(`${at.repo} is not enabled on this box, so the plan cannot go on.`);
  const wait = admission(d, at.repo, at);
  // nothing is kept for a box's go (a source's is tried again at the next pass): say so, never "queued"
  if (wait) return refused(`The plan is not approved yet: ${QUEUE_REASONS[wait]}. Ask again when a run can start.`);
  if (d.backoff.sourceWaits(at.source)) return null;
  let start: Omit<ThreadStart, "title" | "url">;
  try {
    const detail = await threadContext(d, at);
    start = { ...at, thread_short: detail.thread_short ?? "", ...(detail.number ? { number: detail.number } : {}) };
  } catch (error) {
    if (d.backoff.noteHostFailure("approve", error)) return null;
    return refused(hostUnread(d, error));
  }
  const trigger: RunTrigger = { kind: "admin", via, item: "", author: "", message: "" };
  const out = await approve(d, repo, start, { by: "admin", name: "an admin", ...options }, trigger);
  if (out === "retry") return null;
  if (out === "blocked") return refused("The phase could not start. The block's comment says why.");
  if ("refused" in out) return refused(out.refused);
  return { answer: "accepted", why: out.started };
}
