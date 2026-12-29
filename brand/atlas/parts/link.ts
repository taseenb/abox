// The way from the laptop to a box, over SSH: a cable on the floor. One line leaves the laptop both ways, along z, and a
// branch turns off it at each box, square to the box's side, as the road in a box turns off to its lanes. So no two cross,
// and none is on the side that has the box's name. It ends in a port on that side. What a person does moves on it, in an example: a real box does not say when that is.
import type { Box } from "../data.ts";
import { ease } from "../math.ts";
import { type Drawing, type Point, Road } from "../draw.ts";
import { amid, passes } from "../motion.ts";
import { stateOf, TILE } from "./tile.ts";

/** Half way up a box's edge. */
const LOW = 0.15;
/** A port: how far it stands out of the side, and how high and how wide it is. */
const PORT = { out: 0.5, high: 0.46, wide: 1.5 } as const;
/** Seconds for what a person sends to get there and for the answer to come back, with a rest at each end. */
const TRIP = 4;

/** The road to a box in the middle of a tile at a place, and which way it goes into it. */
export function roadTo([x, , z]: Point, half = TILE / 2): { road: Road; into: Point } {
  // Straight on where the box is on the line itself.
  const straight = Math.abs(x) < half;
  const into: Point = straight ? [0, 0, Math.sign(z)] : [Math.sign(x), 0, 0];
  const end: Point = [x - into[0] * (half + PORT.out), LOW, z - into[2] * (half + PORT.out)];
  return { road: new Road(straight || Math.abs(z) < 0.01 ? [[0, LOW, 0], end] : [[0, LOW, 0], [0, LOW, z], end]), into };
}

/** The cable to a box, and the box's name. `n`: which box it is, so that not all send at once. */
export function link(d: Drawing, box: Box, at: Point, n: number): void {
  const { road, into } = roadTo(at);
  d.tag({ id: `box-${box.name}`, at, half: TILE / 2, cable: road.points, title: box.name, row: stateOf(box), opens: `box:${box.name}` });
  const reached = box.state !== "unreachable";
  const used = reached && box.sessions.length > 0;
  d.line(road.points, "ink", reached ? 0.42 : 0.22, { dash: !reached, floor: true });
  if (!reached) return;
  // There for one half of the trip, and back for the other.
  const t = (d.look.beat / TRIP + n * 0.37) % 1;
  const way = t < 0.5 ? 1 : -1;
  const gone = ease(0.06, 0.44, t < 0.5 ? t : t - 0.5);
  const k = way > 0 ? gone : 1 - gone;
  const [x, , z] = road.point(1);
  // A real box says that a session is open, and not that anything goes through it.
  const moves = used && !box.real;
  const lit = moves ? passes(1 - k, 0, 0.12) : 0;
  d.solid([x + into[0] * PORT.out / 2, LOW, z + into[2] * PORT.out / 2], into[0] ? [PORT.out, PORT.high, PORT.wide] : [PORT.wide, PORT.high, PORT.out], "ink", 0.3 + 0.7 * lit);
  if (!used) return;
  d.line(road.points, "ink", 0.3, { floor: true });
  if (!moves) return;
  road.tail(d, k, way, 0.9);
  d.cube(road.point(k), 0.44 * amid(gone, 0.06), "ink", 1);
}
