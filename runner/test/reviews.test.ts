import assert from "node:assert/strict";
import { test } from "node:test";

import type { Message, ToolCall } from "../src/contracts.js";
import { prReviewLines } from "../src/run/build.js";
import { parseVerdict } from "../src/run/verdict.js";
import { tidySummary } from "../src/util.js";
import { limitReached, NO_REVIEW, parseReview, reviewCallsInFlight, reviewState, type ReviewState } from "../src/run/reviews.js";
import { reviewTranscript as fixture, textPart as text } from "./transcripts.js";

// agent-harness@1's messages: a subagent call is a ToolCall named `subagent` (`input.agent`, its reply in `output`).
let next = 0;
function subagent(agent: string, status: "completed" | "running" | "error", reply = ""): ToolCall {
  next += 1;
  return {
    id: `t${next}`, name: "subagent", status, title: "", input: { agent, prompt: "x" }, child: null,
    output: status === "completed" ? [text(reply)] : [],
    error: status === "error" ? { type: "x", message: "boom", status: null } : null,
    time: { created: 0, ran: null, completed: null },
  };
}

function transcript(...tools: ToolCall[]): Message[] {
  return [{
    id: "m1", session: "ses_lead", kind: "assistant", role: "assistant", text: "", tools, time: { created: 0, completed: null },
    model: null, agent: null, finish: null, tokens: null, cost: null, error: null,
  }];
}

const finding = (id: string, severity = "blocking") => ({ id, severity, file: "a.ts", line: 3, message: "m" });
const reply = (verdict: string, findings: unknown[] = []) => JSON.stringify({ verdict, summary: "s", findings });

test("parseReview: a valid approve and a valid changes_requested", () => {
  assert.equal(parseReview(reply("approve", [finding("a", "minor")])).verdict, "approve");
  const parsed = parseReview(reply("changes_requested", [finding("b"), finding("a"), finding("c", "minor")]));
  assert.equal(parsed.verdict, "changes_requested");
  assert.deepEqual(parsed.blockingIds, ["a", "b"]);
});

test("a hostile or broken model answer takes no time to read", () => {
  const spaces = " ".repeat(20_000);
  for (const [name, read] of Object.entries({
    fence: () => parseReview("```" + spaces + "x"),
    "first line": () => parseReview(`x${" ".repeat(100_000)}x`),
    verdict: () => assert.throws(() => parseVerdict(`x${" ".repeat(100_000)}x`)),
    summary: () => tidySummary("no ".repeat(40_000), 5),
  })) {
    const start = performance.now();
    read();
    const took = performance.now() - start;
    assert.ok(took < 2_000, `${name}: ${Math.round(took)} ms`);
  }
});

test("parseReview: JSON in a fence or after prose is read", () => {
  assert.equal(parseReview("Here:\n```json\n" + reply("approve") + "\n```").verdict, "approve");
  assert.equal(parseReview("done. " + reply("changes_requested", [finding("a")]) + " bye").verdict, "changes_requested");
});

test("parseReview: anything invalid is unknown, never approve", () => {
  const bad = [
    "",
    "Approve",
    "APPROVE, but fix the tests first",
    "I would APPROVE this",
    "APPROVE\n" + reply("approve", [finding("a")]), // a JSON body that is invalid is not rescued by the first line
    "{not json",
    reply("approved"),
    reply("approve", [finding("a")]), // approve with a blocking finding
    reply("changes_requested", [finding("a", "fatal")]),
    reply("changes_requested", [{ severity: "blocking" }]), // no id
    reply("changes_requested", Array.from({ length: 21 }, (_, i) => finding(`f${i}`))),
    JSON.stringify({ verdict: "approve", findings: "none" }),
    "[1,2]",
  ];
  for (const text of bad) assert.equal(parseReview(text).verdict, "unknown", text);
});

test("parseReview: unknown keys are ignored and long text is clipped", () => {
  const long = "x".repeat(900);
  const parsed = parseReview(JSON.stringify({ verdict: "approve", extra: 1, summary: long, tests: { ran: true } }));
  assert.equal(parsed.verdict, "approve");
  assert.equal(parsed.summary.length, 300);
});

test("reviewState: no transcript, no reviewer call", () => {
  assert.deepEqual(reviewState([]).rounds, 0);
  assert.equal(reviewState(transcript(subagent("builder", "completed", "done"))).rounds, 0);
});

test("reviewState: counts finished reviewer calls only", () => {
  const state = reviewState(
    transcript(
      subagent("builder", "completed"),
      subagent("reviewer", "completed", reply("changes_requested", [finding("a")])),
      subagent("builder", "completed"),
      subagent("Reviewer", "completed", reply("approve")),
      subagent("reviewer", "running"),
    ),
  );
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(state.repeated, false);
});

test("reviewState: an unparseable or failed reply is a round with verdict unknown", () => {
  const state = reviewState(
    transcript(subagent("reviewer", "completed", "APPROVE"), subagent("reviewer", "error")),
  );
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "unknown");
});

test("reviewState: the same blocking ids two rounds running are repeated", () => {
  const same = (ids: string[]) => subagent("reviewer", "completed", reply("changes_requested", ids.map((i) => finding(i))));
  assert.equal(reviewState(transcript(same(["a", "b"]), same(["b", "a"]))).repeated, true);
  assert.equal(reviewState(transcript(same(["a"]), same(["b"]))).repeated, false);
  assert.equal(reviewState(transcript(same(["a"]), subagent("reviewer", "completed", reply("approve")))).repeated, false);
});

test("reviewState: rounds with no blocking ids are never repeated", () => {
  const minorOnly = () => subagent("reviewer", "completed", reply("changes_requested", [finding("a", "minor")]));
  assert.equal(reviewState(transcript(minorOnly(), minorOnly())).repeated, false);
});

test("parseReview: a free-text verdict is read from the first line only", () => {
  assert.deepEqual(
    ["APPROVE", "**APPROVE**", "APPROVE.\n\nAll good", "<subagent sessionID=\"ses_x\" state=\"completed\">\nAPPROVE\n\nfine\n</subagent>"].map((t) => parseReview(t).verdict),
    ["approve", "approve", "approve", "approve"],
  );
  const changes = parseReview("NEEDS_CHANGES\n\nFindings:\n1. x");
  assert.equal(changes.verdict, "changes_requested");
  assert.equal(changes.source, "text");
  assert.deepEqual(changes.blockingIds, []);
  assert.equal(parseReview(reply("approve")).source, "json");
});

const reviewerRows = (f: { sessions: Array<{ agent: string | null }> }) => f.sessions.filter((s) => s.agent === "reviewer").length;
const inputOf = (call: ToolCall) => call.input as { agent?: string; sessionID?: string };
const subagentCalls = (m: Message) => m.tools.filter((call) => call.name === "subagent");

test("real transcript: two rounds, NEEDS_CHANGES then APPROVE, equal to the reviewer child rows", () => {
  const f = fixture("two-rounds");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(state.rounds, reviewerRows(f));
  let seen = 0;
  const firstOnly = f.lead.map((m) => {
    const tools = m.tools.filter((call) => {
      if (call.name !== "subagent") return true;
      const agent = inputOf(call).agent;
      if (agent === "reviewer") seen += 1;
      return seen <= 1 || agent !== "reviewer";
    });
    return { ...m, tools };
  });
  const afterFirst = firstOnly.slice(0, firstOnly.findIndex((m) => subagentCalls(m).some((call) => inputOf(call).agent === "builder" && inputOf(call).sessionID)));
  const first = reviewState(afterFirst);
  assert.equal(first.rounds, 1);
  assert.equal(first.lastVerdict, "changes_requested");
});

test("real transcript: one round, APPROVE", () => {
  const f = fixture("one-round");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 1);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(state.rounds, reviewerRows(f));
});

test("real transcript: two builders at once, then one round over the whole change", () => {
  const f = fixture("two-builders");
  const builders = f.sessions.filter((s) => s.agent === "builder").length;
  assert.equal(builders, 2);
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 1);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(state.rounds, reviewerRows(f));
  assert.equal(reviewCallsInFlight(f.lead), 0);
  // both builder calls are in one assistant message: the reader keys rounds on reviewer calls, not on one builder
  const calls = f.lead.flatMap((m) => (m.kind === "assistant" ? [subagentCalls(m).filter((call) => inputOf(call).agent === "builder").length] : []));
  assert.ok(calls.includes(2), JSON.stringify(calls));
});

test("two builders, then a fix round sent to one of them: two rounds, the last one's verdict", () => {
  const f = fixture("two-builders");
  const assistants = f.lead.filter((m) => m.kind === "assistant");
  const calls = assistants.flatMap(subagentCalls);
  const reviewerCall = calls.find((call) => inputOf(call).agent === "reviewer")!;
  const builderCall = calls.find((call) => inputOf(call).agent === "builder")!;
  const withReply = (call: ToolCall, reply: string): ToolCall => ({
    ...call,
    output: [text(`<subagent sessionID="ses_x" state="completed">\n${reply}\n</subagent>`)],
  });
  const changes = JSON.stringify({ verdict: "changes_requested", summary: "one fix", findings: [{ id: "f1", severity: "blocking", file: "probe-team-two.txt", line: 1, message: "fix" }] });
  const approve = JSON.stringify({ verdict: "approve", summary: "fine", findings: [] });
  const fix: ToolCall = { ...builderCall, input: { ...inputOf(builderCall), sessionID: builderCall.child } };
  const lead: Message[] = [
    ...f.lead.filter((m) => !m.tools.includes(reviewerCall)),
    { ...assistants[0]!, tools: [withReply(reviewerCall, changes)] },
    { ...assistants[0]!, tools: [fix] },
    { ...assistants[0]!, tools: [withReply(reviewerCall, approve)] },
  ];
  const first = reviewState(lead.slice(0, -2));
  assert.equal(first.rounds, 1);
  assert.equal(first.lastVerdict, "changes_requested");
  assert.deepEqual(first.blockingIds, ["f1"]);
  const state = reviewState(lead);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
});

test("real transcript: a reviewer call that is still running is not a round", () => {
  const f = fixture("reviewer-running");
  assert.equal(reviewerRows(f), 1); // the child row exists already
  assert.equal(reviewState(f.lead).rounds, 0); // the call has not finished
});

test("the PR line names a count and a fixed word, nothing the reviewer wrote", () => {
  const state = (rounds: number, lastVerdict: "approve" | "changes_requested" | "unknown" | null) => ({ rounds, lastVerdict, blockingIds: ["<script>"], blocking: [], repeated: false });
  assert.deepEqual(prReviewLines(undefined), []);
  assert.deepEqual(prReviewLines(state(0, null)), []);
  assert.deepEqual(prReviewLines(state(1, "approve")), ["- Review: 1 round, last: approved"]);
  assert.deepEqual(prReviewLines(state(3, "changes_requested")), ["- Review: 3 rounds, last: changes requested"]);
  assert.deepEqual(prReviewLines(state(2, "unknown")), ["- Review: 2 rounds, last: verdict not readable"]);
});

const review = (over: Partial<ReviewState>): ReviewState => ({ ...NO_REVIEW, ...over });

test("limitReached: rounds at the limit with the last verdict asking for changes", () => {
  assert.equal(limitReached(review({ rounds: 2, lastVerdict: "changes_requested" }), 2), true);
  assert.equal(limitReached(review({ rounds: 3, lastVerdict: "changes_requested" }), 2), true);
  assert.equal(limitReached(review({ rounds: 1, lastVerdict: "changes_requested" }), 2), false);
});

test("limitReached: an approval, an unreadable verdict or no round never reaches it", () => {
  assert.equal(limitReached(review({ rounds: 5, lastVerdict: "approve" }), 2), false);
  assert.equal(limitReached(review({ rounds: 5, lastVerdict: "unknown" }), 2), false);
  assert.equal(limitReached(NO_REVIEW, 2), false);
});

test("limitReached: the same blocking findings twice in a row reach it before the round count", () => {
  assert.equal(limitReached(review({ rounds: 2, lastVerdict: "changes_requested", repeated: true }), 5), true);
  assert.equal(limitReached(review({ rounds: 2, lastVerdict: "changes_requested", repeated: false }), 5), false);
});

test("limitReached: a limit of 0 (or anything that is not a positive count) disables it", () => {
  for (const limit of [0, -1, Number.NaN]) {
    assert.equal(limitReached(review({ rounds: 9, lastVerdict: "changes_requested", repeated: true }), limit), false);
  }
});

test("reviewState keeps the last round's blocking findings, clipped and without the minor ones", () => {
  const long = "y".repeat(500);
  const round = JSON.stringify({
    verdict: "changes_requested",
    findings: [
      { id: "b", severity: "blocking", file: "b.ts", line: 4, message: long },
      { id: "a", severity: "blocking", file: "a.ts", message: "m" },
      { id: "n", severity: "minor", file: "n.ts", message: "nit" },
    ],
  });
  const state = reviewState(transcript(subagent("reviewer", "completed", round)));
  assert.deepEqual(state.blockingIds, ["a", "b"]);
  assert.deepEqual(
    state.blocking.map((f) => [f.id, f.file, f.line, f.message.length]),
    [
      ["a", "a.ts", null, 1],
      ["b", "b.ts", 4, 300],
    ],
  );
  assert.deepEqual(reviewState(transcript(subagent("reviewer", "completed", reply("approve")))).blocking, []);
});

test("real transcript: a reviewer session resumed by the lead is still one round per finished call", () => {
  const f = fixture("resumed-reviewer");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 2);
  assert.equal(reviewerRows(f), 1, "one reviewer child row for two rounds: rows are a floor, not the count");
  assert.equal(state.lastVerdict, "approve");
});

test("real transcript under the JSON contract: blocking findings with ids, then an approval", () => {
  const f = fixture("json-two-rounds");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
  assert.deepEqual(state.blocking, []);
  const first = f.lead.flatMap(subagentCalls).filter((call) => inputOf(call).agent === "reviewer")[0];
  assert.ok(first && first.status === "completed");
  const parsed = parseReview(first.output.map((c) => (c.type === "text" ? (c.text ?? "") : "")).join(""));
  assert.equal(parsed.source, "json");
  assert.equal(parsed.verdict, "changes_requested");
  assert.ok(parsed.blockingIds.length >= 1 && parsed.blockingIds.every((id) => /^[a-z0-9-]+$/.test(id)), parsed.blockingIds.join(","));
});

test("parseReview: a fenced snippet inside a finding's message does not hide the verdict (code review)", () => {
  const body = JSON.stringify({
    verdict: "changes_requested",
    summary: "s",
    findings: [{ id: "bad-snippet", severity: "blocking", file: "a.ts", line: 2, message: "use ```json\n{}\n``` instead" }],
  });
  const parsed = parseReview(body);
  assert.equal(parsed.verdict, "changes_requested");
  assert.deepEqual(parsed.blockingIds, ["bad-snippet"]);
  assert.equal(parsed.source, "json");
  assert.deepEqual(parseReview(`<subagent sessionID="s" state="completed">\n${body}\n</subagent>`).blockingIds, ["bad-snippet"]);
  assert.deepEqual(parseReview("```json\n" + body + "\n```").blockingIds, ["bad-snippet"]);
  assert.equal(parseReview("Here it is:\n```json\n" + reply("approve") + "\n```").verdict, "approve");
});

test("parseReview: a valid JSON reply that fails the contract stays unknown even when a later object would pass", () => {
  const bad = JSON.stringify({ verdict: "approve", findings: [{ id: "x", severity: "blocking", message: "m" }] });
  assert.equal(parseReview(`${bad}\n${reply("approve")}`).verdict, "unknown");
});
