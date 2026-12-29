// The world, drawn: the person's laptop in the middle, the boxes round it, and the box or the run that is looked at. One
// set of coordinates holds all three views, so going from one to another is the eye moving, and each part drawn nearer. Pure.
import type { Box, World } from "./data.ts";
import { isExample, PLACES } from "./data.ts";
import { ease } from "./math.ts";
import { type Detail, Drawing, type Look, type Point } from "./draw.ts";
import { behind, box, type BoxLook, FAR, GATEWAY, hull, plate, rowsOf } from "./parts/box.ts";
import { HOVER } from "./parts/code.ts";
import { githubAt, mostOf } from "./parts/host.ts";
import { link } from "./parts/link.ts";
import { HIGH } from "./parts/proxy.ts";
import { DEEP, LAPTOP, laptop, session } from "./parts/session.ts";
import { HULL, LANE, PROXY, SERVICE, SIDE_ROAD, stationX } from "./parts/sizes.ts";
import { tile, TILE } from "./parts/tile.ts";
import { panelOf, ROOM } from "./status.ts";

/** What is looked at. Nothing: the whole world. */
export interface Focus {
  box: string | null;
  run: string | null;
  /** A part, alone: the end of that run's lane, with the secrets proxy and what goes through it; or the box's first session. */
  part?: "gate" | "session";
}
/** How near the eye is: 0 the world, 1 a box, 2 a run; between two on the way. */
export type Near = number;

export interface WorldMap {
  /** Each box and the middle of its tile. */
  boxes: { box: Box; at: Point }[];
}
/** The person in the middle, and the boxes round them at equal angles, all the same size: what is on the laptop first. */
export function mapOf(world: World): WorldMap {
  const order = ({ place }: Box): number => (place === null ? -1 : PLACES.indexOf(place));
  const boxes = [...world.boxes].sort((a, b) => order(b) - order(a));
  const turn = (2 * Math.PI) / Math.max(boxes.length, 1);
  // Far enough from the laptop, and no two tiles touch, however they are turned.
  const far = Math.max(TILE * 0.71 + 8, boxes.length > 1 ? (TILE * 1.9) / (2 * Math.sin(turn / 2)) : 0);
  // The far side, -z, is between two of them, so each has a side for its cable that is not the one with its name (parts/link.ts).
  const first = boxes.length > 1 ? turn / 2 - Math.PI / 2 : Math.PI;
  return { boxes: boxes.map((one, n) => ({ box: one, at: [far * Math.cos(first + n * turn), 0, far * Math.sin(first + n * turn)] })) };
}
/** Where a box's own middle line is, when its tile is there. */
const originOf = ([x, y, z]: Point): Point => [x - HULL.middle, y, z];

/** The corners of a room, for the eye to hold. */
const room = (x: [number, number], high: number, z: [number, number], [ox, , oz]: Point = [0, 0, 0]): Point[] => x.flatMap((px) => [0, high].flatMap((py) => z.map((pz): Point => [ox + px, py, oz + pz])));
/** What each view must hold: the things in it, and not the empty corners between them. */
export function holdsOf(world: World, focus: Focus): Point[] {
  const map = mapOf(world);
  const mine = map.boxes.find((one) => one.box.name === focus.box);
  const side = TILE / 2;
  if (!mine) return [...map.boxes.flatMap(({ at }) => room([-side, side], 1.6, [-side, side], at)), ...room([-1.5, 2], 3, [-2.3, 2.3])];
  const at = originOf(mine.at);
  const { rows, desks, end } = rowsOf(mine.box);
  /** A service a request of a session goes to, with its name under it. */
  const service = (z: number): Point => [at[0] + SERVICE[0] + 2.6, -1.2, at[2] + z];
  // Its name is before the laptop, and that of the proxy beside its area.
  if (focus.part === "session") return [service(0), [at[0] + PROXY, 0, at[2] - DEEP / 2 - 8], ...room([LAPTOP - 6, HULL.x1], 1.4, [-DEEP / 2 - 0.6, DEEP / 2 + 0.6], at)];
  const row = rows.find((one) => one.run.id === focus.run);
  if (row && focus.part) {
    // From the code that a request leaves to the service it goes to, and to GitHub.
    const from = stationX(2);
    return [...room([from, githubAt("out", 0, mostOf(row.run)) + 1], 0, [row.z - SIDE_ROAD, row.z + LANE / 2], at), ...room([from, PROXY], HIGH, [row.z - LANE / 2, row.z + LANE / 2], at), ...room([PROXY, PROXY], HIGH, [row.z - LANE / 2 - behind(mine.box), row.z], at)];
  }
  if (row) {
    const [near, far] = [row.z + LANE / 2 + 0.6, row.z - LANE / 2 - (mine.box.memory ? 1.4 : 0.6)];
    return [...room([HULL.x0, HULL.x1], 1, [far, near], at), ...room([stationX(0), stationX(3)], HOVER + 1.6, [row.z, row.z], at), ...room([githubAt("in", 0) - 1, githubAt("out", 0, mostOf(row.run)) + 1], 1.6, [row.z - SIDE_ROAD - 0.8, row.z + 0.8], at)];
  }
  // The most that it can become, where that is known.
  const more = Math.max(FAR + (mine.box.deep ?? 0) - end, 0);
  return [...desks.filter((desk) => desk.session.calls).slice(-1).map(({ z }) => service(z + more)), ...room([HULL.x0, HULL.x1], 1, [GATEWAY - 1.2, end + more + 0.6], at), ...desks.flatMap(({ z }) => room([LAPTOP - 2, LAPTOP], 1.6, [z + more - 1.2, z + more + 1.2], at)), ...room([githubAt("in", 1) - 1, githubAt("out", 1) + 1], 1.6, [GATEWAY - 1, GATEWAY + 1], at)];
}

/** The corner a view leaves to its status. */
export const roomOf = (focus: Focus): (typeof ROOM)[keyof typeof ROOM] => ROOM[focus.part ? "gate" : focus.run ? "run" : focus.box ? "box" : "world"];

export function sceneOf(world: World, focus: Focus, near: Near, look: Omit<Look, "detail">): Drawing {
  const { boxes } = mapOf(world);
  const mine = boxes.find((one) => one.box.name === focus.box);
  const [toBox, toRun] = [mine ? ease(0, 1, near) : 0, mine ? ease(0, 1, near - 1) : 0];
  const detail: Detail = near < 0.5 ? "far" : near < 1.5 ? "middle" : "near";
  const d = new Drawing({ ...look, detail });
  if (look.labels !== "none" && look.status !== false) d.panel = panelOf(world, focus);
  d.example = isExample(world);

  // The others leave first; then the tile's own content makes place for the box's.
  const others = 1 - ease(0, 0.45, toBox);
  const around: BoxLook = { run: null, near: 0, host: world.host };
  d.as("far", () => {
    d.at([0, 0, 0], () => laptop(d, world.client), others);
    boxes.forEach(({ box: one, at }, n) => {
      d.at([0, 0, 0], () => link(d, one, at, n), others);
      if (one !== mine?.box) d.at(originOf(at), () => hull(d, one, around, 0), others);
      d.at(at, () => tile(d, one), one === mine?.box ? 1 - ease(0.35, 0.7, toBox) : others);
    });
  });
  if (!mine) return d;
  if (focus.part === "session") {
    const [own] = mine.box.sessions;
    d.at(originOf(mine.at), () => {
      plate(d, 0, DEEP + 1.2);
      if (own) session(d, own, mine.box, "session-0");
    });
    return d;
  }
  const row = rowsOf(mine.box).rows.find((other) => other.run.id === focus.run);
  const inside: BoxLook = { ...around, run: row ? focus.run : null, near: toRun };
  d.at(originOf(mine.at), () => {
    hull(d, mine.box, inside, toBox);
    d.at([0, 0, 0], () => box(d, mine.box, inside), ease(0.3, 0.7, toBox));
  });
  // What stands outside the part leaves no word at its edge.
  if (focus.part) [d.names.length, d.asks] = [0, null];
  return d;
}
