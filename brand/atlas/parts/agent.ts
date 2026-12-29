// An agent at work: its colour, and a shape of its own, so the four are told apart in greys too. The triager is flat, as
// what it lays on an issue; the lead is tall; the builder is a cube, as what it makes; the reviewer is a wide plate, as its
// scan. The explorer reads and has no colour. A person's session is a cube inside a frame: the frame is the person's.
import type { Agent, Role } from "../data.ts";
import { ease } from "../math.ts";
import { amid, comes, goes, LANDS, springs, type Turn } from "../motion.ts";
import { between, type Drawing, type Point, Road, type Tone, toneOf } from "../draw.ts";

const SHAPE: Record<Role, Point> = { triage: [0.66, 0.26, 0.66], lead: [0.36, 0.86, 0.36], builder: [0.54, 0.54, 0.54], reviewer: [0.9, 0.16, 0.9], explorer: [0.42, 0.42, 0.42] };
/** Far off it is drawn larger than it is: it is what one looks for. */
const LARGE = 1.75;

/** How much of an agent is there: it comes when its code does, and leaves when it is done. */
export const thereOf = ({ state, came, went }: Agent, takes?: number): number => (state === "active" ? comes(came, takes) : goes(went, takes));

/** All that a landing does is over by now: the next file can come 0.6 seconds after this one. */
const SETTLES = 0.6;
/** What an agent's line goes from and to, and for how many seconds it has. */
export interface Reach {
  was: Point;
  to: Point;
  since: number;
}
/**
 * The line from an agent to the file it is on. The agent stays where it is, and the line goes from file to file: its end goes over what is
 * between them, and its middle hangs and swings after it. As it lands, a light goes down it and the place it touches rings.
 */
function reach(d: Drawing, tone: Tone, from: Point, { was, to, since }: Reach, out: number): void {
  const k = ease(0, LANDS, since);
  const [x, y, z] = between(was, to, k);
  const end = between(from, [x, y + Math.min(0.4 * Math.hypot(to[0] - was[0], to[2] - was[2]), 0.8) * Math.sin(Math.PI * k), z], out);
  const swung = between(was, to, springs(since));
  const middle = between(from, [from[0] + 0.25 * (swung[0] - from[0]), y + 0.4 * (from[1] - y), from[2] + 0.25 * (swung[2] - from[2])], out);
  const point = (s: number): Point => between(between(from, middle, s), between(middle, end, s), s);
  d.line(Array.from({ length: 11 }, (_none, n) => point(n / 10)), tone, 0.8 * out);
  const light = ease(0.08, SETTLES, since);
  d.cube(point(light), 0.15 * out * amid(light, 0.3), tone, 1);
  const ring = ease(LANDS - 0.1, SETTLES, since);
  if (ring > 0 && ring < 1) d.wire([to[0], to[1] + 0.03, to[2]], [0.37 + 0.5 * ring, 0, 0.37 + 0.5 * ring], tone, 0.6 * out * amid(ring, 0.5));
}

/** `out`: 0 … 1, how much it is there. `aim`: what is under it, or the file its line goes to. */
export function agent(d: Drawing, role: Role, at: Point, aim: Point | Reach | null, out: number, beat = 0): void {
  if (out <= 0.02) return;
  const tone = toneOf(role);
  const large = d.look.detail === "far" ? LARGE : 1;
  const [sx, sy, sz] = SHAPE[role].map((side) => side * out * large) as Point;
  d.solid(at, [sx, sy, sz], tone, 0.35 + 0.65 * out);
  d.glow(at, 1.5 * large, tone, 0.26 * out);
  const halo = (0.24 + 0.04 * Math.sin(d.look.beat * 5 + beat)) * large;
  d.wire(at, [sx + halo, sy + halo, sz + halo], tone, 0.65 * out);
  const foot: Point = [at[0], at[1] - sy / 2, at[2]];
  if (aim && "to" in aim) reach(d, tone, foot, aim, out);
  else if (aim && foot[1] > aim[1]) d.line([foot, aim], tone, 0.8 * out);
}

/** Half the frame of a harness that a person drives, and the height of its middle over the floor that it stands on. */
export const [FRAME, HIGH] = [0.475, 0.5];
/** How large what goes along a session's line is: it slides on the floor. */
export const BLOCK = 0.24;
/** A block on a line, at a share of it, with its tail. */
export function slides(d: Drawing, road: Road, k: number, way: 1 | -1, side = BLOCK): void {
  const [x, y, z] = road.point(k);
  if (side >= BLOCK / 2) road.tail(d, k, way, 0.9);
  d.cube([x, y + side / 2, z], side, "ink", 1);
}
/**
 * A harness a person drives: the cube is the harness, the frame round it the person's hand on it. It stands on the floor, and a
 * straight line on the floor joins it to the border of the code, for what it asks and what it is told. What goes through the
 * harness lights it up and turns it round; the frame stands still.
 */
export function driven(d: Drawing, [x, y, z]: Point, code: Point, { works, asks, tells, through, turned }: Turn): void {
  const middle: Point = [x, y + HIGH, z];
  d.cube(middle, 0.42 + 0.1 * works, "ink", 0.5 + 0.1 * works + 0.4 * through, (turned * Math.PI) / 2);
  d.wire(middle, [2 * FRAME, 2 * FRAME, 2 * FRAME], "ink", 0.55 + 0.15 * works + 0.3 * through);
  const road = new Road([between([x, y, z], code, FRAME / Math.hypot(code[0] - x, code[2] - z)), code]);
  d.line(road.points, "ink", 0.5, { floor: true });
  if (asks > 0 && asks < 1) slides(d, road, asks, 1, BLOCK * amid(asks, 0.5));
  if (tells > 0 && tells < 1) slides(d, road, 1 - tells, -1, BLOCK * amid(tells, 0.5));
}
