// repo-host@1's conformance check, `node check.ts SOCKET [SLUG]`: asks each route of contract.json once and checks
// the 2xx answer's shape (README.md); exit 0, 1 (first mismatch on stderr) or 2 (usage). A route without a question, or
// the reverse, is a mismatch: a contract change changes this file. It asks credentials (never printed) and opens a
// draft change from branch abox-check in SLUG (default acme/web): never point it at a repository people work in.
import { type Answer, ask, contractIn, drift, finish, isObject, type Json, objectOf, operationOf, type Route, usage } from "../lib/check.ts";

const contract = contractIn(import.meta.dirname);

// shape: what the answer must hold, "" when it does. A secret field's value is never repeated.
type Shape = (answer: Json) => string;
type Kind = "string" | "array" | "boolean" | "secret" | "object" | "expiry";
const has = (...fields: Array<[string, Kind]>): Shape => (answer) => {
  for (const [field, kind] of fields) {
    const v = answer[field];
    const ok = kind === "array" ? Array.isArray(v)
      : kind === "secret" ? typeof v === "string" && v !== ""
      : kind === "object" ? isObject(v)
      : kind === "expiry" ? v === null || (typeof v === "string" && Number.isFinite(Date.parse(v)))
      : typeof v === kind;
    const want = { string: "a string", array: "an array", boolean: "a boolean", secret: "a string, not empty", object: "an object",
      expiry: "null or an ISO 8601 time" }[kind];
    if (!ok) return `the answer's ${field} is ${kind === "secret" ? "not one" : JSON.stringify(v) ?? "missing"}, want ${want}`;
  }
  return "";
};

// a word: 1-32 printable characters, no Markdown metacharacter (agentd drops a bad one, runner/src/daemon/health.ts)
const WORD = /^(?! )[^\x00-\x1f\x7f\\`*_{}[\]<>()#+!|~]{1,32}(?<! )$/;
/** One lowercase word (a-z, 0-9, -; at most 32), as `health`'s `auth`. */
const LOWER_WORD = /^[a-z][a-z0-9-]{0,31}$/;
// a list of at most `max` strings, each `ok`
const listOf = (field: string, max: number, ok: (v: string) => boolean, want: string): Shape => (answer) => {
  const v = answer[field];
  if (v === undefined) return "";
  if (!Array.isArray(v) || v.length > max) return `the answer's ${field} is not an array of at most ${max}`;
  const bad = v.find((entry) => typeof entry !== "string" || !ok(entry));
  return bad === undefined ? "" : `the answer's ${field} holds ${JSON.stringify(bad)}, want ${want}`;
};

// health's answer: how the host authenticates, who it acts as, the commits' author, the repositories it cannot serve;
// its words for a change and its protected paths when it says them; no other field
const HEALTH_FIELDS = new Set(["status", "auth", "login", "author", "unavailable", "words", "protected"]);
const health: Shape = (answer) => {
  const unknown = Object.keys(answer).find((field) => !HEALTH_FIELDS.has(field));
  if (unknown !== undefined) return `the answer's ${unknown} is not a field of health`;
  const why = has(["status", "string"], ["login", "string"], ["author", "object"], ["unavailable", "object"])(answer);
  if (why) return why;
  if (typeof answer.auth !== "string" || !LOWER_WORD.test(answer.auth)) {
    return `the answer's auth is ${JSON.stringify(answer.auth) ?? "missing"}, want one lowercase word (a-z, 0-9, -; at most 32)`;
  }
  const author = answer.author as Json;
  if (typeof author.name !== "string" || typeof author.email !== "string") return "the answer's author is not {name, email}, two strings";
  const wrong = Object.entries(answer.unavailable as Json).find(([, kind]) => typeof kind !== "string");
  if (wrong) return `the answer's unavailable names ${wrong[0]} without a reason, want a string`;
  if (answer.words !== undefined) {
    const w = isObject(answer.words) ? answer.words : {};
    const bad = ["change", "changes", "short"].find((name) => (name !== "short" || w[name] !== undefined) && (typeof w[name] !== "string" || !WORD.test(w[name] as string)));
    if (bad) return `the answer's words.${bad} is ${JSON.stringify(w[bad]) ?? "missing"}, want 1-32 printable characters, no Markdown metacharacter`;
  }
  return listOf("protected", 32, (v) => v !== "" && v.length <= 200 && !v.startsWith("/"), "a relative path or glob")(answer);
};

// each entry of the answer's `field` (an array `has` checked) holds the fields; `one` names what an entry is
const each = (field: string, one: string, shape: Shape): Shape => (answer) => {
  const list = answer[field] as unknown[];
  for (const [i, entry] of list.entries()) {
    const why = isObject(entry) ? shape(entry) : "it is not an object";
    if (why) return `the answer's ${field}[${i}] (${one}): ${why.replace(/^the answer's /, "")}`;
  }
  return "";
};
// the shapes in order, the first mismatch (a later one may rely on an earlier: `each` on `has`'s array)
const all = (...shapes: Shape[]): Shape => (answer) => {
  for (const shape of shapes) {
    const why = shape(answer);
    if (why) return why;
  }
  return "";
};
const word = (field: string): Shape => (answer) =>
  typeof answer[field] === "string" && LOWER_WORD.test(answer[field] as string)
    ? ""
    : `the answer's ${field} is ${JSON.stringify(answer[field]) ?? "missing"}, want one lowercase word (a-z, 0-9, -; at most 32)`;
const oneOf = (field: string, values: string[]): Shape => (answer) =>
  values.includes(answer[field] as string) ? "" : `the answer's ${field} is ${JSON.stringify(answer[field]) ?? "missing"}, want one of ${values.join(", ")}`;
const optional = (field: string, kind: "boolean" | "array"): Shape => (answer) =>
  answer[field] === undefined ? "" : has([field, kind])(answer);

// repos' answer: each repository's slug, default branch, push and visibility; `truncated` and `notes` when said
const repos = all(
  has(["repos", "array"]),
  each("repos", "a repository", has(["slug", "string"], ["default_branch", "string"], ["can_push", "boolean"], ["private", "boolean"])),
  optional("truncated", "boolean"),
  optional("notes", "array"),
);

const files = all(
  has(["empty", "boolean"], ["root", "array"], ["files", "array"]),
  each("root", "an entry", all(has(["name", "string"]), oneOf("type", ["file", "dir", "symlink", "submodule"]))),
  each("files", "a file", has(["name", "string"], ["text", "string"])),
);

// access' answer: each verdict {ok, why?} (push always, change when asked, paths when there: a provider built for a
// revision before 3 ignores the question), who the credential acts as, its kind and (revision 2) its name, a
// sentence's subject on one line
const verdict = (field: string, asked: boolean): Shape => (answer) => {
  const v = answer[field];
  if (v === undefined && !asked) return "";
  if (!isObject(v) || typeof v.ok !== "boolean") return `the answer's ${field} is ${JSON.stringify(v) ?? "missing"}, want {ok, why?}`;
  if (v.why !== undefined && (typeof v.why !== "string" || v.why === "")) return `the answer's ${field}.why is ${JSON.stringify(v.why)}, want a sentence`;
  return v.ok || typeof v.why === "string" ? "" : `the answer's ${field} is not ok and has no why`;
};
// `kind`: the credential's kind, any word (GitHub's `app`, `classic`, `fine-grained`), as `health`'s `auth`
const subject: Shape = (answer) => {
  const v = answer.credential;
  return typeof v === "string" && v.trim() !== "" && v.length <= 64 && !/[\r\n]/.test(v)
    ? ""
    : `the answer's credential is ${JSON.stringify(v) ?? "missing"}, want the credential as a sentence's subject (1-64 characters, one line)`;
};
const access = all(verdict("push", true), verdict("change", true), has(["login", "string"]), word("kind"), subject);
const accessPaths = all(verdict("push", true), verdict("paths", false), has(["login", "string"]), word("kind"), subject);

// a row's subject (revision 2): `about` credential or access when there, `repo` a slug only on an access row
const about: Shape = (row) => {
  if (row.about !== undefined && row.about !== "credential" && row.about !== "access") {
    return `the answer's about is ${JSON.stringify(row.about)}, want credential, access or none`;
  }
  if (row.repo === undefined) return "";
  if (row.about !== "access") return `the answer's repo is on a row about ${JSON.stringify(row.about) ?? "nothing"}, want it only on an access row`;
  return typeof row.repo === "string" && row.repo.includes("/") ? "" : `the answer's repo is ${JSON.stringify(row.repo)}, want a repository's slug`;
};
const checks = all(has(["checks", "array"]), each("checks", "a row", all(has(["name", "string"], ["text", "string"]), oneOf("level", ["ok", "warn", "fail"]), about)));

interface Seen {
  slug: string;
  change: string;
  /** The optional operations the provider lacks (it answered their first question 404): their questions are skipped. */
  lacking: Set<string>;
  /** The optional operations the provider has (it answered one of their questions): a 404 to them is then a mismatch. */
  served: Set<string>;
}

// The question for each route, in the order asked. An optional operation's (contract.json's `optional`) first answer
// 404 is a provider without it, which passes and is named on the ok line; a provider that has it never answers it 404.
// `unseen`: asked of a repository the host does not hold: any refusal passes but 404 (a host with `access` answers it
// `push.ok` false, or refuses with 403)
type Question = {
  route: Route; arg: (seen: Seen) => Json; shape: Shape; then?: (answer: Json, seen: Seen) => void; unseen?: true;
};
const questions: Question[] = [
  { route: ["GET", "/health"], arg: () => ({}), shape: health },
  { route: ["GET", "/repos"], arg: () => ({}), shape: repos },
  {
    route: ["GET", "/repo"],
    arg: (seen) => ({ slug: seen.slug }),
    shape: all(has(["exists", "boolean"], ["can_push", "boolean"]), optional("private", "boolean")),
  },
  { route: ["GET", "/repo/files"], arg: (seen) => ({ slug: seen.slug, names: "package.json" }), shape: files },
  { route: ["GET", "/repo/access"], arg: (seen) => ({ slug: seen.slug, change: "1" }), shape: access },
  { route: ["GET", "/repo/access"], arg: (seen) => ({ slug: seen.slug, paths: ".ci/build.yml" }), shape: accessPaths },
  { route: ["GET", "/repo/access"], arg: () => ({ slug: "abox-check/no-such-repository" }), shape: all(verdict("push", true), has(["login", "string"]), word("kind"), subject), unseen: true },
  { route: ["GET", "/repo/remote"], arg: (seen) => ({ slug: seen.slug }), shape: has(["url", "string"]) },
  {
    route: ["POST", "/repo/credential"],
    arg: (seen) => ({ slug: seen.slug, use: "fetch" }),
    shape: has(["username", "string"], ["password", "secret"], ["expires_at", "expiry"]),
  },
  // the core's renewal after git's authentication failed: a credential again (a fresh one, or the same)
  {
    route: ["POST", "/repo/credential"],
    arg: (seen) => ({ slug: seen.slug, use: "fetch", renew: true }),
    shape: has(["username", "string"], ["password", "secret"], ["expires_at", "expiry"]),
  },
  { route: ["GET", "/changes"], arg: (seen) => ({ slug: seen.slug, state: "all" }), shape: has(["changes", "array"]) },
  // the core's reconcile: those updated since its mark (a host that cannot tell answers them all)
  { route: ["GET", "/changes"], arg: (seen) => ({ slug: seen.slug, state: "all", since: "2000-01-01T00:00:00.000Z" }), shape: has(["changes", "array"]) },
  {
    route: ["POST", "/changes"],
    arg: (seen) => ({ slug: seen.slug, head: "abox-check", base: "main", title: "repo-host@1's check", body: "contracts/repo-host@1/check.ts" }),
    shape: has(["id", "string"], ["url", "string"], ["state", "string"], ["head", "string"]),
    then: (answer, seen) => {
      seen.change = String(answer.id);
    },
  },
  { route: ["GET", "/change"], arg: (seen) => ({ id: seen.change }), shape: has(["id", "string"], ["state", "string"], ["head", "string"]) },
  { route: ["GET", "/change/diff"], arg: (seen) => ({ id: seen.change }), shape: has(["diff", "string"]) },
  {
    route: ["GET", "/change/feedback"],
    arg: (seen) => ({ id: seen.change, before: "abox-check" }),
    shape: has(["found", "boolean"], ["comments", "array"]),
  },
  { route: ["GET", "/checks"], arg: (seen) => ({ repos: seen.slug, managed: seen.slug }), shape: checks },
  // a handle the host may not know: a refusal passes, but no 404
  { route: ["GET", "/account"], arg: () => ({ handle: "abox-check" }), shape: has(["account", "string"]), unseen: true },
];

async function check(socket: string, slug: string, seen: Seen): Promise<string> {
  const wrong = drift(contract, questions.map((q) => q.route));
  if (wrong) return wrong;
  for (const q of questions) {
    const [method, route] = q.route;
    const op = operationOf(contract, q.route);
    if (seen.lacking.has(op)) continue;
    const arg = q.arg(seen);
    const query = new URLSearchParams(Object.entries(arg).map(([k, v]): [string, string] => [k, String(v)])).toString();
    const path = method === "GET" && query ? `${route}?${query}` : route;
    const at = `${op}: ${method} ${path}`;
    let answer: Answer;
    try {
      answer = await ask(socket, method, path, method === "GET" ? undefined : arg, 30);
    } catch (e) {
      return `${at}: ${e instanceof Error ? e.message : String(e)}`;
    }
    const { status, text } = answer;
    // a credential's answer is never repeated, whatever its status
    const shown = route === "/repo/credential" ? "(not shown)" : text.slice(0, 200);
    const optional = contract.optional?.includes(op) === true;
    if (status === 404 && optional && !seen.served.has(op)) {
      seen.lacking.add(op);
      continue;
    }
    // access asked of a repository the host does not hold: push.ok false, or a 403
    if (status === 404 && optional) return `${at}: 404, which ${op}, an optional operation, keeps for a provider without it: answer push.ok false, or refuse with 403: ${shown}`;
    if (optional) seen.served.add(op);
    if (q.unseen && status > 299) continue;
    if (status < 200 || status > 299) return `${at}: ${status}, want 2xx: ${shown}`;
    const parsed = objectOf(text, shown);
    if (typeof parsed === "string") return `${at}: ${parsed}`;
    const why = q.shape(parsed);
    if (why) return `${at}: ${why}`;
    q.then?.(parsed, seen);
  }
  return "";
}

const [socket, slug = "acme/web", ...rest] = process.argv.slice(2);
if (!socket || rest.length > 0) {
  usage("SOCKET [SLUG] (a provider's socket; SLUG default acme/web)");
}
const seen: Seen = { slug, change: "", lacking: new Set(), served: new Set() };
const wrong = await check(socket, slug, seen);
finish(contract, wrong, Object.keys(contract.operations).length - seen.lacking.size, seen.lacking);
