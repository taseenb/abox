/**
 * A run's words follow its work. The work is read from the task's plan on its record and whether the run is
 * a correction: a build, a correction, a revision of the plan (a correction while the plan is being written or waits for
 * approval) or phase N of M (the plan in its phases). From it come the commit subject's tail, a delivery comment's
 * footer kind (a revision posts none) and the answer to `go`. Pure: no I/O.
 * In `RunPhase` (run-state@1) a revision and a phase are `correcting` (a revision's session `planning`): only the words
 * a person reads differ.
 */
import type { TaskPlan } from "../state-plan.js";
import type { FooterKind } from "./footer.js";

type Work = "build" | "correction" | "revision" | { phase: number; of: number };

/** The work of a run: a build unless it is a correction; a correction of a planned task by the plan's stage. */
export function workOf(plan: Pick<TaskPlan, "stage" | "phase" | "phases"> | undefined, correction: boolean): Work {
  if (!correction) return "build";
  if (plan?.stage === "planning" || plan?.stage === "approval") return "revision";
  if (plan?.stage === "phases") {
    const n = plan.phase ?? 1;
    return { phase: n, of: Math.max(plan.phases?.length ?? n, n) };
  }
  return "correction";
}

/** The commit subject's tail: " [correction]", " [plan]", " [phase N]", none for a build. */
export function commitTail(work: Work): string {
  if (typeof work === "object") return ` [phase ${work.phase}]`;
  return work === "correction" ? " [correction]" : work === "revision" ? " [plan]" : "";
}

/** A correction's delivery comment's footer kind; a phase's names it (`phase 2 of 3`). */
export function workKind(work: Work): FooterKind {
  return typeof work === "object" ? `phase ${work.phase} of ${work.of}` : "correction";
}

/**
 * The answer to a `go` that started a phase, from the plan before it: a first approval (none recorded) starts phase
 * 1; a later `go` (a gate, items left open) starts the phase the record names.
 */
export function goAnswer(plan: Pick<TaskPlan, "approved" | "phase"> | undefined): string {
  return plan?.approved === undefined ? "abox approved the plan and started phase 1." : `abox started phase ${plan.phase ?? 1}.`;
}
