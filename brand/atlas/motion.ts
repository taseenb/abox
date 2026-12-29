// How things come, go and light up. A drawing has no memory: it knows how many seconds ago a thing happened, and these turn
// that into how much of the thing is there. Every part moves by them, so nothing jumps and all move alike. Pure.
import { clamp, ease, since } from "./math.ts";
import type { Tone } from "./draw.ts";

/** Seconds ago, for what nobody dates: it is as it stays. */
export const LONG_AGO = 99;

/** How much is there of what came `ago`, and of what went `ago`. */
export const comes = (ago = LONG_AGO, takes = 0.45): number => ease(0, takes, ago);
export const goes = (ago = LONG_AGO, takes = 0.45): number => 1 - ease(0, takes, ago);
/** How long a lane takes to open for a run, or to close behind it. */
export const LANES = 0.9;
/** How far a thing on a spring is, 0 … 1: it starts softly, goes a little too far, and is still after about a second. */
export const springs = (ago: number): number => (ago <= 0 ? 0 : 1 - Math.exp(-5 * ago) * (Math.cos(8 * ago) + 0.625 * Math.sin(8 * ago)));
/** How long an agent's line is on its way from one file to the next. What it does there begins as it lands. */
export const LANDS = 0.42;
/** What has just happened: up at once, but not in one frame, and slowly down. */
export const flash = (ago = LONG_AGO, takes = 1.2): number => ease(0, 0.12, ago) * since(0, Math.max(ago - 0.12, 0), takes);
/** What is there from one share of a movement to another, and soft at both: `k` is the movement's share. */
export const amid = (k: number, soft = 0.12): number => ease(0, soft, k) * (1 - ease(1 - soft, 1, k));
/** The share of the `n`th of `of` things that do one movement one after another, each in `part` of it. */
export const inTurn = (k: number, n: number, of: number, part = 0.55): number => {
  const from = of > 1 ? ((1 - part) * n) / (of - 1) : 0;
  return ease(from, from + part, k);
};
/** Things that go through one door follow each other: the next starts after this share of the one before. How long they take together, in times of one, and the share of the `n`th of `of`. */
export const NEXT = 0.55;
export const followsFor = (of: number): number => 1 + NEXT * Math.max(of - 1, 0);
export const follows = (k: number, n: number, of: number): number => clamp(k * followsFor(of) - NEXT * n);
/** The larger of two, without a corner where one overtakes the other: what is pushed starts softly. It is never less than either. */
export const softMax = (a: number, b: number, soft: number): number => Math.max(a, b) + Math.max(soft - Math.abs(a - b), 0) ** 2 / (4 * soft);
/** How near a plane is to what it passes, 0 … 1: what a scan lights. */
export const passes = (at: number, plane: number, reach = 0.3): number => Math.exp(-(((at - plane) / reach) ** 2));

/** When a prompt is typed, sent, and with the code, and for how long the code is made; then it is told, and the reply streams. */
const [TYPES, SENDS, ASKS, WORKS] = [0.4, 1.5, 3.2, 3.7];
const [BUILDS, TELLS, STREAMS, RESTS] = [3.6, 0.45, 2.5, 0.5];
/** Between the two, where a command of the session asks a service: how long the request is on its way, out and back. */
const CALLS = 5;
/** The small blocks of a reply: how many, how far apart in time, and how long each is on its way. */
const [PIECES, PACE, TRAVELS] = [15, 0.1, 1.1];
/**
 * A conversation: a prompt, the harness at the code, a reply, and the next prompt. Nobody says what goes on in a session, so this
 * is the same for all, over and over, and starts at another moment for the `n`th. The shares are 0 … 1.
 */
export interface Turn {
  /** The last exchange leaves the screens; then the prompt is typed. */
  cleared: number;
  typed: number;
  /** The prompt is on its way to the harness, what it asks is on its way to the code, and what that gives is on its way back. */
  sent: number;
  asks: number;
  tells: number;
  works: number;
  /** A request to a service: 0 … 1, out to it by a half, and back. */
  calls: number;
  /** 0 … 1: how much goes through the harness now, a prompt or its reply; and how far that has turned it, in quarter turns. A whole number of them in a turn, so it ends as it began. */
  through: number;
  turned: number;
  /** The code is made anew; and there is a faint wave over it while the reply comes. */
  made: number;
  wave: number;
  /** The reply's blocks that are on their way: how far each is. And how much of the reply the screens have. */
  stream: number[];
  replied: number;
}
export function turnOf(beat: number, n = 0, asks = false): Turn {
  const built = WORKS + BUILDS;
  const done = built + (asks ? CALLS : 0);
  const whole = done + TELLS + STREAMS + RESTS;
  const t = (((beat + n * 0.37 * whole) % whole) + whole) % whole;
  const since = t - done - TELLS;
  // The reply's last block has left the harness.
  const last = done + TELLS + (PIECES - 1) * PACE;
  return {
    through: Math.max(ease(ASKS - 0.3, ASKS, t) * (1 - ease(ASKS + 0.3, ASKS + 0.8, t)), ease(done + TELLS - 0.35, done + TELLS, t) * (1 - ease(last, last + 0.5, t))),
    turned: 2 * ease(ASKS - 0.3, ASKS + 0.8, t) + 4 * ease(done + TELLS - 0.35, last + 0.5, t),
    cleared: ease(0, TYPES, t), typed: clamp((t - TYPES) / (SENDS - 0.15 - TYPES)), sent: ease(SENDS, ASKS, t), asks: ease(ASKS, WORKS, t), tells: ease(done, done + TELLS, t),
    works: ease(ASKS - 0.2, ASKS + 0.2, t) * (1 - ease(STREAMS - TRAVELS - 0.3, STREAMS - TRAVELS + 0.2, since)), made: clamp((t - WORKS) / BUILDS), calls: asks ? clamp((t - built) / CALLS) : 0, wave: clamp((t - done) / (TELLS + STREAMS)),
    stream: Array.from({ length: PIECES }, (_none, piece) => (since - piece * PACE) / TRAVELS).filter((k) => k > 0 && k < 1), replied: clamp((since - TRAVELS * 0.7) / (PIECES * PACE)),
  };
}

/** Where nobody knows whether anything is said: all of a turn is over, and nothing is on its way. */
export const AT_REST: Turn = turnOf(-0.001);

/**
 * Things that are taken down one by one and built again one by one: how large the `n`th of `of` is, and how lit, at `k`, 0 … 1.
 * The last that is built is the first to go. It lights up before it shrinks, and is a little too large as it comes.
 */
export function remade(k: number, n: number, of: number): { size: number; lit: number } {
  if (k <= 0 || k >= 1) return { size: 1, lit: 0 };
  const share = of > 1 ? n / (of - 1) : 0;
  const [goes, comes] = [0.3 * (1 - share), 0.5 + 0.28 * share];
  if (k < 0.47) return { size: 1 - ease(goes + 0.05, goes + 0.15, k), lit: ease(goes, goes + 0.06, k) };
  const up = clamp((k - comes) / 0.1);
  return { size: ease(0, 0.75, up) * (1 + 0.16 * Math.sin(Math.PI * clamp((up - 0.4) / 0.6))), lit: 1 - ease(comes + 0.06, comes + 0.22, k) };
}

/** The light on a solid: what lights it adds up, and it takes the colour of what gives it the most. */
export interface Light {
  tone: Tone;
  mix: number;
  lit: number;
}
export function lighten(light: Light, tone: Tone, much: number, mix = 1): Light {
  const k = clamp(much);
  const share = tone === "ink" ? 0 : k * mix;
  const own = light.tone === "ink" ? 0 : light.mix;
  const lit = light.lit + (1 - light.lit) * k;
  return share > own ? { tone, mix: share, lit } : { ...light, lit };
}
