// The eye: a parallel projection, so a cell has one size everywhere, framed on what is looked at. Between two framings it
// turns, moves and comes nearer at once. Pure.
import type { Point } from "./draw.ts";

export type P = [number, number];
export interface Angle {
  azimuth: number;
  elevation: number;
  /** Room round the picture for its captions, in pixels: top, right, bottom, left. */
  pad: readonly [number, number, number, number];
  /** How far names go out from the drawing towards the status, in pixels: to the left of it, and under it. */
  words?: P;
  /** Room at the right for the card of what starts a run, but for the narrowest picture, where a lane is wide enough for a finger first: the names are at the other side of its road. */
  card?: number;
}
const FLAT = Math.PI / 2;
export type ViewName = "world" | "box" | "run";
export const VIEW_AT: readonly ViewName[] = ["world", "box", "run"];
/** From its corner; from above; and for a narrow page, where a box and a run go down the page. */
export const ANGLES = {
  corner: {
    world: { azimuth: 0.62, elevation: 0.62, pad: [30, 120, 48, 120], words: [0, 44] },
    box: { azimuth: 0.62, elevation: 0.62, pad: [44, 30, 30, 150], words: [40, 0] },
    run: { azimuth: 0.52, elevation: 0.6, pad: [44, 24, 40, 24] },
  },
  above: {
    world: { azimuth: 0, elevation: FLAT, pad: [44, 150, 48, 150], words: [0, 44] },
    box: { azimuth: 0, elevation: FLAT, pad: [74, 24, 40, 24], words: [84, 0] },
    run: { azimuth: 0, elevation: FLAT, pad: [74, 24, 44, 24] },
  },
  phone: {
    world: { azimuth: 0, elevation: FLAT, pad: [44, 8, 66, 8], words: [0, 44] },
    box: { azimuth: FLAT, elevation: FLAT, pad: [28, 8, 44, 8], words: [0, 14], card: 109 },
    run: { azimuth: 1.42, elevation: 0.85, pad: [6, 12, 30, 66] },
  },
} as const satisfies Record<string, Record<ViewName, Angle>>;
export type AngleName = keyof typeof ANGLES;

export interface Eye {
  azimuth: number;
  elevation: number;
  /** The point of the world at the middle of the picture, and pixels in a unit of the floor. */
  at: Point;
  zoom: number;
}

const turnOf = ({ azimuth, elevation }: { azimuth: number; elevation: number }): { right(p: Point): number; down(p: Point): number } => {
  const [ca, sa, ce, se] = [Math.cos(azimuth), Math.sin(azimuth), Math.cos(elevation), Math.sin(elevation)];
  return { right: ([x, , z]) => ca * x - sa * z, down: ([x, y, z]) => se * sa * x - ce * y + se * ca * z };
};

/** Whether the picture's bottom left corner is free of what these points hold: a line parts the two. */
function clear(holds: readonly Point[], eye: Eye, width: number, height: number, { w, h }: Room, [aside, below]: P = [0, 0]): boolean {
  const p = projectionOf(eye, width, height);
  const points = holds.map((point) => p.at(...point));
  for (let n = 0; n <= 18; n++) {
    const [across, up] = [Math.cos((n * Math.PI) / 36), Math.sin((n * Math.PI) / 36)];
    const edge = (width - w) * across - h * up;
    if (points.every(([x, y]) => (width - x + aside) * across - (height - y - below) * up < edge)) return true;
  }
  return false;
}
/** Room at the bottom left corner that must stay free, in pixels: the figure's status is there. */
export interface Room {
  w: number;
  h: number;
}
/** The eye that holds all these points in a picture of this size, and leaves the status its corner. */
export function eyeOn(holds: readonly Point[], angle: Angle, width: number, height: number, room?: Room): Eye {
  const eye = held(holds, angle, width, height);
  if (!room || clear(holds, eye, width, height, room, angle.words)) return eye;
  // Beside the status, or over it: where the drawing is larger.
  const [aside, below] = angle.words ?? [0, 0];
  return [held(holds, angle, width, height, [0, room.w + aside]), held(holds, angle, width, height, [room.h + below, 0])].reduce((a, b) => (b.zoom > a.zoom ? b : a));
}
function held(holds: readonly Point[], angle: Angle, width: number, height: number, [least, beside]: P = [0, 0]): Eye {
  const { right, down } = turnOf(angle);
  const [xs, ys] = [holds.map(right), holds.map(down)];
  const [left, far, end, near] = [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)];
  // A small picture has less to give to its captions.
  const pads = angle.pad.map((side) => Math.min(side, width * 0.19)) as [number, number, number, number];
  const [top, after, bottom, before] = [pads[0], Math.max(pads[1], width < 340 ? 0 : (angle.card ?? 0)), Math.max(pads[2], least), Math.max(pads[3], beside)];
  const zoom = Math.max(Math.min((width - before - after) / (end - left), (height - top - bottom) / (near - far)), 0.5);
  // The middle of the picture, on the floor.
  const rx = (left + end) / 2 + (after - before) / 2 / zoom;
  const dy = (far + near) / 2 + (bottom - top) / 2 / zoom;
  const [ca, sa, se] = [Math.cos(angle.azimuth), Math.sin(angle.azimuth), Math.sin(angle.elevation)];
  const v = dy / se;
  return { azimuth: angle.azimuth, elevation: angle.elevation, at: [ca * rx + sa * v, 0, ca * v - sa * rx], zoom };
}

/** An eye between two: it comes nearer by the same share each moment. */
export function eyeBetween(a: Eye, b: Eye, k: number): Eye {
  const mix = (x: number, y: number): number => x + (y - x) * k;
  const zoom = Math.exp(mix(Math.log(a.zoom), Math.log(b.zoom)));
  // What it moves over is measured where the zoom is, so the thing it goes to does not leave the picture.
  const share = Math.abs(a.zoom - b.zoom) < 1e-3 ? k : (1 / a.zoom - 1 / zoom) / (1 / a.zoom - 1 / b.zoom);
  return { azimuth: mix(a.azimuth, b.azimuth), elevation: mix(a.elevation, b.elevation), at: [0, 1, 2].map((n) => (a.at[n] as number) + ((b.at[n] as number) - (a.at[n] as number)) * share) as Point, zoom };
}

export interface Projection {
  width: number;
  height: number;
  zoom: number;
  at(x: number, y: number, z: number): P;
  sees: { x: boolean; z: boolean };
}
export function projectionOf(eye: Eye, width: number, height: number): Projection {
  const { right, down } = turnOf(eye);
  const [ox, oy] = [width / 2 - eye.zoom * right(eye.at), height / 2 - eye.zoom * down(eye.at)];
  const [ca, sa, ce] = [Math.cos(eye.azimuth), Math.sin(eye.azimuth), Math.cos(eye.elevation)];
  return { width, height, zoom: eye.zoom, at: (x, y, z) => [ox + eye.zoom * right([x, y, z]), oy + eye.zoom * down([x, y, z])], sees: { x: ce > 0.12 && sa > 0.05, z: ce > 0.12 && ca > 0.05 } };
}

/** The projection of a thing that stands at a place, seen from the corner, and never so small that it is a dot. */
export function standingAt([x, y, z]: Point, p: Projection): Projection {
  const [ox, oy] = p.at(x, y, z);
  const own = projectionOf({ ...ANGLES.corner.world, at: [0, 0, 0], zoom: Math.max(p.zoom, 9) }, 0, 0);
  return { ...own, width: p.width, height: p.height, at: (a, b, c) => { const [u, v] = own.at(a, b, c); return [ox + u, oy + v]; } };
}
