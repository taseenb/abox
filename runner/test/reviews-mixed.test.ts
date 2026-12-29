// A reviewer session that mixes the two shapes: its first call answers inline (the
// call's own output is the round), a later follow-up to the same session runs in the background (a notice, then a
// `<background-result>` report). Each call is judged by its own evidence, so the inline round stays once the session is
// reported. Built on agent-harness@1's neutral messages: no harness's adapter.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { Message, ToolCall } from "../src/contracts.js";
import { prReviewLines } from "../src/run/build.js";
import { reviewCallsInFlight, reviewState } from "../src/run/reviews.js";

const CHILD = "ses_r";
const reply = (verdict: string, ids: string[] = []) =>
  JSON.stringify({ verdict, summary: "s", findings: ids.map((id) => ({ id, severity: "blocking", file: "a.ts", line: 1, message: "m" })) });

let next = 0;
function call(input: Record<string, unknown>, status: "completed" | "running", text: string): ToolCall {
  next += 1;
  return {
    id: `t${next}`, name: "subagent", status, title: "", input, child: CHILD, error: null,
    output: status === "completed" ? [{ type: "text", text, name: null, uri: null, mime: null }] : [],
    time: { created: next, ran: next, completed: status === "completed" ? next : null },
  };
}

function message(kind: "assistant" | "synthetic", text: string, tools: ToolCall[] = []): Message {
  next += 1;
  return {
    id: `m${next}`, session: "ses_lead", kind, role: "assistant", text, tools, time: { created: next, completed: next },
    model: null, agent: null, finish: null, tokens: null, cost: null, error: null,
  };
}

const inline = (verdict: string, ids: string[] = []) =>
  message("assistant", "", [call({ agent: "reviewer", prompt: "review" }, "completed", `<subagent sessionID="${CHILD}">\n${reply(verdict, ids)}\n</subagent>`)]);
const notice = `The subagent is working in the background (sessionID: ${CHILD}). You will receive a <background-result kind="subagent"> message when it goes idle.`;
const followUp = (input: Record<string, unknown>, text = notice) => message("assistant", "", [call({ sessionID: CHILD, prompt: "again", ...input }, "completed", text)]);
const report = (verdict: string) =>
  message("synthetic", `<background-result kind="subagent" sessionID="${CHILD}" state="completed" description="Review">\n${reply(verdict)}\n</background-result>`);

for (const [name, input] of [["the follow-up names the reviewer", { agent: "reviewer" }], ["the follow-up names only the session", {}]] as const) {
  test(`inline, then a background follow-up to the same session: two rounds, the inline one kept (${name})`, () => {
    const first = [inline("changes_requested", ["f1"])];
    assert.deepEqual([reviewState(first).rounds, reviewState(first).lastVerdict, reviewCallsInFlight(first)], [1, "changes_requested", 0]);

    // the follow-up sent, its report not in yet: the inline round stays, the follow-up is in flight
    const waiting = [...first, followUp(input)];
    assert.deepEqual([reviewState(waiting).rounds, reviewState(waiting).lastVerdict, reviewCallsInFlight(waiting)], [1, "changes_requested", 1]);

    const all = [...waiting, report("approve")];
    const state = reviewState(all);
    assert.deepEqual([state.rounds, state.lastVerdict, reviewCallsInFlight(all)], [2, "approve", 0]);
    assert.deepEqual(prReviewLines(state), ["- Review: 2 rounds, last: approved"]);
  });
}

test("the same blocking findings inline, then reported, are repeated across the two shapes", () => {
  const all = [inline("changes_requested", ["f1"]), followUp({ agent: "reviewer" }), message("synthetic",
    `<background-result kind="subagent" sessionID="${CHILD}" state="completed" description="Review">\n${reply("changes_requested", ["f1"])}\n</background-result>`)];
  const state = reviewState(all);
  assert.deepEqual([state.rounds, state.repeated], [2, true]);
});

test("a background call whose output is not the notice it knows is still no round once its report follows it", () => {
  // a harness's newer notice words: the report before the session's next call says the call ran in the background
  const all = [followUp({ agent: "reviewer" }, "Started in the background."), report("approve")];
  assert.deepEqual([reviewState(all).rounds, reviewState(all).lastVerdict], [1, "approve"]);
});

test("an inline follow-up that names only the session is a round of the reviewer's", () => {
  const all = [inline("changes_requested", ["f1"]), followUp({}, `<subagent sessionID="${CHILD}">\n${reply("approve")}\n</subagent>`)];
  assert.deepEqual([reviewState(all).rounds, reviewState(all).lastVerdict, reviewCallsInFlight(all)], [2, "approve", 0]);
});

test("a call that names another agent is never the reviewer's, even with the reviewer's session", () => {
  // a builder's call that gives the reviewer's session (an e2e fake reuses session ids): its reply is no round
  const builder = () => message("assistant", "", [call({ agent: "builder", sessionID: CHILD, prompt: "build" }, "completed", `<subagent sessionID="${CHILD}">\nDone.\n</subagent>`)]);
  const all = [builder(), inline("changes_requested", ["f1"]), builder(), inline("approve")];
  assert.deepEqual([reviewState(all).rounds, reviewState(all).lastVerdict, reviewCallsInFlight(all)], [2, "approve", 0]);
});
