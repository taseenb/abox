// abox's handoff on Claude (src/reminder.ts): the lead's context from its own messages' usage (input
// plus cache), the window from the result; the PostToolUse reminder past the point and not before, never in a
// subagent, again only after 30k more tokens, at once on the core's ask (its words), `last` named; the PreToolUse check
// of mcp__abox__handoff (a subagent's refused, "not yet" below the point, a missing field refused, a good one kept and
// answered by `session`, a restart too). And the PreToolUse check of mcp__abox__ask_people: the lead's
// call accepted (its questions in `session`, the session asked, `handoff` then allowed below the point), a subagent's,
// a second and one with no rounds left refused. In-process, over a fake query() that calls the turn's hooks as Claude
// Code would.
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { ClaudeHarness } from "../src/harness.ts";
import { HANDED_OFF } from "../src/reminder.ts";
import { ASK_PEOPLE_TOOL, HANDOFF_TOOL } from "../src/roles.ts";
import type { QueryFn, QueryOptions, SDKMessage } from "../src/sdk.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const POLICY = join(import.meta.dirname, "..", "config", "managed-settings.json");
const MODEL = "anthropic/claude-sonnet-5-5";
const POINT = 300_000;
const HANDOFF = { goal: "Fix the README: it says npm i -D.", done: ["Found the line."], next: ["Run the tests."] };

/** One step of a fake turn: a lead's (or a subagent's) message with its usage, or a tool call's hook. */
type Step =
  | { tokens: number; parent?: string }
  | { post: string; agent?: string }
  | { pre: string; input?: unknown; agent?: string };

/** What each hook step got: the reminder's text, the refusal's reason, or null (nothing said). */
type Said = Array<string | null>;

function fakeQuery(turns: Step[][], said: Said, options: QueryOptions[]): QueryFn {
  let n = 0;
  return (params) => {
    const steps = turns[n++] ?? [];
    const o = params.options ?? {};
    options.push(o);
    return (async function* (): AsyncGenerator<SDKMessage> {
      yield { type: "system", subtype: "init", session_id: "sdk-lead" } as SDKMessage;
      for (const step of steps) {
        if ("tokens" in step) {
          // the context splits over input and both caches
          const usage = { input_tokens: step.tokens - 3000, cache_read_input_tokens: 2000, cache_creation_input_tokens: 1000, output_tokens: 7 };
          yield { type: "assistant", parent_tool_use_id: step.parent ?? null, session_id: "sdk-lead", uuid: `u${step.tokens}`,
            message: { id: `m${step.tokens}`, usage, content: [{ type: "text", text: "working" }] } } as SDKMessage;
          continue;
        }
        const event = "post" in step ? "PostToolUse" : "PreToolUse";
        const tool = "post" in step ? step.post : step.pre;
        let got: string | null = null;
        for (const m of o.hooks?.[event] ?? []) {
          if (m.matcher !== undefined && m.matcher !== tool) continue;
          for (const h of m.hooks) {
            const input = { hook_event_name: event, tool_name: tool, tool_input: "input" in step ? step.input : {}, tool_use_id: "t1",
              ...(step.agent !== undefined ? { agent_id: step.agent } : {}) };
            const out = (await h(input as never, "t1", { signal: new AbortController().signal })).hookSpecificOutput as
              { additionalContext?: string; permissionDecisionReason?: string } | undefined;
            got ??= out?.additionalContext ?? out?.permissionDecisionReason ?? null;
          }
        }
        said.push(got);
      }
      yield { type: "result", subtype: "success", is_error: false, num_turns: 1, result: "done", errors: [], total_cost_usd: 0, session_id: "sdk-lead",
        modelUsage: { "claude-sonnet-5-5": { inputTokens: 1, outputTokens: 1, cacheReadInputTokens: 0, cacheCreationInputTokens: 0, costUSD: 0,
          contextWindow: 200_000 } } } as SDKMessage;
    })();
  };
}

interface Rig {
  h: ClaudeHarness;
  id: string;
  said: Said;
  options: QueryOptions[];
  /** Runs the next turn to its end. */
  turn: () => Promise<void>;
  /** A harness over the same state folder (a restart). */
  again: () => ClaudeHarness;
}

async function rig(t: TestContext, turns: Step[][], handoff: { point: number; rounds?: number } | null = { point: POINT }): Promise<Rig> {
  const dir = mkdtempSync("/tmp/abox-cc-handoff-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const said: Said = [];
  const options: QueryOptions[] = [];
  const make = () => new ClaudeHarness({ query: fakeQuery(turns, said, options), bin: join(dir, "claude"), version: "test", tree: ROOT,
    stateDir: join(dir, "state"), policy: () => JSON.parse(readFileSync(POLICY, "utf8")) as Record<string, unknown>,
    env: { PATH: "/usr/bin:/bin", HOME: dir }, repoEnv: { workspace: join(dir, "w"), repoEnvDir: join(dir, "r"), proxyEnvFile: join(dir, "p") } });
  const h = make();
  const s = await h.create({ role: "lead", directory: ROOT, title: "t", model: MODEL, ...(handoff ? { handoff } : {}) });
  const turn = async () => {
    await h.prompt({ id: s.id, text: "Go on.", first: true });
    const deadline = Date.now() + 10_000;
    while ((await h.session({ id: s.id })).state === "busy") {
      if (Date.now() > deadline) throw new Error("the turn did not end");
      await new Promise((resolve) => setTimeout(resolve, 5));
    }
  };
  return { h, id: s.id, said, options, turn, again: make };
}

const reminded = (tokens: string) => `[abox] The context is at ${tokens} tokens (the handoff point is 300k). Hand off now:\n` +
  "1. Settle the task: wait for running subagents, and stop any that has run more than 5 minutes. Finish the file you are in the middle of. " +
  "Unfinished work is fine: list it.\n2. Call the handoff tool with the fields.\n3. When it answers Accepted, end your turn.";

test("the reminder comes after a tool call past the point, not before; the context is the lead's usage", async (t) => {
  const r = await rig(t, [[{ tokens: 120_000 }, { post: "Bash" }, { tokens: 312_000 }, { post: "Read" }]]);
  const fresh = await r.h.session({ id: r.id });
  assert.equal(fresh.context, null);
  assert.equal(fresh.handoff, null);
  assert.equal((await r.h.health()).reminder, "tool");
  await r.turn();
  assert.deepEqual(r.said, [null, reminded("312k")]);
  assert.deepEqual((await r.h.session({ id: r.id })).context, { tokens: 312_000, window: 200_000 });
  // abox's hooks: the Bash rewrite first, then the handoff check; the reminder after every tool
  const hooks = r.options[0]!.hooks!;
  assert.deepEqual(hooks.PreToolUse!.map((m) => m.matcher), ["Bash", undefined]);
  assert.deepEqual(hooks.PostToolUse!.map((m) => m.matcher), [undefined]);
});

test("a subagent gets no reminder and does not move the lead's context", async (t) => {
  const r = await rig(t, [[{ tokens: 100_000 }, { tokens: 400_000, parent: "toolu_task" }, { post: "Bash", agent: "a1" }, { post: "Bash" },
    { tokens: 305_000 }, { post: "Bash", agent: "a1" }, { post: "Bash" }]]);
  await r.turn();
  assert.deepEqual(r.said, [null, null, null, reminded("305k")]);
});

test("an ignored reminder comes again only after 30k more tokens; none after the handoff is accepted", async (t) => {
  const r = await rig(t, [[{ tokens: 10_000 }, { tokens: 312_000 }, { post: "Bash" }, { tokens: 330_000 }, { post: "Bash" }, { tokens: 342_000 }, { post: "Bash" },
    { pre: HANDOFF_TOOL, input: HANDOFF }, { tokens: 380_000 }, { post: "Bash" }]]);
  await r.turn();
  assert.deepEqual(r.said, [reminded("312k"), null, reminded("342k"), null, null]);
});

test("the core's ask reminds below the point, in its words; last is named", async (t) => {
  const r = await rig(t, [[{ tokens: 50_000 }, { post: "Bash" }], [{ tokens: 51_000 }, { post: "Bash" }, { post: "Bash" }],
    [{ tokens: 52_000 }, { post: "Bash" }], [{ tokens: 53_000 }, { post: "Bash" }]]);
  await r.turn();
  await r.h.handoff({ id: r.id, ask: "pause" });
  await r.turn();
  await r.h.handoff({ id: r.id, ask: "budget" });
  await r.turn();
  await r.h.handoff({ id: r.id, ask: "limit" });
  await r.turn();
  const first = r.said.map((x) => x?.split("\n")[0] ?? null);
  assert.deepEqual(first, [null, "[abox] A person paused this task. Hand off now:", null, "[abox] This task reached its budget. Hand off now:",
    "[abox] This is the task's last session. Hand off now:"]);
  await assert.rejects(r.h.handoff({ id: r.id, ask: "later" as never }), /ask is "later", want one of pause, budget, limit, answers, confirm/);
});

test("last changes the point's reminder", async (t) => {
  const r = await rig(t, [[{ tokens: 10_000 }, { tokens: 312_000 }, { post: "Bash" }]]);
  await r.h.handoff({ id: r.id, last: true });
  await r.turn();
  assert.equal(r.said[0]?.split("\n")[0], "[abox] The context is at 312k tokens (the handoff point is 300k). This is the task's last session. Hand off now:");
});

test("the handoff call: a subagent's refused, not yet below the point, a missing field refused, a good one kept", async (t) => {
  const r = await rig(t, [[{ tokens: 120_000 }, { pre: HANDOFF_TOOL, input: HANDOFF }, { tokens: 310_000 },
    { pre: HANDOFF_TOOL, input: HANDOFF, agent: "a1" }, { pre: HANDOFF_TOOL, input: { goal: "g", done: [] } },
    { pre: HANDOFF_TOOL, input: { ...HANDOFF, extra: "dropped" } }]]);
  await r.turn();
  assert.deepEqual(r.said, [
    "Not yet: the context is at 120k of 300k. Keep working. A reminder will say when.",
    "Only the lead can hand off. Report back to it instead.",
    "next is missing. Give it as a list of text (it may be empty).",
    null,
  ]);
  assert.deepEqual((await r.h.session({ id: r.id })).handoff, HANDOFF);
  assert.deepEqual((await r.again().session({ id: r.id })).handoff, HANDOFF, "kept across a restart");
});

test("a session with no point and no ask does not hand off; create refuses a bad point", async (t) => {
  const r = await rig(t, [[{ tokens: 900_000 }, { post: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF }]], null);
  await r.turn();
  assert.deepEqual(r.said, [null, "This session does not hand off. Keep working."]);
  await assert.rejects(r.h.create({ role: "lead", directory: ROOT, title: "t", model: MODEL, handoff: { point: 0 } }), /handoff.point is 0/);
});

test("after its accepted handoff the lead's every tool call is refused; a subagent's goes on", async (t) => {
  const r = await rig(t, [[{ tokens: 10_000 }, { tokens: 310_000 }, { pre: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF }, { pre: "Bash" },
    { pre: "Read" }, { pre: "Read", agent: "a1" }, { pre: HANDOFF_TOOL, input: HANDOFF }]]);
  await r.turn();
  assert.deepEqual(r.said, [null, null, HANDED_OFF, HANDED_OFF, null, HANDED_OFF]);
});

test("the point counts only 20,000 past the session's first read; an ask comes at once", async (t) => {
  const r = await rig(t, [[{ tokens: 18_000 }, { post: "Bash" }, { tokens: 25_000 }, { post: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF },
    { tokens: 38_000 }, { post: "Bash" }]], { point: 20_000 });
  await r.turn();
  assert.deepEqual(r.said.map((x) => x?.split("\n")[0] ?? null), [null, null,
    "Not yet: the context is at 25k of 38k. Keep working. A reminder will say when.",
    "[abox] The context is at 38k tokens (the handoff point is 20k). Hand off now:"]);
  const asked = await rig(t, [[{ tokens: 18_000 }, { post: "Bash" }], [{ tokens: 19_000 }, { post: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF }]],
    { point: 20_000 });
  await asked.turn();
  await asked.h.handoff({ id: asked.id, ask: "pause" });
  await asked.turn();
  assert.deepEqual(asked.said.map((x) => x?.split("\n")[0] ?? null), [null, "[abox] A person paused this task. Hand off now:", null]);
});

const QUESTION = { topic: "Package manager", question: "Should the README say npm?", recommended: "npm", options: ["pnpm"] };
const ASKED = "[abox] You asked the people. Call `handoff` with your work so far, then end your turn.\n" +
  "1. Settle the task: wait for running subagents, and stop any that has run more than 5 minutes. Finish the file you are in the middle of. " +
  "Unfinished work is fine: list it.\n2. Call the handoff tool with the fields.\n3. When it answers Accepted, end your turn.";

test("the lead's ask_people: kept, asked once, the reminder after the next call, handoff below the point, then none", async (t) => {
  const r = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [{ ...QUESTION, extra: "dropped" }] } },
    { post: ASK_PEOPLE_TOOL }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }, { post: "Bash" }, { post: "Bash" },
    { pre: HANDOFF_TOOL, input: HANDOFF }, { pre: "Bash" }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }]],
  { point: POINT, rounds: 2 });
  assert.equal((await r.h.session({ id: r.id })).questions, null);
  await r.turn();
  assert.deepEqual(r.said, [null, null, "You asked already. Call `handoff` now.", ASKED, null, null, HANDED_OFF, HANDED_OFF]);
  const s = await r.h.session({ id: r.id });
  assert.deepEqual([s.questions, s.handoff], [[QUESTION], HANDOFF]);
  assert.deepEqual((await r.again().session({ id: r.id })).questions, [QUESTION], "kept across a restart");
});

test("ask_people: a subagent's refused, a malformed one refused with its problem, none kept", async (t) => {
  const r = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] }, agent: "a1" },
    { pre: ASK_PEOPLE_TOOL, input: { questions: [] } }, { pre: ASK_PEOPLE_TOOL, input: { questions: [{ ...QUESTION, recommended: "" }] } },
    { post: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF }]], { point: POINT, rounds: 1 });
  await r.turn();
  assert.deepEqual(r.said, ["Only the lead can ask the people. Report the question to the lead.", "questions is empty. Ask at least one question.",
    "questions[0].recommended is missing. Give it as text.", null, "Not yet: the context is at 50k of 300k. Keep working. A reminder will say when."]);
  assert.equal((await r.h.session({ id: r.id })).questions, null);
});

test("ask_people with no rounds left is refused; create refuses bad rounds", async (t) => {
  const NO_ROUNDS = "This task has no question rounds left. Decide yourself, and record the decision in your handoff.";
  for (const handoff of [{ point: POINT }, { point: POINT, rounds: 0 }, null]) {
    const r = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }]], handoff);
    await r.turn();
    assert.deepEqual(r.said, [NO_ROUNDS], JSON.stringify(handoff));
    assert.equal((await r.h.session({ id: r.id })).questions, null);
  }
  const r = await rig(t, []);
  for (const rounds of [-1, 1.5, "2"]) {
    await assert.rejects(r.h.create({ role: "lead", directory: ROOT, title: "t", model: MODEL, handoff: { point: 5, rounds: rounds as number } }),
      /handoff\.rounds is .*, want a whole number, 0 or more/);
  }
});

test("ask_people while the core asked a pause, a budget, the last session or a confirmation: refused, the ask kept", async (t) => {
  const PUT = "Put your questions in the handoff's `questions`.";
  const refused = {
    pause: `A person paused this task. Hand off now. ${PUT}`,
    budget: `This task reached its budget. Hand off now. ${PUT}`,
    confirm: `A person changed a decision. Settle your work and call \`handoff\`; abox continues after the change is confirmed. ${PUT}`,
  } as const;
  for (const [ask, why] of Object.entries(refused) as Array<[keyof typeof refused, string]>) {
    const r = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }, { post: ASK_PEOPLE_TOOL },
      { post: "Bash" }, { pre: HANDOFF_TOOL, input: HANDOFF }]], { point: POINT, rounds: 2 });
    await r.h.handoff({ id: r.id, ask });
    await r.turn();
    assert.equal(r.said[0], why, ask);
    // the core's ask is kept: the reminder after the next call says it, and the handoff is accepted below the point
    assert.equal(r.said[2]?.split("\n")[0]?.startsWith(`[abox] ${why.split(".")[0]}.`), true, `${ask}: ${r.said[2]}`);
    assert.deepEqual([r.said[1], r.said[3]], [null, null], ask);
    const s = await r.h.session({ id: r.id });
    assert.deepEqual([s.questions, s.handoff], [null, HANDOFF], `${ask}: no questions kept`);
  }
  // the task's last session, marked as the core marks it (`last`, no ask): refused in the limit's words;
  // below the handoff point it keeps working (its handoff would be refused), past it, it hands off now
  const last = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }]], { point: POINT, rounds: 2 });
  await last.h.handoff({ id: last.id, last: true });
  await last.turn();
  assert.deepEqual(last.said, [`This is the task's last session. Keep working, and when you hand off, put your questions in the handoff's \`questions\`.`]);
  assert.equal((await last.h.session({ id: last.id })).questions, null);
  const due = await rig(t, [[{ tokens: 10_000 }, { tokens: 312_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }]], { point: POINT, rounds: 2 });
  await due.h.handoff({ id: due.id, last: true });
  await due.turn();
  assert.deepEqual(due.said, [`This is the task's last session. Hand off now. ${PUT}`]);
  assert.equal((await due.h.session({ id: due.id })).questions, null);
  // with no ask from the core, it is accepted
  const free = await rig(t, [[{ tokens: 50_000 }, { pre: ASK_PEOPLE_TOOL, input: { questions: [QUESTION] } }]], { point: POINT, rounds: 2 });
  await free.turn();
  assert.deepEqual(free.said, [null]);
  assert.deepEqual((await free.h.session({ id: free.id })).questions, [QUESTION]);
});

test("the core's confirm reminds in its words", async (t) => {
  const r = await rig(t, [[{ tokens: 50_000 }, { post: "Bash" }]]);
  await r.h.handoff({ id: r.id, ask: "confirm" });
  await r.turn();
  assert.equal(r.said[0]?.split("\n")[0], "[abox] A person changed a decision. Settle your work and call `handoff`; abox continues after the change is confirmed.");
});
