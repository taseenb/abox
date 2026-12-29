import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { actorOf, blockHead, classifyBlock, recoveryOf, reviewLimitReason, noChangesReason, STOPPED_BY_USER, type BlockClass } from "../src/run/blockclass.js";
import { renderBlocked } from "../src/run/comments.js";
import { quotedBlock } from "../src/safetext.js";
import { CORE_PROTECTED, isGuardedPath, protectedList } from "../src/run/policy.js";
import { HELD_GONE } from "../src/run/held.js";
import { budgetBlockReason } from "../src/budgets.js";
import { hasSecret } from "../src/util.js";

// Provider failures reach a blocked run as `session failed: <idle error>` (OpenCode's `lastIdleError`,
// `<type> (HTTP <status>): <message>`, extensions/opencode/test/session-reads.test.ts): the providers' documented messages and one real OpenCode shape
// (`provider.free-limit`).
const failed = (idle: string): string => `session failed: ${idle}`;

const CLASSES: Array<[string, string, BlockClass]> = [
  ["DeepSeek 401", failed("APIError (HTTP 401): Authentication Fails (no such user)"), "provider-auth"],
  ["DeepSeek bad key", failed("APIError (HTTP 401): Authentication Fails, Your api key: ****a1b2 is invalid"), "provider-auth"],
  ["OpenAI", failed("APIError (HTTP 401): Incorrect API key provided: sk-proj-********a1b2."), "provider-auth"],
  ["Anthropic", failed("APIError (HTTP 401): invalid x-api-key"), "provider-auth"],
  ["no status", failed("provider.auth: invalid api key"), "provider-auth"],
  // A 429 that says "quota" is a balance, not a rate limit.
  ["DeepSeek 402", failed("APIError (HTTP 402): Insufficient Balance"), "provider-quota"],
  ["OpenAI quota on a 429", failed("APIError (HTTP 429): You exceeded your current quota, please check your plan and billing details."), "provider-quota"],
  ["Anthropic credits", failed("APIError (HTTP 400): Your credit balance is too low to access the Anthropic API."), "provider-quota"],
  ["captured free limit", failed("provider.free-limit: Free usage limit reached"), "provider-quota"],
  ["Z.AI no balance", failed("provider.quota (HTTP 429): Insufficient balance or no resource package. Please recharge."), "provider-quota"],
  ["Z.AI without the first words", failed("APIError (HTTP 429): no resource package, please recharge"), "provider-quota"],
  ["DeepSeek 429", failed("APIError (HTTP 429): Rate Limit Reached"), "provider-rate-limit"],
  ["OpenAI rate limit", failed("APIError (HTTP 429): Rate limit reached for the model on tokens per min (TPM)."), "provider-rate-limit"],
  ["Anthropic", failed("APIError (HTTP 429): rate_limit_error"), "provider-rate-limit"],
  ["too many requests", failed("UnknownError: Too Many Requests"), "provider-rate-limit"],
  ["DeepSeek 503", failed("APIError (HTTP 503): Server Overloaded"), "provider-unavailable"],
  ["Anthropic 529", failed("APIError (HTTP 529): Overloaded"), "provider-unavailable"],
  ["unknown error", failed("UnknownError: something odd happened"), "other"],
  ["the word rate alone", failed("ToolError: could not generate the rates table"), "other"],
  ["a number that is not a status", failed("ToolError: edited 402 files"), "other"],
  ["stopped", STOPPED_BY_USER, "stopped"],
  ["run budget", budgetBlockReason({ kind: "run", spentUSD: 2.5, limitUSD: 2 }, "/abox"), "budget-run"],
  ["day budget", budgetBlockReason({ kind: "day", spentUSD: 15.1, limitUSD: 15 }, "/abox"), "budget-day"],
  ["timeout", "timed out after 30 minutes", "timeout"],
  ["unreachable", "timed out while the OpenCode server was unreachable", "timeout"],
  ["whole-run limit", "timed out: the run took longer than limits.max_run_min (30 min) since it started at 2026-11-22T11:00:00.000Z", "timeout"],
  ["stalled", "the run stalled: no agent activity in its building turn since 2026-11-22T12:07:00.000Z (limits.stall_min is 10 min)", "stalled"],
  ["stalled, the nudge refused", "the run stalled: no agent activity in its triaging turn since its start (limits.stall_min is 10 min); the nudge could not be sent: HTTP 500", "stalled"],
  ["permission", "permission request rejected (abox runs headless): edit:/etc/hosts", "permission"],
  ["no changes", "no changes in the working tree", "no-changes"],
  ["held change gone", `Nothing was pushed.\n\no/r: ${HELD_GONE}`, "workspace"],
  ["secret", "the diff or summary contains a credential-looking value", "secret"],
  ["push", "push failed: remote: Permission to o/r.git denied", "push"],
  ["commit", "commit failed: nothing to commit", "push"],
  ["pull request", "the branch was pushed but the draft change could not be created: HTTP 422", "push"],
  ["delivery", "delivery failed: gh pr create failed", "push"],
  ["tests", "tests failed: `npm test` (exit 1)\n\nFAIL expected 401 got 200 (rate limit, quota exceeded)", "tests"],
  ["setup", "setup failed: `npm ci` (exit 127)", "setup"],
  ["workspace", "could not start triage: checkout failed", "workspace"],
  ["review limit", reviewLimitReason(2, "tests failed: `npm test` (exit 1)\n\nFAIL expected 401 got 200"), "review-limit"],
  ["review limit after a setup failure", reviewLimitReason(3, "setup failed: `npm ci` (exit 127)"), "review-limit"],
  ["anything else", "the OpenCode session no longer exists", "other"],
  // a project's: its member's own reason, past `Nothing was pushed.` and the member's name
  ["a project's member, nothing pushed", "Nothing was pushed.\n\no/site: tests failed: `npm test` (exit 1)\n\nFAIL", "tests"],
  ["a project's member, once a push started", "o/site: push failed: remote: denied\n\no/r: pushed to agent/x", "push"],
  ["a project's own words", "Nothing was pushed.\n\nThe branch `agent/x` does not name o/r, the task's origin. So no draft change is opened in o/site.", "other"],
  // triage out of rounds: a person answers; a box that asks none is the admin's setting
  ["triage's questions", "triage still had questions after 5 rounds; no further automatic triage will run.", "questions"],
  ["a box that asks none", "triage had questions, and this box asks none (limits.max_question_rounds is 0); no further automatic triage will run.\n\n**Questions**\n- Scope: which file?", "other"],
];

test("every blocked reason falls into one class, provider failures by status and message", () => {
  for (const [name, reason, expected] of CLASSES) {
    assert.equal(classifyBlock(reason), expected, name);
  }
});

test("a provider message inside test output never turns a test failure into a provider failure", () => {
  const reason = "tests failed: `curl api` (exit 22)\n\nHTTP 401 Unauthorized, Insufficient Balance, 429 Rate Limit Reached";
  assert.equal(classifyBlock(reason), "tests");
});

const CTX = {
  prefix: "/abox",
  stage: "build",
  models: { label: "Models", value: "triage `a/flash`, lead `a/pro`" },
  cost: { runUSD: 0.4321, unpriced: false, limitUSD: 2 },
};

test("a blocked comment is one line: the reason's first line and who acts, a class each", () => {
  const actors = { person: /Reply with the fix or a decision, and abox tries again\.$/, admin: /An admin can see the steps: `abox history 1a2b3c4d`\. Reply once it is fixed\.$/, retry: /Reply to try again\.$/ };
  for (const [name, reason, cls] of CLASSES) {
    const comment = renderBlocked(reason, "20261219T000000000Z-1a2b3c4d", CTX);
    assert.ok(!comment.includes("\n"), name);
    assert.ok(comment.startsWith("abox cannot continue: "), name);
    assert.match(comment, cls === "questions" ? /Reply with the answers, and abox tries again\.$/ : actors[actorOf(cls)], name);
    assert.doesNotMatch(comment, /\*\*(Reason|Cost|Run)|🤖/, name);
  }
  assert.equal(actorOf("tests"), "person");
  assert.equal(actorOf("push"), "admin");
  assert.equal(actorOf("stalled"), "retry");
  // the first line alone, at most 200 characters, one period
  assert.equal(renderBlocked("tests failed: `npm test` (exit 1)\n\nFAIL", "r", CTX), "abox cannot continue: tests failed: `npm test` (exit 1). Reply with the fix or a decision, and abox tries again.");
  assert.match(renderBlocked("The plan was not written. abox found no file.", "r", CTX), /^abox cannot continue: The plan was not written\. abox found no file\. Reply/);
  const long = renderBlocked(`session failed: ${"x".repeat(400)}`, "r", CTX);
  assert.ok(long.length < 200 + 120, `${long.length}`);
});

test("a reason past 200 characters is cut at a space, a link whole or gone, no code span left open; a shorter one is kept as it is", () => {
  const head = (reason: string): string => renderBlocked(reason, "r", CTX).replace(/ (Reply|An admin) .*$/u, "");
  const ticks = (text: string): number => text.split("`").length - 1;
  const lead = "the session could not start: Claude's usage limit is reached for this account, its monthly credit is spent, and no session starts until more credit is added on the billing page";
  const link = "`https://claude.ai/settings/billing`";
  for (const reason of [`${lead} ${link} by an admin.`, `${lead} \`open https://claude.ai/settings/billing to add it\`.`]) {
    const at = reason.indexOf("`");
    assert.ok(at < 197 && reason.indexOf("`", at + 1) > 197, "the code span crosses 197");
    const said = head(reason);
    assert.equal(said, `abox cannot continue: ${lead}...`, said);
    assert.ok(!/claude\.ai\/settings\/(?!billing`)/u.test(said) && ticks(said) % 2 === 0, said);
  }
  // 200 characters or fewer: whole; no space at or past 120: cut at 197
  const whole = `${lead.slice(0, 200 - link.length - 2)} ${link}.`;
  assert.equal(whole.length, 200);
  assert.equal(head(whole), `abox cannot continue: ${whole}`);
  assert.equal(head("x".repeat(250)), `abox cannot continue: ${"x".repeat(197)}...`);
  assert.equal(head(`session failed: ${"x".repeat(250)}`), `abox cannot continue: session failed: ${"x".repeat(197 - 16)}...`);
});

test("each class says what to do about it, on the box (recoveryOf)", () => {
  const advice = (reason: string): string => recoveryOf(reason, CTX).join("\n");
  for (const [name, reason] of CLASSES) {
    const steps = recoveryOf(reason, CTX);
    assert.ok(steps.length > 0 && steps.every((line) => line.trim() !== "" && !line.includes("\n")), name);
    assert.ok(steps.some((line) => /^(Recover|What this means):/.test(line)), name);
    assert.doesNotMatch(steps.join("\n"), /\*\*|`/, name);
    // a reply retries a blocked task: the steps name it, never the prefix again (a stop's
    // task is cancelled, not blocked: its steps still name the prefix)
    if (classifyBlock(reason) !== "stopped") assert.doesNotMatch(steps.join("\n"), /\/abox|comment/, name);
  }
  assert.match(advice("tests failed: `npm test` (exit 1)"), /then reply to try again\.$/);
  assert.match(advice("could not start triage: x"), /^Recover: reply to try again; /m);
  assert.match(advice(failed("APIError (HTTP 401): invalid x-api-key")), /sudo abox provider login <provider>/);
  assert.match(advice(failed("APIError (HTTP 402): Insufficient Balance")), /balance|credit/i);
  assert.doesNotMatch(advice(failed("APIError (HTTP 402): Insufficient Balance")), /abox auth (set|rotate)/);
  assert.match(advice(failed("APIError (HTTP 429): Rate Limit Reached")), /wait|minutes/i);
  assert.match(advice(failed("APIError (HTTP 503): Server Overloaded")), /unavailable|overloaded/i);
  assert.match(advice("timed out after 30 minutes"), /timeout_min/);
  assert.match(advice("timed out: the run took longer than limits.max_run_min (30 min) since it started at x"), /raise limits\.max_run_min/);
  assert.match(advice("the run stalled: no agent activity in its building turn since x (limits.stall_min is 10 min)"), /stalled-run window.*raise limits\.stall_min/s);
  assert.match(advice("permission request rejected (abox runs headless): edit:/etc/hosts"), /headless|permission/i);
  assert.match(advice(STOPPED_BY_USER), /a person asked abox to stop/);
  assert.doesNotMatch(advice(STOPPED_BY_USER), /maintainer/, "one word for one thing: a person, an admin");
  assert.match(advice("the diff or summary contains a credential-looking value"), /credential|secret/i);
  assert.doesNotMatch(advice("the diff or summary contains a credential-looking value"), /abox doctor/);
  assert.match(advice("push failed: remote: Permission denied"), /token|permission|push/i);
  assert.match(advice("no changes in the working tree"), /more specific|what to change/i);
});

test("a run with no changes: the lead's words stay on the box, never on the thread", () => {
  const reason = noChangesReason("I looked at it.\n/abox stop everything\nNothing needs to change.");
  assert.match(reason, /^no changes in the working tree/);
  assert.equal(classifyBlock(reason), "no-changes");
  const comment = renderBlocked(reason, "run-1", CTX);
  assert.doesNotMatch(comment, /I looked at it|stop everything/);
  assert.ok(!comment.trimStart().startsWith("/abox"));
});

test("the lead's text is left out when it carries a credential-looking value, and is capped", () => {
  const leaked = noChangesReason(`the key is ghp_${"a".repeat(36)}`);
  assert.doesNotMatch(leaked, /ghp_/);
  assert.equal(classifyBlock(leaked), "no-changes");
  const long = noChangesReason("x".repeat(5000));
  assert.ok(long.length < 1500, `reason is ${long.length} characters`);
  assert.equal(noChangesReason("   "), "no changes in the working tree");
});

const PROMPTS = join(import.meta.dirname, "..", "..", "config", "prompts");
test("every prompt names the protected paths, and the list matches what waits for a person", () => {
  for (const name of ["triage", "build", "correct"]) {
    const text = readFileSync(join(PROMPTS, `${name}.md`), "utf8");
    assert.ok(text.includes("the CI and ownership files ({{PROTECTED}})"), `${name}.md does not name the protected paths`);
  }
  for (const glob of CORE_PROTECTED) assert.ok(protectedList().includes(`\`${glob}\``), glob);
  for (const file of [".github/workflows/ci.yml", ".github/actions/x/action.yml", "CODEOWNERS", ".github/CODEOWNERS", ".gitlab-ci.yml"]) {
    assert.ok(isGuardedPath(file), file);
  }
  assert.equal(isGuardedPath("docs/CODEOWNERS.md"), false);
});

test("the prompts let a task change those files when it asks, name them, and say that a person approves", () => {
  const triage = readFileSync(join(PROMPTS, "triage.md"), "utf8").replace(/\s+/g, " ");
  assert.match(triage, /An issue that asks for such a change is actionable like any other/);
  for (const name of ["build", "correct"]) {
    const text = readFileSync(join(PROMPTS, `${name}.md`), "utf8").replace(/\s+/g, " ");
    assert.match(text, /only when the task asks for it, and name each one in your summary: a person has to approve/, name);
  }
});

test("the agent's text is quoted inside a code fence, so pings, links, images and references stay inert", () => {
  const text = "@victim see other/thing#12 and ![p](https://evil.example/c?d=1) <img src=x> and ```` four ticks";
  const reason = noChangesReason(text);
  const lines = reason.split("\n");
  const fences = lines.filter((line) => /^> `{3,}$/.test(line));
  assert.equal(fences.length, 2, reason);
  const fence = (fences[0] ?? "").slice(2);
  assert.ok(fence.length >= 5, "the fence must be longer than any run of backticks in the text");
  assert.equal(lines.indexOf(`> ${fence}`) < lines.findIndex((line) => line.includes("@victim")), true, "the text starts after the fence opens");
  assert.equal(lines.lastIndexOf(`> ${fence}`), lines.length - 1, "the fence closes last");
  assert.ok(lines.slice(1).every((line) => line === "" || line.startsWith("> ") || line === "What the agent said:"), reason);
});

test("the agent's text is left out when it names another repository, a run id, or hides in control characters", () => {
  const others = ["o/private-tool", "Team/Secret"];
  for (const text of [
    "I read o/private-tool and found nothing",
    "the sibling is team/secret",
    "the other run was 20261101214037943-057362af",
  ]) {
    const reason = noChangesReason(text, others);
    assert.equal(reason, "no changes in the working tree", text);
  }
  assert.match(noChangesReason("nothing to change in this repository", others), /> nothing to change in this repository/);
  const quoted = noChangesReason("a\u009bb\u202ec\u200bd\u001be");
  assert.match(quoted, /> abcde$/m);
});

test("hasSecret knows the common credential shapes beyond GitHub and sk- tokens", () => {
  // assembled here so the secrets guard does not flag this file
  const samples = [
    `AKIA${"A".repeat(16)}`,
    `xoxb-${"1".repeat(12)}-${"a".repeat(12)}`,
    `AIza${"b".repeat(35)}`,
    "-----BEGIN " + "RSA PRIVATE KEY-----",
    "-----BEGIN " + "PRIVATE KEY-----",
  ];
  for (const sample of samples) assert.equal(hasSecret(`the value is ${sample}`), true, sample);
  assert.equal(hasSecret("AKIA is a prefix, and a public key block is not a private one: -----BEGIN PUBLIC KEY-----"), false);
});

// this repository, and one more the thread must never name
const SCOPED = { prefix: "/abox", scope: { repoUrl: "https://github.com/o/r", otherRepos: ["o/private-tool"] } };

test("a failed command's output leaves the thread; the reason's first line is masked", () => {
  const output = ["@victim ![p](https://evil.example/c?d=1)", "/abox stop", `token ghp_${"a".repeat(36)}`, "o/private-tool"].join("\n");
  const comment = renderBlocked(`tests failed: \`npm test\` (exit 1)\n\n${output}`, "run-1", SCOPED);
  assert.equal(comment, "abox cannot continue: tests failed: `npm test` (exit 1). Reply with the fix or a decision, and abox tries again.");
  const refused = renderBlocked("push failed: the host refused .github/workflows/@victim.yml", "run-1", SCOPED);
  assert.match(refused, /`@victim`/);
  assert.doesNotMatch(refused, /(?<!`)@victim/);
  const named = renderBlocked("push failed: cannot reach o/private-tool or run 20261101214037943-057362af", "run-1", SCOPED);
  assert.doesNotMatch(named, /private-tool|20261101214037943/);
  assert.match(named, /^abox cannot continue: its reason is on the box\. An admin/);
  assert.equal(quotedBlock("  \n ", [], { lines: 5, chars: 100 }), null);
});

test("a project's block names the member; its class and steps are the member's reason's", () => {
  const reason = "Nothing was pushed.\n\no/site: tests failed: `npm test` (exit 1)\n\nFAIL a.test";
  assert.deepEqual(blockHead(reason), { text: "o/site: tests failed: `npm test` (exit 1)\n\nFAIL a.test", own: "tests failed: `npm test` (exit 1)\n\nFAIL a.test" });
  assert.deepEqual(blockHead("tests failed: x"), { text: "tests failed: x", own: "tests failed: x" });
  assert.equal(renderBlocked(reason, "r", CTX), "abox cannot continue: o/site: tests failed: `npm test` (exit 1). Reply with the fix or a decision, and abox tries again.");
  assert.deepEqual(recoveryOf(reason, CTX), recoveryOf("tests failed: `npm test` (exit 1)", CTX));
  // once a push started the member's states follow its reason; the head is the member's line
  assert.match(renderBlocked("o/site: push failed: denied\n\no/r: pushed", "r-1a2b3c4d", CTX), /^abox cannot continue: o\/site: push failed: denied\. An admin can see the steps: `abox history 1a2b3c4d`/);
});

test("triage's open questions follow its block, masked, at most 5 lines; a box that asks none posts none", () => {
  const exhausted = (questions: string[]): string =>
    `triage still had questions after 5 rounds; no further automatic triage will run.\n\n**Questions**\n${questions.map((q) => `- ${q}`).join("\n")}`;
  const qs = (n: number): string[] => Array.from({ length: n }, (_, i) => `Q${i + 1}: which file?`);
  assert.equal(
    renderBlocked(exhausted(qs(2)), "r", CTX),
    "abox cannot continue: triage still had questions after 5 rounds; no further automatic triage will run. Reply with the answers, and abox tries again.\n\n- Q1: which file?\n- Q2: which file?",
  );
  assert.deepEqual(renderBlocked(exhausted(qs(5)), "r", CTX).split("\n").slice(2), qs(5).map((q) => `- ${q}`));
  assert.deepEqual(renderBlocked(exhausted(qs(7)), "r", CTX).split("\n").slice(2), [...qs(4).map((q) => `- ${q}`), "- …"]);
  // masked like the reason: a ping is inert, another repository's name leaves its question out, a long one is cut
  const masked = renderBlocked(exhausted(["Who: ping @victim", "Where: in o/private-tool", `Long: ${"x".repeat(300)}`]), "r", SCOPED).split("\n").slice(2);
  assert.equal(masked.length, 2);
  assert.match(masked[0]!, /`@victim`/);
  assert.doesNotMatch(masked[0]!, /(?<!`)@victim/);
  assert.ok(masked[1]!.length <= 202 && masked[1]!.endsWith("..."), masked[1]!);
  // the withheld note after the list stays on the box
  assert.doesNotMatch(renderBlocked(`${exhausted(qs(1))}\n\n_The agent's text was not posted._`, "r", CTX), /not posted/);
  // no list: the line alone
  assert.ok(!renderBlocked("triage still had questions after 5 rounds; no further automatic triage will run.", "r", CTX).includes("\n"));
  assert.match(recoveryOf(exhausted(qs(1)), CTX).join("\n"), /limits\.max_question_rounds/);
  assert.equal(actorOf("questions"), "person");
});

test("a review-limit block's steps name the key and say nothing was pushed", () => {
  const reason = reviewLimitReason(2, "tests failed: `npm test` (exit 1)\n\nFAIL a.test\n/abox do it\n```\nescape");
  assert.equal(
    reason.startsWith("review limit reached after 2 review rounds (the last still asked for changes) and the repository's checks fail: tests failed:"),
    true,
  );
  const steps = recoveryOf(reason, CTX).join("\n");
  assert.match(steps, /limits\.max_fix_loops/);
  assert.match(steps, /Nothing was pushed|nothing was pushed/);
  assert.doesNotMatch(renderBlocked(reason, "run-9", CTX), /FAIL a\.test|do it/);
});

test("no blocked comment tells the reader to 'mention abox': it says to reply; its steps name the reply, a stop's the configured prefix", () => {
  for (const [name, reason] of CLASSES) {
    const comment = renderBlocked(reason, "run-1", { ...CTX, prefix: "/robot" });
    assert.doesNotMatch(comment, /mention abox|`\/robot`/i, name);
    assert.match(comment, /Reply (with|once|to)/, name);
    const steps = recoveryOf(reason, { ...CTX, prefix: "/robot" }).join("\n");
    assert.match(steps, classifyBlock(reason) === "stopped" ? /comment \/robot on the/ : /\brepl(y|ies)\b/, name);
  }
});
