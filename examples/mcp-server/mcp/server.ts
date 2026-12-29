// An MCP server over stdio, in plain Node with no dependency: JSON-RPC 2.0, one message a line on stdin, each answer a
// line on stdout (stderr is its log). It answers initialize, ping, tools/list and tools/call, and has one tool, greet.
// The box's Node runs it as the agents, with the environment extension.json's agents.mcp_servers gives it (GREETING).
import { createInterface } from "node:readline";

type Id = string | number | null;
interface Message {
  jsonrpc?: string;
  id?: Id;
  method?: string;
  params?: Record<string, unknown>;
}

const SERVER = { name: "mcp-server", version: "0.1.0" };
const PROTOCOL = "2025-06-18";
const GREET = {
  name: "greet",
  description: "Greets someone by name, with the greeting the admin set.",
  inputSchema: { type: "object", properties: { name: { type: "string", description: "Who to greet." } }, required: ["name"] },
};

/** The answer to one request: its result, or a JSON-RPC error (code, message). */
function answer(method: string, params: Record<string, unknown>, env: NodeJS.ProcessEnv): { result?: unknown; error?: { code: number; message: string } } {
  switch (method) {
    case "initialize":
      return {
        result: {
          protocolVersion: typeof params["protocolVersion"] === "string" ? params["protocolVersion"] : PROTOCOL,
          capabilities: { tools: {} },
          serverInfo: SERVER,
        },
      };
    case "ping":
      return { result: {} };
    case "tools/list":
      return { result: { tools: [GREET] } };
    case "tools/call": {
      if (params["name"] !== GREET.name) return { error: { code: -32602, message: `no such tool: ${String(params["name"])}` } };
      const args = (params["arguments"] ?? {}) as Record<string, unknown>;
      if (typeof args["name"] !== "string" || args["name"] === "") {
        return { result: { content: [{ type: "text", text: "greet needs a name" }], isError: true } };
      }
      return { result: { content: [{ type: "text", text: `${env["GREETING"] || "Hello"}, ${args["name"]}!` }] } };
    }
  }
  return { error: { code: -32601, message: `no such method: ${method}` } };
}

function send(message: unknown): void {
  process.stdout.write(JSON.stringify(message) + "\n");
}

function serve(): void {
  const lines = createInterface({ input: process.stdin });
  lines.on("line", (line) => {
    if (line.trim() === "") return;
    let message: Message;
    try {
      message = JSON.parse(line) as Message;
    } catch {
      send({ jsonrpc: "2.0", id: null, error: { code: -32700, message: "not JSON" } });
      return;
    }
    // a notification (no id: notifications/initialized...) gets no answer
    if (message.id === undefined || typeof message.method !== "string") return;
    send({ jsonrpc: "2.0", id: message.id, ...answer(message.method, message.params ?? {}, process.env) });
  });
  lines.on("close", () => process.exit(0));
  console.error(`${SERVER.name} ${SERVER.version}: serving on stdio`);
}

serve();
