// The small functions the drawings use. Pure.

export type Span = readonly [number, number];

export const clamp = (v: number): number => Math.min(Math.max(v, 0), 1);

/** 0 before `a`, 1 after `b`, and a smooth step between them. */
export const ease = (a: number, b: number, x: number): number => {
  const t = clamp((x - a) / (b - a));
  return t * t * (3 - 2 * t);
};

/** 0 … 1 through a span, or -1 outside it. */
export const through = (span: Span, t: number): number => (t >= span[0] && t < span[1] ? (t - span[0]) / (span[1] - span[0]) : -1);

export const within = (span: Span | null, t: number): span is Span => span !== null && t >= span[0] && t < span[1];

/** 1 at a moment, and falling after it: what has just happened, `takes` seconds long. */
export const since = (at: number, t: number, takes: number): number => (at >= 0 && t >= at ? Math.exp(-(t - at) / takes) : 0);

/** An item of a list the caller knows is there. */
export function item<T>(list: ArrayLike<T>, index: number): T {
  return list[index] as T;
}

/** A stream of numbers in [0, 1), the same for the same seed. Seeds that are near each other give streams that are not. */
export const seeded = (seed: number): (() => number) => mulberry32((seed * 2654435761 + 0x9e3779b9) >>> 0);

/** mulberry32: the next number of the stream in [0, 1), from 32 bits. */
export function mulberry32(start: number): () => number {
  let a = start;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = Math.imul(a ^ (a >>> 15), a | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
