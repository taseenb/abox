// memory@1's fake provider for consumers' fast tests, never Hindsight, no dependencies: `node fake.ts PORT` (0: a free
// port) serves 127.0.0.1 and prints "listening http://127.0.0.1:PORT". recall, retain, reflect and banks keep state in
// memory (banks made on first use, recall matches words); every other route answers an empty 200.
import { readFileSync } from "node:fs";
import { type IncomingMessage, type ServerResponse, createServer } from "node:http";
import { join } from "node:path";

import { readJson, send } from "../lib/serve.ts";

type Route = [string, string];
type Json = Record<string, unknown>;

type Memory = { id: string; text: string; context: string; document_id: string; tags: string[]; type: string };
type Doc = { id: string; tags: string[]; text: string; created_at: string };
type Operation = { id: string; status: string; task_type: string; created_at: string };
type KbNode = { id: string; type: "page" | "folder"; name: string; body?: string; parent_id?: string | null; [k: string]: unknown };
type Bank = {
  overrides: Json;
  memories: Memory[];
  documents: Map<string, Doc>;
  operations: Map<string, Operation>;
  nodes: Map<string, KbNode>;
};

const contract = JSON.parse(readFileSync(join(import.meta.dirname, "contract.json"), "utf8")) as {
  operations: Record<string, Route[]>;
};
// The routes, each with its operation, a literal route before a * one of the same length (memories/list before
// memories/*) as a provider routes them.
const routes = Object.entries(contract.operations)
  .flatMap(([op, list]) => list.map(([method, path]) => ({ op, method, segs: path.split("/").slice(1) })))
  .sort((a, b) => wildcards(a.segs) - wildcards(b.segs));

function wildcards(segs: string[]): number {
  return segs.filter((s) => s === "*" || s === "**").length;
}

// match: the route a request takes and its parameters (each * and ** decoded), or null.
function match(method: string, path: string): { op: string; route: string; params: string[] } | null {
  const segs = path === "/" ? [] : path.split("/").slice(1);
  for (const r of routes) {
    if (r.method !== method) continue;
    const rest = r.segs.at(-1) === "**";
    const n = rest ? r.segs.length - 1 : r.segs.length;
    if (rest ? segs.length <= n : segs.length !== n) continue;
    const params: string[] = [];
    let ok = true;
    for (let i = 0; i < n && ok; i++) {
      if (r.segs[i] === "*") params.push(decodeURIComponent(segs[i] ?? ""));
      else ok = r.segs[i] === segs[i];
    }
    if (!ok) continue;
    if (rest) params.push(segs.slice(n).map(decodeURIComponent).join("/"));
    return { op: r.op, route: `${method} /${r.segs.join("/")}`, params };
  }
  return null;
}

const banks = new Map<string, Bank>();
let serial = 0;
const newId = (kind: string) => `${kind}-${++serial}`;
const now = () => new Date().toISOString();

function bank(id: string): Bank {
  let b = banks.get(id);
  if (!b) {
    b = { overrides: {}, memories: [], documents: new Map(), operations: new Map(), nodes: new Map() };
    banks.set(id, b);
  }
  return b;
}

function words(s: unknown): string[] {
  return String(s ?? "").toLowerCase().split(/\W+/).filter((w) => w.length > 2);
}

function recall(b: Bank, query: unknown): Memory[] {
  const q = new Set(words(query));
  return b.memories.filter((m) => words(m.text).some((w) => q.has(w)));
}

// The handlers with state, by route; [status, body], or a body for 200.
type Handler = (p: string[], body: Json, query: URLSearchParams) => Json | [number, Json];
const handlers: Record<string, Handler> = {
  "GET /health": () => ({ status: "healthy", database: "connected" }),
  "GET /version": () => ({ api_version: "1.1.0", fake: true }),
  "GET /v1/version": () => ({ api_version: "1.1.0", fake: true }),
  "POST /v1/default/banks/*/memories/recall": ([id], body) => ({
    results: recall(bank(id ?? ""), body.query).map((m) => ({ id: m.id, text: m.text, type: m.type, tags: m.tags })),
  }),
  "GET /v1/default/banks/*/documents": ([id], _body, query) => {
    const tag = query.get("tags");
    const q = query.get("q");
    const limit = Number(query.get("limit") ?? 100);
    const offset = Number(query.get("offset") ?? 0);
    const all = [...bank(id ?? "").documents.values()].filter(
      (d) => (tag === null || d.tags.includes(tag)) && (q === null || d.id.includes(q)),
    );
    return { items: all.slice(offset, offset + limit).map(({ text: _text, ...d }) => d), total: all.length, limit, offset };
  },
  "GET /v1/default/banks/*/knowledge-base/tree": ([id]) => tree(id ?? ""),
  "GET /v1/default/banks/*/knowledge-base/pages/*": ([id, page]) => page_(id ?? "", page ?? ""),
  "GET /v1/default/banks/*/knowledge-base/search": ([id], _body, query) => search(id ?? "", query),
  // Hindsight 1.2's names of the pages' routes (the plugin asks them first, the knowledge-base ones after a 404)
  "GET /v1/default/banks/*/pages/tree": ([id]) => tree(id ?? ""),
  "GET /v1/default/banks/*/pages/search": ([id], _body, query) => search(id ?? "", query),
  "GET /v1/default/banks/*/pages/*": ([id, page]) => page_(id ?? "", page ?? ""),
  "POST /v1/default/banks/*/memories": ([id], body) => {
    const b = bank(id ?? "");
    const items = Array.isArray(body.items) ? (body.items as Json[]) : [];
    for (const item of items) {
      const doc = typeof item.document_id === "string" && item.document_id ? item.document_id : newId("document");
      const tags = Array.isArray(item.tags) ? item.tags.map(String) : [];
      b.memories.push({ id: newId("memory"), text: String(item.content ?? ""), context: String(item.context ?? ""),
        document_id: doc, tags, type: "world" });
      b.documents.set(doc, { id: doc, tags, text: String(item.content ?? ""), created_at: now() });
    }
    const op: Operation = { id: newId("operation"), status: "completed", task_type: "retain", created_at: now() };
    b.operations.set(op.id, op);
    return { success: true, bank_id: id, items_count: items.length, async: body.async === true, operation_id: op.id };
  },
  "GET /v1/default/banks/*/operations": ([id]) => ({ bank_id: id, operations: [...bank(id ?? "").operations.values()] }),
  "GET /v1/default/banks/*/operations/*": ([id, op]) =>
    bank(id ?? "").operations.get(op ?? "") ?? [404, { detail: `operation ${op} not found` }],
  "POST /v1/default/banks/*/reflect": ([id], body) => {
    const found = recall(bank(id ?? ""), body.query);
    return { text: found.length ? found.map((m) => m.text).join("\n") : "Nothing is remembered about that yet.",
      based_on: found.map((m) => m.id) };
  },
  "GET /v1/default/banks/*/config": ([id]) => {
    const b = bank(id ?? "");
    return { bank_id: id, config: { store_document_text: true, ...b.overrides }, overrides: b.overrides };
  },
  "POST /v1/default/banks/*/import": ([id], body) => {
    const b = bank(id ?? "");
    if (body.bank && typeof body.bank === "object") Object.assign(b.overrides, body.bank);
    return { success: true, bank_id: id };
  },
  "POST /v1/default/banks/*/knowledge-base/folders": ([id], body) => node(id ?? "", "folder", body),
  "POST /v1/default/banks/*/knowledge-base/pages": ([id], body) => node(id ?? "", "page", body),
  "PATCH /v1/default/banks/*/knowledge-base/nodes/*": ([id, key], body) => patch(id ?? "", key ?? "", body),
  "POST /v1/default/banks/*/pages/folders": ([id], body) => node(id ?? "", "folder", body),
  "POST /v1/default/banks/*/pages": ([id], body) => node(id ?? "", "page", body),
  "PATCH /v1/default/banks/*/pages/nodes/*": ([id, key], body) => patch(id ?? "", key ?? "", body),
};

function tree(id: string): Json {
  return { bank_id: id, nodes: [...bank(id).nodes.values()] };
}

function page_(id: string, page: string): Json | [number, Json] {
  const n = bank(id).nodes.get(page);
  return n?.type === "page" ? n : [404, { detail: `knowledge page ${page} not found` }];
}

function search(id: string, query: URLSearchParams): Json {
  const q = new Set(words(query.get("q")));
  const hits = [...bank(id).nodes.values()].filter(
    (n) => n.type === "page" && words(`${n.name} ${n.body ?? ""}`).some((w) => q.has(w)),
  );
  return { results: hits.map((n) => ({ id: n.id, name: n.name, snippet: String(n.body ?? "").slice(0, 200) })) };
}

function patch(id: string, key: string, body: Json): Json | [number, Json] {
  const n = bank(id).nodes.get(key);
  if (!n) return [404, { detail: `node ${key} not found` }];
  Object.assign(n, body, { id: n.id, type: n.type });
  return n;
}

function node(id: string, type: "page" | "folder", body: Json): Json | [number, Json] {
  const b = bank(id);
  const name = String(body.name ?? "");
  if ([...b.nodes.values()].some((n) => n.type === type && n.name === name)) {
    return [409, { detail: `a ${type} named ${name} exists` }];
  }
  const n: KbNode = { ...body, id: newId(type), type, name, parent_id: (body.parent_id as string | undefined) ?? null };
  b.nodes.set(n.id, n);
  return n;
}

async function serve(req: IncomingMessage, res: ServerResponse): Promise<void> {
  const url = new URL(req.url ?? "/", "http://memory");
  const m = match(req.method ?? "", url.pathname);
  let status = 404;
  let answer: Json = { detail: "Not Found" };
  if (m) {
    const body = await readJson(req);
    if (body === null) {
      [status, answer] = [422, { detail: "the body is not a JSON object" }];
    } else {
      const h = handlers[m.route];
      const out = h ? h(m.params, body, url.searchParams) : req.method === "GET" ? { items: [], total: 0 } : { success: true };
      [status, answer] = Array.isArray(out) ? out : [200, out];
    }
  }
  send(res, status, answer);
  process.stderr.write(`${req.method} ${req.url} ${status}\n`);
}

const port = process.argv[2] ?? "";
if (!/^[0-9]{1,5}$/.test(port) || Number(port) > 65535 || process.argv.length > 3) {
  process.stderr.write("usage: node fake.ts PORT (0: a free port)\n");
  process.exit(2);
}
const server = createServer((req, res) => {
  serve(req, res).catch((e: unknown) => send(res, 500, { detail: String(e) }));
});
server.listen(Number(port), "127.0.0.1", () => {
  const at = server.address();
  process.stdout.write(`listening http://127.0.0.1:${typeof at === "object" && at ? at.port : port}\n`);
});
for (const signal of ["SIGTERM", "SIGINT"] as const) {
  process.on(signal, () => {
    server.closeAllConnections();
    server.close(() => process.exit(0));
  });
}
