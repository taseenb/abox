import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { BUILD_PLACEHOLDERS, CORRECT_PLACEHOLDERS, buildBuildPrompt, buildCorrectionPrompt } from "../src/run/build.js";
import type { RepoConfig } from "../src/config.js";
import { type ThreadView, TRIAGE_PLACEHOLDERS, buildPrompt, fillPlaceholders, promptDir } from "../src/run/prompts.js";

// The run templates' placeholders, shared with the Go check: an override is refused for a `{{NAME}}` its builder would
// leave as text.
const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const golden = JSON.parse(readFileSync(join(root, "cli", "testdata", "prompt-placeholders.json"), "utf8")) as Record<string, string[]>;

test("the builders' placeholders are the shared lists", () => {
  assert.deepEqual(Object.keys(golden).sort(), ["run/build", "run/correct", "run/triage"]);
  assert.deepEqual([...TRIAGE_PLACEHOLDERS], golden["run/triage"]);
  assert.deepEqual([...BUILD_PLACEHOLDERS], golden["run/build"]);
  assert.deepEqual([...CORRECT_PLACEHOLDERS], golden["run/correct"]);
});

// run/prompts.ts sits three levels under the tree, here and on a box (/opt/abox/runner/src/run -> /opt/abox/config/prompts):
// a wrong depth would show only at a run's triage
test("promptDir() with no ABOX_AGENTD_PROMPTS is the tree's config/prompts, holding the three run templates", () => {
  const saved = process.env.ABOX_AGENTD_PROMPTS;
  delete process.env.ABOX_AGENTD_PROMPTS;
  try {
    assert.equal(promptDir(), join(root, "config", "prompts"));
    for (const file of ["triage.md", "build.md", "correct.md"]) assert.ok(existsSync(join(promptDir(), file)), file);
  } finally {
    if (saved !== undefined) process.env.ABOX_AGENTD_PROMPTS = saved;
  }
});

test("fillPlaceholders replaces its names only, and a value's $& stays as written", () => {
  const out = fillPlaceholders("{{A}} {{B}} {{C}} {{ A }}", ["A", "B"], { A: "$&x", B: "" });
  assert.equal(out, "$&x  {{C}} {{ A }}");
});

const issue: ThreadView = {
  number: 7, title: "t", body: "b", url: "https://github.com/o/r/issues/7", author: "u", labels: [], comments: [], open: true,
} as ThreadView;
const repo = { slug: "o/r", base: "main", setup: [], test: [] } as unknown as RepoConfig;

test("each builder fills every placeholder of its list", () => {
  const dir = mkdtempSync(join(tmpdir(), "prompt-names-"));
  const saved = process.env.ABOX_AGENTD_PROMPTS;
  try {
    for (const [file, names] of [["triage.md", TRIAGE_PLACEHOLDERS], ["build.md", BUILD_PLACEHOLDERS], ["correct.md", CORRECT_PLACEHOLDERS]] as const) {
      writeFileSync(join(dir, file), names.map((n) => `${n}=[{{${n}}}]`).join("\n"));
    }
    process.env.ABOX_AGENTD_PROMPTS = dir;
    const outs = [
      buildPrompt(issue, repo, null),
      buildBuildPrompt({ issue, repo, branch: "agent/issue-7", verdict: null, slot: 0, builders: 1 } as never),
      buildCorrectionPrompt({ issue, repo, branch: "agent/issue-7", base: "main", pr: 9, diff: "d", feedback: [], slot: 0, builders: 1 }),
    ];
    for (const out of outs) assert.doesNotMatch(out, /\{\{/, out);
  } finally {
    if (saved === undefined) delete process.env.ABOX_AGENTD_PROMPTS;
    else process.env.ABOX_AGENTD_PROMPTS = saved;
    rmSync(dir, { recursive: true, force: true });
  }
});
