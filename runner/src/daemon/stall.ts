/**
 * The stalled run: an agent turn whose agents do nothing for `limits.stall_min` minutes (no message, tool call or tool
 * result in the run's tree: `last_activity_at`) is stalled. Its turn is interrupted with a flag; the flagged
 * interrupt's outcome starts a new turn through the wake path with one fixed nudge; a second silent window blocks the
 * run. `limits.stall_nudge` false blocks at the first window; `limits.max_run_min` blocks a run that ran longer than
 * its start plus the limit, in a turn or before a waiting run starts again. Only `pollRun` calls `checkStall`, which
 * never runs during a step (the steps keep their own bounds). Not agentd's own loop watchdog (`watchdog.ts`).
 */
import type { Session } from "../contracts.js";
import { STALL_NUDGE } from "../harness/neutral.js";
import { STALLED_REASON } from "../run/blockclass.js";
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import { safeInterrupt } from "./context.js";
import type { Deps } from "./deps.js";
import { runtimeFor } from "./harnesses.js";
import { ledgerKeys } from "./items.js";
import { block } from "./outcome.js";

const MINUTE_MS = 60_000;

/** The run's last sign of life (ms): its agents' last activity, else its start; NaN when neither reads. */
function lastActivity(run: ActiveRun): number {
  return Date.parse(run.last_activity_at ?? run.started_at);
}

/** The block's words: the phase, the last activity's time, the settings. */
function stalledReason(run: ActiveRun, limits: Deps["config"]["limits"], last: number): string {
  const since = Number.isFinite(last) ? new Date(last).toISOString() : "its start";
  const how = run.stall?.nudged_at
    ? run.children?.held
      ? "; its lead was idle and the sessions under it stayed silent after an interrupt"
      : "; the agent was nudged once and stayed silent"
    : limits.stall_nudge ? "" : " and limits.stall_nudge is false";
  return `${STALLED_REASON}: no agent activity in its ${run.phase} turn since ${since} (limits.stall_min is ${limits.stall_min} min${how})`;
}

/**
 * The block's reason for a run past `limits.max_run_min` since its start, else null (0 is off). Read in a polled turn
 * and before a waiting run starts again (`resume.ts`); a step under way is not cut (the steps keep their own bounds).
 */
export function pastMaxRun(d: Deps, run: ActiveRun): string | null {
  const { max_run_min } = d.config.limits;
  const started = Date.parse(run.started_at);
  if (!(max_run_min > 0) || !Number.isFinite(started) || d.now() - started <= max_run_min * MINUTE_MS) return null;
  return `timed out: the run took longer than limits.max_run_min (${max_run_min} min) since it started at ${run.started_at}`;
}

/**
 * Checks one polled turn against the limits (after its activity was measured). True when it acted: the turn was
 * interrupted (and the run waits for the outcome) or the run was blocked; the poll then stops for this tick. `measured`
 * false (the tree's activity could not be read this tick): `max_run_min` still holds, and so does a flagged interrupt's
 * own window (it counts from the interrupt, not from the activity); the activity's window waits for a read.
 */
export async function checkStall(d: Deps, run: ActiveRun, measured = true): Promise<boolean> {
  const { stall_min, stall_nudge } = d.config.limits;
  const now = d.now();
  const late = pastMaxRun(d, run);
  if (late !== null) {
    await safeInterrupt(d, run);
    await block(d, run, late);
    return true;
  }
  if (!(stall_min > 0) || (!measured && !run.stall?.interrupted)) return false; // 0 is off (and a config without the key, a test's)
  const last = lastActivity(run);
  // a flagged interrupt that has not ended the turn yet: its own window from when it was sent
  const since = run.stall?.interrupted ? Date.parse(run.stall.at) : last;
  if (!Number.isFinite(since) || now - since <= stall_min * MINUTE_MS) return false;
  const nudge = stall_nudge && !run.stall?.nudged_at && !run.stall?.interrupted;
  d.ledger.appendEvent({
    ...ledgerKeys(run),
    stage: "stalled",
    action: nudge ? "interrupted" : "blocked",
    phase: run.phase,
    last_activity_at: Number.isFinite(last) ? new Date(last).toISOString() : null,
    stall_min,
  });
  if (!nudge) {
    await safeInterrupt(d, run);
    await block(d, run, stalledReason(run, d.config.limits, last));
    return true;
  }
  run.stall = { at: new Date(now).toISOString(), interrupted: true };
  d.state.save();
  d.log({ level: "warn", msg: "the run's turn is silent: interrupting it to nudge the agent", ...ledgerKeys(run), phase: run.phase, stall_min });
  await safeInterrupt(d, run);
  return true;
}

/**
 * The flagged interrupt's turn ended: an interrupted one gets the nudge (a new turn through the wake path, its
 * baseline the session's `turns`); one that ended otherwise goes on as any turn. A lead idle while sessions under it
 * work (`children.held`) is not ended by the interrupt: the interrupt counts as the nudge, its window starts now, and
 * a second silent window blocks the run (else it was interrupted at every tick and never blocked). True when it nudged
 * or blocked.
 */
export async function afterStallInterrupt(d: Deps, run: ActiveRun, info: Session): Promise<boolean> {
  if (!run.stall?.interrupted || info.state === "busy") return false;
  if (info.outcome !== "interrupted") {
    if (run.children?.held) {
      const at = new Date(d.now()).toISOString();
      run.stall = { at: run.stall.at, nudged_at: at };
      run.last_activity_at = at;
      d.log({ level: "warn", msg: "the stalled run's lead is idle while sessions under it stay silent: one more window", ...ledgerKeys(run), phase: run.phase });
    } else {
      delete run.stall;
    }
    d.state.save();
    return false;
  }
  try {
    await runtimeFor(d, run).prompt({ id: run.session_id, text: STALL_NUDGE, first: false, wake: true });
  } catch (error) {
    d.log({ level: "warn", msg: "could not nudge the stalled run's agent", ...ledgerKeys(run), error: errorMessage(error) });
    await block(d, run, `${stalledReason(run, d.config.limits, lastActivity(run))}; the nudge could not be sent: ${errorMessage(error)}`);
    return true;
  }
  const at = new Date(d.now()).toISOString();
  run.stall = { at: run.stall.at, nudged_at: at };
  run.baseline_idle = info.turns;
  run.last_activity_at = at;
  d.state.save();
  d.ledger.appendEvent({ ...ledgerKeys(run), stage: "stalled", action: "nudged", phase: run.phase });
  d.log({ level: "info", msg: "nudged the stalled run's agent in a new turn", ...ledgerKeys(run), phase: run.phase });
  return true;
}
