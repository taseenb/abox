// A figure: what a page shows of the boxes, and one moment of it as a picture. The player and every still use the same
// eye, so a still is the player's first frame. Pure.
import { type Angle, type AngleName, ANGLES, eyeOn, type Projection, projectionOf, VIEW_AT } from "./camera.ts";
import type { World } from "./data.ts";
import type { Drawing, Labels } from "./draw.ts";
import { type Focus, holdsOf, roomOf, sceneOf } from "./scene.ts";

export interface Figure {
  world(clock: number): World;
  /** The clock at the first frame, and what a figure that does not move shows. */
  still: number;
  /** What moves by itself begins this many seconds on, in a still too. Left out: at 0. */
  beat?: number;
  /** Left out: all the boxes. */
  focus?: Focus;
  /** Left out: from its corner. A figure that is narrow and high is always seen as on a phone. */
  angle?: AngleName | undefined;
  /** Whether a state has its colour; left out, it has. */
  states?: boolean;
  /** The status, in its corner; false hides it, and the drawing has its room. */
  status?: boolean;
  /** Left out: the few a view needs. The rest answer the pointer, or a tap. */
  labels?: Labels;
  /** Seconds of the clock in a second; 0 holds it. */
  speed?: number;
}

export const EVERY: Focus = { box: null, run: null };
/** Under this width a figure has the short captions, and where it is higher than wide, the phone's eye. */
export const NARROW = 520;
/** How near a focus is: 0 for the boxes, 1 for a box, 2 for a run. */
export const nearOf = (focus: Focus): number => (focus.run || focus.part ? 2 : focus.box ? 1 : 0);
export const angleOf = (angle: AngleName | undefined, focus: Focus, width: number, height: number): Angle =>
  ANGLES[width < NARROW && height > width ? "phone" : angle ?? "corner"][VIEW_AT[nearOf(focus)] ?? "world"];

/** A figure at a moment and a size. */
export function pictureOf({ world, still, focus = EVERY, angle, states = true, status = true, labels = "few", beat = 0 }: Figure, width: number, height: number, clock = still): { scene: Drawing; projection: Projection } {
  const now = world(clock);
  const eye = eyeOn(holdsOf(now, focus), angleOf(angle, focus, width, height), width, height, labels === "none" || !status ? undefined : roomOf(focus));
  const scene = sceneOf(now, focus, nearOf(focus), { states, status, labels, brief: width < NARROW, beat, zoom: eye.zoom });
  return { scene, projection: projectionOf(eye, width, height) };
}
