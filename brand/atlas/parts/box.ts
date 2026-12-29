// A box: the computer, and in it the agents' room. The lanes are in bays, a bay for each project (or a repository outside
// one), with its memory behind it. A lane is one run: one branch, with a copy of the code that no other has. It opens as the run
// comes and closes behind it, so there is no empty one. A border is round each project, and a lighter one round each lane in it (group.ts). A person's sessions are
// no runs: they are outside the room, on its near side (session.ts). Everything goes one way: from GitHub by the bot to the lanes, and through the secrets proxy to the bot and GitHub.
import type { Box, Run, Session, Unit } from "../data.ts";
import { ease } from "../math.ts";
import { comes, goes } from "../motion.ts";
import { changesOf, shortOf, unitOf, unitsOf } from "../data.ts";
import { isProject, projectRows, repoRows, severalRows, takenRows } from "../status.ts";
import type { Drawing, Point } from "../draw.ts";
import { begins, ends, type End, githubAt, mostOf, triggerAt } from "./host.ts";
import { lane } from "./lane.ts";
import { group, type Group, HOLDS, orderOf, projectId, repoId } from "./group.ts";
import { rack } from "./memory.ts";
import { area, NAMED, proxyName } from "./proxy.ts";
import { DEEP, session } from "./session.ts";
import { AREA, CHANGE, DOOR, HULL, LANE, PORT, PROXY, ROAD_IN, ROAD_OUT, EDGE, SIDE_ROAD } from "./sizes.ts";
import { lid, TILE } from "./tile.ts";
import { askedOf } from "./trigger.ts";

export interface Row {
  id: string;
  bay: string;
  /** The repository it works on. */
  repo: string;
  run: Run;
  /** Its middle; how much of it is there, 0 … 1, and so how wide it is; and how wide the passage behind its bay is. */
  z: number;
  share: number;
  wide: number;
  passage: number;
}
/** A person's session, and where it is. */
interface Desk {
  id: string;
  session: Session;
  /** 0 … 1: how much of its place is open. */
  share: number;
  z: number;
}

/** Between two repositories of a project. */
const APART = 0.7;
/** Behind each bay: its memory, or a passage. */
export const behind = (box: Box): number => (box.memory ? 1.7 : 1.3);

/** From the room to the first session, and between two. */
const OUTSIDE = 0.7;
/** From this share of its place on, a session that comes is clear of the lanes. */
const CLEAR = 0.72;
/** The far side of the agents' room. It stays where it is, and so do the road to GitHub and all that is on it, when a lane opens or closes. */
export const FAR = -8;
/** The lanes of a box from its far side to its near one, one for each run, and where their room ends; then the sessions, and where the last ends. A lane opens as its run comes and closes behind it, and the others make room. */
export function rowsOf(box: Box): { rows: Row[]; near: number; desks: Desk[]; end: number } {
  const order = orderOf(box).map((unit) => unit.name);
  const all = box.runs.map((run) => ({ id: `run-${run.id}`, bay: unitOf(run), repo: run.repo, run, share: ease(0, 1, run.moves?.lane ?? 1) }))
    .sort((a, b) => order.indexOf(a.bay) - order.indexOf(b.bay) || a.repo.localeCompare(b.repo) || a.id.localeCompare(b.id));
  const most = (of: typeof all): number => Math.max(0, ...of.map(({ share }) => share));
  let z = FAR;
  const rows = all.map((row): Row => {
    const bay = all.filter((other) => other.bay === row.bay);
    const [same, before] = [bay.filter((other) => other.repo === row.repo), bay.slice(0, bay.indexOf(row))];
    z += !before.length ? behind(box) * most(bay) : same[0] === row ? APART * Math.min(most(same), most(before)) : 0;
    const wide = LANE * row.share;
    z += wide;
    return { ...row, z: z - wide / 2, wide, passage: behind(box) * most(bay) };
  });
  // With no run, the room is there, and has no lane.
  const near = Math.max(z, FAR + LANE + behind(box));
  let end = near;
  const desks = box.sessions.map((one, n): Desk => {
    const share = ease(0, 1, one.there ?? 1);
    end += (DEEP + OUTSIDE) * share;
    return { id: `session-${box.name}-${n}`, session: one, share, z: end - (DEEP / 2) * share };
  });
  return { rows, near, desks, end };
}

/** The road to GitHub is level with the far side of the room: the event listeners at its ends are outside the room, so they need no floor of their own. */
export const GATEWAY = FAR - 1;

export interface BoxLook {
  /** The run that is looked at, and how near: 0 … 1. At 1 the box is as deep as its one lane, and the road is the lane's. */
  run: string | null;
  near: number;
  host: string | undefined;
}
const mix = (a: number, b: number, k: number): number => a + (b - a) * k;

interface Frame {
  here: Row | undefined;
  /** How near by it is, and from half of that on, the one run that is drawn. */
  k: number;
  focused: Run | null;
  rows: Row[];
  /** The room, from its far side to its near one, and where the road to GitHub is. */
  z0: number;
  z1: number;
  gate: number;
  desks: Desk[];
  /** Where the sessions end. */
  end: number;
}
function frameOf(one: Box, look: BoxLook): Frame {
  const { rows, near, desks, end } = rowsOf(one);
  const here = rows.find((row) => row.run.id === look.run);
  const k = here ? look.near : 0;
  const focus = here?.z ?? 0;
  return { here, k, focused: k > 0.5 ? (here?.run ?? null) : null, rows, z0: mix(FAR, focus - LANE / 2 - behind(one), k), z1: mix(near, focus + LANE / 2, k), gate: mix(GATEWAY, focus - SIDE_ROAD, k), desks, end: mix(end, focus + LANE / 2, k) };
}

/** A computer round what is in it: its middle, and how deep it is. */
export const plate = (d: Drawing, z: number, deep: number, wide = HULL.x1 - HULL.x0, much = 0.4, dash = false): void => d.wire([HULL.middle, 0.15, z], [wide, 0.3, deep], "ink", much, { under: true, dash, fill: 0.015 });
/** The computer itself. `grown`: 0 it is a tile among the others, 1 it is as large as what is in it. */
export function hull(d: Drawing, one: Box, look: BoxLook, grown: number): void {
  const { k, z0, end } = frameOf(one, look);
  const [from, to] = [z0 - 0.6 - 1.7 * (1 - k), end + 0.6];
  const reached = one.state !== "unreachable";
  plate(d, mix(0, (from + to) / 2, grown), mix(TILE, to - from, grown), mix(TILE, HULL.x1 - HULL.x0, grown), d.look.asked === `box-${one.name}` && grown === 0 ? 1 : reached ? 0.4 : 0.6, !reached);
}

/** How much of what the runs leave is there: the last one that goes is the first that is seen. */
const landsOf = (runs: readonly Run[]): number => Math.max(0, ...runs.map(({ going, moves }) => ease(0.8, 1, going) * (1 - (moves?.cleared ?? 0))));

/** The roads outside the lanes, and what is at their ends: GitHub, the trigger, the bot, and what landed. */
function roads(d: Drawing, one: Box, look: BoxLook, { here, k, focused, rows, gate }: Frame): void {
  // The lanes' road goes to the last of them, and to one that opens or closes as far as that is there.
  const last = rows.filter((row) => !focused || row === here).reduce((to, { z, share }) => to + (z - to) * share, gate);
  d.line([[githubAt("in", 1 - k), PORT, gate], [ROAD_IN, PORT, gate], [ROAD_IN, PORT, last]], "ink", 0.4, { floor: true });
  const places = mostOf(here?.run);
  d.line([[ROAD_OUT, PORT, last], [ROAD_OUT, PORT, gate], [githubAt("out", 1 - k, places), PORT, gate]], "ink", 0.4, { floor: true });
  for (const x of [HULL.x0 - 0.2, HULL.x1 + 0.7]) d.line([[x - 0.3, PORT, gate - 0.3], [x, PORT, gate], [x - 0.3, PORT, gate + 0.3]], "ink", 0.7, { floor: true });
  const end = (part: "coming" | "going"): End => ({ host: look.host, places, run: focused, apart: 1 - k, lands: landsOf(focused ? [focused] : one.runs), busy: one.runs.some((run) => run[part] > 0 && run[part] < 1) });
  d.at([0, 0, gate], () => {
    const asked = askedOf(one, focused);
    begins(d, { ...end("coming"), source: (asked?.task ?? one.runs[0])?.source }, asked);
    ends(d, end("going"), one.runs);
  });
}

/** From the first lane to the last of a bay, or one lane. */
interface Span {
  from: number;
  to: number;
  /** How much of it is there. */
  share: number;
}
interface Bays {
  bays: Map<string, Span & { passage: number }>;
  /** The lanes of the runs, by their rows. */
  runs: Map<string, Span & { bay: string; repo: string; run: Run }>;
}
/** What is in a lane is seen once there is room for it, and is gone before the lane closes over it. */
const seenOf = (share: number): number => ease(0.55, 1, share);
/** The rows that are drawn, each where it is now, and the bays they make. */
function lanes(d: Drawing, one: Box, { here, k, rows, gate }: Frame, units: readonly Unit[]): Bays {
  const [bays, runs]: [Bays["bays"], Bays["runs"]] = [new Map(), new Map()];
  for (const row of k > 0.5 && here ? [here] : rows) {
    const { z, wide, share, bay, repo, passage } = row;
    const [from, to, had] = [z - wide / 2, z + wide / 2, bays.get(bay)];
    bays.set(bay, { from: had?.from ?? from, to, share: Math.max(had?.share ?? 0, share), passage });
    runs.set(row.id, { from, to, share, bay, repo, run: row.run });
    const unit = units.find(({ name }) => name === bay);
    if (unit) d.at([0, 0, z], () => {
      d.line([[ROAD_IN, PORT, 0], [DOOR, PORT, 0]], "ink", 0.4, { floor: true });
      d.line([[EDGE, PORT, 0], [ROAD_OUT, PORT, 0]], "ink", 0.4, { floor: true });
      const first = rows.find((other) => other.bay === bay) as Row;
      const back = mix(first.z - first.wide / 2 - z, -LANE / 2, k) - passage / 2 + 0.2;
      const road = (from: number, turn: number): Point[] => [[from, PORT, gate - z], [turn, PORT, gate - z], [turn, PORT, 0]];
      lane(d, row.run, { box: one, unit, into: road(triggerAt(1 - k), ROAD_IN), out: road(CHANGE, ROAD_OUT).reverse(), rack: one.memory ? back : null });
    }, seenOf(share));
  }
  return { bays, runs };
}

/** The memory of each bay, behind its first lane, and what its runs do with it. What one kept is there for as long as its lane. */
function racks(d: Drawing, one: Box, focused: Run | null, bays: Bays["bays"], units: readonly Unit[]): void {
  for (const [name, { from, share, passage }] of bays) {
    const unit = units.find((other) => other.name === name);
    if (!unit) continue;
    const uses = one.runs.filter((run) => unitOf(run) === name && (!focused || run === focused)).flatMap(({ memory, moves }) => (memory ? [{ memory, stays: Math.min(ease(0, 1, moves?.lane ?? 1), 1 - ease(0, 0.7, moves?.cleared ?? 0)) }] : []));
    d.at([0, 0, from - passage / 2 + 0.2], () => rack(d, unit, uses), seenOf(share));
  }
}

const listed = (names: readonly string[]): string => (names.length > 2 ? `${names[0]} + ${names.length - 1} more` : names.join(" + "));
/** The name of a repository with one run opens it. Of several, each lane opens its own. */
const onlyRun = (runs: readonly Run[]): string | undefined => (runs.length === 1 ? `run:${(runs[0] as Run).id}` : undefined);
/** Whose the lanes are: a project's border first, and in it one round each run's lane, with its repository's name. */
function borders(d: Drawing, one: Box, { focused }: Frame, { bays, runs }: Bays, units: readonly Unit[]): void {
  const [x0, x1] = [DOOR + 0.1, EDGE - 0.1];
  // Near by, the lane's border is round all that its run works in.
  const several = focused && focused.members.length > 1 ? focused : null;
  for (const unit of units) {
    const bay = bays.get(unit.name);
    if (!bay) continue;
    const project = isProject(unit);
    // Clear of its neighbours, and shut when its lane is.
    const far = bay.from - bay.passage + 0.3 * bay.share;
    const over = project ? 0.38 : 0;
    const inside = [...runs.values()].filter((row) => row.bay === unit.name).map(({ repo, run, from, to, share }, n, all): Group => {
      // A second run of a repository, where its limit allows one, has a lane and a border of its own, and the name is there once.
      const same = all.slice(0, n).filter((row) => row.repo === repo).length;
      const id = repoId(unit.name, repo);
      const z = project ? [from + 0.3 * share, to - 0.3 * share] as const : [n ? from + 0.05 * share : far, to - 0.05 * share] as const;
      const its = several ? several.members.map((member) => member.repo) : [repo];
      const left = focused ? changesOf(focused).find((other) => other.repo === repo)?.change : null;
      return {
        shown: seenOf(share), id: same ? `${id}-${same + 1}` : id, silent: same > 0, title: its.join(" + "), name: listed(several ? its.map(shortOf) : its), short: listed(its.map(shortOf)),
        rows: several ? severalRows(one, several) : repoRows(one, repo, project ? unit.name : null, left ?? null, run),
        // Near by a repository's name is its page; where the whole box is seen it goes to the run.
        links: Object.fromEntries((focused?.members ?? []).flatMap(({ repo: name, url }) => (url ? [[name, url], [shortOf(name), url]] : []))),
        outer: !project, x: [x0 + over, x1 - over], z, on: (from + to) / 2,
        opens: focused ? undefined : onlyRun(one.runs.filter((run) => run.repo === repo && unitOf(run) === unit.name)),
      };
    });
    if (project) {
      const ends = inside.map((repo) => repo.on);
      const long = (names: readonly string[]): number => Math.max(...names.map((name) => name.length));
      // On a phone its name can be over a neighbour's too, so it is past the longest of all.
      const holds = { z: [Math.min(...ends) - HOLDS * bay.share, Math.max(...ends) + HOLDS * bay.share], letters: [long([...unit.repos, ...inside.map(({ name }) => name)]), long([...units.flatMap(({ repos }) => repos.map(shortOf)), ...inside.map(({ short }) => short)])] } as const;
      const [id, title, z] = [projectId(unit.name), `project ${unit.name}`, [far, bay.to - 0.05 * bay.share] as const];
      group(d, { id, shown: seenOf(bay.share), title, rows: projectRows(one, unit), name: unit.name, short: unit.name, outer: true, x: [x0, x1], z, on: far + 0.1 * bay.share, holds });
    }
    for (const repo of inside) group(d, repo);
  }
}

/** What says the secrets proxy. */
function words(d: Drawing, one: Box, { focused, z0, z1, end }: Frame): void {
  // Near by, its name is at its far end, past the lane.
  if (focused) proxyName(d, [PROXY + AREA / 2, 0, z0], "right");
  else proxyName(d, [ROAD_OUT, 0, end + 0.3], "near", 16);
  d.spot("proxy", [PROXY + AREA / 2, 0.3, focused ? (z0 + z1) / 2 - 1 : z1 - 1.5], 1.3, NAMED, [{ text: "a secret joins a request here, and no agent has it" }, { text: "only requests to a service go through it" }, ...(focused ? [] : takenRows(one))]);
}

export function box(d: Drawing, one: Box, look: BoxLook): void {
  const frame = frameOf(one, look);
  const { focused, k, z0, z1, desks } = frame;
  if (one.state === "unreachable" || one.state === "unread") return;

  const [middle, deep] = [(z0 + z1) / 2, z1 - z0];
  d.wire([(DOOR + EDGE) / 2, 0.3, middle], [EDGE - DOOR, 0.6, deep], "ink", 0.3, { under: true });
  if (one.state === "standby") lid(d, [(DOOR + EDGE) / 2, 0, middle], EDGE - DOOR, deep);

  const units = unitsOf(one);
  roads(d, one, look, frame);
  const bays = lanes(d, one, frame, units);
  for (const { id, session: own, share, z } of desks) d.at([0, 0, z], () => session(d, own, one, id), (1 - ease(0, 0.5, k)) * ease(CLEAR, 1, share));
  const ago = one.requests?.ago;
  area(d, z0, z1, 1, focused ? 0 : comes(ago, 0.3) * goes(ago === undefined ? undefined : ago - 1.4, 0.9));
  if (one.memory) racks(d, one, focused, bays.bays, units);
  borders(d, one, frame, bays, units);
  words(d, one, frame);
}
