// The tooltip: what a thing says while the pointer is on it. It takes its place once, as the pointer comes, and has that place until the
// pointer leaves, whatever else comes, goes or moves: it is straight up over its thing, on a line that touches no icon and no word.
//
//   where it holds on   a point of its thing (`Spot.tie`), or for what changes a point that is over all of it (`Spot.over`). It is kept as a
//                       step from the thing's own place (`Spot.root`), so the tooltip goes with a lane that slides, and with nothing in it
//   where it goes       up first, at the shortest line that is clear; then up over an icon or a name, with its line still clear; then, where
//                       the picture has no room over its thing, down and to the sides
//   how wide it is      as its words need, and never less than it was: what it says can change without a move
//
// `tipOf` is pure: it gives the place back (`Plate.held`), and the next frame hands it in. `Tooltip` keeps that for a page, with what is asked for.
import type { P, Projection } from "./camera.ts";
import { bound, type Drawing, type Mark, type Point, type Spot } from "./draw.ts";
import { type Area, areasOf, covers, cut, EDGE, frameOf, linesOf, type Plate, plateOf, same, shortRow, signAt, signOf, sizeOf, skewOf, type Square, touch, TYPE } from "./plates.ts";
import { type Row, WIDTH } from "./status.ts";

/** What a caption finds in the picture. */
export interface Around {
  scene: Drawing;
  p: Projection;
  /** The captions that have a place. */
  placed: readonly Plate[];
  marks: readonly (Square & { mark: Mark })[];
  /** What a caption spares while it can. */
  icons: readonly Area[];
}
/** The place of a tooltip, for as long as the pointer stays. */
export interface Held {
  /** From the root of its thing to where it holds on. */
  at: Point;
  way: P;
  /** From there to its plate, in pixels, and how far along the plate's edge that is: its first letter stays where it is when its words grow. */
  line: number;
  along: number;
  w: number;
}
export const [OVER, UNDER, LEFT, RIGHT]: readonly P[] = [[0, -1], [0, 1], [-1, 0], [1, 0]] as const;
/** The lines it tries, the shortest first; and where the plate has its line: in the middle, or as near to that as there is room. */
const LINES = [10, 18, 30, 44, 60, 78, 98] as const;
const ENDS = [0.5, 0.7, 0.3, 0.85, 0.15, 0.95, 0.05] as const;

/** Where the line of a thing's caption begins: at the edge of its sign or its icon, if it has one there. */
export function footOf(at: Point, scene: Drawing, p: Projection, marks: Around["marks"], [dx, dy]: P = OVER as P): P {
  const sign = signOf(scene, at);
  const { middle: [x, y], side } = sign?.tied ? signAt(sign, p) : { middle: p.at(...at), side: 0 };
  if (side) return [x + (dx * side) / 2, y + (dy * side) / 2];
  const icon = marks.find(({ mark }) => same(mark.at, at));
  if (!icon) return [x, y];
  const [along, down] = skewOf(p, icon.side / 2);
  return [x + dx * along[0] + dy * down[0], y + dx * along[1] + dy * down[1]];
}
/** What a caption says, cut to the picture's width, with the frame of its state. */
export function saysOf({ id, title, rows, opens }: Pick<Spot, "id" | "title" | "rows" | "opens">, p: Projection, states: boolean): Plate {
  const most = Math.floor((p.width - 24) / (TYPE.size * TYPE.advance)) - 2;
  const [short, all] = [cut(title, most), rows.map((row) => shortRow(row, most))];
  return plateOf({ id, x: 0, y: 0, ...sizeOf(short, all), title: short, rows: all, tone: frameOf(all, states), opens: opens ?? null });
}

/** A plate at the end of a line. `from`: where the line is seen to begin, which can be nearer than what it is measured from. */
function hung(plate: Plate, base: P, from: P, [dx, dy]: P, line: number, along: number, p: Projection): Plate {
  const { w, h } = plate;
  const [px, py] = [base[0] + dx * line, base[1] + dy * line];
  const x = Math.round(bound(px - (dx ? (w * (1 - dx)) / 2 : along), 2, Math.max(p.width - w - 2, 2)));
  const y = Math.round(bound(py - (dy ? (h * (1 - dy)) / 2 : along), 2, Math.max(p.height - h - 2, 2)));
  const to: P = [dx ? (dx > 0 ? x : x + w) : from[0], dy ? (dy > 0 ? y : y + h) : from[1]];
  return { ...plate, x, y, leader: (to[0] - from[0]) * dx + (to[1] - from[1]) * dy > 3 ? [from, to] : null };
}
/** Whether a plate touches none of `taken` and its line none of `crossed`, and the picture's edge has not pushed it onto its thing. */
function clear({ leader, ...plate }: Plate, taken: readonly Area[], crossed = taken): boolean {
  if (!leader) return false;
  const [[ax, ay], [bx, by]] = leader as [P, P];
  const across = ax === bx ? ax >= plate.x + 4 && ax <= plate.x + plate.w - 4 : ay >= plate.y + 4 && ay <= plate.y + plate.h - 4;
  return across && !covers(plate, taken) && !covers({ x: Math.min(ax, bx), y: Math.min(ay, by), w: Math.abs(bx - ax), h: Math.abs(by - ay) }, crossed);
}
/** The caption of an icon, right over it on a short line; none where there is no room. */
export function overIt(plate: Plate, from: P, p: Projection, taken: readonly Area[]): Plate | null {
  const others = taken.filter((area) => !holds(area, from));
  for (const line of LINES.slice(0, 2)) for (const end of ENDS) {
    const one = hung(plate, from, from, OVER as P, line, end * plate.w, p);
    if (clear(one, others)) return one;
  }
  return null;
}
/** Whether a place is on an area, or at its edge: a line begins at its own thing. */
const holds = ({ x, y, w, h }: Area, [px, py]: P): boolean => px > x - 4 && px < x + w + 4 && py > y - 4 && py < y + h + 4;

const plus = (a: Point, b: Point, k = 1): Point => [a[0] + k * b[0], a[1] + k * b[1], a[2] + k * b[2]];
/** The tooltip of a thing: where it was, or where it goes now. */
export function tipOf(spot: Spot, around: Around, held?: Held): Plate {
  const { scene, p, placed, marks, icons } = around;
  // A link says where it goes.
  const to = scene.links.find(({ id }) => id === spot.id)?.to;
  const says = { ...spot, rows: [...spot.rows, ...(to ? [{ text: `opens ${new URL(to).host}` }] : [])] };
  if (spot.id === "trigger") return detailsOf(says, around, held);

  const root = spot.root ?? spot.at;
  const tie = spot.tie ?? spot.at;
  const at = held ? plus(root, held.at) : spot.over ?? tie;
  // What it was tied to can have gone on, and something else can have come: then its line is short, and touches neither.
  const stays = !spot.over || Math.hypot(tie[0] - at[0], tie[2] - at[2]) < 0.1;
  const base = p.at(...at);
  const foot = (way: P): P => (stays ? footOf(spot.over ? tie : at, scene, p, marks, way) : base);
  const plate = saysOf(says, p, scene.look.states);
  const made = (way: P, line: number, along: number): Plate => {
    const w = Math.max(plate.w, held?.w ?? 0);
    return { ...hung({ ...plate, w }, base, foot(way), way, line, along, p), held: { at: plus(at, root, -1), way, line, along, w } };
  };
  if (held) return made(held.way, held.line, held.along);

  const words = placed.flatMap(areasOf);
  const all = [...words, ...icons].filter((area) => !holds(area, foot(OVER as P)));
  /** From the place it holds on to, to where its thing's icon or sign ends that way. */
  const least = (way: P): number => { const [x, y] = foot(way); return Math.max((x - base[0]) * way[0] + (y - base[1]) * way[1], 0); };
  for (const [ways, taken] of [[[OVER], all], [[OVER], words], [[OVER], []], [[UNDER, RIGHT, LEFT], all], [[UNDER, RIGHT, LEFT], words]] as [P[], Area[]][]) for (const way of ways) for (const line of LINES) for (const end of ENDS) {
    const one = made(way, line + least(way), end * (way[0] ? plate.h : plate.w));
    if (clear(one, taken, taken.length ? taken : all)) return one;
  }
  return made(OVER as P, LINES[0] + least(OVER as P), plate.w / 2);
}

/** The lines that a task's whole title takes at the most. */
const TITLE = 5;
/** Between the status and what is over it, in pixels. */
const APART = 6;
/**
 * What starts a run says its number and its words at all times, on its card. The pointer on it gives the rest: the whole title, where it is
 * from and where a press goes. That has a place of its own, as wide as the status: the top right corner, or where the names and the
 * card need that, over the status or in another corner. So nothing in the drawing makes room for it, and it does not follow the pointer.
 */
function detailsOf({ id, title, rows: [words, ...rows] }: Spot, { scene, p, placed }: Around, held?: Held): Plate {
  const status = placed.find((plate) => plate.id === "status");
  const w = Math.min(status?.w ?? WIDTH, p.width - 2 * EDGE);
  const letters = Math.floor((w - 2 * TYPE.padX) / (TYPE.size * TYPE.advance));
  const all = [...linesOf(words?.text ?? "", letters, TITLE).map((text): Row => ({ text })), ...rows.map((row) => shortRow(row, letters))];
  const h = sizeOf(title, all).h;
  const example = placed.find((plate) => plate.id === "example");
  const [right, low, over] = [p.width - w - EDGE, (example ? example.y : p.height - EDGE + APART) - h - APART, (status ? status.y : p.height - EDGE + APART) - h - APART];
  // A service outside comes and goes with a request, so its name moves nothing.
  const taken = placed.filter((plate) => plate !== status && !scene.hosts.some((host) => host.id === plate.id)).flatMap(areasOf);
  const places = ([[right, EDGE], [EDGE, over], [EDGE, EDGE], [right, low]] as const).map(([x, y], n) =>
    plateOf({ id, x, y: bound(y, 2, Math.max(low, 2)), w, h, title: cut(title, letters), rows: all, held: { at: [0, 0, 0], way: OVER as P, line: n, along: 0, w } }));
  return (held && places[held.line]) ?? places.find((plate) => (!status || !touch(plate, status)) && !covers(plate, taken)) ?? (places[0] as Plate);
}

/** What the pointer is on, from the moment it comes until it leaves: a page has one. */
export class Tooltip {
  /** The spot that is asked for. */
  id: string | null = null;
  /** Where a border was met: its tooltip holds on there. */
  private met: Point | undefined;
  held: Held | undefined;

  /** Says what the pointer is on now, and whether that is another thing than before. */
  ask(on: Spot | null, met = on?.tie): boolean {
    if ((on?.id ?? null) === this.id) return false;
    [this.id, this.met, this.held] = [on?.id ?? null, met, undefined];
    return true;
  }
  /** Its thing in this moment's drawing; none where that has gone. */
  in(scene: Drawing): Spot | null {
    const spot = scene.spots.find(({ id }) => id === this.id);
    return spot?.area && this.met ? { ...spot, tie: this.met } : spot ?? null;
  }
  /** Keeps the place that its plate has. */
  keep(plates: readonly Plate[]): void {
    this.held = plates.find(({ id }) => id === this.id)?.held;
  }
}
