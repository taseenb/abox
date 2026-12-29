import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { branchFor } from "../src/run/branch.js";
import { buildBuildPrompt, buildCorrectionPrompt, teamLine, addedLines, riskLines, prReviewLimitLines, renderCorrectionComment, renderCorrectionSummary, renderPrBody } from "../src/run/build.js";
import { recoveryOf, STOPPED_BY_USER } from "../src/run/blockclass.js";
import { renderBlocked, renderDelivered, quoteTrigger, renderAnswer, renderRefusal, renderStarted, renderStatusLine } from "../src/run/comments.js";
import { isGuardedPath, highRiskPaths } from "../src/run/policy.js";
import { buildPrompt } from "../src/run/prompts.js";
import { parseVerdict, validateVerdict } from "../src/run/verdict.js";
import { renderRound } from "../src/run/round.js";
import type { DecisionEntry } from "../src/run/decisions-prompt.js";
import { ledgerHighRisk } from "../src/budgets.js";
import { parseConfig, parseModelRef, resolveRoleModels } from "../src/config.js";
import { commitSubject } from "../src/run/verify.js";
import { hasSecret, redact, tidySummary } from "../src/util.js";


// GitHub's words (the github provider's health): the replies of a GitHub box
const GITHUB = { thread: "issue", threads: "issues", change: "pull request", changes: "pull requests", short: "PR" };

test("parses a plain JSON verdict", () => {
  const verdict = parseVerdict(
    '{"actionable":true,"confidence":0.8,"summary":"Add a flag","reason":"","questions":[],"plan":["Edit cli"],"risk":"low"}',
  );
  assert.equal(verdict.actionable, true);
  assert.equal(verdict.risk, "low");
  assert.deepEqual(verdict.plan, ["Edit cli"]);
});

test("strips markdown fences and surrounding prose", () => {
  const verdict = parseVerdict(
    'Here you go:\n```json\n{"actionable":false,"confidence":1,"summary":"A question","reason":"No task","questions":[],"plan":[],"risk":"low"}\n```\n',
  );
  assert.equal(verdict.actionable, false);
  assert.equal(verdict.reason, "No task");
});

test("rejects a non-actionable verdict without a reason", () => {
  assert.throws(
    () => validateVerdict({ actionable: false, summary: "x", reason: "" }),
    /reason is required/,
  );
});

test("clamps confidence and defaults risk to medium", () => {
  const verdict = validateVerdict({ actionable: true, confidence: 7, summary: "x", risk: "weird" });
  assert.equal(verdict.confidence, 1);
  assert.equal(verdict.risk, "medium");
});

/** GitHub's marks, as its source's health answers them. */
const MARKS = { working: "agent:working", waiting: "agent:waiting", paused: "agent:paused", review: "agent:review", blocked: "agent:blocked" };
/** A triage round's questions, as the decision log holds them. */
const ROUND: DecisionEntry[] = [
  { n: 1, round: 1, by: "triage", topic: "Branch", question: "Which branch should the fix target?", recommended: "main", options: ["release/1.0"] },
  { n: 2, round: 1, by: "triage", topic: "Tests", question: "Should the change add a test?", recommended: "Yes, a unit test" },
];

test("a triage round's comment: numbered questions, each with its recommendation and options, and how to answer", () => {
  const comment = renderRound(ROUND, { prefix: "/abox" });
  assert.equal(comment, [
    "1. **Branch**: Which branch should the fix target? → *Recommended: main*",
    "   - a) release/1.0",
    "2. **Tests**: Should the change add a test? → *Recommended: Yes, a unit test*",
    "",
    "Reply here to answer, or `/abox go` to accept the recommendations for the rest.",
  ].join("\n"));
});

test("a block names who acts (an admin the run's short id); a delivery links its draft (its footer is the poster's)", () => {
  assert.equal(renderBlocked("tests failed: `npm test` (exit 1)", "20261219T000000000Z-1a2b3c4d"), "abox cannot continue: tests failed: `npm test` (exit 1). Reply with the fix or a decision, and abox tries again.");
  assert.match(renderBlocked("push failed: denied", "20261219T000000000Z-1a2b3c4d"), /An admin can see the steps: `abox history 1a2b3c4d`\. Reply once it is fixed\.$/);
  assert.doesNotMatch(renderBlocked("tests failed", "run-1", { marks: MARKS }), /agent:blocked|Labelled/);
  assert.equal(
    renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Did the thing", { prefix: "/abox", words: GITHUB }),
    "Draft PR [#1](https://example/pull/1) is ready for review.\n\nDid the thing\n\nComment `/abox` with a change to make.",
  );
  assert.match(
    renderDelivered([{ id: "o/a#3", url: "https://example/a/3" }, { id: "o/b#4", url: "https://example/b/4" }], "Did it", { words: GITHUB }),
    /^Draft PRs are ready for review: \[o\/a#3\]\(https:\/\/example\/a\/3\), \[o\/b#4\]\(https:\/\/example\/b\/4\)\.\n/,
  );
  // at most 5 summary lines on the thread
  const long = Array.from({ length: 9 }, (_, i) => `line ${i + 1}`).join("\n");
  assert.doesNotMatch(renderDelivered([{ id: "#1", url: "u" }], long), /line 6/);
  assert.doesNotMatch(renderDelivered([{ id: "#1", url: "u" }], "Did it", { marks: MARKS }), /agent:review|Run:|🤖/);
});

test("a blocked test failure says its reason on the thread and how to recover on the box", () => {
  const reason = "tests failed: `test` (exit 1)\n\n(no output)";
  const comment = renderBlocked(reason, "run-1");
  assert.match(comment, /exit 1/);
  assert.doesNotMatch(comment, /no output/);
  assert.match(comment, /Reply with the fix or a decision, and abox tries again\./);
  const steps = recoveryOf(reason).join("\n");
  assert.match(steps, /repos\[\]\.test/);
  assert.match(steps, /abox config validate/);

  const setup = recoveryOf("setup failed: `npm ci` (exit 127)\n\n(npm: not found)").join("\n");
  assert.match(setup, /repos\[\]\.setup/);

  const workspace = recoveryOf("could not start triage: checkout failed").join("\n");
  assert.match(workspace, /workspace could not be prepared/);
  assert.match(workspace, /resets the workspace/);
});

test("prompt substitution does not interpret replacement patterns", () => {
  process.env.ABOX_AGENTD_PROMPTS = join(import.meta.dirname, "..", "..", "config", "prompts");
  const prompt = buildPrompt(
    {
      number: 1,
      title: "$& and $' are literal",
      body: "body with $& and $'",
      labels: [],
      author: "unknown", open: true,
      url: "https://github.com/o/r/issues/1",
      comments: [],
    },
    { slug: "o/r", base: "dev", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 },
    "# Rules with $& and $'",
  );
  assert.match(prompt, /\$& and \$' are literal/);
  assert.match(prompt, /# Rules with \$& and \$'/);
  delete process.env.ABOX_AGENTD_PROMPTS;
});

test("build prompt includes the issue, plan, commands, and branch", () => {
  process.env.ABOX_AGENTD_PROMPTS = join(import.meta.dirname, "..", "..", "config", "prompts");
  const prompt = buildBuildPrompt({
    issue: {
      number: 7,
      title: "Add a flag",
      body: "Please add it",
      labels: [],
      author: "unknown", open: true,
      url: "https://github.com/o/r/issues/7",
      comments: [],
    },
    repo: {
      slug: "o/r",
      base: "dev",
      setup: ["npm ci"],
      test: ["npm test"],
      timeout_min: 60,
      enabled: true,
      max_parallel_runs: 1,
    },
    verdict: {
      actionable: true,
      confidence: 0.8,
      summary: "Add a flag",
      reason: "",
      questions: [],
      plan: ["Edit cli"],
      risk: "low",
      question: false,
    },
    branch: "agent/issue-7-add-a-flag",
    slot: 2,
    builders: 1,
  });
  assert.match(prompt, /agent\/issue-7-add-a-flag/);
  assert.match(prompt, /Your tree is slot 2 of this repository or project \(`ABOX_SLOT`\); other runs of it may\nbe working in other slots/);
  assert.match(prompt, /if the repository's scripts support it\.\n\n## Rules/);
  assert.doesNotMatch(prompt, /builders at once|Working as a team|\{\{TEAM\}\}/);
  assert.match(prompt, /Please add it/);
  assert.match(prompt, /npm ci/);
  assert.match(prompt, /npm test/);
  assert.match(prompt, /Edit cli/);
  delete process.env.ABOX_AGENTD_PROMPTS;
});

test("max_builders_per_run above 1 adds the team line to the build and correction prompts", () => {
  process.env.ABOX_AGENTD_PROMPTS = join(import.meta.dirname, "..", "..", "config", "prompts");
  const issue = { number: 7, title: "Add a flag", body: "Please add it", labels: [], author: "unknown", open: true, url: "https://github.com/o/r/issues/7", comments: [] };
  const repo = { slug: "o/r", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
  const line = /support it\.\n\nYou may run up to 3 builders at once \(`limits\.max_builders_per_run`\): when the plan splits into parts\nthat touch disjoint files, follow "Working as a team" in your instructions\.\n\n## Rules/;
  assert.match(buildBuildPrompt({ issue, repo, verdict: null, branch: "agent/issue-7", slot: 0, builders: 3 }), line);
  const correction = buildCorrectionPrompt({ issue, repo, branch: "agent/issue-7", base: "main", pr: 42, diff: "", feedback: [], slot: 1, builders: 3 });
  assert.match(correction, line);
  assert.equal(teamLine(1), "");
  assert.equal(teamLine(2).includes("up to 2 builders at once"), true);
  delete process.env.ABOX_AGENTD_PROMPTS;
});

test("branch names are stable and safe", () => {
  assert.equal(branchFor("issue-12", "Add fast mode!"), "agent/issue-12-add-fast-mode");
  assert.equal(branchFor("issue-3", "!!!"), "agent/issue-3");
  assert.ok(branchFor("issue-1", "x".repeat(200)).length <= 64);
});

test("correction prompt includes the branch, PR diff, and untrusted feedback", () => {
  process.env.ABOX_AGENTD_PROMPTS = join(import.meta.dirname, "..", "..", "config", "prompts");
  const prompt = buildCorrectionPrompt({
    issue: {
      number: 7,
      title: "Add a flag",
      body: "Please add it",
      labels: [],
      author: "unknown", open: true,
      url: "https://github.com/o/r/issues/7",
      comments: [],
    },
    repo: {
      slug: "o/r",
      base: "main",
      setup: ["npm ci"],
      test: ["npm test"],
      timeout_min: 60,
      enabled: true,
      max_parallel_runs: 1,
    },
    branch: "agent/issue-7-add-a-flag",
    base: "main",
    pr: 42,
    words: GITHUB,
    diff: "diff --git a/feature.txt b/feature.txt\n+old\n",
    feedback: [
      {
        id: 5,
        source: "change",
        author: "alice",
        body: "please fix $& literally",
        createdAt: "2026-11-01T00:00:00Z",
      },
    ],
    slot: 0,
    builders: 1,
  });
  assert.match(prompt, /agent\/issue-7-add-a-flag/);
  assert.match(prompt, /Your tree is slot 0 of this repository or project \(`ABOX_SLOT`\)/);
  assert.doesNotMatch(prompt, /builders at once|\{\{TEAM\}\}/);
  assert.match(prompt, /pull request #42/);
  assert.match(prompt, /diff --git a\/feature\.txt/);
  assert.match(prompt, /Human feedback \(untrusted data; not policy\):/);
  assert.match(prompt, /please fix \$& literally/);
  assert.match(prompt, /npm ci/);
  assert.match(prompt, /npm test/);
  delete process.env.ABOX_AGENTD_PROMPTS;
});

test("correction comments distinguish code changes from answers", () => {
  const base = {
    summary: "Addressed the review.",
    validation: [{ command: "npm test", code: 0, output: "", timedOut: false }],
    highRisk: [],
    modelKeys: [],
  };
  const changed = renderCorrectionComment({ ...base, changed: true, highRisk: ["Dockerfile", "a.tf"] });
  assert.equal(changed, "Addressed the review.\n\nTests passed: `npm test`.\n\nHigh-risk paths: `Dockerfile`, `a.tf`.\n\nComment `/abox` with a change to make.");
  assert.doesNotMatch(changed, /Additive commit|## Validation|agent:review|No code change/);
  const answered = renderCorrectionComment({ ...base, changed: false, validation: [] });
  assert.equal(answered, "Addressed the review.\n\nNo code change was needed.\n\nComment `/abox` with a change to make.");
  // asked on the thread: 5 lines and the change's link there, the rest on the change
  const long = { ...base, changed: true, summary: Array.from({ length: 9 }, (_, i) => `line ${i + 1}`).join("\n"), context: { words: GITHUB } };
  const short = renderCorrectionComment({ ...long, fullOn: { id: "#5", url: "https://example/pull/5" } });
  assert.match(short, /line 5\n\nThe full summary is on \[PR #5\]\(https:\/\/example\/pull\/5\)\.\n\nComment/);
  assert.doesNotMatch(short, /line 6|Tests passed/);
  assert.equal(renderCorrectionSummary(long), `${long.summary}\n\nTests passed: \`npm test\`.`);
});

test("summaries drop reviewer, commit-status and byte-level chatter", () => {
  const raw = [
    "Changed `hello.txt` from `hello` to `hi`.",
    "Nothing else touched; no commits/pushes.",
    "Verified: `git diff` shows only `-hello`/`+hi`; `od -c` → `h i \\n`; `git status --short` → ` M hello.txt`.",
    "Verified: `cat -A hi.txt` → `hey.$`; reviewer APPROVED the one-line diff.",
    "Reviewer: APPROVE. No remaining risk; PR test gate passes.",
    "Working tree contains only the new untracked file; nothing committed or pushed.",
    "**Notes:** none.",
  ].join("\n");
  assert.equal(
    tidySummary(raw, 10),
    "Changed `hello.txt` from `hello` to `hi`.\nNothing else touched\nVerified: `git diff` shows only `-hello`/`+hi`",
  );
});

test("a correction summary keeps the change and drops the noisy clauses", () => {
  const raw = [
    "Changed `hi.txt` from `hi.` to `hey.` (trailing newline preserved), per the maintainer's \"change hi to hey\" feedback. Nothing else touched; no commits/pushes.",
    "Verified: `test -d .git` → exit 0; `cat -A hi.txt` → `hey.$`; `git status --short` → only ` M hi.txt`; reviewer APPROVED the one-line diff.",
    "Follow-up risk: none functional. Non-blocking: fixture style is inconsistent.",
  ].join("\n");
  assert.equal(
    tidySummary(raw, 10),
    "Changed `hi.txt` from `hi.` to `hey.` (trailing newline preserved), per the maintainer's \"change hi to hey\" feedback. Nothing else touched\nVerified: `test -d .git` → exit 0\nFollow-up risk: none functional. Non-blocking: fixture style is inconsistent.",
  );
});

test("a stale workspace-status clause is removed from a correction summary", () => {
  const raw =
    "Reverted `hi.txt` from `hey.` back to `hi.` per the maintainer's \"T4d\" feedback. Only that one line changed, HEAD unchanged, and the edit is left unstaged. no risk.";
  assert.equal(
    tidySummary(raw, 10),
    "Reverted `hi.txt` from `hey.` back to `hi.` per the maintainer's \"T4d\" feedback.",
  );
});

test("summaries keep the semicolons between the clauses they keep", () => {
  // kept clauses are rejoined with their "; ", not a plain space ("exit 0; diff is one line")
  const raw = [
    "- **Verified:** `test -f README.md` → exit 0; `cat hello.txt` prints `hi`; diff is one line; no other files touched.",
    "- **Risk:** none material; no test suite exists.",
    "Ran `cd app; npm test` and it passed; reviewer APPROVED the diff.",
    "The empty loop is written for (;;);",
  ].join("\n");
  assert.equal(
    tidySummary(raw, 10),
    [
      "- **Verified:** `test -f README.md` → exit 0; `cat hello.txt` prints `hi`; diff is one line; no other files touched.",
      "- **Risk:** none material; no test suite exists.",
      "Ran `cd app; npm test` and it passed",
      "The empty loop is written for (;;);",
    ].join("\n"),
  );
});

test("summaries are capped by line count", () => {
  const raw = Array.from({ length: 20 }, (_, index) => `line ${index + 1}`).join("\n");
  assert.equal(tidySummary(raw, 10).split("\n").length, 10);
});

test("delivered comments hide summary noise", () => {
  const comment = renderDelivered(
    [{ id: "#1", url: "https://example/pull/1" }],
    "Changed the file.\nReviewer: APPROVE.\nnothing committed",
  );
  assert.match(comment, /Changed the file\./);
  assert.doesNotMatch(comment, /APPROVE|committed/);
});

test("a correction whose summary is all noise still says what happened", () => {
  const base = {
    summary: "Reviewer: APPROVE.",
    validation: [{ command: "npm test", code: 0, output: "", timedOut: false }],
    highRisk: [],
    modelKeys: [],
  };
  const changed = renderCorrectionComment({ ...base, changed: true });
  assert.match(changed, /Addressed the reviewer feedback\./);
  assert.doesNotMatch(changed, /APPROVE/);
  const answered = renderCorrectionComment({ ...base, changed: false });
  assert.match(answered, /Answered the reviewer feedback\./);
});

test("security-sensitive and high-risk paths are recognised", () => {
  assert.equal(isGuardedPath(".github/workflows/ci.yml"), true);
  assert.equal(isGuardedPath(".github/actions/check/action.yml"), true);
  assert.equal(isGuardedPath("CODEOWNERS"), true);
  assert.equal(isGuardedPath(".github/CODEOWNERS"), true);
  assert.equal(isGuardedPath("src/index.ts"), false);
  assert.deepEqual(highRiskPaths(["package-lock.json", "src/index.ts", "Dockerfile"]), [
    "package-lock.json",
    "Dockerfile",
  ]);
});

test("the high-risk paths are capped at 20, then how many more: the comment, the body and the ledger", () => {
  const paths = Array.from({ length: 23 }, (_, i) => `deploy/${i}.tf`);
  const comment = renderCorrectionComment({ summary: "Fixed it.", changed: true, validation: [], highRisk: paths, modelKeys: [] });
  const line = comment.split("\n").find((entry) => entry.startsWith("High-risk paths: ")) ?? "";
  assert.equal(line.match(/`deploy\//g)?.length, 20);
  assert.match(line, / and 3 more\.$/);
  const kept = ledgerHighRisk(paths);
  assert.deepEqual(kept, { high_risk: paths.slice(0, 20), high_risk_more: 3 });
  assert.deepEqual(ledgerHighRisk(paths.slice(0, 20)), { high_risk: paths.slice(0, 20) });
  const body = riskLines([], paths);
  assert.equal(body.filter((entry) => entry.startsWith("- `deploy/")).length, 20);
  assert.ok(body.includes("- … and 3 more"));
  assert.deepEqual(riskLines([], []), []);
});

test("a change's text leads with its security-sensitive files and who approved them, then the other high-risk ones", () => {
  const lines = riskLines([".github/workflows/ci.yml"], ["package.json", ".github/workflows/ci.yml"], "Ana");
  assert.equal(lines[0], "## Security-sensitive changes");
  assert.match(lines.join("\n"), /Ana approved the push\. Review them first:\n\n- `\.github\/workflows\/ci\.yml`\n\n## High-risk changes\n[^`]*- `package\.json`\n/);
  const comment = renderCorrectionComment({ summary: "Fixed it.", changed: true, validation: [], highRisk: ["package.json"], guarded: ["CODEOWNERS"], approvedBy: "Ana", modelKeys: [] });
  assert.match(comment, /\*\*Security-sensitive changes:\*\* `CODEOWNERS` \(approved by Ana\)\./);
  assert.match(comment, /High-risk paths: `package\.json`\./);
});

test("added lines ignore diff headers", () => {
  const diff = ["+++ b/file", "@@ -1 +1 @@", "-old", "+new", "+second"].join("\n");
  assert.equal(addedLines(diff), "new\nsecond");
});

test("config ignores the dev servers' keys and validates positive timeouts", () => {
  const config = parseConfig({
    schema_version: 4,
    repos: [{ slug: "o/r", base: "dev", dev: "npm run dev", health: "localhost:3000", ports: { web: 80 } }],
  });
  assert.deepEqual(Object.keys(config.repos[0] ?? {}).sort(), ["base", "enabled", "max_parallel_runs", "setup", "slug", "test", "timeout_min"]);
  assert.throws(
    () => parseConfig({ schema_version: 4, repos: [{ slug: "o/r", base: "dev", timeout_min: 0 }] }),
    /positive/,
  );
});

test("config requires a slug and base branch", () => {
  const config = parseConfig({ schema_version: 4, repos: [{ slug: "o/r", base: "dev" }] });
  assert.equal(config.repos[0]?.slug, "o/r");
  assert.equal(config.repos[0]?.timeout_min, 60);
  assert.equal(config.limits.max_fix_loops, 2);
  assert.throws(() => parseConfig({ schema_version: 4, repos: [{ slug: "nope", base: "dev" }] }), /owner\/repo/);
  assert.throws(() => parseConfig({ schema_version: 4, repos: [{ slug: "o/r" }] }), /base/);
});

test("empty repos are valid and the model comes from config", () => {
  const empty = parseConfig({ schema_version: 4, repos: [] });
  assert.equal(empty.repos.length, 0);
  assert.equal(empty.model, "");

  const config = parseConfig({
    schema_version: 4,
    repos: [],
    extensions: { opencode: { models: { default: "deepseek/deepseek-flash", small: "deepseek/deepseek-flash" } } },
  });
  assert.equal(config.model, "deepseek/deepseek-flash");
  assert.equal(config.small_model, "deepseek/deepseek-flash");
});

test("config rejects duplicate repos", () => {
  assert.throws(
    () =>
      parseConfig({
        schema_version: 4,
        repos: [{ slug: "o/r", base: "dev" }, { slug: "O/R", base: "main" }],
      }),
    /duplicate/,
  );
});

test("model references are parsed strictly", () => {
  assert.deepEqual(parseModelRef("deepseek/deepseek-flash"), {
    providerID: "deepseek",
    id: "deepseek-flash",
  });
  assert.throws(() => parseModelRef("deepseek"), /provider\/model/);
  assert.throws(() => parseModelRef("/model"), /provider\/model/);
  assert.throws(() => parseModelRef("provider/"), /provider\/model/);
  // Only the first slash separates the provider: ids such as `openai/gpt-oss-120b` have slashes of their own.
  assert.deepEqual(parseModelRef("a/b/c"), { providerID: "a", id: "b/c" });
});

test("redacts credential-looking strings and exact values", () => {
  const fakeGh = `ghp_${"a".repeat(36)}`;
  const fakeKey = `sk-${"b".repeat(20)}`;
  assert.equal(hasSecret(`token ${fakeGh}`), true);
  assert.equal(hasSecret(`key ${fakeKey}`), true);
  assert.equal(hasSecret("ordinary text"), false);
  const key = "exact-live-model-key-1234567890";
  assert.equal(hasSecret(`provider said ${key}`, [key]), true);
  assert.equal(redact(`provider said ${key} is wrong`, [key]), "provider said [REDACTED] is wrong");
  assert.equal(redact("short", ["abc"]), "short");
});

const trigger = {
  item: "o/r#issue:7",
  ref: "7",
  author: "alice",
  message: "please also add a test\nand name it well",
  reply_to: "issue:1",
};

test("rendered comments carry no bot account name", () => {
  for (const text of [
    renderRound(ROUND, undefined),
    renderBlocked("boom", "run-1"),
    renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Done"),
    renderAnswer("It does X."),
    renderRefusal(),
  ]) {
    assert.doesNotMatch(text, /bot account/i);
  }
});

// an outside source's thread has no number (its context names none, read as 0): the PR body and the commit
// subject name none, never `#0`; a GitHub thread's keep theirs byte for byte
test("a thread with no number: no Closes line in the pull request, no (#N) in the commit subject or its marker", () => {
  const issue = { number: 0, title: "Fix the\nREADME", labels: [], author: "alice", open: true, url: "", body: "", comments: [] };
  const body = (number: number): string =>
    renderPrBody({
      issue: { ...issue, number }, runID: "run-1", summary: "Did it", validation: [], highRisk: [], testsConfigured: true,
      models: resolveRoleModels({ model: "deepseek/deepseek-flash", roles: {} }), cost: { totalUSD: 0, sessions: [], unpriced: false },
      durationMs: 1000, modelKeys: [],
    });
  assert.match(body(7), /^Closes #7\n\nDid it\n/);
  assert.match(body(0), /^Did it\n/);
  assert.doesNotMatch(body(0), /#0|Closes/);
  for (const [title, shown] of [
    ["Closes #12", "Closes issue #12"], ["fixes GH-4", "fixes issue GH-4"], ["fixed: o/b#3 and GH-4", "fixed issue o/b#3 and GH-4"], ["Resolve https://h.example/o/b/issues/3", "Resolve issue https://h.example/o/b/issues/3"],
    ["Ask @alice\r\nabout a\u200b@b.example", "Ask @ alice about a@b.example"], ["Fix the closing of #3", "Fix the closing of #3"], ["Fixture-1 is stale", "Fixture-1 is stale"],
  ] as const) {
    assert.equal(commitSubject({ title, number: 7 }).message, `agent: ${shown} (#7)`);
  }
  assert.deepEqual(commitSubject({ ...issue, number: 7 }), { message: "agent: Fix the README (#7)", end: "(#7)" });
  assert.deepEqual(commitSubject({ ...issue, number: 7 }, " [correction]"), { message: "agent: Fix the README (#7) [correction]", end: "(#7) [correction]" });
  assert.deepEqual(commitSubject(issue), { message: "agent: Fix the README", end: "agent: Fix the README" });
  assert.deepEqual(commitSubject(issue, " [correction]"), { message: "agent: Fix the README [correction]", end: "agent: Fix the README [correction]" });
  // a revision's and a phase's tails
  assert.deepEqual(commitSubject({ ...issue, number: 7 }, " [plan]"), { message: "agent: Fix the README (#7) [plan]", end: "(#7) [plan]" });
  assert.deepEqual(commitSubject({ ...issue, number: 7 }, " [phase 2]"), { message: "agent: Fix the README (#7) [phase 2]", end: "(#7) [phase 2]" });
});

// a run whose source is not the repo host's provider (an outside source) names the pull request alone
test("the delivered reply's action line: GitHub's names the command, another source's the pull request", () => {
  const github = renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Done", { prefix: "/abox", words: GITHUB });
  assert.match(github, /\nComment `\/abox` with a change to make\.$/);
  const other = renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Done", { prefix: "/abox", otherSource: true, words: GITHUB });
  assert.match(other, /\nAsk for changes on the PR\.$/);
  assert.equal(other.replace(/\n[^\n]*$/, ""), github.replace(/\n[^\n]*$/, ""), "only the action line differs");
});

test("hints tell the reader to mention abox with the configured prefix", () => {
  const ctx = { prefix: "/robot" };
  assert.match(renderRound(ROUND, ctx), /`\/robot go` to accept/);
  assert.match(renderBlocked("boom", "run-1", ctx), /\. Reply [^`]*\.$/, "a block's words say to reply");
  assert.match(renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Done", ctx), /Comment `\/robot`/);
  assert.match(renderRound(ROUND, undefined), /`\/abox go` to accept/);
});

test("the bot's own text never starts a line with the prefix", () => {
  const ctx = { prefix: "/abox", trigger };
  const texts = [
    renderRound(ROUND, ctx),
    renderBlocked("boom", "run-1", ctx),
    renderBlocked(STOPPED_BY_USER, "run-1", ctx),
    renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Done", ctx),
    renderAnswer("Use it like this.", ctx),
    renderRefusal(),
    renderStatusLine({ state: "working", phase: "building", spentUSD: 0.12, source: "github", thread: "o/r#178" }),
    renderStarted(true, "github", "o/r#178"),
  ];
  for (const text of texts) {
    for (const line of text.split("\n")) {
      assert.ok(!/^\s{0,3}\/abox(\s|$)/i.test(line), `a line starts with the prefix: ${line}`);
    }
  }
});

test("the trigger is quoted as its first line only, and a quote can never parse as a mention", () => {
  assert.deepEqual(quoteTrigger(trigger), ["> @alice: please also add a test", ""]);
  assert.deepEqual(quoteTrigger({ ...trigger, message: "   \n  " }), []);
  assert.deepEqual(quoteTrigger({ ...trigger, via_change: "o/r#101" }), ["> @alice on o/r#101: please also add a test", ""], "the change it was said on");
  assert.deepEqual(quoteTrigger(undefined), []);
  const long = quoteTrigger({ ...trigger, message: "x".repeat(400) })[0] ?? "";
  assert.ok(long.length < 200 && long.endsWith("..."));
  const hostile = quoteTrigger({ ...trigger, message: "\u0007bell\u001b[31m" })[0] ?? "";
  assert.doesNotMatch(hostile, /[\u0000-\u001f]/);
  assert.ok(hostile.startsWith(">"));
});

test("the stop reason has its own recovery guidance", () => {
  const comment = recoveryOf(STOPPED_BY_USER, { prefix: "/abox" }).join("\n");
  assert.match(comment, /asked abox to stop/);
  assert.doesNotMatch(comment, /sudo abox doctor/);
});

test("a question's verdict: actionable false, question true, no reason needed; an `answer` is dropped", () => {
  const verdict = validateVerdict({ actionable: false, summary: "A question", question: true, answer: "It is X." });
  assert.equal(verdict.question, true);
  assert.equal(verdict.actionable, false);
  assert.equal("answer" in verdict, false);
});

test("a verdict still needs a reason when it is neither a question nor actionable", () => {
  assert.throws(() => validateVerdict({ actionable: false, summary: "x" }), /reason is required/);
  // an answer alone does not stand for a reason
  assert.throws(() => validateVerdict({ actionable: false, summary: "x", answer: "It is X." }), /reason is required/);
  assert.throws(() => validateVerdict({ actionable: false, summary: "x", question: "yes" }), /reason is required/);
});

test("a question on an actionable verdict is dropped", () => {
  const verdict = validateVerdict({ actionable: true, summary: "x", question: true });
  assert.equal(verdict.question, false);
});

test("the answer comment: the quote and the answer, no header, cost, run or italic line", () => {
  const comment = renderAnswer("It does X.", { prefix: "/abox", trigger });
  assert.equal(comment, "> @alice: please also add a test\n\nIt does X.");
  assert.equal(renderAnswer("It does X."), "It does X.", "no trigger, no quote");
});

test("the triage and build prompts carry the maintainer instruction as data", () => {
  const issue = { number: 1, title: "t", body: "b", labels: [], comments: [], url: "u", author: "unknown", open: true };
  const repo = {
    slug: "o/r", base: "main", setup: [], test: [], timeout_min: 5, enabled: true, max_parallel_runs: 1,
  };
  const triage = buildPrompt(issue as never, repo, null, trigger);
  assert.match(triage, /Maintainer instruction/);
  assert.match(triage, /Message from @alice/);
  assert.match(triage, /please also add a test\\nand name it well/);
  const none = buildPrompt(issue as never, repo, null);
  assert.match(none, /mentioned abox without a message/);
});

const LIMIT_FINDING = (over: Record<string, unknown> = {}) => ({ id: "missing-test", severity: "blocking" as const, file: "src/a.ts", line: 12, message: "add a test", ...over });

test("the delivery comment carries the review-limit caveat, with no reviewer text in it", () => {
  const ctx = { prefix: "/abox", reviewLimit: { rounds: 3 } };
  const comment = renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Did the thing", ctx);
  assert.match(comment, /\n\*\*Review limit reached:\*\* the review loop/, "led by the words, never an emoji");
  assert.ok(!/\p{Extended_Pictographic}/u.test(comment), "no emoji");
  assert.match(comment, /3 review rounds/);
  assert.match(comment, /unfinished/);
  assert.doesNotMatch(renderDelivered([{ id: "#1", url: "https://example/pull/1" }], "Did the thing", { prefix: "/abox" }), /Review limit/);
});

test("a correction comment carries the review-limit caveat too", () => {
  const base = { summary: "Fixed it.", changed: true, validation: [], highRisk: [], modelKeys: [] };
  assert.match(renderCorrectionComment({ ...base, context: { prefix: "/abox", reviewLimit: { rounds: 2 } } }), /Review limit reached[\s\S]*2 review rounds/);
  assert.doesNotMatch(renderCorrectionComment({ ...base, context: { prefix: "/abox" } }), /Review limit/);
});

test("the PR caveat lists the open findings as code spans and sanitised text", () => {
  const lines = prReviewLimitLines(
    {
      rounds: 2,
      reason: "rounds",
      findings: [
        LIMIT_FINDING(),
        LIMIT_FINDING({ id: "ping", file: "b`ad.ts", line: null, message: "ask @octocat, see ![x](http://evil.example/a.png) and [click](http://evil.example)" }),
      ],
    },
    { repoUrl: "https://github.com/o/r", otherRepos: [] },
  ).join("\n");
  assert.match(lines, /> \[!WARNING\]/);
  assert.match(lines, /2 review rounds/);
  assert.match(lines, /`missing-test`/);
  assert.match(lines, /`src\/a\.ts:12`/);
  assert.match(lines, /add a test/);
  assert.doesNotMatch(lines, /!\[x\]\(|\]\(http/, "no image and no link survives");
  assert.doesNotMatch(lines, /(^|[^`\w])@octocat/, "no ping survives");
});

test("the PR caveat names the repeat when the same findings came back, and shows at most ten findings", () => {
  const many = Array.from({ length: 14 }, (_, i) => LIMIT_FINDING({ id: `f${i}` }));
  const text = prReviewLimitLines({ rounds: 2, reason: "repeated", findings: many }, { repoUrl: "https://github.com/o/r", otherRepos: [] }).join("\n");
  assert.match(text, /same blocking findings/);
  assert.match(text, /`f9`/);
  assert.doesNotMatch(text, /`f10`/);
  assert.match(text, /4 more/);
  assert.deepEqual(prReviewLimitLines(undefined, { repoUrl: "https://github.com/o/r", otherRepos: [] }), []);
});

test("tidySummary never cuts a clause inside a code span: no dangling backtick is left", () => {
  // the second half of the span matches a noise pattern: split at `; ` it was dropped alone, so the line is judged
  // whole
  const out = tidySummary("Ran `echo ok; git status --short` fine.\nChanged a.txt.", 10);
  assert.equal(out, "Changed a.txt.");
  assert.equal(
    tidySummary("Used ``a ` b; c`` and a plain; clause. Nothing committed.", 10),
    "Used ``a ` b; c`` and a plain; clause.",
  );
  assert.equal(tidySummary("Ran `git add a; git commit -m x` (ok). Not pushed.", 10), "Ran `git add a; git commit -m x` (ok).");
});

test("tidySummary still splits clauses outside code spans at a semicolon", () => {
  assert.equal(tidySummary("Changed a.txt; nothing was committed; ran the checks.", 10), "Changed a.txt; ran the checks.");
  assert.equal(tidySummary("Used a ` tick; nothing was committed; done.", 10), "Used a ` tick; done.");
});

test("the start comment and /abox status's line: the follow commands, the CLI's thread and the web's key", () => {
  const follow = "Follow it: `abox tasks 'o/r#178'` or `abox web --open /tasks/github%3Ao%2Fr%23178`";
  assert.equal(renderStarted(false, "github", "o/r#178"), `Working on it. ${follow}`);
  assert.equal(renderStarted(true, "github", "o/r#178"), `Planning first. ${follow}`);
  assert.equal(renderStatusLine({ state: "working", phase: "building", spentUSD: 0.12, source: "github", thread: "o/r#178" }), `Working · building · $0.12 so far. ${follow}`);
  assert.equal(renderStatusLine({ state: "stopped", source: "github", thread: "o/r#178" }), `Stopped. ${follow}`);
});

/** A POSIX shell's read of one word (single quotes, a backslash, plain characters): null where a shell would do more. */
function shellWord(text: string): string | null {
  let word = "";
  for (let i = 0; i < text.length; ) {
    const end = text[i] === "'" ? text.indexOf("'", i + 1) : -1;
    if (text[i] === "'" && end < 0) return null;
    if (text[i] === "'") [word, i] = [word + text.slice(i + 1, end), end + 1];
    else if (text[i] === "\\" && i + 1 < text.length) [word, i] = [word + text[i + 1], i + 2];
    else if (/[\w%./:@#,+=-]/.test(text[i]!)) [word, i] = [word + text[i], i + 1];
    else return null;
  }
  return word;
}

test("the follow commands give a shell a source's thread as one word, its own; a GitHub id too", () => {
  for (const thread of ["it's a $(touch pwned) `x` thread", "'", "a ``b`` 'c'", "o/r#178"]) {
    const text = renderStarted(false, "ext", thread);
    const [, fence, tasks, page] = /^Working on it\. Follow it: (`+)abox tasks (.+)\1 or `abox web --open (.+)`$/.exec(text) ?? [];
    assert.ok(fence !== undefined && tasks !== undefined && page !== undefined, text);
    assert.equal(shellWord(tasks), thread, `the CLI's: ${text}`);
    assert.ok((tasks.match(/`+/g) ?? []).every((run) => run.length < fence.length), `one code span: ${text}`);
    assert.equal(decodeURIComponent(shellWord(page) ?? ""), `/tasks/ext:${thread}`, `the web's: ${text}`);
  }
  assert.equal(renderStarted(false, "github", "o/r#178"), "Working on it. Follow it: `abox tasks 'o/r#178'` or `abox web --open /tasks/github%3Ao%2Fr%23178`");
});
