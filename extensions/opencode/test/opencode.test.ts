// agentd's wait for a location's plugins (OpenCode 2.4: a node per location, plugin.list empty until the whole batch is
// set up): at the session's location, after the session is made and before its first prompt; bounded.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { OpenCodeClient } from "../src/client.ts";

import { awaitPlugins } from "../src/opencode.ts";
import { inprocOpenCode } from "../src/adapter.ts";

// fakeClient: plugin.list answers empty `unsettled` times, then one plugin; every call is recorded in order
function fakeClient(unsettled: number): { client: OpenCodeClient; calls: string[] } {
  const calls: string[] = [];
  let asked = 0;
  const client = {
    plugin: {
      list: async (input: { location?: { directory: string } }) => {
        calls.push(`plugin.list ${input.location?.directory ?? "(default)"}`);
        asked += 1;
        return { location: { directory: input.location?.directory ?? "/" }, data: asked > unsettled ? [{ id: "p" }] : [] };
      },
    },
    session: {
      create: async (input: { location: { directory: string } }) => {
        calls.push(`session.create ${input.location.directory}`);
        return { id: "ses_1" };
      },
      prompt: async () => {
        calls.push("session.prompt");
      },
    },
  };
  return { client: client as unknown as OpenCodeClient, calls };
}

const options = { role: "lead" as const, directory: "/w/o__r/run-1", title: "t", model: "p/m" };

test("a session's location is asked for its plugins until it lists one, after the session is made", async () => {
  const { client, calls } = fakeClient(2);
  const logged: Record<string, unknown>[] = [];
  const runtime = inprocOpenCode(client, { log: (e) => logged.push(e) });
  const session = await runtime.create(options);
  await runtime.prompt({ id: session.id, text: "the task", first: true });
  assert.deepEqual(calls, ["session.create /w/o__r/run-1", "plugin.list /w/o__r/run-1", "plugin.list /w/o__r/run-1",
    "plugin.list /w/o__r/run-1", "session.prompt"]);
  assert.deepEqual(logged, []);
});

test("past its bound the run goes on, said once", async () => {
  const { client, calls } = fakeClient(Number.POSITIVE_INFINITY);
  const logged: Record<string, unknown>[] = [];
  const runtime = inprocOpenCode(client, { log: (e) => logged.push(e), pluginWaitMs: 0 });
  assert.equal((await runtime.create(options)).id, "ses_1");
  assert.deepEqual(calls, ["session.create /w/o__r/run-1", "plugin.list /w/o__r/run-1"]);
  assert.equal(logged.length, 1);
  assert.equal(logged[0]?.level, "warn");
  assert.equal(logged[0]?.directory, "/w/o__r/run-1");
});

test("awaitPlugins: the default location without a directory; false past the bound", async () => {
  const settled = fakeClient(0);
  assert.equal(await awaitPlugins(settled.client), true);
  assert.deepEqual(settled.calls, ["plugin.list (default)"]);
  const never = fakeClient(Number.POSITIVE_INFINITY);
  assert.equal(await awaitPlugins(never.client, "/w", 0), false);
});

test("a run's override: `create`'s subagents is recorded for the lead's session; `models` names the unpriced references", async () => {
  const { mkdtempSync, rmSync } = await import("node:fs");
  const { join } = await import("node:path");
  const { tmpdir } = await import("node:os");
  const { readRunModels } = await import("../src/runmodels.ts");
  const dir = mkdtempSync(join(tmpdir(), "abox-runmodels-"));
  try {
    const { client } = fakeClient(0);
    (client as unknown as { model: unknown }).model = {
      list: async () => ({ data: [
        { providerID: "p", id: "m", cost: [{ input: 1, output: 2 }] },
        { providerID: "q", id: "free", cost: [{ input: 0, output: 0 }] },
        { providerID: "q", id: "none" },
      ] }),
    };
    const file = join(dir, "abox-run-models.json");
    const runtime = inprocOpenCode(client, { log: () => {}, runModels: file });
    await runtime.create({ ...options, subagents: "q/free#high" });
    assert.deepEqual(readRunModels(file), { ses_1: "q/free#high" });
    assert.deepEqual((await runtime.models({ roles: { lead: "p/m", builder: "q/free", reviewer: "q/none#x" } })).unpriced, ["q/free"], "no cost row: not said unpriced");
    assert.equal((await runtime.models({ roles: { lead: "p/m" } })).unpriced, undefined);
    await assert.rejects(inprocOpenCode(client, { log: () => {} }).create({ ...options, subagents: "q/free" }), /no place/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("create accepts each of the contract's roles and refuses any other", async () => {
  const { ROLES } = await import("../contracts/agent-harness@1/types.ts");
  const { client } = fakeClient(0);
  const runtime = inprocOpenCode(client, { log: () => {} });
  for (const role of ROLES) assert.equal((await runtime.create({ ...options, role })).id, "ses_1");
  await assert.rejects(runtime.create({ ...options, role: "planner" as never }), /role must be one of triage, lead, builder, reviewer, explorer/);
});
