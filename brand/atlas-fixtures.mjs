// atlas-fixtures.mjs: what the tests of brand/atlas share: a world seen, the palettes and the names of the stories.
import { readFileSync } from "node:fs";
import { join } from "node:path";

import {
  ANGLES, boxOf, eyeOn, holdsOf, paletteOfTokens, projectionOf, sceneOf, STORIES, VIEW_AT,
} from "./atlas/index.ts";
import { roomOf } from "./atlas/scene.ts";
import { sizeAt, skewOf } from "./atlas/plates.ts";
import { BRAND } from "./build.mjs";

export const read = (...p) => readFileSync(join(...p), "utf8");
export const { look } = JSON.parse(read(BRAND, "tokens.json"));
export const PALETTES = { dark: paletteOfTokens(look, "dark"), light: paletteOfTokens(look, "light") };
export const LOOK = { states: false, labels: "few", brief: false, beat: 1 };
export const alone = (run, more = {}) => ({ client: "your laptop", host: "GitHub", boxes: [boxOf(run, more)] });
export const NAMES = Object.keys(STORIES);
/** A world seen: `near` 0, 1 or 2. */
export const seen = (world, focus, near, { angle = "corner", w = 1000, h = 620, ...look } = {}) => {
  const eye = eyeOn(holdsOf(world, focus), ANGLES[angle][VIEW_AT[near]], w, h, look.labels === "none" ? undefined : roomOf(focus));
  return { scene: sceneOf(world, focus, near, { ...LOOK, brief: w < 520, zoom: eye.zoom, ...look }), p: projectionOf(eye, w, h) };
};
export const ofRun = (run, more = {}, view = {}) => seen(alone(run, more), { box: "abox-01", run: run.id }, 2, view);
export const VIEWS = [[{ box: null, run: null }, 0], [{ box: "office-pc", run: null }, 1]];
/** How far a change is past the scan, on its way. */
export const beyond = ({ way, share }) => (share - way.at[2]) * way.long;
/** Whether two icons on one road, this far apart, lie over each other in a picture. */
export const overlap = (p, a, b) => {
  const [[ax, ay], [bx, by]] = skewOf(p, (sizeAt(a.size, p.zoom) + sizeAt(b.size, p.zoom)) / 2);
  const [[x0, y0], [x1, y1]] = [p.at(...a.at), p.at(...b.at)];
  const [x, y, whole] = [x1 - x0, y1 - y0, ax * by - ay * bx];
  return Math.max(Math.abs((x * by - y * bx) / whole), Math.abs((ax * y - ay * x) / whole)) < 1;
};
/** All that a figure can say: its status, its captions, and what answers the pointer. */
export const wordsIn = ({ scene }) => [...(scene.panel ? [scene.panel] : []), ...scene.notes, ...scene.spots].flatMap(({ title, rows }) => [title, ...rows.map((row) => row.text)]);
export const LIVE = { run_id: "a", thread: "acme/web#12", repo: "acme/web", phase: "building", change: null, started_at: "2026-12-25T10:00:00Z", cost_usd: 0.1, step: null, review_rounds: null, waiting: null, agents: [] };
export const NOW = Date.parse("2026-12-25T10:01:00Z");
// A finished run with the times of a real one (5 min 36 s), and names of the examples.
export const T = (s) => new Date(Date.parse("2026-12-18T14:12:01Z") + s * 1000).toISOString();
export const DETAIL = {
  run: { run_id: "x", started: T(0), ended: T(336), thread: "acme/web#7", repo: "acme/web", kind: "run", title: "A title", outcome: "delivered", reason: null, change: "acme/web#9", cost_usd: 0.05, review_rounds: 1, block_class: null },
  stages: [[0, "run_started"], [2.7, "triage_started"], [19.3, "triage_verdict"], [22.1, "build_started"], [332.4, "tests"], [336.3, "delivery"], [336.3, "run_finished"]].map(([s, stage]) => ({ ts: T(s), stage, fields: {} })),
  sessions: [["triage", 2.7, 7], ["lead", 22.1, 325.5], ["builder", 29.7, 312.8], ["reviewer", 316.8, 322.8]].map(([agent, from, to]) => ({ id: agent, agent, model: "m", started_at: T(from), ended_at: T(to) })),
  steps: [["export", 328.9, 329.1, "ok"], ["tests", 329.7, 329.8, "skipped"], ["scan", 329.9, 329.9, "ok"], ["push", 330, 332, "ok"]].map(([step, from, to, outcome]) => ({ step, started: T(from), ended: T(to), outcome })),
  paths: { list: ["src/cart/total.ts", "src/cart/new.ts"], more: 0 },
};
