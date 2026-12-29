/**
 * The lead asks the people end to end: agentd over the fake OpenCode server, whose adapter is scripted
 * (`e2e-handoff.ts`) to report the build's first lead session, once its turn ended, with accepted `ask_people` questions
 * and a handoff. The run ends waiting on answers: the round is posted as a new comment, the thread is `agent:waiting`,
 * no change is opened. `/abox 1 yes, 2: b` answers both; the task resumes from the kept work, the next session's first
 * prompt holds the answers above the handoff, and the run delivers.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import type { Handoff, Question } from "../../contracts/agent-harness@1/types.js";
import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, issueComments, labelsOf, triageSessionCount, VERDICT, reactions, startBuilding, addIssue, deliveredPrs, setPullState, labelsOf as labels, runAgentd } from "./e2e-harness.js";

goldens();

const prs = (h: { dir: string }): unknown[] => readJson<unknown[]>(join(h.dir, "prs.json"), []);

const HANDOFF: Handoff = { goal: "Create the feature files.", done: ["part 1"], next: ["part 2"], findings: ["the first session's finding"] };
const QUESTIONS: Question[] = [
  { topic: "File name", question: "Should the feature live in feature.txt?", recommended: "Yes, feature.txt" },
  { topic: "Style", question: "Plain text or Markdown?", recommended: "Plain text", options: ["Plain text", "Markdown"] },
];

test("ASK1: a lead's questions end the run waiting on answers; a reply answers them and the task resumes and delivers", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt" }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  // the first lead session asks and hands off once its turn ended; the second finishes
  const first = (id: string, state: string): boolean => leads()[0] === id && state !== "busy";
  h.opencode.questions = (session) => (first(session.id, session.state) ? QUESTIONS : null);
  h.opencode.handoff = (session) => (first(session.id, session.state) ? HANDOFF : null);
  connect(h, server);
  mention(h, 1, "/abox");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && issueComments(h).includes("<sub>abox · questions · round 1 of 5</sub>"), 60);

  assert.equal(h.opencode.handoffs?.get(leads()[0]!)?.rounds, 5, "the lead was told the rounds left");
  assert.equal(currentState(h).active, null, "the slot is released");
  assert.equal(prs(h).length, 0, "nothing pushed");
  assert.deepEqual([task().on, task().round?.open], ["answers", [1, 2]]);
  assert.ok(Array.isArray(task().kept) && task().kept.length === 1, "the work is kept");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 30);
  const comments = issueComments(h);
  assert.match(comments, /1\. \*\*File name\*\*: Should the feature live in feature\.txt\? → \*Recommended: Yes, feature\.txt\*/);
  assert.match(comments, /- b\) Markdown/);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "paused")?.reason, "answers");

  mention(h, 1, "/abox 1 yes, 2: b");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 60);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the resume ran no triage");
  const second = String(server.prompts.find((prompt) => prompt.sessionID === leads()[1] && prompt.kind === "start")?.text ?? "");
  assert.match(second, /^\[abox · task \S+ · session 2 of 50\]/);
  assert.match(second, /## Answers to your questions\n\nThe people answered the questions you asked\./);
  assert.match(second, /1\. File name: Should the feature live in feature\.txt\?\n {3}Answer: Yes, feature\.txt/);
  assert.match(second, /2\. Style: Plain text or Markdown\?\n {3}Answer: Markdown/);
  assert.ok(second.indexOf("## Answers to your questions") < second.indexOf("the first session's finding"), "the answers above the handoff");
  assert.equal(prs(h).length, 1, "delivered");
});

// Triage asks the same way: a vague issue's verdict is a round; a numbered reply answers it and
// triage runs again with the decisions in its prompt; a second round's `/abox go` takes its recommendation; the run builds.
const VAGUE = JSON.stringify({
  actionable: false, confidence: 0.9, summary: "Vague", reason: "", plan: [], risk: "low",
  questions: [
    { topic: "Content", question: "What should feature.txt contain?", recommended: "The word implemented" },
    { topic: "Style", question: "Plain text or Markdown?", recommended: "Plain text", options: ["Markdown"] },
  ],
});
const VAGUER = JSON.stringify({
  actionable: false, confidence: 0.9, summary: "Still vague", reason: "", plan: [], risk: "low",
  questions: [{ topic: "Newline", question: "End the file with a newline?", recommended: "Yes, one newline" }],
});

test("ASK2: triage asks in rounds: a reply answers round 1, go answers round 2, each re-triage reads the decisions, the run builds", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [VAGUE, VAGUER, VERDICT] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && currentState(h).active === null, 12);
  assert.deepEqual([task().on, task().round?.n, task().round?.by, task().round?.open], ["answers", 1, "triage", [1, 2]]);
  assert.match(issueComments(h), /1\. \*\*Content\*\*: What should feature\.txt contain\? → \*Recommended: The word implemented\*\n2\. \*\*Style\*\*: Plain text or Markdown\? → \*Recommended: Plain text\*\n {3}- a\) Markdown[\s\S]*<sub>abox · questions · round 1 of 5<\/sub>/);

  mention(h, 1, "/abox 1 yes, 2: Markdown, with a title");
  await runUntil(h, () => triageSessionCount(server) === 2 && currentState(h).active === null && task().round?.n === 2, 14);
  const triages = (): string[] => server.prompts.filter((prompt) => prompt.agent === "triage").map((prompt) => String(prompt.text));
  assert.match(triages()[1] ?? "", /## Decisions[\s\S]*\n1\. Content: The word implemented\n2\. Style: Markdown, with a title\n/);
  assert.match(issueComments(h), /3\. \*\*Newline\*\*: End the file with a newline\?[\s\S]*<sub>abox · questions · round 2 of 5<\/sub>/);

  mention(h, 1, "/abox go");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 30);
  assert.match(triages()[2] ?? "", /\n3\. Newline: Yes, one newline\n/);
  assert.equal(triageSessionCount(server), 3);
  assert.equal(prs(h).length, 1, "built and delivered");
});

// An engaged thread is a conversation: a plain reply (no `/abox`) answers triage's round once the
// debounce passed (short tuning), the 👀 on it; triage runs again with the decisions and the run builds.
test("ASK3: a plain reply answers a round after the debounce; the task re-triages and delivers", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [VAGUE, VERDICT] });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  connect(h, server);
  mention(h, 1, "/abox");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && currentState(h).active === null, 12);

  const reply = mention(h, 1, "1 yes\n2: Markdown, with a title", { seed: false });
  await runUntil(h, () => triageSessionCount(server) === 2, 20);
  const triages = server.prompts.filter((prompt) => prompt.agent === "triage").map((prompt) => String(prompt.text));
  assert.match(triages[1] ?? "", /## Decisions[\s\S]*\n1\. Content: The word implemented\n2\. Style: Markdown, with a title\n/);
  assert.ok(reactions(h).some((line) => line.includes(String(reply.id))), "the 👀 on the reply");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 30);
  assert.equal(prs(h).length, 1, "built and delivered");
});

// A plain message on a working run goes to the interpreter (the e2e fake's default: a steer), then
// to the session as a steer.
test("ASK4: a plain message during a build steers the run", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 8 });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  mention(h, 1, "please keep the public API stable", { seed: false });
  await runUntil(h, () => server.steerAttempts.some((attempt) => /keep the public API stable/.test(String(attempt.text))), 10);
  assert.equal(server.steerAttempts.length, 1);
});

// One slot, another task's run in flight: the discovery's whole pass still
// runs at its cadence, so a review task whose change merged ends then, not when the slot frees.
test("STALE1: with one slot busy, a review task's merged change ends it at the next pass", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 8 });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 1, "/abox");
  await runUntil(h, () => deliveredPrs(h) >= 1 && currentState(h).active === null, 30);
  assert.equal(labels(h, 1).has("agent:review"), true);
  mention(h, 2, "/abox");
  await startBuilding(h);
  setPullState(h, 101, "MERGED");
  await runAgentd(h.env, ["--once"]);
  assert.equal(currentState(h).active?.thread, "o/r#2", "the other run is still in flight");
  assert.equal(labels(h, 1).has("agent:review"), false, "the review task ended");
  assert.notEqual((currentState(h).threads as Record<string, Record<string, unknown>>)["github:o/r#1"]?.state, "review");
});
