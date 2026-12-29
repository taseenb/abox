// Memory: a rack of cards behind the lanes of what it is about, a section for each bank. A repository has its own bank, and
// a project one more, so no two bays share one. A bank has cards, and free places for more. How many a run was given and how many
// it kept is known, and never what they say. A project's own bank is the taller one, first in the row and apart from its repositories'.
//
//   read    the cards come up out of the bank, what is in them goes to the run's code block by block, and they go down again
//   kept    a card is made over the code, goes over the next free place, comes down in it, and stays: the place is taken
import { between, type Drawing, type Point } from "../draw.ts";
import type { Run, Unit } from "../data.ts";
import { isProject, type Row } from "../status.ts";
import { clamp, ease } from "../math.ts";
import { amid, goes } from "../motion.ts";
import { DOOR, PAD } from "./sizes.ts";

type Memory = NonNullable<Run["memory"]>;
/** A run's use of it, and how much of the run is still there, 0 … 1: what it kept is drawn for as long. */
export interface Use {
  memory: Memory;
  stays: number;
}

const LONG = 2.5;
/** The places of a bank, and how many have a card before a run keeps one. Nobody says how many there are: it is a picture of a bank. */
const PLACES = 7;
const CARDS = 4;
const [THICK, DEEP] = [0.1, 0.52];
/** Where a card stands: on the bank's base. */
const BASE = 0.1;
/** The room is as long as five banks. */
const MOST = 5;

// Seconds. Cards that are read: from one to the next, a card's way up, when it goes down and is in its place, and its blocks: when the first leaves, from one to the next, and their way.
const [NEXT, UP, DOWN, BACK, LEAVES, PACE, TRAVELS] = [0.22, 0.35, 1.2, 1.7, 0.35, 0.1, 0.95];
const BLOCKS = 3;
const LIFT = 0.45;
// Cards that are kept: from one to the next, how long one is made, on its way, and coming down in its place.
const [AFTER, MADE, FLIES, DROPS] = [0.5, 0.5, 1.2, 0.36];
const LANDED = MADE + FLIES + DROPS;
const OVER = 0.8;
/** Where the code gets what was read: on its side to the bank, clear of the agent and its line. */
const SIDE = -PAD / 2 + 0.35;

export const banksOf = (unit: Unit): string[] => (isProject(unit) ? [unit.name, ...unit.repos] : [unit.name]).slice(0, MOST);
export const bankX = (n: number): number => DOOR + 0.6 + LONG / 2 + n * (LONG + 0.3) + (n > 0 ? 0.45 : 0);
const placeX = (bank: number, place: number): number => bankX(bank) + LONG * ((place + 0.5) / PLACES - 0.5);
const highOf = (unit: Unit, bank: number): number => (bank === 0 && isProject(unit) ? 1.15 : 0.72);

/** How many cards a use takes out, or puts in. */
const keeps = ({ kept }: Memory): number => Math.min(kept ?? 0, PLACES - CARDS);
const reads = (memory: Memory): number => (keeps(memory) ? 0 : Math.min(memory.last, CARDS));
/** How far up a card is while it is read, 0 … 1. */
const upOf = (ago: number): number => ease(0, UP, ago) * (1 - ease(DOWN, BACK, ago));
/** How long a use is told where the pointer is. */
const SEEN = 3;

/** The rack, along x at z = 0. `uses`: what the runs before it do with it. */
export function rack(d: Drawing, unit: Unit, uses: readonly Use[]): void {
  banksOf(unit).forEach((bank, n) => {
    const x = bankX(n);
    // The last use of it. No example has two runs that keep in one bank.
    const use = uses.filter(({ memory }) => memory.bank === bank).sort((a, b) => a.memory.ago - b.memory.ago)[0];
    const last = use?.memory;
    const id = d.look.detail === "near" ? `bank-${bank}` : `bank-${unit.name}-${bank}`;
    // The one that the pointer is on is lit, and in it a card that is used still stands out.
    const [base, rest, free] = d.look.asked === id ? [0.55, 0.72, 0.8] : [0.2, 0.28, 0.34];
    d.solid([x, 0.05, 0], [LONG, BASE, 0.62], "ink", base);
    const project = n === 0 && isProject(unit);
    const high = highOf(unit, n);
    for (let place = 0; place < PLACES; place++) {
      const at = (up = 0): Point => [placeX(n, place), BASE + high / 2 + up, 0];
      if (place < CARDS) {
        // The nearest to the free places are the last that came, and are read first.
        const order = CARDS - 1 - place;
        const up = last && order < reads(last) ? upOf(last.ago - order * NEXT) : 0;
        d.solid(at(LIFT * up), [THICK, high, DEEP], "ink", rest + (1 - rest) * up);
        continue;
      }
      const nth = place - CARDS;
      const ago = last && nth < keeps(last) ? last.ago - nth * AFTER : -1;
      const taken = ago >= LANDED ? (use as Use).stays : 0;
      if (taken > 0.02) d.solid([at()[0], BASE + (high * taken) / 2, 0], [THICK, high * taken, DEEP], "ink", rest + (1 - rest) * goes(ago - LANDED, 0.9));
      // A free place is an outline. It lights up for the card that is on its way, and gives way as that comes down in it.
      const open = 1 - ease(MADE + FLIES, LANDED, ago) * (use?.stays ?? 0);
      if (open > 0.02) d.wire(at(), [THICK, high, DEEP], "ink", (free + (1 - free) * ease(0, MADE, ago) * goes(ago - LANDED, 0.9)) * open);
    }
    const [title, note]: [string, Point] = [`Memory of ${project ? "project " : ""}${bank}`, [x, high + 0.1, -0.3]];
    const used = last && last.ago < SEEN ? last.kept || last.last : 0;
    const says: Row[] = [{ text: project ? "for the lead, across its repositories" : "for each agent that works in it" }, ...(used ? [{ text: `${used} ${last?.kept ? "kept" : "recalled"}`, mark: "dot" as const }] : [])];
    if (d.look.detail === "near") d.note(id, note, "back", 18 + n, title, says, { r: 1.2 });
    else d.spot(id, note, 1.2, title, says);
  });
}

/** What is on its way between a bank and a run's code. `x`: the code. `z`: the rack, from the lane. */
export function recall(d: Drawing, unit: Unit, memory: Memory, x: number, z: number): void {
  const bank = banksOf(unit).indexOf(memory.bank);
  if (bank < 0) return;
  const high = highOf(unit, bank);
  /** From one place to another, over what is between them. */
  const over = (from: Point, to: Point, way: number, rise: number): Point => {
    const k = ease(0, 1, way);
    const at = between(from, to, k);
    at[1] += 4 * rise * k * (1 - k);
    return at;
  };
  const cards = reads(memory);
  for (let n = 0; n < cards; n++) for (let block = 0; block < BLOCKS; block++) {
    const way = (memory.ago - n * NEXT - LEAVES - block * PACE) / TRAVELS;
    if (way <= 0 || way >= 1) continue;
    const from: Point = [placeX(bank, CARDS - 1 - n), BASE + LIFT + high * (1 - (block + 0.5) / BLOCKS), z];
    d.cube(over(from, [x + clamp(from[0] - x), 0.7, SIDE], way, 0.5), 0.2 * amid(way, 0.14), "ink", 1);
  }
  // The code has it: the floor round it answers, once.
  const has = cards ? (memory.ago - LEAVES - TRAVELS) / 0.9 : 0;
  const wide = PAD * (0.55 + 0.4 * has);
  if (has > 0 && has < 1) d.wire([x, 0.04, 0], [wide, 0, wide], "ink", 0.7 * amid(has, 0.4));

  for (let n = 0; n < keeps(memory); n++) {
    const ago = memory.ago - n * AFTER;
    if (ago <= 0 || ago >= LANDED) continue;
    const made = ease(0, MADE, ago);
    const place: Point = [placeX(bank, CARDS + n), BASE + high / 2 + OVER, z];
    const [px, py, pz] = over([x, 0.9 + 0.7 * made, 0], place, (ago - MADE) / FLIES, 0.9);
    d.solid([px, py - OVER * ease(0, DROPS, ago - MADE - FLIES), pz], [THICK, high * made, DEEP * made], "ink", 1);
  }
}
