// What belongs together: a border on the floor round a project's memory and lanes, and in it a lighter one round the lanes of
// each of its repositories. A repository of its own has the strong one. The border says whose it is when the pointer is on
// it, and lights up. The names are outside the computer, on the side the runs come in by, each on the line of what it
// names: a repository's on the middle of its lane and turned as that is, and a project's behind those of its repositories and across them,
// on a bracket that holds them together. Pure.
import type { Box, Unit } from "../data.ts";
import { unitsOf } from "../data.ts";
import type { Drawing, Name, Point } from "../draw.ts";
import { isProject, type Row } from "../status.ts";
import { HULL } from "./sizes.ts";

/** From the computer to the end of a repository's name. */
export const OUT = 0.9;
/** How far to each side of the middle of a lane the bracket of its project goes. */
export const HOLDS = 1;

export const projectId = (name: string): string => `project-${name}`;
export const repoId = (unit: string, repo: string): string => `repo-${unit}-${repo}`;

/** What a box works on, in the order of its lanes and of their names: the projects, then the repositories of their own. */
export const orderOf = (box: Box): Unit[] => unitsOf(box).sort((a, b) => Number(isProject(b)) - Number(isProject(a)) || a.name.localeCompare(b.name));
export interface Group {
  id: string;
  /** How much of it is there: a lane opens and closes. Left out: all. */
  shown?: number;
  /** No name beside the computer: another border says it already. */
  silent?: boolean;
  title: string;
  rows: Row[];
  /** Its name, and the short one (`Name.short`). */
  name: string;
  short: string;
  /** The outer border, or one in another. */
  outer: boolean;
  /** What a press on it opens. */
  opens?: string | undefined;
  /** The pages of what it is named after (`Name.links`). */
  links?: Name["links"];
  x: readonly [number, number];
  z: readonly [number, number];
  /** The line its name is on. */
  on: number;
  /** It is a project's: its name is on a bracket instead, over these lines, and past this many letters: of its repositories' longest name, whole and short. */
  holds?: { z: readonly [number, number]; letters: readonly [number, number] };
  /** Its name's own way to it, where that is not beside the computer. */
  by?: Point[];
}
export function group(d: Drawing, one: Group): void {
  d.at([0, 0, 0], () => drawn(d, one), one.shown);
}
function drawn(d: Drawing, { id, silent, title, rows, name, short, outer, x: [x0, x1], z: [z0, z1], on: line, by: own, holds, opens, links = {} }: Group): void {
  const on = d.look.asked === id;
  d.wire([(x0 + x1) / 2, 0.01, (z0 + z1) / 2], [x1 - x0, 0, z1 - z0], "ink", on ? 1 : outer ? 0.5 : 0.34, { fill: on ? 0.1 : outer ? 0.03 : 0.02, bold: on || outer });
  d.area(id, [[x0, 0, z0], [x1, 0, z0], [x1, 0, z1], [x0, 0, z1]], title, rows, opens);
  if (silent) return;
  const by: Point[] = own ?? (holds ? [[HULL.x0, 0, holds.z[0]], [HULL.x0, 0, holds.z[1]], [x0, 0, line]] : [[HULL.x0 - OUT, 0, line], [x0, 0, line]]);
  d.name({ id, title: name, short, by, links, ...(holds ? { past: holds.letters } : {}) });
}
