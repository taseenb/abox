// wave.ts: a signal line, the one drawing of data. Decorative: y(x) = A E(x) sum_{k=1..3} (1 / k)
// sin(2 pi (k f x / W + phi_k)), E(x) = sin^2(pi x / W) so both ends sit on the baseline, 64 samples. With data: each
// value a step (H and V runs) of y = H - H (v - min) / (max - min), so the line has whole steps only.
import { pt, r2, rng, type Seed } from "./rng.ts";

export interface WaveOptions {
  width: number;
  height: number;
  /** 1 to 4 periods over the width. */
  f?: number;
  /** The amplitude (px); the most that stays inside the height by default. */
  amp?: number;
  seed?: Seed;
  /** Data in place of the decoration. */
  values?: readonly number[];
}

export interface Wave {
  d: string;
  last: [number, number];
}

const SAMPLES = 64;
/** The sum of 1 / k for k = 1..3: the most the three harmonics reach. */
const PEAK = 1 + 1 / 2 + 1 / 3;

export function wave(o: WaveOptions): Wave {
  const { width: W, height: H } = o;
  if (o.values) return steps(o.values, W, H);
  const f = Math.min(4, Math.max(1, o.f ?? 2));
  const A = Math.min(o.amp ?? H / 2, H / 2) / PEAK;
  const next = rng(o.seed ?? "wave");
  const phi = [next(), next(), next()];
  let d = "";
  let last: [number, number] = [0, 0];
  for (let n = 0; n < SAMPLES; n++) {
    const x = (W * n) / (SAMPLES - 1);
    const e = Math.sin((Math.PI * x) / W) ** 2;
    let s = 0;
    for (let k = 1; k <= 3; k++) s += Math.sin(2 * Math.PI * ((k * f * x) / W + phi[k - 1]!)) / k;
    const y = H / 2 - A * e * s;
    d += `${n === 0 ? "M" : n === 1 ? "L" : " "}${pt(x, y)}`;
    last = [r2(x), r2(y)];
  }
  return { d, last };
}

function steps(values: readonly number[], W: number, H: number): Wave {
  if (values.length === 0) return { d: "", last: [0, r2(H)] };
  const min = Math.min(...values);
  const max = Math.max(...values);
  const y = (v: number) => (max === min ? H / 2 : H - (H * (v - min)) / (max - min));
  const step = W / values.length;
  let d = `M${pt(0, y(values[0]!))}`;
  for (let n = 1; n < values.length; n++) d += `H${r2(n * step)}V${r2(y(values[n]!))}`;
  d += `H${r2(W)}`;
  return { d, last: [r2(W), r2(y(values[values.length - 1]!))] };
}
