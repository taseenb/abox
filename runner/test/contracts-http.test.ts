// agentd's HTTP client of trigger@1 and repo-host@1 (src/contracts-http.ts) against each contract's fake served on a
// temporary socket: each contract's check.ts passes through it (check.ts -> a relay calling the client -> the fake); an
// error answer is its HostError (kind, retry_after, hint) and no error's text holds an answer's body; a socket nobody
// serves, one that never answers and one not bound are `transient`.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { type IncomingMessage, type ServerResponse, createServer } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { FIXTURE as EVENTS_FIXTURE, ROUTES as EVENTS_ROUTES, fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { FIXTURE as HOST_FIXTURE, ROUTES as HOST_ROUTES, fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { ANSWER_SHAPES, httpTriggerSource, httpHarness, httpRepoHost, misfit, providerOf, queryOf } from "../src/contracts-http.js";
import { AGENT_HARNESS_OPERATIONS, TRIGGER_SOURCE_OPERATIONS, HostError, isHarnessError, isHostError, REPO_HOST_OPERATIONS, type OperationRow } from "../src/contracts.js";
import { errorMessage } from "../src/util.js";

const CONTRACTS = join(import.meta.dirname, "..", "..", "contracts");
// the child's own environment: no tsx loader, nothing of the host's abox
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };
// a GitHub token's shape, built at run time: tests/secrets.test.sh refuses one written whole in a tracked file
const TOKEN = ["ghp", "0123456789abcdefghijklmnopqrstuvwxyz"].join("_");

type Json = Record<string, unknown>;
type Methods = Record<string, (arg?: Json) => Promise<unknown>>;

/** A short folder for sockets (macOS allows 104 bytes a socket path), removed after the test. */
function folder(t: TestContext): string {
  const dir = mkdtempSync("/tmp/abox-http-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

async function listen(t: TestContext, socket: string, handle: (req: IncomingMessage, res: ServerResponse) => void): Promise<void> {
  const server = createServer(handle);
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(socket, resolve);
  });
}

function send(res: ServerResponse, status: number, body: unknown): void {
  const data = typeof body === "string" ? body : JSON.stringify(body);
  res.writeHead(status, { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) });
  res.end(data);
}

async function bodyOf(req: IncomingMessage): Promise<Json> {
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  const text = Buffer.concat(chunks).toString("utf8");
  return text === "" ? {} : (JSON.parse(text) as Json);
}

/** A query as the fakes read it: a name given more than once is a list. */
function argOf(params: URLSearchParams): Json {
  const arg: Json = {};
  for (const [name, value] of params) {
    const had = arg[name];
    arg[name] = had === undefined ? value : [...(Array.isArray(had) ? had : [had]), value];
  }
  return arg;
}

/** Serves `methods` on `socket` by `routes` ("GET /health" → method), as the contracts' fake.ts do. */
function serveMethods(t: TestContext, socket: string, routes: Record<string, string>, methods: Methods): Promise<void> {
  return listen(t, socket, (req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://fake");
      const method = routes[`${req.method} ${url.pathname}`];
      if (!method) return send(res, 404, { error: "not an operation", kind: "refused" });
      const arg = req.method === "GET" ? argOf(url.searchParams) : await bodyOf(req);
      try {
        send(res, 200, await methods[method]?.(arg));
      } catch (error) {
        const e = error as HostError;
        const status = { auth: 401, rate: 429, transient: 503, refused: 403 }[isHostError(e) ? e.kind : "transient"];
        send(res, status, { error: e.message, ...(isHostError(e) ? { kind: e.kind } : {}) });
      }
    })();
  });
}

function routesOf(table: Readonly<Record<string, OperationRow>>): Record<string, string> {
  return Object.fromEntries(Object.entries(table).map(([method, row]) => [`${row.route[0]} ${row.route[1]}`, method]));
}

function check(contract: string, socket: string): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [join(CONTRACTS, contract, "check.ts"), socket], { env: ENV, timeout: 30_000 }, (e, out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
  });
}

test("each contract's check.ts passes through the client: check.ts, a relay calling the client, the contract's fake", async (t) => {
  const dir = folder(t);
  // trigger@1: the fake behind the client, the relay in front of it
  await serveMethods(t, join(dir, "ev.sock"), EVENTS_ROUTES, fakeEvents(EVENTS_FIXTURE) as unknown as Methods);
  const events = httpTriggerSource({ name: "fake", socket: join(dir, "ev.sock") });
  assert.equal(events.name, "fake");
  await serveMethods(t, join(dir, "ev-relay.sock"), routesOf(TRIGGER_SOURCE_OPERATIONS), events as unknown as Methods);
  const ev = await check("trigger@1", join(dir, "ev-relay.sock"));
  assert.equal(ev.code, 0, ev.err);
  assert.equal(ev.out, "ok trigger@1: 10 operations\n");
  // repo-host@1 the same way
  await serveMethods(t, join(dir, "rh.sock"), HOST_ROUTES, fakeRepoHost(HOST_FIXTURE) as unknown as Methods);
  const host = httpRepoHost({ socket: join(dir, "rh.sock") });
  await serveMethods(t, join(dir, "rh-relay.sock"), routesOf(REPO_HOST_OPERATIONS), host as unknown as Methods);
  const rh = await check("repo-host@1", join(dir, "rh-relay.sock"));
  assert.equal(rh.code, 0, rh.err);
  assert.equal(rh.out, "ok repo-host@1: 11 operations\n");
});

test("a GET's query is its fields (a list its name repeated), a POST's body its JSON; each answer is the fake's", async (t) => {
  const dir = folder(t);
  const asked: string[] = [];
  const fake = fakeEvents({ name: "fake", items: [{ ...EVENTS_FIXTURE.items[0]!, id: "a" }, { ...EVENTS_FIXTURE.items[0]!, id: "b" }] });
  await listen(t, join(dir, "ev.sock"), (req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://fake");
      const body = req.method === "POST" ? await bodyOf(req) : undefined;
      asked.push(`${req.method} ${req.url}${body ? ` ${JSON.stringify(body)}` : ""}`);
      const method = EVENTS_ROUTES[`${req.method} ${url.pathname}`] ?? "";
      send(res, 200, await (fake as unknown as Methods)[method]?.(body ?? argOf(url.searchParams)));
    })();
  });
  const events = httpTriggerSource({ name: "github", socket: join(dir, "ev.sock") });
  const page = await events.items({ after: '{"v":1}', retry: ["x"], wait: 0, repos: ["o/a", "o/b"], prefix: "/abox" });
  assert.deepEqual(page.items.map((item) => item.id), ["a", "b"]);
  await events.items({ after: page.cursor, retry: ["a", "b"], limit: 0, repos: ["o/a"] });
  await events.context({ thread: "o/a#1", comments: false });
  await events.status({ thread: "o/a#1", state: "working", from: "blocked", undo: true });
  assert.deepEqual(asked, [
    "GET /items?after=%7B%22v%22%3A1%7D&retry=x&wait=0&repos=o%2Fa&repos=o%2Fb&prefix=%2Fabox",
    "GET /items?after=2&retry=a&retry=b&limit=0&repos=o%2Fa",
    "GET /threads/context?thread=o%2Fa%231&comments=false",
    'POST /threads/status {"thread":"o/a#1","state":"working","from":"blocked","undo":true}',
  ]);
  assert.equal(queryOf({ a: undefined, b: null, c: [] }), "");
  assert.equal(queryOf({ n: 1.5, t: true, s: "x y" }), "?n=1.5&t=true&s=x+y");
});

test("an error answer is its HostError, its text the provider's error or the operation and status, never the body", async (t) => {
  const dir = folder(t);
  const answers: Record<string, [number, string]> = {
    "/auth": [401, JSON.stringify({ error: "gh: Bad credentials (HTTP 401)", kind: "auth", hint: "GitHub rejected the token: sudo abox auth set github_token" })],
    "/rate": [429, JSON.stringify({ error: "API rate limit exceeded", kind: "rate", retry_after: 1.5 })],
    // the bridge's own refusal names no kind: the status's
    "/bridge": [403, JSON.stringify({ error: "trigger@1 narrowed to health: not POST /threads/replies" })],
    "/nokind": [503, JSON.stringify({ error: "the provider does not answer" })],
    // a bare 429 (a proxy's, a bridge's): a rate limit by its status alone
    "/barerate": [429, JSON.stringify({ error: "too many requests" })],
    "/odd": [418, JSON.stringify({ error: "teapot", kind: "nonsense", retry_after: -1, hint: 7 })],
    // answers that are not an error's shape, each holding a token: none reaches the text
    "/html": [502, `<html>${TOKEN}</html>`],
    "/noerror": [500, JSON.stringify({ token: TOKEN })],
    "/okjunk": [200, `not json ${TOKEN}`],
    "/okarray": [200, JSON.stringify([TOKEN])],
  };
  await listen(t, join(dir, "h.sock"), (req, res) => {
    req.resume();
    const path = new URL(req.url ?? "/", "http://x").searchParams.get("slug") ?? "";
    const [status, body] = answers[path] ?? [200, "{}"];
    send(res, status, body);
  });
  const host = httpRepoHost({ socket: join(dir, "h.sock") });
  const failure = async (path: string): Promise<HostError> => {
    try {
      await host.remote({ slug: path });
    } catch (error) {
      assert.ok(isHostError(error), `${path}: ${String(error)}`);
      return error;
    }
    throw new Error(`${path}: no failure`);
  };
  const auth = await failure("/auth");
  assert.deepEqual([auth.kind, auth.message, auth.hint, auth.retry_after], ["auth", "gh: Bad credentials (HTTP 401)", "GitHub rejected the token: sudo abox auth set github_token", undefined]);
  // the provider's words are the whole text agentd shows (no class name before them)
  assert.equal(errorMessage(auth), "gh: Bad credentials (HTTP 401)");
  const rate = await failure("/rate");
  assert.deepEqual([rate.kind, rate.message, rate.retry_after], ["rate", "API rate limit exceeded", 1.5]);
  assert.deepEqual([(await failure("/bridge")).kind, (await failure("/nokind")).kind, (await failure("/barerate")).kind], ["refused", "transient", "rate"]);
  const odd = await failure("/odd");
  assert.deepEqual([odd.kind, odd.retry_after, odd.hint], ["refused", undefined, undefined]);
  for (const [path, kind, text] of [
    ["/html", "transient", "repo-host@1 remote: the provider answered 502"],
    ["/noerror", "transient", "repo-host@1 remote: the provider answered 500"],
    ["/okjunk", "transient", "repo-host@1 remote: the answer (200) is not JSON"],
    ["/okarray", "transient", "repo-host@1 remote: the answer (200) is not a JSON object"],
  ] as const) {
    const error = await failure(path);
    assert.deepEqual([error.kind, error.message, errorMessage(error)], [kind, text, text], path);
    assert.ok(!String(error.stack).includes(TOKEN) && !JSON.stringify(error).includes(TOKEN), `${path}: the body reached the error`);
  }
});

test("a socket nobody serves, one that never answers and none bound are transient, each request bounded", async (t) => {
  const dir = folder(t);
  const kindAndText = async (call: Promise<unknown>): Promise<[string, string]> => {
    try {
      await call;
    } catch (error) {
      assert.ok(isHostError(error), String(error));
      return [error.kind, error.message];
    }
    throw new Error("no failure");
  };
  assert.deepEqual(await kindAndText(httpRepoHost({ socket: join(dir, "missing.sock") }).health()), [
    "transient",
    "repo-host@1 health: the provider did not answer (ENOENT)",
  ]);
  // it reads the request and says nothing
  await listen(t, join(dir, "mute.sock"), (req) => void req.resume());
  const started = Date.now();
  assert.deepEqual(await kindAndText(httpTriggerSource({ name: "github", socket: join(dir, "mute.sock"), boundMs: 200 }).items({ wait: 0 })), [
    "transient",
    "trigger@1 items: no answer within 0.2 s",
  ]);
  assert.ok(Date.now() - started < 5_000);
  // a provider that comes and goes: the socket and the name are read at each request
  let bound: { provider: string; socket: string } | null = null;
  const events = httpTriggerSource({ name: () => bound?.provider ?? "", socket: () => bound?.socket ?? null });
  assert.deepEqual(await kindAndText(events.health()), ["transient", "trigger@1 health: no provider is found"]);
  await serveMethods(t, join(dir, "ev.sock"), EVENTS_ROUTES, fakeEvents({ login: "bot" }) as unknown as Methods);
  bound = { provider: "github", socket: join(dir, "ev.sock") };
  assert.equal(events.name, "github");
  assert.deepEqual(await events.health(), { status: "ok", login: "bot" });
});

test("an answer whose field the core reads is not of its type is transient, naming the operation and the field", async (t) => {
  const dir = folder(t);
  // each operation's answer as the test sets it; the other fields of a valid answer are the provider's
  const answers: Record<string, unknown> = {};
  const serve = (socket: string, routes: Record<string, string>): Promise<void> =>
    listen(t, socket, (req, res) => {
      req.resume();
      const method = routes[`${req.method} ${new URL(req.url ?? "/", "http://x").pathname}`] ?? "";
      send(res, 200, answers[method] ?? {});
    });
  await serve(join(dir, "ev.sock"), routesOf(TRIGGER_SOURCE_OPERATIONS));
  await serve(join(dir, "rh.sock"), routesOf(REPO_HOST_OPERATIONS));
  const events = httpTriggerSource({ name: "inbox", socket: join(dir, "ev.sock") });
  const host = httpRepoHost({ socket: join(dir, "rh.sock"), provider: "github" });
  const failure = async (call: () => Promise<unknown>): Promise<[string, string, string | undefined]> => {
    try {
      await call();
    } catch (error) {
      assert.ok(isHostError(error), String(error));
      return [error.kind, error.message, providerOf(error)];
    }
    throw new Error("no failure");
  };
  for (const [answer, text] of [
    [{ items: {}, cursor: "1" }, "trigger@1 items: the answer's `items` is not an array"],
    [{ items: [] }, "trigger@1 items: the answer's `cursor` is not a string"],
    [{ items: [], cursor: 7 }, "trigger@1 items: the answer's `cursor` is not a string"],
  ] as const) {
    answers.items = answer;
    assert.deepEqual(await failure(() => events.items({ wait: 0 })), ["transient", text, "inbox"]);
  }
  answers.context = { title: "t", url: "u", open: true, number: "42" };
  assert.deepEqual(await failure(() => events.context({ thread: "o/a#1" })), ["transient", "trigger@1 context: the answer's `number` is not a number", "inbox"]);
  for (const answer of [{ closed: "o/a#1" }, { open: false }]) {
    answers.open = answer; // a list as one text, and an answer of another shape: neither is read as "none closed"
    assert.deepEqual(await failure(() => events.open({ threads: ["o/a#1"] })), ["transient", "trigger@1 open: the answer's `closed` is not an array", "inbox"]);
  }
  answers.diff = { diff: null };
  assert.deepEqual(await failure(() => host.diff({ id: "o/a#1" })), ["transient", "repo-host@1 change: the answer's `diff` is not a string", "github"]);
  answers.changes = { changes: {} };
  assert.deepEqual(await failure(() => host.changes({ slug: "o/a" })), ["transient", "repo-host@1 changes: the answer's `changes` is not an array", "github"]);

  // what the core does not read is the provider's: extra fields, an optional field absent, an answer the core ignores
  answers.items = { items: [], cursor: "1", more: { any: "thing" } };
  assert.deepEqual(await events.items({ wait: 0 }), answers.items);
  answers.context = { title: "t", url: "u", open: false };
  assert.deepEqual(await events.context({ thread: "o/a#1", comments: false }), answers.context);
  assert.deepEqual(await events.reply({ thread: "o/a#1", text: "hi" }), {});
  answers.open = { closed: ["o/a#2"] };
  assert.deepEqual(await events.open({ threads: ["o/a#1", "o/a#2"] }), answers.open);
  assert.deepEqual(await host.files({ slug: "o/a" }), {});
});

test("the answers' table has a shape for every operation of each contract, and none other", () => {
  assert.deepEqual(Object.keys(ANSWER_SHAPES).sort(), ["agent-harness@1", "repo-host@1", "trigger@1"]);
  assert.deepEqual(Object.keys(ANSWER_SHAPES["agent-harness@1"]).sort(), Object.keys(AGENT_HARNESS_OPERATIONS).sort());
  assert.deepEqual(Object.keys(ANSWER_SHAPES["trigger@1"]).sort(), Object.keys(TRIGGER_SOURCE_OPERATIONS).sort());
  assert.deepEqual(Object.keys(ANSWER_SHAPES["repo-host@1"]).sort(), Object.keys(REPO_HOST_OPERATIONS).sort());
  // each contract's fixture answers as the contract says: the table refuses none of it (the check.ts test passes them all)
  assert.equal(misfit(ANSWER_SHAPES["repo-host@1"].health, { status: "ok", auth: "pat", login: "bot", author: { name: "a", email: "e" }, unavailable: {} }), null);
  assert.equal(misfit(ANSWER_SHAPES["trigger@1"].health, { status: "ok", login: "bot", marks: [] }), "`marks` is not an object");
});

test("agent-harness@1's client: its failures are HarnessErrors saying the provider's text, a bad answer and no provider unavailable", async (t) => {
  const socket = join(folder(t), "harness.sock");
  await listen(t, socket, (req, res) => {
    const url = new URL(req.url ?? "/", "http://fake");
    if (url.pathname === "/session") return send(res, 404, { error: "no session ses_x", kind: "not_found" });
    if (url.pathname === "/sessions") return send(res, 422, { error: "opencode.model must be provider/model", kind: "model_unusable" });
    if (url.pathname === "/session/tree") return send(res, 200, { sessions: "none" });
    send(res, 503, { error: "OpenCode did not answer GET /server/info within 60 s", kind: "unavailable" });
  });
  const harness = httpHarness({ socket, boundMs: 5_000 });
  const failure = async (call: Promise<unknown>): Promise<[string, string]> => {
    try {
      await call;
    } catch (error) {
      assert.ok(isHarnessError(error), String(error));
      return [error.kind, errorMessage(error)];
    }
    throw new Error("it did not fail");
  };
  assert.deepEqual(await failure(harness.session({ id: "ses_x" })), ["not_found", "no session ses_x"]);
  assert.deepEqual(await failure(harness.create({ role: "lead", directory: "/w", title: "t", model: "x" })), ["model_unusable", "opencode.model must be provider/model"]);
  assert.deepEqual(await failure(harness.health()), ["unavailable", "OpenCode did not answer GET /server/info within 60 s"]);
  assert.deepEqual(await failure(harness.tree({ id: "ses_x" })), ["unavailable", "agent-harness@1 tree: the answer's `sessions` is not an array"]);
  const none = httpHarness({ socket: () => null });
  assert.deepEqual(await failure(none.health()), ["unavailable", "agent-harness@1 health: no provider is found"]);
});

// a harness's service starts on use and ends itself when idle, so a request may meet it starting or on its
// way out: one that sent nothing is asked once more a moment later; one cut before its answer only when it is a read.
test("agent-harness@1's client asks once more after a connection that sent nothing, a cut one only for a read", async (t) => {
  const dir = folder(t);
  const late = join(dir, "late.sock");
  // the service is not there yet (ENOENT): it is asked again once
  setTimeout(() => void listen(t, late, (_req, res) => send(res, 200, { status: "ok", harness: "h", version: "1", instance: "2", ready: true, problems: [] })), 50);
  assert.equal((await httpHarness({ socket: late, retryMs: 300 }).health()).instance, "2");
  const missing = httpHarness({ socket: join(dir, "missing.sock"), retryMs: 10 });
  await assert.rejects(missing.health(), /did not answer \(ENOENT\)/, "once only");
  // a service that cuts each connection before its answer
  let asked = 0;
  const cut = join(dir, "cut.sock");
  await listen(t, cut, (req) => {
    asked += 1;
    req.socket.destroy();
  });
  const harness = httpHarness({ socket: cut, retryMs: 10 });
  await assert.rejects(harness.session({ id: "ses_x" }), /did not answer \(ECONNRESET\)/);
  assert.equal(asked, 2, "a read: asked again once");
  asked = 0;
  await assert.rejects(harness.prompt({ id: "ses_x", text: "go", first: true }), /did not answer \(ECONNRESET\)/);
  assert.equal(asked, 1, "a prompt is never sent twice");
  asked = 0;
  await assert.rejects(httpRepoHost({ socket: cut }).health(), /did not answer/);
  assert.equal(asked, 1, "another contract's client retries nothing (its back-off does)");
});
