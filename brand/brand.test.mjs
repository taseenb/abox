// brand.test.mjs: brand/'s own rules (tests/brand.test.sh). The tokens have the shape their readers want; every generated
// file is the build of its source; the fonts are the files and the licences fonts.json names; the marks are safe to
// inline and in one colour; the text art keeps its limits.
import { strict as assert } from "node:assert";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import {
  ART,
  ART_OUT,
  BRAND,
  FONTS,
  FONTS_CSS,
  hex,
  MARKS,
  outputs,
  renderArt,
  renderLook,
  renderTokensCss,
  ROLES,
  SOURCE,
  LOOK_OUT,
  TOKENS_CSS,
} from "./build.mjs";

const roleNames = JSON.parse(readFileSync(ROLES, "utf8")).roles.map((r) => r.role);
const source = () => JSON.parse(readFileSync(SOURCE, "utf8"));

test("brand/tokens.json has what its readers want: the same keys in both themes, colours look.ParseOKLCH takes, a scale with 12 and 72", () => {
  const { v, look, brand } = source();
  assert.deepEqual([v, look.v], [1, 1]);
  assert.deepEqual(Object.keys(look.themes), ["dark", "light"]);
  assert.deepEqual(Object.keys(look.themes.dark), Object.keys(look.themes.light));
  for (const role of roleNames) assert.ok(role in look.agents, `${role} has no colour`);
  const colours = [...Object.values(look.themes), ...Object.values(look.agents)].flatMap((set) => Object.entries(set));
  for (const [key, colour] of colours) assert.match(colour, /^oklch\((0(\.\d+)?|1(\.0+)?) 0(\.\d+)? (\d|[1-9]\d|[12]\d\d|3[0-5]\d)(\.\d+)?\)$/, key);
  for (const [role, pair] of Object.entries(look.agents)) assert.deepEqual(Object.keys(pair), ["dark", "light"], role);
  for (const [key, n] of Object.entries(look.motion)) if (key !== "ease") assert.ok(Number.isInteger(n) && n > 0, key);
  for (const [key, radius] of Object.entries(brand.radius)) assert.match(radius, /^\d+px$/, key);
  for (const size of [12, 72]) assert.ok(brand.scale.includes(size), `${size} is not in the type scale ${brand.scale}`);
});

test("every generated file is the build of brand/: node brand/build.mjs --check", () => {
  for (const { path, content } of outputs()) {
    assert.equal(readFileSync(path, "utf8"), content, `${path} differs: run node brand/build.mjs`);
  }
  const run = spawnSync(process.execPath, [new URL("./build.mjs", import.meta.url).pathname, "--check"], { encoding: "utf8" });
  assert.equal(run.status, 0, run.stderr);
});

test("the look's file keeps its layout, so a colour's change is a one-line diff", () => {
  const look = source().look;
  assert.equal(renderLook(look), readFileSync(LOOK_OUT, "utf8"));
  const moved = structuredClone(look);
  moved.themes.dark.focus = "oklch(0.5 0.1 200)";
  const before = renderLook(look).split("\n");
  const after = renderLook(moved).split("\n");
  assert.equal(after.length, before.length);
  assert.equal(after.filter((line, i) => line !== before[i]).length, 1);
});

test("hex() is look.OKLCH.Hex: the values Go prints (go test ./internal/look -run Palette -v)", () => {
  const want = {
    "oklch(0.834 0.143 212.5)": "#19e0ff",
    "oklch(0.92 0.228 127.3)": "#baff2c",
    "oklch(0.15 0.02 280)": "#090a13",
    "oklch(0.97 0.005 280)": "#f4f5f8",
    "oklch(0.2 0.02 280)": "#14151f",
    "oklch(0.66 0.18 44)": "#e8651d",
    "oklch(1 0 0)": "#ffffff",
  };
  for (const [colour, h] of Object.entries(want)) assert.equal(hex(colour), h, colour);
  assert.throws(() => hex("#fff"), /not an oklch/);
});

const fonts = () => JSON.parse(readFileSync(FONTS, "utf8"));

test("each font is the file fonts.json names, with its licence: OFL 1.1, no Reserved Font Name", () => {
  const { families, unicodeRange } = fonts();
  const want = source().brand.fonts;
  const pairs = families.flatMap((f) => f.roles.map((role) => [role, f.family]));
  assert.equal(pairs.length, Object.keys(want).length, "each role has one family");
  assert.deepEqual(Object.fromEntries(pairs), want);
  assert.match(unicodeRange, /^U\+0000-00FF,/);
  for (const f of families) {
    const file = join(BRAND, "fonts", f.file);
    assert.equal(createHash("sha256").update(readFileSync(file)).digest("hex"), f.sha256, `${f.file}: not fonts.json's file`);
    assert.ok(statSync(file).size < 100_000, `${f.file}: over 100 kB`);
    assert.match(f.weight, /^\d{3} \d{3}$/);
    const licence = readFileSync(join(BRAND, "fonts", f.licence), "utf8");
    assert.match(licence, /SIL Open Font License, Version 1\.1/);
    assert.ok(!/with Reserved Font Name/i.test(licence), `${f.licence} declares a Reserved Font Name`);
  }
  const files = readdirSync(join(BRAND, "fonts")).sort();
  const named = ["fonts.json", ...families.flatMap((f) => [f.file, f.licence])].sort();
  assert.deepEqual(files, named, "brand/fonts/ holds only what fonts.json names");
});

test("the CSS names every token and loads nothing from another origin", () => {
  const css = readFileSync(TOKENS_CSS, "utf8");
  const { look } = source();
  for (const key of Object.keys(look.themes.dark)) assert.equal(css.split(`--look-${key}:`).length - 1, 3, key);
  for (const role of Object.keys(look.agents)) assert.equal(css.split(`--agent-${role}:`).length - 1, 3, role);
  // the neons: written once, for both themes, in the dark theme's colours
  for (const role of roleNames) {
    assert.equal(css.split(`--neon-${role}:`).length - 1, 1, role);
    assert.ok(css.includes(`  --neon-${role}: ${look.agents[role].dark};`), role);
  }
  assert.ok(css.lastIndexOf("--neon-triage") > css.lastIndexOf(":root {"), "the neons are in the shared block");
  assert.ok(css.indexOf(look.themes.light.bg) < css.indexOf(look.themes.dark.bg), "the light theme is the default");
  assert.match(css, /:root\[data-theme="dark"\]/);
  assert.match(css, /@media \(prefers-color-scheme: dark\) \{\n  :root:not\(\[data-theme="light"\]\)/);
  assert.equal(css, renderTokensCss(source()));
  assert.ok(!css.includes("url("));
  const faces = readFileSync(FONTS_CSS, "utf8");
  const urls = [...faces.matchAll(/url\("([^"]+)"\)/g)].map((m) => m[1]);
  assert.deepEqual(urls, fonts().families.map((f) => `../fonts/${f.file}`));
});

const marks = () => [
  ...readdirSync(MARKS).filter((f) => f.endsWith(".svg")).map((f) => join(MARKS, f)),
  ...readdirSync(join(MARKS, "gen")).map((f) => join(MARKS, "gen", f)),
];

test("every mark is safe to inline: a view box, small, no script, reference, raster, style or id", () => {
  const files = marks();
  assert.deepEqual(files.map((f) => f.slice(MARKS.length + 1)).sort(), [
    "badge.svg", "gen/favicon.svg", "gen/logo-dark.svg", "gen/logo-light.svg", "gen/wordmark-dark.svg", "gen/wordmark-light.svg", "wordmark.svg",
  ]);
  for (const file of files) {
    const svg = readFileSync(file, "utf8");
    const at = file.slice(BRAND.length + 1);
    assert.match(svg, /^<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg" viewBox="[-0-9. ]+"[^>]*>\n/, `${at}: the opening tag`);
    assert.ok(svg.endsWith("</svg>\n"), `${at}: the end`);
    assert.ok(Buffer.byteLength(svg) < 4096, `${at}: over 4 kB`);
    assert.ok(/^[\x09\x0a\x20-\x7e]*$/.test(svg), `${at}: not ASCII`);
    for (const bad of [/<script/i, /\son[a-z]+=/i, /href/i, /<image/i, /data:/i, /url\(/i, /style/i, /\sid=/i, /<foreignObject/i]) {
      assert.ok(!bad.test(svg), `${at}: ${bad}`);
    }
  }
});

test("the marks are in one colour; the badge is a box from its corner, clear at 16 px; the wordmark's copies and the logo's are in the theme's ink; the favicon is the badge in the dark ink on its ground", () => {
  const read = (name) => readFileSync(join(MARKS, name), "utf8");
  const drawing = (svg) => svg.split("\n").filter((l) => !l.includes("<!--"));
  const { dark, light } = source().look.themes;
  for (const name of ["badge", "wordmark"]) {
    const mark = read(`${name}.svg`);
    assert.deepEqual([...new Set([...mark.matchAll(/(?:fill|stroke)="([^"]+)"/g)].map((m) => m[1]))].sort(), name === "badge" ? ["currentColor", "none"] : ["currentColor"]);
  }
  for (const [theme, t] of [["dark", dark], ["light", light]]) {
    assert.deepEqual(drawing(read(`gen/wordmark-${theme}.svg`)), drawing(read("wordmark.svg").replaceAll("currentColor", hex(t.ink))), `gen/wordmark-${theme}.svg`);
    const inked = (name) => drawing(read(`${name}.svg`).replaceAll("currentColor", hex(t.ink))).slice(1, -2);
    const logo = drawing(read(`gen/logo-${theme}.svg`)).filter((l) => !/^  <\/?g/.test(l));
    assert.deepEqual(logo.slice(1, -2), [...inked("badge"), ...inked("wordmark")].filter((l) => !/^  <\/?g/.test(l)), `gen/logo-${theme}.svg is the badge, then the wordmark`);
  }
  // a box from its corner: a cube in a hexagon's outline, both upright round the centre, and three faces of three lights
  const corners = [...read("badge.svg").matchAll(/<path d="([^"]+)"/g)].map(([, d]) => {
    let [x, y] = [0, 0];
    return [...d.matchAll(/([MLV])([\d. ]+)/g)].map(([, kind, at]) => ([x, y] = kind === "V" ? [x, Number(at)] : at.split(" ").map(Number)));
  });
  const [outline, ...faces] = corners;
  const cube = faces.flat();
  const round = (points) => ["0", "1"].map((n) => points.map((point) => point[n])).map((v) => [Math.min(...v), Math.max(...v)].map((one) => Math.round(one * 50) / 50));
  for (const points of [outline, cube]) for (const [from, to] of round(points)) assert.ok(Math.abs(from + to - 32) < 0.01, "round the centre");
  assert.equal(outline.length, 6);
  // at 16 px the outline is one pixel, inside the field, and two clear pixels at least are between it and the cube
  const [[left], [top]] = round(outline);
  assert.ok(left >= 1 && top >= 1, "the outline is in the field");
  assert.ok(round(cube)[0][0] - 1 - (left + 1) >= 4, "the cube is clear of the outline");
  assert.deepEqual([...read("badge.svg").matchAll(/opacity="([\d.]+)"/g)].map((m) => Number(m[1])), [0.7, 0.4]);
  const [open, ground, ...rest] = drawing(read("gen/favicon.svg"));
  assert.equal(ground, `  <rect width="32" height="32" rx="4" fill="${hex(dark.bg)}"/>`, "the favicon's ground");
  assert.deepEqual([open, ...rest], drawing(read("badge.svg").replaceAll("currentColor", hex(dark.ink))), "gen/favicon.svg is the badge in the dark ink");
});

test("the text art: version 3, the badge on three lines", () => {
  const art = JSON.parse(readFileSync(ART, "utf8"));
  const roles = JSON.parse(readFileSync(ROLES, "utf8"));
  assert.deepEqual(Object.keys(art), ["v", "badge"]);
  assert.equal(art.v, 3);
  assert.deepEqual(art.badge.rows, [" \u2571\u2594\u2594\u2594\u2572 ", "\u2595 \u2590\u2588\u258c \u258f", " \u2572\u2581\u2581\u2581\u2571 "], "three rows of 7: the outline and the solid");
  assert.equal(readFileSync(ART_OUT, "utf8"), renderArt(art, roles));
  const out = JSON.parse(readFileSync(ART_OUT, "utf8"));
  assert.deepEqual(out.roles, roles.roles.map(({ role, name }) => ({ role, name })), "the generated art.json holds roles.json's names");
});
