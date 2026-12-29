import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { maskText } from "../src/mask.js";

// The vectors the Go masker answers too (cli/internal/mask/mask_test.go): a rule changed in one language and not the
// other fails one of the two tests.
interface Vector {
  name: string;
  in: string[];
  out: string;
}

const file = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "cli", "testdata", "mask-vectors.json");
const { vectors } = JSON.parse(readFileSync(file, "utf8")) as { vectors: Vector[] };

test("maskText answers every shared vector as the Go masker does", () => {
  assert.ok(vectors.length >= 100, `${vectors.length} vectors`);
  for (const v of vectors) assert.equal(maskText(v.in.join(""), []), v.out, v.name);
});

test("every shared vector's answer is masked already: masking it again changes nothing", () => {
  for (const v of vectors) assert.equal(maskText(v.out, []), v.out, v.name);
});
