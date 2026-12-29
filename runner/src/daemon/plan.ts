/**
 * Plan mode. The control: `PREFIX plan [text]` on an idle, done or cancelled thread claims the task in plan mode (the
 * record's `plan`, stage `planning`, in its folder); elsewhere it is refused with the verb that applies. A bare `PREFIX
 * TEXT` that starts a task plans when `plan_first` says so. `go`'s options (`budget=N`, `gates=phase`) are read only on
 * a plan waiting for approval (`approve.ts` approves it). The planning run: triage's actionable verdict starts it
 * (`startPlan`), a lead session in the run phase `planning` from `config/prompts/plan.md`; a closed round or a resume
 * opens it again in `planning` (`openPlanResumed`), never a build.
 */
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import { budgetBlockReason, settleRun } from "../budgets.js";
import { planFolderOf } from "../config-plan.js";
import { baseModelStrings, type RepoConfig } from "../config.js";
import type { Session } from "../contracts.js";
import type { ResolvedThread } from "../route.js";
import { renderHandoff } from "../run/handoff-prompt.js";
import { planDir } from "../run/planfiles.js";
import { buildPlanPrompt } from "../run/plan-prompt.js";
import type { ThreadView } from "../run/prompts.js";
import type { Verdict } from "../run/verdict.js";
import type { ActiveRun } from "../state.js";
import type { PlanStage } from "../state-plan.js";
import type { TaskState, WaitOn } from "../task.js";
import { errorMessage } from "../util.js";
import { pushWaitRefusal } from "../run/held-text.js";
import { models, repoFor, workspaceOfRun } from "./context.js";
import type { ControlVerb } from "./control.js";
import { decisionLinesOf, roundsLeft } from "./decisions.js";
import type { Deps } from "./deps.js";
import { readHandoff } from "./handoffs.js";
import { type Incoming, ledgerKeys, threadContext } from "./items.js";
import { block } from "./outcome.js";
import { noneHandoff } from "./pause.js";
import { planFirstOf } from "./plan-config.js";
import { prepareRun, projectContextOf, projectGone, runTimeoutMs } from "./project-run.js";
import { beginTurn } from "./session.js";
import { steerSection } from "./steerqueue.js";
import { threadUnitOf } from "./thread-unit.js";
import { ensure, recordOf, type ThreadRef } from "./threads.js";

export const GO_OPTIONS_ELSEWHERE = "`budget=` and `gates=` apply when a plan waits for approval.";

/** The states a new task starts from: a claim's, and a plan's. */
const NEW_TASK: readonly TaskState[] = ["idle", "cancelled", "done"];

/** `plan` refused in a state: the verb that applies there. */
function planVerbRefusal(state: TaskState, on: WaitOn | undefined, p: string): string {
  switch (state) {
    case "working":
    case "queued":
      return `A task is working here. \`${p} stop\` ends it, and then \`${p} plan\` plans a new one.`;
    case "waiting":
      if (on === "push") return pushWaitRefusal(p);
      return on === "approval"
        ? `Its plan waits for approval. Reply to change it, or \`${p} go\` to approve it.`
        : `It is waiting. \`${p} stop\` ends it, and then \`${p} plan\` plans a new one.`;
    case "paused":
      return `It is paused. \`${p} resume\` continues it, and \`${p} stop\` ends it.`;
    case "review":
      return `It is in review. A comment starts a correction, and \`${p} stop\` ends the task.`;
    case "blocked":
      return `It is blocked. \`${p} retry\` runs it again, and \`${p} stop\` ends it.`;
    default:
      return `Comment \`${p} plan\` with a request to plan a task.`;
  }
}

/**
 * Why `plan`, or `go` with its options, is refused here, else null. `state`: the task's (a queued entry's `queued`);
 * `on`: what a `waiting` task waits on. A malformed option is refused with its own sentence.
 */
export function planRefusal(verb: ControlVerb | "help", incoming: Pick<Incoming, "go">, state: TaskState, on: WaitOn | undefined, p: string): string | null {
  if (verb === "plan") return NEW_TASK.includes(state) ? null : planVerbRefusal(state, on, p);
  if (verb !== "go") return null;
  if (incoming.go?.refused !== undefined) return incoming.go.refused;
  if (state === "waiting" && on === "approval") return null;
  return incoming.go === undefined ? null : GO_OPTIONS_ELSEWHERE;
}

/**
 * Whether this command starts a task in plan mode: `plan`, or a bare start of a new task on a repository or a project
 * with `plan_first`. A queued start's turn plans when its queueing did (the record's `plan` says so).
 */
export function startsPlan(d: Deps, repo: RepoConfig, incoming: Pick<Incoming, "fromQueue">, thread: ThreadRef, verb: ControlVerb | "help", state: TaskState): boolean {
  if (verb === "plan") return true;
  if (verb !== "start" || !NEW_TASK.includes(state)) return false;
  const record = recordOf(d, thread);
  if (incoming.fromQueue === true) return record?.plan?.stage === "planning";
  const unit = threadUnitOf(d, thread, repo.slug);
  const project = unit.kind === "project" ? unit.start.name : record?.project;
  return planFirstOf(d, repo.slug, project !== undefined ? { project } : {});
}

/**
 * A new task's mode on its record: plan mode sets `plan` (stage `planning`, the folder `planDir` names from the
 * repository's `plan_folder`, the issue's number and its title); a plain claim drops an earlier task's plan.
 */
export function notePlanMode(d: Deps, at: ThreadRef & { repo: string; number?: number; title: string }, repo: RepoConfig, plans: boolean): void {
  const record = plans ? ensure(d, at) : recordOf(d, at);
  if (record === undefined) return;
  // the record's stage (not a ledger stage)
  const planning: PlanStage = "planning";
  if (plans) record.plan = { stage: planning, dir: planDir(planFolderOf(repo), at.number ?? 0, at.title) };
  else if (record.plan === undefined) return;
  else delete record.plan;
  d.state.save();
}

/**
 * The command's mode, noted on the record of a new task's claim (a queued turn's was noted when it queued). `corrects`:
 * it corrects an earlier task's open change instead of planning.
 */
export function planModeOf(d: Deps, repo: RepoConfig, incoming: Pick<Incoming, "fromQueue">, thread: ResolvedThread, verb: ControlVerb | "help", state: TaskState, corrects = false): boolean {
  const plans = !corrects && startsPlan(d, repo, incoming, thread, verb, state);
  const claims = verb === "plan" || (verb === "start" && NEW_TASK.includes(state));
  if (claims && incoming.fromQueue !== true) notePlanMode(d, thread, repo, plans);
  return plans;
}

/** The task's plan folder while it plans, else null (its run is a build's or a correction's). */
export function planningDir(d: Deps, at: ThreadRef): string | null {
  const plan = recordOf(d, at)?.plan;
  return plan?.stage === "planning" ? plan.dir : null;
}

/**
 * The plan folder as a session sees it: a project's slot holds the issue's repository in its member folder
 * (`MEMBER/plans/N-slug`); a plain task's slot is the repository. The record, the export and the read keep the
 * repository's own path.
 */
export function sessionDirOf(d: Deps, active: Pick<ActiveRun, "repo" | "project" | "slot" | "members">, dir: string): string {
  const slug = active.repo.toLowerCase();
  const folder = projectContextOf(d, active)?.members.find((member) => member.repo.slug.toLowerCase() === slug)?.folder ?? "";
  return folder === "" ? dir : `${folder}/${dir}`;
}

/** The planner's first prompt: the issue, the folder, the decisions, the rounds left, a revision's words. */
function planPromptOf(d: Deps, repo: RepoConfig, active: ActiveRun, dir: string, detail: ThreadView, direction?: string): string {
  return buildPlanPrompt({
    issue: detail, repo, dir: sessionDirOf(d, active, dir), decisions: decisionLinesOf(d, active), roundsLeft: roundsLeft(d, active), ...(direction !== undefined ? { direction } : {}),
  });
}

/**
 * A planning session's first prompt, the one composer (a resume, a rotation, a recovery): the plan prompt, then `above`
 * (a round's answers, a direction, a rotated session's line; "" when none), the queued steers (taken from the queue by
 * the turn), and the handoff when there is one. Never a build's words.
 */
export function planSessionPrompt(d: Deps, repo: RepoConfig, active: ActiveRun, dir: string, detail: ThreadView, above: string, handoff: Handoff | null, direction?: string): { text: string; taken: number } {
  const steers = steerSection(d, active);
  const parts = [planPromptOf(d, repo, active, dir, detail, direction), above, steers.text, handoff !== null ? renderHandoff(handoff) : ""].filter((part) => part.trim() !== "");
  return { text: parts.join("\n\n"), taken: steers.taken };
}

/** Why the planning run cannot start (its repository, its project, its budget), else null. */
function planBlock(d: Deps, active: ActiveRun): string | null {
  if (!repoFor(d, active.repo)) return `repository ${active.repo} is no longer configured`;
  const gone = projectGone(d, active);
  if (gone) return gone;
  const over = d.costs.budgetHitFor(active);
  return over ? budgetBlockReason(over, d.config.mentions.prefix) : null;
}

/**
 * The planning run: a lead session (no new role) in the run phase `planning` on the task's harness, created with a
 * handoff point and the rounds left (its `ask_people` needs them), from the plan prompt. Triage's cost is settled as
 * the build's is. Its delivery is its own (`plan-deliver.ts`): a draft, then the wait for approval.
 */
export async function startPlan(d: Deps, active: ActiveRun, verdict: Verdict, triage: Session | null): Promise<void> {
  const dir = planningDir(d, active);
  const why = dir === null ? "the planning task kept no plan folder" : planBlock(d, active);
  const repo = repoFor(d, active.repo);
  if (why !== null || dir === null || !repo) return block(d, active, why ?? "the planning task kept no plan folder");
  if (d.backoff.sourceWaits(active.source)) {
    d.backoff.deferLog("plan start", active.source, { repo: active.repo, thread: active.thread });
    return;
  }
  try {
    const detail = await threadContext(d, active);
    await prepareRun(d, active);
    active.verdict = verdict;
    await beginTurn(d, active, {
      phase: "planning",
      agent: "lead",
      directory: workspaceOfRun(d, active),
      title: `abox plan ${active.thread}`,
      model: models(d, active).lead,
      timeoutMs: runTimeoutMs(d, active, repo),
      builders: false,
      rotates: true,
      steers: true,
      prompt: () => planPromptOf(d, repo, active, dir, detail),
      ready: () => {
        if (triage) settleRun(active, d.costs.measuredCost(active, triage));
      },
      ledger: (session) => ({
        ...ledgerKeys(active), stage: "build_started", planning: true, session, model: baseModelStrings(models(d, active)).lead, branch: active.branch,
      }),
    });
  } catch (error) {
    if (d.backoff.noteHostFailure("plan start", error)) {
      d.backoff.deferLog("plan start", active.source, { repo: active.repo, thread: active.thread });
      return;
    }
    await block(d, active, `could not start planning: ${errorMessage(error)}`);
  }
}

/** The verdict a resumed planning run keeps (its delivery reads it): the handoff's goal and next steps. */
function planVerdictOf(handoff: Handoff): Verdict {
  return { actionable: true, confidence: 1, summary: handoff.goal, reason: "resumed from a handoff", questions: [], plan: handoff.next, risk: "medium", question: false };
}

/**
 * A planning task's resume (a closed round, a person's resume): a planning session from the kept work, its first prompt
 * the plan prompt, then the round's answers ("## Answers to your questions") or a person's direction, the queued
 * steers, and the latest handoff. Never a build. A revision's `direction`: the plan prompt's `{{DIRECTION}}`, the
 * people's words in the steer's frame.
 */
export async function openPlanResumed(d: Deps, active: ActiveRun, repo: RepoConfig, above: string, direction?: string): Promise<void> {
  const dir = planningDir(d, active);
  if (dir === null) return block(d, active, "the planning task kept no plan folder");
  const handoff = readHandoff(d, active)?.fields ?? noneHandoff(d, active);
  active.verdict = planVerdictOf(handoff);
  const detail = await threadContext(d, active);
  await beginTurn(d, active, {
    phase: "planning",
    agent: "lead",
    directory: workspaceOfRun(d, active),
    title: `abox plan ${active.thread} (resumed)`,
    model: models(d, active).lead,
    timeoutMs: runTimeoutMs(d, active, repo),
    builders: false,
    rotates: true,
    prompt: () => planSessionPrompt(d, repo, active, dir, detail, above, handoff, direction),
    ledger: (session) => ({
      ...ledgerKeys(active), stage: "build_started", planning: true, session, resumed: true, model: baseModelStrings(models(d, active)).lead, branch: active.branch,
    }),
  });
}
