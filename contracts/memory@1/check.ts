// memory@1's conformance check, `node check.ts URL` (Memory's: http://127.0.0.1:8888): asks each operation of
// contract.json once and checks the 2xx answer's shape (README.md); exit 0, 1 (first mismatch on stderr) or 2 (usage).
// An operation without a question, or the reverse, is a mismatch. It writes to the bank abox-check: never point it at
// a Memory whose bank abox-check you keep.
import { type Answer, ask, contractIn, finish, type Json, objectOf, type Route, usage } from "../lib/check.ts";

const contract = contractIn(import.meta.dirname);

const BANK = "abox-check";

// shape: what the answer must hold, "" when it does.
type Shape = (answer: Json) => string;
const has = (field: string, kind: "string" | "array" | "true"): Shape => (answer) => {
  const v = answer[field];
  const ok = kind === "array" ? Array.isArray(v) : kind === "true" ? v === true : typeof v === kind;
  const want = { string: "a string", array: "an array", true: "true" }[kind];
  return ok ? "" : `the answer's ${field} is ${JSON.stringify(v) ?? "missing"}, want ${want}`;
};

// The question for each operation: a route of it (each * the bank abox-check), the body sent (JSON, for a POST), the
// shape of the answer.
type Question = { route: Route; body?: Json; shape: Shape; seconds?: number };
const questions: Record<string, Question> = {
  health: { route: ["GET", "/health"], shape: has("status", "string") },
  recall: {
    route: ["POST", "/v1/default/banks/*/memories/recall"],
    body: { query: "how is memory@1 checked" },
    shape: has("results", "array"),
  },
  retain: {
    route: ["POST", "/v1/default/banks/*/memories"],
    body: { items: [{ content: "memory@1 is checked by contracts/memory@1/check.ts" }] },
    shape: has("success", "true"),
  },
  // reflect asks the provider's model: seconds to minutes on a real one
  reflect: {
    route: ["POST", "/v1/default/banks/*/reflect"],
    body: { query: "how is memory@1 checked", budget: "low" },
    shape: has("text", "string"),
    seconds: 120,
  },
  banks: { route: ["GET", "/version"], shape: has("api_version", "string") },
};

// drift: the operations of contract.json and the questions, one for one, each question's route the operation's.
function drift(): string {
  for (const op of Object.keys(contract.operations)) {
    if (!(op in questions)) return `${op}: check.ts has no question for this operation of contract.json`;
  }
  for (const [op, q] of Object.entries(questions)) {
    const routes = contract.operations[op];
    if (!routes) return `${op}: check.ts asks an operation contract.json does not have`;
    if (!routes.some(([m, p]) => m === q.route[0] && p === q.route[1])) {
      return `${op}: check.ts asks ${q.route.join(" ")}, not a route of the operation in contract.json`;
    }
  }
  return "";
}

async function check(base: URL): Promise<string> {
  const wrong = drift();
  if (wrong) return wrong;
  for (const [op, q] of Object.entries(questions)) {
    const [method, route] = q.route;
    const path = route.replaceAll("*", BANK);
    const at = `${op}: ${method} ${path}`;
    const body = q.body ?? (method === "POST" || method === "PUT" || method === "PATCH" ? {} : undefined);
    let answer: Answer;
    try {
      answer = await ask(base, method, path, body, q.seconds ?? 10);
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

// endpoint: the provider's URL, null when it is not http://HOST[:PORT] (a socket path, a path, a query: not one)
function endpoint(arg: string | undefined): URL | null {
  if (!arg || !URL.canParse(arg)) return null;
  const u = new URL(arg);
  return u.protocol === "http:" && u.username === "" && u.password === "" && u.pathname === "/" && u.search === "" && u.hash === ""
    ? u : null;
}

const base = endpoint(process.argv[2]);
if (!base || process.argv.length > 3) {
  usage("URL (the provider's: http://127.0.0.1:PORT)");
}
const wrong = await check(base);
finish(contract, wrong, Object.keys(questions).length);
