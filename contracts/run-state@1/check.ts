// run-state@1's conformance check, `node check.ts SOCKET`: asks each operation of contract.json once and checks the
// 2xx answer's shape (README.md); exit 0, 1 (first mismatch on stderr) or 2 (usage). An operation without a question,
// or the reverse, is a mismatch. Every operation reads: it changes nothing.
import { type Answer, ask, contractIn, drift, finish, isObject, type Json, objectOf, type Route, usage } from "../lib/check.ts";

const contract = contractIn(import.meta.dirname);

const PHASES = ["triaging", "planning", "building", "delivering", "correcting", "waiting"];
const KINDS = ["started", "phase", "stalled", "ended", "task"];
const STATES = ["queued", "working", "waiting", "paused", "review", "blocked", "cancelled"];
const WAITS_ON = ["answers", "budget", "confirm", "approval", "push"];
const STAGES = ["planning", "approval", "phases", "done"];

// shape: what the answer must hold, "" when it does.
type Shape = (answer: Json) => string;
type Kind = "string" | "number" | "boolean" | "array";
const fields = (where: string, value: Json, ...want: Array<[string, Kind]>): string => {
  for (const [field, kind] of want) {
    const v = value[field];
    const ok = kind === "array" ? Array.isArray(v) : kind === "number" ? Number.isInteger(v) : typeof v === kind;
    if (!ok) return `${where}${field} is ${JSON.stringify(v) ?? "missing"}, want ${kind === "array" ? "an array" : `a ${kind}`}`;
  }
  return "";
};
const each = (list: unknown[], name: string, shape: (item: Json, where: string) => string): string => {
  for (const [i, item] of list.entries()) {
    const where = `the answer's ${name}[${i}].`;
    if (!isObject(item)) return `the answer's ${name}[${i}] is not an object`;
    const why = shape(item, where);
    if (why) return why;
  }
  return "";
};

const run = (r: Json, where: string): string =>
  fields(where, r, ["run_id", "string"], ["source", "string"], ["thread", "string"], ["repo", "string"], ["phase", "string"], ["started_at", "string"]) ||
  (PHASES.includes(r.phase as string) ? "" : `${where}phase ${JSON.stringify(r.phase)} is not one of ${PHASES.join(", ")}`);

// a plan's summary: its stage, its counts (whole numbers), `gates` only `phase`
const plan = (p: unknown, where: string): string => {
  if (p === undefined) return "";
  if (!isObject(p)) return `${where}plan is not an object`;
  const at = `${where}plan.`;
  return (
    fields(at, p, ["stage", "string"], ["phases", "number"], ["done", "number"], ["total", "number"]) ||
    (STAGES.includes(p.stage as string) ? "" : `${at}stage ${JSON.stringify(p.stage)} is not one of ${STAGES.join(", ")}`) ||
    (p.phase === undefined ? "" : fields(at, p, ["phase", "number"])) ||
    (p.gates === undefined || p.gates === "phase" ? "" : `${at}gates ${JSON.stringify(p.gates)} is not phase`)
  );
};

const task = (t: Json, where: string): string =>
  fields(where, t, ["source", "string"], ["thread", "string"], ["repo", "string"], ["state", "string"], ["since", "string"]) ||
  (STATES.includes(t.state as string) ? "" : `${where}state ${JSON.stringify(t.state)} is not one of ${STATES.join(", ")}`) ||
  (t.on === undefined || WAITS_ON.includes(t.on as string) ? "" : `${where}on ${JSON.stringify(t.on)} is not one of ${WAITS_ON.join(", ")}`) ||
  plan(t.plan, where);

// every kind but task names its run; a task moment names its state and the state it left
const moment = (m: Json, where: string): string =>
  fields(where, m, ["seq", "number"], ["at", "string"], ["kind", "string"], ["source", "string"], ["thread", "string"], ["repo", "string"]) ||
  (KINDS.includes(m.kind as string) ? "" : `${where}kind ${JSON.stringify(m.kind)} is not one of ${KINDS.join(", ")}`) ||
  (m.kind === "task" ? fields(where, m, ["state", "string"], ["from", "string"]) : fields(where, m, ["run_id", "string"]));

// The question for each operation: its route, its query, the shape of the answer.
type Question = { route: Route; query?: string; shape: Shape };
const questions: Record<string, Question> = {
  health: {
    route: ["GET", "/health"],
    shape: (a) => fields("the answer's ", a, ["status", "string"], ["epoch", "string"]),
  },
  runs: {
    route: ["GET", "/runs"],
    shape: (a) => fields("the answer's ", a, ["epoch", "string"], ["runs", "array"]) || each(a.runs as unknown[], "runs", run),
  },
  tasks: {
    route: ["GET", "/tasks"],
    shape: (a) => fields("the answer's ", a, ["epoch", "string"], ["tasks", "array"]) || each(a.tasks as unknown[], "tasks", task),
  },
  events: {
    route: ["GET", "/events"],
    query: "after=0",
    shape: (a) =>
      fields("the answer's ", a, ["epoch", "string"], ["events", "array"], ["next", "number"], ["gap", "boolean"]) ||
      each(a.events as unknown[], "events", moment),
  },
};

async function check(socket: string): Promise<string> {
  const wrong = drift(contract, Object.values(questions).map((q) => q.route));
  if (wrong) return wrong;
  for (const [op, q] of Object.entries(questions)) {
    const [method, route] = q.route;
    const path = q.query ? `${route}?${q.query}` : route;
    const at = `${op}: ${method} ${path}`;
    let answer: Answer;
    try {
      answer = await ask(socket, method, path, undefined, 10);
    } catch (e) {
      return `${at}: ${e instanceof Error ? e.message : String(e)}`;
    }
    const { status, text } = answer;
    if (status < 200 || status > 299) return `${at}: ${status}, want 2xx: ${text.slice(0, 200)}`;
    const parsed = objectOf(text);
    if (typeof parsed === "string") return `${at}: ${parsed}`;
    const why = q.shape(parsed);
    if (why) return `${at}: ${why}`;
  }
  return "";
}

const [socket, ...rest] = process.argv.slice(2);
if (!socket || rest.length > 0) {
  usage("SOCKET (the provider's socket: /run/abox-svc/run-state-1/core.sock)");
}
const wrong = await check(socket);
finish(contract, wrong, Object.keys(contract.operations).length);
