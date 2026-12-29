// agent-harness@1's conformance check (contracts/agent-harness@1/check.ts), run as an author runs it (node check.ts
// SOCKET): it passes the contract's fake, every operation asked; it fails a provider that does not serve `tree`, naming
// the operation. The fake's fixtures that other tests rely on (busy then idle, the builder child, the pending permission,
// model_unusable, ask's answer and errors) are asked over the socket too. Revision 2's `ask_stream`: the fake's events,
// check.ts's "without the optional ask_stream" for a provider that answers it 404, and ask.ts' holder and event writer.
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer, request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { ASK_ANSWER_MAX_BYTES, ASK_CONTEXT_MAX_BYTES, ASK_QUESTION_MAX_CHARS, ASK_TIMEOUT_MS, DeltaHold, answerText, serveAskStream }
  from "../../contracts/agent-harness@1/ask.ts";
import { FAKE_ANSWER, fakeAgentHarness, serveHarness } from "../../contracts/agent-harness@1/fake.ts";
import { HarnessError } from "../../contracts/agent-harness@1/types.ts";

const DIR = join(import.meta.dirname, "..", "..", "contracts", "agent-harness@1");
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };
const OPERATIONS = Object.keys((JSON.parse(readFileSync(join(DIR, "contract.json"), "utf8")) as { operations: object }).operations);

function socketIn(t: TestContext, name: string): string {
  const dir = mkdtempSync("/tmp/abox-ah-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return join(dir, name);
}

function check(socket: string): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [join(DIR, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
  });
}

async function startFake(t: TestContext): Promise<string> {
  const socket = socketIn(t, "agent-harness-1.sock");
  const fake = spawn(process.execPath, [join(DIR, "fake.ts"), socket], { env: ENV, stdio: ["ignore", "pipe", "pipe"] });
  t.after(() => void fake.kill("SIGKILL"));
  await new Promise<void>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("the fake did not listen within 5 s")), 5000);
    fake.stdout.on("data", (c: Buffer) => {
      if (/listening /.test(c.toString())) {
        clearTimeout(timer);
        resolve();
      }
    });
  });
  return socket;
}

function ask(socket: string, method: string, path: string, body?: object): Promise<{ status: number; json: Record<string, unknown> }> {
  return new Promise((resolve, reject) => {
    const data = body === undefined ? undefined : JSON.stringify(body);
    const req = request({ socketPath: socket, method, path, headers: data ? { "Content-Type": "application/json" } : {} }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, json: JSON.parse(Buffer.concat(chunks).toString("utf8")) }));
    });
    req.on("error", reject);
    req.end(data);
  });
}

/** A POST's raw answer: its status, its content type and its text (server-sent events or JSON). */
function post(socket: string, path: string, body: object, signal?: AbortSignal): Promise<{ status: number; type: string; text: string }> {
  return new Promise((resolve, reject) => {
    const data = JSON.stringify(body);
    const req = request({ socketPath: socket, method: "POST", path, headers: { "Content-Type": "application/json" }, ...(signal ? { signal } : {}) }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, type: String(res.headers["content-type"] ?? ""), text: Buffer.concat(chunks).toString("utf8") }));
      res.on("error", reject);
    });
    req.on("error", reject);
    req.end(data);
  });
}

/** Server-sent events' names and data, in their order. */
function events(text: string): Array<[string, Record<string, unknown>]> {
  return text.split("\n\n").filter((b) => b !== "").map((block) => {
    const lines = block.split("\n");
    return [lines[0]!.replace(/^event: /, ""), JSON.parse(lines[1]!.replace(/^data: /, "")) as Record<string, unknown>];
  });
}

/** A proxy to `fake` on a socket of its own, `route` answered by `answer` instead. */
async function proxied(t: TestContext, fake: string, route: string, answer: (res: import("node:http").ServerResponse) => void): Promise<string> {
  const socket = socketIn(t, "proxy.sock");
  const server = createServer((req, res) => {
    if ((req.url ?? "").startsWith(route)) {
      req.resume();
      answer(res);
      return;
    }
    const up = request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (got) => {
      res.writeHead(got.statusCode ?? 502, got.headers);
      got.pipe(res);
    });
    req.pipe(up);
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  return socket;
}

test("check.ts passes agent-harness@1's fake, every operation asked", async (t) => {
  assert.deepEqual(OPERATIONS, ["health", "catalog", "models", "create", "session", "tree", "prompt", "messages", "interrupt",
    "permissions", "cost", "handoff", "ask", "ask_stream"]);
  const r = await check(await startFake(t));
  assert.equal(r.code, 0, r.err);
  assert.equal(r.out, `ok agent-harness@1: ${OPERATIONS.length} operations\n`);
});

test("check.ts fails a provider that does not serve tree, naming the operation", async (t) => {
  const fake = await startFake(t);
  const socket = socketIn(t, "no-tree.sock");
  // the fake behind a proxy that answers tree's route 404
  const server = createServer((req, res) => {
    if ((req.url ?? "").startsWith("/session/tree")) {
      req.resume();
      res.writeHead(404, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: "no tree", kind: "not_found" }));
      return;
    }
    const up = request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (answer) => {
      res.writeHead(answer.statusCode ?? 502, answer.headers);
      answer.pipe(res);
    });
    req.pipe(up);
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  const r = await check(socket);
  assert.equal(r.code, 1);
  assert.match(r.err, /^agent-harness@1 check: tree: GET \/session\/tree\?id=\S+: 404, want 2xx/);
});

test("health's steer: the fake answers now, or the seed's turn; check.ts fails a health with none", async (t) => {
  assert.equal((await fakeAgentHarness().health()).steer, "now");
  assert.equal((await fakeAgentHarness({ health: { steer: "turn" } }).health()).steer, "turn");
  const fake = await startFake(t);
  const socket = socketIn(t, "no-steer.sock");
  // the fake behind a proxy whose health leaves steer out
  const server = createServer((req, res) => {
    const up = request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (answer) => {
      if (req.url !== "/health") {
        res.writeHead(answer.statusCode ?? 502, answer.headers);
        answer.pipe(res);
        return;
      }
      const chunks: Buffer[] = [];
      answer.on("data", (c: Buffer) => chunks.push(c));
      answer.on("end", () => {
        const { steer: _steer, ...health } = JSON.parse(Buffer.concat(chunks).toString("utf8")) as Record<string, unknown>;
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify(health));
      });
    });
    req.pipe(up);
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  const r = await check(socket);
  assert.equal(r.code, 1);
  assert.match(r.err, /^agent-harness@1 check: health: .*steer/);
});

test("the fake: a prompted session is busy, then idle after its polls; the builder child, the permission, model_unusable", async (t) => {
  const socket = await startFake(t);
  const root = (await ask(socket, "POST", "/sessions", { role: "lead", directory: "/w", title: "t", model: "fake/model" })).json;
  const child = (await ask(socket, "POST", "/sessions", { role: "builder", directory: "/w", title: "b", parent: root.id, model: "fake/model" })).json;
  assert.equal(child.parent, root.id);
  assert.equal((await ask(socket, "POST", "/session/prompt", { id: root.id, text: "go", first: true })).status, 200);
  const states: unknown[] = [];
  for (let i = 0; i < 4; i += 1) states.push((await ask(socket, "GET", `/session?id=${root.id}`)).json.state);
  assert.deepEqual(states, ["busy", "busy", "idle", "idle"]);
  const settled = (await ask(socket, "GET", `/session?id=${root.id}`)).json;
  assert.ok(Number(settled.turns) > 0, "a turn ended: turns grew");
  assert.equal(settled.outcome, "succeeded");
  const kinds = ((await ask(socket, "GET", "/session/messages?id=ses_fixture")).json.messages as Array<{ kind: string }>).map((m) => m.kind);
  assert.deepEqual(kinds, ["user", "synthetic", "shell", "assistant", "idle", "other"]);
  const reviewer = ((await ask(socket, "GET", "/session/messages?id=ses_fixture&context=true")).json.messages as Array<{
    tools: Array<{ name: string; input: { agent?: string }; output: Array<{ text: string | null }> }>;
  }>).flatMap((m) => m.tools).find((call) => call.name === "subagent" && call.input.agent === "reviewer");
  assert.equal(JSON.parse(String(reviewer?.output[0]?.text)).verdict, "approve");
  const tree = (await ask(socket, "GET", `/session/tree?id=${root.id}`)).json.sessions as Array<{ id: string }>;
  assert.deepEqual(tree.map((s) => s.id), [root.id, child.id]);
  const pending = (await ask(socket, "POST", "/session/permissions", { id: "ses_fixture" })).json.permissions as unknown[];
  assert.equal(pending.length, 1);
  await ask(socket, "POST", "/session/permissions", { id: "ses_fixture", reject: "no" });
  assert.deepEqual((await ask(socket, "POST", "/session/permissions", { id: "ses_fixture" })).json.permissions, []);
  const bad = await ask(socket, "POST", "/sessions", { role: "lead", directory: "/w", title: "t", model: "fake/unusable" });
  assert.equal(bad.status, 422);
  assert.equal(bad.json.kind, "model_unusable");
  const cost = (await ask(socket, "GET", "/cost?root=ses_fixture")).json;
  assert.equal((cost.sessions as unknown[]).length, 2);
});

// ask: one question, one answer, no session; the shape's errors in the contract's kinds.
test("the fake: ask answers canned text; the shape's rejections, model_unusable and unavailable", async (t) => {
  const socket = await startFake(t);
  const answered = await ask(socket, "POST", "/ask", { question: "How do I add a repository?", context: "abox 0.44.0", model: "fake/model#high" });
  assert.equal(answered.status, 200);
  assert.deepEqual(answered.json, { text: FAKE_ANSWER, model: "fake/model#high", costUSD: 0.001, unpriced: false });
  const bare = await ask(socket, "POST", "/ask", {});
  assert.equal(bare.status, 200, "a bare request answers, as every route's does");
  const kinds = async (body: object): Promise<[number, unknown]> => {
    const r = await ask(socket, "POST", "/ask", body);
    return [r.status, r.json.kind];
  };
  const asked = { context: "", model: "fake/model" };
  assert.deepEqual(await kinds({ ...asked, question: "  " }), [422, "rejected"]);
  assert.deepEqual(await kinds({ ...asked, question: "é".repeat(ASK_QUESTION_MAX_CHARS) }), [200, undefined], "4000 characters, not bytes");
  assert.deepEqual(await kinds({ ...asked, question: "x".repeat(ASK_QUESTION_MAX_CHARS + 1) }), [422, "rejected"]);
  assert.deepEqual(await kinds({ ...asked, question: "q", context: "x".repeat(ASK_CONTEXT_MAX_BYTES + 1) }), [422, "rejected"]);
  assert.deepEqual(await kinds({ ...asked, question: "q", model: "fake/unusable" }), [422, "model_unusable"]);
  assert.deepEqual(await kinds({ ...asked, question: "q", model: "fake/busy" }), [503, "unavailable"]);
  assert.deepEqual([ASK_QUESTION_MAX_CHARS, ASK_CONTEXT_MAX_BYTES, ASK_ANSWER_MAX_BYTES, ASK_TIMEOUT_MS], [4000, 262144, 65536, 120_000]);
});

test("check.ts passes a provider without the optional ask_stream (404), and says so; it fails a stream that ends in error", async (t) => {
  const fake = await startFake(t);
  const without = await proxied(t, fake, "/ask/stream", (res) => {
    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "POST /ask/stream is not an operation of agent-harness@1", kind: "rejected" }));
  });
  const r = await check(without);
  assert.equal(r.code, 0, r.err);
  assert.equal(r.out, `ok agent-harness@1: ${OPERATIONS.length} operations, without the optional ask_stream\n`);
  const failing = await proxied(t, fake, "/ask/stream", (res) => {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    res.end('event: delta\ndata: {"text":"abox "}\n\nevent: error\ndata: {"error":"the model did not answer","kind":"failed"}\n\n');
  });
  const f = await check(failing);
  assert.equal(f.code, 1);
  assert.match(f.err, /^agent-harness@1 check: ask_stream: POST \/ask\/stream: the stream ended with an error event: failed: the model did not answer/);
  const unanswered = await proxied(t, fake, "/ask/stream", (res) => {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    res.end('event: delta\ndata: {"text":"abox "}\n\n');
  });
  assert.match((await check(unanswered)).err, /ask_stream: POST \/ask\/stream: the stream ended without its answer event/);
});

// ask_stream (revision 2): the same question, its text as deltas, then the answer; refused before the stream as ask is.
test("the fake: ask_stream sends its text a word at a time, then the answer; its refusals answer as ask's", async (t) => {
  const socket = await startFake(t);
  const r = await post(socket, "/ask/stream", { question: "How do I add a repository?", context: "", model: "fake/model#high" });
  assert.equal(r.status, 200);
  assert.equal(r.type, "text/event-stream");
  const got = events(r.text);
  const deltas = got.filter(([name]) => name === "delta").map(([, data]) => data.text as string);
  assert.ok(deltas.length > 3, `the answer in pieces: ${JSON.stringify(deltas)}`);
  assert.equal(deltas.join(""), FAKE_ANSWER);
  assert.ok(deltas.slice(0, -1).every((d) => /\s$/.test(d)), "each piece but the last ends on a space");
  assert.deepEqual(got.at(-1), ["answer", { model: "fake/model#high", costUSD: 0.001, unpriced: false }]);
  const busy = await post(socket, "/ask/stream", { question: "q", context: "", model: "fake/busy" });
  assert.deepEqual([busy.status, busy.type, JSON.parse(busy.text).kind], [503, "application/json", "unavailable"]);
  const empty = await post(socket, "/ask/stream", { question: " ", context: "", model: "fake/model" });
  assert.deepEqual([empty.status, JSON.parse(empty.text).kind], [422, "rejected"]);
});

test("the fake of revision 1 has no ask_stream: its route answers 404", async (t) => {
  const socket = socketIn(t, "rev1.sock");
  const served = await serveHarness(socket, fakeAgentHarness({ revision: 1 }));
  t.after(() => served.close());
  const r = await post(socket, "/ask/stream", { question: "q", context: "", model: "fake/model" });
  assert.equal(r.status, 404);
  assert.equal((await post(socket, "/ask", { question: "q", context: "", model: "fake/model" })).status, 200);
});

test("DeltaHold: a piece ends on a space or a line break; the rest comes at the end", () => {
  const hold = new DeltaHold();
  assert.equal(hold.push("Run `abox"), "Run ");
  assert.equal(hold.push(" repos"), "`abox ");
  assert.equal(hold.push(" add`\nthen"), "repos add`\n");
  assert.equal(hold.push("sk-ant-api03-"), "");
  assert.equal(hold.push("secretpart and"), "thensk-ant-api03-secretpart ");
  assert.equal(hold.end(), "and");
  assert.equal(hold.end(), "");
});

test("serveAskStream: a secret split across deltas is masked whole; a failure before the stream is a status, after it an error event", async (t) => {
  const socket = socketIn(t, "stream.sock");
  const key = "sk-ant-api03-0123456789abcdef";
  let mode = "ok";
  const server = createServer((req, res) => {
    req.resume();
    const closed = new AbortController();
    void serveAskStream(res, async (call) => {
      if (mode === "refused") throw new HarnessError("model_unusable", "no such model");
      call.delta("the key is sk-ant-api03-0123");
      call.delta("456789abcdef, said");
      if (mode === "late") throw new HarnessError("failed", "the model stopped");
      if (mode === "other") throw new Error("broken");
      return { model: "fake/model", costUSD: 0, unpriced: true };
    }, { signal: closed.signal, secrets: [key] });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  const ok = await post(socket, "/ask/stream", {});
  assert.equal(ok.type, "text/event-stream");
  assert.ok(!ok.text.includes("0123456789abcdef") && !ok.text.includes("456789abcdef"), ok.text);
  assert.deepEqual(events(ok.text), [["delta", { text: "the key is " }], ["delta", { text: "[MASKED], " }], ["delta", { text: "said" }],
    ["answer", { model: "fake/model", costUSD: 0, unpriced: true }]]);
  mode = "refused";
  const refused = await post(socket, "/ask/stream", {});
  assert.deepEqual([refused.status, refused.type, JSON.parse(refused.text)], [422, "application/json", { error: "no such model", kind: "model_unusable" }]);
  mode = "late";
  const late = await post(socket, "/ask/stream", {});
  assert.equal(late.status, 200);
  assert.deepEqual(events(late.text).at(-1), ["error", { error: "the model stopped", kind: "failed" }]);
  mode = "other";
  assert.deepEqual(events((await post(socket, "/ask/stream", {})).text).at(-1), ["error", { error: "broken", kind: "unavailable" }]);
});

test("answerText: an answer over 64 KiB is cut at a character, said in its last line", () => {
  assert.equal(answerText("  short  "), "short");
  const long = answerText("é".repeat(ASK_ANSWER_MAX_BYTES));
  assert.ok(Buffer.byteLength(long) <= ASK_ANSWER_MAX_BYTES);
  assert.match(long, /^é+\n\n\(the answer was cut at 64 KiB\)$/);
});
