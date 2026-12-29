// agent-harness@1's activity, the same rule for every harness: `cost`'s `activity` is each session's
// last message, tool call or tool result, and a call still running counts as now, up to the bound on a call past its
// start. Each harness's render sets that bound on its tool and MCP calls, so a call has been stopped by then: a call
// that never ends does not keep a run looking busy.

/** The bound on one tool call or MCP call (ms): each harness's render sets it, and its `activity` counts up to it. */
export const CALL_BOUND_MS = 600_000;

/** A session's last activity (ms): its last update, and each running call (its start) as now until the bound; never past now. */
export function activityOf(updated: number, running: readonly (number | null)[], now: number, bound: number = CALL_BOUND_MS): number {
  let newest = updated;
  for (const ran of running) if (typeof ran === "number" && Number.isFinite(ran)) newest = Math.max(newest, Math.min(now, ran + bound));
  return Math.min(newest, now);
}
