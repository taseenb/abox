// assets.mjs: runs before each build and `npm run dev`. From brand/ it writes into public/, all gitignored: licenses/
// (the fonts' OFL texts, which the footer links), favicon.svg (the dark badge), figures/ (the drawing of each figure's
// still: src/stills.ts) and social-card.svg: the hero's box, dark, with the wordmark and the card's line
// (copy.card, brand/voice.md's). The link preview shows its picture, card/social-card.png, which scripts/card.mjs took
// of it: most networks show no SVG.
import { copyFileSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

import { hex } from "../../brand/build.mjs";
import { EXAMPLE, paletteOfTokens, pictureOf, SHARED_RULES, still, styleRules } from "../../brand/atlas/index.ts";
import { FIGURES } from "../src/figures.ts";
import { draw, pathOf, sizesOf, THEMES } from "../src/stills.ts";

const WEBSITE = fileURLToPath(new URL("..", import.meta.url));
const BRAND = join(WEBSITE, "..", "brand");
const read = (...p) => readFileSync(join(BRAND, ...p), "utf8");

const escape = (text) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

/** Every drawing of the page's figures: its path in the site and its SVG. */
export function drawings(look) {
  const palettes = Object.fromEntries(THEMES.map((theme) => [theme, paletteOfTokens(look, theme)]));
  return Object.keys(FIGURES).flatMap((name) =>
    sizesOf(name).flatMap(([at, size]) => {
      const drawn = draw(name, size);
      return THEMES.map((theme) => [pathOf(name, at, theme), drawn.file(palettes[theme])]);
    }));
}

/**
 * The social card, 1200 by 630: the whole box without captions, to the right, and in the corners it leaves free the
 * wordmark (brand/marks/gen/wordmark-dark.svg, viewBox 78 by 26), the card's line, and that the box's data is an example.
 */
export function cardSvg(wordmark, line, look) {
  const [width, height] = [1200, 630];
  const palette = paletteOfTokens(look, "dark");
  const { scene, projection } = pictureOf(FIGURES.hero, 1000, 630);
  const box = still(scene, projection);
  const { bg, ink, muted } = look.themes.dark;
  const inner = wordmark.replace(/^[\s\S]*?<svg\b[^>]*>/, "").replace(/<\/svg>\s*$/, "").replace(/<!--[\s\S]*?-->/g, "").trim();
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" role="img" aria-label="abox">
  <!-- Written by website/scripts/assets.mjs at each build, from brand/atlas. The dark theme's colours. -->
  <style>${SHARED_RULES}${styleRules(box.styles, palette)}.mark path{fill:inherit}</style>
  <rect width="${width}" height="${height}" fill="${hex(bg)}"/>
  <g transform="translate(200 0)">${box.drawing}</g>
  <g class="mark" transform="translate(64 64) scale(3.4)">${inner}</g>
  <text x="64" y="566" style="font-size:28px;letter-spacing:-.03em" fill="${hex(ink)}">${escape(line)}</text>
  <text x="1136" y="566" text-anchor="end" style="font-size:16px" fill="${hex(muted)}">${EXAMPLE}</text>
</svg>
`;
}

/** The social card of the words and the look of now. */
export const cardOf = (line, look) => cardSvg(read("marks", "gen", "wordmark-dark.svg"), line, look);

async function main() {
  const out = (...p) => join(WEBSITE, "public", ...p);
  for (const made of ["licenses", "figures"]) {
    rmSync(out(made), { recursive: true, force: true });
    mkdirSync(out(made), { recursive: true });
  }
  for (const { licence } of JSON.parse(read("fonts", "fonts.json")).families) copyFileSync(join(BRAND, "fonts", licence), out("licenses", licence));
  copyFileSync(join(BRAND, "marks", "gen", "favicon.svg"), out("favicon.svg"));
  const { copy } = await import(new URL("../src/copy.ts", import.meta.url).href);
  const { look } = JSON.parse(read("tokens.json"));
  for (const [path, svg] of drawings(look)) writeFileSync(out(path), svg);
  writeFileSync(out("social-card.svg"), cardOf(copy.card, look));
  copyFileSync(join(WEBSITE, "card", "social-card.png"), out("social-card.png"));
  console.log("assets: the licences, the favicon, the figures' drawings and the social card written");
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) await main();
