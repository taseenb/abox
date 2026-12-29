// The code a run works in: a cell is a file, and a folder is a plot. The files a run changes rise over their folder, so what
// is up is the change and what is down is the rest. A cell that is up is as tall as its change is long. Where a run works in
// several repositories, each has its part of the plots, so a cell is as large as with one repository, and the whole takes the same place.
import type { File, Known, Repo, Spotted } from "../data.ts";
import { clamp, ease } from "../math.ts";
import { amid, comes, flash, goes, LANDS, type Light, lighten, passes, remade } from "../motion.ts";
import { bound, type Drawing, type Point, type Tone } from "../draw.ts";
import type { Row } from "../status.ts";

const PITCH = 0.44;
const CUBE = 0.37;
/** Two plots each way, of three cells by three, and a street between them. */
const SIDE = 3;
const PLOTS: readonly Point[] = [[-1, 0, -1], [1, 0, -1], [-1, 0, 1], [1, 0, 1]];
const ALL: readonly number[] = [0, 1, 2, 3];
/** Which plots each repository has, by how many there are; past four, the others are not drawn. */
const SHARES: readonly (readonly (readonly number[])[])[] = [[ALL], [[0, 1], [2, 3]], [[0, 1], [2], [3]], [[0], [1], [2], [3]]];
export const plotsOf = (n: number, of: number): readonly number[] => SHARES[bound(of, 1, SHARES.length) - 1]?.[n] ?? [];
const OUT = 2 * PITCH;
export const LAYERS = 5;
/** How high the columns of each plot are to each other, so the code has a shape of its own and not four flat blocks. */
const SKYLINE: readonly (readonly number[])[] = [[4.2, 3.1, 1.2, 5, 3.4, 1.4, 2.2, 1.7, 1.1], [1.1, 2.4, 1.3, 1.9, 5, 3.2, 1.2, 4.1, 2.2], [1.3, 3.1, 1.2, 2.3, 4.2, 1.7, 1.1, 2.1, 1.4], [1.9, 1.2, 1.1, 3.3, 2.2, 1.3, 5, 3.6, 1.6]];
export const FOOT = 7 * PITCH;
/** From the middle of the code to the side of its outermost cells. */
const REACH = OUT + PITCH + CUBE / 2;
/** Where an agent stays over the code. */
export const HOVER = 3.9;
const GROUND = 0.03;

interface Home {
  plot: number;
  /** Its column in the plot, 0 … 8, and how high it is. */
  column: number;
  level: number;
}
export interface Plan {
  folders: { name: string; files: number; plot: number }[];
  /** The plot of each folder. */
  plots: Map<string, number>;
  homes: Map<string, Home>;
  /** The files in each column of each plot. */
  heights: number[][];
}

const folderOf = (path: string): string => (path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : ".");
const plans = new WeakMap<readonly string[], Map<string, Plan>>();

/** Where each file of a repository stands: the same for the same paths and plots, so nothing moves while a run works. */
export function planOf({ paths }: Pick<Repo, "paths">, share: readonly number[] = ALL): Plan {
  const mine = plans.get(paths) ?? new Map<string, Plan>();
  const known = mine.get(share.join());
  if (known) return known;
  const folders = new Map<string, string[]>();
  for (const path of paths) folders.set(folderOf(path), [...(folders.get(folderOf(path)) ?? []), path]);
  const largest = [...folders].sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));
  // Where there are more folders than plots, the small ones share the last.
  const own = largest.length > share.length ? share.length - 1 : largest.length;
  const rest = largest.slice(own);
  const drawn = largest.slice(0, own).map(([name, files]) => ({ name, files }));
  if (rest.length) drawn.push({ name: own ? `${rest.length} more folders` : `${rest.length} folders`, files: rest.flatMap(([, files]) => files) });
  const plots = new Map(largest.map(([name], n) => [name, share[Math.min(n, own)] as number]));
  const homes = new Map<string, Home>();
  const heights = PLOTS.map(() => Array.from({ length: SIDE * SIDE }, () => 0));
  drawn.forEach(({ files }, n) => {
    const plot = share[n] as number;
    const high = heights[plot] as number[];
    const wanted = SKYLINE[plot] as readonly number[];
    for (const path of [...files].sort()) {
      // The column that is the farthest from the height it is to have; a full one has its turn when all are.
      const after = (at: number): number => ((high[at] as number) + 1) / (wanted[at] as number) + ((high[at] as number) >= LAYERS ? 99 : 0);
      const column = wanted.reduce((best, _want, at) => (after(at) < after(best) ? at : best), 0);
      const level = Math.min(high[column] as number, LAYERS - 1);
      homes.set(path, { plot, column, level });
      high[column] = level + 1;
    }
  });
  const plan = { folders: drawn.map(({ name, files }, n) => ({ name, files: files.length, plot: share[n] as number })), plots, homes, heights };
  plans.set(paths, mine.set(share.join(), plan));
  return plan;
}

const columnAt = (plot: number, column: number): [number, number] => {
  const [px, , pz] = PLOTS[plot] as Point;
  return [px * OUT + ((column % SIDE) - 1) * PITCH, pz * OUT + (Math.floor(column / SIDE) - 1) * PITCH];
};
/** How tall the cell of a changed file is. */
const tallOf = (lines: number | null): number => CUBE * (0.55 + 1.15 * (lines === null ? 0.4 : clamp(Math.log2(1 + lines) / 7)));
/** It grows from the height it had. */
function tall(file: File): number {
  const now = tallOf(file.added === null || file.removed === null ? null : file.added + file.removed);
  return file.before ? now + (tallOf(file.before) - now) * goes(agoOf(file), 0.5) : now;
}
/** Seconds since the last change to a file, and since it is among the changed ones: from when the line of the agent that makes it is there. */
const agoOf = ({ ago }: File): number | undefined => (ago === null ? undefined : ago - LANDS);
const firstOf = (file: File): number | undefined => (file.first === undefined ? agoOf(file) : file.first - LANDS);

export interface Raised {
  file: File;
  at: Point;
  size: Point;
  /** How much of it is there: it grows from its middle, over the place that it leaves. */
  up: number;
}

/** The changed files, each over the column it comes from; a new one over the shortest column of its folder. */
export function raisedOf(repo: Repo, files: readonly File[], share: readonly number[] = ALL): Raised[] {
  if (!share.length) return [];
  const { homes, heights, plots } = planOf(repo, share);
  const tops = heights.map((plot) => plot.map((height) => GROUND + height * PITCH));
  // How many are in each column, whatever their size is now: so a new file has one place for good.
  const full = heights.map((plot) => [...plot]);
  return files.map((file) => {
    let home = homes.get(file.path);
    if (!home) {
      const plot = plots.get(folderOf(file.path)) ?? (share[0] as number);
      const columns = full[plot] as number[];
      home = { plot, column: columns.indexOf(Math.min(...columns)), level: 0 };
    }
    const columns = tops[home.plot] as number[];
    (full[home.plot] as number[])[home.column] = ((full[home.plot] as number[])[home.column] as number) + 1;
    const up = comes(firstOf(file), 0.5);
    const high = tall(file);
    const base = (columns[home.column] as number) + 0.26 * up;
    columns[home.column] = base + (high + 0.07) * up;
    const [x, z] = columnAt(home.plot, home.column);
    return { file, at: [x, base + high / 2, z], size: [CUBE, high, CUBE], up };
  });
}

/** What an agent has its eye on: how much, and in what colour. */
export interface Gaze extends Spotted {
  tone: Tone;
  much: number;
}
export interface CodeLook {
  /** How awake the code is, 0 … 1: it is dim while its run waits or is stopped. */
  awake: number;
  /** 0 … 1: the change is gathered, and gone from here. */
  packed: number;
  /** 0 … 1: only where it was: the run is cancelled, and its work is thrown away. */
  hollow: number;
  /** What the reviewer's scan is at, and how much of the scan is there. */
  scan: number;
  scans: number;
  /** Seconds since the change was approved. */
  approved?: number | undefined;
  /** Seconds since the code came, and 0 … 1 how far it is gone again. */
  here?: number | undefined;
  gone?: number;
  gazes?: readonly Gaze[];
  /** 0 … 1: how far a faint light has gone over all of it, from the side where a session's line ends. A session's: it says nothing of a file. */
  wave?: number;
  /** 0 … 1: all of it is taken down cell by cell, and built again. A session's too, so it is every cell. */
  made?: number;
}
export const STILL: CodeLook = { awake: 0, packed: 0, hollow: 0, scan: 0, scans: 0 };
/** Where the reviewer's scan is, from the floor to over the highest change. */
export const scanAt = (read: number): number => 0.05 + 3 * read;

/** What lights a place at a height, over the light it has itself: the scan as it passes, an agent's eye, approval, from the ground up, and a wave, as far from the side it comes from as it is. */
function lights(own: Light, y: number, look: CodeLook, gaze: Gaze | undefined, far?: number): Light {
  let light = look.scans > 0 ? lighten(own, "reviewer", 0.62 * look.scans * passes(y, look.scan), 0.75) : own;
  if (look.approved !== undefined && look.approved < 1.6) light = lighten(light, "ink", 0.5 * amid((look.approved - 0.18 * y) / 0.9, 0.4));
  if (look.wave) light = lighten(light, "ink", 0.3 * amid(look.wave, 0.3) * (far === undefined ? 1 : passes(far, look.wave * 0.75 * FOOT, 0.7)));
  return gaze ? lighten(light, gaze.tone, 0.7 * gaze.much, 0.85) : light;
}
/** A colour for each plot as its cells are built again: the four there are. */
const HUES: readonly Tone[] = ["triage", "lead", "reviewer", "builder"];
/** The order the cells are built in: from the ground up, and round the middle on each level. */
function orderOf(homes: ReadonlyMap<string, Home>): Map<string, number> {
  const turn = ({ plot, column, level }: Home): number => { const [x, z] = columnAt(plot, column); return level * 10 + Math.atan2(z, x); };
  return new Map([...homes].sort((a, b) => turn(a[1]) - turn(b[1])).map(([path], n) => [path, n]));
}
/** How large a place's cell is while the code comes, from the middle and the ground, and while it goes, from the top. */
function thereOf(x: number, y: number, z: number, { here, gone = 0 }: CodeLook): number {
  const level = clamp(y / (LAYERS * PITCH));
  const came = here === undefined || here > 2 ? 1 : ease(0, 0.28, here - 0.55 * (Math.hypot(x, z) / FOOT) - 0.55 * level);
  return gone > 0 ? came * (1 - ease(0, 0.4, gone * 1.4 - (1 - level))) : came;
}

/** How a changed file looks: in its agent's colour just after a change, then white, then at rest; and in the reviewer's when it is sent back. */
export function cellOf({ file, at }: Pick<Raised, "file" | "at">, beat: number, look: CodeLook = STILL): Light & { hollow: number; marked: number } {
  // The review finds a thing as its scan passes it, and the builder's change puts it right.
  const marked = file.marked ? 1 : file.found ? ease(at[1] - 0.1, at[1] + 0.25, look.scan) : file.healed ? goes(agoOf(file), 0.3) : 0;
  const fresh = flash(agoOf(file));
  let light: Light = { tone: "ink", mix: 1, lit: 0.6 };
  light = lighten(light, "reviewer", marked * (0.45 + 0.25 * Math.sin(beat * 6)));
  if (light.tone !== "ink") light = { ...light, mix: marked };
  light = lighten(light, "builder", 0.9 * fresh);
  // It wakes before it leaves.
  if (look.packed > 0) light = lighten(light, "ink", ease(0, 0.25, look.packed));
  const own = lights(light, at[1], look, look.gazes?.find(({ path }) => path === file.path));
  return { ...own, marked, hollow: file.how === "deleted" ? ease(0.2, 0.9, firstOf(file) ?? 9) : 0 };
}

/** The top of the code at its middle: what an agent on no known file points at, and what a run's state is tied to. */
export const TOP: Point = [0, 1.5 * PITCH + GROUND, 0];

/** A repository of the code: its files where they are listed, those a run changed, and what it says of itself. */
export interface Part {
  repo: string;
  known: Repo | undefined;
  files: Known<readonly File[]>;
  rows: Row[];
}

/** Draws the code round its middle, and gives where a file is, for an agent to point at. */
export function code(d: Drawing, id: string, parts: readonly Part[], look: CodeLook): (file: Spotted) => Point | null {
  if (look.hollow > 0) d.wire([0, GROUND + PITCH, 0], [FOOT, 2 * PITCH, FOOT], "ink", 0.4 * look.hollow * (1 - (look.gone ?? 0)), { dash: true });
  if (look.hollow >= 1) return () => null;
  const finds = new Map(parts.map((part, n) => {
    const share = plotsOf(n, parts.length);
    if (parts.length > 1 && share.length) d.at([0, 0, 0], () => border(d, id, part, share), comes(look.here) * (1 - (look.gone ?? 0)));
    const mine = { ...look, gazes: (look.gazes ?? []).filter(({ repo }) => repo === part.repo) };
    return [part.repo, share.length ? cells(d, parts.length > 1 ? `${id}:${part.repo}` : id, part, share, mine) : () => null];
  }));
  return ({ repo, path }) => finds.get(repo)?.(path) ?? null;
}

/** The middle of some plots and how much floor they take: one way, then the other. */
function floorOf(share: readonly number[]): { x: number; z: number; wide: number; deep: number } {
  const side = (axis: 0 | 2): [number, number] => {
    const all = share.map((plot) => (PLOTS[plot] as Point)[axis] * OUT);
    return [(Math.min(...all) + Math.max(...all)) / 2, Math.max(...all) - Math.min(...all) + SIDE * PITCH];
  };
  const [[x, wide], [z, deep]] = [side(0), side(2)];
  return { x, z, wide, deep };
}

/** Round one repository of several: what is in it, and whose it is. */
function border(d: Drawing, id: string, { repo, known, rows }: Part, share: readonly number[]): void {
  const { x, z, wide, deep } = floorOf(share);
  // A dashed one: not all of its files are drawn.
  d.wire([x, GROUND, z], [wide + 0.2, 0, deep + 0.2], "ink", 0.7, { dash: (known?.more ?? 0) > 0 });
  if (d.look.detail === "near") d.spot(`${id}:repo:${repo}`, [x - wide / 2, GROUND, z], 0.3, repo, rows);
}

/** The files that stand where they are: a cell for each, and the floor of each folder. `away`: those that leave their place, and how far each is gone from it. */
function standing(d: Drawing, id: string, repo: Repo, share: readonly number[], away: ReadonlyMap<string, number>, look: CodeLook, dim: number): void {
  const near = d.look.detail === "near";
  const { folders, homes } = planOf(repo, share);
  const stand = [...homes].filter(([path]) => (away.get(path) ?? 0) < 1);
  // A file that no longer stands in its column leaves the place empty.
  const { made = 0 } = look;
  const order = made > 0 ? orderOf(homes) : null;
  const whole = (look.here ?? 9) > 2 && !look.gone && !order;
  const full = new Set(stand.filter(([path]) => whole && !away.has(path)).map(([, { plot, column, level }]) => `${plot} ${column} ${level}`));
  // What an agent touches lights up, and what is over it in its column a little: the light goes down through them to the file.
  const gazed = new Map((look.gazes ?? []).flatMap((gaze) => {
    const at = homes.get(gaze.path);
    return at ? [[`${at.plot} ${at.column}`, (level: number): Gaze | undefined => (level < at.level ? undefined : { ...gaze, much: gaze.much * (level > at.level ? 0.45 : 1) })]] : [];
  }));
  for (const [path, { plot, column, level }] of stand) {
    const [x, z] = columnAt(plot, column);
    const y = GROUND + (level + 0.5) * PITCH;
    const covered = (dx: number, dy: number, dz: number): boolean => {
      const [cx, cz] = [(column % SIDE) + dx, Math.floor(column / SIDE) + dz];
      return cx < SIDE && cz < SIDE && full.has(`${plot} ${cx + SIDE * cz} ${level + dy}`);
    };
    const anew = remade(made, order?.get(path) ?? 0, homes.size);
    const side = CUBE * thereOf(x, y, z, look) * (1 - (away.get(path) ?? 0)) * anew.size;
    if (side < 0.01) continue;
    const { tone, mix, lit } = lighten(lights({ tone: "ink", mix: 1, lit: 0.25 }, y, look, gazed.get(`${plot} ${column}`)?.(level), 0.75 * (x + REACH)), HUES[plot] as Tone, 0.85 * anew.lit);
    d.solid([x, y, z], [side, side, side], tone, lit * dim, mix, (covered(0, 1, 0) ? 1 : 0) + (covered(1, 0, 0) ? 2 : 0) + (covered(0, 0, 1) ? 4 : 0));
    if (near) d.spot(`${id}:${path}`, [x, y, z], 0.24, path, "not changed");
  }
  const floor = ease(0, 0.4, look.here ?? 9);
  if (repo.more > 0 && floor > 0 && share.length === ALL.length) {
    const { x, z, wide, deep } = floorOf(share);
    d.wire([x, GROUND, z], [wide + 0.7, 0, deep + 0.7], "ink", 0.3 * floor, { dash: true });
  }
  if (near && floor > 0) for (const { name, files, plot } of folders) {
    const [x, , z] = PLOTS[plot] as Point;
    d.wire([x * OUT, 0.02, z * OUT], [SIDE * PITCH + 0.12, 0, SIDE * PITCH + 0.12], "ink", 0.16 * floor);
    d.spot(`${id}:folder:${name}`, [x * OUT, 0.02, z * OUT + 0.7], 0.2, `${name}/`, `${files} files`);
  }
}

const changeRows = ({ how, added, removed, marked }: File): Row[] => [{ text: added === null ? how : `${how}: +${added} −${removed} lines` }, ...(marked ? [{ text: "sent back by the reviewer", who: "reviewer" as const }] : [])];
/** A file that the run changed, over its folder. */
function changed(d: Drawing, id: string, one: Raised, look: CodeLook, dim: number): void {
  const { file, at, size, up } = one;
  if (d.look.detail === "near") d.spot(`${id}:${file.path}`, at, 0.28, file.path, changeRows(file));
  const there = up * thereOf(...at, look);
  const { hollow, marked, ...light } = cellOf(one, d.look.beat, look);
  // Gone, it leaves its outline: what a run changed can still be read when the run is over. parcel.ts has the file itself.
  const left = Math.max(0.5 * ease(0.1, 0.6, look.packed), 0.55 * hollow);
  const sized = (more: number, much = there): Point => size.map((side) => (side + more) * much) as Point;
  if (left > 0) d.wire(at, sized(0), light.tone, left * there, { mix: light.mix });
  if (look.packed > 0) return;
  d.solid(at, sized(0, there * (1 - hollow)), light.tone, light.lit * dim, light.mix);
  if (marked > 0) d.wire(at, sized(0.14 + 0.3 * (1 - marked)), "reviewer", 0.9 * marked);
}

function cells(d: Drawing, id: string, { known, files }: Part, share: readonly number[], look: CodeLook): (path: string) => Point | null {
  const dim = 0.6 + 0.4 * look.awake;
  const repo: Repo = known ?? { name: "", paths: (files ?? []).map(({ path }) => path), more: 0 };
  const raised = raisedOf(repo, files ?? [], share);
  const came = known?.came ?? 9;
  if (known) standing(d, id, repo, share, new Map(raised.map(({ file }) => [file.path, comes(firstOf(file), 0.35)])), { ...look, here: Math.min(look.here ?? 9, came) }, dim);
  if (!known || came < 0.4) {
    // No one says what is in it: one plain block, and over it the files that are named. It goes when someone does.
    const { x, z, wide, deep } = floorOf(share);
    const high = files?.length ? 0.8 * PITCH : 1.5 * PITCH;
    const anew = remade(look.made ?? 0, 0, 1);
    const there = thereOf(0, 0, 0, look) * anew.size * (known ? 1 - ease(0, 0.4, came) : 1);
    const { tone, mix, lit } = lighten(lights({ tone: "ink", mix: 1, lit: 0.34 }, high, look, undefined), HUES[0] as Tone, 0.85 * anew.lit);
    if (there > 0) d.solid([x, GROUND + (high * there) / 2, z], [wide * 0.86, high * there, deep * 0.86], tone, lit * dim, mix);
  }
  for (const one of raised) changed(d, id, one, look, dim);
  return (path) => {
    const up = raised.find(({ file }) => file.path === path);
    if (up) return [up.at[0], up.at[1] + up.size[1] / 2, up.at[2]];
    const { homes, heights, plots } = planOf(repo, share);
    const plot = plots.get(folderOf(path));
    // One that is not among those that are drawn is somewhere in its folder.
    const home = homes.get(path) ?? (plot === undefined ? undefined : { plot, column: 4 });
    if (!home) return null;
    const [x, z] = columnAt(home.plot, home.column);
    return [x, GROUND + (heights[home.plot]?.[home.column] ?? 1) * PITCH, z];
  };
}
