// OpenCode's messages as agent-harness@1's (src/adapter.ts), what the core's trail reads. The core writes its trail from the neutral messages (recorded once from these
// files through this adapter: runner/test/fixtures/trail/); here, the captured run maps field for field, each shape
// a trail can hold maps, and the adapter reads a session a page at a time.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { ContentPart, Message, MessageKind, ToolCall } from "../contracts/agent-harness@1/types.ts";
import { inprocOpenCode, messageOf } from "../src/adapter.ts";
import type { SessionMessageInfo } from "../src/client.ts";
import { MESSAGE_PAGE_LIMIT } from "../src/opencode.ts";
import { fakeOpenCode, leadInProgress, trailFixture as fixture, type Msg } from "./trail-fake.ts";

const S = "ses_t";
const read = (raw: Msg): Message => messageOf(raw as SessionMessageInfo, S);

const msg = (id: string, kind: MessageKind, over: Partial<Message> = {}): Message => ({
  id, session: S, kind, role: kind === "assistant" ? "assistant" : "user", text: "", tools: [], time: { created: null, completed: null },
  model: null, agent: null, finish: null, tokens: null, cost: null, error: null, ...over,
});
const call = (id: string, name: string, over: Partial<ToolCall> = {}): ToolCall => ({
  id, name, status: "completed", title: "", input: undefined, output: [], error: null, child: null,
  time: { created: null, ran: null, completed: null }, ...over,
});
const text = (value: string): ContentPart => ({ type: "text", text: value, name: null, uri: null, mime: null });

test("the captured run: every message keeps its kind, times, model, usage and text; each tool its state and output", () => {
  for (const [name, messages] of [...["triage", "lead", "builder", "reviewer"].map((agent) => [agent, fixture(agent)] as const), ["the open lead", leadInProgress()] as const]) {
    for (const raw of messages) {
      const m = read(raw);
      assert.equal(m.id, raw.id, name);
      assert.equal(m.kind, raw.type, `${name} ${raw.id}`);
      assert.deepEqual(m.time, { created: raw.time.created ?? null, completed: raw.time.completed ?? null });
      if (raw.type === "synthetic") assert.deepEqual([m.text, m.source], [raw.text, "memory"], "the Hindsight block is the memory's");
      if (raw.type === "user") assert.equal(m.text, raw.text);
      if (raw.type === "idle") assert.equal(m.outcome, raw.outcome ?? null);
      if (raw.type !== "assistant") continue;
      assert.equal(m.model, `${raw.model.providerID}/${raw.model.id}`);
      assert.deepEqual([m.finish, m.cost], [raw.finish ?? null, raw.cost ?? null]);
      const t = raw.tokens;
      assert.deepEqual(m.tokens, t === undefined ? null
        : { input: t.input, output: t.output, reasoning: t.reasoning, cache_read: t.cache.read, cache_write: t.cache.write });
      const parts = raw.content as Msg[];
      assert.equal(m.text, parts.filter((p) => p.type === "text").map((p) => p.text).join("\n"), "reasoning is never text");
      const tools = parts.filter((p) => p.type === "tool");
      assert.deepEqual(m.tools.map((c) => [c.id, c.name, c.status, c.input, c.child, c.output.map((o) => o.text)]),
        tools.map((p) => [p.id, p.name, p.state.status, p.state.input, p.state.metadata?.sessionID ?? null, (p.state.content ?? []).map((o: Msg) => o.text)]));
    }
  }
});

test("the shapes the trail tells apart: an open step, a running call, an unknown, streaming, file or failed tool", () => {
  assert.deepEqual(read({ id: "msg_open", type: "assistant", agent: "lead", model: { id: "deepseek-flash", providerID: "deepseek" },
    time: { created: 1793724500000 }, content: [
      { type: "text", text: "starting the build" },
      { type: "tool", id: "call_1", name: "subagent", state: { status: "running", input: { agent: "builder", description: "do it", prompt: "p" }, metadata: {} }, time: { created: 1793724500100 } },
    ] }), msg("msg_open", "assistant", { agent: "lead", model: "deepseek/deepseek-flash", time: { created: 1793724500000, completed: null },
    text: "starting the build",
    tools: [call("call_1", "subagent", { status: "running", input: { agent: "builder", description: "do it", prompt: "p" }, time: { created: 1793724500100, ran: null, completed: null } })] }));

  const at = { created: 1, ran: null, completed: 2 };
  assert.deepEqual(read({ id: "msg_u", type: "assistant", model: { id: "m", providerID: "p" }, time: { created: 1, completed: 2 }, content: [
    { type: "tool", id: "c1", name: "edit", state: { status: "completed", input: { filePath: "a.txt" }, content: [{ type: "text", text: "ok" }] }, time: { created: 1, completed: 2 } },
    { type: "tool", id: "c2", name: "glob" },
    { type: "tool", id: "c3", name: "webfetch", state: { status: "streaming", input: '{"url":"https://x.test' } },
    { type: "tool", id: "c4", name: "write", state: { status: "completed", input: {}, content: [{ type: "file", uri: "file:///a.png", mime: "image/png", name: "a.png" }] } },
    { type: "tool", id: "c5", name: "shell", state: { status: "error", input: { command: "false" }, error: { type: "ToolError", message: "exit 1" } }, time: { created: 1, completed: 2 } },
    { type: "future-part", whatever: 1 },
  ] }), msg("msg_u", "assistant", { model: "p/m", time: { created: 1, completed: 2 }, tools: [
    call("c1", "edit", { input: { filePath: "a.txt" }, output: [text("ok")], time: at }),
    call("c2", "glob", { status: "unknown" }),
    call("c3", "webfetch", { status: "streaming", input: '{"url":"https://x.test' }),
    call("c4", "write", { input: {}, output: [{ type: "file", text: null, name: "a.png", uri: "file:///a.png", mime: "image/png" }] }),
    call("c5", "shell", { status: "error", input: { command: "false" }, error: { type: "ToolError", message: "exit 1", status: null }, time: at }),
  ] }));
});

test("the messages that are not steps: a bare step, a failed one, an idle, a shell, and kinds the contract has no word for", () => {
  const limited = { type: "ProviderError", message: "rate limited", status: 429 };
  assert.deepEqual(read({ id: "msg_bare", type: "assistant", time: { completed: 5 } }), msg("msg_bare", "assistant", { time: { created: null, completed: 5 } }));
  assert.deepEqual(read({ id: "m1", type: "assistant", model: { id: "m", providerID: "p" }, time: { created: 1, completed: 2 }, finish: "error", content: [], error: limited }),
    msg("m1", "assistant", { model: "p/m", time: { created: 1, completed: 2 }, finish: "error", error: limited }));
  assert.deepEqual(read({ id: "m2", type: "idle", time: { created: 3 }, outcome: "failed", error: limited }),
    msg("m2", "idle", { time: { created: 3, completed: null }, outcome: "failed", error: limited }));
  assert.deepEqual(read({ id: "sh1", type: "shell", time: { created: 1, completed: 6 }, status: "exited", command: "sleep 5", output: { output: "done\n", cursor: 5, size: 5 } }),
    msg("sh1", "shell", { time: { created: 1, completed: 6 }, status: "exited", command: "sleep 5", output: "done\n" }));
  for (const type of ["agent-switched", "skill", "compaction", "something-new"]) {
    assert.deepEqual(read({ id: "k", type, time: { created: 1 } }), msg("k", "other", { time: { created: 1, completed: null } }), type);
  }
});

test("the adapter reads a page at a time: the first asks oldest first, a later one passes the cursor; an empty page ends", async () => {
  const server = fakeOpenCode({ [S]: fixture("lead").slice(0, 3) }, { pageSize: 2 });
  const harness = inprocOpenCode(server.client, { log: () => {} });
  const first = await harness.messages({ id: S });
  assert.deepEqual(first.messages.map((m) => [m.id, m.session]), fixture("lead").slice(0, 2).map((m) => [m.id, S]));
  assert.deepEqual(server.calls[0], { sessionID: S, order: "asc", limit: MESSAGE_PAGE_LIMIT });
  assert.equal(typeof first.next, "string");
  const second = await harness.messages({ id: S, from: first.next as string });
  assert.deepEqual(server.calls[1], { sessionID: S, cursor: first.next, limit: MESSAGE_PAGE_LIMIT });
  assert.deepEqual(second.messages.map((m) => m.id), [fixture("lead")[2]?.id]);
  assert.equal(typeof second.next, "string", "OpenCode's last page still names a next");
  assert.deepEqual(await harness.messages({ id: S, from: second.next as string }), { messages: [], next: null });
});
