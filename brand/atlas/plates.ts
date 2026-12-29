// What a caption is before it has a place: the size of its words, the plane it lies in, and what it touches. And the size of
// the icons, which captions spare. captions.ts gives a place to what is always there, tooltip.ts to what the pointer asks for. Pure.
import type { P, Projection } from "./camera.ts";
import type { TaskType } from "./data.ts";
import { bound, type Drawing, type Mark, type Point, type Sign, type Tone, toneOf } from "./draw.ts";
import type { Row } from "./status.ts";
import type { Held } from "./tooltip.ts";

/**
 * An icon is read as type is, so its size is in pixels and does not follow the zoom: a run near by does not make it huge, and
 * a small figure does not make it a dot. It has only a little more or less of it.
 */
export const sizeAt = (size: number, zoom: number): number => Math.round(size * bound((zoom / 19) ** 0.3, 0.9, 1.2));
export const SIGN = { one: 20, small: 15 } as const;
/** How far over its thing a sign stands. */
export const LIFT = 12;
/** A square on the picture. */
export interface Square {
  middle: P;
  side: number;
}
export function signAt(sign: Sign, p: Projection): Square {
  const [[x, y], side] = [p.at(...sign.at), sizeAt(sign.small ? SIGN.small : SIGN.one, p.zoom)];
  return { middle: [x, sign.tied ? y - side / 2 - LIFT : y], side };
}
/** The sign of the state of what is at a place. */
export const signOf = (scene: Drawing, at: Point): Sign | undefined => scene.signs.find((sign) => same(sign.at, at));
export const same = (a: Point, b: Point): boolean => a.every((v, n) => Math.abs(v - (b[n] as number)) < 1e-6);
/** What a step in the world is on the picture. */
export const stepOf = (p: Projection, x: number, y: number, z: number): P => { const [[ax, ay], [bx, by]] = [p.at(0, 0, 0), p.at(x, y, z)]; return [bx - ax, by - ay]; };
/** As long as one pixel, and how long it was. */
export const unitOf = ([x, y]: P): [P, number] => { const long = Math.hypot(x, y) || 1; return [[x / long, y / long], long]; };
/** The two sides of a square that is seen askew, as steps in pixels. */
export type Skew = readonly [right: P, down: P];
export const facing = (side: number): Skew => [[side, 0], [0, side]];
/**
 * The plate an icon or a sign is on. It stands in the scene, along the axis that goes most to the right; where the eye is
 * above, it lies on the floor. GitHub's mark alone faces the reader: nobody may skew it.
 */
export function skewOf(p: Projection, side: number, name?: string | null): Skew {
  if (name === "github") return facing(side);
  const [x, z, low] = [stepOf(p, 1, 0, 0), stepOf(p, 0, 0, 1), stepOf(p, 0, -1, 0)];
  const along = Math.abs(x[0]) >= Math.abs(z[0]);
  const right: P = along ? x : [-z[0], -z[1]];
  const down = low[1] > 0.3 * p.zoom ? low : along ? z : x;
  const k = side / Math.sqrt(Math.abs(right[0] * down[1] - right[1] * down[0]));
  return [[right[0] * k, right[1] * k], [down[0] * k, down[1] * k]];
}
/** The plane of words that stand with the icons, as unit steps: along a line of them, and down. The letters are as wide and as high as any. */
export const tiltOf = (p: Projection): Skew => skewOf(p, 1).map((side) => unitOf(side)[0]) as unknown as Skew;
/** The icons there is room for, whole, the larger first; what moves passes behind them all. */
export function marksOf(scene: Drawing, p: Projection): (Square & { mark: Mark })[] {
  const placed: (Square & { mark: Mark })[] = [];
  for (const mark of [...scene.marks].sort((a, b) => Number(a.moves) - Number(b.moves) || b.size - a.size)) {
    const [middle, side] = [p.at(...mark.at), sizeAt(mark.size, p.zoom)];
    const whole = [p.width, p.height].every((size, n) => middle[n]! >= side / 2 && middle[n]! <= size - side / 2);
    if (mark.moves || (whole && placed.every((one) => Math.hypot(one.middle[0] - middle[0], one.middle[1] - middle[1]) > (one.side + side) / 2))) placed.push({ mark, middle, side });
  }
  return placed;
}
/** The captions' type, in pixels (a card's is `small`, in `low` lines, so more of a task is read): a monospace face, so a word's width is known without drawing it. */
export const TYPE = { size: 11, advance: 0.6, line: 16, padX: 8, padY: 5, mark: 15, large: 13, small: 10, low: 14, tiny: 8, least: 7 } as const;
export interface Plate {
  id: string;
  /** What it is the name of, where that has a caption of its own. */
  of?: string;
  x: number;
  y: number;
  w: number;
  h: number;
  title: string;
  rows: Row[];
  /** A state that needs a person has its colour on the frame too, where a surface has the states' colours. */
  tone: Tone;
  /** From what it names. */
  leader: P[] | null;
  opens: string | null;
  /** The pages of what its title names, by those words. */
  links?: Readonly<Record<string, string>> | undefined;
  /** Words alone, muted and with no frame. */
  bare?: boolean;
  /** The pointer is on what it names. */
  lit?: boolean;
  /** A name that holds others: its type is larger. That of what is outside is smaller, as a card's is. */
  large?: boolean;
  small?: boolean;
  /** How much of it is there; left out, all. */
  alpha?: number;
  /** How high all its lines are, where that is more than its own height: it scrolls. */
  whole?: number;
  /** Turned or tilted round its corner, as unit steps along a line of its words and down: along a side of what it names, or in the icons' plane. */
  tilt?: Skew | undefined;
  /** It is a trigger's card: the type of its task, and the line and the letter that is typed now. */
  card?: { type: TaskType | null; caret: P | null };
  /** Which of its places it took: the next frame tries that one first. */
  took: number;
  /** A tooltip's place, to be kept while the pointer stays. */
  held?: Held;
}
export type Area = Pick<Plate, "x" | "y" | "w" | "h">;
/** A plate of one line, tied to nothing, but for what is said of it. */
export const plateOf = (one: Area & Pick<Plate, "id" | "title"> & Partial<Plate>): Plate => ({ rows: [], tone: "ink", leader: null, opens: null, took: 0, ...one });
/** Round the words of a caption, and round words alone. */
export const padOf = (bare: boolean): P => (bare ? [3, 1] : [TYPE.padX, TYPE.padY]);
export const wide = (text: string): number => text.length * TYPE.size * TYPE.advance;
/** What is before a line's branch, with a space: its icon comes next. */
export const beforeBranch = ({ text }: Row): string => (text ? `${text} ` : "");
export const wideOf = (row: Row): number => (row.mark ? TYPE.mark : 0) + (row.branch ? wide(beforeBranch(row) + row.branch) + TYPE.mark : wide(row.text));
export const sizeOf = (title: string, rows: readonly Row[], bare = false): { w: number; h: number } => ({
  w: Math.ceil(Math.max(wide(title), ...rows.map(wideOf))) + 2 * padOf(bare)[0], h: (1 + rows.length) * TYPE.line + 2 * padOf(bare)[1],
});
/** The colour of a line: its agent's, or else its state's. */
export const toneOfRow = (row: Row, states: boolean): Tone => (!states ? "ink" : row.who ? toneOf(row.who) : row.mark === "run" ? "ok" : row.mark === "wait" ? "warn" : row.mark === "cross" ? "error" : "ink");
/** The frame of what is said about one run: the colour of its agent at work, or of its wait or its stop. Neutral for all else, so for the status too. */
export function frameOf(rows: readonly Row[], states: boolean): Tone {
  const state = rows.find((row) => row.agent !== undefined);
  return !state ? "ink" : state.mark === "run" ? toneOf(state.agent ?? null) : toneOfRow(state, states);
}
/** From the figure's edge to its status. */
export const EDGE = 10;
export const touch = (a: Area, b: Area): boolean => a.x < b.x + b.w + 3 && b.x < a.x + a.w + 3 && a.y < b.y + b.h + 3 && b.y < a.y + a.h + 3;
export const cut = (text: string, most: number): string => (text.length > most ? `${text.slice(0, most - 1)}…` : text);
/** The step of a tilted caption, for a page and for a file. */
export const matrixOf = ({ x, y, tilt = facing(1) }: Plate, between = ","): string => `matrix(${[...tilt.flat(), x, y].map((v) => +v.toFixed(3)).join(between)})`;
/** What a caption covers: a tilted one, as squares along it. */
export function areasOf({ x, y, w, h, tilt = facing(1) }: Area & Pick<Plate, "tilt">): Area[] {
  const [[ax, ay], [bx, by]] = tilt;
  if (!ay && !bx) return [{ x, y, w, h }];
  const count = Math.ceil((4 * w) / h);
  return Array.from({ length: count }, (_none, n) => {
    const [from, long] = [(w / count) * n, w / count];
    const corners = [[from, 0], [from + long, 0], [from, h], [from + long, h]].map(([a, b]) => [x + a! * ax + b! * bx, y + a! * ay + b! * by] as P);
    const [xs, ys] = [corners.map(([a]) => a), corners.map(([, b]) => b)];
    const [left, top] = [Math.min(...xs), Math.min(...ys)];
    return { x: left, y: top, w: Math.max(...xs) - left, h: Math.max(...ys) - top };
  });
}
export const areaOf = ({ middle: [x, y], side }: Square): Area => ({ x: x - side / 2, y: y - side / 2, w: side, h: side });
export const covers = (area: Area, others: readonly Area[]): boolean => others.some((other) => touch(area, other));
/** Whether a caption is whole in the picture, and touches none of these. */
export const fits = (plate: Plate, p: Projection, others: readonly Area[]): boolean =>
  areasOf(plate).every((area) => area.x >= 0 && area.y >= 0 && area.x + area.w <= p.width && area.y + area.h <= p.height && !covers(area, others));
/** Of a point: how far along the words of a plane it is from another, and how far down. */
export function inPlane([px, py]: P, [x, y]: P, [[ax, ay], [bx, by]]: Skew): P {
  const [u, v, turned] = [px - x, py - y, ax * by - ay * bx];
  return [(u * by - v * bx) / turned, (v * ax - u * ay) / turned];
}
/** A task's words in lines, cut where they are too long. */
export function linesOf(words: string, wide: number, most: number): string[] {
  const lines = [""];
  for (const word of words.split(/\s+/)) {
    const last = lines[lines.length - 1] as string;
    if (last && last.length + 1 + word.length > wide) lines.push(word);
    else lines[lines.length - 1] = last ? `${last} ${word}` : word;
  }
  const kept = lines.slice(0, most).map((line) => cut(line, wide));
  const end = kept[most - 1];
  if (lines.length > most && end !== undefined && !end.endsWith("…")) kept[most - 1] = end.length < wide ? `${end}…` : cut(`${end}…`, wide);
  return kept;
}
/** A line of a caption, in `most` letters. */
export const shortRow = (row: Row, most: number): Row => ({ ...row, text: cut(row.text, most - 2), ...(row.branch ? { branch: cut(row.branch, Math.max(most - beforeBranch(row).length - 3, 8)) } : {}) });
/** Of what scrolls: how long its bar is, and how far down when this much is scrolled. */
export function barOf(h: number, whole: number, scrolled: number): { long: number; at: number } {
  const [track, long] = [h - 8, Math.max(((h - 8) * h) / whole, 16)];
  return { long, at: 4 + (track - long) * bound(scrolled / (whole - h), 0, 1) };
}
