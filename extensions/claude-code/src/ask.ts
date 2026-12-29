// agent-harness@1's `ask` on the Claude Agent SDK: one query() with its own options, never a run's: no tool (`tools: []`,
// nothing allowed, dontAsk and canUseTool deny any call), no settings source, no hook, no MCP server, no subagent, one
// turn, not saved to Claude Code's transcripts; its system prompt the ask's instructions and the context; its folder an
// empty private one under the service's state folder, removed after. Nothing goes to the harness's sessions. One at a
// time; aborted past its bound, or when its request closes (the next question need not wait for the query to end). Its
// output is capped before the turn (CLAUDE_CODE_MAX_OUTPUT_TOKENS), the 64 KiB cut the last guard. The answer is the
// result's text, its cost the result's estimate (unpriced on a sign-in, as runs are). The model's failure is `failed`;
// its provider refusing the box's sign-in or key (the SDK's own error code, never its words) is `rejected`. A model it
// cannot run is `model_unusable`, its words the reason alone: the caller names the model.
// `askStream` (agent-harness@1 revision 2) is the same ask with the SDK's partial messages: each text delta of the
// model's own message is given as it comes (a turn that sent none gives the result's text as one).
import { randomUUID } from "node:crypto";
import { mkdirSync, rmSync } from "node:fs";
import { join } from "node:path";

import { ASK_TIMEOUT_MS, answerText, askInstructions, askRequest } from "../contracts/agent-harness@1/ask.ts";
import {
  type AskAnswer,
  type AskCall,
  type AskRequest,
  type AskStreamCall,
  type AskStreamEnd,
  HarnessError,
} from "../contracts/agent-harness@1/types.ts";
import { modelOf } from "./catalog.ts";
import { maskLog } from "./masklog.ts";
import type { ContentBlock, QueryFn, QueryOptions, SDKMessage } from "./sdk.ts";

/** What a tool call in an ask is told (the model is offered none). */
const ASK_DENIAL = "this session has no tool: answer from the context you were given";
const BUSY = "another question is being answered: ask again when it is done";
/** What a cancelled ask throws: its request closed, nobody reads it. */
export const CANCELLED = "the question was cancelled: its request closed";
/** An answer's output tokens at most (the Claude Code process's CLAUDE_CODE_MAX_OUTPUT_TOKENS for the ask's turn). */
export const ASK_MAX_OUTPUT_TOKENS = 4096;
/** The SDK's error codes (SDKAssistantMessageError) of a provider refusing the box's sign-in or key: abox's refusal. */
const SIGNED_OUT: ReadonlySet<string> = new Set(["authentication_failed", "oauth_org_not_allowed", "account_on_hold", "verification_required",
  "billing_error", "cloud_credential_error"]);

export interface AskOptions {
  /** How long an ask waits for its answer (default ASK_TIMEOUT_MS, 120 s). */
  askTimeoutMs?: number;
}

/** What an ask needs of the service (ClaudeHarnessOptions has it all). */
interface AskDeps extends AskOptions {
  query: QueryFn;
  bin: string;
  stateDir: string;
  policy: () => Record<string, unknown> | null;
  env: Record<string, string | undefined>;
  log?: (event: Record<string, unknown>) => void;
  secrets?: readonly string[];
}

type Effort = QueryOptions["effort"];

/** The ask's query options: nothing of a run's (no role, no plugin, no repository setting). */
function askOptions(o: { bin: string; cwd: string; model: string; effort?: Effort; policy: Record<string, unknown>; context: string;
  purpose?: AskRequest["purpose"]; env: Record<string, string | undefined>; abort: AbortController; stderr: (data: string) => void; partial?: boolean }): QueryOptions {
  return {
    abortController: o.abort,
    cwd: o.cwd,
    model: o.model,
    ...(o.effort !== undefined ? { effort: o.effort } : {}),
    pathToClaudeCodeExecutable: o.bin,
    tools: [],
    allowedTools: [],
    skills: [],
    settingSources: [],
    strictMcpConfig: true,
    maxTurns: 1,
    persistSession: false,
    permissionMode: "dontAsk",
    // the managed (policy) tier as a run's turn gets it: its deny list and locks hold here too
    managedSettings: o.policy,
    canUseTool: async () => ({ behavior: "deny", message: ASK_DENIAL }),
    systemPrompt: `${askInstructions(o.purpose)}\n\n${o.context}`,
    // an answer cannot run long: the cap is the model's own limit for the turn (the 64 KiB cut stays the last guard)
    env: { ...o.env, CLAUDE_CODE_MAX_OUTPUT_TOKENS: String(ASK_MAX_OUTPUT_TOKENS) },
    stderr: o.stderr,
    // the stream's form: the model's text deltas as they come (stream_event messages), the whole message still after
    ...(o.partial === true ? { includePartialMessages: true } : {}),
  };
}

const textOf = (content: ContentBlock[] | string): string =>
  typeof content === "string" ? content : content.filter((b) => b.type === "text" && typeof b.text === "string").map((b) => b.text).join("\n");

const bound = (ms: number): string => (ms >= 1000 ? `${ms / 1000} s` : `${ms} ms`);
/** The harness asked and the model failed: `failed` (root's `failed`, not a refusal). */
const failed = (why: string): HarnessError => new HarnessError("failed", why);

/** The ask operations of a service, `ask` and its stream's form: one question at a time, each in a folder of its own. */
export function askWith(deps: AskDeps): {
  ask: (body: AskRequest, call?: AskCall) => Promise<AskAnswer>;
  askStream: (body: AskRequest, call: AskStreamCall) => Promise<AskStreamEnd>;
} {
  let asking = false;
  const asked = async (body: AskRequest, call: AskCall | undefined, delta?: (text: string) => void) => {
    const request = askRequest(body);
    const ref = modelOf(request.model);
    if ("detail" in ref) throw new HarnessError("model_unusable", ref.detail);
    const policy = deps.policy();
    if (policy === null) throw new HarnessError("unavailable", "the managed policy cannot be read, so no turn runs. Run sudo abox doctor");
    if (asking) throw new HarnessError("unavailable", BUSY);
    asking = true;
    try {
      const got = await answer(deps, request, { model: ref.model, effort: ref.effort as Effort, policy }, call?.signal, delta);
      const unpriced = !deps.env.ANTHROPIC_API_KEY;
      return { text: got.text, model: request.model, costUSD: unpriced ? 0 : got.usd, unpriced };
    } finally {
      asking = false;
    }
  };
  return {
    ask: async (body, call) => {
      const got = await asked(body, call);
      return { ...got, text: answerText(got.text) };
    },
    // the reader trims and cuts the stream (the box at 64 KiB): the text goes as the model writes it
    askStream: async (body, call) => {
      const got = await asked(body, call, (text) => call.delta(text));
      return { model: got.model, costUSD: got.costUSD, unpriced: got.unpriced };
    },
  };
}

/** A text delta of the model's own message (a top-level stream_event's content_block_delta of text), else null. */
export function textDelta(m: SDKMessage): string | null {
  if (m.type !== "stream_event" || !("event" in m) || m.parent_tool_use_id !== null) return null;
  const e = m.event;
  return e.type === "content_block_delta" && e.delta?.type === "text_delta" && typeof e.delta.text === "string" ? e.delta.text : null;
}

async function answer(deps: AskDeps, asked: AskRequest, run: { model: string; effort?: Effort; policy: Record<string, unknown> },
  signal?: AbortSignal, delta?: (text: string) => void): Promise<{ text: string; usd: number }> {
  if (signal?.aborted) throw new HarnessError("unavailable", CANCELLED);
  const parent = join(deps.stateDir, "ask");
  mkdirSync(parent, { recursive: true, mode: 0o700 });
  const cwd = join(parent, randomUUID());
  mkdirSync(cwd, { mode: 0o700 });
  const abort = new AbortController();
  const limit = deps.askTimeoutMs ?? ASK_TIMEOUT_MS;
  let late = false;
  const timer = setTimeout(() => {
    late = true;
    abort.abort();
  }, limit);
  const stderr = (data: string) => deps.log?.({ level: "debug", msg: "claude", op: "ask", stderr: maskLog(data, deps.secrets).slice(0, 2000) });
  let result: Extract<SDKMessage, { type: "result" }> | null = null;
  const said: string[] = [];
  const codes: string[] = [];
  let streamed = false;
  const turn = (async () => {
    const q = deps.query({ prompt: asked.question, options: askOptions({ bin: deps.bin, cwd, ...run, context: asked.context, purpose: asked.purpose, env: deps.env, abort, stderr,
      partial: delta !== undefined }) });
    for await (const m of q) {
      const piece = delta === undefined ? null : textDelta(m);
      if (piece !== null && piece !== "" && !signal?.aborted) {
        streamed = true;
        delta!(piece);
      }
      if (m.type === "assistant" && "message" in m && m.parent_tool_use_id === null) {
        said.push(textOf(m.message.content));
        if (typeof m.error === "string") codes.push(m.error);
      }
      if (m.type === "result" && "total_cost_usd" in m) result = m;
    }
  })();
  // the folder goes once the query has ended, a cancelled one's too (in the background)
  const ended = turn.finally(() => {
    clearTimeout(timer);
    rmSync(cwd, { recursive: true, force: true });
  });
  ended.catch(() => {});
  // a closed request aborts the query and answers at once: the next question need not wait for the query to end
  let cancel = (): void => {};
  const cancelled = new Promise<never>((_resolve, reject) => {
    cancel = () => {
      abort.abort();
      deps.log?.({ level: "info", msg: "the ask was cancelled: its request closed", op: "ask" });
      reject(new HarnessError("unavailable", CANCELLED));
    };
  });
  cancelled.catch(() => {});
  signal?.addEventListener("abort", cancel, { once: true });
  try {
    await Promise.race([ended, cancelled]);
  } catch (e) {
    if (signal?.aborted) throw new HarnessError("unavailable", CANCELLED);
    if (late) throw failed(`no answer within ${bound(limit)}: ask again`);
    throw failed(`the model did not answer: ${e instanceof Error ? e.message : String(e)}`);
  } finally {
    signal?.removeEventListener("abort", cancel);
  }
  if (late) throw failed(`no answer within ${bound(limit)}: ask again`);
  const got = result as Extract<SDKMessage, { type: "result" }> | null;
  if (got === null) throw failed("the model gave no answer: ask again");
  if (got.subtype === "error_max_turns") throw failed("the model tried to use a tool instead of answering (an ask offers none): ask again");
  if (got.is_error || got.subtype !== "success") {
    const why = ([got.result, ...(got.errors ?? [])].filter((x) => typeof x === "string" && x !== "").join("; ") || got.subtype).slice(0, 500);
    if (codes.some((code) => SIGNED_OUT.has(code))) throw new HarnessError("rejected", `the model's provider refused this box's sign-in or key: ${why}`);
    if (codes.includes("model_not_found")) throw new HarnessError("model_unusable", why);
    throw failed(`the model did not answer: ${why}`);
  }
  const text = typeof got.result === "string" && got.result.trim() !== "" ? got.result : said.join("\n");
  if (text.trim() === "") throw failed("the model gave an empty answer: ask again");
  // an SDK that sent no delta: the whole text as one
  if (delta !== undefined && !streamed) delta(text);
  return { text, usd: Number(got.total_cost_usd) || 0 };
}
