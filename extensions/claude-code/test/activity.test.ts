// The run's activity in Claude's `cost`: a session's `updated` moves on every message of a turn (an
// assistant message, a tool result; its end's idle message after the result), and `cost`'s `activity` is each session's `updated`, a tool call still
// running counting as now up to agent-harness@1's bound past its start, then as its start plus the bound.
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { CALL_BOUND_MS } from "../contracts/agent-harness@1/activity.ts";
import { ClaudeHarness } from "../src/harness.ts";
import type { QueryFn, SDKMessage } from "../src/sdk.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const POLICY = join(import.meta.dirname, "..", "config", "managed-settings.json");
const MIN = 60_000;
const T0 = Date.parse("2026-12-10T10:00:00Z");

/** A gate the fake turn waits at: `reached` once the harness has taken every message before it, `open` to go on. */
function gate(): { reached: () => boolean; wait: () => Promise<void>; open: () => void } {
  let hit = false;
  let release = () => {};
  const opened = new Promise<void>((resolve) => (release = resolve));
  return { reached: () => hit, wait: async () => { hit = true; await opened; }, open: () => release() };
}

async function until(done: () => boolean | Promise<boolean>): Promise<void> {
  const deadline = Date.now() + 10_000;
  while (!(await done())) {
    if (Date.now() > deadline) throw new Error("timed out");
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
}

test("activity: updated moves on a tool result and the turn's end; a running call counts as now up to the bound", async (t: TestContext) => {
  const dir = mkdtempSync("/tmp/abox-cc-activity-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  let clock = T0;
  const running = gate();
  const resulted = gate();
  const query: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    yield { type: "system", subtype: "init", session_id: "sdk-lead" } as SDKMessage;
    clock = T0 + MIN;
    yield { type: "assistant", parent_tool_use_id: null, session_id: "sdk-lead", uuid: "u1",
      message: { id: "m1", content: [{ type: "tool_use", id: "toolu_1", name: "Bash", input: { command: "make" } }] } } as SDKMessage;
    await running.wait();
    clock = T0 + 3 * MIN;
    yield { type: "user", parent_tool_use_id: null, session_id: "sdk-lead",
      message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_1", content: [{ type: "text", text: "made" }] }] } } as SDKMessage;
    await resulted.wait();
    clock = T0 + 4 * MIN;
    yield { type: "result", subtype: "success", is_error: false, num_turns: 1, result: "done", errors: [], total_cost_usd: 0,
      modelUsage: {}, session_id: "sdk-lead" } as SDKMessage;
  })();
  const h = new ClaudeHarness({ query, bin: join(dir, "claude"), version: "test", tree: ROOT, stateDir: join(dir, "state"),
    policy: () => JSON.parse(readFileSync(POLICY, "utf8")) as Record<string, unknown>, now: () => clock,
    env: { PATH: "/usr/bin:/bin", HOME: dir }, repoEnv: { workspace: join(dir, "w"), repoEnvDir: join(dir, "r"), proxyEnvFile: join(dir, "p") } });
  const root = await h.create({ role: "lead", directory: ROOT, title: "t", model: "anthropic/claude-sonnet-5-5" });
  await h.prompt({ id: root.id, text: "Do it.", first: true });
  const activity = async (): Promise<number | undefined> => (await h.cost({ root: root.id })).activity?.[root.id];

  await until(running.reached);
  clock = T0 + 5 * MIN;
  assert.equal(await activity(), T0 + 5 * MIN, "the running call counts as now");
  clock = T0 + MIN + CALL_BOUND_MS + 2 * MIN;
  assert.equal(await activity(), T0 + MIN + CALL_BOUND_MS, "past the bound: its start plus the bound");

  running.open();
  await until(resulted.reached);
  assert.equal((await h.session({ id: root.id })).updated, T0 + 3 * MIN, "the tool result moved updated");
  assert.equal(await activity(), T0 + 3 * MIN, "no call runs: the tool result's time");

  resulted.open();
  await until(async () => (await h.session({ id: root.id })).state !== "busy");
  assert.equal((await h.session({ id: root.id })).updated, T0 + 4 * MIN, "the turn's end moved updated");
  assert.equal(await activity(), T0 + 4 * MIN);
});
