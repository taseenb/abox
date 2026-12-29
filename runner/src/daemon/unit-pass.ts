/**
 * A run's pass over its unit: `verifyAndDeliver` with the unit's members, a build's or a correction's (`deliver.ts`'s
 * two targets).
 */
import type { RepoConfig } from "../config.js";
import type { Session } from "../contracts.js";
import type { ThreadView } from "../run/prompts.js";
import type { DeliveryResult, DeliveryTarget } from "../run/verify.js";
import { verifyAndDeliver, type MemberAccess, type RecordedChange } from "../run/verify-unit.js";
import { changesOf } from "../state-changes.js";
import type { ActiveRun } from "../state.js";
import { unitOfRun } from "../units.js";
import { accessFor, deliverySecrets, diffStore, models, repoEnv, stepLedger, stepStop } from "./context.js";
import type { Deps } from "./deps.js";
import { publicScope } from "./links.js";
import { forgetKept, noteChanges, recordOf } from "./threads.js";
import { planningDir } from "./plan.js";
import { planDelivery } from "./plan-deliver.js";
import { droppedDir, planLinkOf, readTicksBeforeDrop } from "./phases.js";
import { commitTail, workOf } from "../run/work-words.js";

/**
 * The run's pass (`verifyAndDeliver`) over its unit's members: a build's drafts; a correction's push to a flat unit's
 * run change, or over a nested unit's recorded member changes (a member with an open one pushed fast-forward, a
 * first-time member's draft, a member whose change ended blocking it). The layout decides here only where each member
 * sits, its public scope, the correction's target and the task's origin.
 */
export async function unitPass(d: Deps, active: ActiveRun, repo: RepoConfig, detail: ThreadView, info: Session, summary: string, correction: boolean): Promise<DeliveryResult> {
  const unit = unitOfRun(d.config, active);
  const nested = unit.layout === "nested";
  const slot = active.slot ?? 0;
  const members: MemberAccess[] = [];
  const plan = planningDir(d, active);
  const origin = nested ? originOf(d, active) : repo.slug;
  const planLink = nested ? planLinkOf(d, active) : undefined;
  for (const member of unit.members) {
    const slug = member.repo.slug;
    // a planning run delivers the issue's repository alone: the plan folder is there
    if (plan !== null && slug !== origin) continue;
    members.push({
      repo: member.repo,
      git: d.git.forRepo(slug),
      // a flat unit's one member is the slot's tree; a nested unit's each in its folder, its own public scope
      access: accessFor(d, slug, slot, nested ? { name: unit.name, dir: member.folder } : undefined),
      ...repoEnv(d, slug),
      ...(nested ? { scope: await publicScope(d, slug, active.project, active.members) } : {}),
      // a planning run exports its plan folder alone, in the issue's own repository
      ...(plan !== null ? { only: [plan] } : {}),
    });
  }
  // the last phase with `keep_plan: false` drops the plan folder in the issue's repository, its counts read from the
  // run's tree first: open items the first time keep the folder for the phase's second run
  const home = members.find((member) => member.repo.slug === origin);
  if (home !== undefined && active.push === undefined) await readTicksBeforeDrop(d, active, home);
  const drop = droppedDir(d, active);
  if (drop !== null && home !== undefined) home.drop = [drop];
  const target: DeliveryTarget = correction && !nested ? { kind: "existing" } : await draftTarget(d, active, repo, info);
  return verifyAndDeliver({
    target,
    layout: unit.layout,
    origin,
    members,
    thread: detail,
    branch: active.branch,
    summary,
    ...deliverySecrets(d),
    stop: stepStop(d, active),
    ...stepLedger(d, active),
    ...diffStore(d, active),
    ...(d.health.host?.protected ? { protected: d.health.host.protected } : {}),
    ...(active.push ? { approved: active.push.members } : {}),
    ...(correction && nested ? { recorded: recordedOf(d, active) } : {}),
    // a plan's: no tests step, the draft's body from the pushed plan
    ...(plan !== null ? { plan: planDelivery(d, active, plan) } : {}),
    ...(planLink !== undefined ? { planLink } : {}),
    // a push's subject says the work: a correction, a revision of the plan, a phase
    tail: commitTail(workOf(recordOf(d, active)?.plan, correction)),
    // a change on the thread as soon as it opened: a later member's block keeps it
    onOpened: (slug, change) => {
      if (noteChanges(d, active, active.branch, [{ repo: slug, change: change.id }])) d.state.save();
      notePushed(d, active, slug);
      // a correction's own drafts, kept on the run: a later pass (a member's draft failed) still names them opened
      if (correction && nested) {
        active.opened = [...(active.opened ?? []), change.id];
        d.store.save(active);
      }
    },
    // the branch holds the work now: a retry after a block goes on from it, not from an earlier stop's
    onPushed: (slug) => notePushed(d, active, slug),
    log: d.log,
  });
}

/** A member's change holds this run's push: its kept work is forgotten, and a stop after it keeps none (`keepSlot`). */
function notePushed(d: Deps, active: ActiveRun, slug: string): void {
  forgetKept(d, active, slug);
  const member = active.members?.find((entry) => entry.repo === slug);
  if (member === undefined || member.pushed === true) return;
  member.pushed = true;
  d.store.save(active);
}

/** A new draft change per changed member. */
async function draftTarget(d: Deps, active: ActiveRun, repo: RepoConfig, info: Session): Promise<DeliveryTarget> {
  const started = Date.parse(active.started_at);
  // an approved push's text is about the run that made the change
  const held = active.push;
  return {
    kind: "draft",
    host: d.host,
    runID: held?.run.run_id ?? active.run_id,
    models: models(d, active),
    cost: held?.cost ?? d.costs.runCostOf(active, info),
    ...(held ? { approvedBy: held.approved_by } : {}),
    ...(active.review ? { review: active.review } : {}),
    ...(active.review_limit
      ? { reviewLimit: { rounds: active.review_limit.rounds, reason: active.review_limit.reason, findings: active.review_limit.findings } }
      : {}),
    durationMs: held?.duration_ms ?? (Number.isFinite(started) ? d.now() - started : 0),
    scope: await publicScope(d, repo.slug, active.project, active.members),
  };
}

/** The task's origin: the thread's repository (a correction may come from a sibling's change), else the run's. */
function originOf(d: Deps, active: ActiveRun): string {
  return recordOf(d, active)?.repo ?? active.repo;
}

/** The thread's recorded member changes, each with its end once it ended, and whether this run opened it. */
function recordedOf(d: Deps, active: ActiveRun): RecordedChange[] {
  return changesOf(recordOf(d, active) ?? active).map((entry) => ({
    repo: entry.repo,
    ...(entry.change !== undefined ? { change: entry.change } : {}),
    ...(entry.ended ? { ended: { state: entry.ended.state } } : {}),
    ...(entry.change !== undefined && active.opened?.includes(entry.change) ? { opened: true } : {}),
  }));
}
