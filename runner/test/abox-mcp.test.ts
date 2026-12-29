// abox's own MCP server: run as the box runs it, its folder alone copied elsewhere (the agents' home),
// by Node with no environment, a read-only working folder and Node's permission model reading that folder only (no
// write, no child process): MCP's JSON-RPC over stdio, the handoff's schema, an accepted call and each refusal; and
// `ask_people`'s schema, an accepted call and each refusal of its shape.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { chmodSync, cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import { ACCEPTED, ASKED } from "../src/mcp/abox-mcp.ts";

const SRC = join(import.meta.dirname, "..", "src", "mcp");
const scratch = realpathSync(mkdtempSync(join(tmpdir(), "abox-mcp-")));
const placed = join(scratch, "home", ".abox", "mcp", "abox");
cpSync(SRC, placed, { recursive: true });
const cwd = join(scratch, "cwd");
mkdirSync(cwd);
chmodSync(cwd, 0o500);
after(() => {
  chmodSync(cwd, 0o700);
  rmSync(scratch, { recursive: true, force: true });
});

type Reply = { id: unknown; result?: Record<string, unknown>; error?: { code: number; message: string } };

/** The server's replies to the messages, one line each; its exit code and stderr. */
async function talk(...messages: unknown[]): Promise<{ replies: Reply[]; code: number | null; stderr: string }> {
  const child = spawn(process.execPath, ["--permission", `--allow-fs-read=${placed}`, join(placed, "abox-mcp.ts")],
    { cwd, env: {}, stdio: ["pipe", "pipe", "pipe"] });
  let stdout = "";
  let stderr = "";
  child.stdout.setEncoding("utf8").on("data", (d: string) => (stdout += d));
  child.stderr.setEncoding("utf8").on("data", (d: string) => (stderr += d));
  child.stdin.end(messages.map((m) => (typeof m === "string" ? m : JSON.stringify(m)) + "\n").join(""));
  const code = await new Promise<number | null>((resolve) => child.on("close", resolve));
  return { replies: stdout.split("\n").filter(Boolean).map((l) => JSON.parse(l) as Reply), code, stderr };
}

const call = (id: number, args: unknown) => ({ jsonrpc: "2.0", id, method: "tools/call", params: { name: "handoff", arguments: args } });
const good = { goal: "Ship the parser. Done: the tests pass.", done: ["the lexer"], next: ["write the parser", "run the tests"], checks: ["npm test"] };
const textOf = (r: Reply | undefined) => ((r?.result?.content as Array<{ text: string }> | undefined)?.[0]?.text);

test("it starts with no environment, in a read-only folder, reading its own folder only, and answers initialize", async () => {
  const { replies, code, stderr } = await talk(
    { jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "t", version: "1" } } },
    { jsonrpc: "2.0", method: "notifications/initialized" },
    { jsonrpc: "2.0", id: 2, method: "ping" },
  );
  assert.equal(code, 0, stderr);
  assert.equal(stderr, "");
  assert.equal(replies.length, 2, "a notification has no answer");
  assert.deepEqual(replies[0]?.result, { protocolVersion: "2025-06-18", capabilities: { tools: {} }, serverInfo: { name: "abox", version: "1.0.0" } });
  assert.deepEqual(replies[1], { jsonrpc: "2.0", id: 2, result: {} });
});

test("tools/list: handoff, its fields each described in one line; ask_people", async () => {
  const { replies } = await talk({ jsonrpc: "2.0", id: 1, method: "tools/list" });
  const tools = replies[0]?.result?.tools as Array<{ name: string; description: string; inputSchema: { properties: Record<string, { description: string }>; required: string[] } }>;
  assert.deepEqual(tools.map((t) => t.name), ["handoff", "ask_people"]);
  const [handoff] = tools;
  assert.match(handoff!.description, /Call this only after an \[abox\] reminder, once you have settled the task: subagents finished or stopped, no file half-written\. Then end your turn\./);
  assert.deepEqual(handoff!.inputSchema.required, ["goal", "done", "next"]);
  assert.deepEqual(Object.keys(handoff!.inputSchema.properties),
    ["goal", "done", "next", "decisions", "findings", "pitfalls", "checks", "questions", "donts", "unfinished"]);
  assert.equal(handoff!.inputSchema.properties.next?.description, "next: the steps the next session takes first, in order");
  for (const [name, field] of Object.entries(handoff!.inputSchema.properties)) {
    assert.ok(field.description.startsWith(`${name}: `) && !field.description.includes("\n"), name);
  }
});

test("a call: accepted, or refused with the problem's words, naming the field", async () => {
  const { replies } = await talk(
    call(1, good),
    call(2, { goal: good.goal, done: [] }),
    call(3, { ...good, done: ["x".repeat(2_001)] }),
    call(4, "hand off"),
    call(5, ["a list"]),
    { jsonrpc: "2.0", id: 6, method: "tools/call", params: { name: "stop", arguments: {} } },
    { jsonrpc: "2.0", id: 7, method: "resources/list" },
    "{not json",
  );
  assert.equal(textOf(replies[0]), ACCEPTED);
  assert.equal(replies[0]?.result?.isError, undefined);
  assert.equal(ACCEPTED, "Accepted. End your turn now and call no other tool: abox continues the task in a fresh session.");
  assert.equal(textOf(replies[1]), "next is missing. Give it as a list of text (it may be empty).");
  assert.equal(textOf(replies[2]), "done[0] has 2001 characters. The limit is 2000.");
  assert.equal(textOf(replies[3]), "The handoff must be an object.");
  assert.equal(textOf(replies[4]), "The handoff must be an object.");
  for (const r of replies.slice(1, 5)) assert.equal(r.result?.isError, true);
  assert.deepEqual(replies[5]?.error, { code: -32602, message: "There is no tool stop." });
  assert.deepEqual(replies[6]?.error, { code: -32601, message: "There is no method resources/list." });
  assert.deepEqual(replies[7], { jsonrpc: "2.0", id: null, error: { code: -32700, message: "The message is not JSON." } });
});

test("ask_people: its schema, an accepted call, each refusal of its shape naming the field", async () => {
  const ask = (id: number, args: unknown) => ({ jsonrpc: "2.0", id, method: "tools/call", params: { name: "ask_people", arguments: args } });
  const q = { topic: "Package manager", question: "Should the README say npm?", recommended: "npm", options: ["pnpm", "yarn"] };
  const { replies } = await talk(
    { jsonrpc: "2.0", id: 1, method: "tools/list" },
    ask(2, { questions: [q, { topic: "Tests", question: "Keep the old tests?", recommended: "yes" }] }),
    ask(3, { questions: [] }),
    ask(4, { questions: Array.from({ length: 6 }, () => q) }),
    ask(5, { questions: [{ ...q, topic: "t".repeat(61) }] }),
    ask(6, { questions: [{ ...q, recommended: "" }] }),
    ask(7, { questions: [{ ...q, options: ["a", "b", "c", "d", "e"] }] }),
    ask(8, { questions: [{ ...q, options: [7] }] }),
    ask(9, "ask"),
  );
  const tools = replies[0]?.result?.tools as Array<{ name: string; description: string; inputSchema: Record<string, unknown> }>;
  const tool = tools.find((t) => t.name === "ask_people")!;
  assert.equal(tool.description, "Ask the people on the task's thread decisions you cannot make from the code, the issue or the docs. " +
    "Ask each as a question with your recommended answer, worded so that yes accepts it. abox posts them, waits for the answers and " +
    "continues the task in a fresh session.");
  assert.deepEqual(tool.inputSchema.required, ["questions"]);
  const items = (tool.inputSchema.properties as { questions: { maxItems: number; items: { required: string[] } } }).questions;
  assert.deepEqual([items.maxItems, items.items.required], [5, ["topic", "question", "recommended"]]);
  assert.equal(textOf(replies[1]), ASKED);
  assert.equal(replies[1]?.result?.isError, undefined);
  assert.equal(ASKED, "Accepted. abox posts your questions when your turn ends. Now call `handoff` with your work so far, then end your turn.");
  assert.deepEqual(replies.slice(2).map(textOf), [
    "questions is empty. Ask at least one question.",
    "questions has 6 questions. The limit is 5.",
    "questions[0].topic has 61 characters. The limit is 60.",
    "questions[0].recommended is missing. Give it as text.",
    "questions[0].options has 5 options. The limit is 4.",
    "questions[0].options[0] is missing. Give it as text.",
    "questions must be a list of questions.",
  ]);
  for (const r of replies.slice(2)) assert.equal(r.result?.isError, true);
});

test("a message over the bound is refused unread, and the next one answered", async () => {
  const { replies } = await talk(call(1, { ...good, goal: "x".repeat(1024 * 1024) }), call(2, good));
  assert.deepEqual(replies.map((r) => r.id), [null, 2]);
  assert.match(replies[0]?.error?.message ?? "", /over 1048576 bytes/);
  assert.equal(textOf(replies[1]), ACCEPTED);
});

test("its one import is its kit: no module that opens a file, a socket or a process, and no environment read", () => {
  const source = readFileSync(join(SRC, "abox-mcp.ts"), "utf8");
  assert.deepEqual([...source.matchAll(/^import .* from "([^"]+)";$/gm)].map((m) => m[1]), ["./contracts/agent-harness@1/handoff.ts"]);
  assert.doesNotMatch(source, /process\.env|import\(|require\(/);
});
