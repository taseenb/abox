/**
 * A waiting run's start: "run" takes the lowest free slot and starts it from what it kept (its verdict, or a
 * correction's request), with no new triage.
 */
import { headroomShort } from "../capacity.js";
import type { Feedback } from "../feedback.js";
import type { ActiveRun } from "../state.js";
import type { ThreadView } from "../run/prompts.js";
import { unitOfRun } from "../units.js";
import { errorMessage } from "../util.js";
import { restartOwed } from "./admission.js";
import { startBuild } from "./build.js";
import { threadContext, ledgerKeys, wordsOf } from "./items.js";
import { repoFor } from "./context.js";
import { beginCorrection, findAgentPull, type AgentChange } from "./correction.js";
import type { Deps } from "./deps.js";
import { block, endIfStopped } from "./outcome.js";
import { othersOf, schedule } from "./schedule.js";
import { pastMaxRun } from "./stall.js";
import { waitAgain } from "./waiting.js";
import { harnessOfRun } from "./harnesses.js";
import { modelsBeforeWork } from "./modelsowed.js";
import { planningDir, startPlan } from "./plan.js";

function room(d: Deps, run: ActiveRun): boolean {
  // a waiting run starts a session: not while a restart waits for the runs in flight
  if (restartOwed(d) || d.reload.checkOwed) return false;
  if (d.store.room(unitOfRun(d.config, run)) !== null) return false;
  return !(d.capacity.headroom && headroomShort(d.capacity.headroom));
}

export async function reconsiderWaiting(d: Deps, due: boolean): Promise<void> {
  for (const run of d.store.list().filter((entry) => entry.phase === "waiting")) {
    if (!d.store.get(run.run_id) || d.steps.has(run.run_id)) continue;
    // past limits.max_run_min while it waited: blocked, never started again (its agent's start would be wasted)
    const late = pastMaxRun(d, run);
    if (late !== null) {
      await block(d, run, late);
      continue;
    }
    if (!room(d, run)) continue;
    if (!due && othersOf(d, run).length > 0) continue;
    const decision = await schedule(d, run, { quietIf: run.waiting?.reason });
    // the room is checked again: a step may have taken the last slot while the scheduler read the trees
    if (!d.store.get(run.run_id) || d.steps.has(run.run_id) || !room(d, run)) continue;
    if (decision.decision === "wait") {
      if (run.waiting && run.waiting.reason !== decision.reason) {
        run.waiting = { ...run.waiting, reason: decision.reason, ...(decision.blocker?.number !== undefined ? { blocker: decision.blocker.number } : {}) };
        d.store.save(run);
      }
      continue;
    }
    // its harness's models, deferred while its service was idle: one that does not answer keeps it waiting
    if (!(await modelsBeforeWork(d, harnessOfRun(d, run))) || !d.store.get(run.run_id) || d.steps.has(run.run_id) || !room(d, run)) continue;
    resume(d, run);
  }
}

function resume(d: Deps, run: ActiveRun): void {
  const kept = run.waiting;
  run.slot = d.store.freeSlot(unitOfRun(d.config, run)) ?? 0;
  // a planning run starts its planning session again, never a build
  const plans = !run.correction && planningDir(d, run) !== null;
  run.phase = run.correction ? "correcting" : plans ? "planning" : "building";
  run.session_id = "pending";
  run.prompt_queued = false;
  delete run.waiting;
  // kept until the session exists: a restart before then puts the run back to waiting (recovery.ts)
  if (kept) run.resuming = kept;
  d.store.save(run);
  d.log({ level: "info", msg: "a waiting run starts", ...ledgerKeys(run), slot: run.slot });
  d.steps.start(run.run_id, async () => {
    try {
      if (run.correction) {
        if (!kept?.correction) await block(d, run, "the correction kept no request to start from");
        else await resumeCorrection(d, run, kept.correction);
      } else if (!run.verdict) {
        await block(d, run, "the waiting build kept no triage verdict");
      } else if (plans) {
        await startPlan(d, run, run.verdict, null);
      } else {
        await startBuild(d, run, run.verdict, null);
      }
    } catch (error) {
      const current = d.store.get(run.run_id);
      if (current) await block(d, current, `could not start the waiting run: ${errorMessage(error)}`);
      return;
    }
    const current = d.store.get(run.run_id);
    if (current && current.session_id === "pending" && !current.stop_requested && kept) {
      await waitAgain(d, current, kept);
      return;
    }
    if (current?.resuming) {
      delete current.resuming;
      d.store.save(current);
    }
    await endIfStopped(d, run);
  }, run.correction ? "starting correcting" : "starting building");
}

async function resumeCorrection(d: Deps, active: ActiveRun, kept: { change: string; feedback: Feedback[] }): Promise<void> {
  const repo = repoFor(d, active.repo);
  if (!repo) {
    await block(d, active, `repository ${active.repo} is no longer configured`);
    return;
  }
  let pull: AgentChange | null;
  let detail: ThreadView;
  try {
    pull = await findAgentPull(d, repo, active);
    detail = await threadContext(d, active);
  } catch (error) {
    if (d.backoff.noteHostFailure("correction start", error)) return;
    throw error;
  }
  if (!pull || pull.id !== kept.change) {
    await block(d, active, `the correction's ${wordsOf(d, undefined).change} is no longer open`);
    return;
  }
  let diff = "";
  try {
    diff = (await d.host.diff({ id: pull.id })).diff;
  } catch {
    // context only, as at a correction's claim
  }
  await beginCorrection(d, active, repo, pull, detail, diff, kept.feedback, true);
}
