import { liveBox, type LiveRunFacts } from "@brand/atlas/adapt.ts";
import { type Box, PLACES, TYPES, type World } from "@brand/atlas/data.ts";

/** What the client says of each box: `allSay` in cli/internal/cmds/webcmd/glances.go, and in it `box.Glance`. */
export interface Glance {
  standby?: boolean;
  quiet?: boolean;
  units: readonly { name: string; project?: boolean; repos: readonly string[] }[];
  runs: readonly { id: string; repo: string; project?: string; type?: string; phase: string; step?: string; waiting?: boolean; started_at?: string; agents: readonly { role: string; state: "active" | "idle" | "done" }[] }[];
  sessions: readonly { harness: string; repo?: string; project?: string; started_at: string }[];
  queue: readonly { repo: string; project?: string }[];
  today_usd?: number;
}
export interface Say {
  name: string;
  place?: string;
  state: "asking" | "on" | "away" | "unread" | "old";
  seen?: string;
  says?: Glance;
}
export interface Answer {
  now: string;
  boxes: readonly Say[];
}

/** What a box that is not read waits for. */
const WHY: Readonly<Record<string, string>> = { unread: "press it to log in", old: "its abox needs an update" };
const clockOf = (at: string): string => new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

export function boxOf({ name, place: where, state, seen, says }: Say, now: number): Box {
  const place = PLACES.find((one) => one === where) ?? null;
  const more = says && {
    units: says.units.map((unit) => ({ name: unit.name, repos: unit.repos })),
    queue: says.queue.map(({ repo }) => ({ source: "", ref: "", repo, title: null, type: null })),
    today: says.today_usd ?? null,
  };
  const runs = (says?.runs ?? []).map((run): LiveRunFacts => ({
    run_id: run.id, thread: "", repo: run.repo, ...(run.project ? { project: run.project } : {}), phase: run.waiting ? "waiting" : run.phase, step: run.step ?? null, type: TYPES.find((one) => one === run.type) ?? null, change: null, started_at: run.started_at ?? null,
    cost_usd: null, review_rounds: null, waiting: null,
    agents: run.agents.map((agent, n) => ({ session: String(n), agent: agent.role, model: null, state: agent.state, started_at: null })),
  }));
  const box = liveBox({ name, place }, { runs, sessions: says?.sessions ?? [], records: [] }, now, more);
  if (state === "on") return says?.standby ? { ...box, state: "standby" } : says?.quiet ? { ...box, state: "unread", why: "its agents say nothing: see abox status" } : box;
  if (state === "away") return { ...box, state: "unreachable", seen: seen ? clockOf(seen) : null };
  return { ...box, state: "unread", ...(WHY[state] ? { why: WHY[state] } : {}) };
}

export const worldOf = ({ now, boxes }: Answer): World => ({ client: "this computer", boxes: boxes.map((one) => boxOf(one, Date.parse(now))) });
