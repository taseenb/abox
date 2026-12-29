// trigger@1's fake trigger source for consumers' fast tests, in memory, never GitHub, no dependencies:
// `node fake.ts SOCKET` (serves FIXTURE on a Unix socket, prints "listening SOCKET", stops on SIGTERM/SIGINT) or
// `import { fakeEvents }` in-process. It checks no field: an unknown thread is made on first use (empty, open), an ack
// of an unknown id is a no-op, as the contract's are.
import { readFileSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";

import { isMain, readJson, send } from "../lib/serve.ts";

type Json = Record<string, unknown>;

export type FakeKind = "command" | "message" | "opened";

/** A signal (types.ts `Signal`). */
export interface FakeItem {
  id: string;
  source: string;
  thread: string;
  thread_short: string;
  kind: FakeKind;
  text: string;
  person: { id: string; name: string; account?: string };
  reply_to: string;
  repo?: string;
  project?: string;
  channel?: string;
  at: string;
  location?: { path: string; line?: number };
  ref?: string;
  closed?: true;
}

export interface FakeThread {
  title: string;
  body: string;
  url: string;
  author: string;
  labels: string[];
  comments: Array<{ author: string; at: string; body: string }>;
  open: boolean;
  number?: number;
  change?: string;
  foreign?: boolean;
  fork?: boolean;
  head?: string;
  thread?: string;
  thread_short?: string;
  shown?: FakeStatus;
}

export type FakeStatus = "idle" | "queued" | "working" | "waiting" | "paused" | "review" | "blocked" | "cancelled" | "done";

/** The texts its channel shows the five marks as (`health`'s `marks`). */
export interface FakeMarks {
  working: string;
  waiting: string;
  paused: string;
  review: string;
  blocked: string;
}

/** Every operation's route, and the method that serves it (runner/src/contracts.ts `TRIGGER_SOURCE_OPERATIONS`). */
export const ROUTES: Record<string, string> = {
  "GET /health": "health",
  "GET /items": "items",
  "POST /items/ack": "ack",
  "GET /threads/context": "context",
  "POST /threads/replies": "reply",
  "POST /threads/status": "status",
  "POST /threads/prepare": "prepare",
  "GET /threads/shown": "shown",
  "GET /threads/open": "open",
  "POST /threads/reopen": "reopen",
};

/** The longest `items` waits for a new item, and the most it answers at once. */
export const MAX_WAIT_S = 25;
export const PAGE = 100;

export interface FakeEventsSeed {
  /** The source's name (its items' `source`): "fake" unless given. */
  name?: string;
  /** `health`'s `login`: "fake" unless given. */
  login?: string;
  /** `health`'s `marks`: none unless given (a source that shows no marks). */
  marks?: FakeMarks;
  /** `health`'s `words`: none unless given (the neutral "thread"). */
  words?: { thread: string; threads: string };
  /**
   * `health`'s `push` (a chat-style source): the core keeps one `items` open, which answers as soon as a signal
   * is queued (`push`). Its signals may name no repository, only their `channel` (the config's `bindings` link it).
   */
  push?: boolean;
  items?: FakeItem[];
  threads?: Record<string, FakeThread>;
  /** False: the source has no `reopen` (an optional operation; a chat's has none), so its route answers 404. */
  reopen?: boolean;
}

/**
 * The fake source. `items` numbers its items from 1 (cursor "0" before any); `retry` ids are held again after the
 * others; `repos` and `prefix` are only journaled. `push` adds an item and wakes a waiting `items`; `calls`, `replies`,
 * `statuses` and `acks` record what it was asked.
 */
export function fakeEvents(seed: FakeEventsSeed = {}) {
  const held: Array<{ n: number; item: FakeItem }> = [];
  const threads = new Map<string, FakeThread>(Object.entries(seed.threads ?? {}));
  const waiting = new Set<() => void>();
  const calls: Array<{ op: string; arg: Json }> = [];
  const replies: Array<{ id: string; thread: string; text: string; reply_to: string; run_id?: string }> = [];
  const statuses: Array<{ thread: string; state: string; run_id?: string; from?: string; undo?: true }> = [];
  const acks: string[] = [];
  let acknowledged = 0;

  const push = (item: FakeItem): void => {
    held.push({ n: held.length + 1, item: structuredClone(item) });
    for (const wake of waiting) wake();
  };
  for (const item of seed.items ?? []) push(item);

  const thread = (id: string): FakeThread => {
    let t = threads.get(id);
    if (!t) {
      t = { title: "", body: "", url: "", author: "", labels: [], comments: [], open: true };
      threads.set(id, t);
    }
    return t;
  };
  const note = (op: string, arg: object | undefined): void => void calls.push({ op, arg: { ...(arg ?? {}) } });
  const text = (v: unknown): string => (typeof v === "string" ? v : "");
  const optional = (v: unknown): { run_id?: string } => (typeof v === "string" ? { run_id: v } : {});

  const page = (after: number) => {
    const items = held.filter((h) => h.n > after).slice(0, PAGE);
    const last = items.at(-1)?.n ?? after;
    return { items: items.map((h) => structuredClone(h.item)), cursor: String(last) };
  };

  return {
    name: seed.name ?? "fake",
    async health(): Promise<{ status: "ok"; login: string; push?: true; marks?: FakeMarks; words?: { thread: string; threads: string } }> {
      note("health", undefined);
      return {
        status: "ok",
        login: seed.login ?? "fake",
        ...(seed.push === true ? { push: true as const } : {}),
        ...(seed.marks ? { marks: { ...seed.marks } } : {}),
        ...(seed.words ? { words: { ...seed.words } } : {}),
      };
    },
    async items(
      query: { after?: string; retry?: string[] | string; wait?: number; limit?: number | string; repos?: string[] | string; prefix?: string } = {},
    ): Promise<{ items: FakeItem[]; cursor: string }> {
      note("items", query);
      const asked = Number(query.after);
      const retry = new Set(typeof query.retry === "string" ? [query.retry] : (query.retry ?? []));
      if (query.after !== undefined && Number.isSafeInteger(asked) && asked > acknowledged) {
        for (const h of held.filter((entry) => entry.n > acknowledged && entry.n <= asked && retry.has(entry.item.id))) {
          push(h.item);
        }
        acknowledged = asked;
      }
      if (Number(query.limit) === 0 && query.limit !== undefined && query.limit !== "") {
        return { items: [], cursor: String(acknowledged) };
      }
      const after = query.after !== undefined && Number.isSafeInteger(asked) && asked >= 0 ? asked : acknowledged;
      const wait = Math.min(Math.max(Number(query.wait ?? 0) || 0, 0), MAX_WAIT_S);
      if (wait > 0 && !held.some((h) => h.n > after)) {
        await new Promise<void>((resolve) => {
          const done = (): void => {
            clearTimeout(timer);
            waiting.delete(done);
            resolve();
          };
          const timer = setTimeout(done, wait * 1000);
          waiting.add(done);
        });
      }
      return page(after);
    },
    async ack(body: { id: string }): Promise<{ ok: true }> {
      note("ack", body);
      acks.push(text(body?.id));
      return { ok: true };
    },
    async context(query: { thread: string; comments?: boolean | string }): Promise<FakeThread> {
      note("context", query);
      const found = structuredClone(thread(text(query?.thread)));
      return query?.comments === false || query?.comments === "false" ? { ...found, comments: [] } : found;
    },
    async reply(body: { thread: string; text: string; reply_to?: string; run_id?: string; once?: string; mention?: string }): Promise<{ id: string; url: string }> {
      note("reply", body);
      const where = (r: { thread: string; reply_to: string }) => `${encodeURIComponent(r.thread)}/${r.reply_to}`;
      // a mention is written `@id ` at the start of the text
      const mention = typeof body?.mention === "string" && body.mention !== "" ? `@${body.mention} ` : "";
      const written = mention + text(body?.text);
      const once = typeof body?.once === "string" ? body.once : undefined;
      const earlier = once === undefined ? undefined : replies.find(
        (r) => r.thread === text(body?.thread) && r.reply_to === text(body?.reply_to) && r.text.includes(once),
      );
      if (earlier) return { id: earlier.id, url: `fake://events/${where(earlier)}/${earlier.id}` };
      const id = `reply-${replies.length + 1}`;
      // a reply on the thread itself (no reply_to) is kept with reply_to ""
      const posted = { id, thread: text(body?.thread), text: written, reply_to: text(body?.reply_to), ...optional(body?.run_id) };
      replies.push(posted);
      return { id, url: `fake://events/${where(posted)}/${id}` };
    },
    async status(body: { thread: string; state: FakeStatus; run_id?: string; from?: FakeStatus; undo?: boolean | string }): Promise<{ ok: true }> {
      note("status", body);
      statuses.push({
        thread: text(body?.thread),
        state: text(body?.state),
        ...optional(body?.run_id),
        ...(typeof body?.from === "string" ? { from: body.from } : {}),
        ...(body?.undo === true || body?.undo === "true" ? { undo: true as const } : {}),
      });
      return { ok: true };
    },
    async prepare(body: { repo: string }): Promise<{ ok: true }> {
      note("prepare", body);
      return { ok: true };
    },
    async shown(query: { repo: string; state: FakeStatus }): Promise<{ threads: string[] }> {
      note("shown", query);
      const prefix = `${text(query?.repo)}#`;
      return {
        threads: [...threads].filter(([id, t]) => id.startsWith(prefix) && t.open && t.shown === query?.state).map(([id]) => id),
      };
    },
    async open(query: { threads: string[] | string }): Promise<{ closed: string[] }> {
      note("open", query);
      const asked = typeof query?.threads === "string" ? [query.threads] : Array.isArray(query?.threads) ? query.threads : [];
      return { closed: [...new Set(asked.map(text))].filter((id) => threads.get(id)?.open === false) };
    },
    // the optional `reopen`: a thread asked is open again (one it does not hold is made, open)
    ...(seed.reopen === false ? {} : {
      async reopen(body: { thread: string }): Promise<{ ok: true }> {
        note("reopen", body);
        thread(text(body?.thread)).open = true;
        return { ok: true as const };
      },
    }),
    push,
    threads,
    calls,
    replies,
    statuses,
    acks,
  };
}

export const FIXTURE: Required<FakeEventsSeed> = {
  name: "fake",
  login: "fake",
  marks: { working: "fake:working", waiting: "fake:waiting", paused: "fake:paused", review: "fake:review", blocked: "fake:blocked" },
  words: { thread: "ticket", threads: "tickets" },
  push: false,
  reopen: true,
  items: [
    {
      id: "item-1",
      source: "fake",
      thread: "acme/web#1",
      thread_short: "issue-1",
      kind: "command",
      text: "the README names the old install command",
      person: { id: "alice", name: "alice", account: "1001" },
      reply_to: "acme/web#1",
      repo: "acme/web",
      at: "2026-11-22T09:00:00.000Z",
      ref: "1",
    },
  ],
  threads: {
    "acme/web#1": {
      title: "The README is out of date",
      body: "It still says `npm i -g web`.",
      url: "https://example.invalid/acme/web/issues/1",
      author: "alice",
      labels: [],
      comments: [],
      open: true,
      number: 1,
    },
  },
};

/** A query as an argument: a name given more than once (`retry`, `repos`, `threads`) is a list. */
function queryOf(params: URLSearchParams): Json {
  const arg: Json = {};
  for (const [name, value] of params) {
    const had = arg[name];
    arg[name] = had === undefined ? value : [...(Array.isArray(had) ? had : [had]), value];
  }
  return arg;
}

function serve(socket: string): void {
  const contract = JSON.parse(readFileSync(join(import.meta.dirname, "contract.json"), "utf8")) as {
    operations: Record<string, Array<[string, string]>>;
  };
  const drift = Object.values(contract.operations).flat().map(([m, p]) => `${m} ${p}`).filter((r) => !(r in ROUTES));
  if (drift.length > 0) {
    process.stderr.write(`fake.ts serves no ${drift.join(", ")} of contract.json\n`);
    process.exit(1);
  }
  const source = fakeEvents(FIXTURE) as unknown as Record<string, (arg?: Json) => Promise<unknown>>;
  rmSync(socket, { force: true });
  const server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://events");
      const method = ROUTES[`${req.method} ${url.pathname}`];
      let status = 404;
      let answer: unknown = { error: `${req.method} ${url.pathname} is not an operation of trigger@1` };
      if (method) {
        const arg: Json | null = req.method === "GET" ? queryOf(url.searchParams) : await readJson(req);
        if (arg === null) [status, answer] = [422, { error: "the body is not a JSON object", kind: "refused" }];
        else [status, answer] = [200, await source[method]?.(arg)];
      }
      send(res, status, answer);
      process.stderr.write(`${req.method} ${req.url} ${status}\n`);
    })().catch((e: unknown) => send(res, 500, { error: String(e), kind: "transient" }));
  });
  server.listen(socket, () => process.stdout.write(`listening ${socket}\n`));
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      server.closeAllConnections();
      server.close(() => process.exit(0));
    });
  }
}

/** Run as `node fake.ts SOCKET` (through a link too); imported, it only exports. */
if (isMain(import.meta.url)) {
  const socket = process.argv[2];
  if (!socket || process.argv.length > 3) {
    process.stderr.write("usage: node fake.ts SOCKET\n");
    process.exit(2);
  }
  serve(socket);
}
