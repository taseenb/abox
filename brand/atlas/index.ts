// The atlas's one door: what a page or a build asks for.
export * from "./adapt.ts";
export * from "./camera.ts";
export * from "./data.ts";
export { type Focus, holdsOf, mapOf, type Near, roomOf, sceneOf } from "./scene.ts";
export { Drawing, type Look } from "./draw.ts";
export { type Figure, pictureOf } from "./figure.ts";
export { platesOf } from "./captions.ts";
export { areasOf } from "./plates.ts";
export { hitOf } from "./pointer.ts";
export { EXAMPLE, panelOf, ROOM } from "./status.ts";
export { type Palette, paletteOf, paletteOfTokens } from "./colour.ts";
export { SHARED_RULES, still, styleRules, svgFile, svgOf } from "./paint.ts";
export { REPOS, STORIES, type StoryName, boxOf, tape, worldAt } from "./stories.ts";
export { type Event, partsOf, playedAt, realAt, REST, runAt, type RunRecord, type Tape, tapeOf } from "./tape.ts";
