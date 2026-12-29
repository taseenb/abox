// The thread interpreter end to end, its answers scripted
// (`h.opencode.interpret`; never a model): a plain message on a building task steers it; "thanks!" gets nothing and is
// recorded; "please stop" gets the suggestion alone and the run goes on; a plain review comment starts a correction,
// answered on the pull request only; a plain question during a build is answered by the explorer while
// the build goes on; a mixed batch is split; a block (tests failed) is unblocked by a plain
// reply; "thanks", "ok", a quote and a question are not.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

import type { AskRequest } from "../src/contracts.js";
import {
  goldens, startFakeServer, harness, mention, issueComments, pullComments, commentsOn, currentState, threadRecord, ledgerEvents,
  cleanup, connect, runUntil, startBuilding, deliverViaMention, CORRECTION_TURNS, labelsOf, deliveredPrs,
} from "./e2e-harness.js";

goldens();

const MODEL = { providerID: "deepseek", id: "deepseek-flash" };
const steers = (server: { prompts: Array<{ kind?: string; text?: unknown }> }): string[] =>
  server.prompts.filter((prompt) => prompt.kind === "steer").map((prompt) => String(prompt.text));

test("I1: a plain message on a building task steers it; thanks gets nothing and is recorded; please stop gets the suggestion", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { leadPolls: 10 });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);

  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 1, "please keep the public API stable", { seed: false });
  await runUntil(h, () => steers(server).some((text) => /keep the public API stable/.test(text)), 6);
  assert.equal(h.opencode.interpreted?.[0]?.purpose, "interpret");
  assert.match(String(h.opencode.interpreted?.[0]?.context), /keep the public API stable/);

  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"chatter"}]}'];
  const before = issueComments(h);
  const thanks = mention(h, 1, "thanks!", { seed: false });
  await runUntil(h, () => (threadRecord(h, "o/r#1")?.chatter?.length ?? 0) > 0, 6);
  assert.equal(threadRecord(h, "o/r#1")?.chatter?.[0]?.item.endsWith(String(thanks.id)), true);
  assert.doesNotMatch(JSON.stringify(threadRecord(h, "o/r#1")?.chatter), /thanks!/, "no text recorded");
  assert.equal(steers(server).length, 1, "chatter steers nothing");

  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer","suggest":"stop"}]}'];
  mention(h, 1, "please stop", { seed: false });
  await runUntil(h, () => issueComments(h).includes("Did you mean `/abox stop`?"), 6);
  assert.notEqual(currentState(h).active, null, "the verb is never carried out: the run goes on");
  assert.ok(!steers(server).some((text) => /please stop/.test(text)), "the suggestion alone: no steer");
  assert.equal(issueComments(h).split("Did you mean").length - before.split("Did you mean").length, 1);
  const lines = ledgerEvents(h).filter((event) => event.stage === "interpret");
  assert.deepEqual(lines.map((event) => event.intent), ["steer", "chatter", "steer"]);
  assert.ok(lines.every((event) => typeof event.model_ms === "number"), "the asks' own time");
  assert.doesNotMatch(JSON.stringify(lines), /public API|thanks|please stop/, "no message text in the ledger");
});

test("I2: a plain comment on the pull request in review starts a correction", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { leadPolls: 2, leadTurns: CORRECTION_TURNS });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  await deliverViaMention(h);
  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"correct"}]}'];
  mention(h, 101, "the error message should name the file that failed", { seed: false });
  await runUntil(h, () => currentState(h).active?.phase === "correcting", 6);
  assert.equal(currentState(h).active?.correction, true);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "interpret")?.intent, "correct");
  // asked on the pull request: its whole reply there, once; nothing on the issue
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 12);
  assert.match(pullComments(h), /<sub>abox · correction · [^<]*<\/sub>\n\n<!-- abox-delivery:/);
  assert.doesNotMatch(pullComments(h), /abox-summary:/);
  assert.doesNotMatch(commentsOn(h, 1), /abox · correction/);
});

test("I3: a plain question during a build goes to the explorer, which answers it while the build goes on", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { leadPolls: 12, explore: ["It uses the tokenizer from `src/lex.ts`."] });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  const run = currentState(h).active?.run_id;
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"question"}]}'];
  mention(h, 1, "which tokenizer does the parser use?", { seed: false });
  await runUntil(h, () => issueComments(h).includes("abox-answer:"), 12);
  assert.match(issueComments(h), /It uses the tokenizer from `src\/lex\.ts`\./);
  assert.equal(steers(server).length, 0, "the question is not a steer");
  assert.equal(currentState(h).active?.run_id, run, "the build goes on");
});

test("I4: a mixed batch on a building task is split: the steer sent, the chatter recorded, the question to the explorer", async (t) => {
  const h = harness();
  const server = await startFakeServer(MODEL, { leadPolls: 12, explore: ["The parser uses `src/lex.ts`."] });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  const run = currentState(h).active?.run_id;
  const intents: Record<string, string> = { "use tabs in the parser": "steer", "thanks!": "chatter", "which tokenizer does the parser use?": "question" };
  h.opencode.interpret = (body: AskRequest) => {
    const messages = (JSON.parse(body.context ?? "{}") as { messages: Array<{ i: number; text: string }> }).messages;
    return JSON.stringify({ messages: messages.map((message) => ({ i: message.i, intent: intents[message.text] ?? "steer" })) });
  };
  for (const text of Object.keys(intents)) mention(h, 1, text, { seed: false });
  await runUntil(h, () => issueComments(h).includes("abox-answer:") && steers(server).length > 0 && (threadRecord(h, "o/r#1")?.chatter?.length ?? 0) > 0, 12);
  assert.equal(h.opencode.interpreted?.length, 1, "one call for the batch");
  assert.deepEqual(steers(server).filter((text) => /thanks!|tokenizer/.test(text)), [], "only the steer's own text");
  assert.ok(steers(server).some((text) => /use tabs in the parser/.test(text)));
  assert.match(issueComments(h), /The parser uses `src\/lex\.ts`\./);
  assert.equal(currentState(h).active?.run_id, run, "the build goes on");
  const line = ledgerEvents(h).find((event) => event.stage === "interpret");
  assert.deepEqual(line?.intents, ["steer", "chatter", "question"]);
});

test("I5: a block is unblocked by a plain reply; thanks, ok, a quote and a question do not retry it", async (t) => {
  const h = harness({ test: ['test -f "$FAKE_GH_DIR/tests-ok"'] });
  const server = await startFakeServer(MODEL, { explore: ["The test command checks that `tests-ok` exists."] });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked"), 14);
  assert.match(issueComments(h), /abox cannot continue: tests failed: [^\n]*\. Reply with the fix or a decision, and abox tries again\./);
  const leads = (): number => server.prompts.filter((prompt) => prompt.agent === "lead").length;
  const first = leads();

  const quote = "> abox cannot continue: tests failed";
  const intents: Record<string, string> = { thanks: "chatter", ok: "chatter", [quote]: "chatter", "why did the tests fail?": "question", "the test command passes now": "steer" };
  h.opencode.interpret = (body: AskRequest) => {
    const messages = (JSON.parse(body.context ?? "{}") as { messages: Array<{ i: number; text: string }> }).messages;
    return JSON.stringify({ messages: messages.map((message) => ({ i: message.i, intent: intents[message.text] ?? "steer" })) });
  };
  for (const text of ["thanks", "ok", quote, "why did the tests fail?"]) mention(h, 1, text, { seed: false });
  await runUntil(h, () => issueComments(h).includes("abox-answer:") && (threadRecord(h, "o/r#1")?.chatter?.length ?? 0) === 3, 12);
  assert.match(issueComments(h), /The test command checks that `tests-ok` exists\./);
  assert.doesNotMatch(issueComments(h), /Did you mean|What should abox do/, "small talk posts nothing");
  assert.equal(leads(), first, "no retry");
  assert.equal(labelsOf(h, 1).has("agent:blocked"), true);

  writeFileSync(join(h.dir, "tests-ok"), "");
  mention(h, 1, "the test command passes now", { seed: false });
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  assert.match(String(server.prompts.filter((prompt) => prompt.agent === "lead")[first]?.text), /the test command passes now/, "the reply is the retry's guidance");
  assert.deepEqual(ledgerEvents(h).filter((event) => event.stage === "control").map((event) => event.verb), ["start", "retry"], "one retry, the reply's");
});
