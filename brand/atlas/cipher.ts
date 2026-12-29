// A string in a slot: how the secrets proxy swaps a secret, drawn. A long string goes through it. On its way some of
// its letters slide up or down, as on a reel, and another one stands in their place; the others stay. Backwards, it is the
// same string again. The letters are of no secret: they come from their place in the string and a seed, and nothing else is
// asked for. It has no memory and no clock, so any moment can be drawn alone, and one string costs a few dozen letters. Pure.
import { clamp, ease } from "./math.ts";

export interface Cipher {
  /** Which string it is. */
  seed: number;
  /** How many letters the slot has room for. */
  room: number;
  /** 0 … 1: how much of the slot is open, from its middle on. */
  open: number;
  /** How many letters went by. */
  gone: number;
  /** 0 … 1: how much of the string has its other letters. */
  swapped: number;
}
export interface Letter {
  text: string;
  /** Its middle: in letters from the slot's middle, and in lines from its line. */
  x: number;
  y: number;
  /** 0 … 1: one that was put in is lit. */
  lit: number;
}

const LETTERS = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";
/** A letter is as wide as this share of its size, and the slot as high as so many. */
export const WIDE = 0.6;
export const HIGH = 1.7;
/** So many of the letters are swapped, and each turn takes this share of all the time. */
const [MANY, TAKES] = [0.62, 0.34];
/** From one line of a reel to the next: more than the slot has, so one letter leaves as the other comes. */
export const LINE = 1.5;

/** A number in [0, 1) for a letter of a string: the same each time. */
function chance(seed: number, at: number, of: number): number {
  let a = Math.imul(seed ^ Math.imul(at + 0x4f1b, 0x9e3779b1), 0x85ebca6b) ^ Math.imul(of + 1, 0xc2b2ae35);
  a = Math.imul(a ^ (a >>> 15), 0x2c1b3c6d);
  a = Math.imul(a ^ (a >>> 12), 0x297a2d39);
  return ((a ^ (a >>> 15)) >>> 0) / 4294967296;
}

/** The letters that are in the slot now, those at its edges fainter. A letter that slides is there twice: it, and the one that comes. */
export function lettersOf({ seed, room, open, gone, swapped }: Cipher): Letter[] {
  const letters: Letter[] = [];
  const half = (room * open) / 2;
  for (let at = Math.floor(-half - gone); at <= half - gone; at++) {
    const x = at + 0.5 + gone;
    if (Math.abs(x) >= half + 0.5) continue;
    // One turn or two, up or down.
    const turns = chance(seed, at, 0) < MANY ? (chance(seed, at, 1) < 0.3 ? 2 : 1) : 0;
    const from = chance(seed, at, 2) * (1 - TAKES);
    const turned = turns * ease(from, from + TAKES, swapped);
    const [line, part, way] = [Math.floor(turned), turned % 1, chance(seed, at, 3) < 0.5 ? -1 : 1];
    const edge = clamp((room / 2 - Math.abs(x)) / 2 + 0.25);
    for (const n of part > 0 ? [0, 1] : [0]) {
      const text = LETTERS.charAt(Math.floor(chance(seed, at, 4 + line + n) * LETTERS.length));
      letters.push({ text, x, y: (part - n) * LINE * way, lit: edge * (0.42 + 0.58 * clamp(turned)) });
    }
  }
  return letters;
}

/** Which string a thing has: a number from its name. */
export const seedOf = (name: string): number => [...name].reduce((all, letter) => (Math.imul(all, 31) + letter.charCodeAt(0)) | 0, 7);
