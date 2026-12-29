// The run's activity in `cost`'s answer (src/activity.ts): an idle session's is its `time.updated`; a busy
// session's also reads its newest message (newest first, one message), where a tool call still running counts as now up
// to the bound past its start, then as its start plus the bound; a failed read leaves the session's own time.
import assert from "node:assert/strict";
import { test } from "node:test";

import { CALL_BOUND_MS } from "../contracts/agent-harness@1/activity.ts";
import { messageTimes } from "../src/activity.ts";
import type { OpenCodeClient, SessionInfo, SessionMessageInfo } from "../src/client.ts";
import { runCost } from "../src/opencode.ts";

const MIN = 60_000;
const T0 = Date.parse("2026-12-10T10:00:00Z");

function session(id: string, time: Partial<SessionInfo["time"]>, parent?: string): SessionInfo {
  return {
    id, ...(parent ? { parentID: parent } : {}), projectID: "p", agent: parent ? "builder" : "lead", cost: 0,
    tokens: { input: 1, output: 1, reasoning: 0, cache: { read: 0, write: 0 } }, location: { directory: "/w" },
    time: { created: T0, updated: T0, ...time },
  } as SessionInfo;
}

function assistant(tools: { status: "running" | "completed" | "streaming"; created: number; ran?: number; completed?: number }[]): SessionMessageInfo {
  return {
    type: "assistant", id: "msg_1", agent: "lead", model: { providerID: "p", id: "m" }, time: { created: T0 + MIN },
    content: tools.map((t, i) => ({
      type: "tool", id: `prt_${i}`, name: "shell",
      state: t.status === "completed" ? { status: "completed", input: {}, content: [] } : { status: t.status },
      time: { created: t.created, ...(t.ran === undefined ? {} : { ran: t.ran }), ...(t.completed === undefined ? {} : { completed: t.completed }) },
    })),
  } as SessionMessageInfo;
}

/** The sessions as `session.list` lists them; `message.list` answers each session's newest message (an Error: the read fails). */
function client(rows: SessionInfo[], newest: Record<string, SessionMessageInfo | Error> = {}) {
  const reads: Record<string, unknown>[] = [];
  const oc = {
    session: { list: async (input: { parentID?: string }) => ({ data: rows.filter((r) => r.parentID === input.parentID), cursor: { next: null } }) },
    message: {
      list: async (input: { sessionID: string }) => {
        reads.push({ ...input });
        const m = newest[input.sessionID];
        if (m instanceof Error) throw m;
        return { data: m ? [m] : [], cursor: { next: null } };
      },
    },
  } as unknown as OpenCodeClient;
  return { oc, reads };
}

test("activity: an idle session's is its time.updated, and no message is read", async () => {
  const lead = session("ses_lead", { busy: T0, idle: T0 + MIN, updated: T0 + 2 * MIN });
  const child = session("ses_b", { busy: T0, idle: T0 + 2 * MIN, updated: T0 + 3 * MIN }, "ses_lead");
  const { oc, reads } = client([lead, child]);
  const cost = await runCost(oc, lead, () => T0 + 10 * MIN);
  assert.deepEqual(cost.activity, { ses_lead: T0 + 2 * MIN, ses_b: T0 + 3 * MIN });
  assert.deepEqual(reads, []);
});

test("activity: a busy session's running call counts as now until its start plus the bound, then as that", async () => {
  const lead = session("ses_lead", { busy: T0, updated: T0 + MIN });
  const ran = T0 + 2 * MIN;
  const { oc, reads } = client([lead], { ses_lead: assistant([{ status: "running", created: ran - 1000, ran }]) });
  assert.equal((await runCost(oc, lead, () => T0 + 5 * MIN)).activity?.ses_lead, T0 + 5 * MIN);
  assert.equal((await runCost(oc, lead, () => ran + CALL_BOUND_MS + 3 * MIN)).activity?.ses_lead, ran + CALL_BOUND_MS);
  assert.deepEqual(reads[0], { sessionID: "ses_lead", order: "desc", limit: 1 });
});

test("activity: a busy session's newest tool result counts; a failed read leaves the session's own time", async () => {
  const lead = session("ses_lead", { busy: T0, updated: T0 + MIN });
  const child = session("ses_b", { busy: T0, updated: T0 + MIN }, "ses_lead");
  const done = assistant([{ status: "completed", created: T0 + 2 * MIN, ran: T0 + 2 * MIN, completed: T0 + 4 * MIN }]);
  const { oc } = client([lead, child], { ses_lead: done, ses_b: new Error("message list failed") });
  assert.deepEqual((await runCost(oc, lead, () => T0 + 20 * MIN)).activity, { ses_lead: T0 + 4 * MIN, ses_b: T0 + MIN });
});

test("messageTimes: the message's own times and its tool parts'; only a running call is running", () => {
  const m = assistant([
    { status: "streaming", created: T0 + 3 * MIN },
    { status: "running", created: T0 + 2 * MIN },
    { status: "completed", created: T0, ran: T0, completed: T0 + 90_000 },
  ]);
  assert.deepEqual(messageTimes(m), { newest: T0 + 3 * MIN, running: [T0 + 2 * MIN] });
  const user = { type: "user", id: "u", text: "hi", time: { created: T0, completed: T0 + 1000 } } as SessionMessageInfo;
  assert.deepEqual(messageTimes(user), { newest: T0 + 1000, running: [] });
});
