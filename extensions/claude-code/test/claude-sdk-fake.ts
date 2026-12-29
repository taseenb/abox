// A fake of the Claude Agent SDK's query() for the claude-code extension's tests (the service gets it from the
// extension's test/start.ts): each call answers what the real SDK streams for one turn, as recorded from its sdk.d.ts shapes:
// `system`/`init` with the session id (the resumed one when `resume` is given), the lead's Task call to the builder,
// the builder's own message (parent_tool_use_id), the Task's result, the lead's text, then the `result` with the
// cumulative cost. FAKE_SDK_LOG, when set, gets one JSON line per call: the options the service gave (no functions).
// FAKE_SDK_STDERR: a stderr chunk given to the service. FAKE_SDK_HOLD: the turn waits for its abort before the result (an interrupt's test).
// With `includePartialMessages` (the ask's stream), the lead's last text comes first as stream events (the builder's too,
// under its Task call, which a reader passes over).
import { appendFileSync } from "node:fs";
import { randomUUID } from "node:crypto";

interface Options {
  abortController?: AbortController;
  resume?: string;
  model?: string;
  hooks?: { PreToolUse?: Array<{ hooks: Array<(input: unknown, id: string | undefined, o: { signal: AbortSignal }) => Promise<Record<string, unknown>>> }> };
  [key: string]: unknown;
}

let spent = 0;

export function query(params: { prompt: string; options?: Options }) {
  const options = params.options ?? {};
  const signal = options.abortController?.signal;
  const session = options.resume ?? randomUUID();
  if (process.env.FAKE_SDK_LOG) {
    const shown = JSON.parse(JSON.stringify(options, (_k, v) => (typeof v === "function" ? "[function]" : v))) as Record<string, unknown>;
    appendFileSync(process.env.FAKE_SDK_LOG, `${JSON.stringify({ prompt: params.prompt, options: shown })}\n`);
  }
  // FAKE_SDK_STDERR: what the Claude Code process writes to its stderr (its debug log's text)
  if (process.env.FAKE_SDK_STDERR && typeof options.stderr === "function") (options.stderr as (d: string) => void)(process.env.FAKE_SDK_STDERR);
  async function* stream() {
    yield { type: "system", subtype: "init", session_id: session, model: options.model };
    // the hook a Bash call would run (the repo-env rewrite), answered into the log
    const hook = options.hooks?.PreToolUse?.[0]?.hooks?.[0];
    if (hook && process.env.FAKE_SDK_LOG) {
      const out = await hook({ hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: { command: "echo $ABOX_SLOT" }, tool_use_id: "b1",
        cwd: process.env.FAKE_SDK_CWD }, "b1", { signal: signal ?? new AbortController().signal });
      appendFileSync(process.env.FAKE_SDK_LOG, `${JSON.stringify({ hook: out })}\n`);
    }
    const task = `toolu_${randomUUID().slice(0, 8)}`;
    yield { type: "assistant", parent_tool_use_id: null, session_id: session, uuid: randomUUID(),
      message: { id: `msg_${randomUUID()}`, model: options.model, stop_reason: "tool_use", usage: { input_tokens: 10, output_tokens: 5 },
        content: [{ type: "text", text: "I will ask the builder." },
          { type: "tool_use", id: task, name: "Task", input: { subagent_type: "builder", description: "build it", prompt: "do it" } }] } };
    yield { type: "assistant", parent_tool_use_id: task, session_id: session, uuid: randomUUID(),
      message: { id: `msg_${randomUUID()}`, model: options.model, stop_reason: "end_turn", usage: { input_tokens: 4, output_tokens: 2 },
        content: [{ type: "text", text: "Built." }] } };
    yield { type: "user", parent_tool_use_id: null, session_id: session,
      message: { role: "user", content: [{ type: "tool_result", tool_use_id: task, content: [{ type: "text", text: "Built." }] }] } };
    if (options.includePartialMessages === true) {
      const delta = (text: string, parent: string | null) => ({ type: "stream_event", parent_tool_use_id: parent, session_id: session, uuid: randomUUID(),
        event: { type: "content_block_delta", index: 0, delta: { type: "text_delta", text } } });
      yield delta("Built", task);
      yield { type: "stream_event", parent_tool_use_id: null, session_id: session, uuid: randomUUID(), event: { type: "message_start" } };
      yield delta("o", null);
      yield delta("k", null);
    }
    if (process.env.FAKE_SDK_HOLD) {
      await new Promise<void>((resolve) => signal?.addEventListener("abort", () => resolve(), { once: true }));
      throw Object.assign(new Error("Claude Code process aborted by user"), { name: "AbortError" });
    }
    yield { type: "assistant", parent_tool_use_id: null, session_id: session, uuid: randomUUID(),
      message: { id: `msg_${randomUUID()}`, model: options.model, stop_reason: "end_turn", usage: { input_tokens: 3, output_tokens: 1 },
        content: [{ type: "text", text: "ok" }] } };
    spent += 0.25;
    yield { type: "result", subtype: "success", is_error: false, num_turns: 2, stop_reason: "end_turn", result: "ok", session_id: session,
      total_cost_usd: spent, errors: [],
      modelUsage: { [String(options.model)]: { inputTokens: 17, outputTokens: 8, cacheReadInputTokens: 2, cacheCreationInputTokens: 1, costUSD: spent } } };
  }
  const it = stream();
  return Object.assign(it, { interrupt: async () => {} });
}
