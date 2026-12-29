// Which solid is painted first. Solids of very different sizes stand beside each other here (a block for a folder, a cell
// over it), and the distance of their middles no longer tells. For two boxes that do not cut each other a plane between
// them does: the one on the eye's side is painted after. Pure.
import type { Solid } from "./draw.ts";
import type { Projection } from "./camera.ts";

const E = 1e-4;
/** 1: `a` is in front; -1: `b` is; 0: neither can hide the other. */
export function inFront(a: Solid, b: Solid): number {
  let [front, behind] = [false, false];
  for (const [ca, sa, cb, sb] of [[a.x, a.sx, b.x, b.sx], [a.y, a.sy, b.y, b.sy], [a.z, a.sz, b.z, b.sz]] as const) {
    if (ca - sa / 2 >= cb + sb / 2 - E) front = true;
    else if (cb - sb / 2 >= ca + sa / 2 - E) behind = true;
  }
  return front === behind ? 0 : front ? 1 : -1;
}

export function ordered(solids: readonly Solid[], p: Projection): Solid[] {
  // Only solids whose pictures meet are compared: a sweep from left to right finds them.
  const flat = solids.map((s) => {
    let [x0, x1, y0, y1] = [Infinity, -Infinity, Infinity, -Infinity];
    for (const i of [-0.5, 0.5]) for (const j of [-0.5, 0.5]) for (const k of [-0.5, 0.5]) {
      const [x, y] = p.at(s.x + i * s.sx, s.y + j * s.sy, s.z + k * s.sz);
      [x0, x1, y0, y1] = [Math.min(x0, x), Math.max(x1, x), Math.min(y0, y), Math.max(y1, y)];
    }
    return { s, x0, x1, y0, y1, after: [] as number[], waits: 0 };
  });
  flat.sort((a, b) => a.x0 - b.x0);
  for (let i = 0; i < flat.length; i++) {
    const a = flat[i]!;
    for (let j = i + 1; j < flat.length; j++) {
      const b = flat[j]!;
      if (b.x0 >= a.x1) break;
      if (b.y0 >= a.y1 || a.y0 >= b.y1) continue;
      const which = inFront(a.s, b.s);
      if (which > 0) {
        b.after.push(i);
        a.waits++;
      } else if (which < 0) {
        a.after.push(j);
        b.waits++;
      }
    }
  }
  const out: Solid[] = [];
  const done = new Set<number>();
  const ready = flat.map((_one, n) => n).filter((n) => flat[n]!.waits === 0);
  while (out.length < flat.length) {
    let n = ready.pop();
    // Three solids can each be before the next one: the first left breaks the ring.
    if (n === undefined) n = flat.findIndex((_one, m) => !done.has(m));
    if (done.has(n)) continue;
    done.add(n);
    const one = flat[n]!;
    out.push(one.s);
    for (const m of one.after) if (--flat[m]!.waits === 0 && !done.has(m)) ready.push(m);
  }
  return out;
}
