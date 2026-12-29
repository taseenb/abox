/**
 * A stop is a cancel. A run in flight ends `cancelled`: its session was interrupted and its step ended, its slot is
 * released with its work kept on its branch (one local commit), and the task's record names what was kept for a retry.
 * A task with no run (waiting, review, blocked) is cancelled with nothing to abort. The stop's reply says who stopped
 * it, and whether the work is kept.
 */
import type { ActiveRun } from "../state.js";
import type { KeptWork } from "../state-threads.js";
import type { TaskState } from "../task.js";
import { carryEnded } from "./budgetwait.js";
import { keptOf } from "./cancelwords.js";
import { endRun } from "./context.js";
import type { Deps } from "./deps.js";
import { readHealth } from "./health.js";
import { ledgerKeys } from "./items.js";
import { writeBoxStatus } from "./status.js";
import { stoppedReply } from "./command-reply.js";
import { ensure, recordOf, setState, type ThreadRef } from "./threads.js";

/** Who stops a task: a person (their source id) or an admin (the CLI, the web: no person). */
export function noteStopper(d: Deps, at: ThreadRef, person: string | undefined): void {
  const record = ensure(d, at);
  if (person !== undefined && person !== "") record.stopped_by = person;
  else delete record.stopped_by;
}

/** The run cancelled: the task `cancelled`, its work kept, the ledger's `cancelled` line, the stop's reply. */
export async function cancelRun(d: Deps, active: ActiveRun, reason: string): Promise<void> {
  if (!d.store.get(active.run_id)) {
    d.log({ level: "warn", msg: "cancel: the run is no longer in flight; nothing to do", ...ledgerKeys(active) });
    return;
  }
  d.log({ level: "info", msg: "run stopped", ...ledgerKeys(active), phase: active.phase, reason });
  await setState(d, active, "stop", "cancelled", { from: "working", run_id: active.run_id });
  await d.trails.drainTrail(active);
  carryEnded(d, active);
  const kept = noteKept(d, active, await endRun(d, active, { keep: true }));
  d.state.save();
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "cancelled",
    phase: active.phase,
    reason,
    kept: [...new Set(kept.map((entry) => entry.branch))],
    cost_total_usd: active.cost_usd ?? 0,
    ...d.costs.ledgerSessionsOf(active),
    ...(d.costs.costView(active).unpriced ? { cost_unpriced: true } : {}),
    ...d.review.ledgerReview(active),
  });
  await stoppedReply(d, active, active);
  await readHealth(d);
  writeBoxStatus(d);
}

/** A task with no run cancelled (`waiting`, `review`, `blocked`): its change, if any, stays open. */
export async function cancelTask(d: Deps, at: ThreadRef, from: TaskState, person: string | undefined, note?: string): Promise<void> {
  noteStopper(d, at, person);
  await setState(d, at, "stop", "cancelled", { from });
  d.state.save();
  await stoppedReply(d, at, undefined, note);
}

/**
 * A run's end notes its kept work on the task: a repository's new keep replaces its earlier one, and an earlier keep
 * with nothing new (a clean tree: the branch still holds that commit) stays, until a delivery or a new task. Answers
 * what the task keeps.
 */
export function noteKept(d: Deps, at: ThreadRef, kept: readonly KeptWork[]): KeptWork[] {
  const record = recordOf(d, at);
  if (!record) return [...kept];
  const all = [...keptOf(record).filter((entry) => !kept.some((now) => now.repo === entry.repo)), ...kept];
  if (all.length > 0) record.kept = all;
  else delete record.kept;
  return all;
}
