// Review rounds from a harness whose reviewer replies inline, as Claude Code's does: each `subagent` call's
// output is the reply as the subagent wrote it, plain or fenced JSON, with no `<subagent>` wrapper around it. The
// harness's side (the SDK's Task and Agent as these calls) is extensions/claude-code/test/review.test.ts'; the core
// counts the rounds from agent-harness@1's messages alone.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { Message, ToolCall } from "../src/contracts.js";
import { reviewCallsInFlight, reviewState } from "../src/run/reviews.js";

const CHANGES = JSON.stringify({ verdict: "changes_requested", summary: "one bug",
  findings: [{ id: "F1", severity: "blocking", file: "a.ts", line: 3, message: "off by one" }] });
const APPROVE = "```json\n" + JSON.stringify({ verdict: "approve", summary: "fine", findings: [] }) + "\n```";

let next = 0;
function call(id: string, agent: string, reply: string): ToolCall {
  next += 1;
  return {
    id, name: "subagent", status: "completed", title: `${agent} pass`, input: { subagent_type: agent, description: `${agent} pass`, prompt: "go", agent },
    output: [{ type: "text", text: reply, name: null, uri: null, mime: null }], error: null, child: `ses_child_${id}`,
    time: { created: next, ran: next, completed: next },
  };
}

function message(tool: ToolCall): Message {
  next += 1;
  return {
    id: `m${next}`, session: "ses_lead", kind: "assistant", role: "assistant", text: "", tools: [tool], time: { created: next, completed: next },
    model: "anthropic/claude-sonnet-5-5", agent: null, finish: null, tokens: null, cost: null, error: null,
  };
}

/** One lead turn: a builder, a reviewer asking for changes, the builder again, a reviewer approving (fenced). */
const lead: Message[] = [
  message(call("toolu_b1", "builder", "Built.")),
  message(call("toolu_r1", "reviewer", CHANGES)),
  message(call("toolu_b2", "builder", "Fixed.")),
  message(call("toolu_r2", "reviewer", APPROVE)),
];

test("a reviewer's inline replies are review rounds: plain and fenced JSON, no wrapper", () => {
  const review = reviewState(lead);
  assert.deepEqual([review.rounds, review.lastVerdict, review.blockingIds], [2, "approve", []]);
  assert.equal(reviewCallsInFlight(lead), 0);
  const first = reviewState(lead.slice(0, lead.findIndex((m) => m.tools.some((c) => c.id === "toolu_b2"))));
  assert.deepEqual([first.rounds, first.lastVerdict, first.blockingIds], [1, "changes_requested", ["F1"]]);
});
