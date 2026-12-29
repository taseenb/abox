/**
 * The end of a run whose task waits for a person (a pause, a budget, the answers to a round): the work kept as a local
 * commit, the slot released, the ledger's `paused` (with the caller's `more`), the status shown, then what the caller
 * says on the thread (`say`). `pause.ts` and `answers.ts` call it.
 */
import type { ActiveRun } from "../state.js";
import type { PausedBy } from "../state-threads.js";
import { noteKept } from "./cancel.js";
import { endRun } from "./context.js";
import type { Deps } from "./deps.js";
import { readHealth } from "./health.js";
import { ledgerKeys } from "./items.js";
import { writeBoxStatus } from "./status.js";

/** Why a kept run ended, as its ledger's `paused` line gives it. */
type KeptReason = PausedBy["reason"] | "budget" | "answers" | "confirm" | "push";

export async function endKept(d: Deps, active: ActiveRun, reason: KeptReason, say?: () => Promise<void>, more: Record<string, unknown> = {}): Promise<void> {
  await d.trails.drainTrail(active);
  const kept = noteKept(d, active, await endRun(d, active, { keep: true }));
  d.state.save();
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "paused",
    phase: active.phase,
    reason,
    kept: [...new Set(kept.map((entry) => entry.branch))],
    cost_total_usd: active.cost_usd ?? 0,
    ...d.costs.ledgerSessionsOf(active),
    ...more,
  });
  if (say) await say();
  await readHealth(d);
  writeBoxStatus(d);
}
