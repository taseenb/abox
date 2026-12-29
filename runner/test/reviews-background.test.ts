import assert from "node:assert/strict";
import { test } from "node:test";

import type { Message, ToolCall } from "../src/contracts.js";
import { prReviewLines } from "../src/run/build.js";
import * as reviews from "../src/run/reviews.js";
import { reviewState, reviewCallsInFlight as inFlight } from "../src/run/reviews.js";
import { reviewTranscript as fixture } from "./transcripts.js";

// Background subagents as agent-harness@1's messages (fixtures/README.md): the call completes at once
// with a notice, the reply is a later synthetic `<background-result>` message of the lead's session.
type Fixture = ReturnType<typeof fixture>;
const copy = (lead: Message[]): Message[] => JSON.parse(JSON.stringify(lead));
const reviewerRows = (f: Fixture) => f.sessions.filter((s) => s.agent === "reviewer").length;
const synthetic = (m: Message) => m.kind === "synthetic";
/** The agent of the child a `<background-result>` reports, by its session's row. */
const reportAgent = (f: Fixture, m: Message) => f.sessions.find((s) => s.id === /sessionID="([^"]+)"/.exec(m.text)?.[1])?.agent ?? null;
const calls = (lead: Message[]): ToolCall[] => lead.flatMap((m) => m.tools);

test("background: one round, its report's verdict; the notice alone is no round but one in flight", () => {
  const f = fixture("background-one-round");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 1);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(inFlight(f.lead), 0);
  assert.deepEqual(prReviewLines(state), ["- Review: 1 round, last: approved"]);
  const beforeReport = f.lead.slice(0, f.lead.findIndex(synthetic));
  assert.equal(reviewState(beforeReport).rounds, 0);
  assert.equal(inFlight(beforeReport), 1);
});

test("background: still running, the call completed with the notice: no round, one in flight", () => {
  const f = fixture("background-running");
  assert.equal(reviewerRows(f), 1);
  assert.deepEqual(reviewState(f.lead), reviews.NO_REVIEW);
  assert.equal(inFlight(f.lead), 1);
});

test("background: changes_requested, then a follow-up to the same session approves: two rounds, one reviewer row", () => {
  const f = fixture("background-two-rounds");
  assert.equal(reviewerRows(f), 1);
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
  assert.equal(inFlight(f.lead), 0);
  const reports = f.lead.flatMap((m, i) => (synthetic(m) && reportAgent(f, m) === "reviewer" ? [i] : []));
  assert.equal(reports.length, 2);
  const first = reviewState(f.lead.slice(0, reports[0]! + 1));
  assert.equal(first.rounds, 1);
  assert.equal(first.lastVerdict, "changes_requested");
  assert.deepEqual(first.blockingIds, ["f1"]);
  // the follow-up sent, its report not in yet
  const waiting = f.lead.slice(0, reports[1]);
  assert.equal(reviewState(waiting).rounds, 1);
  assert.equal(inFlight(waiting), 1);
});

test("background: a follow-up that names only the session (no agent) is still in flight until its report", () => {
  const f = fixture("background-two-rounds");
  const lead = copy(f.lead);
  const followUp = calls(lead).find((call) => (call.input as { sessionID?: string }).sessionID)!;
  delete (followUp.input as { agent?: string }).agent;
  const last = lead.map((m) => m.kind).lastIndexOf("synthetic");
  assert.equal(inFlight(lead.slice(0, last)), 1);
  assert.equal(reviewState(lead).rounds, 2);
});

test("background: a builder's report beside a reviewer's is never a round", () => {
  const f = fixture("background-builder");
  const state = reviewState(f.lead);
  assert.equal(state.rounds, 1);
  assert.equal(state.lastVerdict, "approve");
  const builderOnly = f.lead.slice(0, f.lead.findIndex(synthetic) + 1);
  assert.equal(reportAgent(f, builderOnly.at(-1)!), "builder");
  assert.deepEqual(reviewState(builderOnly), reviews.NO_REVIEW);
  assert.equal(inFlight(builderOnly), 0);
});

test("background: a report whose state is not completed is a round with verdict unknown", () => {
  const f = fixture("background-two-rounds");
  const lead = copy(f.lead);
  const report = lead.find(synthetic)!;
  report.text = report.text.replace('state="completed"', 'state="cancelled"');
  const first = reviewState(lead.slice(0, lead.indexOf(report) + 1));
  assert.equal(first.rounds, 1);
  assert.equal(first.lastVerdict, "unknown");
  const state = reviewState(lead);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
});

test("background: a notice in other words still yields to the report that names its session", () => {
  const f = fixture("background-one-round");
  const lead = copy(f.lead);
  const call = calls(lead)[0]!;
  call.output = [{ type: "text", text: "Started in the background.", name: null, uri: null, mime: null }];
  const state = reviewState(lead);
  assert.equal(state.rounds, 1);
  assert.equal(state.lastVerdict, "approve");
});

test("background: a description holding quotes or a second report in one message is read", () => {
  const f = fixture("background-two-rounds");
  const lead = copy(f.lead);
  const reports = lead.filter((m) => synthetic(m) && reportAgent(f, m) === "reviewer");
  reports[0]!.text = reports[0]!.text.replace('description="Review the diff"', 'description="Review "the" diff"');
  const merged = { ...reports[0]!, text: `${reports[0]!.text}\n${reports[1]!.text}` };
  const kept = lead.filter((m) => !reports.includes(m));
  const at = lead.indexOf(reports[1]!) - 1;
  kept.splice(at, 0, merged);
  const state = reviewState(kept);
  assert.equal(state.rounds, 2);
  assert.equal(state.lastVerdict, "approve");
});
