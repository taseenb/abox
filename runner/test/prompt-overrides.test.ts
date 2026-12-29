import "./isolate-host.js";

import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { buildBuildPrompt } from "../src/run/build.js";
import type { RepoConfig } from "../src/config.js";
import { type ThreadView, promptOverride, promptOverrideHint, readPrompt } from "../src/run/prompts.js";
import { agentdSrc, harness, tsxBin } from "./e2e-harness.js";

// agentd reads ABOX_AGENTD_PROMPT_OVERRIDES/<name> when it is a regular file, else abox's default, per run.

function folders(t: { after: (fn: () => void) => void }): { defaults: string; overrides: string } {
  const dir = mkdtempSync(join(tmpdir(), "prompt-overrides-"));
  const defaults = join(dir, "prompts");
  const overrides = join(dir, "etc", "prompts", "run");
  mkdirSync(defaults, { recursive: true });
  mkdirSync(overrides, { recursive: true });
  for (const name of ["triage.md", "build.md", "correct.md"]) writeFileSync(join(defaults, name), `abox's ${name}\n`);
  const saved = { prompts: process.env.ABOX_AGENTD_PROMPTS, overrides: process.env.ABOX_AGENTD_PROMPT_OVERRIDES };
  process.env.ABOX_AGENTD_PROMPTS = defaults;
  process.env.ABOX_AGENTD_PROMPT_OVERRIDES = overrides;
  t.after(() => {
    for (const [name, value] of [["ABOX_AGENTD_PROMPTS", saved.prompts], ["ABOX_AGENTD_PROMPT_OVERRIDES", saved.overrides]] as const) {
      if (value === undefined) delete process.env[name];
      else process.env[name] = value;
    }
    rmSync(dir, { recursive: true, force: true });
  });
  return { defaults, overrides };
}

test("readPrompt: abox's default with no override, the admin's when there is one, read again on each call", (t) => {
  const { overrides } = folders(t);
  assert.equal(readPrompt("build.md"), "abox's build.md\n");
  assert.equal(promptOverride("build.md"), undefined);
  writeFileSync(join(overrides, "build.md"), "the admin's build\n");
  assert.equal(promptOverride("build.md"), join(overrides, "build.md"));
  assert.equal(readPrompt("build.md"), "the admin's build\n");
  assert.equal(readPrompt("triage.md"), "abox's triage.md\n", "an override is per template");
  writeFileSync(join(overrides, "build.md"), "edited\n");
  assert.equal(readPrompt("build.md"), "edited\n", "no cache: the next run reads the file as it is");
  rmSync(join(overrides, "build.md"));
  assert.equal(readPrompt("build.md"), "abox's build.md\n");
});

test("readPrompt: the variable unset, a link, or a folder where the file would be leave abox's default", (t) => {
  const { defaults, overrides } = folders(t);
  writeFileSync(join(overrides, "elsewhere.md"), "not a template\n");
  symlinkSync(join(overrides, "elsewhere.md"), join(overrides, "build.md"));
  assert.equal(promptOverride("build.md"), undefined, "a link is never followed");
  assert.equal(readPrompt("build.md"), "abox's build.md\n");
  mkdirSync(join(overrides, "correct.md"));
  assert.equal(readPrompt("correct.md"), "abox's correct.md\n", "a folder is not an override");
  delete process.env.ABOX_AGENTD_PROMPT_OVERRIDES;
  writeFileSync(join(overrides, "triage.md"), "the admin's triage\n");
  assert.equal(readPrompt("triage.md"), "abox's triage.md\n", "unset: no overrides");
  const file = join(defaults, "not-a-folder");
  writeFileSync(file, "x");
  process.env.ABOX_AGENTD_PROMPT_OVERRIDES = file;
  assert.equal(readPrompt("triage.md"), "abox's triage.md\n");
});

test("promptOverrideHint: words only when the template is the admin's", (t) => {
  const { overrides } = folders(t);
  assert.equal(promptOverrideHint("triage"), "");
  writeFileSync(join(overrides, "triage.md"), "the admin's triage\n");
  assert.equal(promptOverrideHint("triage"), "; the triage prompt is yours (`abox prompts diff run/triage`)");
  assert.equal(promptOverrideHint("build"), "");
});

const issue = {
  number: 7, title: "t", body: "b", url: "https://github.com/o/r/issues/7", author: "u", labels: [], comments: [], open: true,
} as ThreadView;
const repo = { slug: "o/r", base: "main", setup: [], test: [] } as unknown as RepoConfig;

test("buildBuildPrompt fills the admin's override as it fills the default", (t) => {
  const { overrides } = folders(t);
  writeFileSync(join(overrides, "build.md"), "mine: {{REPO}} {{BRANCH}} slot {{SLOT}}\n");
  const out = buildBuildPrompt({ issue, repo, branch: "agent/issue-7", verdict: null, slot: 2, builders: 1 });
  assert.equal(out, "mine: o/r agent/issue-7 slot 2\n");
});

function check(env: NodeJS.ProcessEnv): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(tsxBin, [agentdSrc, "--check"], { env, encoding: "utf8", timeout: 60_000 }, (error, out, err) => {
      const code = error ? (typeof (error as { code?: unknown }).code === "number" ? (error as { code: number }).code : 1) : 0;
      resolve({ code, out: out ?? "", err: err ?? "" });
    });
  });
}

test("agentd --check names the overrides in force and an override it cannot read", async (t) => {
  const h = harness();
  t.after(() => h.dispose());
  const overrides = join(h.dir, "etc", "prompts", "run");
  mkdirSync(overrides, { recursive: true });
  h.env.ABOX_AGENTD_PROMPT_OVERRIDES = overrides;

  let checked = await check(h.env);
  assert.equal(checked.code, 0, checked.err || checked.out);
  assert.deepEqual(JSON.parse(checked.out).prompt_overrides, { dir: overrides, in_force: [] });

  writeFileSync(join(overrides, "build.md"), "the admin's build {{ISSUE_JSON}}\n");
  checked = await check(h.env);
  assert.equal(checked.code, 0, checked.err || checked.out);
  assert.deepEqual(JSON.parse(checked.out).prompt_overrides, { dir: overrides, in_force: ["run/build"] });

  if (process.getuid?.() === 0) return t.diagnostic("root reads a mode 000 file: the unreadable case is skipped");
  writeFileSync(join(overrides, "triage.md"), "the admin's triage\n");
  chmodSync(join(overrides, "triage.md"), 0o000);
  checked = await check(h.env);
  assert.notEqual(checked.code, 0, checked.out);
  const said = checked.err + checked.out;
  assert.ok(said.includes(`the admin's prompt override ${join(overrides, "triage.md")} cannot be read`), said);
});
