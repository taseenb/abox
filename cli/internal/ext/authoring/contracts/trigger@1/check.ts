// trigger@1's conformance check, `node check.ts SOCKET [THREAD [REPO]]`: asks each route of contract.json once and
// checks the 2xx answer's shape (README.md); exit 0, 1 (first mismatch on stderr) or 2 (usage). A route without a
// question, or the reverse, is a mismatch: a contract change changes this file.
// It replies on THREAD (default acme/web#1), sets it idle, reopens it (open already: no change), acks an item and
// prepares REPO: never point it at a channel people read.
import { type Answer, ask, contractIn, drift, finish, isObject, type Json, objectOf, operationOf, type Route, usage } from "../lib/check.ts";

const contract = contractIn(import.meta.dirname);

// shape: what the answer must hold, "" when it does (`seen`: what the questions before learnt).
type Shape = (answer: Json, seen: Seen) => string;
type Kind = "string" | "array" | "boolean" | "true";
const has = (...fields: Array<[string, Kind]>): Shape => (answer) => {
  for (const [field, kind] of fields) {
    const v = answer[field];
    const ok = kind === "array" ? Array.isArray(v) : kind === "true" ? v === true : typeof v === kind;
    const want = { string: "a string", array: "an array", boolean: "a boolean", true: "true" }[kind];
    if (!ok) return `the answer's ${field} is ${JSON.stringify(v) ?? "missing"}, want ${want}`;
  }
  return "";
};

// health's marks: absent (a source that shows none), or a text for each of the five marks
const MARKED = ["working", "waiting", "paused", "review", "blocked"];
const marks: Shape = (answer) => {
  const v = answer.marks;
  if (v === undefined) return "";
  const m = isObject(v) ? v : null;
  const missing = MARKED.find((mark) => typeof m?.[mark] !== "string");
  return missing === undefined ? "" : `the answer's marks has no text for ${missing}, want one for each of ${MARKED.join(", ")}`;
};
// health's words: absent (the neutral "thread"), or a thread and threads, each 1-32 printable characters, no Markdown
// metacharacter (agentd drops a bad one, runner/src/daemon/health.ts)
const WORD = /^(?! )[^\x00-\x1f\x7f\\`*_{}[\]<>()#+!|~]{1,32}(?<! )$/;
const words: Shape = (answer) => {
  const v = answer.words;
  if (v === undefined) return "";
  const w = isObject(v) ? v : null;
  const bad = ["thread", "threads"].find((name) => typeof w?.[name] !== "string" || !WORD.test(w[name] as string));
  return bad === undefined ? "" : `the answer's words.${bad} is ${JSON.stringify(w?.[bad]) ?? "missing"}, want 1-32 printable characters, no Markdown metacharacter`;
};
// health's push: absent (a source the core polls), or true (it answers a waiting items as soon as a signal comes)
const push: Shape = (answer) => (answer.push === undefined || answer.push === true ? "" : `the answer's push is ${JSON.stringify(answer.push)}, want true or none`);
// items' next_ms: absent, or the source's floor before the next ask, a whole number of milliseconds, 0 or more
const nextMs: Shape = (answer) => {
  const v = answer.next_ms;
  return v === undefined || (typeof v === "number" && Number.isInteger(v) && v >= 0) ? "" : `the answer's next_ms is ${JSON.stringify(v)}, want a whole number of milliseconds, 0 or more`;
};
// context's shown, when there: a task's state (TaskState)
const STATES = ["idle", "queued", "working", "waiting", "paused", "review", "blocked", "cancelled", "done"];
const shown: Shape = (answer) => (answer.shown === undefined || STATES.includes(answer.shown as string) ? "" : `the answer's shown is ${JSON.stringify(answer.shown)}, want one of ${STATES.join(", ")}`);
const both = (...shapes: Shape[]): Shape => (answer, seen) => shapes.map((shape) => shape(answer, seen)).find(Boolean) ?? "";
// items' signals: each its kind one of the three, its person an id and a name, its ref (when there) a string, its closed
// (when there) true
const KINDS = ["command", "message", "opened"];
const signals: Shape = (answer) => {
  for (const v of Array.isArray(answer.items) ? (answer.items as unknown[]) : []) {
    const s = isObject(v) ? v : {};
    const p = isObject(s.person) ? s.person : {};
    if (!KINDS.includes(s.kind as string)) return `a signal's kind is ${JSON.stringify(s.kind) ?? "missing"}, want one of ${KINDS.join(", ")}`;
    if (typeof p.id !== "string" || typeof p.name !== "string") return `a signal's person is ${JSON.stringify(s.person) ?? "missing"}, want {id, name} (strings)`;
    if (p.account !== undefined && !(typeof p.account === "string" && /^[A-Za-z0-9._-]{1,64}$/.test(p.account))) return `a signal's person.account is ${JSON.stringify(p.account)}, want 1-64 of A-Z, a-z, 0-9, ., _ and -`;
    if (s.ref !== undefined && typeof s.ref !== "string") return `a signal's ref is ${JSON.stringify(s.ref)}, want a string`;
    if (s.closed !== undefined && s.closed !== true) return `a signal's closed is ${JSON.stringify(s.closed)}, want true or none`;
    // its target: a repository, a project or a channel, each (when there) a text
    const target = ["repo", "project", "channel"].find((field) => s[field] !== undefined && (typeof s[field] !== "string" || s[field] === ""));
    if (target !== undefined) return `a signal's ${target} is ${JSON.stringify(s[target])}, want a text`;
  }
  return "";
};

interface Seen {
  thread: string;
  repo: string;
  item: Json | null;
  /** The optional operations the provider lacks (it answered 404). */
  lacking: string[];
}

// The question for each route, in the order asked.
// `optional`: contract.json's optional operation; a provider without it answers 404, which passes
type Question = { route: Route; arg: (seen: Seen) => Json; shape: Shape; then?: (answer: Json, seen: Seen) => void; optional?: true };
const questions: Question[] = [
  { route: ["GET", "/health"], arg: () => ({}), shape: both(has(["status", "string"], ["login", "string"]), push, marks, words) },
  {
    route: ["GET", "/items"],
    arg: (seen) => ({ wait: "0", repos: [seen.repo], prefix: "/abox" }),
    shape: both(has(["items", "array"], ["cursor", "string"]), nextMs, signals),
    then: (answer, seen) => {
      const first = (answer.items as unknown[])[0];
      seen.item = first !== null && typeof first === "object" ? (first as Json) : null;
    },
  },
  { route: ["POST", "/items/ack"], arg: (seen) => ({ id: typeof seen.item?.id === "string" ? seen.item.id : "abox-check" }), shape: has(["ok", "true"]) },
  {
    route: ["GET", "/threads/context"],
    arg: (seen) => ({ thread: seen.thread }),
    shape: both(has(["title", "string"], ["body", "string"], ["url", "string"], ["labels", "array"], ["comments", "array"], ["open", "boolean"]), shown),
  },
  {
    route: ["POST", "/threads/replies"],
    arg: (seen) => ({ thread: seen.thread, text: "trigger@1's check (contracts/trigger@1/check.ts)", reply_to: seen.thread, run_id: "abox-check" }),
    shape: has(["id", "string"]),
  },
  { route: ["POST", "/threads/status"], arg: (seen) => ({ thread: seen.thread, state: "idle" }), shape: has(["ok", "true"]) },
  { route: ["POST", "/threads/prepare"], arg: (seen) => ({ repo: seen.repo }), shape: has(["ok", "true"]) },
  { route: ["GET", "/threads/shown"], arg: (seen) => ({ repo: seen.repo, state: "working" }), shape: has(["threads", "array"]) },
  { route: ["GET", "/threads/open"], arg: (seen) => ({ threads: [seen.thread] }), shape: has(["closed", "array"]) },
  // optional: a source without it answers 404 (skipped); the thread asked is open, so reopening it changes nothing
  { route: ["POST", "/threads/reopen"], arg: (seen) => ({ thread: seen.thread }), shape: has(["ok", "true"]), optional: true },
];

async function check(socket: string, seen: Seen): Promise<string> {
  const wrong = drift(contract, questions.map((q) => q.route));
  if (wrong) return wrong;
  for (const q of questions) {
    const [method, route] = q.route;
    const arg = q.arg(seen);
    // a list is its name repeated (`repos`, `retry`)
    const pairs = Object.entries(arg).flatMap(([k, v]): Array<[string, string]> => (Array.isArray(v) ? v : [v]).map((x) => [k, String(x)]));
    const query = new URLSearchParams(pairs).toString();
    const path = method === "GET" && query ? `${route}?${query}` : route;
    const at = `${operationOf(contract, q.route)}: ${method} ${path}`;
    let answer: Answer;
    try {
      answer = await ask(socket, method, path, method === "GET" ? undefined : arg, 30);
    } catch (e) {
      return `${at}: ${e instanceof Error ? e.message : String(e)}`;
    }
    const { status, text } = answer;
    if (status === 404 && q.optional === true) {
      seen.lacking.push(operationOf(contract, q.route));
      continue;
    }
    if (status < 200 || status > 299) return `${at}: ${status}, want 2xx: ${text.slice(0, 200)}`;
    const parsed = objectOf(text);
    if (typeof parsed === "string") return `${at}: ${parsed}`;
    const why = q.shape(parsed, seen);
    if (why) return `${at}: ${why}`;
    q.then?.(parsed, seen);
  }
  return "";
}

const [socket, thread = "acme/web#1", repo = "acme/web", ...rest] = process.argv.slice(2);
if (!socket || rest.length > 0) {
  usage("SOCKET [THREAD [REPO]] (a provider's socket; THREAD default acme/web#1, REPO acme/web)");
}
const seen: Seen = { thread, repo, item: null, lacking: [] };
const wrong = await check(socket, seen);
finish(contract, wrong, Object.keys(contract.operations).length - seen.lacking.length, seen.lacking);
