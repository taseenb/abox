// The claude-code extension's subagent calls in the contract's words: the SDK's `Task` (`Agent` in newer
// Claude Code) with `subagent_type` is a `subagent` call with `input.agent`, its child session keeps the role, and the
// reply is inline in the call's output: no wrapper around it. (The review rounds the core counts from such calls are
// runner/test/review-rounds-subagent.test.ts', on agent-harness@1's messages.)
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { ClaudeHarness, contractCall } from "../src/harness.ts";
import type { QueryFn, SDKMessage } from "../src/sdk.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const POLICY = join(import.meta.dirname, "..", "config", "managed-settings.json");
const MODEL = "anthropic/claude-sonnet-5-5";

const CHANGES = JSON.stringify({ verdict: "changes_requested", summary: "one bug",
  findings: [{ id: "F1", severity: "blocking", file: "a.ts", line: 3, message: "off by one" }] });
const APPROVE = "```json\n" + JSON.stringify({ verdict: "approve", summary: "fine", findings: [] }) + "\n```";
const CALLS: Array<[string, string, string, string]> = [
  ["toolu_b1", "Task", "builder", "Built."],
  ["toolu_r1", "Task", "reviewer", CHANGES],
  ["toolu_b2", "Task", "builder", "Fixed."],
  ["toolu_r2", "Agent", "reviewer", APPROVE],
];

/** One lead turn: a builder's Task, a reviewer's Task asking for changes, the builder again, a reviewer's Agent approving. */
function transcript(): SDKMessage[] {
  const out: SDKMessage[] = [{ type: "system", subtype: "init", session_id: "sdk-lead" } as SDKMessage];
  for (const [id, name, role, reply] of CALLS) {
    out.push({ type: "assistant", parent_tool_use_id: null, session_id: "sdk-lead", uuid: `u-${id}`,
      message: { id: `m-${id}`, content: [{ type: "tool_use", id, name, input: { subagent_type: role, description: `${role} pass`, prompt: "go" } }] } });
    out.push({ type: "assistant", parent_tool_use_id: id, session_id: "sdk-lead", uuid: `c-${id}`,
      message: { id: `mc-${id}`, content: [{ type: "text", text: reply }] } });
    out.push({ type: "user", parent_tool_use_id: null, session_id: "sdk-lead",
      message: { role: "user", content: [{ type: "tool_result", tool_use_id: id, content: [{ type: "text", text: reply }] }] } });
  }
  out.push({ type: "result", subtype: "success", is_error: false, num_turns: 1, result: "done", errors: [], total_cost_usd: 0,
    modelUsage: {}, session_id: "sdk-lead" } as SDKMessage);
  return out;
}

function harness(t: TestContext, query: QueryFn): ClaudeHarness {
  const dir = mkdtempSync("/tmp/abox-cc-review-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return new ClaudeHarness({ query, bin: join(dir, "claude"), version: "test", tree: ROOT, stateDir: join(dir, "state"),
    policy: () => JSON.parse(readFileSync(POLICY, "utf8")) as Record<string, unknown>,
    env: { PATH: "/usr/bin:/bin", HOME: dir, CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST: "1" },
    repoEnv: { workspace: join(dir, "workspace"), repoEnvDir: join(dir, "repo-env"), proxyEnvFile: join(dir, "proxy-env") } });
}

test("a lead's Task and Agent calls are subagent calls: the role in input.agent, a child session each, the reply inline", async (t) => {
  const messages = transcript();
  const h = harness(t, () => (async function* (): AsyncGenerator<SDKMessage> {
    yield* messages;
  })());
  const root = await h.create({ role: "lead", directory: ROOT, title: "t", model: MODEL });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  const deadline = Date.now() + 10_000;
  while ((await h.session({ id: root.id })).state === "busy") {
    if (Date.now() > deadline) throw new Error("the turn did not end");
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  const lead = (await h.messages({ id: root.id, context: true })).messages;
  const calls = lead.flatMap((m) => m.tools);
  assert.deepEqual(calls.map((c) => [c.id, c.name, (c.input as { agent?: string }).agent, c.status]),
    CALLS.map(([id, , role]) => [id, "subagent", role, "completed"]));
  assert.deepEqual(calls.map((c) => c.output.map((part) => part.text).join("")), CALLS.map(([, , , reply]) => reply),
    "the reply as the subagent wrote it: plain JSON, fenced JSON, no <subagent> wrapper");
  assert.ok(calls.every((c) => c.child !== null), "each call names its child session");
  const tree = (await h.tree({ id: root.id })).sessions;
  assert.deepEqual(tree.filter((s) => s.parent === root.id).map((s) => s.id), calls.map((c) => c.child));
  assert.deepEqual(tree.filter((s) => s.parent === root.id).map((s) => s.role), ["builder", "reviewer", "builder", "reviewer"],
    "the child sessions keep their roles from subagent_type");
});

test("contractCall: only the SDK's subagent tools are renamed; another tool and a text input stay as they are", () => {
  assert.deepEqual(contractCall("Task", { subagent_type: "reviewer", prompt: "p" }),
    { name: "subagent", input: { subagent_type: "reviewer", prompt: "p", agent: "reviewer" } });
  assert.deepEqual(contractCall("Agent", { prompt: "p" }), { name: "subagent", input: { prompt: "p" } });
  assert.deepEqual(contractCall("Bash", { command: "ls" }), { name: "Bash", input: { command: "ls" } });
  assert.deepEqual(contractCall("Task", "{\"subagent"), { name: "Task", input: "{\"subagent" });
});

test("create accepts each of the contract's roles (the one list) and refuses any other", async (t) => {
  const { ROLES } = await import("../contracts/agent-harness@1/types.ts");
  const h = harness(t, () => (async function* (): AsyncGenerator<SDKMessage> {})());
  for (const role of ROLES) assert.equal((await h.create({ role, directory: ROOT, title: role, model: MODEL })).role, role);
  await assert.rejects(h.create({ role: "planner" as never, directory: ROOT, title: "x", model: MODEL }), /role must be one of triage, lead, builder, reviewer, explorer/);
});
