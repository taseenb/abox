/**
 * The phases of an approved plan. Each phase is one run on the draft's branch, as a correction is: a fresh lead session
 * from `config/prompts/phase.md` (the phase's file and the README as pushed, the progress, the decisions), rotating,
 * pausing and waiting on its budget as a correction's lead does. Its delivery pushes an additive commit (the `existing`
 * target); then the plan is read at the pushed commit (`readPlan`) and the record's phases get their counts.
 *
 * All the phase's boxes ticked: the next phase starts in a fresh run, or with `gates: "phase"` the task waits for a
 * person's `go`. Boxes left open: the phase runs once more (`again`), then the task waits for a `go` to the next phase.
 * The last phase ends in review (`plan.stage = "done"`); with `keep_plan: false` its export drops the plan folder
 * first, its counts read from the run's tree before. A plan a phase made invalid waits for approval as a first plan
 * does.
 *
 * A phase posts nothing on the issue while it runs: its full summary goes on the draft; a wait for a person's `go`
 * posts one comment on the issue, and the last phase's end posts the delivery, one line a phase. A wait for a `go` is
 * the plan's stage `approval` with `approved` kept: a message revises the plan, a `go` starts the phase the record
 * names (`approve.ts`), the budget carried. Only counts and masked titles are read: no plan text is run, posted or read
 * as a verb; a phase's prompt only quotes the files back to the agent.
 */
import { baseModelStrings, type RepoConfig } from "../config.js";
import { exportChanges } from "../run/checks.js";
import type { MemberAccess } from "../run/verify-unit.js";
import { PLAN_README } from "../run/planfiles.js";
import { buildPhasePrompt, openItems } from "../run/phase-prompt.js";
import { changeLabel } from "../run/footer.js";
import { changeAction } from "../run/comments.js";
import { planInvalidText, renderPhasesDelivered } from "../run/plan-text.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { TaskPlan } from "../state-plan.js";
import { errorMessage, redact } from "../util.js";
import { formatUSD } from "../budgets.js";
import { budgetWaitText, carryDelivered, planBudgetSpent, uncarriedUSD } from "./budgetwait.js";
import { RESUMED_NOTE } from "./cancelwords.js";
import { accessFor, models, repoFor, secrets, workspaceOfRun } from "./context.js";
import { findAgentPull, startCorrection } from "./correction.js";
import { decisionLinesOf } from "./decisions.js";
import type { Settled, Target } from "./deliver.js";
import type { Deps } from "./deps.js";
import { post } from "./post.js";
import { ledgerKeys, threadContext, wordsOf } from "./items.js";
import { renderContext } from "./links.js";
import { sessionDirOf } from "./plan.js";
import { notePlan, readPushedPlan } from "./plan-deliver.js";
import { readPlan } from "./planread.js";
import { keptOnBranch, runTimeoutMs } from "./project-run.js";
import { beginTurn } from "./session.js";
import { correctWithSteers } from "./steerqueue.js";
import { forgetKept, recordOf, setState, type ThreadRef } from "./threads.js";

const itemsText = (k: number): string => `${k} item${k === 1 ? "" : "s"}`;
/** The waits' words. */
export const phaseDoneText = (n: number, p: string): string => `Phase ${n} is done. \`${p} go\` starts phase ${n + 1}.`;
export const phaseOpenText = (n: number, k: number, p: string): string => `Phase ${n} ended with ${itemsText(k)} open. \`${p} go\` goes on to phase ${n + 1}.`;
const lastOpenText = (n: number, k: number): string => `Phase ${n} ended with ${itemsText(k)} open.`;
export const phaseStuckText = (n: number, why: string, p: string): string => `Phase ${n} could not start: ${why} \`${p} go\` starts it.`;
const NOT_BEGUN = "its run did not begin.";
/** A start that failed on an error: its text stays in the box's log, never on the thread. */
export const PHASE_ERROR = "an error stopped it. The box's log has the details.";

/** The task's origin: the issue's repository, where the plan folder is. */
const originOf = (d: Deps, at: ThreadRef & { repo: string }): string => recordOf(d, at)?.repo ?? at.repo;

/** A phase's run: a correction-style run of a task whose plan is in its phases; else null. */
export function phaseOf(d: Deps, active: ActiveRun): TaskPlan | null {
  const plan = recordOf(d, active)?.plan;
  return active.correction === true && plan?.stage === "phases" ? plan : null;
}

const isLast = (plan: TaskPlan): boolean => (plan.phase ?? 1) >= (plan.phases?.length ?? 1);

/** The phase's boxes left open, by the record's counts. */
function openOf(plan: TaskPlan): number {
  const phase = plan.phases?.[(plan.phase ?? 1) - 1];
  return phase === undefined ? 0 : phase.total - phase.done;
}

/** Open boxes the first time: the phase runs again (`decidePhase`), so its folder stays. */
const againFollows = (plan: TaskPlan): boolean => openOf(plan) > 0 && (plan.again ?? 0) === 0;

/** The last phase's plan when the issue's repository has `keep_plan: false`; else null. */
function lastWithoutPlan(d: Deps, active: ActiveRun): TaskPlan | null {
  const plan = phaseOf(d, active);
  if (plan === null || !isLast(plan)) return null;
  return repoFor(d, originOf(d, active))?.keep_plan === false ? plan : null;
}

/**
 * The folder the last phase's export drops: the issue's repository has `keep_plan: false`; else null. Not while the
 * counts (`readTicksBeforeDrop`) send the phase again: the folder stays for that run.
 */
export function droppedDir(d: Deps, active: ActiveRun): string | null {
  const plan = lastWithoutPlan(d, active);
  return plan === null || againFollows(plan) ? null : plan.dir;
}

/**
 * The last phase with `keep_plan: false`: its counts read from the run's tree before the export that drops the folder.
 * An export without the drop (into agentd's repository, as every export) is read there (`readPlan`); the record's
 * counts take it when its phases are the record's. A read that fails leaves the counts: with boxes open the folder
 * stays and the phase's end reads the pushed commit, as with the folder kept.
 */
export async function readTicksBeforeDrop(d: Deps, active: ActiveRun, member: Pick<MemberAccess, "git" | "access" | "repo">): Promise<void> {
  const plan = lastWithoutPlan(d, active);
  if (plan === null) return;
  try {
    const { base, changes } = await exportChanges(member.git, member.access, member.repo, active.branch);
    const read = await readPlan(member.git, member.access.repoDir, changes?.commit ?? base, plan.dir);
    const kept = plan.phases ?? [];
    if (!read.ok || read.plan.phases.length !== kept.length || read.plan.phases.some((phase, i) => phase.file !== kept[i]!.file)) return;
    read.plan.phases.forEach((phase, i) => {
      kept[i]!.done = phase.done;
      kept[i]!.total = phase.total;
    });
    d.state.save();
  } catch (error) {
    d.log({ level: "warn", msg: "could not read a phase's counts before its export", repo: active.repo, thread: active.thread, error: redact(errorMessage(error), secrets(d)) });
  }
}

/** The plan's draft link a project member's draft names under its `Part of` line, during the phases. */
export function planLinkOf(d: Deps, active: ActiveRun): string | undefined {
  return phaseOf(d, active)?.url;
}

/**
 * A phase's session on its run (the draft's branch prepared): `phase.md` filled from the plan as pushed, a lead with
 * builders that rotates and takes steers. The phase is the record's `plan.phase`; a second run names the open items. A
 * retry's: the stopped run's kept work said, and `direction`, the people's words, last.
 */
export async function beginPhase(d: Deps, active: ActiveRun, repo: RepoConfig, direction?: string): Promise<void> {
  const plan = recordOf(d, active)?.plan;
  if (plan === undefined) throw new Error("the task has no plan");
  const n = plan.phase ?? 1;
  const phase = plan.phases?.[n - 1];
  const slug = originOf(d, active);
  const read = await readPushedPlan(d.git.forRepo(slug), accessFor(d, slug).repoDir, active.branch, plan.dir);
  const files = read.ok ? read.files : new Map<string, string>();
  const phaseText = phase !== undefined ? (files.get(phase.file) ?? "") : "";
  const again = (plan.again ?? 0) > 0;
  const input = {
    n, dir: sessionDirOf(d, active, plan.dir), file: phase?.file ?? `phase-${n}`, phaseText, readme: files.get(PLAN_README) ?? "",
    phases: plan.phases ?? [], decisions: decisionLinesOf(d, active), ...(again ? { open: openItems(phaseText) } : {}),
  };
  const parts = [buildPhasePrompt(input), ...(keptOnBranch(d, active).length > 0 ? [RESUMED_NOTE] : []), ...(direction !== undefined ? [`## A new direction\n\n${direction}`] : [])];
  await beginTurn(d, active, {
    phase: "correcting",
    agent: "lead",
    directory: workspaceOfRun(d, active),
    title: `abox phase ${n} ${active.thread}${again ? " (again)" : ""}`,
    model: models(d, active).lead,
    timeoutMs: runTimeoutMs(d, active, repo),
    builders: true,
    rotates: true,
    steers: true,
    prompt: () => parts.join("\n\n"),
    ledger: (session) => ({
      ...ledgerKeys(active), stage: "correction_started", plan_phase: n, ...(again ? { again: true } : {}), session, change: active.change, branch: active.branch,
      model: baseModelStrings(models(d, active)).lead,
    }),
  });
}

/**
 * A wait's words where a `go` must set the budget again: the plan's is used up, with what the run that ends (`runID`)
 * cost and the budget does not hold yet.
 */
function goText(d: Deps, at: ThreadRef, text: string, runID?: string): string {
  const record = recordOf(d, at);
  const go = `${d.config.mentions.prefix} go`;
  if (record?.budget === undefined || !text.includes(`\`${go}\``)) return text;
  const run = runID === undefined ? undefined : d.store.get(runID);
  const budget = { ...record.budget, spent_usd: record.budget.spent_usd + (run ? uncarriedUSD(run) : 0) };
  if (!planBudgetSpent({ ...record, budget })) return text;
  return `${text.replace(`\`${go}\``, `\`${go} budget=N\``)} The plan spent ${formatUSD(budget.spent_usd)} of its budget of ${formatUSD(budget.limit_usd)}, so N must be a new total above that.`;
}

/**
 * The next phase has nothing left of the approved budget: no session, the task waits for budget, and its resume with
 * `budget=+N` opens the phase from its prompt (`resumedPhase`), as a retry's wait (`retryWaits`).
 */
async function waitForBudget(d: Deps, at: ThreadRef & { repo: string }): Promise<boolean> {
  const record = recordOf(d, at);
  if (!planBudgetSpent(record)) return false;
  record.plan.retried = true;
  record.budget = { ...record.budget, hit: "run" };
  await setState(d, at, "wait", "waiting", { from: "working" });
  d.state.save();
  await post(d, { source: at.source, repo: at.repo, thread: at.thread }, budgetWaitText(d, record), { kind: "budget", stale: "budget" });
  return true;
}

/**
 * The task waits for a person's `go` (a gate, items left open, a phase that could not start, an invalid plan): the
 * plan's stage `approval`, the task `waiting` on it, and one comment on the thread (a person is needed). A failed
 * comment is logged.
 */
async function hold(d: Deps, at: ThreadRef & { repo: string }, wait: string, runID?: string): Promise<void> {
  const text = goText(d, at, wait, runID);
  const plan = recordOf(d, at)?.plan;
  if (plan !== undefined) plan.stage = "approval";
  d.state.save();
  await setState(d, at, "wait", "waiting", { from: "working", ...(runID !== undefined ? { run_id: runID } : {}) });
  const marker = `<!-- abox-phase:${runID ?? `${at.thread}:${plan?.phase ?? 0}`} -->`;
  // the phase the `go` starts (the record's)
  const n = plan?.phase ?? 1;
  try {
    await post(d, at, text, { kind: `phase ${n} of ${Math.max(plan?.phases?.length ?? n, n)}`, ...(runID !== undefined ? { runId: runID } : {}), once: marker, raise: true });
  } catch (error) {
    d.log({ level: "warn", msg: "could not comment a phase's wait", repo: at.repo, thread: at.thread, error: redact(errorMessage(error), secrets(d)) });
  }
}

/**
 * The last phase delivered: the plan done, the issue's one delivery (the draft's link, a line a phase, the open items'
 * note, what to do), the task in review. The delivery's marker posts it once (`end` may run again after a restart); a
 * failed post is logged.
 */
async function finish(d: Deps, active: ActiveRun, settled: Settled, note?: string): Promise<void> {
  const plan = recordOf(d, active)?.plan;
  if (plan !== undefined) {
    plan.stage = "done";
    delete plan.again;
  }
  d.state.save();
  const ctx = await renderContext(d, active);
  const draft = { short: wordsOf(d, active.source).short, id: changeLabel(active.change ?? settled.change, active.repo), url: active.change_url || (plan?.url ?? "") };
  const text = renderPhasesDelivered({ draft, phases: plan?.phases ?? [], ...(note !== undefined ? { note } : {}), action: changeAction(ctx) });
  await post(d, active, text, { kind: "delivered", run: active, once: `<!-- abox-delivery:${active.run_id} -->`, failed: "could not comment the plan's delivery" });
  await setState(d, active, "deliver", "review", { from: "working", run_id: active.run_id });
}

/** The next phase's run cut by a restart before its first prompt: a person's `go` starts it. */
export async function holdUnbegun(d: Deps, active: ActiveRun): Promise<void> {
  await hold(d, active, phaseStuckText(recordOf(d, active)?.plan?.phase ?? 1, NOT_BEGUN, d.config.mentions.prefix), active.run_id);
}

type Next = "phase" | "review" | "held";

/** What a phase's end leads to: the phase again, the next phase, a wait for a person's `go`, or review (the last). */
type PhaseStep = { kind: "again" } | { kind: "next" } | { kind: "wait"; text: string } | { kind: "review"; note?: string };

/**
 * A phase's end from its counts (read at the pushed commit), the record's plan moved with it: boxes left open the first
 * time, the phase again (`again` 1); then, or all ticked, the next phase (`plan.phase` + 1), behind a gate's wait or
 * the open items' wait; the last phase to review.
 */
export function decidePhase(plan: TaskPlan, p: string): PhaseStep {
  const n = plan.phase ?? 1;
  const open = openOf(plan);
  if (againFollows(plan)) {
    plan.again = 1;
    return { kind: "again" };
  }
  delete plan.again;
  if (isLast(plan)) return open > 0 ? { kind: "review", note: lastOpenText(n, open) } : { kind: "review" };
  plan.phase = n + 1;
  if (open > 0) return { kind: "wait", text: phaseOpenText(n, open, p) };
  return plan.gates === "phase" ? { kind: "wait", text: phaseDoneText(n, p) } : { kind: "next" };
}

/** A phase's end, once its commit is pushed: the counts read from it, then what comes next. */
async function endPhase(d: Deps, active: ActiveRun, settled: Settled): Promise<Next> {
  // the phase's commit is pushed: the next run starts from it, never from work an earlier pause kept
  forgetKept(d, active);
  const plan = recordOf(d, active)?.plan;
  if (plan === undefined) {
    await finish(d, active, settled);
    return "review";
  }
  // the last phase with `keep_plan: false`: the folder left the commit; its counts were read from the run's tree before
  // the export, so the open items' note is the kept folder's; the task goes to review
  if (droppedDir(d, active) !== null) {
    plan.dropped = true;
    const step = decidePhase(plan, d.config.mentions.prefix);
    d.state.save();
    await finish(d, active, settled, step.kind === "review" ? step.note : undefined);
    return "review";
  }
  const view = await notePlan(d, active, plan.change ?? settled.change);
  if (view !== null && !view.ok) {
    await hold(d, active, planInvalidText(view.why), active.run_id);
    return "held";
  }
  const step = decidePhase(plan, d.config.mentions.prefix);
  d.state.save();
  if (step.kind === "review") {
    await finish(d, active, settled, step.note);
    return "review";
  }
  if (step.kind === "wait") {
    await hold(d, active, step.text, active.run_id);
    return "held";
  }
  return "phase";
}

const NO_TRIGGER: RunTrigger = { item: "", author: "", message: "" };

/**
 * The phase the record names, in a fresh run on the draft's branch, once the last run ended (its slot free). A start
 * that cannot begin waits for a person's `go` with the reason (the plan's draft closed, the host unreachable); with the
 * approved budget used up, the task waits for budget.
 */
export async function continuePhases(d: Deps, at: ActiveRun): Promise<void> {
  const p = d.config.mentions.prefix;
  const n = recordOf(d, at)?.plan?.phase ?? 1;
  const repo = repoFor(d, originOf(d, at));
  if (!repo) return hold(d, at, phaseStuckText(n, `${originOf(d, at)} is not enabled on this box.`, p));
  try {
    const detail = await threadContext(d, at);
    const start = { source: at.source, thread: at.thread, repo: repo.slug, thread_short: detail.thread_short ?? "", ...(at.number !== undefined ? { number: at.number } : {}) };
    const pull = await findAgentPull(d, repo, start);
    if (pull === null) return hold(d, at, phaseStuckText(n, "the plan's draft is not open.", p));
    if (await waitForBudget(d, at)) return;
    const open = async (active: ActiveRun): Promise<void> => {
      await beginPhase(d, active, repo);
    };
    const started = await startCorrection(d, repo, pull, start, [], at.trigger ?? NO_TRIGGER, open);
    // a blocked start blocked the task with its reason; a start asked again would wait for nothing: the person's `go` asks
    if (started === "retry") await hold(d, at, phaseStuckText(n, NOT_BEGUN, p));
  } catch (error) {
    // the thread gets a fixed sentence: an error's text can hold the box's paths or the agents' words; the log has it
    d.log({ level: "warn", msg: "a phase could not start", repo: at.repo, thread: at.thread, phase: n, error: redact(errorMessage(error), secrets(d)) });
    await hold(d, at, phaseStuckText(n, PHASE_ERROR, p));
  }
}

/**
 * A phase's target over the correction's (`base`), else null: the same delivery, then the phase's end instead of
 * review, and after the run ended the next phase (or the steers queued during a last delivery, as review takes them).
 */
export function phaseTarget(d: Deps, active: ActiveRun, base: Target): Target | null {
  if (phaseOf(d, active) === null) return null;
  let next: Next = "held";
  return {
    ...base,
    // nothing on the thread: the phase's full summary on the draft; the last phase's end posts the delivery
    reply: async (dd, run, settled, summary) => {
      const { summary: full } = await base.reply(dd, run, settled, summary, true);
      return { text: null, ...(full !== undefined ? { summary: full } : {}) };
    },
    end: async (dd, run, settled) => {
      next = await endPhase(dd, run, settled);
    },
    done: (dd, run, settled) => {
      base.done(dd, run, settled);
      carryDelivered(dd, run);
    },
    after: async (dd, run) => {
      if (next === "phase") await continuePhases(dd, run);
      else if (next === "review") await correctWithSteers(dd, run);
    },
  };
}
