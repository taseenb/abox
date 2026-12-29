// abox's own MCP server: a stdio server the harness starts in the agents' account, from the agents' home
// (~/.abox/mcp/abox/, where the apply places this folder: cli/internal/apply/extmcp.go). It opens no socket, no file
// and no network connection, and reads no environment: it checks a call's shape and sizes and answers. The handoff
// reaches agentd in the harness's `session` answer, never through this process. The box's Node runs it as it is (types
// stripped, no build, no npm dependency); its one import is its kit, a byte copy of agent-harness@1's check that
// scripts/dev/kit.mjs writes in ./contracts/, so the placed folder holds all it loads.
//
// It speaks MCP's JSON-RPC over stdio itself: one message a line; `initialize`, `ping`, `tools/list` and `tools/call`;
// notifications ignored. A tool is one entry of TOOLS: `handoff`, and `ask_people`, whose caller the
// harness checks first (the lead only, once a session, rounds left).
import { checkHandoff, checkQuestions, HANDOFF_ITEM_CHARS, HANDOFF_ITEMS, QUESTION_CHARS, QUESTION_OPTION_CHARS, QUESTION_OPTIONS, QUESTION_RECOMMENDED_CHARS, QUESTION_TOPIC_CHARS, QUESTIONS_MAX } from "./contracts/agent-harness@1/handoff.ts";

/** A tool's answer: its text, and whether the call was refused. */
interface ToolAnswer {
  text: string;
  isError?: boolean;
}

/** One tool: its name, the description and input schema a model reads, and the check its call runs. */
interface Tool {
  name: string;
  description: string;
  inputSchema: Record<string, unknown>;
  check(input: unknown): ToolAnswer;
}

/** What an accepted handoff answers. */
export const ACCEPTED = "Accepted. End your turn now and call no other tool: abox continues the task in a fresh session.";

const text = (description: string) => ({ type: "string", maxLength: HANDOFF_ITEM_CHARS, description });
const list = (description: string) => ({ type: "array", maxItems: HANDOFF_ITEMS, items: { type: "string", maxLength: HANDOFF_ITEM_CHARS }, description });

const handoff: Tool = {
  name: "handoff",
  description: "Hand the task to a fresh session of yours, with what it needs to go on. Call this only after an [abox] " +
    "reminder, once you have settled the task: subagents finished or stopped, no file half-written. Then end your turn.",
  inputSchema: {
    type: "object",
    properties: {
      goal: text("goal: the task's goal and its contract: what done means, and the rules"),
      done: list("done: what is finished, one item each"),
      next: list("next: the steps the next session takes first, in order"),
      decisions: list("decisions: what was decided, and why"),
      findings: list("findings: what you learned about the code or the task"),
      pitfalls: list("pitfalls: what went wrong, and how to avoid it"),
      checks: list("checks: the commands that prove the work"),
      questions: list("questions: what is still open"),
      donts: list("donts: what the next session must not do"),
      unfinished: list("unfinished: work started and not finished, and where it is"),
    },
    required: ["goal", "done", "next"],
    additionalProperties: false,
  },
  check(input) {
    const checked = checkHandoff(input);
    return "problem" in checked ? { text: checked.problem, isError: true } : { text: ACCEPTED };
  },
};

/** What an accepted `ask_people` answers. */
export const ASKED = "Accepted. abox posts your questions when your turn ends. Now call `handoff` with your work so far, then end your turn.";

const capped = (max: number, description: string) => ({ type: "string", maxLength: max, description });

const askPeople: Tool = {
  name: "ask_people",
  description: "Ask the people on the task's thread decisions you cannot make from the code, the issue or the docs. Ask each " +
    "as a question with your recommended answer, worded so that yes accepts it. abox posts them, waits for the answers and " +
    "continues the task in a fresh session.",
  inputSchema: {
    type: "object",
    properties: {
      questions: {
        type: "array",
        minItems: 1,
        maxItems: QUESTIONS_MAX,
        description: "questions: the decisions to ask, one question each",
        items: {
          type: "object",
          properties: {
            topic: capped(QUESTION_TOPIC_CHARS, "topic: a few words that name the decision"),
            question: capped(QUESTION_CHARS, "question: the question, worded so that yes accepts your recommended answer"),
            recommended: capped(QUESTION_RECOMMENDED_CHARS, "recommended: the answer you recommend"),
            options: { type: "array", maxItems: QUESTION_OPTIONS, items: { type: "string", maxLength: QUESTION_OPTION_CHARS },
              description: "options: other answers the people may pick (optional)" },
          },
          required: ["topic", "question", "recommended"],
          additionalProperties: false,
        },
      },
    },
    required: ["questions"],
    additionalProperties: false,
  },
  check(input) {
    const checked = checkQuestions(input);
    return "problem" in checked ? { text: checked.problem, isError: true } : { text: ASKED };
  },
};

/** The server's tools. */
const TOOLS: readonly Tool[] = [handoff, askPeople];

/** The longest message read (bytes): a longer line is refused unread. */
const MESSAGE_MAX = 1024 * 1024;

type Id = string | number | null;
type Message = Record<string, unknown>;

const isObject = (v: unknown): v is Message => v !== null && typeof v === "object" && !Array.isArray(v);
const reply = (id: Id, result: unknown): Message => ({ jsonrpc: "2.0", id, result });
const failure = (id: Id, code: number, message: string): Message => ({ jsonrpc: "2.0", id, error: { code, message } });

/** The answer to one line, or null for a notification (no answer). */
function answer(line: string): Message | null {
  let msg: unknown;
  try {
    msg = JSON.parse(line);
  } catch {
    return failure(null, -32700, "The message is not JSON.");
  }
  if (!isObject(msg) || typeof msg.method !== "string") return failure(null, -32600, "The message is not a request.");
  if (!("id" in msg)) return null;
  const id = typeof msg.id === "string" || typeof msg.id === "number" ? msg.id : null;
  const params = isObject(msg.params) ? msg.params : {};
  switch (msg.method) {
    case "initialize":
      return reply(id, {
        // any version the client asks for: the server's one capability, tools, is the same in each
        protocolVersion: typeof params.protocolVersion === "string" ? params.protocolVersion : "2025-06-18",
        capabilities: { tools: {} },
        serverInfo: { name: "abox", version: "1.0.0" },
      });
    case "ping":
      return reply(id, {});
    case "tools/list":
      return reply(id, { tools: TOOLS.map(({ name, description, inputSchema }) => ({ name, description, inputSchema })) });
    case "tools/call": {
      const tool = TOOLS.find((t) => t.name === params.name);
      if (!tool) return failure(id, -32602, `There is no tool ${String(params.name)}.`);
      const out = tool.check(params.arguments);
      return reply(id, { content: [{ type: "text", text: out.text }], ...(out.isError ? { isError: true } : {}) });
    }
    default:
      return failure(id, -32601, `There is no method ${msg.method}.`);
  }
}

/** Serves stdin's lines on stdout until stdin ends. */
function serve(input: NodeJS.ReadableStream, output: NodeJS.WritableStream): void {
  let buffered = "";
  let skipping = false; // the rest of a line over the bound, already refused
  const send = (msg: Message | null) => {
    if (msg) output.write(JSON.stringify(msg) + "\n");
  };
  const over = (s: string) => Buffer.byteLength(s, "utf8") > MESSAGE_MAX;
  const tooLong = failure(null, -32600, `The message is over ${MESSAGE_MAX} bytes.`);
  input.setEncoding("utf8");
  input.on("data", (chunk: string) => {
    buffered += chunk;
    for (let at = buffered.indexOf("\n"); at >= 0; at = buffered.indexOf("\n")) {
      const line = buffered.slice(0, at);
      buffered = buffered.slice(at + 1);
      if (skipping) skipping = false;
      else if (over(line)) send(tooLong);
      else if (line.trim() !== "") send(answer(line));
    }
    if (skipping) buffered = "";
    else if (over(buffered)) {
      buffered = "";
      skipping = true;
      send(tooLong);
    }
  });
}

if (import.meta.main) serve(process.stdin, process.stdout);
