/**
 * Whether a new run may start now in a repository: no restart owed to the runs (the harness server's, an agents'
 * service's), slots, the day's reserved cap, and the box's live headroom (checked only where capacity was measured).
 */
import { reservationFits, spendOn } from "../budgets.js";
import { headroomShort } from "../capacity.js";
import type { WaitReason } from "../route.js";
import { nowIso } from "../util.js";
import { runUnpriced } from "./costs.js";
import type { Deps } from "./deps.js";
import { slotUnitOf } from "./thread-unit.js";
import type { ThreadRef } from "./threads.js";

/** `at`: the thread the run is of, whose unit is its record's; none for a new task (the configuration's). */
export function admission(d: Deps, repo: string, at?: ThreadRef): WaitReason | null {
  // a unit the runs use restarts between runs: a new run would hold it up, so it is queued until the restart; after a
  // reload a server that has not answered the model check yet (it may be starting) is waited for the same way
  if (restartOwed(d) || d.reload.checkOwed) return "restart-owed";
  // a thread whose project is gone needs no slot: its run is refused anyway
  const unit = slotUnitOf(d, repo, at);
  const slots = unit ? d.store.admission(unit) : null;
  if (slots) return slots;
  // With nothing in flight the day's own rule answers the request (the daily reply), so it is not queued for it. An
  // unpriced run needs no reservation and one in flight holds none; an approved push has no session, so it spends
  // nothing.
  const inFlight = d.store.list().filter((run) => run.push === undefined && !runUnpriced(d, run));
  if (!d.modelsUnpriced && inFlight.length > 0 && !reservationFits(d.config.limits, spendOn(d.state.data.spend, d.now()), inFlight)) {
    return "budget";
  }
  const short = d.capacity.headroom ? headroomShort(d.capacity.headroom) : null;
  if (short) {
    d.capacity.refusal = { reason: short, at: nowIso() };
    return short;
  }
  return null;
}

/** Whether abox owes a unit the runs use a restart (`restartowed.ts`): new runs wait for it. */
export function restartOwed(d: Pick<Deps, "restartOwed">): boolean {
  return d.restartOwed() !== null;
}
