// rng.ts: the seed rule of brand/gen. A line draws its chance from here and from nothing else, so one seed gives the same
// bytes on every computer: integer hashes, a mulberry32 stream, and every returned coordinate rounded to 0.01 (r2).
import { mulberry32 } from "../atlas/math.ts";

/** A seed: a fixed string, or the number seedOf made of one. */
export type Seed = string | number;

/** FNV-1a over the UTF-8 bytes of text, 32 bits, unsigned. */
export function seedOf(text: string): number {
  let h = 0x811c9dc5;
  for (const byte of new TextEncoder().encode(text)) {
    h ^= byte;
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

/** A number seed as it is (unsigned 32 bits), a string through seedOf. */
export function toSeed(seed: Seed): number {
  return typeof seed === "number" ? seed >>> 0 : seedOf(seed);
}

/** The stream of a seed: the next number in [0, 1). */
export const rng = (seed: Seed): (() => number) => mulberry32(toSeed(seed));

/** Rounds to 0.01, so the last bit of sin, cos or exp never reaches the output; never -0. */
export function r2(v: number): number {
  const r = Math.round(v * 100) / 100;
  return r === 0 ? 0 : r;
}

/** A point as the path data writes it: "x y", each rounded. */
export function pt(x: number, y: number): string {
  return `${r2(x)} ${r2(y)}`;
}
