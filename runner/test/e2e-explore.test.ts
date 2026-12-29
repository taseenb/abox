// The explorer end to end: issue 141's question goes from triage to the explorer,
// which answers it with no slot held and no pull request; a second question on the repository waits with its reply and
// is answered next; a plain follow-up on the done issue is answered, its close gets the notice, `/abox` reopens it.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, setIssueState, readJson, startFakeServer, harness, mention, issueComments, currentState, threadRecord, ledgerEvents, cleanup, connect, runUntil, deliveredPrs, leadSessionCount, addIssue, ANSWER } from "./e2e-harness.js";

goldens();

const MODEL = { providerID: "deepseek", id: "deepseek-flash" };

/** The comments on issue `number` as they read now. */
function commentsOn(h: { dir: string }, number: number): string[] {
  return Object.values(readJson<Record<string, { number: number; text: string }>>(join(h.dir, "comment-texts.json"), {}))
    .filter((entry) => entry.number === number)
    .map((entry) => entry.text);
}

test("X1: issue 141's question: triage hands it to the explorer, which answers it with no slot held and no pull request", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { verdicts: [ANSWER], explore: ["The first line of hello.txt is `hello`."] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox What is the first line of hello.txt? Answer the question only: no change, no pull request.");

  let answering = 0;
  await runUntil(h, () => {
    if (threadRecord(h, "o/r#1")?.explore?.state === "running") {
      answering += 1;
      assert.equal(currentState(h).active, null, "no run in flight (no slot) while the explorer answers");
    }
    return issueComments(h).includes("abox-answer:");
  }, 12);

  assert.ok(answering > 0, "the explorer ran");
  const answer = commentsOn(h, 1).find((text) => text.includes("abox-answer:")) ?? "";
  assert.match(answer, /The first line of hello\.txt is `hello`\./);
  assert.match(answer, /\n\n<sub>abox · answer · \$[0-9.]+ · run [0-9a-f]{8}<\/sub>\n\n<!-- abox-answer:/);
  assert.doesNotMatch(answer, /start work|No code change was made/);
  assert.equal(threadRecord(h, "o/r#1")?.state, "done");
  assert.equal(threadRecord(h, "o/r#1")?.explore, undefined);
  assert.equal(leadSessionCount(server), 0);
  assert.equal(deliveredPrs(h), 0);
  const verdict = ledgerEvents(h).find((event) => event.stage === "triage_verdict");
  assert.equal(verdict?.question, true);
  const finished = ledgerEvents(h).find((event) => event.stage === "explore_finished");
  assert.equal(finished?.outcome, "answered");
  assert.equal(JSON.stringify(ledgerEvents(h)).includes("hello.txt is"), false, "the ledger never holds the answer");
  // no status comment: the answer is the one word
  assert.ok(!commentsOn(h, 1).some((text) => text.startsWith("🤖 **abox** · ")), commentsOn(h, 1).join("\n---\n"));
});

test("X2: a second question on the repository waits with its reply and is answered next", async (t) => {
  const h = harness();
  addIssue(h, 2, "Another question");
  // the first answer takes a while: the second question's triage ends while it runs
  const server = await startFakeServer(MODEL, { verdicts: [ANSWER], explore: ["The first answer.", "The second answer."], explorePolls: 8 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox What is the first line of hello.txt?");
  await runUntil(h, () => threadRecord(h, "o/r#1")?.explore?.state === "running", 8);
  mention(h, 2, "/abox What is in README.md?");
  await runUntil(h, () => commentsOn(h, 2).some((text) => text.includes("abox-answer:")), 30);

  const first = commentsOn(h, 1).find((text) => text.includes("abox-answer:")) ?? "";
  const second = commentsOn(h, 2).find((text) => text.includes("abox-answer:")) ?? "";
  assert.match(first, /The first answer\./);
  assert.match(second, /The second answer\./);
  // a queued question is not told so
  assert.ok(!commentsOn(h, 2).some((text) => text.includes("answering another question")), commentsOn(h, 2).join("\n---\n"));
  assert.equal(deliveredPrs(h), 0);
});

test("X3: a follow-up question on the done issue with no prefix is answered; the close notice; `/abox …` reopens it", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { verdicts: [ANSWER], explore: ["The first line is `hello`.", "The second line is `world`."] });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox What is the first line of hello.txt?");
  await runUntil(h, () => issueComments(h).includes("abox-answer:"), 12);
  assert.equal(threadRecord(h, "o/r#1")?.state, "done");

  // a plain follow-up: the done task is engaged, its question goes to the explorer
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"question"}]}'];
  mention(h, 1, "And the second line?", { seed: false });
  await runUntil(h, () => commentsOn(h, 1).filter((text) => text.includes("abox-answer:")).length === 2, 12);
  assert.ok(commentsOn(h, 1).some((text) => /The second line is `world`\./.test(text)));

  // the issue closes: it is followed no more, and nothing is posted (no close notice)
  setIssueState(h, "CLOSED");
  await runUntil(h, () => threadRecord(h, "o/r#1") === undefined, 6);
  assert.doesNotMatch(issueComments(h), /is closed, so abox stopped following it/);

  // a listed person's `/abox …` reopens it and starts the task through triage
  mention(h, 1, "/abox add a test");
  await runUntil(h, () => ledgerEvents(h).filter((event) => event.stage === "triage_started").length === 2, 8);
  assert.match(readFileSync(join(h.dir, "reopened.txt"), "utf8"), /^1 OPEN$/m);
  assert.doesNotMatch(issueComments(h), /abox-closed:/, "no close notice");
});
