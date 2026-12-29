/**
 * Holds no slot, session or worktree; keeps its verdict and branch (a correction its request), posts nothing (the
 * log and the ledger say why), and starts from what it kept once a decision says "run" (`resume.ts`).
 */
import type { Session } from "../contracts.js";
import { settleRun } from "../budgets.js";
import type { ActiveRun } from "../state.js";
import { nowIso } from "../util.js";
import { releaseRunSlot } from "./context.js";
import { ledgerKeys } from "./items.js";
import type { Deps } from "./deps.js";
import { holdsSlot } from "./runstore.js";
import type { Decision } from "./schedule.js";
import { noteActive } from "./threads.js";

async function releaseSlot(d: Deps, run: ActiveRun): Promise<void> {
  if (holdsSlot(run)) await releaseRunSlot(d, run);
}

export async function waitAgain(d: Deps, run: ActiveRun, kept: NonNullable<ActiveRun["waiting"]>): Promise<void> {
  await releaseSlot(d, run);
  run.phase = "waiting";
  run.session_id = "pending";
  run.prompt_queued = false;
  delete run.slot;
  delete run.resuming;
  run.waiting = kept;
  d.store.save(run);
}

/** The slot is released before the run stops holding it, so no run is given a tree being released. */
export async function enterWaiting(
  d: Deps,
  run: ActiveRun,
  decision: Decision,
  options: { triage?: Session; correction?: NonNullable<ActiveRun["waiting"]>["correction"] } = {},
): Promise<void> {
  await releaseSlot(d, run);
  if (options.triage) settleRun(run, d.costs.measuredCost(run, options.triage));
  run.phase = "waiting";
  run.session_id = "pending";
  run.prompt_queued = false;
  delete run.slot;
  run.waiting = {
    reason: decision.reason,
    since: nowIso(),
    ...(decision.blocker?.number !== undefined ? { blocker: decision.blocker.number } : {}),
    ...(options.correction ? { correction: options.correction } : {}),
  };
  d.store.save(run);
  d.ledger.appendEvent({
    ...ledgerKeys(run),
    stage: "build_waiting",
    reason: decision.reason,
    ...(decision.blocker?.number !== undefined ? { blocker: decision.blocker.number } : {}),
    ...(run.correction ? { correction: true } : {}),
  });
  // the wait posts no note (the log and the ledger say why), but a person may answer: the thread's polling clock
  // restarts (polling.ts)
  noteActive(d, run);
}
