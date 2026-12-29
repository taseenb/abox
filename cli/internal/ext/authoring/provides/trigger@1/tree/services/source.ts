// The trigger source (services.source in extension.json): it serves __CONTRACT__ on the socket systemd hands it (named
// __SLUG__), else on its first argument ({{provides.__CONTRACT__}}: /run/__ID__/contracts/__SLUG__.sock), through
// contracts/lib/listen.ts, and answers through contracts/lib/serve.ts (copies of abox's), from a folder: each signal
// is a JSON file of DATADIR/inbox/, its second argument (/var/lib/__ID__), and each reply and status the core sends is
// a line appended to DATADIR/outbox.jsonl. It is a working start for a source of your own (a chat's): replace the
// folder with your channel's API and keep the handlers' types: each operation's handler answers its type in
// contracts/__CONTRACT__/types.ts (TriggerSource) and is served on the contract's route (TRIGGER_SOURCE_OPERATIONS); npm
// run check checks the types, and test/source.test.ts checks the answers against the contract (npm test).
//
// A signal's file: {"id", "repo", "thread", "person", "body"}, and "kind" ("command" when absent): "person" is who said
// it, the id the box's people list names as `__ID__:PERSON`, and "body" the command's text, its verb and options
// included (the core's grammar reads them). The signals are taken by their files' names, in order, and the core keeps
// the cursor, the last name taken: the source keeps no state of its own. Only root writes into DATADIR (abox gives the
// service /var/lib/__ID__ as its state folder, systemd's /var/lib/private/__ID__, root's 0700 above it). Only a person
// on the people list starts, steers or stops a run, and the core refuses one for a repository the box does not have.
//
// abox writes its unit, abox-__ID__-source.service: it runs as the extension's own account, which owns DATADIR, in
// abox's sandbox, with no network but its socket. It handles SIGTERM to end its calls and leave at once.
// At a path it makes the socket, mode 0666 (/run/__ID__, 0700, keeps everyone else out), and replaces the one its last
// run left.
import { appendFileSync, existsSync, mkdirSync, readFileSync, readdirSync, statSync } from "node:fs";
import { createServer } from "node:http";
import { basename, join } from "node:path";
import { TRIGGER_SOURCE_OPERATIONS } from "../contracts/__CONTRACT__/types.ts";
import type {
  TriggerSource, HostErrorBody, ItemsPage, Posted, ThreadContext, TaskState, Signal, SignalKind,
} from "../contracts/__CONTRACT__/types.ts";
import { listen } from "../contracts/lib/listen.ts";
import { type Json, readJson, send } from "../contracts/lib/serve.ts";

const [socket, dataDir, ...rest] = process.argv.slice(2);
if (!socket || !dataDir || rest.length > 0) {
  console.error("usage: node services/source.ts SOCKET DATADIR");
  process.exit(2);
}
const inbox = join(dataDir, "inbox");
const outbox = join(dataDir, "outbox.jsonl");
// who the source acts as in its channel: the folder's name (the extension's id)
const login = basename(dataDir);
const KINDS: readonly string[] = ["command", "message", "opened"] satisfies SignalKind[];
const STATES: readonly string[] =
  ["idle", "queued", "working", "waiting", "paused", "review", "blocked", "cancelled", "done"] satisfies TaskState[];
// at most this many items an answer; the cursor holds the rest
const PAGE = 50;
// a file that does not read as JSON and changed this recently may be half written: the page stops before it
const WRITING_MS = 10_000;

// a request that will not work again: trigger@1's `refused` (404 for what is not there, 422 for a body it cannot take)
class Refused extends Error {
  status: number;
  constructor(message: string, status = 422) {
    super(message);
    this.status = status;
  }
}

// names: the inbox's item files, in order (a name starting with a dot is a file being written: move it in whole).
function names(): string[] {
  mkdirSync(inbox, { recursive: true });
  return readdirSync(inbox)
    .filter((n) => n.endsWith(".json") && !n.startsWith("."))
    .sort();
}

// read: a file's JSON object, "writing" while it may be half written, null when it is not one (logged).
function read(name: string): Json | "writing" | null {
  const file = join(inbox, name);
  let raw: string;
  try {
    raw = readFileSync(file, "utf8");
  } catch (e) {
    console.error(`inbox/${name}: ${e instanceof Error ? e.message : String(e)}; passed over (give an item's file mode 0644)`);
    return null;
  }
  try {
    const doc: unknown = JSON.parse(raw);
    if (doc !== null && typeof doc === "object" && !Array.isArray(doc)) return doc as Json;
  } catch {
    if (Date.now() - statSync(file).mtimeMs < WRITING_MS) return "writing";
  }
  console.error(`inbox/${name}: not a JSON object; passed over`);
  return null;
}

// branchSafe: the thread as a run's branch carries it (agent/THREAD_SHORT-SLUG): lowercase letters, digits and dashes.
function branchSafe(thread: string): string {
  return thread.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40).replace(/-+$/, "") || "inbox";
}

// item: the signal file `name` holds (doc, read), or null when it lacks a thread, a person or a body (logged).
function item(name: string, doc: Json): Signal | null {
  const { thread, person, body } = doc;
  if (typeof thread !== "string" || thread === "" || typeof person !== "string" || person === "" || typeof body !== "string") {
    console.error(`inbox/${name}: a signal needs thread, person and body; passed over`);
    return null;
  }
  return {
    id: typeof doc.id === "string" && doc.id !== "" ? doc.id : name.slice(0, -".json".length),
    source: login,
    thread,
    thread_short: branchSafe(thread),
    kind: typeof doc.kind === "string" && KINDS.includes(doc.kind) ? (doc.kind as SignalKind) : "command",
    text: body,
    person: { id: person, name: person },
    reply_to: thread,
    ...(typeof doc.repo === "string" && doc.repo !== "" ? { repo: doc.repo } : {}),
    at: statSync(join(inbox, name)).mtime.toISOString(),
  };
}

// items: the items after the cursor `after` (a file's name; "" or none: from the first), and those before it the core
// names in `retry` (it could not settle them). limit=0 only acknowledges: the cursor answered goes back before the
// first item to give again, so the next poll gives it (and the core drops the ids after it it settled).
function items(q: URLSearchParams): ItemsPage {
  const after = q.get("after") ?? "";
  const retry = q.getAll("retry");
  const all = names();
  const again = retry.length === 0 ? [] : all.filter((n) => {
    if (n > after) return false;
    const doc = read(n);
    return doc !== null && doc !== "writing" && retry.includes(String(item(n, doc)?.id));
  });
  if (q.get("limit") === "0") {
    const first = again[0];
    return { items: [], cursor: first === undefined ? after : (all.filter((n) => n < first).at(-1) ?? "") };
  }
  const out: Signal[] = [];
  let cursor = after;
  for (const n of [...again, ...all.filter((n) => n > after)]) {
    if (out.length >= PAGE) break;
    const doc = read(n);
    if (doc === "writing") break;
    const it = doc === null ? null : item(n, doc);
    if (it) out.push(it);
    if (n > cursor) cursor = n;
  }
  return { items: out, cursor };
}

// thread: the items on it, in order.
function onThread(thread: string): Signal[] {
  const out: Signal[] = [];
  for (const n of names()) {
    const doc = read(n);
    const it = doc === null || doc === "writing" ? null : item(n, doc);
    if (it?.thread === thread) out.push(it);
  }
  return out;
}

function context(q: URLSearchParams): ThreadContext {
  const thread = q.get("thread") ?? "";
  const [first, ...later] = onThread(thread);
  if (!first) throw new Refused(`no item of the inbox is on the thread ${JSON.stringify(thread)}`, 404);
  const text = first.text;
  return {
    title: (text.split("\n")[0] ?? "").slice(0, 80) || thread,
    body: text,
    url: "",
    author: first.person.name,
    labels: [],
    comments: q.get("comments") === "false" ? [] : later.map((it) => ({ author: it.person.name, at: it.at, body: it.text })),
    open: true,
    thread,
    thread_short: first.thread_short,
  };
}

// outbox: the lines written so far (one that does not read is left out).
function outboxLines(): Json[] {
  if (!existsSync(outbox)) return [];
  return readFileSync(outbox, "utf8").split("\n").flatMap((line) => {
    try {
      return line ? [JSON.parse(line) as Json] : [];
    } catch {
      return [];
    }
  });
}

function append(line: Json): void {
  appendFileSync(outbox, `${JSON.stringify({ at: new Date().toISOString(), ...line })}\n`);
}

function text(body: Json, field: string): string {
  const v = body[field];
  if (typeof v !== "string" || v === "") throw new Refused(`${field} must be a string, not empty`);
  return v;
}

function reply(body: Json): Posted {
  const thread = text(body, "thread");
  const said = text(body, "text");
  const to = typeof body.reply_to === "string" ? body.reply_to : thread;
  const lines = outboxLines();
  // `once`: a reply already on reply_to that holds it answers instead
  const once = typeof body.once === "string" && body.once !== "" ? body.once : null;
  const earlier = once === null ? undefined : lines.find((l) => l.kind === "reply" && l.reply_to === to && String(l.text).includes(once));
  if (earlier) return { id: String(earlier.id) };
  // `mention`: the person the reply names first (a folder has no mention syntax: kept beside the text)
  const mention = typeof body.mention === "string" && body.mention !== "" ? { mention: body.mention } : {};
  const run = typeof body.run_id === "string" ? { run_id: body.run_id } : {};
  const id = String(lines.length + 1);
  append({ kind: "reply", id, thread, reply_to: to, text: said, ...mention, ...run });
  return { id };
}

function status(body: Json): { ok: true } {
  const thread = text(body, "thread");
  const state = text(body, "state");
  if (!STATES.includes(state)) throw new Refused(`state ${JSON.stringify(state)} is not one of ${STATES.join(", ")}`);
  const extra: Json = {};
  for (const k of ["run_id", "from", "undo"]) if (body[k] !== undefined) extra[k] = body[k];
  append({ kind: "status", thread, state, ...extra });
  return { ok: true };
}

// shown: the threads of repo whose last status in the outbox is state.
function shown(q: URLSearchParams): { threads: string[] } {
  const repo = q.get("repo") ?? "";
  const state = q.get("state") ?? "";
  const last = new Map<string, unknown>();
  for (const l of outboxLines()) if (l.kind === "status") last.set(String(l.thread), l.state);
  const ofRepo = new Set<string>();
  for (const n of names()) {
    const doc = read(n);
    if (doc !== null && doc !== "writing" && doc.repo === repo && typeof doc.thread === "string") ofRepo.add(doc.thread);
  }
  return { threads: [...last].filter(([t, s]) => s === state && ofRepo.has(t)).map(([t]) => t) };
}

// Each operation of TriggerSource (types.ts), answering its type: the query's fields, a POST's body. An optional one
// (reopen) may be left out: its route answers 404, as a source without it does
type Ops = keyof typeof TRIGGER_SOURCE_OPERATIONS;
type Handler<K extends Ops> = (q: URLSearchParams, body: Json) => Awaited<ReturnType<NonNullable<TriggerSource[K]>>>;
type Handlers = { [K in Ops as undefined extends TriggerSource[K] ? never : K]: Handler<K> } & {
  [K in Ops as undefined extends TriggerSource[K] ? K : never]?: Handler<K>;
};
const handlers: Handlers = {
  health: () => ({ status: "ok", login }),
  items: (q) => items(q),
  ack: () => ({ ok: true }), // the inbox shows nothing when an item is taken: its reply says
  context: (q) => context(q),
  reply: (_, body) => reply(body),
  status: (_, body) => status(body),
  prepare: () => ({ ok: true }),
  shown: (q) => shown(q),
  open: () => ({ closed: [] }), // a thread here never closes
};
// "METHOD /path" -> its handler, each on the contract's route (TRIGGER_SOURCE_OPERATIONS)
const routes = new Map<string, (q: URLSearchParams, body: Json) => unknown>(
  Object.entries(handlers).map(([name, handle]) => [TRIGGER_SOURCE_OPERATIONS[name as Ops].route.join(" "), handle]),
);

mkdirSync(inbox, { recursive: true }); // where root drops the items, from the start
const server = createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://abox");
  try {
    const route = routes.get(`${req.method} ${url.pathname}`);
    if (!route) throw new Refused(`no route ${req.method} ${url.pathname}`, 404);
    // a JSON object of at most 1 MiB (serve.ts' bound)
    const body = await readJson(req);
    if (body === null) throw new Refused("the body is not a JSON object");
    send(res, 200, route(url.searchParams, body));
  } catch (e) {
    // trigger@1's errors: refused (this request will not work again), else transient (ask again)
    const refused = e instanceof Refused || e instanceof SyntaxError;
    const answer: HostErrorBody = { error: e instanceof Error ? e.message : String(e), kind: refused ? "refused" : "transient" };
    send(res, e instanceof Refused ? e.status : refused ? 422 : 503, answer);
  }
});
const listening = await listen(server, "__SLUG__", socket);
console.log(`listening ${listening.at}`);
process.on("SIGTERM", () => {
  server.closeAllConnections();
  server.close(() => {
    listening.release();
    process.exit(0);
  });
});
