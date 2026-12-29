// What a part draws with: solids, outlines, lines, light, captions and places to point at, in the units of the floor. A
// part draws round its own middle; `at` puts it in the world. Pure: a list in, the same list out, whoever paints it.
import type { Cipher } from "./cipher.ts";
import type { Role, TaskType } from "./data.ts";
import type { IconName } from "./icons.ts";
import { amid } from "./motion.ts";
import type { Panel, Row } from "./status.ts";

/** The ink, an agent's colour, or a state's. A surface can do without the states' (`Look.states`). */
export type Tone = "ink" | "triage" | "lead" | "builder" | "reviewer" | "ok" | "warn" | "error";
export type Point = [number, number, number];

export interface Solid {
  x: number; y: number; z: number;
  sx: number; sy: number; sz: number;
  tone: Tone;
  /** How much of its tone it has, and how lit it is: 0 … 1. */
  mix: number;
  lit: number;
  /** The faces another solid covers: 1 the top, 2 the side to +x, 4 the side to +z. */
  covered: number;
  /** Turned round its own upright line, in radians. It stands alone: what is painted first is told as if it were not turned. */
  turn?: number;
}
export interface Wire {
  x: number; y: number; z: number;
  sx: number; sy: number; sz: number;
  tone: Tone;
  mix: number;
  alpha: number;
  fill: number;
  dash: boolean;
  /** Drawn before the solids: what they stand in. */
  under: boolean;
  /** A border: its line is thicker. */
  bold: boolean;
}
export interface Line {
  at: number[];
  tone: Tone;
  alpha: number;
  dash: boolean;
  /** On the floor, or a road: drawn before the solids, and no icon has it through it. */
  floor: boolean;
}
export interface Glow {
  at: Point;
  r: number;
  tone: Tone;
  alpha: number;
}
/** An icon on a plate of its own: it stands in the scene, and lies over every solid. What moves, comes or goes has a border. */
export interface Mark {
  at: Point;
  /** A globe is a ball, and has no plate (globe.ts). A message and an answer are bubbles with lines of text, which are their own border. So is a sheet of paper, with lines or with the tick of an approval. */
  name: IconName | "globe" | "message" | "comment" | "paper" | "approval";
  /** How wide its plate is, in pixels, as type is: `sizeAt` (captions.ts) gives it a little more near by and a little less far off. */
  size: number;
  /** It is on its way, and passes behind the others. Of two that stand too close, only the larger is drawn. */
  moves: boolean;
  /** No border: it is always there, in its one place. */
  bare: boolean;
  /** 0 … 1: how much of the lines of a bubble or a paper is typed. */
  typed: number;
  tone: Tone;
  alpha: number;
}
/** The state of one thing: a small icon on a plate, tied to that thing by a line with a dot on it. */
export interface Sign {
  /** What it is about; the sign stands over it, or on it where it is not `tied` (its part draws the line). */
  at: Point;
  name: IconName | "wait";
  tone: Tone;
  alpha: number;
  tied: boolean;
  /** One of a row: smaller. */
  small: boolean;
}
/** Which captions are there without a pointer: none, few (the status, and among many boxes their names), all, or the few and the ones named. */
export type Labels = "none" | "few" | "all" | readonly string[];
/** A caption. `way`: where its plate would like to be; `rank`: what is placed first keeps its place. */
export interface Note {
  id: string;
  at: Point;
  way: "up" | "down" | "left" | "right" | "far" | "past" | "back" | "near";
  rank: number;
  title: string;
  rows: Row[];
  /** There without being asked for. The others come when the pointer is on what they name. */
  always: boolean;
  /** What a press on it opens. */
  opens?: string;
}
/** The name of a square on the floor, written along its near side from its corner, outside it: so it is never over the drawing. */
export interface Tag {
  id: string;
  /** The square's middle and half its side. */
  at: Point;
  half: number;
  /** The way of the cable to it: no name lies on one. */
  cable: readonly Point[];
  title: string;
  row: string;
  opens: string;
}
/** The name of a project or a repository. It is on the line of what it names, turned as that is, and a segment goes from it to the border. */
export interface Name {
  /** The border's (`Spot.area`). */
  id: string;
  /** From the name to the border. */
  by: readonly Point[];
  title: string;
  /** Its last part alone: in a narrow figure, and where the whole name would be on an icon. */
  short: string;
  /** It holds others: larger, in ink, and on a bracket from the first point to the second, past this many letters of what it holds: the whole names, or the short ones. */
  past?: readonly [number, number];
  /** How much of it is there. */
  alpha?: number | undefined;
  /** Of what it names, the page of each, by its whole name and by its last part. */
  links?: Readonly<Record<string, string>>;
}
/** An icon that is a link to a page. */
export interface Link {
  /** The spot that says what it is. */
  id: string;
  at: Point;
  size: number;
  to: string;
}
/** The name of what is outside and is not GitHub: small, tied to its globe, and there as long as that is. */
export interface Host {
  id: string;
  at: Point;
  title: string;
  alpha: number;
}
/** The words that start a run, on a card that is tied to its bubble on the road. */
export interface Task {
  at: Point;
  ref: string;
  type: TaskType | null;
  words: string;
  /** 0 … 1: how much of the words is typed. */
  written: number;
  /** The task's page: its number links to it. */
  link?: string | undefined;
}
/** A place the pointer finds: a file, a run, a box, an icon. Its caption is there while the pointer is. */
export interface Spot {
  id: string;
  at: Point;
  r: number;
  /** What its caption is tied to, where that is not its middle. */
  tie?: Point;
  /** Of what changes while one looks: a point over all of it, that its tooltip keeps to. */
  over?: Point;
  /** What it goes with, where that is not itself: a run's lane. */
  root?: Point;
  /** The corners of a border: the pointer is on it along its line, and on the empty floor in it. */
  area?: readonly Point[];
  /** The corners of the floor that is its own: the pointer finds it there too, where nothing else is. */
  ground?: readonly Point[];
  title: string;
  rows: Row[];
  opens?: string;
}

/** A slot with a string that goes through it, in the plane that the icons stand in. */
export interface Slot extends Cipher {
  at: Point;
  alpha: number;
}

/** How near a part is drawn. Far: its shape and its state. Middle: its pieces. Near: each piece with its name. */
export type Detail = "far" | "middle" | "near";

export interface Look {
  detail: Detail;
  /** Whether a state has its colour, over its shape. */
  states: boolean;
  /** Whether the status is there; left out, it is. */
  status?: boolean;
  labels: Labels;
  /** A narrow figure: a caption is its few letters, and the page has the rest beside it. */
  brief: boolean;
  /** Seconds, for what only breathes and blinks. */
  beat: number;
  /** What the pointer is on: a group lights its border. */
  asked?: string | null;
  /** Pixels in a unit of the floor, for what must have room for an icon, which is as large in every view. */
  zoom?: number;
  /** How much of it is there, 0 … 1: what comes or goes while the eye moves. All of it where left out. */
  shown?: number;
}

export const toneOf = (role: Role | null): Tone => (role === null || role === "explorer" ? "ink" : role);
/** A number, kept from `low` to `high`. */
export const bound = (v: number, low: number, high: number): number => Math.min(Math.max(v, low), high);
export const between = (a: Point, b: Point, k: number): Point => [a[0] + (b[0] - a[0]) * k, a[1] + (b[1] - a[1]) * k, a[2] + (b[2] - a[2]) * k];

const rowsOf = (says: string | Row[]): Row[] => (typeof says === "string" ? (says ? [{ text: says }] : []) : says);

export class Drawing {
  readonly solids: Solid[] = [];
  readonly wires: Wire[] = [];
  readonly lines: Line[] = [];
  readonly glows: Glow[] = [];
  readonly marks: Mark[] = [];
  readonly signs: Sign[] = [];
  /** Things with a face, which from above would be a bar: each is seen from the corner whatever the floor's angle. */
  readonly standing: { at: Point; thing: Drawing }[] = [];
  readonly slots: Slot[] = [];
  readonly notes: Note[] = [];
  readonly spots: Spot[] = [];
  readonly tags: Tag[] = [];
  readonly names: Name[] = [];
  readonly links: Link[] = [];
  readonly hosts: Host[] = [];
  /** What starts a run: one at the most. */
  asks: Task | null = null;
  /** The status of what is looked at. */
  panel: Panel | null = null;
  /** Its data is invented, and the picture says so at its bottom left corner, whatever its labels are. */
  example = false;
  look: Look;
  private o: Point = [0, 0, 0];
  constructor(look: Look) {
    this.look = look;
  }

  /** Draws a part with its middle at a place; `shown`: how much of it is there. */
  at(where: Point, draw: () => void, shown = 1): void {
    if (shown <= 0) return;
    const [o, look] = [this.o, this.look];
    this.o = [o[0] + where[0], o[1] + where[1], o[2] + where[2]];
    this.look = { ...look, shown: this.shown * shown };
    draw();
    [this.o, this.look] = [o, look];
  }
  /** Draws a part as near as asked. */
  as(detail: Detail, draw: () => void): void {
    const look = this.look;
    this.look = { ...look, detail };
    draw();
    this.look = look;
  }
  /** Draws a thing that is always seen from the corner. */
  stand(where: Point, draw: (thing: Drawing) => void): void {
    const thing = new Drawing(this.look);
    draw(thing);
    this.standing.push({ at: this.world(where), thing });
  }
  /** A place of the part, in the world. */
  world([x, y, z]: Point): Point {
    return [this.o[0] + x, this.o[1] + y, this.o[2] + z];
  }

  private get shown(): number {
    return this.look.shown ?? 1;
  }

  solid([x, y, z]: Point, [sx, sy, sz]: Point, tone: Tone, light: number, mix = 1, covered = 0, turn = 0): void {
    const lit = light * this.shown;
    if (Math.min(sx, sy, sz) <= 0.005 || lit <= 0.01) return;
    const [X, Y, Z] = this.world([x, y, z]);
    this.solids.push({ x: X, y: Y, z: Z, sx, sy, sz, tone, mix, lit: Math.min(lit, 1), covered, ...(turn ? { turn } : {}) });
  }
  cube(at: Point, side: number, tone: Tone, lit: number, turn = 0): void {
    this.solid(at, [side, side, side], tone, lit, 1, 0, turn);
  }
  wire(at: Point, [sx, sy, sz]: Point, tone: Tone, much: number, more: { fill?: number; mix?: number; dash?: boolean; under?: boolean; bold?: boolean } = {}): void {
    const alpha = much * this.shown;
    if (alpha <= 0.015) return;
    const [x, y, z] = this.world(at);
    this.wires.push({ x, y, z, sx, sy, sz, tone, mix: more.mix ?? 1, alpha: Math.min(alpha, 1), fill: (more.fill ?? 0) * (sy === 0 ? this.shown : 1), dash: more.dash ?? false, under: more.under ?? false, bold: more.bold ?? false });
  }
  shell(at: Point, side: number, tone: Tone, alpha: number, fill = 0): void {
    if (side > 0.01) this.wire(at, [side, side, side], tone, alpha, { fill });
  }
  line(points: Point[], tone: Tone, alpha: number, more: { dash?: boolean; floor?: boolean } = {}): void {
    if (alpha * this.shown > 0.015) this.lines.push({ at: points.flatMap((point) => this.world(point)), tone, alpha: Math.min(alpha, 1) * this.shown, dash: more.dash ?? false, floor: more.floor ?? false });
  }
  glow(at: Point, r: number, tone: Tone, alpha: number): void {
    if (tone !== "ink") this.glows.push({ at: this.world(at), r, tone, alpha: alpha * this.shown });
  }
  mark(name: Mark["name"], at: Point, size: number, tone: Tone, alpha = 1, { moves = false, bare = false, typed = 1 }: Partial<Pick<Mark, "moves" | "bare" | "typed">> = {}): void {
    if (alpha * this.shown > 0.04) this.marks.push({ name, at: this.world(at), size, moves, bare, typed, tone, alpha: Math.min(alpha, 1) * this.shown });
  }
  cipher(at: Point, one: Cipher): void {
    if (one.open * this.shown > 0.02) this.slots.push({ ...one, at: this.world(at), alpha: this.shown });
  }
  sign(name: Sign["name"], at: Point, tone: Tone, more: { tied?: boolean; small?: boolean; alpha?: number } = {}): void {
    const alpha = (more.alpha ?? 1) * this.shown;
    if (alpha > 0.04) this.signs.push({ name, at: this.world(at), tone, alpha, tied: more.tied ?? true, small: more.small ?? false });
  }
  /** A caption, and the place the pointer finds it by (`r` round it; 0 where a spot of the same name is). `few`: its words in a narrow figure. */
  note(id: string, at: Point, way: Note["way"], rank: number, title: string, says: string | Row[] = [], { opens, few, always = false, r = 0.8 }: { opens?: string; few?: string; always?: boolean; r?: number } = {}): void {
    const brief = this.look.brief && few !== undefined;
    if (!(brief && few === "")) this.notes.push({ id, at: this.world(at), way, rank, title: brief ? few : title, rows: brief ? [] : rowsOf(says), always, ...(opens ? { opens } : {}) });
    if (r > 0) this.spot(id, at, r, title, says, opens);
  }
  tag(tag: Tag): void {
    // What comes or goes has no name: it would lie over what takes its place.
    if (this.shown > 0.95) this.tags.push({ ...tag, at: this.world(tag.at), cable: tag.cable.map((point) => this.world(point)) });
  }
  name(name: Name): void {
    this.names.push({ ...name, alpha: this.shown, by: name.by.map((point) => this.world(point)) });
  }
  /** Makes a mark a link, where its page is known. */
  link(id: string, at: Point, size: number, to: string | undefined): void {
    if (to && this.shown > 0.5) this.links.push({ id, at: this.world(at), size, to });
  }
  host(id: string, at: Point, title: string, alpha = 1): void {
    if (alpha * this.shown > 0.04) this.hosts.push({ id, at: this.world(at), title, alpha: Math.min(alpha, 1) * this.shown });
  }
  task(task: Task): void {
    this.asks = { ...task, at: this.world(task.at) };
  }
  /** A border's corners, and what it is round. */
  area(id: string, corners: readonly Point[], title: string, rows: Row[], opens?: string): void {
    const area = corners.map((corner) => this.world(corner));
    this.spots.push({ id, at: area[0] as Point, r: 0, area, title, rows, ...(opens ? { opens } : {}) });
  }
  spot(id: string, at: Point, r: number, title: string, says: string | Row[] = [], opens?: string, { tie, over, root, ground }: Pick<Spot, "tie" | "over" | "root" | "ground"> = {}): void {
    this.spots.push({ id, at: this.world(at), r, title, rows: rowsOf(says), ...(opens ? { opens } : {}), ...(tie ? { tie: this.world(tie) } : {}), ...(over ? { over: this.world(over) } : {}), ...(root ? { root: this.world(root) } : {}), ...(ground ? { ground: ground.map((corner) => this.world(corner)) } : {}) });
  }
}

/** A way through the world, and the point at a share of its length. */
export class Road {
  readonly points: Point[];
  readonly at: number[];
  readonly long: number;
  constructor(points: Point[]) {
    this.points = points;
    const lengths = [0];
    for (let n = 1; n < points.length; n++) {
      const [a, b] = [points[n - 1] as Point, points[n] as Point];
      lengths.push((lengths[n - 1] as number) + Math.hypot(b[0] - a[0], b[1] - a[1], b[2] - a[2]));
    }
    const all = (lengths[lengths.length - 1] as number) || 1;
    this.long = all;
    this.at = lengths.map((length) => length / all);
  }
  point(k: number): Point {
    for (let n = 1; n < this.at.length; n++) {
      const [a, b] = [this.at[n - 1] as number, this.at[n] as number];
      if (k <= b) return between(this.points[n - 1] as Point, this.points[n] as Point, b > a ? (k - a) / (b - a) : 0);
    }
    return this.points[this.points.length - 1] as Point;
  }
  /** The light a thing leaves behind it, from `head` back: it grows as the thing starts, and is gone when it is there. */
  tail(d: Drawing, head: number, way: 1 | -1, much: number): void {
    const alpha = much * amid(way > 0 ? head : 1 - head, 0.1);
    for (let n = 0; n < 6; n++) {
      const [from, to] = [head - way * n * 0.04, head - way * (n + 1) * 0.04];
      if (Math.min(from, to) < 0 || Math.max(from, to) > 1) break;
      const corner = this.at.findIndex((at) => at > Math.min(from, to) && at < Math.max(from, to));
      d.line([this.point(from), ...(corner >= 0 ? [this.points[corner] as Point] : []), this.point(to)], "ink", alpha * Math.exp(-n * 0.5), { floor: true });
    }
  }
}
