// What the pointer is on. The sign of a thing is the thing; then a border, on its line; then the smallest thing under it;
// and on an empty floor, whose floor it is: a run's lane, or else the smallest group it is in. Pure.
import { signAt, signOf } from "./plates.ts";
import type { P, Projection } from "./camera.ts";
import { clamp } from "./math.ts";
import { between, type Drawing, type Point, type Spot } from "./draw.ts";

/** How near a border's line the pointer must be, in pixels. */
const NEAR = 6;

/** The nearest place on a border: how far it is on the picture, and where it is in the world. */
function edgeOf(area: readonly Point[], p: Projection, [mx, my]: P): { far: number; at: Point; inside: boolean; size: number } {
  const corners = area.map((point) => p.at(...point));
  let [far, at, inside, size]: [number, Point, boolean, number] = [Infinity, area[0] as Point, false, 0];
  corners.forEach(([ax, ay], n) => {
    const next = (n + 1) % corners.length;
    const [bx, by] = corners[next] as P;
    const k = clamp(((mx - ax) * (bx - ax) + (my - ay) * (by - ay)) / ((bx - ax) ** 2 + (by - ay) ** 2 || 1));
    const off = Math.hypot(mx - ax - k * (bx - ax), my - ay - k * (by - ay));
    // The projection is parallel, so a share of the line on the picture is the same share of it in the world.
    if (off < far) [far, at] = [off, between(area[n] as Point, area[next] as Point, k)];
    if (ay > my !== by > my && mx < ((bx - ax) * (my - ay)) / (by - ay) + ax) inside = !inside;
    size += (ax * by - bx * ay) / 2;
  });
  return { far, at, inside, size: Math.abs(size) };
}

/** The thing at a place of the picture, tied for its caption to where a border was met. `least`: how large a thing is for the pointer at the least, in pixels; a finger needs more. */
export function hitOf(scene: Drawing, p: Projection, at: P, least = 9): Spot | null {
  const [mx, my] = at;
  let best: { spot: Spot; score: number } | null = null;
  let floor: { spot: Spot; size: number } | null = null;
  for (const spot of scene.spots) {
    if (spot.area) {
      const edge = edgeOf(spot.area, p, at);
      const tied = { ...spot, tie: edge.at };
      if (edge.far <= NEAR && (!best || edge.far < best.score)) best = { spot: tied, score: edge.far };
      if (edge.inside && (!floor || edge.size < floor.size)) floor = { spot: tied, size: edge.size };
      continue;
    }
    if (spot.ground) {
      const { inside, size } = edgeOf(spot.ground, p, at);
      if (inside && (!floor || size < floor.size)) floor = { spot, size };
    }
    const sign = signOf(scene, spot.tie ?? spot.at);
    const square = sign ? signAt(sign, p) : null;
    if (square && Math.max(Math.abs(mx - square.middle[0]), Math.abs(my - square.middle[1])) <= square.side / 2 + 2) return spot;
    const [x, y] = p.at(...spot.at);
    const [far, r] = [Math.hypot(mx - x, my - y), Math.max(spot.r * p.zoom, least)];
    const score = r + far * 0.5;
    if (far <= r && (!best || score < best.score)) best = { spot, score };
  }
  return best?.spot ?? floor?.spot ?? null;
}
