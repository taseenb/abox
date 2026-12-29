// abox's handoff on OpenCode: the plugin's hooks over fake events and calls (the reminder past the point and
// not before, never a subagent's, the 30k repeat, an ask, each refusal of the handoff call), the file the extension
// writes and removes, and the session's context and handoff read from its messages. And the lead's
// abox_ask_people call: accepted once (then the reminder after the next call, the handoff below the point), a
// subagent's, a second and one with no rounds left refused; the questions read back; create's rounds in the file.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { askedEntry, handoffsFile, readHandoffs, readSession, setHandoff } from "../src/handoff.ts";

const template = join(import.meta.dirname, "..", "config", "abox-repo-env.js");
type Inv = Record<string, unknown>;
type Hook = (inv: Inv) => void;

async function plugin(dir: string) {
  const text = readFileSync(template, "utf8").replace(/__ABOX_[A-Z_]+__/g, JSON.stringify(join(dir, "none")));
  const file = join(dir, `plugin-${Math.random()}.mjs`);
  writeFileSync(file, text);
  const mod = (await import(pathToFileURL(file).href)) as { default: { setup: (ctx: unknown) => Promise<unknown> } };
  const hooks: Record<string, Hook> = {};
  let push: (event: unknown) => void = () => {};
  const queue: unknown[] = [];
  let wake: (() => void) | null = null;
  push = (event) => {
    queue.push(event);
    wake?.();
  };
  await mod.default.setup({
    shell: { hook: async () => {} },
    tool: { hook: async (name: string, fn: Hook) => void (hooks[name] = fn) },
    event: {
      subscribe: ({ signal }: { signal: AbortSignal }) => ({
        async *[Symbol.asyncIterator]() {
          while (!signal.aborted) {
            while (queue.length > 0) yield queue.shift();
            await new Promise<void>((resolve) => (wake = resolve));
          }
        },
      }),
    },
  });
  const tick = () => new Promise((resolve) => setImmediate(resolve));
  return {
    async event(type: string, data: Record<string, unknown>) {
      push({ type, data });
      await tick();
    },
    async step(sessionID: string, input: number) {
      push({ type: "session.step.ended", data: { sessionID, tokens: { input, output: 5, reasoning: 0, cache: { read: 0, write: 0 } } } });
      await tick();
    },
    after(sessionID: string, tool = "bash", result: unknown = { content: "ok" }): string {
      const inv: Inv = { tool, sessionID, status: "completed", result };
      hooks["execute.after"]!(inv);
      const content = (inv.result as { content: unknown }).content;
      return typeof content === "string" ? content : content === undefined ? "(none)" : JSON.stringify(content);
    },
    before(sessionID: string, tool = "abox_handoff"): string | null {
      try {
        hooks["execute.before"]!({ tool, sessionID, input: {} });
        return null;
      } catch (error) {
        return (error as Error).message;
      }
    },
  };
}

async function withDir(fn: (dir: string, file: string) => Promise<void>) {
  const dir = mkdtempSync(join(tmpdir(), "abox-handoff-"));
  const saved = process.env.OPENCODE_DB;
  process.env.OPENCODE_DB = join(dir, "opencode.db");
  try {
    await fn(dir, handoffsFile()!);
  } finally {
    if (saved === undefined) delete process.env.OPENCODE_DB;
    else process.env.OPENCODE_DB = saved;
    rmSync(dir, { recursive: true, force: true });
  }
}

const REMINDER = "[abox] The context is at 120k tokens (the handoff point is 100k). Hand off now:";

test("the reminder: past the point and not before, the lead only, again after 30k more, an ask at once", async () => {
  await withDir(async (dir, file) => {
    setHandoff(file, "ses_lead", () => ({ point: 100_000 }));
    const p = await plugin(dir);
    await p.step("ses_lead", 10_000);
    await p.step("ses_lead", 90_000);
    assert.equal(p.after("ses_lead"), "ok");
    assert.match(p.before("ses_lead")!, /^Not yet: the context is at 90k of 100k\. Keep working\./);
    await p.step("ses_lead", 120_000);
    const reminded = p.after("ses_lead");
    assert.ok(reminded.startsWith(`ok\n\n${REMINDER}\n1. Settle the task:`), reminded);
    assert.ok(reminded.endsWith("3. When it answers Accepted, end your turn."));
    assert.equal(p.after("ses_lead"), "ok", "once per 30k");
    await p.step("ses_lead", 150_000);
    assert.match(p.after("ses_lead"), /The context is at 150k tokens/);
    // an ask reminds at once, and `last` adds its sentence
    setHandoff(file, "ses_lead", (e) => askedEntry(e, "pause", true));
    assert.match(p.after("ses_lead"), /\[abox\] A person paused this task\. This is the task's last session\. Hand off now:/);
    assert.equal(p.after("ses_lead"), "ok");
    // a result in parts gets a text part; a structured output alone is kept, the reminder after the next call
    setHandoff(file, "ses_lead", (e) => askedEntry(e, "budget", false));
    assert.equal(p.after("ses_lead", "read", { output: { n: 1 } }), "(none)");
    assert.match(p.after("ses_lead", "read", { content: [{ type: "text", text: "x" }] }), /"text":"\[abox\] This task reached its budget\./);
    // a subagent: no reminder, and its handoff refused
    await p.event("session.created", { sessionID: "ses_sub", parentID: "ses_lead" });
    await p.step("ses_sub", 500_000);
    assert.equal(p.after("ses_sub"), "ok");
    assert.equal(p.before("ses_sub"), "Only the lead can hand off. Report back to it instead.");
    // a session that does not hand off
    assert.equal(p.before("ses_other"), "This session does not hand off. Keep working.");
    // the lead's call past the point goes on; once accepted, no reminder
    assert.equal(p.before("ses_lead"), null);
    p.after("ses_lead", "abox_handoff", { content: "Accepted. End your turn now and call no other tool." });
    await p.step("ses_lead", 400_000);
    assert.equal(p.after("ses_lead"), "ok");
  });
});

const HANDED_OFF = "You handed off. End your turn now.";

test("after its accepted handoff the lead's every tool call is refused; a subagent's goes on", async () => {
  await withDir(async (dir, file) => {
    setHandoff(file, "ses_lead", () => ({ point: 100_000 }));
    const p = await plugin(dir);
    await p.step("ses_lead", 10_000);
    await p.step("ses_lead", 120_000);
    await p.event("session.created", { sessionID: "ses_sub", parentID: "ses_lead" });
    assert.equal(p.before("ses_lead", "bash"), null);
    assert.equal(p.before("ses_lead"), null);
    p.after("ses_lead", "abox_handoff", { content: "Accepted. End your turn now and call no other tool." });
    for (const tool of ["bash", "read", "subagent", "abox_handoff"]) assert.equal(p.before("ses_lead", tool), HANDED_OFF, tool);
    assert.equal(p.before("ses_sub", "bash"), null, "the subagent is not refused");
  });
});

test("the point counts only 20,000 past the session's first read; an ask comes at once", async () => {
  await withDir(async (dir, file) => {
    setHandoff(file, "ses_lead", () => ({ point: 20_000 }));
    const p = await plugin(dir);
    await p.step("ses_lead", 18_000);
    assert.equal(p.after("ses_lead"), "ok");
    await p.step("ses_lead", 25_000);
    assert.equal(p.after("ses_lead"), "ok", "no reminder at 25k: the base is 18k");
    assert.match(p.before("ses_lead")!, /^Not yet: the context is at 25k of 38k\./);
    await p.step("ses_lead", 38_000);
    assert.match(p.after("ses_lead"), /\[abox\] The context is at 38k tokens \(the handoff point is 20k\)\. Hand off now:/);
    setHandoff(file, "ses_ask", () => ({ point: 20_000 }));
    await p.step("ses_ask", 18_000);
    await p.step("ses_ask", 19_000);
    assert.equal(p.after("ses_ask"), "ok");
    setHandoff(file, "ses_ask", (e) => askedEntry(e, "pause", false));
    assert.match(p.after("ses_ask"), /\[abox\] A person paused this task\. Hand off now:/);
    assert.equal(p.before("ses_ask"), null, "an ask's handoff goes on below the point");
  });
});

test("the file: written for a lead session, an ask kept with last, removed", async () => {
  await withDir(async (_dir, file) => {
    setHandoff(file, "a", () => ({ point: 1000 }));
    setHandoff(file, "a", (e) => askedEntry(e, "limit", true));
    setHandoff(file, "b", () => ({ point: 5 }));
    assert.deepEqual(readHandoffs(file), { a: { point: 1000, ask: "limit", last: true }, b: { point: 5 } });
    setHandoff(file, "a", (e) => askedEntry(e, undefined, false));
    assert.deepEqual(readHandoffs(file).a, { point: 1000, ask: "limit", last: true });
    setHandoff(file, "a", () => null);
    assert.deepEqual(readHandoffs(file), { b: { point: 5 } });
  });
});

test("the session's context and handoff come from its newest messages", () => {
  const handoff = { goal: "g", done: ["d"], next: ["n"] };
  const tool = (status: string, input: unknown) => ({ type: "tool", name: "abox_handoff", state: { status, input } });
  const newest = [
    { type: "assistant", content: [tool("completed", handoff)], tokens: { input: 1000, output: 3, cache: { read: 200, write: 30 } } },
    { type: "assistant", content: [], tokens: { input: 1, cache: { read: 0, write: 0 } } },
  ];
  assert.deepEqual(readSession(newest), { tokens: 1230, handoff, questions: null });
  assert.deepEqual(readSession([{ type: "assistant", content: [tool("completed", { goal: "" })], tokens: { input: 5 } }]), { tokens: 5, handoff: null, questions: null });
  assert.deepEqual(readSession([{ type: "assistant", content: [tool("error", handoff)] }]), { tokens: null, handoff: null, questions: null });
  assert.deepEqual(readSession([]), { tokens: null, handoff: null, questions: null });
});

test("the harness: create's point and the handoff op go to the file; session answers the context, the window and the handoff", async () => {
  const { inprocOpenCode } = await import("../src/adapter.ts");
  await withDir(async (_dir, file) => {
    const handoff = { goal: "g", done: [], next: ["n"] };
    let messages: unknown[] = [];
    const client = {
      server: { info: async () => ({ version: "2.4.1", pid: 7 }) },
      plugin: { list: async () => ({ data: [{ id: "p" }] }) },
      session: {
        create: async () => ({ id: "ses_1" }),
        get: async ({ sessionID }: { sessionID: string }) => ({ id: sessionID, agent: "lead", model: { providerID: "p", id: "m" } }),
      },
      message: { list: async (q: { order?: string; limit?: number }) => ({ data: q.order === "desc" ? messages.slice(0, q.limit) : [] }) },
      model: { list: async () => ({ data: [{ providerID: "p", id: "m", limit: { context: 400_000 } }] }) },
    };
    const runtime = inprocOpenCode(client as never, { log: () => {}, handoffs: file });
    assert.equal((await runtime.health()).reminder, "tool", "abox's plugin adds the reminder to the lead's tool result");
    const options = { role: "lead" as const, directory: "/w", title: "t", model: "p/m" };
    await assert.rejects(runtime.create({ ...options, handoff: { point: 0 } }), /handoff.point/);
    await runtime.create({ ...options, handoff: { point: 300_000 } });
    assert.deepEqual(readHandoffs(file), { ses_1: { point: 300_000 } });
    await assert.rejects(runtime.handoff({ id: "ses_1", ask: "later" as never }), /ask must be one of pause, budget, limit, answers, confirm/);
    await runtime.handoff({ id: "ses_1", ask: "budget", last: true });
    assert.deepEqual(readHandoffs(file), { ses_1: { point: 300_000, ask: "budget", last: true } });
    // no message yet: no context, no handoff
    let session = await runtime.session({ id: "ses_1" });
    assert.deepEqual([session.context, session.handoff], [null, null]);
    messages = [
      { type: "assistant", content: [{ type: "tool", name: "abox_handoff", state: { status: "completed", input: { ...handoff, extra: 1 } } }],
        tokens: { input: 200_000, output: 10, reasoning: 0, cache: { read: 50_000, write: 1_000 } } },
    ];
    session = await runtime.session({ id: "ses_1" });
    assert.deepEqual(session.context, { tokens: 251_000, window: 400_000 });
    assert.deepEqual(session.handoff, handoff, "checked again: unknown fields dropped");
    // a server without the file's place refuses a point
    await assert.rejects(inprocOpenCode(client as never, { log: () => {} }).create({ ...options, handoff: { point: 5 } }), /no place/);
  });
});

const QUESTION = { topic: "Package manager", question: "Should the README say npm?", recommended: "npm", options: ["pnpm"] };
const ASKED_ALREADY = "You asked already. Call `handoff` now.";
const NO_ROUNDS = "This task has no question rounds left. Decide yourself, and record the decision in your handoff.";
const ACCEPTED_ASK = { content: "Accepted. abox posts your questions when your turn ends. Now call `handoff` with your work so far, then end your turn." };

test("the lead's ask_people: accepted once, the reminder after the next call, the handoff below the point, then none", async () => {
  await withDir(async (dir, file) => {
    setHandoff(file, "ses_lead", () => ({ point: 100_000, rounds: 2 }));
    const p = await plugin(dir);
    await p.step("ses_lead", 10_000);
    await p.step("ses_lead", 40_000);
    assert.match(p.before("ses_lead")!, /^Not yet: the context is at 40k of 100k\./);
    assert.equal(p.before("ses_lead", "abox_ask_people"), null);
    // the server's refusal of the shape leaves the session unasked
    p.after("ses_lead", "abox_ask_people", { content: "questions is empty. Ask at least one question." });
    assert.equal(p.before("ses_lead", "abox_ask_people"), null);
    assert.equal(p.after("ses_lead", "abox_ask_people", ACCEPTED_ASK), ACCEPTED_ASK.content, "no reminder on its own answer");
    assert.equal(p.before("ses_lead", "abox_ask_people"), ASKED_ALREADY);
    const reminded = p.after("ses_lead");
    assert.ok(reminded.startsWith("ok\n\n[abox] You asked the people. Call `handoff` with your work so far, then end your turn.\n1. Settle the task:"), reminded);
    assert.equal(p.after("ses_lead"), "ok", "once per 30k");
    assert.equal(p.before("ses_lead"), null, "the handoff goes on below the point");
    p.after("ses_lead", "abox_handoff", { content: "Accepted. End your turn now and call no other tool." });
    assert.equal(p.before("ses_lead", "abox_ask_people"), HANDED_OFF);
  });
});

test("ask_people: a subagent's refused, none with no rounds left, a session the core marked asked", async () => {
  await withDir(async (dir, file) => {
    setHandoff(file, "ses_lead", () => ({ point: 100_000, rounds: 1 }));
    setHandoff(file, "ses_none", () => ({ point: 100_000 }));
    setHandoff(file, "ses_zero", () => ({ point: 100_000, rounds: 0 }));
    setHandoff(file, "ses_asked", () => ({ point: 100_000, rounds: 1, ask: "answers" }));
    const p = await plugin(dir);
    await p.event("session.created", { sessionID: "ses_sub", parentID: "ses_lead" });
    assert.equal(p.before("ses_sub", "abox_ask_people"), "Only the lead can ask the people. Report the question to the lead.");
    p.after("ses_sub", "abox_ask_people", ACCEPTED_ASK);
    assert.equal(p.before("ses_lead", "abox_ask_people"), null, "a subagent's call does not count");
    for (const id of ["ses_none", "ses_zero", "ses_other"]) assert.equal(p.before(id, "abox_ask_people"), NO_ROUNDS, id);
    assert.equal(p.before("ses_asked", "abox_ask_people"), ASKED_ALREADY);
    // the core's confirm, in its words
    setHandoff(file, "ses_lead", (e) => askedEntry(e, "confirm", false));
    assert.match(p.after("ses_lead"), /\[abox\] A person changed a decision\. Settle your work and call `handoff`; abox continues after the change is confirmed\.\n1\./);
  });
});

test("ask_people while the core asked a pause, a budget, the last session or a confirmation: refused, the ask kept", async () => {
  const PUT = "Put your questions in the handoff's `questions`.";
  const refused: Record<string, string> = {
    pause: `A person paused this task. Hand off now. ${PUT}`,
    budget: `This task reached its budget. Hand off now. ${PUT}`,
    confirm: `A person changed a decision. Settle your work and call \`handoff\`; abox continues after the change is confirmed. ${PUT}`,
  };
  await withDir(async (dir, file) => {
    const p = await plugin(dir);
    for (const [ask, why] of Object.entries(refused)) {
      setHandoff(file, "ses_lead", () => askedEntry({ point: 100_000, rounds: 2 }, ask as never, false));
      assert.equal(p.before("ses_lead", "abox_ask_people"), why, ask);
      p.after("ses_lead", "abox_ask_people", { content: why });
      assert.equal(readHandoffs(file).ses_lead?.ask, ask, `${ask}: the core's ask is kept`);
      assert.equal(p.before("ses_lead"), null, `${ask}: the handoff goes on`);
    }
    // the task's last session, as the handoff op marks it (`last`, no ask): refused in the limit's words;
    // below the handoff point it keeps working (its handoff would be refused), past it, it hands off now
    setHandoff(file, "ses_last", () => askedEntry({ point: 100_000, rounds: 2 }, undefined, true));
    assert.equal(p.before("ses_last", "abox_ask_people"),
      "This is the task's last session. Keep working, and when you hand off, put your questions in the handoff's `questions`.");
    await p.step("ses_last", 10_000);
    await p.step("ses_last", 120_000);
    assert.equal(p.before("ses_last", "abox_ask_people"), `This is the task's last session. Hand off now. ${PUT}`);
    // with no ask from the core, it is accepted
    setHandoff(file, "ses_free", () => ({ point: 100_000, rounds: 2 }));
    assert.equal(p.before("ses_free", "abox_ask_people"), null);
  });
});

test("the questions come from the newest accepted ask_people call; create's rounds and the asked session go to the file", async () => {
  const ask = (status: string, input: unknown) => ({ type: "tool", name: "abox_ask_people", state: { status, input } });
  assert.deepEqual(readSession([
    { type: "assistant", content: [ask("completed", { questions: [] })], tokens: { input: 9 } },
    { type: "assistant", content: [ask("error", { questions: [{ ...QUESTION, topic: "other" }] })] },
    { type: "assistant", content: [ask("completed", { questions: [{ ...QUESTION, extra: 1 }] })] },
  ]), { tokens: 9, handoff: null, questions: [QUESTION] });
  const { inprocOpenCode } = await import("../src/adapter.ts");
  await withDir(async (_dir, file) => {
    let messages: unknown[] = [];
    const client = {
      server: { info: async () => ({ version: "2.4.1", pid: 7 }) },
      plugin: { list: async () => ({ data: [{ id: "p" }] }) },
      session: {
        create: async () => ({ id: "ses_1" }),
        get: async ({ sessionID }: { sessionID: string }) => ({ id: sessionID, agent: "lead", model: { providerID: "p", id: "m" } }),
      },
      message: { list: async (q: { order?: string; limit?: number }) => ({ data: q.order === "desc" ? messages.slice(0, q.limit) : [] }) },
      model: { list: async () => ({ data: [] }) },
    };
    const runtime = inprocOpenCode(client as never, { log: () => {}, handoffs: file });
    const options = { role: "lead" as const, directory: "/w", title: "t", model: "p/m" };
    for (const rounds of [-1, 1.5]) await assert.rejects(runtime.create({ ...options, handoff: { point: 5, rounds } }), /handoff.rounds must be a whole number, 0 or more/);
    await runtime.create({ ...options, handoff: { point: 300_000, rounds: 3 } });
    assert.deepEqual(readHandoffs(file), { ses_1: { point: 300_000, rounds: 3 } });
    assert.equal((await runtime.session({ id: "ses_1" })).questions, null);
    messages = [{ type: "assistant", content: [ask("completed", { questions: [QUESTION] })], tokens: { input: 1 } }];
    assert.deepEqual((await runtime.session({ id: "ses_1" })).questions, [QUESTION]);
    assert.deepEqual(readHandoffs(file), { ses_1: { point: 300_000, rounds: 3, ask: "answers" } }, "the session counts as asked");
    // a later ask of the core is kept
    await runtime.handoff({ id: "ses_1", ask: "confirm" });
    await runtime.session({ id: "ses_1" });
    assert.equal(readHandoffs(file).ses_1?.ask, "confirm");
  });
});
