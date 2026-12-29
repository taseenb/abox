// agent-harness@1's conformance check, `node check.ts SOCKET [DIRECTORY] [MODEL]`: asks each route of contract.json
// once and checks the 2xx answer's shape (README.md); exit 0, 1 (first mismatch on stderr) or 2 (usage). A route
// without a question, or the reverse, is a mismatch. It creates a session for each role (a lead, its builder child, then
// a triage, a reviewer and an explorer, never prompted), prompts once and asks one question twice
// (whole, then streamed: `ask_stream`'s events, optional, a 404 the provider without it; the streamed one is agentd's
// interpret ask), and one ask it must refuse: use a fake or a cheap model, never a box at work.
import { type Answer, ask, contractIn, drift, finish, isObject, type Json, objectOf, operationOf, type Route, usage } from "../lib/check.ts";
import { checkHandoff, checkQuestions } from "./handoff.ts";
import { ROLES } from "./types.ts";

const contract = contractIn(import.meta.dirname);

// shape: what the answer must hold, "" when it does.
type Shape = (answer: Json) => string;
type Kind = "string" | "number" | "array" | "boolean" | "object" | "nullable-string" | "nullable-object";
const WANT: Record<Kind, string> = { string: "a string", number: "a number", array: "an array", boolean: "a boolean",
  object: "an object", "nullable-string": "a string or null", "nullable-object": "an object or null" };
const has = (...fields: Array<[string, Kind]>): Shape => (answer) => {
  for (const [field, kind] of fields) {
    const v = answer[field];
    const ok = kind === "array" ? Array.isArray(v)
      : kind === "object" ? isObject(v)
      : kind === "nullable-string" ? v === null || typeof v === "string"
      : kind === "nullable-object" ? v === null || isObject(v)
      : kind === "number" ? typeof v === "number" && Number.isFinite(v)
      : typeof v === kind;
    if (!ok) return `the answer's ${field} is ${JSON.stringify(v) ?? "missing"}, want ${WANT[kind]}`;
  }
  return "";
};
const oneOf = (field: string, values: string[]): Shape => (answer) =>
  values.includes(answer[field] as string) ? "" : `the answer's ${field} is ${JSON.stringify(answer[field]) ?? "missing"}, want one of ${values.join(", ")}`;
const all = (...shapes: Shape[]): Shape => (answer) => {
  for (const shape of shapes) {
    const why = shape(answer);
    if (why) return why;
  }
  return "";
};
const each = (field: string, one: string, shape: Shape): Shape => (answer) => {
  for (const [i, entry] of (answer[field] as unknown[]).entries()) {
    const why = isObject(entry) ? shape(entry) : "it is not an object";
    if (why) return `the answer's ${field}[${i}] (${one}): ${why.replace(/^the answer's /, "")}`;
  }
  return "";
};
const nested = (field: string, shape: Shape): Shape => (answer) => {
  const why = shape(answer[field] as Json);
  return why ? why.replace(/^the answer's /, `the answer's ${field}.`) : "";
};

const health = all(
  has(["status", "string"], ["harness", "string"], ["version", "string"], ["instance", "string"], ["ready", "boolean"], ["problems", "array"]),
  (answer) => (answer.instance === "" ? "the answer's instance is empty, want the harness's instance" : ""),
  oneOf("steer", ["now", "turn"]),
  oneOf("reminder", ["tool", "turn"]),
);
const tokens = has(["input", "number"], ["output", "number"], ["reasoning", "number"], ["cache_read", "number"], ["cache_write", "number"]);
const nullableNumber = (field: string): Shape => (answer) =>
  answer[field] === null || (typeof answer[field] === "number" && Number.isFinite(answer[field])) ? ""
    : `the answer's ${field} is ${JSON.stringify(answer[field]) ?? "missing"}, want a number or null`;
// the lead's context: null, or {tokens: a number, window: a number or null}
const context: Shape = (answer) => {
  const v = answer.context;
  if (v === null) return "";
  const ok = isObject(v) && typeof v.tokens === "number" && Number.isFinite(v.tokens) && v.tokens >= 0
    && (v.window === null || (typeof v.window === "number" && Number.isFinite(v.window) && v.window > 0));
  return ok ? "" : `the answer's context is ${JSON.stringify(v) ?? "missing"}, want null or {tokens: a number, window: a number or null}`;
};
// the accepted handoff: null, or one handoff.ts accepts
const handoff: Shape = (answer) => {
  const v = answer.handoff;
  if (v === null) return "";
  if (v === undefined) return "the answer's handoff is missing, want a handoff or null";
  const checked = checkHandoff(v);
  return "problem" in checked ? `the answer's handoff is not one: ${checked.problem}` : "";
};
// the accepted questions: null, or ones handoff.ts accepts
const questionsShape: Shape = (answer) => {
  const v = answer.questions;
  if (v === null) return "";
  if (v === undefined) return "the answer's questions is missing, want a list of questions or null";
  const checked = checkQuestions(v);
  return "problem" in checked ? `the answer's questions are not ones: ${checked.problem}` : "";
};
const session = all(
  has(["id", "string"], ["parent", "nullable-string"], ["directory", "string"], ["title", "nullable-string"], ["turns", "number"],
    ["error", "nullable-string"], ["agent", "nullable-string"], ["model", "nullable-string"], ["variant", "nullable-string"],
    ["cost", "number"], ["tokens", "object"], ["outcome", "nullable-string"], ["created", "number"], ["updated", "number"]),
  nullableNumber("busy"),
  nullableNumber("idle"),
  nested("tokens", tokens),
  oneOf("role", [...ROLES]),
  oneOf("state", ["idle", "busy", "error"]),
  context,
  handoff,
  questionsShape,
);
const times = (...fields: string[]): Shape => all(...fields.map(nullableNumber));
const error: Shape = (answer) => (answer === null ? "" : all(has(["type", "nullable-string"], ["message", "nullable-string"]), nullableNumber("status"))(answer));
const part = has(["type", "nullable-string"], ["text", "nullable-string"], ["name", "nullable-string"], ["uri", "nullable-string"], ["mime", "nullable-string"]);
const message = all(
  has(["id", "string"], ["session", "string"], ["text", "string"], ["tools", "array"], ["time", "object"], ["model", "nullable-string"],
    ["agent", "nullable-string"], ["finish", "nullable-string"], ["tokens", "nullable-object"], ["error", "nullable-object"]),
  oneOf("kind", ["user", "assistant", "synthetic", "idle", "shell", "other"]),
  oneOf("role", ["user", "assistant"]),
  nullableNumber("cost"),
  nested("time", times("created", "completed")),
  nested("error", error),
  (answer) => (answer.tokens === null ? "" : nested("tokens", tokens)(answer)),
  each("tools", "a tool", all(
    has(["id", "nullable-string"], ["name", "string"], ["status", "string"], ["title", "string"], ["output", "array"],
      ["error", "nullable-object"], ["child", "nullable-string"], ["time", "object"]),
    each("output", "a part", part),
    nested("time", times("created", "ran", "completed")),
    nested("error", error),
  )),
);
const catalog = all(
  has(["providers", "array"], ["models", "array"]),
  each("providers", "a provider", all(has(["id", "string"], ["name", "string"], ["key", "object"], ["custom", "boolean"]),
    nested("key", has(["env", "array"], ["sealed", "boolean"])))),
  each("models", "a model", has(["provider", "string"], ["id", "string"], ["name", "string"])),
);
// an optional map from a session's id to a time in ms (`updated`, `activity`)
const timeMap = (field: string): Shape => (answer) => {
  const v = answer[field];
  if (v === undefined) return "";
  const ok = isObject(v) && Object.values(v).every((t) => typeof t === "number" && Number.isFinite(t) && t >= 0);
  return ok ? "" : `the answer's ${field} is ${JSON.stringify(v)}, want a map from a session's id to a time in ms`;
};
const runCost = all(
  has(["totalUSD", "number"], ["sessions", "array"], ["unpriced", "boolean"]), timeMap("updated"), timeMap("activity"),
  each("sessions", "a session", has(["id", "string"], ["costUSD", "number"], ["tokens", "object"], ["unpriced", "boolean"])),
);

interface Seen {
  directory: string;
  model: string;
  root: string;
  child: string;
  /** The optional operations the provider lacks (it answered their question 404). */
  lacking: Set<string>;
}

// stream: the answer is server-sent events (`ask_stream`'s), checked by `streamed` before its last event's shape;
// refused: the request must be refused with this status (the error body's shape is checked)
type Question = { route: Route; arg: (seen: Seen) => Json; shape: Shape; then?: (answer: Json, seen: Seen) => string; stream?: true; refused?: number };
const refusal = all(has(["error", "string"]), oneOf("kind", ["rejected"]));
const questions: Question[] = [
  { route: ["GET", "/health"], arg: () => ({}), shape: health },
  { route: ["GET", "/catalog"], arg: () => ({}), shape: catalog },
  {
    route: ["POST", "/models"],
    arg: (seen) => ({ roles: { lead: seen.model } }),
    shape: all(has(["problems", "array"]), each("problems", "a problem", has(["role", "string"], ["ref", "string"], ["detail", "string"]))),
  },
  {
    route: ["POST", "/sessions"],
    arg: (seen) => ({ role: "lead", directory: seen.directory, title: "agent-harness@1's check", model: seen.model, handoff: { point: 300_000, rounds: 2 } }),
    shape: session,
    then: (answer, seen) => {
      seen.root = String(answer.id);
      return answer.parent === null ? "" : "the answer's parent is not null, want null for a root session";
    },
  },
  {
    route: ["POST", "/sessions"],
    arg: (seen) => ({ role: "builder", directory: seen.directory, title: "agent-harness@1's check: a child", parent: seen.root, model: seen.model }),
    shape: session,
    then: (answer, seen) => {
      seen.child = String(answer.id);
      return answer.parent === seen.root ? "" : `the answer's parent is ${JSON.stringify(answer.parent)}, want ${seen.root}`;
    },
  },
  // every other role of the contract's ROLES: a session each, never prompted (no model call)
  ...ROLES.filter((role) => role !== "lead" && role !== "builder").map((role): Question => ({
    route: ["POST", "/sessions"],
    arg: (seen) => ({ role, directory: seen.directory, title: `agent-harness@1's check: ${role}`, model: seen.model }),
    shape: session,
    then: (answer) => answer.role === role ? "" : `the answer's role is ${JSON.stringify(answer.role)}, want ${role}`,
  })),
  { route: ["GET", "/session"], arg: (seen) => ({ id: seen.root }), shape: session },
  {
    route: ["GET", "/session/tree"],
    arg: (seen) => ({ id: seen.root }),
    shape: all(has(["sessions", "array"]), each("sessions", "a session", session)),
    then: (answer, seen) => {
      const ids = (answer.sessions as Json[]).map((s) => s.id);
      if (ids[0] !== seen.root) return `the answer's sessions start with ${JSON.stringify(ids[0])}, want the root ${seen.root}`;
      return ids.includes(seen.child) ? "" : `the answer's sessions do not hold the child ${seen.child}`;
    },
  },
  { route: ["POST", "/session/prompt"], arg: (seen) => ({ id: seen.root, text: "Answer: ok.", first: true }), shape: () => "" },
  {
    route: ["GET", "/session/messages"],
    arg: (seen) => ({ id: seen.root }),
    shape: all(has(["messages", "array"], ["next", "nullable-string"]), each("messages", "a message", message)),
  },
  { route: ["POST", "/session/interrupt"], arg: (seen) => ({ id: seen.root }), shape: has(["interrupted", "boolean"]) },
  {
    route: ["POST", "/session/permissions"],
    arg: (seen) => ({ id: seen.root }),
    shape: all(has(["permissions", "array"]),
      each("permissions", "a permission", has(["id", "string"], ["session", "string"], ["action", "string"], ["resource", "string"]))),
  },
  { route: ["GET", "/cost"], arg: (seen) => ({ root: seen.root }), shape: runCost },
  { route: ["POST", "/session/handoff"], arg: (seen) => ({ id: seen.root, ask: "pause" }), shape: () => "" },
  { route: ["POST", "/session/handoff"], arg: (seen) => ({ id: seen.root, ask: "answers" }), shape: () => "" },
  { route: ["POST", "/session/handoff"], arg: (seen) => ({ id: seen.root, ask: "confirm" }), shape: () => "" },
  {
    route: ["POST", "/ask"],
    arg: (seen) => ({ question: "What is abox? Answer in one sentence.", context: "abox runs coding agents on a box.", model: seen.model }),
    shape: has(["text", "string"], ["model", "string"], ["costUSD", "number"], ["unpriced", "boolean"]),
    then: (answer) => (answer.text === "" ? "the answer's text is empty, want the answer" : answer.model === "" ? "the answer's model is empty" : ""),
  },
  {
    route: ["POST", "/ask"],
    arg: (seen) => ({ question: "What is abox?", context: "", model: seen.model, purpose: "summarise" }),
    shape: refusal,
    refused: 422,
  },
  {
    route: ["POST", "/ask/stream"],
    arg: (seen) => ({ question: "What do the new messages mean for the task?", purpose: "interpret", model: seen.model,
      context: JSON.stringify({ task: { state: "working" }, messages: [{ person: "octocat", text: "thanks!" }] }) }),
    shape: has(["model", "string"], ["costUSD", "number"], ["unpriced", "boolean"]),
    then: (answer) => (answer.model === "" ? "the answer's model is empty" : ""),
    stream: true,
  },
];

/**
 * `ask_stream`'s events: `delta` events (`{text}`), then one `answer` or one `error`, nothing after; the deltas' text not
 * empty. Answers the `answer` event's data, or why the stream is not one.
 */
function streamed(text: string): Json | string {
  let joined = "";
  let last: Json | null = null;
  for (const block of text.split("\n\n").filter((b) => b.trim() !== "")) {
    const lines = block.split("\n");
    const name = lines.find((l) => l.startsWith("event: "))?.slice(7) ?? "";
    const data = lines.filter((l) => l.startsWith("data: ")).map((l) => l.slice(6)).join("\n");
    let parsed: unknown;
    try {
      parsed = JSON.parse(data);
    } catch {
      return `the ${name || "unnamed"} event's data is not JSON: ${data.slice(0, 200)}`;
    }
    if (!isObject(parsed)) return `the ${name} event's data is not a JSON object`;
    if (last !== null) return `an event follows the last one (${name})`;
    if (name === "delta") {
      if (typeof parsed.text !== "string") return "a delta event's text is not a string";
      joined += parsed.text;
    } else if (name === "answer") last = parsed;
    else if (name === "error") return `the stream ended with an error event: ${String(parsed.kind)}: ${String(parsed.error).slice(0, 200)}`;
    else return `an unknown event ${JSON.stringify(name)}`;
  }
  if (last === null) return "the stream ended without its answer event";
  if (joined.trim() === "") return "the stream's deltas hold no text, want the answer";
  return last;
}

async function check(socket: string, directory: string, model: string): Promise<string> {
  const wrong = drift(contract, questions.map((q) => q.route));
  if (wrong) return wrong;
  const seen: Seen = { directory, model, root: "", child: "", lacking: new Set() };
  for (const q of questions) {
    const [method, route] = q.route;
    const arg = q.arg(seen);
    const query = new URLSearchParams(Object.entries(arg).map(([k, v]): [string, string] => [k, String(v)])).toString();
    const path = method === "GET" && query ? `${route}?${query}` : route;
    const at = `${operationOf(contract, q.route)}: ${method} ${path}`;
    let answer: Answer;
    try {
      answer = await ask(socket, method, path, method === "GET" ? undefined : arg, route.startsWith("/ask") ? 150 : 60);
    } catch (e) {
      return `${at}: ${e instanceof Error ? e.message : String(e)}`;
    }
    const { status, text } = answer;
    const op = operationOf(contract, q.route);
    // an optional operation's 404 is a provider without it (built for an older revision): it passes, named on the ok line
    if (status === 404 && contract.optional?.includes(op)) {
      seen.lacking.add(op);
      continue;
    }
    if (q.refused !== undefined) {
      if (status !== q.refused) return `${at}: ${status}, want ${q.refused}: ${text.slice(0, 200)}`;
    } else if (status < 200 || status > 299) return `${at}: ${status}, want 2xx: ${text.slice(0, 200)}`;
    let parsed: Json | string;
    if (q.stream) {
      if (!answer.type.startsWith("text/event-stream")) return `${at}: the answer is ${answer.type || "untyped"}, want text/event-stream`;
      parsed = streamed(text);
    } else parsed = objectOf(text);
    if (typeof parsed === "string") return `${at}: ${parsed}`;
    const why = q.shape(parsed) || (q.then?.(parsed, seen) ?? "");
    if (why) return `${at}: ${why}`;
  }
  lacking.push(...seen.lacking);
  return "";
}

const lacking: string[] = [];

const [socket, directory = "/tmp", model = "fake/model", ...rest] = process.argv.slice(2);
if (!socket || rest.length > 0) {
  usage("SOCKET [DIRECTORY] [MODEL] (a provider's socket; default /tmp, fake/model)");
}
const wrong = await check(socket, directory, model);
finish(contract, wrong, Object.keys(contract.operations).length, lacking);
