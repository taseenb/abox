import type { RunDetail } from "@api/types";

import { roleName } from "./roles";
import { orderRuns, type LiveRun } from "./swarm";
import { TIMELINE_ROLES } from "./run-timeline";

/** The most lanes a figure draws: they keep both lines of their captions (lanes.tsx, `heights`), and a frame takes under 1 ms of script. */
export const MOST_LANES = 8;

/** The runs that have a lane in the figure: those at work in the list's order, then the waiting ones, the most at most. `more`: the runs that are not drawn. */
export function lanesOf(runs: readonly LiveRun[], most = MOST_LANES): { runs: LiveRun[]; more: number } {
  const ordered = orderRuns(runs);
  const all = [...ordered.filter((run) => run.phase !== "waiting"), ...ordered.filter((run) => run.phase === "waiting")];
  return { runs: all.slice(0, most), more: Math.max(all.length - most, 0) };
}

export type Worker = (typeof TIMELINE_ROLES)[number];

/** Who worked on a run that is over, as its record says it: its sessions, its stages and its review rounds. */
export function workedOn({ sessions, stages, run }: Pick<RunDetail, "sessions" | "stages" | "run">): Worker[] {
  const agents = new Set(sessions.map((session) => session.agent));
  const had = (...names: string[]) => stages.some(({ stage }) => names.includes(stage));
  const signs: Record<Worker, boolean> = {
    triage: had("triage_started", "triage_verdict"),
    lead: had("build_started", "correction_started"),
    builder: false,
    reviewer: (run.review_rounds ?? 0) > 0,
  };
  return TIMELINE_ROLES.filter((role) => agents.has(role) || signs[role]);
}

/** "The triager, the lead and the builder worked on it". */
export function workedWords(roles: readonly Worker[]): string {
  if (roles.length === 0) return "No agent worked on it";
  const names = roles.map((role) => `the ${roleName(role)}`);
  const text = names.length === 1 ? (names[0] as string) : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  return `${text.charAt(0).toUpperCase()}${text.slice(1)} worked on it`;
}
