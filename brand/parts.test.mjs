// parts.test.mjs: brand/parts/ (the React parts the surfaces share through their @brand alias), brand/css/parts.css and
// brand/roles.json. A part imports only react, a sibling or the roles' type, sets no style
// attribute and draws no raster; the wordmark and the badge draw their SVG files' shapes; parts.css colours each role,
// names only defined variables and moves nothing. Runs with brand.test.mjs (tests/brand.test.sh).
import { strict as assert } from "node:assert";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { BRAND } from "./build.mjs";
import { ROLES } from "./atlas/data.ts";

const read = (...p) => readFileSync(join(BRAND, ...p), "utf8");
const PARTS = readdirSync(join(BRAND, "parts")).filter((f) => f.endsWith(".tsx"));

test("a part imports only react, react/jsx-runtime, a sibling or the atlas's data, and sets no style attribute", () => {
  assert.deepEqual(PARTS.sort(), ["badge.tsx", "role.tsx", "wordmark.tsx"]);
  for (const file of PARTS) {
    const src = read("parts", file);
    const specs = [...src.matchAll(/^\s*(?:import|export)\b[^;]*?\bfrom\s+"([^"]+)"|^\s*import\s+"([^"]+)"/gm)].map((m) => m[1] ?? m[2]);
    for (const spec of specs) {
      const ok = spec === "react" || spec === "react/jsx-runtime" || /^\.\/[a-z-]+$/.test(spec) || spec === "../atlas/data.ts";
      assert.ok(ok, `${file} imports ${spec}`);
    }
    assert.ok(!/\bstyle=\{/.test(src), `${file} sets a style attribute: the website's policy refuses it`);
    assert.ok(!/dangerouslySetInnerHTML/.test(src), `${file} sets raw HTML`);
  }
});

test("no part draws a raster or uses SMIL", () => {
  for (const file of PARTS) {
    const src = read("parts", file);
    assert.ok(!/<(animate|animateMotion|animateTransform|set)\b/.test(src), `${file} uses SMIL`);
    assert.ok(!/<image\b/.test(src), `${file} draws an <image>`);
    assert.ok(!/<img\b/.test(src), `${file} draws an <img>`);
  }
});

test("roles.json: the model's roles in their order, but for the explorer, which has no colour, each with its name in lower case and an agent's colour", () => {
  const roles = JSON.parse(read("roles.json"));
  const agents = Object.keys(JSON.parse(read("tokens.json")).look.agents);
  assert.deepEqual(Object.keys(roles), ["v", "roles"]);
  assert.equal(roles.v, 1);
  assert.deepEqual(roles.roles.map((r) => r.role), ROLES.filter((role) => role !== "explorer"));
  for (const r of roles.roles) {
    assert.deepEqual(Object.keys(r), ["role", "name", "colour"], r.role);
    assert.match(r.name, /^[a-z]+$/, `${r.role}: its name is lower case`);
    assert.ok(agents.includes(r.colour), `${r.role}: ${r.colour} is no agent's colour`);
  }
});

test("parts.css colours each role's square, and moves nothing", () => {
  const css = read("css", "parts.css");
  for (const { role, colour } of JSON.parse(read("roles.json")).roles) {
    const rule = `.abox-role-${role} .abox-role-square { background: var(--neon-${colour}); border-color: var(--agent-${colour}); }`;
    assert.ok(css.includes(rule), `parts.css lacks ${rule}`);
  }
  assert.ok(!/@keyframes|\banimation|\btransition/.test(css), "a part stands still: the figures of brand/atlas move");
});

/** The shapes an SVG or a part draws: each circle, rect, path and group with its geometry, in order. */
function shapes(src) {
  const out = [];
  for (const m of src.matchAll(/<(circle|rect|path|g)\b([^>]*)>/g)) {
    const attrs = {};
    for (const a of m[2].matchAll(/\s(cx|cy|r|d|x|y|width|height|transform|opacity)="([^"]*)"/g)) attrs[a[1]] = a[2];
    out.push(`${m[1]} ${JSON.stringify(attrs)}`);
  }
  return out;
}

test("the wordmark and the badge parts draw their SVG files' shapes", () => {
  for (const [part, file] of [["wordmark.tsx", "wordmark.svg"], ["badge.tsx", "badge.svg"]]) {
    const want = shapes(read("marks", file));
    assert.ok(want.length >= 2, file);
    assert.deepEqual(shapes(read("parts", part)), want, `${part} differs from marks/${file}: redraw it from the file`);
  }
});

test("parts.css names only variables tokens.css defines, and loads nothing", () => {
  const css = read("css", "parts.css");
  const defined = new Set([...read("css", "tokens.css").matchAll(/(--[a-z0-9-]+):/g)].map((m) => m[1]));
  const used = [...css.matchAll(/var\((--[a-z0-9-]+)/g)].map((m) => m[1]);
  assert.ok(used.length > 0);
  for (const name of used) assert.ok(defined.has(name), `parts.css uses ${name}, which tokens.css does not define`);
  assert.ok(!/url\(|@import/.test(css), "parts.css loads a file");
});
