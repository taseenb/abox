// The claude-code extension's `ask` (extensions/claude-code/src/ask.ts): root's one question, answered
// by a query() of its own (never a run's options) in-process over a fake query: no tool, no settings, no hook, no MCP
// server, one turn, an empty private folder, no session; its output capped; a model's failure `failed`, its provider's
// refusal of the sign-in `rejected`; a closed request aborts the query at once (the next question need not wait for it);
// and, at the service, a request closed mid-answer aborts the fake SDK's held turn. `askStream`: the same query
// with the SDK's partial messages, the model's own text deltas given as they come, served as server-sent events.
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { ASK_INSTRUCTIONS, INTERPRET_INSTRUCTIONS } from "../contracts/agent-harness@1/ask.ts";
import { ASK_MAX_OUTPUT_TOKENS, CANCELLED, textDelta } from "../src/ask.ts";
import { ClaudeHarness, type ClaudeHarnessOptions } from "../src/harness.ts";
import type { QueryFn, QueryOptions, SDKMessage } from "../src/sdk.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const START = join(ROOT, "extensions", "claude-code", "test", "start.ts");
const FAKE = join(import.meta.dirname, "claude-sdk-fake.ts");
const POLICY = join(ROOT, "extensions", "claude-code", "config", "managed-settings.json");
const MODEL = "anthropic/claude-sonnet-5-5";

const QUESTION = { question: " How do I add a repository? ", context: "CONTEXT: abox 0.44.0, repositories: none", model: `${MODEL}#high` };
const result = (cost: number, text: string | undefined, subtype = "success"): SDKMessage => ({ type: "result", subtype,
  is_error: subtype !== "success", num_turns: 1, result: text, errors: [], total_cost_usd: cost, modelUsage: {}, session_id: "sdk-ask" });
const errorOf = (kind: string, text: RegExp) => (e: unknown) =>
  (e as { kind?: string }).kind === kind && text.test((e as Error).message);

function asker(t: TestContext, query: QueryFn, extra: Partial<ClaudeHarnessOptions> = {}): { h: ClaudeHarness; state: string } {
  const dir = mkdtempSync("/tmp/abox-cc-ask-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = join(dir, "state");
  const h = new ClaudeHarness({ query, bin: join(dir, "claude"), version: "test", tree: ROOT, stateDir: state,
    policy: () => JSON.parse(readFileSync(POLICY, "utf8")) as Record<string, unknown>,
    env: { PATH: "/usr/bin:/bin", HOME: dir, CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST: "1" },
    repoEnv: { workspace: join(dir, "workspace"), repoEnvDir: join(dir, "repo-env"), proxyEnvFile: join(dir, "proxy-env") }, ...extra });
  return { h, state };
}

test("ask: one query with no tool, no settings, no hook, no MCP server, one turn, in a fresh empty folder removed after", async (t) => {
  const seen: Array<{ prompt: string; options: QueryOptions; folder: { entries: string[]; mode: number } }> = [];
  const query: QueryFn = (params) => {
    const cwd = params.options?.cwd ?? "";
    seen.push({ prompt: params.prompt, options: params.options ?? {}, folder: { entries: readdirSync(cwd), mode: statSync(cwd).mode & 0o777 } });
    return (async function* (): AsyncGenerator<SDKMessage> {
      yield { type: "system", subtype: "init", session_id: "sdk-ask" };
      yield { type: "assistant", parent_tool_use_id: null, session_id: "sdk-ask", uuid: "u1", message: { content: [{ type: "text", text: "Run abox repos add." }] } };
      yield result(0.02, "Run `abox repos add OWNER/REPO`.");
    })();
  };
  const { h, state } = asker(t, query);
  assert.deepEqual(await h.ask(QUESTION), { text: "Run `abox repos add OWNER/REPO`.", model: `${MODEL}#high`, costUSD: 0, unpriced: true },
    "a sign-in: unpriced, as its runs are");
  const { prompt, options: o, folder } = seen[0]!;
  assert.equal(prompt, "How do I add a repository?");
  assert.deepEqual([o.tools, o.allowedTools, o.settingSources, o.skills, o.maxTurns], [[], [], [], [], 1], "no tool, no settings, one turn");
  assert.deepEqual([o.hooks, o.mcpServers, o.agents, o.disallowedTools, o.resume], [undefined, undefined, undefined, undefined, undefined]);
  assert.deepEqual([o.strictMcpConfig, o.persistSession, o.permissionMode], [true, false, "dontAsk"]);
  assert.deepEqual(o.managedSettings, JSON.parse(readFileSync(POLICY, "utf8")), "the policy as a run's turn gets it");
  assert.deepEqual([o.model, o.effort], ["claude-sonnet-5-5", "high"]);
  assert.equal(o.systemPrompt, `${ASK_INSTRUCTIONS}\n\n${QUESTION.context}`, "a plain system prompt: the instructions, then the context");
  assert.equal((await o.canUseTool!("Bash", { command: "ls" }, { signal: new AbortController().signal })).behavior, "deny");
  assert.equal(o.env?.CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST, "1", "the service's environment");
  assert.equal(o.env?.CLAUDE_CODE_MAX_OUTPUT_TOKENS, String(ASK_MAX_OUTPUT_TOKENS), "the answer's output is capped before the turn");
  assert.equal(ASK_MAX_OUTPUT_TOKENS, 4096);
  assert.deepEqual(folder, { entries: [], mode: 0o700 }, "an empty private folder");
  assert.ok(o.cwd!.startsWith(`${join(state, "ask")}/`), String(o.cwd));
  assert.equal(existsSync(o.cwd!), false, "removed after");
  assert.equal(existsSync(join(state, "sessions")), false, "nothing written to the harness's session store");
  await h.ask(QUESTION);
  assert.notEqual(seen[1]!.options.cwd, o.cwd, "a folder per ask");
  // an API key: the result's estimate
  const keyed = asker(t, query, { env: { ANTHROPIC_API_KEY: "sk-ant-test-0000000000000000" } }).h;
  assert.deepEqual(await keyed.ask(QUESTION), { text: "Run `abox repos add OWNER/REPO`.", model: `${MODEL}#high`, costUSD: 0.02, unpriced: false });
});

// What Claude's ask is sent: exactly these options, nothing of a run's: no settings source (no
// CLAUDE.md, no user or repository setting), no tool (none offered, none allowed, every call denied), no skill, no MCP
// server (strict), no hook, no subagent, one turn, not kept; a private folder; the system prompt the instructions and
// the context alone; the service's environment with the output cap. A new option fails here: decide what an ask gets.
test("ask's inputs: exactly these query options, nothing of a run's", async (t) => {
  const seen: QueryOptions[] = [];
  const query: QueryFn = (params) => {
    seen.push(params.options ?? {});
    return (async function* (): AsyncGenerator<SDKMessage> {
      yield result(0, "ok");
    })();
  };
  const env = { PATH: "/usr/bin:/bin", HOME: "/home/agents", CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST: "1" };
  const { h, state } = asker(t, query, { env });
  await h.ask(QUESTION);
  const o = seen[0]!;
  assert.deepEqual(Object.keys(o).sort(), ["abortController", "allowedTools", "canUseTool", "cwd", "effort", "env", "managedSettings", "maxTurns",
    "model", "pathToClaudeCodeExecutable", "permissionMode", "persistSession", "settingSources", "skills", "stderr", "strictMcpConfig",
    "systemPrompt", "tools"]);
  const { abortController, canUseTool, stderr, cwd, pathToClaudeCodeExecutable, ...data } = o;
  assert.deepEqual(data, {
    allowedTools: [], tools: [], skills: [], settingSources: [], strictMcpConfig: true, maxTurns: 1, persistSession: false, permissionMode: "dontAsk",
    managedSettings: JSON.parse(readFileSync(POLICY, "utf8")), model: "claude-sonnet-5-5", effort: "high",
    systemPrompt: `${ASK_INSTRUCTIONS}\n\n${QUESTION.context}`,
    env: { ...env, CLAUDE_CODE_MAX_OUTPUT_TOKENS: "4096" },
  });
  assert.ok(abortController instanceof AbortController && typeof stderr === "function" && pathToClaudeCodeExecutable?.endsWith("/claude"));
  assert.equal((await canUseTool!("Read", { file_path: "/etc/passwd" }, { signal: new AbortController().signal })).behavior, "deny");
  assert.match(String(cwd), new RegExp(`^${join(state, "ask")}/[0-9a-f-]{36}$`), "a folder of its own under the service's state");
});

// The model has no tool to call (tools: []); one that tries anyway is denied (dontAsk, canUseTool) and its turn ends at
// maxTurns without an answer: the ask fails cleanly, failed (ask again), never a half answer.
test("ask: a model that tries a tool is denied and the ask fails cleanly, failed; the folder is removed", async (t) => {
  const verdicts: unknown[] = [];
  let cwd = "";
  const query: QueryFn = (params) => (async function* (): AsyncGenerator<SDKMessage> {
    cwd = params.options?.cwd ?? "";
    const verdict = await params.options!.canUseTool!("Bash", { command: "cat ~/.abox/config.json" }, { signal: new AbortController().signal });
    verdicts.push(verdict);
    yield { type: "assistant", parent_tool_use_id: null, session_id: "s", uuid: "u1",
      message: { content: [{ type: "text", text: "Let me look." }, { type: "tool_use", id: "toolu_1", name: "Bash", input: { command: "cat" } }] } };
    yield { type: "user", parent_tool_use_id: null, session_id: "s",
      message: { role: "user", content: [{ type: "tool_result", tool_use_id: "toolu_1", is_error: true, content: verdict.message }] } };
    yield result(0.01, undefined, "error_max_turns");
  })();
  const { h } = asker(t, query);
  await assert.rejects(h.ask(QUESTION), errorOf("failed", /tried to use a tool/));
  assert.equal((verdicts[0] as { behavior: string }).behavior, "deny");
  assert.equal(existsSync(cwd), false);
});

// Refused or failed by the SDK's own error code (SDKAssistantMessageError), never by the words: the provider refusing the
// box's sign-in or key is abox's refusal (`rejected`), a model it does not know `model_unusable`, anything else the
// model's failure (`failed`, ask again).
test("ask: a model's error is failed; its provider refusing the sign-in is rejected; an unknown model is model_unusable", async (t) => {
  const failing = (code: string | undefined, words: string): QueryFn => () => (async function* (): AsyncGenerator<SDKMessage> {
    yield { type: "assistant", parent_tool_use_id: null, session_id: "s", uuid: "u1", ...(code === undefined ? {} : { error: code }),
      message: { content: [{ type: "text", text: words }] } } as SDKMessage;
    yield { ...result(0, words), is_error: true } as SDKMessage;
  })();
  for (const [code, words, kind, said] of [
    ["rate_limit", "API Error: 429 rate limited", "failed", /^the model did not answer: API Error: 429 rate limited$/],
    ["overloaded", "API Error: 529 overloaded", "failed", /overloaded/],
    ["server_error", "API Error: 500", "failed", /API Error: 500/],
    [undefined, "Invalid API key", "failed", /^the model did not answer: Invalid API key$/],
    ["authentication_failed", "Invalid API key · Please run /login", "rejected", /^the model's provider refused this box's sign-in or key: Invalid API key/],
    ["billing_error", "Credit balance is too low", "rejected", /refused this box's sign-in or key: Credit balance/],
    ["model_not_found", "model: claude-sonnet-5-5 not found", "model_unusable", /^model: claude-sonnet-5-5 not found$/],
  ] as const) await assert.rejects(asker(t, failing(code, words)).h.ask(QUESTION), errorOf(kind, said), `${code}: ${words}`);
  const thrown: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    throw new Error("Claude Code process exited with code 1");
  })();
  await assert.rejects(asker(t, thrown).h.ask(QUESTION), errorOf("failed", /^the model did not answer: Claude Code process exited/));
  const empty: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    yield result(0, "  ");
  })();
  await assert.rejects(asker(t, empty).h.ask(QUESTION), errorOf("failed", /empty answer/));
});

test("ask: past its bound (120 s) the query is aborted and the ask is failed; the folder is removed", async (t) => {
  let cwd = "";
  const query: QueryFn = (params) => (async function* (): AsyncGenerator<SDKMessage> {
    cwd = params.options?.cwd ?? "";
    const signal = params.options!.abortController!.signal;
    await new Promise((resolve) => signal.addEventListener("abort", resolve, { once: true }));
    throw Object.assign(new Error("Claude Code process aborted by user"), { name: "AbortError" });
  })();
  const { h } = asker(t, query, { askTimeoutMs: 1 });
  await assert.rejects(h.ask(QUESTION), errorOf("failed", /no answer within/));
  assert.equal(existsSync(cwd), false);
});

test("ask: one at a time (another is unavailable), the run sessions untouched; a bad request runs no query", async (t) => {
  let release = (): void => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  let calls = 0;
  const query: QueryFn = () => {
    calls += 1;
    const first = calls === 1;
    return (async function* (): AsyncGenerator<SDKMessage> {
      if (first) await held;
      yield result(0, "ok");
    })();
  };
  const { h, state } = asker(t, query);
  const run = await h.create({ role: "lead", directory: state, title: "a run", model: MODEL });
  const before = await h.tree({ id: run.id });
  const first = h.ask(QUESTION);
  await assert.rejects(h.ask(QUESTION), errorOf("unavailable", /another question/));
  release();
  assert.equal((await first).text, "ok");
  assert.equal((await h.ask(QUESTION)).text, "ok", "the next one runs");
  assert.deepEqual(await h.tree({ id: run.id }), before, "the run's sessions are untouched");
  assert.deepEqual(readdirSync(join(state, "sessions")), [`${run.id}.json`], "no ask is kept as a session");
  const asked = calls;
  for (const [body, kind] of [
    [{ ...QUESTION, question: "  " }, "rejected"],
    [{ ...QUESTION, question: "x".repeat(4001) }, "rejected"],
    [{ ...QUESTION, context: "x".repeat(262_145) }, "rejected"],
    [{ ...QUESTION, model: "openai/gpt-x" }, "model_unusable"],
    [{ ...QUESTION, model: `${MODEL}#nope` }, "model_unusable"],
  ] as const) await assert.rejects(h.ask(body), errorOf(kind, /./), JSON.stringify(body).slice(0, 80));
  assert.equal(calls, asked, "no query for a request refused");
  await assert.rejects(asker(t, query, { policy: () => null }).h.ask(QUESTION), errorOf("unavailable", /managed policy/));
});

test("models: the abox slot is checked as the others (a ref Claude cannot run is a problem of role abox)", async (t) => {
  const { h } = asker(t, () => (async function* (): AsyncGenerator<SDKMessage> {})());
  assert.deepEqual((await h.models({ roles: { default: MODEL, small: MODEL, abox: MODEL } })).problems, []);
  const bad = (await h.models({ roles: { default: MODEL, small: MODEL, abox: "openai/gpt-x" } })).problems;
  assert.deepEqual(bad.map((p) => [p.role, p.ref]), [["abox", "openai/gpt-x"]]);
});

// A closed request (root's caller went: a Ctrl-C, the web's cancel) aborts the query and answers at once; the next
// question is not refused as another being answered, even while the cancelled query is still ending.
test("ask: a closed request aborts the query at once; the next question runs while the old query ends; its folder goes after", async (t) => {
  let release = (): void => {};
  const ending = new Promise<void>((resolve) => (release = resolve));
  const aborted: boolean[] = [];
  let calls = 0;
  let first = "";
  const query: QueryFn = (params) => {
    calls += 1;
    const n = calls;
    if (n === 1) first = params.options?.cwd ?? "";
    const signal = params.options!.abortController!.signal;
    return (async function* (): AsyncGenerator<SDKMessage> {
      if (n === 1) {
        await new Promise((resolve) => signal.addEventListener("abort", resolve, { once: true }));
        aborted.push(signal.aborted);
        await ending; // the process takes its time to go
        throw Object.assign(new Error("Claude Code process aborted by user"), { name: "AbortError" });
      }
      yield result(0, "ok");
    })();
  };
  const logs: Array<Record<string, unknown>> = [];
  const { h } = asker(t, query, { log: (e) => logs.push(e) });
  const closed = new AbortController();
  const asked = h.ask(QUESTION, { signal: closed.signal });
  await new Promise((resolve) => setImmediate(resolve));
  closed.abort();
  await assert.rejects(asked, errorOf("unavailable", new RegExp(CANCELLED)));
  assert.deepEqual(aborted, [true], "the query's own AbortController was aborted");
  assert.ok(logs.some((e) => e.msg === "the ask was cancelled: its request closed"), "the log says so");
  assert.equal((await h.ask(QUESTION)).text, "ok", "the next question is not refused as another being answered");
  assert.equal(existsSync(first), true, "the cancelled query's folder stays while it ends");
  release();
  await until("the cancelled query's folder removed once it ended", () => !existsSync(first));
  // a request already closed runs no query
  const gone = new AbortController();
  gone.abort();
  await assert.rejects(h.ask(QUESTION, { signal: gone.signal }), errorOf("unavailable", new RegExp(CANCELLED)));
  assert.equal(calls, 2);
});

/** The service as the box runs it, over the fake SDK whose turn holds until its abort (FAKE_SDK_HOLD). */
async function heldService(t: TestContext): Promise<{ socket: string; out: () => string }> {
  const dir = mkdtempSync("/tmp/abox-cc-ask-svc-");
  const socket = join(dir, "claude-code.sock");
  const child: ChildProcess = spawn(process.execPath, ["--import", "tsx", START, socket, FAKE, join(dir, "claude")], {
    cwd: join(ROOT, "runner"),
    env: { PATH: process.env.PATH ?? "", HOME: dir, CLAUDE_POLICY: POLICY,
      ABOX_TREE: ROOT, HARNESS_STATE_DIR: join(dir, "state"), FAKE_SDK_LOG: join(dir, "sdk.log"), FAKE_SDK_HOLD: "1" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
  });
  const deadline = Date.now() + 90_000;
  while (!out.includes('"msg":"listening"')) {
    if (Date.now() > deadline || child.exitCode !== null) throw new Error(`the service did not listen: ${out}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return { socket, out: () => out };
}

async function until(what: string, ok: () => boolean, ms = 60_000): Promise<void> {
  const deadline = Date.now() + ms;
  while (!ok()) {
    if (Date.now() > deadline) throw new Error(`not seen in ${ms} ms: ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}

test("ask at the service: a request closed mid-answer aborts the held turn, and the log says so", async (t) => {
  const svc = await heldService(t);
  const body = JSON.stringify(QUESTION);
  const req = request({ socketPath: svc.socket, path: "/ask", method: "POST", headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body) } });
  req.on("error", () => {});
  req.end(body);
  // the fake SDK logs its call when the query starts: then the turn holds until its abort
  await until("the query's start", () => existsSync(join(svc.socket, "..", "sdk.log")) && readFileSync(join(svc.socket, "..", "sdk.log"), "utf8") !== "");
  req.destroy();
  await until("the cancel in the service's log", () => svc.out().includes("the ask was cancelled: its request closed"));
  await until("the closed request in the service's log", () => svc.out().includes('"msg":"the request closed before its answer","op":"ask"'));
  assert.ok(!svc.out().includes('"msg":"the request failed"'), "a closed request is no failure");
});

const deltaOf = (text: string, parent: string | null = null): SDKMessage =>
  ({ type: "stream_event", parent_tool_use_id: parent, session_id: "s", event: { type: "content_block_delta", index: 0, delta: { type: "text_delta", text } } });

test("askStream: ask's query with the partial messages; the model's own text deltas as they come, then its model and cost", async (t) => {
  const seen: QueryOptions[] = [];
  const query: QueryFn = (params) => {
    seen.push(params.options ?? {});
    return (async function* (): AsyncGenerator<SDKMessage> {
      yield { type: "system", subtype: "init", session_id: "s" };
      yield { type: "stream_event", parent_tool_use_id: null, session_id: "s", event: { type: "message_start" } };
      yield { type: "stream_event", parent_tool_use_id: null, session_id: "s", event: { type: "content_block_start", index: 0 } };
      yield deltaOf("  Run `abox ");
      yield deltaOf("nested", "toolu_1");
      yield { type: "stream_event", parent_tool_use_id: null, session_id: "s", event: { type: "content_block_delta", index: 0,
        delta: { type: "input_json_delta" } } };
      yield deltaOf("repos add`.");
      yield { type: "assistant", parent_tool_use_id: null, session_id: "s", uuid: "u1", message: { content: [{ type: "text", text: "Run `abox repos add`." }] } };
      yield result(0.02, "  Run `abox repos add`.");
    })();
  };
  const pieces: string[] = [];
  const { h } = asker(t, query, { env: { ANTHROPIC_API_KEY: "sk-ant-test-0000000000000000" } });
  assert.deepEqual(await h.askStream(QUESTION, { delta: (text) => pieces.push(text) }), { model: `${MODEL}#high`, costUSD: 0.02, unpriced: false });
  assert.deepEqual(pieces, ["  Run `abox ", "repos add`."], "the deltas as written: the reader trims and cuts");
  assert.equal(seen[0]!.includePartialMessages, true);
  const { includePartialMessages, ...rest } = seen[0]!;
  assert.equal(includePartialMessages, true);
  await h.ask(QUESTION);
  assert.deepEqual(Object.keys(rest).sort(), Object.keys(seen[1]!).sort(), "ask's options and the partial messages, nothing else");
  assert.equal(seen[1]!.includePartialMessages, undefined, "ask's own query has none");
});

test("askStream: a turn without a delta gives the result's text as one; a failure after deltas fails; one question at a time with ask", async (t) => {
  const quiet: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    yield result(0, "The whole answer.");
  })();
  const pieces: string[] = [];
  assert.deepEqual(await asker(t, quiet).h.askStream(QUESTION, { delta: (text) => pieces.push(text) }),
    { model: `${MODEL}#high`, costUSD: 0, unpriced: true });
  assert.deepEqual(pieces, ["The whole answer."]);
  const broken: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    yield deltaOf("Half ");
    yield { type: "assistant", parent_tool_use_id: null, session_id: "s", uuid: "u1", error: "overloaded", message: { content: [{ type: "text", text: "Half" }] } };
    yield { ...result(0, "API Error: 529 overloaded"), is_error: true } as SDKMessage;
  })();
  const half: string[] = [];
  await assert.rejects(asker(t, broken).h.askStream(QUESTION, { delta: (text) => half.push(text) }), errorOf("failed", /overloaded/));
  assert.deepEqual(half, ["Half "]);
  let release = (): void => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  const slow: QueryFn = () => (async function* (): AsyncGenerator<SDKMessage> {
    await held;
    yield result(0, "ok");
  })();
  const { h } = asker(t, slow);
  const streaming = h.askStream(QUESTION, { delta: () => {} });
  await assert.rejects(h.ask(QUESTION), errorOf("unavailable", /another question/));
  await assert.rejects(h.askStream(QUESTION, { delta: () => {} }), errorOf("unavailable", /another question/));
  release();
  await streaming;
  await assert.rejects(h.askStream({ ...QUESTION, model: "openai/gpt-x" }, { delta: () => {} }), errorOf("model_unusable", /./));
});

test("textDelta: a top-level content_block_delta's text only", () => {
  assert.equal(textDelta(deltaOf("a")), "a");
  assert.equal(textDelta(deltaOf("a", "toolu_1")), null);
  assert.equal(textDelta({ type: "stream_event", parent_tool_use_id: null, session_id: "s", event: { type: "message_delta" } }), null);
  assert.equal(textDelta(result(0, "x")), null);
});

/** One POST to the service's socket: its status, content type and body (read whole). */
async function post(socket: string, path: string, body: unknown): Promise<{ status: number; type: string; text: string }> {
  const data = JSON.stringify(body);
  return await new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, method: "POST", headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) } },
      (res) => {
        let text = "";
        res.on("data", (c: Buffer) => (text += c.toString("utf8")));
        res.on("end", () => resolve({ status: res.statusCode ?? 0, type: String(res.headers["content-type"]), text }));
      });
    req.on("error", reject);
    req.end(data);
  });
}

/** The service on the fake SDK (its turn not held). */
async function plainService(t: TestContext): Promise<{ socket: string; out: () => string }> {
  const dir = mkdtempSync("/tmp/abox-cc-ask-svc-");
  const socket = join(dir, "claude-code.sock");
  const child: ChildProcess = spawn(process.execPath, ["--import", "tsx", START, socket, FAKE, join(dir, "claude")], {
    cwd: join(ROOT, "runner"),
    env: { PATH: process.env.PATH ?? "", HOME: dir, CLAUDE_POLICY: POLICY,
      ABOX_TREE: ROOT, HARNESS_STATE_DIR: join(dir, "state") },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
  });
  await until("the service listening", () => out.includes('"msg":"listening"') || child.exitCode !== null, 90_000);
  assert.ok(out.includes('"msg":"listening"'), out);
  return { socket, out: () => out };
}

test("ask_stream at the service: server-sent events, the deltas then the answer; a refused request answers as ask's", async (t) => {
  const svc = await plainService(t);
  const got = await post(svc.socket, "/ask/stream", QUESTION);
  assert.equal(got.status, 200);
  assert.equal(got.type, "text/event-stream");
  assert.equal(got.text, 'event: delta\ndata: {"text":"ok"}\n\n' +
    `event: answer\ndata: ${JSON.stringify({ model: QUESTION.model, costUSD: 0, unpriced: true })}\n\n`, "the builder's delta passed over; the word held whole");
  const refused = await post(svc.socket, "/ask/stream", { ...QUESTION, model: "openai/gpt-x" });
  assert.equal(refused.status, 422);
  assert.equal(refused.type, "application/json");
  assert.equal((JSON.parse(refused.text) as { kind: string }).kind, "model_unusable");
});

test("ask_stream at the service: a request closed mid-answer aborts the held turn, and the log says so", async (t) => {
  const svc = await heldService(t);
  const body = JSON.stringify(QUESTION);
  const req = request({ socketPath: svc.socket, path: "/ask/stream", method: "POST",
    headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body) } });
  req.on("error", () => {});
  req.end(body);
  await until("the query's start", () => existsSync(join(svc.socket, "..", "sdk.log")) && readFileSync(join(svc.socket, "..", "sdk.log"), "utf8") !== "");
  req.destroy();
  await until("the cancel in the service's log", () => svc.out().includes("the ask was cancelled: its request closed"));
  await until("the closed request in the service's log", () => svc.out().includes('"msg":"the request closed before its answer","op":"askStream"'));
  assert.ok(!svc.out().includes('"msg":"the request failed"'), "a closed request is no failure");
});

test("ask with purpose interpret: the interpreter's instructions, then the context; an unknown purpose runs nothing", async (t) => {
  const prompts: string[] = [];
  const query: QueryFn = (params) => {
    prompts.push(String(params.options?.systemPrompt ?? ""));
    return (async function* (): AsyncGenerator<SDKMessage> {
      yield { type: "system", subtype: "init", session_id: "sdk-ask" };
      yield result(0.001, '{"intent":"chatter"}');
    })();
  };
  const { h } = asker(t, query);
  assert.equal((await h.ask({ ...QUESTION, purpose: "interpret" })).text, '{"intent":"chatter"}');
  assert.deepEqual(prompts, [`${INTERPRET_INSTRUCTIONS}\n\n${QUESTION.context}`]);
  await assert.rejects(h.ask({ ...QUESTION, purpose: "abox" as never }), (e: unknown) => e instanceof Error && /purpose/.test(e.message));
  assert.equal(prompts.length, 1, "the refused ask ran no query");
});
