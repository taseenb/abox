import type { TaskState } from "../contracts.js";
import type { ActiveRun } from "../state.js";
import { blockHead, classifyBlock, recoveryOf, STOPPED_BY_ADMIN, STOPPED_BY_USER } from "../run/blockclass.js";
import { renderBlocked } from "../run/comments.js";
import { errorMessage, redact } from "../util.js";
import { endRun, secrets, safeInterrupt } from "./context.js";
import { renderContext } from "./links.js";
import { ledgerKeys } from "./items.js";
import type { Deps } from "./deps.js";
import { post } from "./post.js";
import { readHealth } from "./health.js";
import { writeBoxStatus } from "./status.js";
import { recordOf, setState } from "./threads.js";
import { unusedText } from "./steerrecord.js";
import { cancelRun, noteStopper } from "./cancel.js";
import { takeQueuedHold, takeQueuedPause } from "./pause.js";
import { runtimeFor } from "./harnesses.js";
import { carryEnded } from "./budgetwait.js";

function gone(d: Deps, active: ActiveRun, what: string): boolean {
  if (d.store.get(active.run_id)) return false;
  d.log({ level: "warn", msg: `${what}: the run is no longer in flight; nothing to do`, ...ledgerKeys(active) });
  return true;
}

export async function block(d: Deps, active: ActiveRun, reason: string): Promise<void> {
  if (gone(d, active, "block")) return;
  const clean = redact(reason, secrets(d));
  d.log({
    level: "error",
    msg: "run blocked",
    ...ledgerKeys(active),
    phase: active.phase,
    reason: clean,
  });

  // once, where the request was (the trigger's target: the change for a correction asked there); the steps are on the
  // box
  const context = await renderContext(d, active);
  const replyTo = active.trigger?.reply_to;
  try {
    // the steers still queued end with the task: said above the footer
    const unused = unusedText(recordOf(d, active)?.steers?.length ?? 0);
    await post(d, active, renderBlocked(clean, active.run_id, context) + (unused !== undefined ? `\n\n${unused}` : ""), { kind: "blocked", run: active, ...(replyTo !== undefined ? { replyTo } : {}), raise: true });
  } catch (error) {
    d.log({
      level: "warn",
      msg: "could not comment the blocked reason",
      repo: active.repo,
      thread: active.thread,
      error: errorMessage(error),
    });
  }
  await setState(d, active, "block", "blocked", { from: "working", run_id: active.run_id });
  await d.trails.drainTrail(active);
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "blocked",
    phase: active.phase,
    // the block's own reason, as the comment's first line gives it (a project's past `Nothing was pushed.`)
    reason: blockHead(clean).text,
    class: classifyBlock(clean),
    recover: recoveryOf(clean, context).join("\n"),
    cost_total_usd: active.cost_usd ?? 0,
    ...d.costs.ledgerSessionsOf(active),
    ...(d.costs.costView(active).unpriced ? { cost_unpriced: true } : {}),
    ...d.review.ledgerReview(active),
  });
  carryEnded(d, active);
  await endRun(d, active);
  await readHealth(d);
  writeBoxStatus(d);
}

/**
 * Before any model work was admitted: not a failed run (a host's rate limit: back off and retry, do not block the
 * thread). The thread leaves `working` for `to` (by default it takes back the start: idle).
 */
export async function releaseClaim(
  d: Deps,
  active: ActiveRun,
  reason: string,
  to: { state: TaskState; undo?: boolean } = { state: "idle", undo: true },
): Promise<void> {
  if (gone(d, active, "release")) return;
  d.log({
    level: "warn",
    msg: "claim released; the next discovery will retry",
    ...ledgerKeys(active),
    phase: active.phase,
    reason,
  });
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "claim_released",
    phase: active.phase,
    reason,
  });
  await endRun(d, active);
  await setState(d, active, "release", to.state, { from: "working", ...(to.undo ? { undo: true } : {}), run_id: active.run_id });
}

export async function endIfStopped(d: Deps, run: ActiveRun): Promise<boolean> {
  const current = d.store.get(run.run_id);
  // a run whose code was pushed (its delivery record) is delivered, not stopped; a pause asked during the step is taken
  if (!current?.stop_requested || current.delivery) {
    await takeQueuedPause(d, current ?? run);
    await takeQueuedHold(d, current ?? run);
    return false;
  }
  await interruptAndMeasure(d, current);
  await cancelRun(d, current, stopReason(current));
  return true;
}

/**
 * A stop interrupts the session, then reads it once more: the blocked comment and the ledger show what the lead spent,
 * also when the stop comes before its first priced poll. A failed read is logged; the block goes on with the last cost.
 */
async function interruptAndMeasure(d: Deps, run: ActiveRun): Promise<void> {
  if (!run.session_id || run.session_id === "pending") return;
  await safeInterrupt(d, run);
  try {
    await d.costs.measureRun(run, await runtimeFor(d, run).session({ id: run.session_id }));
  } catch (error) {
    d.log({ level: "warn", msg: "could not measure the stopped run; its cost is the last one read", ...ledgerKeys(run), error: errorMessage(error) });
  }
}

export function stopReason(run: ActiveRun): string {
  return run.stop_by === "admin" ? STOPPED_BY_ADMIN : STOPPED_BY_USER;
}

/**
 * A stop cancels the run. A run in its step is marked and its step aborted: the step ends it as stopped at its next
 * boundary. `then` runs after the mark and before the abort, or after the cancel. `person`: who stopped it (a source's
 * id; none from the box), kept on the task's record for the stop's reply.
 */
export async function stopRun(d: Deps, active: ActiveRun, by: "user" | "admin", then?: () => Promise<void>, person?: string): Promise<"marked" | "cancelled"> {
  noteStopper(d, active, by === "admin" ? undefined : person);
  if (d.steps.has(active.run_id)) {
    active.stop_requested = true;
    if (by === "admin") active.stop_by = "admin";
    d.store.save(active);
    await then?.();
    d.steps.abort(active.run_id);
    d.log({ level: "info", msg: "stop requested during the run's step", ...ledgerKeys(active), by });
    return "marked";
  }
  await interruptAndMeasure(d, active);
  await cancelRun(d, active, by === "admin" ? STOPPED_BY_ADMIN : STOPPED_BY_USER);
  await then?.();
  return "cancelled";
}
