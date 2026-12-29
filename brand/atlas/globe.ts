// A service outside, and a host that is not GitHub: a globe that turns slowly. It is a ball, so it looks the same from every side, and its
// axis leans on the picture as a desk globe's does. Only the lines on the near half are drawn. Pure.

import type { P } from "./camera.ts";

/** To the right, down, and to the reader. */
type V = readonly number[];
/** One turn takes 24 seconds. */
const SPEED = Math.PI / 12;
/** The axis, and two directions across it: each is 1 long, and square to the others. */
export const AXES: readonly [V, V, V] = [[0.322, -0.855, 0.408], [0.936, 0.352, 0], [-0.144, 0.382, 0.913]];
const [POLE, EAST, NEAR] = AXES;
/** So much of one direction and so much of another. */
const mixed = (a: V, k: number, b: V, m: number): V => a.map((v, i) => v * k + (b[i] as number) * m);

/** The near part of a circle on the ball: round the axis at a height, by two arms. */
function nearOf(up: number, u: V, v: V): P[] {
  const [high, a, b] = [POLE[2], u[2], v[2]] as [number, number, number];
  const [middle, half] = [Math.atan2(b, a), Math.acos((-up * high) / Math.hypot(a, b))];
  return Array.from({ length: 17 }, (_none, n) => {
    const t = middle + half * (n / 8 - 1);
    return mixed(POLE, up, mixed(u, Math.cos(t), v, Math.sin(t)), 1).slice(0, 2) as P;
  });
}

/** The lines on a ball of radius 1 at a moment: three parallels, and three whole meridians that turn. */
export const globeLines = (seconds: number): P[][] => [-1, 0, 1].flatMap((n) => {
  const [turn, r] = [seconds * SPEED + (n * Math.PI) / 3, 1 - 0.17 * n * n];
  return [nearOf(0.56 * n, mixed(EAST, r, EAST, 0), mixed(NEAR, r, NEAR, 0)), nearOf(0, POLE, mixed(EAST, Math.cos(turn), NEAR, Math.sin(turn)))];
});
