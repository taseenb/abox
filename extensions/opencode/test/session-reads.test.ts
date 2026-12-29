// OpenCode's reads of its sessions (src/opencode.ts): a run's cost over the
// lead and every descendant, read page by page; a session's cost row, busy state and times; a turn's completion, its
// final text and its idle error; the server versions it accepts. The core reads these as agent-harness@1's (`cost`,
// `session`, `messages`, `health`): its own tests run on the contract's fake.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { SessionInfo, SessionMessageInfo } from "../src/client.ts";
import { finalText, isBusy, isCompatibleVersion, isComplete, lastIdleError, runCost, sessionCost, type OpenCodeClient } from "../src/opencode.ts";

function row(
  id: string,
  options: {
    agent?: string;
    parent?: string;
    cost?: number;
    input?: number;
    output?: number;
    model?: { providerID: string; id: string };
    outcome?: string;
    idle?: number;
  } = {},
): SessionInfo {
  return {
    id,
    ...(options.parent ? { parentID: options.parent } : {}),
    agent: options.agent ?? "lead",
    model: options.model ?? { providerID: "deepseek", id: "deepseek-flash" },
    cost: options.cost ?? 0,
    tokens: { input: options.input ?? 100, output: options.output ?? 50, reasoning: 0, cache: { read: 0, write: 0 } },
    ...(options.outcome ? { outcome: options.outcome } : {}),
    time: { created: 0, updated: 0, ...(options.idle !== undefined ? { idle: options.idle } : {}) },
  } as unknown as SessionInfo;
}

function fakeClient(rows: SessionInfo[], pageSize = 100): { client: OpenCodeClient; calls: Array<Record<string, unknown>> } {
  const calls: Array<Record<string, unknown>> = [];
  const client = {
    session: {
      list: async (input: { parentID?: string; cursor?: string } = {}) => {
        calls.push({ ...input });
        const children = rows.filter((entry) => entry.parentID === input.parentID);
        const start = input.cursor ? Number(input.cursor) : 0;
        const page = children.slice(start, start + pageSize);
        const next = start + pageSize < children.length ? String(start + pageSize) : null;
        return { data: page, cursor: { next } };
      },
    },
  } as unknown as OpenCodeClient;
  return { client, calls };
}

test("runCost: a lead without children costs what its own row says", async () => {
  const lead = row("ses_lead", { cost: 0.0024 });
  const { client } = fakeClient([lead]);

  const cost = await runCost(client, lead);

  assert.equal(cost.totalUSD, 0.0024);
  assert.equal(cost.sessions.length, 1);
  assert.equal(cost.sessions[0]?.id, "ses_lead");
  assert.equal(cost.sessions[0]?.parent, null);
  assert.equal(cost.sessions[0]?.agent, "lead");
  assert.equal(cost.sessions[0]?.model, "deepseek/deepseek-flash");
  assert.deepEqual(cost.sessions[0]?.tokens, { input: 100, output: 50, reasoning: 0, cacheRead: 0, cacheWrite: 0 });
  assert.equal(cost.unpriced, false);
});

test("runCost: the run is the lead plus every descendant, recursively", async () => {
  const lead = row("ses_lead", { cost: 0.0024 });
  const rows = [
    lead,
    row("ses_builder", { agent: "builder", parent: "ses_lead", cost: 0.003 }),
    row("ses_reviewer", { agent: "reviewer", parent: "ses_lead", cost: 0.0013 }),
    row("ses_nested", { agent: "explore", parent: "ses_builder", cost: 0.0007 }),
    row("ses_other_child", { agent: "builder", parent: "ses_other", cost: 9 }),
  ];
  const { client } = fakeClient(rows);

  const cost = await runCost(client, lead);

  assert.ok(Math.abs(cost.totalUSD - 0.0074) < 1e-9, `total was ${cost.totalUSD}`);
  assert.deepEqual(
    cost.sessions.map((entry) => [entry.id, entry.parent]),
    [
      ["ses_lead", null],
      ["ses_builder", "ses_lead"],
      ["ses_nested", "ses_builder"],
      ["ses_reviewer", "ses_lead"],
    ],
  );
});

test("runCost: children are read page by page", async () => {
  const lead = row("ses_lead", { cost: 1 });
  const children = ["a", "b", "c", "d", "e"].map((name) => row(`ses_${name}`, { agent: "builder", parent: "ses_lead", cost: 0.5 }));
  const { client, calls } = fakeClient([lead, ...children], 2);

  const cost = await runCost(client, lead);

  assert.equal(cost.totalUSD, 3.5);
  assert.equal(cost.sessions.length, 6);
  assert.ok(calls.filter((call) => call.parentID === "ses_lead").length >= 3, "three pages were needed");
});

test("runCost: a session that lists its own ancestor is counted once", async () => {
  const lead = row("ses_lead", { cost: 1 });
  const rows = [lead, row("ses_child", { parent: "ses_lead", cost: 2 }), row("ses_lead", { parent: "ses_child", cost: 1 })];
  const { client } = fakeClient(rows);

  const cost = await runCost(client, lead);

  assert.equal(cost.totalUSD, 3);
  assert.deepEqual(cost.sessions.map((entry) => entry.id), ["ses_lead", "ses_child"]);
});

test("runCost: tokens with no cost mark the run unpriced; no tokens and no cost do not", async () => {
  const lead = row("ses_lead", { cost: 0.01 });
  const unpriced = row("ses_builder", { agent: "builder", parent: "ses_lead", cost: 0, input: 500, output: 200 });
  const idle = row("ses_idle", { agent: "reviewer", parent: "ses_lead", cost: 0, input: 0, output: 0 });

  const flagged = await runCost(fakeClient([lead, unpriced]).client, lead);
  assert.equal(flagged.unpriced, true);
  assert.equal(flagged.sessions.find((entry) => entry.id === "ses_builder")?.unpriced, true);
  assert.equal(flagged.sessions.find((entry) => entry.id === "ses_lead")?.unpriced, false);
  assert.equal(flagged.totalUSD, 0.01, "an unpriced session adds nothing and never throws");

  const clean = await runCost(fakeClient([lead, idle]).client, lead);
  assert.equal(clean.unpriced, false);
});

test("sessionCost reads the session's times, variant and every token kind; busy is busy newer than idle", () => {
  const row = (time: Record<string, number>, over: Record<string, unknown> = {}): SessionInfo =>
    ({
      id: "s",
      agent: "lead",
      model: { providerID: "openrouter", id: "some/model", variant: "max" },
      cost: 0.2,
      tokens: { input: 1, output: 2, reasoning: 3, cache: { read: 4, write: 5 } },
      time: { created: Date.parse("2026-11-18T10:00:00Z"), updated: Date.parse("2026-11-18T10:03:00Z"), ...time },
      ...over,
    }) as unknown as SessionInfo;
  const idle = sessionCost(row({ busy: Date.parse("2026-11-18T10:01:00Z"), idle: Date.parse("2026-11-18T10:02:00Z") }));
  assert.equal(idle.startedAt, "2026-11-18T10:00:00.000Z");
  assert.equal(idle.endedAt, "2026-11-18T10:02:00.000Z");
  assert.equal(idle.variant, "max");
  assert.equal(idle.model, "openrouter/some/model");
  assert.deepEqual(idle.tokens, { input: 1, output: 2, reasoning: 3, cacheRead: 4, cacheWrite: 5 });
  const again = row({ busy: Date.parse("2026-11-18T10:04:00Z"), idle: Date.parse("2026-11-18T10:02:00Z") });
  assert.equal(isBusy(again), true);
  assert.equal(sessionCost(again).endedAt, undefined);
  assert.equal(isBusy(row({ busy: 5 })), true, "busy and never idle");
  assert.equal(isBusy(row({})), false, "never busy");
  assert.equal(sessionCost(row({})).endedAt, undefined, "never idle: no end");
  const plain = sessionCost(row({}, { model: { providerID: "p", id: "m" } }));
  assert.equal("variant" in plain, false);
});

test("sessionCost's state (status.json's agents): active while busy, done with an outcome, idle between turns", () => {
  const row = (time: Record<string, number>, over: Record<string, unknown> = {}): SessionInfo =>
    ({ id: "s", agent: "builder", model: { providerID: "p", id: "m" }, cost: 0.1, tokens: { input: 1, output: 1 }, time: { created: 1, updated: 9, ...time }, ...over }) as unknown as SessionInfo;
  assert.equal(sessionCost(row({ busy: 5 })).state, "active");
  assert.equal(sessionCost(row({ busy: 5, idle: 6 })).state, "idle");
  assert.equal(sessionCost(row({ busy: 5, idle: 6 }, { outcome: "completed" })).state, "done");
  assert.equal(sessionCost(row({})).state, "idle", "never busy");
});

test("runCost: the signature changes when a child appears, finishes a turn, or finishes another turn", async () => {
  const lead = row("ses_lead");
  const signature = async (children: SessionInfo[]): Promise<string | undefined> =>
    (await runCost(fakeClient([lead, ...children]).client, lead)).signature;
  const builder = (over: { outcome?: string; idle?: number } = {}) => row("ses_b", { agent: "builder", parent: "ses_lead", ...over });
  const reviewer = (over: { outcome?: string; idle?: number } = {}) => row("ses_r", { agent: "reviewer", parent: "ses_lead", ...over });

  const none = await signature([]);
  const one = await signature([builder()]);
  const done = await signature([builder({ outcome: "succeeded", idle: 10 })]);
  const two = await signature([builder({ outcome: "succeeded", idle: 10 }), reviewer()]);
  const reviewed = await signature([builder({ outcome: "succeeded", idle: 10 }), reviewer({ outcome: "succeeded", idle: 20 })]);
  const reviewedAgain = await signature([builder({ outcome: "succeeded", idle: 10 }), reviewer({ outcome: "succeeded", idle: 30 })]);

  assert.equal(new Set([none, one, done, two, reviewed, reviewedAgain]).size, 6, "each step changes the signature");
  assert.equal(await signature([builder({ outcome: "succeeded", idle: 10 }), reviewer()]), two);
  assert.equal(await signature([reviewer(), builder({ outcome: "succeeded", idle: 10 })]), two);
});

test("completion requires an outcome and an idle advance", () => {
  const info = (outcome: SessionInfo["outcome"], idle: number): SessionInfo =>
    ({
      id: "ses",
      projectID: "p",
      cost: 0,
      tokens: { input: 0, output: 0, reasoning: 0, cache: { read: 0, write: 0 } },
      outcome,
      time: { created: 0, updated: 0, idle },
    }) as SessionInfo;
  assert.equal(isComplete(info(undefined, 0), 0), false);
  assert.equal(isComplete(info("succeeded", 0), 0), false);
  assert.equal(isComplete(info("succeeded", 5), 0), true);
  assert.equal(isComplete(info("succeeded", 5), 5), false);
});

test("final text and idle error come from the last assistant/idle messages", () => {
  const messages: SessionMessageInfo[] = [
    {
      id: "m1",
      type: "assistant",
      agent: "lead",
      content: [{ type: "text", text: "old" }],
    } as SessionMessageInfo,
    {
      id: "m2",
      type: "assistant",
      agent: "lead",
      content: [
        { type: "text", text: "new" },
        { type: "reasoning", text: "ignored" },
      ],
    } as SessionMessageInfo,
    {
      id: "i1",
      type: "idle",
      time: { created: 1 },
      outcome: "failed",
      error: { type: "provider.free-limit", message: "Free usage limit reached" },
    } as SessionMessageInfo,
  ];
  assert.equal(finalText(messages), "new");
  assert.equal(lastIdleError(messages), "provider.free-limit: Free usage limit reached");
});

test("only 2.4.x at or above 2.4.0 is compatible", () => {
  assert.equal(isCompatibleVersion("2.4.0"), true);
  assert.equal(isCompatibleVersion("2.4.1"), true);
  assert.equal(isCompatibleVersion("2.3.2"), false);
  assert.equal(isCompatibleVersion("2.3.0"), false);
  assert.equal(isCompatibleVersion("1.9.0"), false);
  assert.equal(isCompatibleVersion("garbage"), false);
});

test("the idle error carries the HTTP status when the server reports one", () => {
  const messages = [
    {
      id: "i1",
      type: "idle",
      time: { created: 1 },
      outcome: "failed",
      error: { type: "APIError", message: "Insufficient Balance", status: 402 },
    },
  ] as never;
  assert.equal(lastIdleError(messages), "APIError (HTTP 402): Insufficient Balance");
});
