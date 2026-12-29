// Where each label's plate goes: beside what it names, never over another plate, an icon or an agent, and never off the picture. What is
// placed first keeps its place, and a label with no room is left out. Few are there at all times (`Look.labels`): what the
// pointer is on says its own in a tooltip (tooltip.ts), which is placed after all others and moves none of them. Pure.
import type { P, Projection } from "./camera.ts";
import { HIGH, WIDE } from "./cipher.ts";
import { bound, type Drawing, type Host, type Mark, type Name, type Note, type Point, type Sign, type Slot, type Spot, type Tag, type Task } from "./draw.ts";
import { OUT } from "./parts/group.ts";
import { ICON, LANE } from "./parts/sizes.ts";
import { type Area, areaOf, areasOf, covers, cut, EDGE, facing, fits, inPlane, linesOf, marksOf, padOf, type Plate, plateOf, same, signAt, sizeAt, sizeOf, type Skew, skewOf, type Square, stepOf, tiltOf, TYPE, unitOf, wide } from "./plates.ts";
import { EXAMPLE, MOST, type Row, WIDTH } from "./status.ts";
import { type Around, type Held, LEFT, OVER, overIt, RIGHT, footOf, saysOf, tipOf } from "./tooltip.ts";

/** What is said first where a row of signs has no room for all: what failed, what goes on, what passed. */
const FIRST = ["cross", "wait"];
/** The signs there is room for. One that is tied to its thing is always there. */
export function signsOf(scene: Drawing, p: Projection): (Square & { sign: Sign })[] {
  const placed: (Square & { sign: Sign })[] = [];
  const order = (sign: Sign): number => (sign.tied ? -1 : (FIRST.indexOf(sign.name) + 3) % 3);
  for (const sign of [...scene.signs].sort((a, b) => order(a) - order(b))) {
    const one = { sign, ...signAt(sign, p) };
    const apart = (other: Square): boolean => Math.max(Math.abs(other.middle[0] - one.middle[0]), Math.abs(other.middle[1] - one.middle[1])) > (other.side + one.side) / 2;
    if (sign.tied || placed.every(apart)) placed.push(one);
  }
  return placed;
}
/** Where a string's slot is on the picture: its middle, half its sides open and whole, and one letter's size as a step of its plane. */
export function slotAt({ at, room, open }: Slot, p: Projection): { middle: P; half: P; whole: P; sides: Skew } {
  const k = bound((p.zoom / 19) ** 0.3, 0.85, 1.25);
  const high = (TYPE.least * HIGH) / 2;
  const wide = (letters: number): number => (letters * TYPE.least * WIDE) / 2 + 3;
  return { middle: p.at(...at), half: [wide(room) * open, high], whole: [wide(room), high], sides: tiltOf(p).map(([x, y]) => [x * k, y * k]) as unknown as Skew };
}
/** What is down for words that go this way: down in the scene, or square to them on the page where that is too narrow. */
function downOf([x, y]: P, p: Projection): P {
  const [down, high] = unitOf(stepOf(p, 0, -1, 0));
  return high > 0.3 * p.zoom && x > 0.6 ? down : [-y, x];
}
/** How words lie along the lanes, as unit steps: in the icons' plane, or turned on the page where that is too narrow for them. */
function alongLanes(p: Projection): Skew {
  const [right] = unitOf(stepOf(p, 1, 0, 0));
  return [right, downOf(right, p)];
}
/** The name of a border, turned as the lanes are: its end is at the end of its segment, or it is over that where the segment goes across the lanes. */
function named({ id, by, title, alpha = 1, links }: Name, p: Projection, lit: boolean): Plate {
  const w = Math.ceil(title.length * TYPE.size * TYPE.advance) + 2 * padOf(true)[0];
  const h = TYPE.low + 2 * padOf(true)[1];
  const leader = by.map((point) => p.at(...point)).reverse();
  const tilt = alongLanes(p);
  const [[ax, ay], [cx, cy]] = tilt;
  const [x, y] = leader[leader.length - 1] as P;
  const [from, to] = [by[0] as Point, by[1] as Point];
  const [back, up] = from[2] === to[2] ? [w, h / 2] : [w / 2, h];
  // One that is askew goes with its lane in no steps; the others are on whole pixels, so their letters are sharp.
  const near = Math.abs(ax * ay) > 1e-6 ? (v: number): number => v : Math.round;
  return plateOf({ id: `name-${id}`, of: id, x: near(x - back * ax - up * cx), y: near(y - back * ay - up * cy), w, h, tilt, title, leader, bare: true, lit, alpha, links });
}
/** From the names that a bracket holds to it, in pixels. Its ends are as long, less the room before a name. */
const BRACKET = 11;
/** The name of what holds others: on a bracket behind their names, and across them. */
function embracing({ id, by, title, past = [0, 0], alpha = 1, links }: Name, p: Projection, lit: boolean, brief: boolean): Plate {
  const w = Math.ceil(title.length * TYPE.large * TYPE.advance) + 2 * padOf(true)[0];
  const h = TYPE.line + 2 * padOf(true)[1];
  const [[ix, iy], unit] = unitOf(stepOf(p, 1, 0, 0));
  const reach = OUT * unit + wide("x".repeat(past[brief ? 1 : 0])) + 2 * padOf(true)[0] + BRACKET;
  const [far, near] = [by[0], by[1]].map((point) => { const [x, y] = p.at(...(point as Point)); return [x - ix * reach, y - iy * reach]; }) as [P, P];
  const inside = ([x, y]: P): P => [x + ix * 6, y + iy * 6];
  // It is read towards the far side: up the page, or on a phone from the left. Longer than its bracket, it goes on at the near side, away from the road.
  const [[rx, ry], long] = unitOf([far[0] - near[0], far[1] - near[1]]);
  const [dx, dy] = downOf([rx, ry], p);
  const from = w > long ? long - w : (long - w) / 2;
  const [x, y] = [near[0] + rx * from - ix * 4 - dx * h, near[1] + ry * from - iy * 4 - dy * h];
  return plateOf({ id: `name-${id}`, of: id, x, y, w, h, tilt: [[rx, ry], [dx, dy]], title, leader: [inside(far), far, near, inside(near)], bare: true, large: true, lit, alpha, links });
}
/** A card's words: letters in a line and lines, the first that has room; and the letters its first line is wide at least. */
const CARDS: readonly P[] = [[28, 2], [22, 2], [36, 1], [18, 2], [28, 1], [18, 1], [12, 3]];
const LEAST = 12;
/** A card's lines as far as they are typed, and the line and the letter that is typed now. */
function typedOf(lines: readonly string[], written: number): { rows: Row[]; caret: P | null } {
  let more = Math.round(written * lines.join("").length);
  let caret: P | null = null;
  const rows = lines.map((line, n): Row => {
    const text = line.slice(0, more);
    if (written < 1 && !caret && (more < line.length || n === lines.length - 1)) caret = [n, text.length];
    more -= text.length;
    return { text };
  });
  return { rows, caret };
}
/** Where along its edge what is tied to a mark meets it: its middle first. */
const ENDS = [0.5, 0.7, 0.3, 0.85, 0.15, 0.97] as const;
/** At a side, it is down from its line first: the status is up there, and it grows and shrinks. */
const LOW = [0.15, 0.3, 0.5, 0.7, 0.85, 0.97] as const;
/** Ties words to a mark: in the plane the marks stand in, at this side of it, by the shortest of these lines where nothing else is. */
function tie(plate: Plate, at: Point, size: number, p: Projection, [dx, dy]: P, lines: readonly number[], taken: readonly Area[], ends: readonly number[]): Plate | null {
  const [from, tilt, { w, h }] = [p.at(...at), tiltOf(p), plate];
  const [[ax, ay], [bx, by]] = tilt;
  const to = (along: number, down: number): P => [from[0] + along * ax + down * bx, from[1] + along * ay + down * by];
  const all = [...taken, areaOf({ middle: from, side: sizeAt(size, p.zoom) })];
  const [wide, high] = skewOf(p, sizeAt(size, p.zoom) / 2).map(([x, y]) => Math.hypot(x, y)) as [number, number];
  for (const line of lines) for (const end of ends) {
    const [begins, ends] = [to(dx * wide, dy * high), to(dx * (wide + line), dy * (high + line))];
    const [x, y] = to(dx * (wide + line) - w * (dx ? (1 - dx) / 2 : end), dy * (high + line) - h * (dy ? (1 - dy) / 2 : end)).map(Math.round) as P;
    const over = { x: Math.min(begins[0], ends[0]), y: Math.min(begins[1], ends[1]), w: Math.abs(ends[0] - begins[0]), h: Math.abs(ends[1] - begins[1]) };
    const one = { ...plate, x, y, tilt, leader: [begins, ends] };
    if (!covers(over, taken) && fits(one, p, all)) return one;
  }
  return null;
}
const smallOf = (letters: number): number => Math.ceil(letters * TYPE.small * TYPE.advance);
/** The card is over its bubble, or where the road goes down the page, at the side of it where no names are. */
function cardOf({ at, ref, type, words, written, link }: Task, p: Projection, lit: boolean, taken: readonly Area[]): Plate | null {
  for (const side of [OVER, RIGHT, LEFT] as P[]) for (const [letters, most] of CARDS) {
    // As large as all its words need, from the first letter on, with room for a type that is known later.
    const lines = linesOf(words, letters, most);
    const { rows, caret } = typedOf(lines, written);
    const size = { x: 0, y: 0, w: smallOf(Math.max(LEAST, ...lines.map((one) => one.length + 1))) + 2 * TYPE.padX, h: (1 + lines.length) * TYPE.low + 2 * TYPE.padY };
    const title = cut(ref, Math.max(letters - (type?.length ?? 0) - 2, 6));
    const plate = plateOf({ id: "card", of: "trigger", ...size, title, links: link ? { [title]: link } : undefined, rows, card: { type, caret }, lit });
    const one = tie(plate, at, ICON.message, p, side, [side === OVER ? 14 : 10, 26, 38, 50, 62], taken, side === OVER ? ENDS : LOW);
    if (one) return one;
  }
  return null;
}
/** From a globe down to its name, in pixels: the second row is for two lanes at work side by side on a phone, where a name is wider than a lane. */
const ROWS = [6, 26] as const;
/**
 * The name of what is outside: always under its globe, and never on the line that leads there. It is in the middle, or as near to that as the
 * picture's edge, GitHub's mark and the next lane's globe let it be, whether that lane has one now or not: so it stays where it is while others come and go.
 */
function hostOf({ id, at, title, alpha }: Host, p: Projection, many: boolean, stands: readonly Square[], taken: readonly Area[], first: number): Plate | null {
  const [w, h] = [smallOf(title.length) + 2 * padOf(true)[0], TYPE.low + 2 * padOf(true)[1]];
  const [side, tilt, [x, y]] = [sizeAt(ICON.globe, p.zoom), tiltOf(p), p.at(...at)];
  const [[ax, ay], [bx, by]] = tilt;
  const half = Math.hypot(...skewOf(p, side / 2)[1]);
  const askew = Math.abs(ay) > 1e-3;
  const placed = ROWS.map((row, took): Plate => {
    let left = -w / 2;
    // Askew, the next lane's globe is under this one and before it. Near by there is one lane.
    if (askew && many) left = bound(inPlane(p.at(at[0], at[1], at[2] + LANE), [x, y], tilt)[0] + side / 2 + 4, left, 0);
    for (const one of stands) {
      const [along, down] = inPlane(one.middle, [x, y], tilt);
      if (along > 0 && Math.abs(down - half - row - h / 2) < (one.side + h) / 2 + 3) left = Math.min(left, along - one.side / 2 - 4 - w);
    }
    // It stays in the picture, and under its globe.
    left = askew ? Math.max(Math.min(left, (p.width - 2 - x - Math.max(half + row + h, 0) * bx) / ax - w), -w) : bound(left, 2 - x, p.width - w - 2 - x);
    return plateOf({ id, x: x + left * ax + (half + row) * bx, y: y + left * ay + (half + row) * by, w, h, tilt, title, bare: true, small: true, alpha, took });
  });
  return [placed[first] as Plate, ...placed].find((plate) => fits(plate, p, taken)) ?? null;
}
/** From a side to the name along it. */
const OFF = 5;
/** A name along the near side of its square, from the corner on the left: each box has it in the same place. */
function along({ id, at: [x, y, z], half, title, row, opens }: Tag, p: Projection): Plate {
  const rows = row ? [{ text: row }] : [];
  const [from, to] = [p.at(x - half, y, z + half), p.at(x + half, y, z + half)];
  const [[ux, uy]] = unitOf([to[0] - from[0], to[1] - from[1]]);
  const { w, h } = sizeOf(title, rows, true);
  // Level with the page, it can move a little to stay in the picture.
  const x0 = from[0] - uy * OFF;
  return plateOf({ id, w, h, title, rows, bare: true, opens, x: Math.abs(uy) > 1e-3 ? x0 : Math.min(x0, p.width - w - 2), y: from[1] + ux * OFF, tilt: [[ux, uy], [-uy, ux]], lit: true });
}
/** Whether a point of the picture is on a square of the floor. */
function within(point: P, { at, half }: Tag, p: Projection): boolean {
  return inPlane(point, p.at(...at), [stepOf(p, 1, 0, 0), stepOf(p, 0, 0, 1)]).every((far) => Math.abs(far) < half);
}
/** Whether a line runs through a caption: every few pixels of it are tried. */
function runsThrough(line: readonly P[], { x, y, w, h, tilt = facing(1) }: Plate): boolean {
  return line.slice(1).some(([x1, y1], n) => {
    const [x0, y0] = line[n] as P;
    const steps = Math.ceil(Math.hypot(x1 - x0, y1 - y0) / 4);
    return Array.from({ length: steps + 1 }, (_none, k) => [x0 + ((x1 - x0) * k) / steps, y0 + ((y1 - y0) * k) / steps] as P).some((point) => {
      const [along, down] = inPlane(point, [x, y], tilt);
      return along > 0 && along < w && down > 0 && down < h;
    });
  });
}
/** On the picture. */
const STRAIGHT: Partial<Record<Note["way"], P>> = { up: [0, -1], down: [0, 1], left: [-1, 0], right: [1, 0] };
/** Along the floor: against a run's way and with it, and to the far side and the near one. */
const STEPS: Partial<Record<Note["way"], Point>> = { far: [-1, 0, 0], past: [1, 0, 0], back: [0, 0, -1], near: [0, 0, 1] };
/** The way on the picture a caption goes from what it names. */
function wayOf(way: Note["way"], p: Projection): P {
  const straight = STRAIGHT[way];
  if (straight) return straight;
  return unitOf(stepOf(p, ...(STEPS[way] as Point)))[0];
}
const shows = ({ labels }: Drawing["look"], note: Note): boolean => labels === "all" || (labels !== "none" && (note.always || (labels !== "few" && labels.includes(note.id.replace(/-.*/, "")))));
/** The status, and the word for an example: each in its corner, before anything else has a place. */
function cornersOf(scene: Drawing, p: Projection): Plate[] {
  const { panel, example } = scene;
  const placed: Plate[] = [];
  if (panel) {
    const { title, rows } = panel;
    const w = Math.min(WIDTH, p.width - 2 * EDGE);
    const letters = (row: Row): number => Math.floor((w - 2 * TYPE.padX - (row.mark ? TYPE.mark : 0)) / (TYPE.size * TYPE.advance));
    const all = rows.flatMap((row) => linesOf(row.text, letters(row), 4).map((text, n): Row => (n ? { ...row, text, more: true } : { ...row, text })));
    const whole = sizeOf(title, all).h;
    const h = Math.min(whole, MOST, p.height - 2 * EDGE);
    placed.push(plateOf({ id: "status", x: EDGE, y: p.height - h - EDGE, w, h, ...(whole > h ? { whole } : {}), title, rows: all, }));
  }
  if (example) {
    const { w, h } = sizeOf(EXAMPLE, [], true);
    // In a picture with no room for both it is over the drawing.
    const x = p.width - w - EDGE + padOf(true)[0];
    placed.push(plateOf({ id: "example", x, y: placed.some(({ x: left, w: wide }) => left + wide + 3 > x) ? 6 : p.height - h - 6, w, h, title: EXAMPLE, bare: true }));
  }
  return placed;
}
/** What has one place: the names of the boxes, those of the projects and repositories, and the card. Each is added where it has room. */
function placeNames(scene: Drawing, p: Projection, marks: readonly (Square & { mark: Mark })[], asked: Spot | null, placed: Plate[], before: ReadonlyMap<string, number>): void {
  // The boxes' names, all with their places, or where a small figure has no room for that, alone.
  const whole = scene.tags.map((tag) => along(tag, p));
  const cables = scene.tags.map(({ cable }) => cable.map((point) => p.at(...point)));
  const clear = (plate: Plate): boolean =>
    scene.tags.every((tag) => tag.id === plate.id || !areasOf(plate).some(({ x, y, w, h }) => within([x + w / 2, y + h / 2], tag, p))) && !cables.some((cable) => runsThrough(cable, plate));
  if (whole.every((plate) => clear(plate) && fits(plate, p, [...placed, ...whole.filter((other) => other !== plate)].flatMap(areasOf)))) placed.push(...whole);
  else for (const tag of scene.tags) {
    const plate = along({ ...tag, row: "" }, p);
    if (clear(plate) && fits(plate, p, placed.flatMap(areasOf))) placed.push(plate);
  }
  // What stands on the road is under no name and no card; the card's own bubble is where its line begins.
  const stands = marks.filter(({ mark }) => !mark.moves && mark.name !== "message").map(areaOf);
  const bubbles = marks.filter(({ mark }) => !mark.moves && mark.name === "message").map(areaOf);
  // A name has its one place. With no room there it is left out, and the pointer still says it.
  for (const name of [...scene.names].sort((a, b) => Number(Boolean(a.past)) - Number(Boolean(b.past)))) {
    const taken = [...placed.flatMap(areasOf), ...stands, ...bubbles];
    const plate = (scene.look.brief ? [name.short] : [name.title, name.short]).map((title) => (name.past ? embracing({ ...name, title }, p, name.id === asked?.id, scene.look.brief) : named({ ...name, title }, p, name.id === asked?.id))).find((one) => fits(one, p, taken));
    if (plate) placed.push(plate);
  }
  // What is there keeps its row, and what comes takes the first that is free.
  for (const host of [...scene.hosts].sort((a, b) => b.alpha - a.alpha)) {
    const others = marks.filter(({ mark }) => !mark.moves && !same(mark.at, host.at));
    const plate = hostOf(host, p, scene.look.detail !== "near", others.filter(({ mark }) => mark.name === "github"), [...placed.flatMap(areasOf), ...others.map(areaOf)], before.get(host.id) ?? 0);
    if (plate) placed.push(plate);
  }
  const { asks } = scene;
  if (!asks) return;
  const card = cardOf(asks, p, asked?.id === "trigger", [...placed.flatMap(areasOf), ...stands]);
  if (card) placed.push(card);
}
/** Where a caption tries to be when there is no room the way it would like. */
const WAYS = ["right", "left", "down", "up"] as const;
/** The places it tries each way. */
const TRIES = 15;
/** The last rank of what must have a caption: it tries every way, and may be over an icon where there is no other room. */
const NEEDED = 3;
/** A label, as near to what it names as there is room. `first`: the place to try before the others. */
function beside(note: Note, { scene, p, placed, marks, icons }: Around, first: number): Plate | null {
  // What has a sign has its label on the sign.
  const from = footOf(note.at, scene, p, marks);
  if (from[0] < -4 || from[0] > p.width + 4 || from[1] < -4 || from[1] > p.height + 4) return null;

  const needed = note.rank <= NEEDED;
  const ways = [note.way, ...(needed ? WAYS.filter((way) => way !== note.way) : [])].map((way) => wayOf(way, p));
  const says = saysOf(note, p, scene.look.states);
  /** Farther out, step by step; and at each step a little to either side. */
  const made = (rows: Row[], took: number): Plate => {
    const { w, h } = sizeOf(says.title, rows);
    const [dx, dy] = ways[Math.floor(took / TRIES)] as P;
    const reach = 10 + 14 * Math.floor((took % TRIES) / 3);
    const side = [0, 1, -1][took % 3]! * 0.42;
    const [x, y] = [from[0] + dx * (reach + w / 2) - dy * side * w - w / 2, from[1] + dy * (reach + h / 2) + dx * side * h * 1.4 - h / 2];
    return plateOf({ ...says, x: Math.round(bound(x, 2, Math.max(p.width - w - 2, 2))), y: Math.round(bound(y, 2, Math.max(p.height - h - 2, 2))), w, h, rows, tone: rows.length ? says.tone : "ink", took });
  };
  const last = TRIES * ways.length;
  const tries = [Math.min(first, last - 1), ...Array(last).keys()];
  const find = (rows: Row[], taken: readonly Area[]): Plate | undefined => {
    for (const took of tries) {
      const plate = made(rows, took);
      if (!covers(plate, taken)) return plate;
    }
    return undefined;
  };
  const others = placed.flatMap(areasOf);
  // An icon's label is right over it, on a short line. With no room for all its lines, the first one alone.
  const icon = marks.find(({ mark }) => same(mark.at, note.at));
  const over = icon && overIt(says, from, p, [...others, ...marks.map(areaOf)]);
  if (over) return over;
  const clear = [...others, ...icons];
  const plate = find(says.rows, clear) ?? find([], clear) ?? (needed ? (find(says.rows, others) ?? find([], others)) : undefined);
  if (!plate) return null;

  const near: P = [bound(from[0], plate.x, plate.x + plate.w), bound(from[1], plate.y, plate.y + plate.h)];
  if (Math.hypot(near[0] - from[0], near[1] - from[1]) > 6) plate.leader = [from, near];
  return plate;
}

/**
 * Every caption of a picture. `before`: the place each label took in the last frame. `asked`: what the pointer is on, and `held`: the place its
 * tooltip has. A tooltip comes last and over all else, so no label moves for it.
 */
export function platesOf(scene: Drawing, p: Projection, before: ReadonlyMap<string, number> = new Map(), asked: Spot | null = null, held?: Held): Plate[] {
  const placed = cornersOf(scene, p);
  const marks = marksOf(scene, p);
  if (scene.look.labels !== "none") placeNames(scene, p, marks, asked, placed, before);
  const icons = [...signsOf(scene, p), ...marks, ...scene.glows.map(({ at, r }): Square => ({ middle: p.at(...at), side: r * 0.8 * p.zoom }))].map(areaOf);
  const around = { scene, p, placed, marks, icons };
  for (const note of scene.notes.filter((one) => shows(scene.look, one)).sort((a, b) => a.rank - b.rank)) {
    const plate = beside(note, around, before.get(note.id) ?? 0);
    if (plate) placed.push(plate);
  }
  const tip = asked && !placed.some(({ id }) => id === asked.id) && tipOf(asked, around, held);
  if (tip) placed.push(tip);
  return placed;
}
