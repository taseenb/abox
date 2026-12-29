import type { LiveAgent, LiveView } from "@api/types";

import { roleOf, type TimelineRole } from "./run-timeline";
import { roleName, sessionName } from "./roles";

export type LiveRun = LiveView["runs"][number];

/** An agent of a run in flight, by its name, and the name of the agent that started it. */
export interface NamedAgent {
  agent: LiveAgent;
  role: TimelineRole;
  name: string;
  parent: string | null;
}

const startOf = (agent: LiveAgent): number => {
  const ms = agent.started_at === null ? Number.NaN : Date.parse(agent.started_at);
  return Number.isFinite(ms) ? ms : Infinity;
};
const byStart = (a: LiveAgent, b: LiveAgent) => startOf(a) - startOf(b) || a.session.localeCompare(b.session);

/** A run's agents, each one followed by those it started, in the order they started; several builders are numbered, and a lead has its session's number. */
export function agentsOf(agents: readonly LiveAgent[]): NamedAgent[] {
  const inOrder = [...agents].sort(byStart);
  const builders = inOrder.filter((agent) => roleOf(agent.agent) === "builder");
  const nameOf = (agent: LiveAgent): string => (builders.length > 1 && builders.includes(agent) ? `${roleName("builder")} ${builders.indexOf(agent) + 1}` : sessionName(agent.agent, agent.number));
  const parentOf = (agent: LiveAgent): LiveAgent | undefined => (agent.parent === agent.session ? undefined : agents.find((one) => one.session === agent.parent));
  const out: NamedAgent[] = [];
  const seen = new Set<LiveAgent>();
  const place = (agent: LiveAgent) => {
    if (seen.has(agent)) return;
    seen.add(agent);
    const parent = parentOf(agent);
    out.push({ agent, role: roleOf(agent.agent), name: nameOf(agent), parent: parent === undefined ? null : nameOf(parent) });
    for (const child of inOrder) if (parentOf(child) === agent) place(child);
  };
  for (const agent of inOrder) if (parentOf(agent) === undefined) place(agent);
  // a cycle the agents should never form leaves some unplaced: they follow
  inOrder.forEach(place);
  return out;
}

export function orderRuns(runs: readonly LiveRun[]): LiveRun[] {
  const slot = (run: LiveRun) => run.slot ?? Infinity;
  return [...runs].sort((a, b) => slot(a) - slot(b) || (a.started_at ?? "").localeCompare(b.started_at ?? "") || a.run_id.localeCompare(b.run_id));
}
