import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

import { CSP } from "../src/web/http.js";
import { CALLBACK_RATE, FLOW_SCRIPT } from "../src/web/handoff.js";
import { startWeb, type Harness } from "./web-server.js";

// The browser hand-off (test.begin names test.finish, its callback): the begin answer is kept by the web
// server (the browser gets a flow id, never the state); the callback route takes no session, once per flow, five a
// minute, nothing logged, and returns the browser to the extension page that began it.

async function withWeb(work: (h: Harness) => Promise<void>): Promise<void> {
  const h = await startWeb();
  try {
    await work(h);
  } finally {
    await h.stop();
  }
}

async function session(h: Harness): Promise<{ cookie: string }> {
  const cookie = await h.login();
  return { cookie };
}

const STATE = "5a".repeat(32);
const MANIFEST = JSON.stringify({ name: "abox-test", redirect_url: "http://127.0.0.1:1/api/handoff/callback", public: false });

function helperAsBox(h: Harness): void {
  h.helper.answer = (r) => {
    if (r.op === "test.begin") {
      return {
        id: r.id,
        ok: true,
        result: {
          post_url: `https://github.com/settings/apps/new?state=${STATE}`,
          manifest: MANIFEST,
          state: STATE,
          expires_at: new Date(h.clock.now + 15 * 60_000).toISOString(),
          name: "abox-test",
          account: "alice",
          org: false,
        },
      };
    }
    if (r.op === "test.finish") {
      return { id: r.id, ok: true, result: { app_id: 42, slug: "abox-test", login: "abox-test[bot]", install_url: "https://github.com/apps/abox-test/installations/new", sealed: true, repos: true } };
    }
    return { id: r.id, ok: true, result: { op: r.op } };
  };
}

const BACK = "/settings/x/hello";

async function begin(h: Harness, s: { cookie: string }, args: unknown = { name: "abox-test", return_path: BACK }) {
  const res = await h.post("/api/ops/test.begin", args, { cookie: s.cookie });
  assert.equal(res.status, 200, res.text);
  return res;
}

test("begin: the helper is told the page's own origin; the browser gets the flow's id, never the state or the manifest", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    const res = await begin(h, s, { name: "abox-test", return_origin: "http://evil.example:1", return_path: BACK });
    const req = h.helper.requests.at(-1);
    assert.deepEqual(req?.args, { name: "abox-test", return_origin: `http://127.0.0.1:${h.port}` }, "the browser's return_origin is replaced, its return_path kept here");
    const body = res.json();
    assert.match(body.result.flow, /^[0-9a-f]{16}$/);
    assert.deepEqual({ ...body.result, flow: "" }, { flow: "", expires_at: new Date(h.clock.now + 15 * 60_000).toISOString(), name: "abox-test", account: "alice", org: false });
    assert.ok(!res.text.includes(STATE) && !res.text.includes("redirect_url"), "no state, no manifest");

    await begin(h, s, { return_path: BACK });
    const local = await h.post("/api/ops/test.begin", { return_path: BACK }, { cookie: s.cookie, headers: { host: `localhost:${h.port}`, origin: `http://localhost:${h.port}` } });
    assert.equal(local.status, 200, local.text);
    assert.equal((h.helper.requests.at(-1)?.args as Record<string, unknown>).return_origin, `http://localhost:${h.port}`);
    const array = await h.post("/api/ops/test.begin", [1], { cookie: s.cookie });
    assert.equal(array.status, 400);
    const asked = h.helper.requests.length;
    for (const args of [null, {}, { return_path: "/elsewhere" }, { return_path: "//evil.example/settings/x/hello" }, { return_path: "/settings/x/hello/../../api" }, { return_path: "/settings/x/hello?next=//evil" }, { return_path: 1 }]) {
      const refused = await h.post("/api/ops/test.begin", args, { cookie: s.cookie });
      assert.equal(refused.status, 400, `return_path ${JSON.stringify(args)}`);
    }
    assert.equal(h.helper.requests.length, asked, "a refused return_path never reaches the helper");

    h.clock.now += 10 * 60_000 + 1;
    const stale = await h.post("/api/ops/test.begin", {}, { cookie: s.cookie });
    assert.equal(stale.json().error, "fresh_login");
  }));

test("begin: an answer that is not a begun hand-off is a failure, not a flow", () =>
  withWeb(async (h) => {
    const s = await session(h);
    h.helper.answer = (r) => ({ id: r.id, ok: true, result: { post_url: "javascript:alert(1)", manifest: "{}", state: STATE, expires_at: "x", name: "n", org: false } });
    const res = await h.post("/api/ops/test.begin", { return_path: BACK }, { cookie: s.cookie });
    assert.equal(res.status, 502, res.text);
    h.helper.answer = (r) => ({ id: r.id, ok: false, error: { kind: "refused", detail: "the box already acts as a GitHub App" } });
    const refused = await h.post("/api/ops/test.begin", { return_path: BACK }, { cookie: s.cookie });
    assert.deepEqual([refused.status, refused.json().error], [403, "the box already acts as a GitHub App"]);
  }));

test("the form page: the beginning session's only, its own CSP posting to the other site alone, the manifest escaped", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    const flow = (await begin(h, s)).json().result.flow as string;
    const page = await h.get(`/handoff/new?flow=${flow}`, { cookie: s.cookie });
    assert.equal(page.status, 200, page.text);
    assert.equal(page.headers["content-type"], "text/html; charset=utf-8");
    assert.equal(page.headers["cache-control"], "no-store");
    assert.equal(page.headers["content-security-policy"], "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; form-action https://github.com; frame-ancestors 'none'; base-uri 'none'");
    assert.equal(page.headers["x-frame-options"], "DENY");
    assert.ok(page.text.includes(`<form id="manifest-form" method="post" action="https://github.com/settings/apps/new?state=${STATE}">`), page.text);
    assert.ok(page.text.includes(`name="manifest" value="${MANIFEST.replaceAll('"', "&quot;")}"`), "the manifest, escaped");
    assert.ok(page.text.includes('<script src="/handoff/flow.js"></script>') && !/<script>/.test(page.text), "no inline script");
    assert.ok(page.text.includes("<strong>alice</strong>"), "whom to sign in as");

    const other = await session(h);
    for (const [path, cookie] of [
      [`/handoff/new?flow=${flow}`, other.cookie],
      [`/handoff/new?flow=${flow}`, undefined],
      ["/handoff/new?flow=0000000000000000", s.cookie],
      ["/handoff/new?flow=../../etc", s.cookie],
    ] as const) {
      const res = await h.get(path, cookie === undefined ? {} : { cookie });
      assert.equal(res.status, 404, `${path} ${cookie === undefined ? "no session" : ""}`);
      assert.equal(res.headers["content-security-policy"], CSP, "a refusal keeps the page's own CSP");
      assert.ok(!res.text.includes(STATE));
    }
    const script = await h.get("/handoff/flow.js");
    assert.deepEqual([script.status, script.headers["content-type"], script.text], [200, "text/javascript; charset=utf-8", FLOW_SCRIPT]);
    assert.equal((await h.post("/handoff/new", {}, { cookie: s.cookie })).status, 405);

    h.clock.now += 15 * 60_000;
    assert.equal((await h.get(`/handoff/new?flow=${flow}`, { cookie: s.cookie })).status, 404);
  }));

test("the conversion is the callback route's: a browser's POST cannot ask it", () =>
  withWeb(async (h) => {
    const s = await session(h);
    const res = await h.post("/api/ops/test.finish", { code: "c0de", state: STATE }, { cookie: s.cookie });
    assert.equal(res.status, 404);
    assert.deepEqual(h.helper.requests, []);
  }));

test("the callback: no session needed, the flow once, as the session that began it; the page moves on; nothing logged", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    await begin(h, s);
    const loginAt = h.helper.requests.at(-1)?.actor;
    h.clock.now += 12 * 60_000; // later than a fresh login: the state proves the flow
    const res = await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`);
    assert.equal(res.status, 200, res.text);
    assert.equal(res.headers["content-security-policy"], CSP);
    assert.equal(res.headers["referrer-policy"], "no-referrer");
    assert.equal(res.headers["cache-control"], "no-store");
    const convert = h.helper.requests.at(-1);
    assert.equal(convert?.op, "test.finish");
    assert.deepEqual(convert?.args, { code: "c0de", state: STATE });
    assert.deepEqual(convert?.actor, loginAt, "the beginning session, its login time");
    const next = /data-next="\/settings\/x\/hello\?op=([0-9a-f]{16})"/.exec(res.text);
    assert.ok(next, res.text);
    assert.ok(res.text.includes('<script src="/handoff/flow.js"></script>'));

    const polled = await h.get(`/api/ops/${next[1]}`, { cookie: s.cookie });
    assert.equal(polled.json().state, "done", polled.text);
    assert.equal(polled.json().answer.result.slug, "abox-test");
    const other = await session(h);
    assert.equal((await h.get(`/api/ops/${next[1]}`, { cookie: other.cookie })).status, 404);

    const again = await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`);
    assert.equal(again.status, 400);
    assert.ok(again.text.includes("start again from Settings"));
    assert.equal(h.helper.requests.filter((r) => r.op === "test.finish").length, 1);
    assert.equal((await h.send("HEAD", `/api/handoff/callback?code=c0de&state=${STATE}`)).status, 405);

    const logs = JSON.stringify(h.logs);
    assert.ok(!logs.includes(STATE) && !logs.includes("c0de"), "neither the state nor the code is logged");
    assert.ok(h.logs.some((e) => e.msg === "handoff callback" && e.outcome === "finishing"));
  }));

test("the callback refuses what is not the other site's answer to this flow, and serves five a minute", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    await begin(h, s);
    for (const query of ["", "?code=c0de", `?state=${STATE}`, `?code=c0/de&state=${STATE}`, `?code=c0de&state=${STATE.toUpperCase()}`]) {
      const res = await h.get(`/api/handoff/callback${query}`);
      assert.equal(res.status, 400, query);
    }
    for (let i = 0; i < 2; i++) assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${"6".repeat(64)}`)).status, 400);
    const res = await h.get(`/api/handoff/callback?code=c0de&state=${"6".repeat(64)}`);
    assert.equal(res.status, 429, "the sixth this minute");
    assert.equal(CALLBACK_RATE, 5);
    h.clock.now += 60_000;
    const wrong = await h.get(`/api/handoff/callback?code=c0de&state=${"6".repeat(64)}`);
    assert.equal(wrong.status, 400, "another state");
    assert.ok(!h.helper.requests.some((r) => r.op === "test.finish"), "nothing reached the helper");
    const ok = await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`);
    assert.equal(ok.status, 200, ok.text);
  }));

test("callbacks of other states never use up the pending flow's own five a minute", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    await begin(h, s);
    // the global limit is five junk answers; a flow's own state has its own five
    for (let i = 0; i < CALLBACK_RATE; i++) assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${"6".repeat(64)}`)).status, 400);
    assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${"7".repeat(64)}`)).status, 429);
    for (let i = 0; i < CALLBACK_RATE - 1; i++) assert.equal((await h.get(`/api/handoff/callback?code=c0/de&state=${STATE}`)).status, 400);
    const ok = await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`);
    assert.equal(ok.status, 200, ok.text);
    assert.equal(h.helper.requests.filter((r) => r.op === "test.finish").length, 1);
  }));

test("the pending flow's own limit is five a minute too", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    await begin(h, s);
    for (let i = 0; i < CALLBACK_RATE; i++) assert.equal((await h.get(`/api/handoff/callback?code=c0/de&state=${STATE}`)).status, 400);
    assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`)).status, 429, "the flow's sixth this minute");
    assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${"6".repeat(64)}`)).status, 400);
    h.clock.now += 60_000;
    assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`)).status, 200);
  }));

test("a begin replaces the flow before it; an expired flow takes no callback", () =>
  withWeb(async (h) => {
    helperAsBox(h);
    const s = await session(h);
    const first = (await begin(h, s)).json().result.flow as string;
    const second = (await begin(h, s)).json().result.flow as string;
    assert.notEqual(first, second);
    assert.equal((await h.get(`/handoff/new?flow=${first}`, { cookie: s.cookie })).status, 404);
    assert.equal((await h.get(`/handoff/new?flow=${second}`, { cookie: s.cookie })).status, 200);
    h.clock.now += 15 * 60_000;
    assert.equal((await h.get(`/api/handoff/callback?code=c0de&state=${STATE}`)).status, 400);
  }));

test("the core's web server names no code host: runner/src/web is free of the word github (ops.ts is the catalog's)", () => {
  const dir = fileURLToPath(new URL("../src/web/", import.meta.url));
  const named = readdirSync(dir, { recursive: true, encoding: "utf8" })
    .filter((name) => name !== "ops.ts")
    .filter((name) => /github/i.test(name) || (statSync(join(dir, name)).isFile() && /github/i.test(readFileSync(join(dir, name), "utf8"))));
  assert.deepEqual(named, []);
});
