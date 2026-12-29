// gen.test.mjs: brand/gen/, the maths of the signal line (`Wave`). One seed gives the same line twice and on every
// computer (the integer hashes and r2 hold it); a line stays inside its size; data is drawn as steps; no clock, chance
// or locale. Runs with brand.test.mjs (tests/brand.test.sh).
import { strict as assert } from "node:assert";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { BRAND } from "./build.mjs";
import { r2, rng, seedOf } from "./gen/rng.ts";
import { wave } from "./gen/wave.ts";

test("the seed rule: FNV-1a over UTF-8, mulberry32 in [0, 1), and 0.01 at the end", () => {
  assert.equal(seedOf(""), 0x811c9dc5);
  assert.equal(seedOf("a"), 0xe40c292c); // FNV-1a's published value for "a"
  assert.equal(seedOf("é"), 0x1e9de8c1, "FNV-1a over the UTF-8 bytes C3 A9, not the char code E9 (0x6c0b6c44)");
  const draws = Array.from({ length: 1000 }, rng(1));
  assert.ok(draws.every((v) => v >= 0 && v < 1), "rng stays in [0, 1)");
  assert.ok(new Set(draws).size > 990, "rng repeats");
  assert.equal(r2(1.005 + 1e-9), 1.01);
  assert.ok(Object.is(r2(-0.001), 0), "r2 never gives -0");
});

test("a seed gives one line, inside its size, both ends on the baseline; another seed gives another", () => {
  const line = (seed) => wave({ width: 64, height: 16, f: 3, seed });
  for (const seed of ["a", "b", 7]) {
    assert.deepEqual(line(seed), line(seed));
    const points = line(seed).d.replace(/[ML]/g, " ").trim().split(/\s+/).map(Number);
    assert.equal(points.length, 128, "64 points");
    assert.ok(points.every((v, n) => v >= 0 && v <= (n % 2 ? 16 : 64) && r2(v) === v), `${seed}: a point outside 64 by 16, or not rounded`);
    assert.equal(points[1], 8);
    assert.deepEqual(line(seed).last, [64, 8]);
  }
  assert.notDeepEqual(line("a"), line("b"));
});

test("values are drawn as steps: the least at the foot, the most at the top, one value in the middle", () => {
  assert.deepEqual(wave({ width: 30, height: 10, values: [1, 3, 2] }), { d: "M0 10H10V0H20V5H30", last: [30, 5] });
  assert.deepEqual(wave({ width: 30, height: 10, values: [4] }), { d: "M0 5H30", last: [30, 5] });
  assert.deepEqual(wave({ width: 30, height: 10, values: [] }), { d: "", last: [0, 10] });
});

test("purity: no clock, chance or locale, and no import outside ./ but atlas/'s maths", () => {
  for (const file of readdirSync(join(BRAND, "gen"))) {
    const src = readFileSync(join(BRAND, "gen", file), "utf8");
    for (const bad of [/Math\.random/, /\bDate\b/, /\bperformance\b/, /\bIntl\b/, /toLocale/, /\bprocess\b/, /\bimport\s*\(/]) assert.ok(!bad.test(src), `${file} holds ${bad}`);
    for (const [, spec] of src.matchAll(/^\s*(?:import|export)\b[^;]*?\bfrom\s+"([^"]+)"/gm)) assert.match(spec, /^(\.\/[a-z]+|\.\.\/atlas\/math)\.ts$/, `${file} imports ${spec}`);
  }
});
