// The MCP server's own test: it starts mcp/server.ts with Node, as a harness does (stdio, the env agents.mcp_servers
// gives it), and speaks the protocol: initialize, tools/list, tools/call, then the errors. Run it with node --test.
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";

const SERVER = join(import.meta.dirname, "..", "mcp", "server.ts");

/** Starts the server; ask sends one request and resolves to its answer (a line on stdout with the same id). */
function start(env: Record<string, string>) {
  const child = spawn(process.execPath, [SERVER], { env: { PATH: process.env["PATH"] ?? "", ...env }, stdio: ["pipe", "pipe", "pipe"] });
  const waiting = new Map<number, (answer: Record<string, unknown>) => void>();
  createInterface({ input: child.stdout }).on("line", (line) => {
    const answer = JSON.parse(line) as Record<string, unknown>;
    waiting.get(answer["id"] as number)?.(answer);
  });
  let next = 0;
  const send = (message: Record<string, unknown>) => child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
  const ask = (method: string, params: Record<string, unknown> = {}) =>
    new Promise<Record<string, unknown>>((resolve) => {
      const id = ++next;
      waiting.set(id, resolve);
      send({ id, method, params });
    });
  const stop = () => new Promise<number | null>((resolve) => {
    child.on("exit", (code) => resolve(code));
    child.stdin.end();
  });
  return { ask, send, stop };
}

test("the server speaks MCP over stdio: initialize, tools/list, tools/call", async () => {
  const server = start({ GREETING: "Hi" });
  const init = await server.ask("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "test", version: "1" } });
  assert.deepEqual(init["result"], {
    protocolVersion: "2025-06-18",
    capabilities: { tools: {} },
    serverInfo: { name: "mcp-server", version: "0.1.0" },
  });
  server.send({ method: "notifications/initialized" }); // a notification: no answer
  const list = (await server.ask("tools/list"))["result"] as { tools: Array<{ name: string; inputSchema: unknown }> };
  assert.deepEqual(list.tools.map((tool) => tool.name), ["greet"]);
  const call = await server.ask("tools/call", { name: "greet", arguments: { name: "you" } });
  assert.deepEqual(call["result"], { content: [{ type: "text", text: "Hi, you!" }] });
  assert.equal(await server.stop(), 0);
});

test("the server answers what it cannot do as JSON-RPC and MCP say", async () => {
  const server = start({});
  assert.deepEqual((await server.ask("ping"))["result"], {});
  assert.deepEqual((await server.ask("tools/call", { name: "greet", arguments: {} }))["result"], {
    content: [{ type: "text", text: "greet needs a name" }],
    isError: true,
  });
  assert.equal(((await server.ask("tools/call", { name: "nope" }))["error"] as { code: number }).code, -32602);
  assert.equal(((await server.ask("resources/list"))["error"] as { code: number }).code, -32601);
  // no GREETING in its environment: the tool says Hello
  const call = await server.ask("tools/call", { name: "greet", arguments: { name: "you" } });
  assert.deepEqual(call["result"], { content: [{ type: "text", text: "Hello, you!" }] });
  assert.equal(await server.stop(), 0);
});
