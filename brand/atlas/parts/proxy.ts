// The secrets proxy: an area on the floor where the room ends, and no object. It is quiet until a request comes to it. A request
// of an agent, or of a person's session, comes with an empty place in it, gets the secret there and goes on; its answer loses the secret there. So a secret is
// never drawn on the box's side. It has names and hosts, and no value. While it is in the area a slot is open over it, with a
// string whose letters are swapped (cipher.ts), and on the way back they are swapped again. What a run made crosses the area and
// lights nothing: a push doesn't go through the proxy, and agentd has scanned it before (parcel.ts).
import type { Request } from "../data.ts";
import { clamp, ease } from "../math.ts";
import { amid } from "../motion.ts";
import { between, type Drawing, type Note, type Point } from "../draw.ts";
import { seedOf } from "../cipher.ts";
import { AREA, ICON, PORT, PROXY, SERVICE, EDGE } from "./sizes.ts";

/** How high a lane is shut. */
export const HIGH = 1.3;

/** From the first lane to the last. `there`: how much of it is there; `lit`: how much light a request gives all of it, where nobody knows whose it is. */
export function area(d: Drawing, z0: number, z1: number, there = 1, lit = 0): void {
  d.wire([PROXY + AREA / 2, 0.01, (z0 + z1) / 2], [AREA, 0, z1 - z0], "ink", (0.34 + 0.6 * lit) * there, { fill: (0.05 + 0.2 * lit) * there });
}

export interface Leg {
  at: Point;
  /** 0 … 1: how much of the secret is in its place. */
  sealed: number;
  inside: boolean;
  /** How far through the area it is: 0 … 1 in it, below 0 before it, over 1 past it. */
  through: number;
}
/** The legs of a request's way out, as shares of it: to the area, through it, and on to the service. */
const LEGS = [0.34, 0.72, 0.96] as const;
export function legOf(along: number, from: Point = [EDGE, PORT, 0]): Leg {
  const out = clamp(along < 0.5 ? along * 2 : 2 - along * 2);
  const [a, b, c] = LEGS;
  const on = (x: number): Point => [x, PORT, 0];
  const through = (out - a) / (b - a);
  if (out < a) return { at: between(from, on(PROXY), out / a), sealed: 0, inside: true, through };
  if (out < b) return { at: on(PROXY + AREA * through), sealed: ease(0.15, 0.85, through), inside: false, through };
  return { at: between(on(PROXY + AREA), [...SERVICE], ease(0, 1, (out - b) / (c - b))), sealed: 1, inside: false, through };
}

export const NAMED = "Secrets proxy";
/** What the area is called. Its caption is a spot of the box. */
export const proxyName = (d: Drawing, at: Point, way: Note["way"], rank = 11): void => d.note("proxy", at, way, rank, NAMED, "", { r: 0 });

/** A request on its way. */
export function ask(d: Drawing, id: string, request: Request, from: Point): void {
  const { at, sealed, through } = legOf(request.along, from);
  const near = d.look.detail === "near";
  const there = amid(request.along, 0.06);
  // The slot opens as the request comes to it, and closes once it is out. With no secret to put in, the string goes by as it is.
  const open = ease(-0.16, 0.06, through) * (1 - ease(0.94, 1.16, through));
  d.wire([PROXY + AREA / 2, 0.02, 0], [AREA, 0, 1.1], "ink", 0.7 * open, { fill: 0.16 * open });
  d.cipher([PROXY + AREA / 2, PORT, 0], { seed: seedOf(request.host), room: near ? 14 : 9, open, gone: through * 11, swapped: request.secret === null ? 0 : clamp((through - 0.08) / 0.84) });
  // In the slot it is the string.
  d.shell(at, 0.52 * there, "ink", 0.95 * (1 - open));
  if (request.secret !== null) {
    if (sealed < 1) d.shell(at, 0.24 * there, "ink", 0.6 * (1 - sealed) * (1 - open));
    if (sealed > 0) d.cube(at, 0.3 * sealed * (1 - open), "ink", 1);
  }
  d.line([[PROXY + AREA, PORT, 0], [...SERVICE]], "ink", 0.35 * there, { dash: true, floor: true });
  d.mark("globe", [...SERVICE], ICON.globe * (0.6 + 0.4 * there), "ink", there, { bare: true });
  d.spot(`service-${id}`, [...SERVICE], 0.8, request.host);
  d.host(`service-${id}`, [...SERVICE], request.host, there);
}
