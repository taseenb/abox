import type { LiveView, StepStage } from "@api/types";

import { plural } from "./format";
import { roleName } from "./roles";
import type { LiveRun } from "./swarm";
import { NEUTRAL_WORDS, wordsIn, type Words } from "./words";

/** What a run in flight is doing, as the pages say it. */

const stepWords = (w: Words): Record<StepStage, string> => ({
  "starting building": "Starting the build",
  "starting correcting": "Starting the correction",
  verifying: "Verifying the change",
  delivering: `Delivering the ${w.change}`,
});

const phaseWords = (w: Words): Record<string, string> => ({
  triaging: `The ${roleName("triage")} is reading the ${w.thread}`,
  planning: "Planning",
  building: "Building",
  correcting: "Correcting",
  delivering: `Delivering the ${w.change}`,
  waiting: "Waiting for a slot",
});

/** The step in flight before the phase; a waiting run says why, in agentd's words (its Markdown marks left out). */
export function liveWords(run: Pick<LiveRun, "phase" | "step" | "session"> & { waiting?: string | null }, w: Words = NEUTRAL_WORDS): string {
  if (run.waiting) return `Waiting: ${run.waiting.replaceAll("`", "")}`;
  const step = run.step === null ? undefined : stepWords(w)[run.step];
  const phases = phaseWords(w);
  const doing = step ?? (run.phase === null ? "In flight" : Object.hasOwn(phases, run.phase) ? (phases[run.phase] as string) : run.phase);
  return run.session === undefined ? doing : `${doing}, session ${run.session}`;
}

/** How many runs are in flight and how many wait; empty with none. */
export function flightWords(runs: readonly Pick<LiveRun, "phase">[]): string {
  const waiting = runs.filter((run) => run.phase === "waiting").length;
  if (runs.length === 0) return "";
  return `${plural(runs.length - waiting, "run")} in flight${waiting > 0 ? `, ${waiting} waiting` : ""}`;
}

/** The accessible name of a figure of the box: how many runs are in flight, then each one and what it does. */
export function boxWords(runs: readonly LiveRun[], said: LiveView["words"] | undefined): string {
  if (runs.length === 0) return "No run is in flight. The agents are waiting.";
  return `${flightWords(runs)}. ${runs.map((run) => `${titleOf(run)}: ${liveWords(run, wordsIn(said, run.source))}`).join("; ")}`;
}

/** A run's thread, with its project. */
export const titleOf = (run: Pick<LiveRun, "thread" | "project">): string => (run.project !== undefined ? `${run.thread} (${run.project})` : run.thread);
