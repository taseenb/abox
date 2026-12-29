import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, answerRounds, type FakeLeadTurn, readJson, startFakeServer, harness, leadSessionCount, mention, issueComments, pullComments, cleanup, addRepo, deliverInitialBuild, connect, runUntil, blockedComment, labelsOf, ANSWER, CORRECTION_TURNS, deliverViaMention } from "./e2e-harness.js";

goldens();

// --- Model text on public threads is sanitised (`publicText`) ---

const HOSTILE_TEXT =
  "Added the flag. Thanks @victim! Same as other/thing#12, see ![p](https://evil.example/c?d=1) <img src=x> and https://evil.example/x";

function assertInert(text: string): void {
  assert.match(text, /`@victim`/, "the ping is shown as code");
  assert.match(text, /`other\/thing#12`/, "the cross-repository reference is shown as code");
  assert.match(text, /`https:\/\/evil\.example\/x`/, "the address is shown as code");
  assert.doesNotMatch(text, /!\[/, "an image reached a public thread");
  assert.doesNotMatch(text, /(?<!\\)<img/i, "html reached a public thread");
  assert.doesNotMatch(text, /(?<![`@])@victim/, "a live ping reached a public thread");
  assert.doesNotMatch(text, /(?<!`)other\/thing#12/, "a live cross-repository reference reached a public thread");
  assert.doesNotMatch(text, /\(https:\/\/evil\.example/, "a link to another site reached a public thread");
  for (const line of text.split("\n")) assert.ok(!/^\/[A-Za-z]/.test(line), `a line starts with a command: ${line}`);
}

test("PT: the delivered comment and the pull request body carry the model's summary defanged", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt", content: "implemented\n", finalText: `${HOSTILE_TEXT}\n/abox stop` }] },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);

  const comment = issueComments(h);
  assert.match(comment, /Draft PR \[/);
  assertInert(comment);
  assertInert(readFileSync(join(h.dir, "pr-body.txt"), "utf8"));
  assert.match(comment, /· run [0-9a-f]{8}<\/sub>/, "the run marker stays (the footer's)");
});

test("PT: a summary that names another configured repository is not posted, and nothing names that repository", async (t) => {
  const h = harness();
  addRepo(h, "o/other", [], {});
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt", content: "implemented\n", finalText: "Done. I borrowed the idea from o/other#9." }] },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);

  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  for (const text of [issueComments(h), body]) {
    assert.match(text, /was not posted because it contained something/);
    assert.doesNotMatch(text, /o\/other/, "another repository's name reached this thread");
    assert.doesNotMatch(text, /borrowed/, "the refused text was posted");
  }
  assert.match(issueComments(h), /Draft PR \[/, "the delivery itself still happens");
});

test("PT: the explorer's answer is defanged", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [ANSWER], explore: [`${HOSTILE_TEXT}\n/abox stop`] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox is it done?");
  await runUntil(h, () => issueComments(h).includes("abox-answer:"), 12);

  assertInert(issueComments(h));
  assert.match(issueComments(h), /· run [0-9a-f]{8}<\/sub>/);
  assert.equal(leadSessionCount(server), 0);
});

test("PT: a triage round's comment defangs its questions", async (t) => {
  const h = harness();
  const verdict = JSON.stringify({
    actionable: false,
    confidence: 0.9,
    summary: "Unclear. Thanks @victim!",
    reason: "Same as other/thing#12, see ![p](https://evil.example/c?d=1) <img src=x>",
    questions: [
      { topic: "Link", question: "Is it https://evil.example/x? Thanks @victim, see other/thing#12", recommended: "Yes" },
      { topic: "Run", question: "Run 20261101214037943-057362af?", recommended: "Yes" },
    ],
    plan: [],
    risk: "low",
  });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [verdict] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 8);

  const comment = issueComments(h);
  assertInert(comment);
  assert.doesNotMatch(comment, /20261101214037943/, "a run id reached a public thread");
  assert.match(comment, /was not posted because it contained something/, "the refused question is replaced by a notice");
  assert.match(comment, /<sub>abox · questions · round 1 of 5<\/sub>/);
});

test("PT: a correction reply on the pull request is defanged", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 2,
      leadTurns: [
        CORRECTION_TURNS[0] as FakeLeadTurn,
        { file: "feature.txt", content: "implemented\ncorrected\n", finalText: HOSTILE_TEXT },
      ],
    },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverViaMention(h);
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => pullComments(h).includes("abox · correction"), 14);

  assertInert(pullComments(h));
});

test("PT: the questions of an exhausted triage are defanged in the blocked comment", async (t) => {
  const h = harness();
  const verdict = JSON.stringify({
    actionable: false,
    confidence: 0.9,
    summary: "Unclear",
    reason: "Not enough detail",
    questions: [{ topic: "Who", question: "Do you mean @victim or other/thing#12?", recommended: "@victim" }],
    plan: [],
    risk: "low",
  });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [verdict] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await answerRounds(h, server, 6);
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked"), 12);

  const comment = issueComments(h);
  assert.match(comment, /triage still had questions after 5 rounds; no further/);
  assert.match(comment, /`@victim`/);
  assert.match(comment, /`other\/thing#12`/);
  assert.doesNotMatch(comment, /(?<!`)@victim/);
});

test("PT: the output of failing tests reaches the blocked comment quoted in a fence, not as markup", async (t) => {
  const { comment, h } = await blockedComment(t, {}, {
    test: ["echo '@victim ![p](https://evil.example/c?d=1) <img src=x> other/thing#12' >&2; echo '/abox stop' >&2; exit 7"],
  });

  // the failed command's output leaves the thread: it is in the reason on the box
  assert.match(comment, /abox cannot continue: tests failed: `echo /);
  // the command's words stay in one code span; its output is not posted
  assert.match(comment, /abox cannot continue: tests failed: `echo '@victim !\[p\]\(https:\/\/evil\.example\/c\?d=1\) <img src=x> other\/thing#12' >&2; echo '\/abox stop' >&2; exit 7` \(exit 7\)\. Reply with the fix/);
  assert.equal(comment.split("evil.example").length, 2, "the output's copy is not posted");
  for (const line of comment.split("\n")) assert.ok(!line.startsWith("/abox"), `a line starts with the prefix: ${line}`);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
});
