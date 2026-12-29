/** A project task's prompts: `{{PROJECT}}`, the prepend, the members' AGENTS.md, the verdict. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { parseConfig, type AgentdConfig } from "../src/config.js";
import { buildBuildPrompt, buildCorrectionPrompt } from "../src/run/build.js";
import {
  memberAgentsMdCap, projectSection, renderMembersAgentsMd, renderTemplate, type ProjectContext,
} from "../src/run/project-prompt.js";
import { buildPrompt, type ThreadView } from "../src/run/prompts.js";
import { validateVerdict } from "../src/run/verdict.js";
import { membersOf } from "../src/units.js";

const config = (): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [
      { slug: "acme/web", base: "main", setup: ["npm ci"], test: ["npm test", "npm run lint"] },
      { slug: "acme/api", base: "develop", test: ["go test ./..."] },
      { slug: "other/Web", base: "dev" },
      { slug: "third/web", base: "main" },
    ],
    projects: [{ name: "shop", repos: ["acme/web", "acme/api"] }, { name: "both", repos: ["third/web", "other/Web"] }],
  });

function context(name: string, origin: string, slot: number): ProjectContext {
  const c = config();
  return { name, members: membersOf(c, c.projects.find((p) => p.name === name)!), origin, slot };
}

const issue = {
  number: 7, title: "t", body: "b", url: "https://github.com/acme/api/issues/7", author: "u", labels: [], comments: [], open: true,
} as unknown as ThreadView;

test("the section names the project, each member on one line (the issue's marked), and the slot's layout", () => {
  assert.equal(
    projectSection(context("shop", "acme/api", 1)),
    [
      "## Project",
      "",
      "This task belongs to the project `shop`. It can change any of the project's repositories:",
      "",
      "- `web/` holds `acme/web` on the base branch `main`. Setup runs `npm ci`. Tests run `npm test`, `npm run lint`.",
      "- `api/` holds `acme/api` on the base branch `develop`. The issue is on this repository. It has no setup commands. Tests run `go test ./...`.",
      "",
      "Each repository's folder is a worktree on the task's branch. The `scratch/` folder holds anything that is not in a",
      "repository, and abox removes it later. Your tree is a slot of the project, and `ABOX_SLOT` is",
      "5 in it.",
    ].join("\n"),
  );
  const shared = projectSection(context("both", "other/Web", 0));
  assert.match(shared, /^- `third__web\/` holds `third\/web`/m);
  assert.match(shared, /^- `other__Web\/` holds `other\/Web` on the base branch `dev`\. The issue is on this repository\. It has no setup commands\. It has no test commands\.$/m);
  assert.match(shared, /`ABOX_SLOT` is\n4 in it\./);
  assert.equal(projectSection(undefined), "");
});

test("a template without {{PROJECT}} gets the section first; one with it is filled in place; a repository's is unchanged", () => {
  const project = context("shop", "acme/api", 0);
  const section = projectSection(project);
  assert.equal(renderTemplate("Hi {{REPO}}.", ["REPO", "PROJECT"], { REPO: "acme/api" }, project), `${section}\n\nHi acme/api.`);
  assert.equal(renderTemplate("A{{PROJECT}}\n\nB {{REPO}}", ["REPO", "PROJECT"], { REPO: "x" }, project), `A\n\n${section}\n\nB x`);
  assert.equal(renderTemplate("A{{PROJECT}}\n\nB {{REPO}}", ["REPO", "PROJECT"], { REPO: "x" }, undefined), "A\n\nB x");
  assert.equal(renderTemplate("Hi {{REPO}}.", ["REPO", "PROJECT"], { REPO: "x" }, undefined), "Hi x.");
  assert.equal(renderTemplate("A{{PROJECT}}B", ["REPO", "PROJECT"], {}, undefined), "AB");
});

test("the three prompts: a repository's carry no section; a project task's hold it before the issue, with each member's commands and 4 + k", () => {
  const c = config();
  const repo = c.repos.find((r) => r.slug === "acme/api")!;
  const project = context("shop", "acme/api", 2);
  const plain = [
    buildPrompt(issue, repo, "Be kind."),
    buildBuildPrompt({ issue, repo, verdict: null, branch: "agent/issue-7-t", slot: 1, builders: 1 }),
    buildCorrectionPrompt({ issue, repo, branch: "agent/issue-7-t", base: "develop", pr: 9, diff: "d", feedback: [], slot: 1, builders: 1 }),
  ];
  for (const out of plain) assert.doesNotMatch(out, /^## Project$|\{\{PROJECT\}\}/m);
  // {{PROJECT}} ends the first paragraph's line: a repository's prompt gains no line
  for (const out of plain) assert.match(out, /[a-z]\.\n\n## Issue\n/);
  assert.match(plain[1]!, /^- `go test \.\/\.\.\.`$/m);
  assert.match(plain[1]!, /slot 1 of this repository or project/);

  const triage = buildPrompt(issue, repo, "### `web/`\n\nx", undefined, {}, project);
  assert.ok(triage.includes(`given.\n\n${projectSection(project)}\n\n## Issue\n`));
  assert.match(triage, /repository `acme\/api`/);
  assert.match(triage, /### `web\/`\n\nx/);
  for (const out of [
    buildBuildPrompt({ issue, repo, verdict: null, branch: "agent/api-issue-7-t", slot: 1, builders: 1, project }),
    buildCorrectionPrompt({ issue, repo, branch: "agent/api-issue-7-t", base: "develop", pr: 9, diff: "d", feedback: [], slot: 1, builders: 1, project }),
  ]) {
    assert.ok(out.includes(`those.\n\n${projectSection(project)}\n\n## Issue\n`));
    assert.match(out, /In `web\/`:\n\n- `npm ci`\n\nIn `api\/`:\n\n\(none\)/);
    assert.match(out, /In `web\/`:\n\n- `npm test`\n- `npm run lint`\n\nIn `api\/`:\n\n- `go test \.\/\.\.\.`/);
    assert.match(out, /slot 6 of this repository or project/);
    assert.match(out, /repository `acme\/api`/);
  }
});

test("an override with {{PROJECT}} has the section where it is written", () => {
  const dir = mkdtempSync(join(tmpdir(), "project-prompt-"));
  const saved = process.env.ABOX_AGENTD_PROMPT_OVERRIDES;
  try {
    writeFileSync(join(dir, "build.md"), "Task {{ISSUE_JSON}}{{PROJECT}}\n\nEnd.\n");
    process.env.ABOX_AGENTD_PROMPT_OVERRIDES = dir;
    const repo = config().repos[1]!;
    const project = context("shop", "acme/api", 0);
    const out = buildBuildPrompt({ issue, repo, verdict: null, branch: "b", slot: 0, builders: 1, project });
    assert.ok(out.startsWith("Task {"));
    assert.ok(out.endsWith(`\n\n${projectSection(project)}\n\nEnd.\n`));
    assert.equal(buildBuildPrompt({ issue, repo, verdict: null, branch: "b", slot: 0, builders: 1 }).endsWith("}\n\nEnd.\n"), true);
  } finally {
    if (saved === undefined) delete process.env.ABOX_AGENTD_PROMPT_OVERRIDES;
    else process.env.ABOX_AGENTD_PROMPT_OVERRIDES = saved;
    rmSync(dir, { recursive: true, force: true });
  }
});

test("each member's AGENTS.md is capped at 12,000 / members, at least 3,000; a member without one gets one line", () => {
  assert.equal(memberAgentsMdCap(1), 12_000);
  assert.equal(memberAgentsMdCap(3), 4_000);
  assert.equal(memberAgentsMdCap(5), 3_000);
  const long = "x".repeat(5_000);
  const three = renderMembersAgentsMd([{ folder: "web", text: long }, { folder: "api", text: "short" }, { folder: "docs", text: null }]);
  assert.equal(
    three,
    `### \`web/\`\n\n${"x".repeat(4_000)}\n\n[... truncated 1000 characters ...]\n\n### \`api/\`\n\nshort\n\n### \`docs/\`\n\n(\`docs/\` has no AGENTS.md)`,
  );
  // past four members the budget is spent: the files after it are named, and the total stays at 12,000
  for (const count of [5, 8, 20]) {
    const folders = Array.from({ length: count }, (_, index) => `m${index}`);
    const many = renderMembersAgentsMd(folders.map((folder) => ({ folder, text: long })));
    assert.equal(many.match(/\[\.\.\. truncated 2000 characters \.\.\.\]/g)?.length, 4);
    assert.ok((many.match(/x/g)?.length ?? 0) <= 12_000, `${count} members stay within the budget`);
    for (const folder of folders.slice(4)) assert.match(many, new RegExp(`\\(\`${folder}/\` has an AGENTS\\.md, past this prompt's budget: read it in the folder\\)`));
  }
  // a short file leaves room for the next ones; the last one gets what is left
  const mixed = renderMembersAgentsMd([{ folder: "a", text: "short" }, ...["b", "c", "d", "e"].map((folder) => ({ folder, text: long }))]);
  assert.equal(mixed.match(/truncated 2000 characters/g)?.length, 3);
  assert.match(mixed, /truncated 2005 characters/);
  assert.equal(mixed.match(/x/g)?.length, 12_000 - "short".length);
  assert.doesNotMatch(mixed, /past this prompt's budget/);
});

test("the verdict's members and areas in a project; outside one, members is dropped as any unknown key", () => {
  const base = { actionable: true, confidence: 0.9, summary: "s", plan: [] };
  const project = { folders: ["web", "api"] };
  const v = validateVerdict({ ...base, members: ["api", "web/", "api"], areas: ["web/src", "api", "docs/x", "."] }, project);
  assert.deepEqual(v.members, ["api", "web"]);
  assert.deepEqual(v.areas, ["web/src", "api", "."]);
  assert.equal(validateVerdict({ ...base }, project).members, undefined);
  // an entry that is no folder of the project is dropped, never a reason to refuse the verdict
  assert.deepEqual(validateVerdict({ ...base, members: ["docs", "o/web", "web/src", "api"] }, project).members, ["api"]);
  assert.deepEqual(validateVerdict({ ...base, members: "web" }, project).members, []);
  const plain = validateVerdict({ ...base, members: ["anything"], areas: ["docs/x"] });
  assert.equal("members" in plain, false);
  assert.deepEqual(plain.areas, ["docs/x"]);
});
