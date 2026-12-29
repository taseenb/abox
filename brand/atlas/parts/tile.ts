// A box among others: a square, as large as every other whatever is in it. In it stand its projects and repositories, each
// with its code as plain blocks, the agent that has it now, and what it does when the pointer is on it. No lanes: those are in the box.
import type { Box, Run, State, Unit } from "../data.ts";
import { headOf, repoIn, shortOf, STATION_OF, unitOf, unitsOf } from "../data.ts";
import { ease } from "../math.ts";
import { countsOf, isProject, PLACE_NAMES, projectRows, repoRows, runRows, UNREAD, unitRows } from "../status.ts";
import type { Drawing, Note, Point } from "../draw.ts";
import { agent, driven, thereOf } from "./agent.ts";
import { AT_REST, comes, goes, turnOf } from "../motion.ts";

export const TILE = 12.5;
const PLOT = 5;
const APART = 2.85;
/** The plots there is room for; past them, how many more. */
const MOST = 4;

const mix = (a: number, b: number, k: number): number => a + (b - a) * k;
const highOf = (box: Box, repo: string): number => {
  const known = repoIn(box, repo);
  return known ? 0.2 + 0.13 * Math.log2(known.paths.length + known.more) : 0.8;
};

/** Seconds from one agent to the next, and from one state to the next: what was there is gone by the half of it, and the next is up at its end. */
const HANDS = 1;
/** How much of a run is there: it comes when its code does, and goes when it makes room. */
const hereOf = ({ coming, moves }: Run): number => ease(0, 1, coming) * comes(moves?.here, HANDS) * (1 - (moves?.cleared ?? 0));
/** How much of a state a run is in: it goes from one to the next. */
const inState = (run: Run, is: (state: State) => boolean): number => {
  const [now, was] = [run.state, run.moves?.from ?? run.state].map((state) => Number(is(state))) as [number, number];
  return hereOf(run) * (now + (was - now) * goes(run.moves?.state, HANDS));
};
const most = (all: readonly number[]): number => Math.max(0, ...all);

/** Over a repository: who has it. One goes down into the code before the next comes up from it, so there is one at a time. */
function over(d: Drawing, runs: readonly Run[], top: Point, n: number): void {
  let free = 1;
  const up = (there: number, draw: (at: Point, out: number) => void): void => {
    const out = ease(0.5, 1, there) * free;
    free *= 1 - ease(0, 0.5, there);
    if (out > 0.02) draw([top[0], top[1] + 0.5 + 0.88 * out, top[2]], out);
  };
  for (const run of runs) {
    const works = inState(run, (state) => state === "working");
    const agents = run.agents.map((one) => ({ role: one.role, there: Math.min(thereOf(one, HANDS), works) })).filter(({ there }) => there > 0);
    for (const { role, there } of agents.sort((a, b) => STATION_OF[b.role] - STATION_OF[a.role])) up(there, (at, out) => agent(d, role, at, top, out, n));
    // Between two agents, and when agentd has it.
    up(works, (at, out) => d.cube(at, 0.7 * out, "ink", 0.9));
  }
}

const HELD = [["waiting", "wait", "warn"], ["blocked", "cross", "error"]] as const;
/** What needs a person is at the block's near side, so an agent over the block never hides it. Where one waits and another is blocked, each makes room. */
function held(d: Drawing, runs: readonly Run[], [x, y, z]: Point): void {
  const all = HELD.map(([state]) => runs.map((one) => ({ one, much: inState(one, (its) => its === state) })).sort((a, b) => b.much - a.much)[0]);
  HELD.forEach(([, name, tone], n) => {
    const [mine, other] = [all[n], all[1 - n]];
    if (!mine || mine.much <= 0.04) return;
    const at: Point = [x + (n - 0.5) * 1.1 * (other?.much ?? 0), y, z];
    d.sign(name, at, d.look.states ? tone : "ink", { alpha: mine.much });
    if (mine.much > 0.5) d.spot(`run-${mine.one.id}`, at, 0.5, headOf(mine.one), runRows(mine.one), `run:${mine.one.id}`, { tie: at });
  });
}

export function plot(d: Drawing, box: Box, unit: Unit, way: Note["way"] = "near"): void {
  const runs = box.runs.filter((run) => unitOf(run) === unit.name);
  const awake = most(runs.map(hereOf));
  const says = unitRows(box, unit);
  const id = `unit-${box.name}-${unit.name}`;
  const on = d.look.asked === id;
  d.wire([0, 0.32, 0], [PLOT, 0, PLOT], "ink", on ? 1 : 0.24 + 0.26 * awake, { fill: on ? 0.13 : 0.05 * awake });
  const repos = unit.repos.slice(0, 4);
  const wide = repos.length > 1 ? 1.5 : 2;
  repos.forEach((repo, n) => {
    const [x, z] = repos.length > 1 ? [(n % 2 ? 1 : -1) * 1.15, repos.length > 2 ? (n < 2 ? -1 : 1) * 1.15 : 0] : [0, 0];
    const high = highOf(box, repo);
    const mine = runs.filter((run) => run.repo === repo);
    const busy = most(mine.map((run) => inState(run, (state) => state === "working" || state === "waiting" || state === "blocked")));
    d.solid([x, 0.32 + high / 2, z], [wide, high, wide], "ink", mix(0.24 + 0.1 * awake, 0.5, busy));
    over(d, mine, [x, 0.32 + high, z], n);
    held(d, mine, [x, 0.32, z + wide / 2]);
  });
  d.note(id, way === "near" || d.look.brief ? [0, 0.32, PLOT / 2 - 0.3] : [(way === "far" ? -0.5 : 0.5) * PLOT, 0.32, 0], d.look.brief ? "near" : way, 8, shortOf(unit.name), says, { few: awake > 0.5 ? shortOf(unit.name) : "", r: 0 });
  d.spot(id, [0, 0.6, 0], PLOT * 0.55, isProject(unit) ? `project ${unit.name}` : unit.name, isProject(unit) ? projectRows(box, unit) : repoRows(box, unit.name, null), `box:${box.name}`);
}

/** A person's sessions: a square of their own beside those of the runs, with the harness on the floor before each one's code. */
function desk(d: Drawing, box: Box, way: Note["way"]): void {
  const id = `sessions-${box.name}`;
  const on = d.look.asked === id;
  d.wire([0, 0.32, 0], [PLOT, 0, PLOT], "ink", on ? 1 : 0.5, { fill: on ? 0.13 : 0.05 });
  const all = box.sessions.slice(0, 2);
  const wide = all.length > 1 ? 1.5 : 2;
  all.forEach(({ repo }, n) => {
    const x = (n - (all.length - 1) / 2) * 2.3;
    const high = highOf(box, repo);
    d.solid([x, 0.32 + high / 2, -0.5], [wide, high, wide], "ink", 0.4);
    // as in parts/session.ts: a real box does not say what goes on in a session
    driven(d, [x, 0.33, wide / 2 + 0.45], [x, 0.33, wide / 2 - 0.5], box.real ? AT_REST : turnOf(d.look.beat, n));
  });
  const says = countsOf({ runs: [], sessions: box.sessions });
  d.note(id, way === "near" || d.look.brief ? [0, 0.32, PLOT / 2 - 0.3] : [(way === "far" ? -0.5 : 0.5) * PLOT, 0.32, 0], d.look.brief ? "near" : way, 8, "direct mode", says, { few: "direct mode", r: 0 });
  d.spot(id, [0, 0.6, 0], PLOT * 0.55, "direct mode", says, `box:${box.name}`);
}

/** What is under a box's name: where it is, or why nothing starts in it. */
export const stateOf = ({ state, place }: Box): string => (state === "unreachable" ? "no answer" : state === "unread" ? UNREAD : state === "standby" ? "on standby" : place === null ? "" : PLACE_NAMES[place]);

export function tile(d: Drawing, box: Box): void {
  d.spot(`box-${box.name}`, [0, 0, 0], TILE * 0.62, box.name, [{ text: stateOf(box) }, ...(box.state === "unread" && box.why ? [{ text: box.why }] : [])], `box:${box.name}`);
  if (box.state === "unreachable" || box.state === "unread") return;
  const units = unitsOf(box);
  const drawn: (Unit | null)[] = box.sessions.length ? [...units.slice(0, MOST - 1), null] : units.slice(0, MOST);
  drawn.forEach((unit, n) => {
    const at: Point = drawn.length === 1 ? [0, 0, 0] : [(n % 2 ? 1 : -1) * APART, 0, drawn.length === 2 ? 0 : (n < 2 ? -1 : 1) * APART];
    const way = drawn.length === 1 ? "near" : n % 2 ? "past" : "far";
    d.at(at, () => (unit ? plot(d, box, unit, way) : desk(d, box, way)));
  });
  const more = units.length - drawn.filter(Boolean).length;
  if (more > 0) d.note(`more-${box.name}`, [0, 0.3, TILE / 2], "near", 28, `+${more} more`, "", { few: "" });
  if (box.state === "standby") lid(d, [0, 0, 0], TILE - 0.6, TILE - 0.6);
}

/** Over a box on standby: nothing starts in it. */
export function lid(d: Drawing, [x, , z]: Point, wide: number, deep: number): void {
  d.wire([x, 1.9, z], [wide, 0, deep], "ink", 0.6, { fill: 0.1 });
  for (const sx of [-0.5, 0.5]) for (const sz of [-0.5, 0.5]) d.line([[x + sx * wide, 0.5, z + sz * deep], [x + sx * wide, 1.9, z + sz * deep]], "ink", 0.4);
}
