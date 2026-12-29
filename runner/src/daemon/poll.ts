import type { Permission, Session } from "../contracts.js";
import { HEADLESS_REJECTION, WAKE_TEXT, isComplete } from "../harness/neutral.js";
import { budgetBlockReason } from "../budgets.js";
import type { ActiveRun } from "../state.js";
import { spendsPlanBudget } from "../state-plan.js";
import { errorMessage, nowIso } from "../util.js";
import { safeInterrupt } from "./context.js";
import { ledgerKeys } from "./items.js";
import type { Deps } from "./deps.js";
import { finish } from "./finish.js";
import { block, endIfStopped } from "./outcome.js";
import { stopIfContextGone, type RunContext } from "./contexts.js";
import { stepWord } from "./deliver.js";
import { turnEndStage } from "./steps.js";
import { harnessOfRun, runtimeFor } from "./harnesses.js";
import { afterStallInterrupt, checkStall } from "./stall.js";
import { noteContext } from "./handoffpoint.js";
import { rotateAtIdle } from "./rotate.js";
import { noteQuestions } from "./answers.js";
import { askBudget, pauseOverdue } from "./pause.js";
import { noSession } from "./pushwait.js";
import { recordOf } from "./threads.js";

export async function pollRun(d: Deps, active: ActiveRun, instanceChanged: boolean, context: RunContext | undefined): Promise<void> {
  if (d.steps.has(active.run_id)) return;
  if (context && (await stopIfContextGone(d, active, context))) return;
  if (active.phase === "waiting") return;
  // an approved push has no session: its one step is the delivery, tried again each tick until it settles
  if (active.push !== undefined) {
    startStep(d, active, noSession(active));
    return;
  }

  let requests: Permission[] = [];
  try {
    requests = (await runtimeFor(d, active).permissions({ id: active.session_id })).permissions;
  } catch (error) {
    // A failed permission *list* is not a reason to abandon the turn; a failed reject is handled by the timeout path.
    d.log({
      level: "warn",
      msg: "could not inspect pending permissions",
      session_id: active.session_id,
      error: errorMessage(error),
    });
  }
  if (requests.length > 0) {
    const detail = requests
      .map((request) => `${request.action}:${request.resource}`)
      .join("; ");
    try {
      await runtimeFor(d, active).permissions({ id: active.session_id, reject: HEADLESS_REJECTION });
      d.log({
        level: "warn",
        msg: "rejected a pending permission request",
        session_id: active.session_id,
        requests: detail,
      });
    } catch (error) {
      d.log({
        level: "error",
        msg: "could not reject a pending permission request",
        session_id: active.session_id,
        requests: detail,
        error: errorMessage(error),
      });
    }
    await safeInterrupt(d, active);
    await block(d, active, `permission request rejected (abox runs headless): ${detail}`);
    return;
  }

  let info: Session;
  try {
    info = await runtimeFor(d, active).session({ id: active.session_id });
  } catch (error) {
    d.log({
      level: "warn",
      msg: "could not read the active session",
      session_id: active.session_id,
      error: errorMessage(error),
    });
    if (isTimedOut(d, active)) {
      await safeInterrupt(d, active);
      await block(d, active, "timed out while the harness server was unreachable");
    }
    return;
  }

  active.last_idle_ms = info.idle ?? 0;
  active.last_busy_ms = info.busy;
  const measured = await d.costs.measureRun(active, info);
  noteContext(active, info);
  noteQuestions(d, active, info);
  d.state.save();

  // a turn started on the harness's instance now (the step's next turn after the harness idled out) is no orphan
  const orphaned = instanceChanged && active.turn_instance !== d.state.data.server_instances[harnessOfRun(d, active)];
  if (orphaned && !active.resume_sent && info.busy !== null && !isComplete(info, active.baseline_idle)) {
    try {
      await runtimeFor(d, active).prompt({ id: active.session_id, text: WAKE_TEXT, first: false, wake: true });
      active.resume_sent = true;
      active.wake_at = nowIso();
      d.state.save();
      d.log({
        level: "info",
        msg: "woke an orphaned session after a server restart",
        session_id: active.session_id,
      });
    } catch (error) {
      d.log({
        level: "warn",
        msg: "could not wake the orphaned session",
        session_id: active.session_id,
        error: errorMessage(error),
      });
    }
  }

  // A stalled turn's flagged interrupt ends in its nudge, never in the step (stall.ts).
  if (await afterStallInterrupt(d, active, info)) return;

  // a pause's handoff not written within 10 minutes: the run ends paused with abox's own
  if (await pauseOverdue(d, active)) return;

  // A session reporting `interrupted` after the review-limit interrupt is finished; an outcome left over from an
  // earlier turn must not end this one.
  if (active.review_limit?.stopped && info.outcome === "interrupted") {
    startStep(d, active, info);
    return;
  }

  // A lead's idle ends the phase only once every session under it is idle too: a builder still working keeps the run
  // waiting (the caps and the turn's timeout below still hold it).
  if (isComplete(info, active.baseline_idle)) {
    const working = workingDescendants(d, active);
    // a handoff past the point rotates the session instead of ending the phase
    if (rotateAtIdle(d, active, info, working)) return;
    if (working === 0) {
      // a lead that had a turn of its own after they finished (woken by them) already reported: no prompt
      const reported = (info.idle ?? 0) > (active.children?.idle ?? Number.POSITIVE_INFINITY);
      if (active.children?.held && !active.children.nudged && !reported && (await nudgeLead(d, active, info))) return;
      startStep(d, active, info);
      return;
    }
    if (!active.children?.held) {
      active.children = { held: true, nudged: active.children?.nudged ?? false, idle: info.idle ?? 0 };
      d.state.save();
      d.log({ level: "info", msg: "the lead went idle while sessions under it work: the run waits for them", ...ledgerKeys(active), working });
    }
  }

  // A turn in flight is held to the caps every tick (a run can overshoot by one tick's spend). A completed turn
  // returned above: it is delivered with its full cost.
  const over = d.costs.budgetHitFor(active);
  if (over) {
    // a build's or a correction's lead hands off for it and the task waits on its budget: until then nothing else acts
    // on the run (the 10-minute bound above holds it); with no lead to ask (triage, delivery) it blocks
    if (await askBudget(d, active, over)) return;
    await safeInterrupt(d, active);
    await block(d, active, budgetBlockReason(over, d.config.mentions.prefix, spendsPlanBudget(recordOf(d, active)?.plan)));
    return;
  }
  if (await checkStall(d, active, measured)) return;

  await d.review.enforceReviewLimit(active);
  if (!d.store.get(active.run_id)) return;

  await d.trails.pumpTrail(active, info);
  d.files.note(active);

  if (active.resume_sent && active.wake_at) {
    const wokeAt = Date.parse(active.wake_at);
    if (Number.isFinite(wokeAt) && d.now() - wokeAt > d.tuning.recoveryGraceMs) {
      await safeInterrupt(d, active);
      await block(d, active, "the session did not resume after the server restart");
      return;
    }
  }

  if (isTimedOut(d, active)) {
    await safeInterrupt(d, active);
    await block(d, active, `timed out after ${Math.round(turnTimeoutMs(d, active) / 60_000)} minutes`);
  }
}

/** Not started while the run's source or the repo host is in back-off (the deferral is said once a window). */
function startStep(d: Deps, run: ActiveRun, info: Session): void {
  d.files.note(run); // what the turn did since its last tick
  if (d.backoff.sourceWaits(run.source)) {
    d.backoff.deferLog(stepWord(run), run.source, { repo: run.repo, thread: run.thread });
    return;
  }
  d.steps.start(run.run_id, async () => {
    try {
      await finish(d, run, info);
    } catch (error) {
      const current = d.store.get(run.run_id);
      d.log({ level: "error", msg: "the run's step failed", ...ledgerKeys(run), error: errorMessage(error) });
      if (current) await block(d, current, `the run's step failed: ${errorMessage(error)}`);
      return;
    }
    await endIfStopped(d, run);
  }, turnEndStage(run.phase));
}

/** The sessions under the lead still in a turn, from this tick's measurement (none known when it could not list them). */
function workingDescendants(d: Deps, active: ActiveRun): number {
  const tree = d.costs.live(active);
  return (tree?.sessions ?? []).filter((entry) => entry.id !== active.session_id && entry.state === "active").length;
}

/** The lead idled before its builders finished: prompted once to review and finish. False when it could not be. */
async function nudgeLead(d: Deps, active: ActiveRun, info: Session): Promise<boolean> {
  active.children = { ...active.children, held: true, nudged: true };
  try {
    await runtimeFor(d, active).prompt({ id: active.session_id, text: LEAD_NUDGE, first: false });
  } catch (error) {
    d.state.save();
    d.log({ level: "warn", msg: "could not prompt the lead after its sessions finished", ...ledgerKeys(active), error: errorMessage(error) });
    return false;
  }
  // the completion check compares `turns`: a harness may count them, so `idle` (a time) is never the baseline
  active.baseline_idle = info.turns;
  d.state.save();
  d.log({ level: "info", msg: "the sessions under the lead finished after it went idle: prompted it to finish", ...ledgerKeys(active) });
  return true;
}

const LEAD_NUDGE =
  "The sessions you started have finished. Review what they did, finish anything left, and end with your final summary.";

function isTimedOut(d: Deps, active: ActiveRun): boolean {
  const timeout = Date.parse(active.timeout_at);
  return Number.isFinite(timeout) && d.now() > timeout;
}

function turnTimeoutMs(d: Deps, active: ActiveRun): number {
  const timeout = Date.parse(active.timeout_at);
  const started = Date.parse(active.started_at);
  if (Number.isFinite(timeout) && Number.isFinite(started)) return timeout - started;
  return d.tuning.triageTimeoutMs;
}
