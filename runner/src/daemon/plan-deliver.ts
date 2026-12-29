/**
 * A planning run's delivery. The plan folder alone is exported (`unit-pass.ts`), the tests step is skipped (no code
 * changed), the scan and the push run as a build's, and the draft opens on the task's branch with `renderPlanBody`.
 * Then the plan is read at the pushed commit (`readPlan`): the record's `plan` gets stage `approval`, its phases
 * (titles masked) or why it is not valid, and its change; the task waits on `approval`. A first plan posts one comment
 * on the issue (a person is needed); a revision (the `existing` target) posts the same comment, its first line "Plan
 * revised.". A first plan that exported nothing is blocked with the plan's own words (`planBlocked`). `deliver.ts` only
 * calls `planTarget` and `planBlocked`.
 */
import type { Git } from "../git.js";
import { NO_CHANGES_REASON, PLAN_NOT_WRITTEN } from "../run/blockclass.js";
import { postable } from "../run/comments.js";
import { MAX_PLAN_TITLE, type PlanResult } from "../run/planfiles.js";
import { renderPlanBody, renderPlanSummary, type PlanView } from "../run/plan-text.js";
import type { PublicTextScope } from "../safetext.js";
import type { ActiveRun } from "../state.js";
import { MAX_PLAN_INVALID, type PlanPhaseState } from "../state-plan.js";
import { redact } from "../util.js";
import { carryDelivered } from "./budgetwait.js";
import { accessFor, secrets } from "./context.js";
import type { Settled, Target } from "./deliver.js";
import type { Deps } from "./deps.js";
import { footerOf } from "./footer.js";
import { publicScope } from "./links.js";
import { sessionDirOf } from "./plan.js";
import { readPlan, type PlanRead } from "./planread.js";
import { writesPlan } from "../state-plan.js";
import { forgetKept, recordOf, setState } from "./threads.js";

/** The plan in `dir` at the branch's pushed head in agentd's repository (its own ref, else the remote's). */
export async function readPushedPlan(git: Pick<Git, "tryRun">, repoDir: string, branch: string, dir: string): Promise<PlanRead> {
  for (const ref of [`refs/heads/${branch}`, `refs/remotes/origin/${branch}`]) {
    const head = await git.tryRun(["rev-parse", "-q", "--verify", `${ref}^{commit}`], { cwd: repoDir });
    if (head.code === 0 && head.stdout.trim() !== "") return await readPlan(git, repoDir, head.stdout.trim(), dir);
  }
  return { ok: false, why: "The plan's commit could not be read." };
}

/** A phase's title as it may be posted: masked for the thread's scope, its file's name when nothing is left. */
function maskedTitle(title: string, file: string, scope: PublicTextScope | undefined): string {
  return [...postable(title, scope !== undefined ? { scope } : undefined, file).replace(/[\r\n]+/g, " ")].slice(0, MAX_PLAN_TITLE * 2).join("");
}

/** The plan as shown: its phases' masked titles and counts, or why it is not valid (masked as well). */
export function planViewOf(read: PlanResult, scope: PublicTextScope | undefined): PlanView {
  if (!read.ok) return { ok: false, why: postable(read.why, scope !== undefined ? { scope } : undefined, "The plan could not be read.").slice(0, MAX_PLAN_INVALID) };
  const phases = read.plan.phases.map((phase) => ({ file: phase.file, title: maskedTitle(phase.title, phase.file, scope), done: phase.done, total: phase.total }));
  return { ok: true, phases, ...(read.plan.estimate !== undefined ? { estimate: read.plan.estimate } : {}) };
}

/** The task's origin: the issue's repository, where the plan folder is. */
const originOf = (d: Deps, active: ActiveRun): string => recordOf(d, active)?.repo ?? active.repo;

/** The delivery's plan options: the draft's body from the pushed plan, read in the member's repository. */
export function planDelivery(d: Deps, active: ActiveRun, dir: string): { body(member: { git: Pick<Git, "tryRun">; access: { repoDir: string } }, scope: PublicTextScope | undefined): Promise<string> } {
  return {
    body: async (member, scope) => {
      const read = await readPushedPlan(member.git, member.access.repoDir, active.branch, dir);
      return renderPlanBody({ number: active.number ?? 0, prefix: d.config.mentions.prefix, plan: planViewOf(read, scope) });
    },
  };
}

/** The pushed plan read again, its facts on the record's `plan` (stage unchanged; the caller moves it). */
export async function notePlan(d: Deps, active: ActiveRun, change: string, url = ""): Promise<PlanView | null> {
  const plan = recordOf(d, active)?.plan;
  if (plan === undefined) return null;
  const slug = originOf(d, active);
  const read = await readPushedPlan(d.git.forRepo(slug), accessFor(d, slug).repoDir, active.branch, plan.dir);
  const view = planViewOf(read, await publicScope(d, slug, active.project, active.members));
  plan.change = change;
  if (url !== "") plan.url = url;
  if (view.ok) {
    plan.phases = view.phases.map((phase, index): PlanPhaseState => ({ file: read.ok ? read.plan.phases[index]!.file : "", title: phase.title, done: phase.done, total: phase.total }));
    delete plan.invalid;
    if (view.estimate !== undefined) plan.estimate = view.estimate;
    else delete plan.estimate;
  } else {
    delete plan.phases;
    delete plan.estimate;
    plan.invalid = view.why;
  }
  d.state.save();
  return view;
}

/** The plan delivered: stage `approval`, the task `waiting` on it (its reply says why when the plan is invalid). */
async function awaitApproval(d: Deps, active: ActiveRun, settled: Settled): Promise<void> {
  // the plan is pushed (or nothing changed): the approval's run starts from the draft, never from an earlier stop's work
  forgetKept(d, active);
  await notePlan(d, active, settled.change, settled.url);
  const plan = recordOf(d, active)?.plan;
  if (plan !== undefined) plan.stage = "approval";
  d.state.save();
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
}

/**
 * The plan's target over the build's or the correction's (`base`), else null: a first plan's reply is the issue's
 * summary; a revision's is the same, its first line "Plan revised." (or "The plan did not change." when the run changed
 * nothing), the link the first plan's draft. Both end waiting for approval.
 */
export function planTarget(d: Deps, active: ActiveRun, base: Target): Target | null {
  if (!writesPlan(recordOf(d, active)?.plan)) return null;
  const revision = active.correction === true;
  return {
    ...base,
    reply: async (dd, run, settled) => {
      const view = await notePlan(dd, run, settled.change, settled.url);
      const plan: PlanView = view ?? { ok: false, why: "The plan could not be read." };
      // a revision's settled outcome has no link (a correction's): the draft is the first plan's, on the record
      const url = settled.url !== "" ? settled.url : (recordOf(dd, run)?.plan?.url ?? "");
      const said = revision ? { revision: settled.record.status === "answered" ? "unchanged" as const : "revised" as const } : {};
      const text = renderPlanSummary({ url, prefix: dd.config.mentions.prefix, plan, ...said });
      return { text: redact(`${text}\n\n${footerOf(dd, run, { kind: "plan" }, run)}`, secrets(dd)) };
    },
    end: (dd, run, settled) => awaitApproval(dd, run, settled),
    // a revision at a gate spends the approved plan's budget
    done: (dd, run, settled) => {
      base.done(dd, run, settled);
      if (recordOf(dd, run)?.plan?.approved !== undefined) carryDelivered(dd, run);
    },
  };
}

/**
 * A run that delivers a plan and exported nothing: the plan's own block words, with the folder as its prompt named it
 * (a project's member folder first) and the verb that plans again; the plan is marked `unwritten` while the task is
 * blocked. Else null: the block keeps its words.
 */
export function planBlocked(d: Deps, active: ActiveRun, result: { reason: string }): string | null {
  const plan = recordOf(d, active)?.plan;
  if (result.reason !== NO_CHANGES_REASON || plan === undefined || !writesPlan(plan)) return null;
  plan.unwritten = true;
  const dir = sessionDirOf(d, active, plan.dir);
  return `${PLAN_NOT_WRITTEN} abox found no file in \`${dir}\`, the folder this task names. \`${d.config.mentions.prefix} retry\` plans again.`;
}
