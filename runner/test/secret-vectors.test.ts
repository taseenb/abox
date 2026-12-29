import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { defaultRules, ruleFinds } from "../src/secretscan.js";
import { hasSecret, redact } from "../src/util.js";
import { invented } from "./invented.js";

// The vectors the Go scan answers too (cli/internal/secret/scan_test.go): one rules file, two engines that answer
// alike.
interface Vector {
  what?: string;
  rule?: string;
  parts: string[];
  secret: boolean;
}

const here = dirname(fileURLToPath(import.meta.url));
const file = join(here, "..", "..", "cli", "testdata", "secret-vectors.json");
const { vectors, rule_vectors: ruleVectors } = JSON.parse(readFileSync(file, "utf8")) as {
  vectors: Vector[];
  rule_vectors: Vector[];
};

test("hasSecret answers every shared vector as the Go scan does", () => {
  assert.ok(vectors.length >= 20);
  for (const v of vectors) {
    assert.equal(hasSecret(v.parts.join("")), v.secret, String(v.what));
  }
});

test("each rule answers its examples and negatives as the Go engine does", () => {
  assert.ok(ruleVectors.length >= 400);
  const set = defaultRules();
  for (const v of ruleVectors) {
    assert.equal(ruleFinds(set, v.rule!, v.parts.join("")), v.secret, `${v.rule}: ${v.parts.join("")}`);
  }
});

test("the runner's rules are the Go engine's", () => {
  const ours = readFileSync(join(here, "..", "src", "secret-rules.json"));
  const go = readFileSync(join(here, "..", "..", "cli", "internal", "secret", "rules.json"));
  assert.ok(ours.equals(go), "runner/src/secret-rules.json is not cli/internal/secret/rules.json: run scripts/secret-rules.sh");
});

test("redact masks what a rule finds, and abox's own shapes even as placeholders", () => {
  const anthropic = `${invented("sk-ant-api03-", 93)}AA`;
  assert.equal(redact(`key ${anthropic} end`, [], "***"), "key *** end");
  const example = ["s", "k-ant-", "xxxxxxxxxxxx"].join("");
  assert.equal(hasSecret(example), false);
  assert.equal(redact(`key=${example}`, [], "***"), "key=***");
  assert.equal(redact(["x-s", "k-", "ABCDEFGHIJKLMNOPQR"].join(""), [], "***"), "x-***");
  assert.equal(redact(["owner/ta", "sk-", "manager-frontend"].join(""), [], "***"), "owner/task-manager-frontend");
  const pat = invented("ghp_", 36);
  assert.equal(redact(`a ${pat} b ${pat}`, [], "#"), "a # b #");
});
