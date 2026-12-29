// agent-harness@1's fake harness for consumers' fast tests, in memory, never a model, no dependencies:
// `node fake.ts SOCKET` (serves FIXTURE on a Unix socket, prints "listening SOCKET", stops on SIGTERM/SIGINT) or
// `import { fakeAgentHarness }` in-process (`serveHarness` puts one, seeded, on a socket). A prompted session is busy for `busyPolls` reads, then idle with outcome
// `succeeded`; model `fake/unusable` fails `model_unusable`; a request without an id is about the first session held,
// so a bare request to each route answers 2xx. `ask` answers its canned text (a bare request too), checked as a harness
// checks it (ask.ts); model `fake/busy` is `unavailable`, as a harness answering another question is. `ask_stream`
// sends the same text a word at a time (or the seed's `deltas`), then its answer; a seed of `revision: 1` has none.
// `health.reminder` is "tool" (the seed's `health` sets "turn"); `create` keeps `handoff.point` and `handoff.rounds`,
// `handoff` keeps the core's ask, and `session` reports the seed's scripted `context`, `handoff` and `questions` (none:
// null). The seed's `asks` scripts `ask`'s answers (agentd's interpreter's tests): a list taken in order, or a function.
import { readFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import { join } from "node:path";
import { listen } from "../lib/listen.ts";
import { isMain, readJson, send } from "../lib/serve.ts";
import { askRequest, serveAskStream } from "./ask.ts";
import { type WorkHook, work } from "./work.ts";
import {
  type AgentHarness,
  type AskAnswer,
  type AskRequest,
  type AskStreamCall,
  type AskStreamEnd,
  type Catalog,
  type Handoff,
  type HandoffAsk,
  type ErrorInfo,
  type Question,
  type HarnessHealth,
  type Message,
  type MessageKind,
  type MessagePage,
  type ModelProblem,
  type Permission,
  type Role,
  type RunCost,
  type Session,
  type SessionCost,
  type Tokens,
  type ToolCall,
  HARNESS_ERROR_STATUS,
  HarnessError,
} from "./types.ts";

type Json = Record<string, unknown>;

/** The model `create`, `models` and `ask` refuse. */
export const UNUSABLE_MODEL = "fake/unusable";
/** The model `ask` answers `unavailable` for: the harness is answering another question. */
export const BUSY_MODEL = "fake/busy";
/** What `ask` answers (the seed's `answer` replaces it). */
export const FAKE_ANSWER = "Run `abox repos add OWNER/REPO` (the fake's canned answer).";
const PAGE = 50;

/** A seeded session: `context`, `handoff` and `questions` may be left out (null). */
export type SeedSession = Omit<Session, "context" | "handoff" | "questions"> & Partial<Pick<Session, "context" | "handoff" | "questions">>;

/** What the core set on a session: `create`'s `handoff.point` and `handoff.rounds`, the `handoff` op's `ask` and `last`. */
export interface HeldHandoff {
  point?: number;
  rounds?: number;
  ask?: HandoffAsk;
  last?: boolean;
}

/** The asks the `handoff` op accepts. */
export const HANDOFF_ASKS: readonly HandoffAsk[] = ["pause", "budget", "limit", "answers", "confirm"];

/**
 * `ask`'s scripted answers: a list, taken in order (an answer, or a HarnessError thrown), the canned answer once it is
 * empty; or a function of the checked request (it may throw a HarnessError).
 */
export type AskScript = Array<AskAnswer | HarnessError> | ((request: AskRequest) => AskAnswer);

export interface FakeHarnessSeed {
  sessions?: SeedSession[];
  messages?: Message[];
  permissions?: Permission[];
  costs?: SessionCost[];
  catalog?: Catalog;
  health?: Partial<HarnessHealth>;
  /** `ask`'s answer text (default FAKE_ANSWER). */
  answer?: string;
  /** `ask_stream`'s pieces, sent as given (default: the answer a word at a time). */
  deltas?: string[];
  /** 1: built for revision 1, no `ask_stream` (its route answers 404); default 2. */
  revision?: 1 | 2;
  /** Messages in a page of `messages` (default 50). */
  pageSize?: number;
  /** Reads of `session` a prompted session stays busy (default 2). */
  busyPolls?: number;
  now?: () => number;
  /** What a prompted session does in its folder, and its answer (work.ts); none: no work, the answer "done". */
  work?: WorkHook;
  /** The context `session` reports, read at each read (none: the held one, null at first). */
  context?: (session: Session, held: HeldHandoff) => Session["context"];
  /** The accepted handoff `session` reports, read at each read (none: the held one, null at first). */
  handoff?: (session: Session, held: HeldHandoff) => Handoff | null;
  /** The accepted questions `session` reports, read at each read, as given (none: the held ones, null at first). */
  questions?: (session: Session, held: HeldHandoff) => Question[] | null;
  /** `ask`'s and `ask_stream`'s scripted answers (none: the canned answer). */
  asks?: AskScript;
}

export interface FakeAgentHarness extends AgentHarness {
  heldSessions: Map<string, Session>;
  /** Every session's messages, oldest first: a test changes them in place between reads. */
  heldMessages: Message[];
  calls: Array<{ op: string; arg: Json }>;
  prompts: Array<{ id: string; text: string; first: boolean; wake?: boolean }>;
  /** Each session's point, rounds, ask and last, as the core set them. */
  handoffs: Map<string, HeldHandoff>;
}

const NO_TOKENS: Tokens = { input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 };

/** A message of `kind` with every optional field empty. */
export function blank(id: string, session: string, kind: MessageKind, created: number | null): Message {
  return { id, session, kind, role: kind === "assistant" ? "assistant" : "user", text: "", tools: [],
    time: { created, completed: null }, model: null, agent: null, finish: null, tokens: null, cost: null, error: null };
}

/** A completed tool call: `output` its text part. */
export function tool(id: string, name: string, input: unknown, output: string, at: number, child: string | null = null): ToolCall {
  return { id, name, status: "completed", title: name, input,
    output: [{ type: "text", text: output, name: null, uri: null, mime: null }], error: null, child,
    time: { created: at, ran: at, completed: at } };
}

/** A completed assistant message. */
export function assistant(id: string, session: string, text: string, at: number, tools: ToolCall[] = []): Message {
  return { ...blank(id, session, "assistant", at), text, tools, time: { created: at, completed: at }, model: "fake/model",
    agent: "lead", finish: "stop", tokens: { input: 100, output: 20, reasoning: 0, cache_read: 0, cache_write: 0 }, cost: 0.01 };
}

/** An idle message: the turn ended with `outcome`. */
export function idleMessage(id: string, session: string, at: number, outcome: string, error: ErrorInfo | null = null): Message {
  return { ...blank(id, session, "idle", at), outcome, error };
}

export function fakeAgentHarness(seed: FakeHarnessSeed = {}): FakeAgentHarness {
  const now = seed.now ?? Date.now;
  // `ask`'s answer, `ask_stream`'s too: a bare request (no question at all) answers, as every route's does
  const answered = (body: AskRequest | undefined | null): AskAnswer => {
    const answer = { text: seed.answer ?? FAKE_ANSWER, costUSD: 0.001, unpriced: false };
    if (body === undefined || body === null || !("question" in body)) return { ...answer, model: "fake/model" };
    const asked = askRequest(body);
    if (asked.model.split("#")[0] === UNUSABLE_MODEL) throw new HarnessError("model_unusable", `${asked.model} cannot be used (the fake refuses it)`);
    if (asked.model === BUSY_MODEL) throw new HarnessError("unavailable", "another question is being answered: ask again when it is done");
    const script = seed.asks;
    if (typeof script === "function") return script(asked);
    const next = script?.shift();
    if (next instanceof HarnessError) throw next;
    return next ?? { ...answer, model: asked.model };
  };
  const busyPolls = seed.busyPolls ?? 2;
  const pageSize = seed.pageSize ?? PAGE;
  const sessions = new Map<string, Session>((seed.sessions ?? []).map((given) => {
    const s = structuredClone(given);
    return [s.id, { ...s, context: s.context ?? null, handoff: s.handoff ?? null, questions: s.questions ?? null }];
  }));
  const handoffs = new Map<string, HeldHandoff>();
  const messages: Message[] = structuredClone(seed.messages ?? []);
  let permissions: Permission[] = structuredClone(seed.permissions ?? []);
  const costs: SessionCost[] = structuredClone(seed.costs ?? []);
  const pending = new Map<string, number>();
  const answers = new Map<string, string>();
  const calls: FakeAgentHarness["calls"] = [];
  const prompts: FakeAgentHarness["prompts"] = [];
  let made = 0;

  const note = (op: string, arg: object | undefined): void => void calls.push({ op, arg: { ...(arg ?? {}) } });
  const text = (v: unknown): string => (typeof v === "string" ? v : "");
  // no id given (a bare request, as the registry's Go test sends): the first session held
  const held = (id: unknown): Session => {
    const s = text(id) === "" ? sessions.values().next().value : sessions.get(text(id));
    if (!s) throw new HarnessError("not_found", `no session ${text(id)}`);
    return s;
  };
  const descendants = (id: string): Session[] =>
    [...sessions.values()].filter((s) => s.parent === id).flatMap((s) => [s, ...descendants(s.id)]);
  const problem = (role: string, ref: string): ModelProblem | null =>
    ref === UNUSABLE_MODEL ? { role, ref, detail: `${ref} cannot be used (the fake refuses it)` } : null;

  return {
    async health(): Promise<HarnessHealth> {
      note("health", undefined);
      return { status: "ok", harness: "fake", version: "1.0.0", instance: "fake-1", ready: true, problems: [], steer: "now", reminder: "tool", ...seed.health };
    },
    async catalog(): Promise<Catalog> {
      note("catalog", undefined);
      return structuredClone(seed.catalog ?? { providers: [], models: [], next: null });
    },
    async models(body: { roles: Record<string, string> }): Promise<{ problems: ModelProblem[] }> {
      note("models", body);
      const roles = body?.roles !== null && typeof body?.roles === "object" ? body.roles : {};
      return { problems: Object.entries(roles).map(([role, ref]) => problem(role, text(ref))).filter((p) => p !== null) };
    },
    async create(body: { role: Role; directory: string; title: string; parent?: string; model: string; handoff?: { point: number; rounds?: number } }): Promise<Session> {
      note("create", body);
      const bad = problem(text(body?.role), text(body?.model));
      if (bad) throw new HarnessError("model_unusable", bad.detail);
      const point = body?.handoff?.point;
      if (body?.handoff !== undefined && !(typeof point === "number" && Number.isFinite(point) && point > 0)) {
        throw new HarnessError("rejected", `handoff.point is ${JSON.stringify(point)}, want a number of tokens above 0`);
      }
      const rounds = body?.handoff?.rounds;
      if (rounds !== undefined && !(Number.isSafeInteger(rounds) && rounds >= 0)) {
        throw new HarnessError("rejected", `handoff.rounds is ${JSON.stringify(rounds)}, want a whole number, 0 or more`);
      }
      if (body?.parent !== undefined) held(body.parent);
      made += 1;
      const t = now();
      const role = (text(body?.role) || "lead") as Role;
      const s: Session = { id: `ses_fake_${made}`, parent: body?.parent === undefined ? null : text(body.parent), role,
        directory: text(body?.directory), title: text(body?.title) || null, state: "idle", turns: 0, error: null, agent: role,
        model: text(body?.model).split("#")[0] || null, variant: text(body?.model).split("#")[1] ?? null, cost: 0,
        tokens: { ...NO_TOKENS }, outcome: null, created: t, updated: t, busy: null, idle: null, context: null, handoff: null,
        questions: null };
      sessions.set(s.id, s);
      if (point !== undefined) handoffs.set(s.id, { point, ...(rounds !== undefined ? { rounds } : {}) });
      return structuredClone(s);
    },
    async session(query: { id: string }): Promise<Session> {
      note("session", query);
      const s = held(query?.id);
      const left = pending.get(s.id);
      if (left !== undefined && left > 0) pending.set(s.id, left - 1);
      else if (left === 0) {
        pending.delete(s.id);
        s.state = "idle";
        s.updated = now();
        s.idle = Math.max(s.updated, s.turns + 1);
        s.turns = s.idle;
        s.outcome = "succeeded";
        s.cost += 0.01;
        s.tokens.input += 100;
        s.tokens.output += 20;
        messages.push(assistant(`msg_fake_${messages.length + 1}`, s.id, answers.get(s.id) ?? "done", s.updated,
          [tool("call_fake", "bash", { command: "npm test" }, "ok", s.updated)]));
        messages.push(idleMessage(`msg_fake_${messages.length + 1}`, s.id, s.updated, "succeeded"));
      }
      const set = handoffs.get(s.id) ?? {};
      if (seed.context) s.context = seed.context(s, set);
      if (seed.handoff) s.handoff = seed.handoff(s, set);
      // as given, unchecked: a consumer's test can give the core questions no harness would accept (untrusted text)
      if (seed.questions) s.questions = seed.questions(s, set);
      return structuredClone(s);
    },
    async tree(query: { id: string }): Promise<{ sessions: Session[] }> {
      note("tree", query);
      const root = held(query?.id);
      return { sessions: structuredClone([root, ...descendants(root.id)]) };
    },
    async prompt(body: { id: string; text: string; first: boolean; wake?: boolean }): Promise<Record<string, never>> {
      note("prompt", body);
      const s = held(body?.id);
      prompts.push({ id: s.id, text: text(body?.text), first: body?.first === true, ...(body?.wake === true ? { wake: true } : {}) });
      messages.push(body?.wake === true
        ? { ...blank(`msg_fake_${messages.length + 1}`, s.id, "synthetic", now()), text: text(body?.text), source: "other" }
        : { ...blank(`msg_fake_${messages.length + 1}`, s.id, "user", now()), text: text(body?.text) });
      const said = work(seed.work, s, text(body?.text));
      if (said === undefined) answers.delete(s.id);
      else answers.set(s.id, said);
      s.state = "busy";
      s.updated = now();
      s.busy = s.updated;
      pending.set(s.id, busyPolls);
      return {};
    },
    async messages(query: { id: string; from?: string; context?: boolean }): Promise<MessagePage> {
      note("messages", query);
      const s = held(query?.id);
      const all = messages.filter((m) => m.session === s.id);
      if (query?.context === true || String(query?.context) === "true") return { messages: structuredClone(all), next: null };
      const from = Math.max(0, Number(query?.from ?? 0) || 0);
      const page = all.slice(from, from + pageSize);
      return { messages: structuredClone(page), next: from + pageSize < all.length ? String(from + pageSize) : null };
    },
    async interrupt(body: { id: string }): Promise<{ interrupted: boolean }> {
      note("interrupt", body);
      const s = held(body?.id);
      const was = s.state === "busy";
      pending.delete(s.id);
      s.state = "idle";
      if (was) {
        s.idle = Math.max(now(), s.turns + 1);
        s.turns = s.idle;
        s.outcome = "interrupted";
      }
      return { interrupted: was };
    },
    async permissions(body: { id: string; reject?: string }): Promise<{ permissions: Permission[] }> {
      note("permissions", body);
      const s = held(body?.id);
      if (typeof body?.reject === "string") permissions = permissions.filter((p) => p.session !== s.id);
      return { permissions: structuredClone(permissions.filter((p) => p.session === s.id)) };
    },
    async cost(query: { root: string }): Promise<RunCost> {
      note("cost", query);
      const root = held(query?.root);
      const ids = new Set([root.id, ...descendants(root.id).map((s) => s.id)]);
      const rows = costs.filter((c) => ids.has(c.id));
      // each session's last activity: its last update (the fake's messages come whole, no call runs on)
      const activity = Object.fromEntries([...sessions.values()].filter((s) => ids.has(s.id)).map((s) => [s.id, s.updated]));
      return { totalUSD: rows.reduce((sum, c) => sum + c.costUSD, 0), sessions: structuredClone(rows), unpriced: rows.some((c) => c.unpriced), activity };
    },
    async handoff(body: { id: string; ask?: HandoffAsk; last?: boolean }): Promise<Record<string, never>> {
      note("handoff", body);
      const s = held(body?.id);
      const ask = body?.ask;
      if (ask !== undefined && !HANDOFF_ASKS.includes(ask)) {
        throw new HarnessError("rejected", `ask is ${JSON.stringify(ask)}, want one of ${HANDOFF_ASKS.join(", ")}`);
      }
      const last = body?.last === true || String(body?.last) === "true";
      handoffs.set(s.id, { ...handoffs.get(s.id), ...(ask !== undefined ? { ask } : {}), ...(last ? { last } : {}) });
      return {};
    },
    async ask(body): Promise<AskAnswer> {
      note("ask", body);
      return answered(body);
    },
    ...(seed.revision === 1 ? {} : {
      async askStream(body: AskRequest, call: AskStreamCall): Promise<AskStreamEnd> {
        note("askStream", body);
        const { text, ...end } = answered(body);
        for (const piece of seed.deltas ?? text.split(/(?<=\s)/)) call.delta(piece);
        return end;
      },
    }),
    heldSessions: sessions,
    heldMessages: messages,
    calls,
    prompts,
    handoffs,
  };
}

const T0 = Date.parse("2026-11-30T10:00:00.000Z");

const REVIEW = JSON.stringify({ verdict: "approve", summary: "Looks right.", findings: [] });

/** What `node fake.ts SOCKET` serves: a message of each kind, and the lead's reviewer call with its JSON verdict. */
export const FIXTURE: FakeHarnessSeed = {
  sessions: [
    { id: "ses_fixture", parent: null, role: "lead", directory: "/home/agents/work/acme/web", title: "acme/web#1",
      state: "idle", turns: T0 + 60_000, error: null, agent: "lead", model: "fake/model", variant: null, cost: 0.02,
      tokens: { input: 1200, output: 300, reasoning: 0, cache_read: 800, cache_write: 0 }, outcome: "succeeded",
      created: T0, updated: T0 + 60_000, busy: T0, idle: T0 + 60_000, context: { tokens: 2000, window: 200_000 },
      handoff: { goal: "Fix the README: it says npm i -D.", done: ["Found the line."], next: ["Run the tests."] },
      questions: [{ topic: "Package manager", question: "Should the README say npm or pnpm?", recommended: "npm", options: ["pnpm"] }] },
    { id: "ses_fixture_builder", parent: "ses_fixture", role: "builder", directory: "/home/agents/work/acme/web",
      title: "builder", state: "idle", turns: T0 + 50_000, error: null, agent: "builder", model: "fake/model", variant: null,
      cost: 0.05, tokens: { input: 4000, output: 900, reasoning: 0, cache_read: 2000, cache_write: 0 }, outcome: "succeeded",
      created: T0 + 10_000, updated: T0 + 50_000, busy: T0 + 10_000, idle: T0 + 50_000 },
  ],
  messages: [
    { ...blank("msg_1", "ses_fixture", "user", T0), text: "Fix the README." },
    { ...blank("msg_2", "ses_fixture", "synthetic", T0), text: "<memory>fake memory block</memory>", source: "memory" },
    { ...blank("msg_3", "ses_fixture", "shell", T0 + 5_000), time: { created: T0 + 5_000, completed: T0 + 6_000 },
      status: "completed", command: "ls", output: "README.md\n" },
    assistant("msg_4", "ses_fixture", "Done: the README says npm i -D.", T0 + 60_000, [
      tool("call_1", "subagent", { agent: "builder", description: "builder 1" }, "Done.", T0 + 50_000, "ses_fixture_builder"),
      tool("call_2", "subagent", { agent: "reviewer", description: "reviewer 1" }, REVIEW, T0 + 55_000),
    ]),
    idleMessage("msg_5", "ses_fixture", T0 + 60_000, "succeeded"),
    { ...blank("msg_6", "ses_fixture", "other", T0 + 60_000) },
  ],
  permissions: [{ id: "per_1", session: "ses_fixture", action: "bash", resource: "rm -rf /" }],
  costs: [
    { id: "ses_fixture", agent: "lead", parent: null, model: "fake/model", costUSD: 0.02,
      tokens: { input: 1200, output: 300, cacheRead: 800, cacheWrite: 0 }, unpriced: false },
    { id: "ses_fixture_builder", agent: "builder", parent: "ses_fixture", model: "fake/model", costUSD: 0.05,
      tokens: { input: 4000, output: 900, cacheRead: 2000, cacheWrite: 0 }, unpriced: false },
  ],
  catalog: {
    providers: [{ id: "fake", name: "Fake", key: { env: ["FAKE_API_KEY"], sealed: false }, custom: false }],
    models: [{ provider: "fake", id: "model", name: "Fake Model", price: { input: 1, output: 4 }, variants: ["high"] }],
    next: null,
  },
};

/** Every operation's route, and the method that serves it. */
export const ROUTES: Record<string, keyof AgentHarness> = {
  "GET /health": "health",
  "GET /catalog": "catalog",
  "POST /models": "models",
  "POST /sessions": "create",
  "GET /session": "session",
  "GET /session/tree": "tree",
  "POST /session/prompt": "prompt",
  "GET /session/messages": "messages",
  "POST /session/interrupt": "interrupt",
  "POST /session/permissions": "permissions",
  "GET /cost": "cost",
  "POST /session/handoff": "handoff",
  "POST /ask": "ask",
  "POST /ask/stream": "askStream",
};

/** A served harness: where it listens, and its close. */
export interface ServedHarness {
  at: string;
  close(): Promise<void>;
}

/**
 * `harness` served as agent-harness@1 on the Unix socket `socket` (systemd's, when it hands one in: contracts/lib/listen.ts):
 * each route of ROUTES to its method, a HarnessError as its kind's status, any other failure `unavailable`. `journal`:
 * each request on stderr, as `node fake.ts SOCKET` does. For consumers' tests: a seeded fake on a socket.
 */
export async function serveHarness(socket: string, harness: AgentHarness, options: { journal?: boolean } = {}): Promise<ServedHarness> {
  const methods = harness as unknown as Record<string, (arg?: Json) => Promise<unknown>>;
  const server: Server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://agent-harness");
      const method = ROUTES[`${req.method} ${url.pathname}`];
      if (method === "askStream" && harness.askStream !== undefined) {
        const arg = await readJson(req);
        if (arg === null) send(res, 422, { error: "the body is not a JSON object", kind: "rejected" });
        else {
          const closed = new AbortController();
          res.once("close", () => {
            if (!res.writableFinished) closed.abort();
          });
          await serveAskStream(res, (call) => harness.askStream!(arg as unknown as AskRequest, call), { signal: closed.signal });
        }
        if (options.journal) process.stderr.write(`${req.method} ${req.url} ${res.statusCode}\n`);
        return;
      }
      let status = 404;
      let answer: unknown = { error: `${req.method} ${url.pathname} is not an operation of agent-harness@1`, kind: "rejected" };
      if (method && method !== "askStream") {
        const arg: Json | null = req.method === "GET" ? Object.fromEntries(url.searchParams) : await readJson(req);
        if (arg === null) [status, answer] = [422, { error: "the body is not a JSON object", kind: "rejected" }];
        else {
          try {
            [status, answer] = [200, await methods[method]?.(arg)];
          } catch (e) {
            if (!(e instanceof HarnessError)) throw e;
            [status, answer] = [HARNESS_ERROR_STATUS[e.kind], { error: e.message, kind: e.kind, ...(e.hint !== undefined ? { hint: e.hint } : {}) }];
          }
        }
      }
      send(res, status, answer);
      if (options.journal) process.stderr.write(`${req.method} ${req.url} ${status}\n`);
    })().catch((e: unknown) => send(res, HARNESS_ERROR_STATUS.unavailable, { error: String(e), kind: "unavailable" }));
  });
  const listening = await listen(server, "agent-harness-1", socket);
  return {
    at: listening.at,
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => {
          listening.release();
          resolve();
        });
      }),
  };
}

async function serve(socket: string): Promise<void> {
  const contract = JSON.parse(readFileSync(join(import.meta.dirname, "contract.json"), "utf8")) as {
    operations: Record<string, Array<[string, string]>>;
  };
  const drift = Object.values(contract.operations).flat().map(([m, p]) => `${m} ${p}`).filter((r) => !(r in ROUTES));
  if (drift.length > 0) {
    process.stderr.write(`fake.ts serves no ${drift.join(", ")} of contract.json\n`);
    process.exit(1);
  }
  const served = await serveHarness(socket, fakeAgentHarness(FIXTURE), { journal: true });
  process.stdout.write(`listening ${socket}\n`);
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      void served.close().then(() => process.exit(0));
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
  void serve(socket);
}
