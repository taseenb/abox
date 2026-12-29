import assert from "node:assert/strict";
import { connect } from "node:net";
import { appendFileSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { proofOf } from "../src/web/auth.js";
import { boxIdentity } from "../src/web/box.js";
import { acceptsGzip, CSP, GZIP_MIN_BYTES } from "../src/web/http.js";
import { OPS } from "../src/web/ops.js";
import { mintGrant } from "../dev/mint-grant.js";
import { R_DELIVERED } from "./ledger-fixture.js";
import { startWeb, type Harness, type Res } from "./web-server.js";

async function withWeb(work: (h: Harness) => Promise<void>): Promise<void> {
  const h = await startWeb();
  try {
    await work(h);
  } finally {
    await h.stop();
  }
}

/** Every route of `src/web/api.ts`, spelled out here so that adding one is a decision this test sees. */
const API_ROUTES = ["/api/health", "/api/overview", "/api/stats", "/api/runs", "/api/runs/:id", "/api/runs/:id/trail", "/api/runs/:id/diff", "/api/search", "/api/live", "/api/meta"];

function assertSecurityHeaders(res: Res, what: string): void {
  assert.equal(res.headers["content-security-policy"], CSP, `${what}: CSP`);
  assert.equal(res.headers["x-content-type-options"], "nosniff", `${what}: nosniff`);
  assert.equal(res.headers["referrer-policy"], "no-referrer", `${what}: referrer`);
  assert.equal(res.headers["x-frame-options"], "DENY", `${what}: frame`);
  assert.ok(!Object.keys(res.headers).some((name) => name.startsWith("access-control-")), `${what}: no CORS header`);
}

test("the CSP is the plan's, to the letter", () => {
  assert.equal(CSP, "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'");
});

test("bind: the socket is on 127.0.0.1 and nowhere else", () =>
  withWeb(async (h) => {
    const address = h.web.server.address();
    assert.ok(address && typeof address !== "string");
    assert.equal(address.address, "127.0.0.1");
    assert.equal(address.family, "IPv4");
  }));

test("Host allow-list: 127.0.0.1:<port> and localhost:<port> are served, any port (a tunnel's local one), everything else is 421", () =>
  withWeb(async (h) => {
    assert.equal((await h.get("/healthz")).status, 200);
    for (const host of [`localhost:${h.port}`, `127.0.0.1:${h.port + 1}`, "127.0.0.1:49382", "localhost:1", "127.0.0.1:65535"]) {
      assert.equal((await h.get("/healthz", { headers: { host } })).status, 200, host);
    }
    for (const host of ["evil.example", `evil.example:${h.port}`, "127.0.0.1", "127.0.0.1:", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:049381", "127.0.0.1:99999", `localhost.evil.example:${h.port}`, `[::1]:${h.port}`, `127.0.0.1:${h.port}.evil.example`, "0.0.0.0:80"]) {
      const res = await h.get("/healthz", { headers: { host } });
      assert.equal(res.status, 421, host);
      assertSecurityHeaders(res, `421 for ${host}`);
      assert.ok(!res.text.includes("0.4.0"), "a refused request learns nothing");
    }
    assert.equal((await h.get("/api/runs", { headers: { host: "evil.example" } })).status, 421);
    assert.equal((await h.get("/", { headers: { host: "evil.example" } })).status, 421);
    assert.equal((await h.post("/api/login", { grant: "x" }, { headers: { host: "evil.example" } })).status, 421);
  }));

test("a request with no Host header at all is refused too", () =>
  withWeb(
    (h) =>
      new Promise<void>((resolve, reject) => {
        const socket = connect(h.port, "127.0.0.1", () => socket.write("GET /healthz HTTP/1.0\r\n\r\n"));
        let data = "";
        socket.on("data", (chunk) => (data += chunk.toString()));
        socket.on("close", () => {
          try {
            assert.match(data, /^HTTP\/1\.1 (421|400)/);
            assert.ok(!data.includes('"ok":true'));
            resolve();
          } catch (error) {
            reject(error);
          }
        });
        socket.on("error", reject);
      }),
  ));

test("every response carries the security headers: static, 404, API, errors, login", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const responses: Array<[string, Res]> = [
      ["index", await h.get("/")],
      ["asset", await h.get("/assets/app-abc123.js")],
      ["missing asset", await h.get("/assets/nope.js")],
      ["healthz", await h.get("/healthz")],
      ["api 401", await h.get("/api/runs")],
      ["api 200", await h.get("/api/runs", { cookie })],
      ["api 404", await h.get("/api/nothing", { cookie })],
      ["api 400", await h.get("/api/runs?limit=abc", { cookie })],
      ["login 401", await h.post("/api/login", { grant: "nope" })],
      ["415", await h.send("POST", "/api/login", { headers: { "content-type": "text/plain" }, body: "x" })],
      ["405", await h.send("DELETE", "/")],
      ["traversal", await h.get("/..%2fsecret.txt")],
    ];
    for (const [what, res] of responses) assertSecurityHeaders(res, what);
    for (const [what, res] of responses.filter(([w]) => w.startsWith("api") || w.includes("login"))) {
      assert.equal(res.headers["cache-control"], "no-store", `${what}: no-store`);
    }
  }));

test("POST: a JSON content type is required and a present Origin must be the page's own", () =>
  withWeb(async (h) => {
    const body = JSON.stringify({ grant: "A".repeat(43) });
    const post = (headers: Record<string, string>) => h.send("POST", "/api/login", { body, headers });
    assert.equal((await h.send("POST", "/api/login", { body })).status, 415, "no content type");
    assert.equal((await post({ "content-type": "text/plain" })).status, 415);
    assert.equal((await post({ "content-type": "application/x-www-form-urlencoded" })).status, 415);
    assert.equal((await post({ "content-type": "application/json", origin: "http://evil.example" })).status, 403);
    assert.equal((await post({ "content-type": "application/json", origin: "null" })).status, 403);
    assert.equal((await post({ "content-type": "application/json", origin: `http://127.0.0.1:${h.port + 1}` })).status, 403);
    assert.equal((await post({ "content-type": "application/json", origin: `http://127.0.0.1:${h.port}` })).status, 401);
    assert.equal((await post({ "content-type": "application/json; charset=utf-8" })).status, 401);
    assert.equal((await post({ "content-type": "application/json" })).status, 401);
    assert.equal((await h.send("POST", "/api/logout", { body: "{}" })).status, 415);
    assert.equal((await h.send("POST", "/api/logout", { body: "{}", headers: { "content-type": "application/json", origin: "http://evil.example" } })).status, 403);
  }));

test("the routes: GET, HEAD, login, logout and the operations' POST; no other method or POST changes anything", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const before = { ledger: readFileSync(join(h.state.stateDir, "runs.jsonl"), "utf8"), index: statSync(h.state.own.path("index.sqlite")).size };
    const paths = ["/", "/api/session", ...API_ROUTES.map((route) => route.replace(":id", R_DELIVERED)), "/api/login", "/api/logout", "/api/ops/standby.on", "/api/stream/journal.follow", "/healthz", "/assets/app-abc123.js"];
    for (const path of paths) {
      for (const method of ["PUT", "DELETE", "PATCH", "OPTIONS", "TRACE", "PROPFIND"]) {
        const res = await h.send(method, path, { cookie, headers: { "content-type": "application/json" }, body: "{}" });
        assert.equal(res.status, 405, `${method} ${path}`);
      }
      if (path !== "/api/login" && path !== "/api/logout" && path !== "/api/ops/standby.on") {
        const res = await h.post(path, { anything: 1 }, { cookie });
        assert.equal(res.status, 405, `POST ${path}`);
      }
    }
    assert.equal(readFileSync(join(h.state.stateDir, "runs.jsonl"), "utf8"), before.ledger);
    assert.equal((await h.send("OPTIONS", "/api/runs")).headers["access-control-allow-origin"], undefined, "no CORS preflight answer");
    assert.deepEqual(h.helper.requests, [], "nothing reached the admin helper");
  }));

async function session(h: Harness): Promise<{ cookie: string }> {
  const cookie = await h.login();
  return { cookie };
}

// web/src/lib/proof.test.ts has the same words: the page and the server agree on what a proof covers
test("a proof is the secret's over the method, the host, the target, its nonce, the page, the mark and the body", () => {
  const asked = { method: "POST", host: "127.0.0.1:49390", target: "/api/ops/standby.on?x=%27", page: "github", via: "ask", body: '{"a":"\\n é"}' };
  assert.equal(proofOf("s".repeat(43), "n".repeat(22), asked), "nnnnnnnnnnnnnnnnnnnnnn.uJVNB3Li03BeY8CDvJwtLd0MRemLCVVZaxOZEctDzSI");
});

test("the cookie alone is no session: no route takes it without a proof for this one request", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const other = await session(h);
    const json = { "content-type": "application/json" };
    const bare = { cookie, headers: { ...json, "x-abox-proof": undefined } };
    const anonymous = { authenticated: false, expires_at: null, login_at: null, fresh_until: null };
    assert.deepEqual((await h.get("/api/session", bare)).json(), anonymous);
    for (const path of ["/api/runs", "/api/health", "/api/ops/0123456789abcdef", "/api/stream/journal.follow"]) assert.equal((await h.get(path, bare)).status, 401, path);
    for (const path of ["/api/ops/standby.off", "/api/stream/abox.ask_stream", "/api/logout"]) assert.equal((await h.post(path, {}, bare)).status, 401, path);

    const path = "/api/ops/standby.on";
    const good = h.signed("POST", path, { cookie, headers: json, body: "{}" });
    const elsewhere = `localhost:${h.port}`;
    for (const [what, res] of [
      ["another session's", await h.post(path, {}, { cookie: other.cookie, headers: good })],
      ["another body", await h.post(path, { a: 1 }, { cookie, headers: good })],
      ["another operation", await h.post("/api/ops/standby.off", {}, { cookie, headers: good })],
      ["another method", await h.get(path, { cookie, headers: good })],
      ["another host", await h.post(path, {}, { cookie, headers: { ...good, host: elsewhere } })],
      ["another page", await h.post(path, {}, { cookie, headers: { ...good, "x-abox-page": "hello" } })],
      ["another mark", await h.post(path, {}, { cookie, headers: { ...good, "x-abox-via": "ask" } })],
    ] as const) assert.equal(res.status, 401, what);
    assert.deepEqual(h.helper.requests, []);
    assert.equal((await h.post(path, {}, { cookie, headers: good })).status, 200);
    assert.equal((await h.post(path, {}, { cookie, headers: good })).status, 409, "a proof works once");
    assert.equal(h.helper.requests.length, 1);
    assert.equal((await h.get("/api/session", { cookie })).json().authenticated, true, "and none of it ended the session");
  }));

test("a write needs a JSON body type, the page's Origin, a session and a known operation, in that order", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const json = { "content-type": "application/json" };
    const cases: Array<[string, Res, number]> = [
      ["text body", await h.send("POST", "/api/ops/standby.on", { cookie, headers: { "content-type": "text/plain" }, body: "{}" }), 415],
      ["foreign Origin", await h.post("/api/ops/standby.on", {}, { cookie, headers: { origin: "http://evil.example" } }), 403],
      ["no session", await h.post("/api/ops/standby.on", {}, {}), 401],
      ["a lost session", await h.post("/api/ops/standby.on", {}, { cookie: "abox_web=nope" }), 401],
      ["an unknown operation", await h.post("/api/ops/format.disk", {}, { cookie }), 404],
      ["an inherited name", await h.post("/api/ops/constructor", {}, { cookie }), 404],
      ["a CLI-only operation", await h.post("/api/ops/session.prepare", {}, { cookie }), 404],
      ["another CLI-only operation", await h.post("/api/ops/session.push", {}, { cookie }), 404],
      ["a bad body", await h.send("POST", "/api/ops/standby.on", { cookie, headers: json, body: "{nope" }), 400],
    ];
    for (const [what, res, status] of cases) assert.equal(res.status, status, `${what}: ${res.text}`);
    assert.deepEqual(h.helper.requests, [], "no refused write reached the admin helper");
  }));

test("an operation is one request line to the helper, with a session digest and never the session; its answer is mapped", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const marker = "an-argument-the-logs-never-hold";
    const ok = await h.post("/api/ops/task.stop", { run: marker }, { cookie });
    assert.equal(ok.status, 200, ok.text);
    assert.deepEqual(ok.json(), { id: h.helper.requests[0]?.id, ok: true, result: { op: "task.stop" } });
    const [req] = h.helper.requests;
    assert.match(String(req?.id), /^[0-9a-f]{16}$/);
    assert.deepEqual({ ...req, id: "" }, { v: 1, id: "", op: "task.stop", args: { run: marker }, actor: { session: req?.actor.session, login_at: new Date(h.clock.now).toISOString() } });
    assert.match(String(req?.actor.session), /^[0-9a-f]{8}$/);
    assert.ok(!cookie.includes(String(req?.actor.session)), "the digest is not a piece of the session");
    assert.ok(!JSON.stringify(h.logs).includes(marker), "no argument is logged");

    const answers: Array<[Record<string, unknown>, number, Record<string, unknown>]> = [
      [{ ok: false, error: { kind: "bad-request", detail: "RUN is not a run id" } }, 400, { error: "RUN is not a run id", kind: "bad-request" }],
      [{ ok: false, error: { kind: "refused", detail: "not in flight" } }, 403, { error: "not in flight", kind: "refused" }],
      [{ ok: false, error: { kind: "conflict", detail: "already paused" } }, 409, { error: "already paused", kind: "conflict" }],
      [{ ok: false, error: { kind: "failed", detail: "systemctl failed" } }, 502, { error: "systemctl failed", kind: "failed" }],
      [{ ok: false, error: { kind: "fresh-login", detail: "too old" } }, 403, { error: "fresh_login", detail: "too old" }],
      [{ ok: false, error: { kind: "nonsense", detail: "x" } }, 502, { error: "the admin helper's answer is not one", kind: "failed" }],
    ];
    for (const [answer, status, body] of answers) {
      h.helper.answer = (r) => ({ id: r.id, ...answer });
      const res = await h.post("/api/ops/standby.on", {}, { cookie });
      assert.equal(res.status, status, JSON.stringify(answer));
      const { id, ...rest } = res.json();
      assert.equal(id, h.helper.requests.at(-1)?.id);
      assert.deepEqual(rest, body);
    }
    h.helper.answer = () => ({ id: "ffffffffffffffff", ok: true });
    assert.equal((await h.post("/api/ops/standby.on", {}, { cookie })).status, 502, "an answer to another request");
    h.helper.answer = () => "close";
    const closed = await h.post("/api/ops/standby.on", {}, { cookie });
    assert.deepEqual([closed.status, closed.json().error], [502, "the admin helper ended without an answer"]);
  }));

test("X-Abox-Via: ask marks an answer's proposal in the helper's request, only for an operation one may name, never from a page", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const ask = { "x-abox-via": "ask" };
    const res = await h.post("/api/ops/harness.default", { id: "opencode", step: "plan" }, { cookie, headers: ask });
    assert.equal(res.status, 200, res.text);
    assert.deepEqual(h.helper.requests[0]?.actor, { session: h.helper.requests[0]?.actor.session, login_at: new Date(h.clock.now).toISOString(), ask: true });
    assert.deepEqual(h.helper.requests[0]?.args, { id: "opencode", step: "plan" });
    const cases: Array<[string, Res]> = [
      ["an operation no proposal names", await h.post("/api/ops/standby.on", {}, { cookie, headers: ask })],
      ["another word", await h.post("/api/ops/harness.default", { id: "opencode" }, { cookie, headers: { "x-abox-via": "web" } })],
      ["from a page", await h.post("/api/ops/harness.default", { id: "opencode" }, { cookie, headers: { ...ask, "x-abox-page": "hindsight" } })],
    ];
    for (const [what, refused] of cases) assert.ok(refused.status === 400 || refused.status === 403, `${what}: ${refused.status} ${refused.text}`);
    assert.equal(cases[0]?.[1].status, 400);
    assert.equal(cases[1]?.[1].status, 400);
    assert.equal(h.helper.requests.length, 1, "no refused mark reached the admin helper");
    for (const name of Object.keys(OPS)) {
      const proposed = OPS[name]?.proposed === true;
      assert.equal(proposed, ["ext.add", "model.set", "harness.default", "repos.add", "skills.write"].includes(name), name);
    }
  }));

test("a long operation answers 202, its poll is the asking session's, and four in flight is the most", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const other = await session(h);
    const held: Array<() => void> = [];
    h.helper.answer = (r) => new Promise((resolve) => held.push(() => resolve({ id: r.id, ok: true, result: { done: r.op } })));
    const started = await h.post("/api/ops/standby.off", {}, { cookie });
    assert.equal(started.status, 202, started.text);
    const { id } = started.json();
    assert.deepEqual(started.json(), { id, state: "running", timeout_s: OPS["standby.off"]?.timeout_s });
    assert.deepEqual((await h.get(`/api/ops/${id}`, { cookie })).json(), { id, state: "running" });
    assert.equal((await h.get(`/api/ops/${id}`, { cookie: other.cookie })).status, 404, "another session's operation");
    assert.equal((await h.get("/api/ops/not-an-id", { cookie })).status, 404);
    assert.equal((await h.get(`/api/ops/${id}`)).status, 401);

    for (let i = 0; i < 3; i += 1) assert.equal((await h.post("/api/ops/standby.on", {}, { cookie })).status, 202);
    const fifth = await h.post("/api/ops/standby.on", {}, { cookie: other.cookie });
    assert.equal(fifth.status, 429, fifth.text);
    assert.equal(h.helper.requests.length, 4, "the fifth never reached the helper");

    for (const release of held) release();
    await new Promise((resolve) => setTimeout(resolve, 50));
    assert.deepEqual((await h.get(`/api/ops/${id}`, { cookie })).json(), { id, state: "done", status: 200, answer: { id, ok: true, result: { done: "standby.off" } } });
    assert.equal((await h.post("/api/ops/standby.on", {}, { cookie: other.cookie })).status, 202, "room again");
    held.at(-1)?.();
    h.clock.now += 10 * 60_000 + 1;
    assert.equal((await h.get(`/api/ops/${id}`, { cookie })).status, 404);
  }));

test("a long answer (the model catalog) is gzipped for a browser that accepts it, a short one never; its poll too", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const headers = { "accept-encoding": "gzip, deflate, br" };
    const models = Array.from({ length: 2000 }, (_, i) => ({ ref: `p${i % 7}/model-${i}`, name: `Model ${i}`, cost: null, context: 131072 }));
    h.helper.answer = (r) => ({ id: r.id, ok: true, result: r.op === "catalog.models" ? { v: 1, models } : { paused: true } });
    const long = await h.post("/api/ops/catalog.models", {}, { cookie, headers });
    assert.equal(long.status, 200, long.text);
    assert.equal(long.headers["content-encoding"], "gzip");
    assert.equal(long.headers.vary, "Accept-Encoding");
    assert.ok(long.text.length >= GZIP_MIN_BYTES && long.bytes < long.text.length / 4, `${long.bytes} of ${long.text.length}`);
    assert.equal(long.json().result.models.length, 2000);
    const plain = await h.post("/api/ops/catalog.models", {}, { cookie });
    assert.equal(plain.headers["content-encoding"], undefined, "no Accept-Encoding: plain");
    assert.equal(plain.bytes, plain.text.length);
    const short = await h.post("/api/ops/standby.on", {}, { cookie, headers });
    assert.equal(short.headers["content-encoding"], undefined, "a short answer is never compressed");

    let release = () => {};
    h.helper.answer = (r) => new Promise((resolve) => (release = () => resolve({ id: r.id, ok: true, result: { v: 1, models } })));
    const started = await h.post("/api/ops/catalog.models", {}, { cookie, headers });
    assert.equal(started.status, 202);
    assert.equal(started.json().timeout_s, OPS["catalog.models"]?.timeout_s);
    release();
    await new Promise((resolve) => setTimeout(resolve, 50));
    const polled = await h.get(`/api/ops/${started.json().id}`, { cookie, headers: { "accept-encoding": "gzip" } });
    assert.equal(polled.headers["content-encoding"], "gzip");
    assert.equal(polled.json().answer.result.models.length, 2000);

    for (const [header, want] of [["gzip", true], ["*", true], ["br, gzip;q=0.5", true], ["gzip;q=0", false], ["deflate", false], ["", false]] as const) {
      assert.equal(acceptsGzip(header), want, header);
    }
  }));

test("a read the catalog marks cache_s (backup.status) is answered from its last good answer for that long, to any session", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const other = await session(h);
    assert.equal(OPS["backup.status"]?.cache_s, 60);
    let asked = 0;
    h.helper.answer = (r) => ({ id: r.id, ok: true, result: { op: r.op, n: (asked += 1) } });
    const ask = (who = { cookie }) => h.post("/api/ops/backup.status", {}, { cookie: who.cookie });
    const first = await ask();
    assert.equal(first.status, 200, first.text);
    assert.equal(first.json().result.n, 1);
    const again = await ask(other);
    assert.deepEqual(again.json(), first.json(), "the same answer, to another session");
    assert.equal(h.helper.requests.length, 1, "the helper was asked once");
    h.clock.now += 59_000;
    assert.equal((await ask()).json().result.n, 1);
    h.clock.now += 1_000;
    assert.equal((await ask()).json().result.n, 2, "a minute later the helper is asked again");
    h.clock.now += 60_000;
    h.helper.answer = (r) => ({ id: r.id, ok: false, error: { kind: "failed", detail: "the archive could not be read" } });
    assert.equal((await ask()).status, 502);
    h.helper.answer = (r) => ({ id: r.id, ok: true, result: { n: (asked += 1) } });
    assert.equal((await ask()).json().result.n, 3);
    assert.equal(h.helper.requests.length, 4);
    assert.equal((await h.post("/api/ops/backup.status", {}, { cookie, headers: { "x-abox-proof": undefined } })).status, 401);
    assert.equal((await h.post("/api/ops/backup.status", {})).status, 401);
    for (let i = 0; i < 2; i += 1) await h.post("/api/ops/ext.list", {}, { cookie });
    assert.equal(h.helper.requests.length, 6);
  }));

test("a sensitive operation needs a login of the last ten minutes; the session view says until when", () =>
  withWeb(async (h) => {
    const { cookie } = await session(h);
    const view = (await h.get("/api/session", { cookie })).json();
    assert.deepEqual(Object.keys(view).sort(), ["authenticated", "expires_at", "fresh_until", "login_at"]);
    assert.equal(view.login_at, new Date(h.clock.now).toISOString());
    assert.equal(view.fresh_until, new Date(h.clock.now + 10 * 60_000).toISOString());
    assert.deepEqual((await h.get("/api/session")).json(), { authenticated: false, expires_at: null, login_at: null, fresh_until: null });

    assert.equal((await h.post("/api/ops/test.sensitive", {}, { cookie })).status, 200);
    h.clock.now += 10 * 60_000 + 1;
    const stale = await h.post("/api/ops/test.sensitive", {}, { cookie });
    assert.equal(stale.status, 403);
    assert.equal(stale.json().error, "fresh_login");
    assert.equal(h.helper.requests.length, 1, "a stale login never reaches the helper");
    // a prompt steers the agents: its writes are sensitive, its reads are not
    for (const op of ["prompts.write", "prompts.reset", "prompts.restore", "prompts.keep"]) {
      const res = await h.post(`/api/ops/${op}`, { name: "run/build", step: "plan" }, { cookie });
      assert.equal(res.status, 403, op);
      assert.equal(res.json().error, "fresh_login", op);
    }
    assert.equal(h.helper.requests.length, 1, "no stale prompt write reaches the helper");
    assert.equal((await h.post("/api/ops/prompts.read", { name: "run/build" }, { cookie })).status, 200);
    assert.equal((await h.post("/api/ops/standby.on", {}, { cookie })).status, 200, "an operation that is not sensitive");
  }));

test("CONNECT gets no tunnel: the connection is closed with no 2xx", () =>
  withWeb(
    (h) =>
      new Promise<void>((resolve, reject) => {
        const socket = connect(h.port, "127.0.0.1", () => socket.write(`CONNECT example.com:443 HTTP/1.1\r\nHost: 127.0.0.1:${h.port}\r\n\r\n`));
        let data = "";
        socket.on("data", (chunk) => (data += chunk.toString()));
        socket.on("close", () => {
          try {
            assert.ok(!/^HTTP\/1\.[01] 2/.test(data), data);
            resolve();
          } catch (error) {
            reject(error);
          }
        });
        socket.on("error", reject);
      }),
  ));

test("login: a grant trades for a cookie that is HttpOnly, SameSite=Strict, Path=/, for eight hours; it works once", () =>
  withWeb(async (h) => {
    const anonymous = await h.get("/api/session");
    assert.deepEqual(anonymous.json(), { authenticated: false, expires_at: null, login_at: null, fresh_until: null });
    assert.equal((await h.get("/api/runs")).status, 401);

    const grant = mintGrant(h.grantsDir, { now: h.clock.now });
    const res = await h.post("/api/login", { grant: grant.token });
    assert.equal(res.status, 200);
    const setCookie = String(res.headers["set-cookie"]?.[0]);
    assert.match(setCookie, /^abox_web=[A-Za-z0-9_-]{43}; /);
    for (const flag of ["HttpOnly", "SameSite=Strict", "Path=/", "Max-Age=28800"]) assert.ok(setCookie.includes(flag), flag);
    assert.ok(!/Domain=/i.test(setCookie), "host-only cookie");
    const cookie = setCookie.split(";")[0] as string;
    assert.ok(!res.text.includes(grant.token) && !res.text.includes(cookie.split("=")[1] as string), "the body repeats neither the grant nor the session");

    const session = await h.get("/api/session", { cookie });
    assert.equal(session.json().authenticated, true);
    assert.equal(session.json().expires_at, new Date(h.clock.now + 8 * 3600 * 1000).toISOString());
    assert.equal((await h.get("/api/runs", { cookie })).status, 200);
    assert.equal((await h.get("/api/runs", { cookie: "abox_web=forged" })).status, 401);

    const again = await h.post("/api/login", { grant: grant.token });
    assert.equal(again.status, 401);
    assert.equal(again.headers["set-cookie"], undefined);
    assert.deepEqual(again.json(), { error: "login failed" });
    assert.ok(!h.logs.some((event) => JSON.stringify(event).includes(grant.token)), "the token is never logged");
  }));

test("login: expired, used and unknown grants get the same answer; five failures lock it with a Retry-After", () =>
  withWeb(async (h) => {
    const expired = mintGrant(h.grantsDir, { now: h.clock.now - 10 * 60 * 1000 });
    const one = await h.post("/api/login", { grant: expired.token });
    const two = await h.post("/api/login", { grant: "Z".repeat(43) });
    const three = await h.post("/api/login", { grant: 12345 });
    const four = await h.post("/api/login", {});
    for (const res of [one, two, three, four]) {
      assert.equal(res.status, 401);
      assert.deepEqual(res.json(), { error: "login failed" });
    }
    const fifth = await h.post("/api/login", { grant: "Y".repeat(43) });
    assert.equal(fifth.status, 401);
    const locked = await h.post("/api/login", { grant: "X".repeat(43) });
    assert.equal(locked.status, 429);
    assert.match(String(locked.headers["retry-after"]), /^[0-9]+$/);
    const valid = mintGrant(h.grantsDir, { now: h.clock.now });
    assert.equal((await h.post("/api/login", { grant: valid.token })).status, 429);
    h.clock.now += 61_000;
    assert.equal((await h.post("/api/login", { grant: valid.token })).status, 200);
  }));

test("login: a body that is not JSON is 400, one above 1 MiB is 413", () =>
  withWeb(async (h) => {
    assert.equal((await h.send("POST", "/api/login", { headers: { "content-type": "application/json" }, body: "{nope" })).status, 400);
    // the server answers 413 and closes without reading the rest: a client still writing may see the reset instead
    const big = await h
      .send("POST", "/api/login", { headers: { "content-type": "application/json" }, body: JSON.stringify({ grant: "A".repeat(1024 * 1024 + 10) }) })
      .then(
        (res) => res.status,
        (error: NodeJS.ErrnoException) => error.code,
      );
    assert.ok(big === 413 || big === "ECONNRESET" || big === "EPIPE", `got ${String(big)}`);
    assert.equal(h.logs.filter((event) => event.msg === "login").length, 0);
  }));

test("logout ends the session and clears the cookie", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const out = await h.post("/api/logout", {}, { cookie });
    assert.equal(out.status, 200);
    assert.match(String(out.headers["set-cookie"]?.[0]), /^abox_web=; .*Max-Age=0/);
    assert.equal((await h.get("/api/runs", { cookie })).status, 401);
  }));

test("healthz is open, data-free and answers with the version", () =>
  withWeb(async (h) => {
    const res = await h.get("/healthz");
    assert.equal(res.status, 200);
    assert.deepEqual(res.json(), { ok: true, version: "0.4.0-test" });
  }));

test("every endpoint has its shape", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const get = async (path: string): Promise<any> => {
      const res = await h.get(path, { cookie });
      assert.equal(res.status, 200, `${path}: ${res.text.slice(0, 200)}`);
      assert.match(String(res.headers["content-type"]), /^application\/json/);
      return res.json();
    };

    const health = await get("/api/health");
    assert.deepEqual(Object.keys(health).sort(), ["agentd", "disk", "generated_at", "model_problem", "models", "paused", "queue_len", "rate_limit", "server", "trails", "units", "unpriced_models", "warnings"]);
    assert.equal(health.units.length, 2);

    const overview = await get("/api/overview?days=7");
    assert.deepEqual(Object.keys(overview).sort(), ["blocked_classes", "cost_by_model", "days", "duration_s", "from", "retried", "series", "to", "today", "totals"]);
    assert.equal(overview.series.length, 7);

    const runs = await get("/api/runs?limit=3");
    assert.deepEqual(Object.keys(runs).sort(), ["next", "runs"]);
    assert.equal(runs.runs.length, 3);
    assert.ok(runs.next);
    assert.deepEqual(
      Object.keys(runs.runs[0]).sort(),
      ["block_class", "change", "cost_usd", "day", "diff", "duration_s", "ended", "kind", "last_review_verdict", "models", "outcome", "reason", "repo", "retried", "review_limit", "review_rounds", "run_id", "source", "started", "thread", "thread_url", "title", "tokens", "trigger"],
    );
    const second = await get(`/api/runs?limit=3&cursor=${encodeURIComponent(runs.next)}`);
    assert.notEqual(second.runs[0].run_id, runs.runs[0].run_id);
    assert.equal((await get("/api/runs?outcome=blocked&repo=acme%2Fweb&kind=run&sort=-cost&from=2026-10-01&to=2026-12-01&q=tests")).runs.length, 1);
    assert.equal((await get("/api/runs?repo=ACME%2FWeb&outcome=blocked&q=tests")).runs.length, 1, "a slug in any case");
    assert.equal((await get("/api/runs?project=shop")).runs.length, 0, "a project's runs only");

    const detail = await get(`/api/runs/${R_DELIVERED}`);
    assert.deepEqual(Object.keys(detail).sort(), ["approved_by", "approves", "caveat", "change_url", "guarded", "high_risk", "paths", "review", "run", "sessions", "stages", "steps", "tests", "trail"]);

    const stats = await get("/api/stats?by=role&from=2026-10-01&to=2026-11-30&repo=acme%2Fweb");
    assert.deepEqual(Object.keys(stats).sort(), ["by", "from", "repo", "rows", "steps", "to", "unitemised"]);
    assert.deepEqual(Object.keys(stats.rows[0]).sort(), ["cost_usd", "key", "median_session_s", "runs", "sessions", "tokens", "unpriced"]);
    for (const bad of ["by=day", "from=2026-13-01", "to=yesterday", "from=2026-11-30&to=2026-11-01"]) {
      const res = await h.get(`/api/stats?${bad}`, { cookie });
      assert.equal(res.status, 400, bad);
    }
    assert.equal(detail.trail.available, true);

    const trail = await get(`/api/runs/${R_DELIVERED}/trail?limit=5`);
    assert.deepEqual(Object.keys(trail).sort(), ["next", "records", "trail"]);
    assert.equal(trail.records.length, 5);
    assert.ok(trail.next);
    assert.ok((await get(`/api/runs/${R_DELIVERED}/trail?kind=tool&limit=200`)).records.every((r: any) => r.kind === "tool"));
    assert.equal((await get(`/api/runs/${R_DELIVERED}/trail?q=${encodeURIComponent("uth.t")}`)).records.length, 0);
    assert.ok((await get(`/api/runs/${R_DELIVERED}/trail?q=README`)).records.length > 0, "a substring, any case");

    const search = await get("/api/search?q=readme");
    assert.deepEqual(Object.keys(search).sort(), ["hits", "next"]);
    assert.ok(search.hits.length > 0);
    assert.deepEqual(Object.keys(search.hits[0]).sort(), ["kind", "n", "name", "run_id", "session", "snippet", "ts"]);

    const liveView = await get(`/api/live?run=${R_DELIVERED}&after=0`);
    assert.deepEqual(Object.keys(liveView).sort(), ["after", "queue", "records", "runs", "sessions", "slots", "updated_at"]);
    assert.ok(liveView.records.length > 0 && liveView.after > 0);

    const meta = await get("/api/meta");
    assert.deepEqual(Object.keys(meta).sort(), ["box", "index", "pages", "port", "retention", "version"]);
    assert.deepEqual(meta.box, { hostname: "", install_id: null });
    assert.equal(meta.version, "0.4.0-test");
    assert.equal(meta.port, h.port);
  }));

test("bad requests are 400 with a message; unknown runs and endpoints are 404; nothing is an exception", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const status = async (path: string): Promise<number> => (await h.get(path, { cookie })).status;
    for (const path of [
      "/api/runs?limit=0",
      "/api/runs?limit=abc",
      "/api/runs?limit=-5",
      "/api/runs?thread=" + "a".repeat(301),
      "/api/runs?kind=other",
      "/api/runs?sort=nope",
      "/api/runs?cursor=%00%00",
      "/api/runs?q=" + "a".repeat(301),
      "/api/search",
      "/api/search?q=",
      "/api/overview?days=0",
      "/api/overview?days=500",
      "/api/live?run=../../etc",
      `/api/runs/${R_DELIVERED}/trail?cursor=x`,
    ]) {
      assert.equal(await status(path), 400, path);
    }
    for (const path of ["/api/runs/nope", "/api/runs/..", "/api/runs/%2e%2e", "/api/runs/%2e%2e%2f%2e%2e", "/api/runs/a%2fb", "/api/runs/nope/trail", "/api/nothing", "/api/runs/x/y/z", "/api/"]) {
      assert.ok([400, 404].includes(await status(path)), path);
    }
    assert.equal((await h.get("/api/runs/%E0%A4%A", { cookie })).status, 400);
    assert.equal((await h.get("/api/runs?limit=100000", { cookie })).status, 200, "a big limit is the largest page, not an error");
  }));

test("a run's delivered diff: its text masked again, what the ledger says, pruned, never through a link, bad ids", () =>
  withWeb(async (h) => {
    const run = (id: string, issue: number, diff: Record<string, unknown>): string =>
      [
        { ts: "2026-11-02T12:00:00.000Z", run_id: id, repo: "acme/web", issue, stage: "run_started" },
        { ts: "2026-11-02T12:05:00.000Z", run_id: id, repo: "acme/web", issue, stage: "delivery", status: "delivered", pr: issue, diff },
        { ts: "2026-11-02T12:05:01.000Z", run_id: id, repo: "acme/web", issue, stage: "run_finished", verdict: "delivered", pr: issue },
      ]
        .map((line) => JSON.stringify(line))
        .join("\n");
    const STORED = "20261102T120000000-44444444";
    const PRUNED = "20261102T120000000-55555555";
    const EXISTING = "20261102T120000000-66666666";
    const LINKED = "20261102T120000000-77777777";
    appendFileSync(
      join(h.state.stateDir, "runs.jsonl"),
      `\n${[
        run(STORED, 40, { files: 2, added: 5, removed: 1, stored: true, truncated: true }),
        run(PRUNED, 41, { files: 1, added: 1, removed: 0, stored: true }),
        run(EXISTING, 42, { stored: false, reason: "existing change" }),
        run(LINKED, 43, { files: 1, added: 1, removed: 0, stored: true }),
      ].join("\n")}\n`,
    );
    const trails = join(h.state.stateDir, "trails");
    const text = "diff --git a/.env b/.env\nnew file mode 100644\n--- /dev/null\n+++ b/.env\n@@ -0,0 +1,3 @@\n+HOST=a\n+PORT=1\n+NAME=x\n<b>\n";
    writeFileSync(join(trails, `${STORED}.diff`), text);
    symlinkSync(join(h.state.root, "secret.txt"), join(trails, `${LINKED}.diff`));
    const cookie = await h.login();
    const get = async (path: string): Promise<any> => {
      const res = await h.get(path, { cookie });
      assert.equal(res.status, 200, path);
      return res.json();
    };

    const stored = await get(`/api/runs/${STORED}/diff`);
    assert.deepEqual(Object.keys(stored).sort(), ["added", "files", "reason", "removed", "run_id", "stored", "text", "truncated"]);
    assert.deepEqual({ ...stored, text: undefined }, { run_id: STORED, stored: true, truncated: true, reason: null, files: 2, added: 5, removed: 1, text: undefined });
    assert.match(stored.text, /^\+HOST=\[MASKED\]$/m, "masked again on read: a dotenv file's three lines");
    assert.ok(stored.text.includes("<b>"), "served as text; the page escapes it");
    assert.deepEqual(
      { ...(await get(`/api/runs/${PRUNED}/diff`)) },
      { run_id: PRUNED, stored: false, truncated: false, reason: "pruned", files: 1, added: 1, removed: 0, text: "" },
    );
    assert.deepEqual(
      { ...(await get(`/api/runs/${EXISTING}/diff`)) },
      { run_id: EXISTING, stored: false, truncated: false, reason: "existing change", files: null, added: null, removed: null, text: "" },
    );
    const linked = await get(`/api/runs/${LINKED}/diff`);
    assert.equal(linked.stored, false, "a link is never followed");
    assert.ok(!JSON.stringify(linked).includes("THE-SECRET"), "nothing of the link's target");
    assert.deepEqual(
      { ...(await get(`/api/runs/${R_DELIVERED}/diff`)) },
      { run_id: R_DELIVERED, stored: false, truncated: false, reason: null, files: null, added: null, removed: null, text: "" },
    );
    for (const path of ["/api/runs/nope/diff", "/api/runs/..%2f..%2fsecret/diff", "/api/runs/%2e%2e/diff", "/api/runs/a%2fb/diff"]) {
      assert.ok([400, 404].includes((await h.get(path, { cookie })).status), path);
    }
    assert.equal((await h.get(`/api/runs/${STORED}/diff`)).status, 401, "behind the login");
  }));

test("a run's last 8 hex digits name it on the detail, trail and diff routes; several are 409 with the matches", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const short = R_DELIVERED.slice(-8);
    const detail = await h.get(`/api/runs/${short}`, { cookie });
    assert.equal(detail.status, 200);
    assert.equal((await detail.json()).run.run_id, R_DELIVERED);
    assert.equal((await h.get(`/api/runs/${short}/trail?limit=5`, { cookie })).status, 200);
    assert.equal((await h.get(`/api/runs/${short}/diff`, { cookie })).status, 200);
    for (const path of ["/api/runs/99999999", "/api/runs/99999999/trail", "/api/runs/99999999/diff", "/api/runs/aaaaaaa"]) {
      assert.equal((await h.get(path, { cookie })).status, 404, path);
    }
    const twin = "20261219T090000000-aaaaaaaa";
    appendFileSync(join(h.state.stateDir, "runs.jsonl"), `\n${JSON.stringify({ ts: "2026-12-19T09:00:00.000Z", run_id: twin, source: "github", thread: "acme/web#99", repo: "acme/web", stage: "run_started" })}\n`);
    for (const path of [`/api/runs/${short}`, `/api/runs/${short}/trail`, `/api/runs/${short}/diff`]) {
      const res = await h.get(path, { cookie });
      assert.equal(res.status, 409, path);
      assert.deepEqual(await res.json(), { error: `aaaaaaaa matches 2 runs: ${twin}, ${R_DELIVERED}. Name the full id`, matches: [twin, R_DELIVERED] });
    }
    assert.equal((await h.get(`/api/runs/${R_DELIVERED}`, { cookie })).status, 200, "the full id still serves");
    assert.equal((await h.get(`/api/runs/${short}`)).status, 401, "behind the login");
  }));

test("a page is capped at 200 rows", () =>
  withWeb(async (h) => {
    const lines: string[] = [];
    for (let i = 0; i < 260; i += 1) {
      const id = `20261001T${String(i).padStart(6, "0")}-${String(i).padStart(8, "0")}`;
      lines.push(JSON.stringify({ ts: `2026-10-01T00:${String(Math.floor(i / 60)).padStart(2, "0")}:${String(i % 60).padStart(2, "0")}.000Z`, run_id: id, source: "github", thread: "acme/web#500", repo: "acme/web" + i, stage: "run_finished", verdict: "delivered", cost_total_usd: 0.01 }));
    }
    appendFileSync(join(h.state.stateDir, "runs.jsonl"), `\n${lines.join("\n")}\n`);
    const cookie = await h.login();
    const page = (await h.get("/api/runs?limit=100000", { cookie })).json();
    assert.equal(page.runs.length, 200);
    assert.ok(page.next);
    const rest = (await h.get(`/api/runs?limit=200&cursor=${encodeURIComponent(page.next)}`, { cookie })).json();
    assert.equal(rest.runs.length, 69);
    assert.equal(rest.next, null);
  }));

test("static: index.html is no-cache, hashed assets are immutable, unknown extension-less paths are the SPA", () =>
  withWeb(async (h) => {
    const index = await h.get("/");
    assert.equal(index.status, 200);
    assert.match(String(index.headers["content-type"]), /^text\/html/);
    assert.equal(index.headers["cache-control"], "no-cache");
    const asset = await h.get("/assets/app-abc123.js");
    assert.equal(asset.status, 200);
    assert.match(String(asset.headers["content-type"]), /^text\/javascript/);
    assert.equal(asset.headers["cache-control"], "public, max-age=31536000, immutable");
    assert.equal((await h.get("/assets/app-abc123.css")).headers["content-type"], "text/css; charset=utf-8");
    for (const route of ["/runs", `/runs/${R_DELIVERED}`, "/search", "/health", "/login", "/runs/"]) {
      const res = await h.get(route);
      assert.equal(res.status, 200, route);
      assert.equal(res.text, index.text, `${route} is the app`);
    }
    assert.equal((await h.get("/index.html")).text, index.text);
    const head = await h.send("HEAD", "/");
    assert.equal(head.status, 200);
    assert.equal(head.text, "");
    assert.equal(head.headers["content-length"], String(Buffer.byteLength(index.text)));
  }));

test("static: a file that is not there, a dotfile, a source map, a directory and an unknown type are 404", () =>
  withWeb(async (h) => {
    for (const path of ["/missing.js", "/assets/missing.css", "/.hidden.json", "/assets/.hidden", "/assets/app.js.map", "/secret.sh", "/assets/app-abc123.exe"]) {
      assert.equal((await h.get(path)).status, 404, path);
    }
    const dir = await h.get("/assets/");
    assert.ok(!/app-abc123/.test(dir.text), "no directory listing");
  }));

test("static: traversal, encoded and double-encoded, never leaves the UI directory", () =>
  withWeb(async (h) => {
    const attempts = [
      "/../secret.txt",
      "/..%2fsecret.txt",
      "/%2e%2e/secret.txt",
      "/%2e%2e%2fsecret.txt",
      "/%252e%252e/secret.txt",
      "/%252e%252e%252fsecret.txt",
      "/..%252fsecret.txt",
      "/assets/../../secret.txt",
      "/assets/..%2f..%2fsecret.txt",
      "/assets/%2e%2e/%2e%2e/secret.txt",
      "/assets/%252e%252e/%252e%252e/secret.txt",
      "/%2e%2e%5csecret.txt",
      "/..\\secret.txt",
      "/%00../secret.txt",
      "/secret.txt%00.js",
      "//secret.txt",
      "/./secret.txt",
      "/assets/link.txt", // a symlink inside the directory that points outside it
      `/${h.secretFile}`,
      `/..${h.secretFile}`,
    ];
    for (const path of attempts) {
      const res = await h.get(path);
      assert.ok(!res.text.includes(h.secret), `${path} leaked the file outside the UI directory`);
      assert.ok([200, 400, 404].includes(res.status), `${path}: ${res.status}`);
    }
    assert.equal((await h.get("/assets/link.txt")).status, 404);
    assert.equal((await h.get("/%2e%2e/secret.txt")).status, 404);
    assert.equal((await h.get("/%E0%A4%A")).status, 400, "malformed percent-encoding");
  }));

test("static files are read per request: a file changed on disk is served at once", () =>
  withWeb(async (h) => {
    assert.match((await h.get("/")).text, /abox web/);
    writeFileSync(join(h.staticDir, "index.html"), "<!doctype html><title>replaced</title>");
    assert.match((await h.get("/")).text, /replaced/);
    writeFileSync(join(h.staticDir, "assets", "app-abc123.js"), "console.log('new');");
    assert.equal((await h.get("/assets/app-abc123.js")).text, "console.log('new');");
    writeFileSync(join(h.staticDir, "assets", "app-def456.js"), "x");
    assert.equal((await h.get("/assets/app-def456.js")).status, 200);
  }));

test("a UI directory that is not there is a 404, not a crash", () =>
  withWeb(async (h) => {
    rmSync(h.staticDir, { recursive: true, force: true });
    assert.equal((await h.get("/")).status, 404);
    assert.equal((await h.get("/assets/app-abc123.js")).status, 404);
    assert.equal((await h.get("/healthz")).status, 200);
  }));

function rawStatus(port: number, request: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const socket = connect(port, "127.0.0.1", () => socket.write(request));
    let data = "";
    socket.on("data", (chunk) => (data += chunk.toString()));
    socket.on("close", () => resolve(data.split("\r\n")[0] ?? ""));
    socket.on("error", reject);
  });
}

test("bad input is a 400, never a 500: a sort that is an Object.prototype name, a request target that is not a URL", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    for (const sort of ["constructor", "__proto__", "valueOf", "toString"]) {
      assert.equal((await h.get(`/api/runs?sort=${sort}`, { cookie })).status, 400, sort);
    }
    assert.equal((await h.get("/api/search?q=he%00llo", { cookie })).status, 200, "a NUL in a search is text");
    assert.equal((await h.get("/api/search?q=%01%02", { cookie })).status, 400, "only control characters is an empty query");
    for (const target of ["//", "http://[", "/%", "http://"]) {
      const line = await rawStatus(h.port, `GET ${target} HTTP/1.1\r\nHost: 127.0.0.1:${h.port}\r\nConnection: close\r\n\r\n`);
      assert.match(line, /^HTTP\/1\.1 (400|404)/, `${target}: ${line}`);
    }
    assert.ok(!h.logs.some((event) => event.level === "error"), "none of that was logged as a failed request");
  }));

test("a Cookie header of 5 KB (other sites' cookies on the same host) still carries the session", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const padding = Array.from({ length: 8 }, (_, i) => `other${i}=${"x".repeat(600)}`).join("; ");
    const res = await h.get("/api/session", { cookie: `${padding}; ${cookie}` });
    assert.equal(res.json().authenticated, true);
  }));

test("what a forged file can make the server send is bounded: events of a run, a status.json, a trail record", () =>
  withWeb(async (h) => {
    const cookie = await h.login();
    const run = "20261103T110000000-forged01";
    const lines = Array.from({ length: 400 }, (_, i) =>
      JSON.stringify({ ts: `2026-11-03T11:${String(Math.floor(i / 60)).padStart(2, "0")}:${String(i % 60).padStart(2, "0")}.000Z`, run_id: run, source: "github", thread: "acme/web#9", repo: "acme/web", stage: "tests", ...Object.fromEntries(Array.from({ length: 30 }, (_, k) => [`k${k}`, "z".repeat(400)])) }),
    );
    appendFileSync(join(h.state.stateDir, "runs.jsonl"), `\n${lines.join("\n")}\n`);
    const detail = await h.get(`/api/runs/${run}`, { cookie });
    assert.equal(detail.status, 200);
    assert.ok(detail.text.length < 1_500_000, `${detail.text.length} bytes for 400 forged events`);
    assert.equal(detail.json().stages.length, 200);

    writeFileSync(join(h.state.stateDir, "status.json"), JSON.stringify({ state: "error", heartbeat: "2026-11-03T11:59:50.000Z", error: "e".repeat(5_000_000), models: { lead: "m".repeat(3_000_000) }, server: { url: "u".repeat(100_000), version: "v", pid: 1 } }));
    const health = await h.get("/api/health", { cookie });
    assert.ok(health.text.length < 20_000, `${health.text.length} bytes for a forged status.json`);

    const file = join(h.state.stateDir, "trails", `${R_DELIVERED}.jsonl`);
    appendFileSync(file, `${JSON.stringify({ v: 1, ts: "2026-11-01T10:08:00.000Z", run_id: R_DELIVERED, source: "github", thread: "acme/web#7", repo: "acme/web", session: "ses_f", parent: null, agent: "lead", n: 99999, kind: "assistant", ...Object.fromEntries(Array.from({ length: 40 }, (_, k) => [`f${k}`, "q".repeat(20_000)])) })}\n`);
    const page = await h.get(`/api/runs/${R_DELIVERED}/trail?limit=200`, { cookie });
    assert.ok(page.text.length < 1_500_000, `${page.text.length} bytes`);
    const forged = (page.json().records as Array<Record<string, unknown>>).find((r) => r.n === 99999);
    assert.equal(forged?.oversized, true);
  }));

test("several boxes: the session cookie is named after the box's install id, and meta names the box", async () => {
  const h = await startWeb({ box: { hostname: "my-box", install_id: "0b1c2d3e" } });
  try {
    const cookie = await h.login();
    assert.match(cookie, /^abox_web_0b1c2d3e=[A-Za-z0-9_-]{43}$/);
    const token = cookie.split("=")[1] as string;
    assert.equal((await h.get("/api/runs", { cookie })).status, 200);
    // another box's cookie name on the same host (cookies are per host, not per port) is not this box's session
    assert.equal((await h.get("/api/runs", { cookie: `abox_web=${token}` })).status, 401);
    assert.equal((await h.get("/api/runs", { cookie: `abox_web_ffffffff=${token}; ${cookie}` })).status, 200);
    assert.deepEqual((await h.get("/api/meta", { cookie })).json().box, { hostname: "my-box", install_id: "0b1c2d3e" });
    const out = await h.post("/api/logout", {}, { cookie });
    assert.match(String(out.headers["set-cookie"]?.[0]), /^abox_web_0b1c2d3e=; .*Max-Age=0/);
  } finally {
    await h.stop();
  }
});

test("boxIdentity: the first 8 hex of the manifest's install id, else none", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-box-"));
  try {
    const path = join(dir, "instance.json");
    writeFileSync(path, JSON.stringify({ install_id: "0B1C2D3E-4f50-4a61-8b72-9c83d94ea5f6" }));
    assert.deepEqual(boxIdentity(path, "my-box"), { hostname: "my-box", install_id: "0b1c2d3e" });
    for (const doc of ['{"install_id":"not-an-id"}', '{"install_id":7}', "{}", "not json"]) {
      writeFileSync(path, doc);
      assert.deepEqual(boxIdentity(path, "my-box"), { hostname: "my-box", install_id: null }, doc);
    }
    assert.deepEqual(boxIdentity(join(dir, "missing.json"), "h".repeat(300)).hostname.length, 253);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
