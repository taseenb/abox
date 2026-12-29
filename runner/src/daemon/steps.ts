/**
 * What follows a session's turn (finish, next phase's start, verification, delivery) runs off the tick, so one run's
 * tests never stall another's polling. A run with a step in flight is not polled; `/abox stop` aborts its helper
 * connection and the step ends the run at its next boundary.
 */
import type { RunPhase, StepStage } from "../state.js";
import { errorMessage } from "../util.js";
import type { Deps } from "./deps.js";

interface Step {
  done: Promise<void>;
  abort: AbortController;
  stage: StepStage;
}

/**
 * A triage's end starts the build, a delivery the recovery resumes delivers, any other turn's end runs its checks
 * first.
 */
export function turnEndStage(phase: RunPhase): StepStage {
  if (phase === "triaging") return "starting building";
  if (phase === "delivering") return "delivering";
  return "verifying";
}

export class Steps {
  /** The daemon's deps, read when used: `makeDeps` builds them with this part in them. */
  private readonly deps: () => Deps;
  private readonly running = new Map<string, Step>();

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  has(runId: string): boolean {
    return this.running.has(runId);
  }

  get size(): number {
    return this.running.size;
  }

  signal(runId: string): AbortSignal | undefined {
    return this.running.get(runId)?.abort.signal;
  }

  stage(runId: string): StepStage | null {
    return this.running.get(runId)?.stage ?? null;
  }

  setStage(runId: string, stage: StepStage): void {
    const step = this.running.get(runId);
    if (step) step.stage = stage;
  }

  abort(runId: string): boolean {
    const step = this.running.get(runId);
    if (!step) return false;
    step.abort.abort();
    return true;
  }

  start(runId: string, step: (signal: AbortSignal) => Promise<void>, stage: StepStage): void {
    if (this.running.has(runId)) throw new Error(`run ${runId} already has a step in flight`);
    const abort = new AbortController();
    const done = (async () => {
      try {
        await step(abort.signal);
      } catch (error) {
        this.d.log({ level: "error", msg: "a run's step failed", run_id: runId, error: errorMessage(error) });
      } finally {
        this.running.delete(runId);
      }
    })();
    this.running.set(runId, { done, abort, stage });
  }

  async drain(): Promise<void> {
    while (this.running.size > 0) await Promise.all([...this.running.values()].map((step) => step.done));
  }
}
