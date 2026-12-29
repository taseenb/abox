import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { test } from "node:test";

import { extOpsOf, pageMayAsk, pagesOf } from "../src/extensions.js";
import { startWeb, type Harness } from "./web-server.js";

// The allow-list is the core's static rows plus the engine-written ext-ops.json;
// a page asks only its own extension's declared ops and the core's (the broker names the page: X-Abox-Page). Another
// extension's op, an undeclared one, a callback: refused at POST /api/ops (and the summary the broker reads leaves another
// extension's out). The admin tree's harness's page (the summary's page.harness) may also write the box's harness's admin
// tree (harness.files_*, the ops marked harness), which any other page may not; a release harness's page
// (page.own_harness) reads its own harness's sign-in (harness.signin). An extension op's hand-off keeps its fields and keep; the callback gets {code, kept}, never the state.

const ROWS = {
  "optest.echo": { write: false, sensitive: false, timeout_s: 10 },
  "optest.seal": { write: true, sensitive: true, timeout_s: 60 },
  "optest.begin": { write: true, sensitive: false, timeout_s: 60, handoff: "optest.finish" },
  "optest.finish": { write: true, sensitive: false, timeout_s: 60, callback: true },
  "other.echo": { write: false, sensitive: false, timeout_s: 10 },
  "auth.status": { write: true, sensitive: false, timeout_s: 1 },
  "optest.cross": { write: true, sensitive: false, timeout_s: 60, handoff: "other.echo" },
};

async function withWeb(work: (h: Harness) => Promise<void>): Promise<void> {
  const h = await startWeb({ extOps: true });
  try {
    writeFileSync(h.extOpsPath, JSON.stringify(ROWS));
    writeFileSync(
      h.extensionsPath,
      JSON.stringify({
        extensions: {
          optest: { version: "1.0.0", options: {}, page: { title: "Op test", ops: ["optest.echo", "optest.begin", "optest.finish", "other.echo", "auth.status", "ext.status", "prompts.write", "provider.login", "harness.files_write", "abox.ask_stream", "harness.signin"] } },
          other: { version: "1.0.0", options: {} },
          hrn: { version: "1.0.0", options: {}, page: { title: "A harness", ops: ["harness.files_list", "harness.files_write"], harness: true, own_harness: true } },
          // Claude's page as the engine writes it: a release harness's (own_harness) with no admin tree (no harness bit)
          sub: { version: "1.0.0", options: {}, page: { title: "A subscription", ops: ["provider.login", "harness.signin", "provider.logout", "harness.files_write"], own_harness: true, subscription: "anthropic" } },
          // the admin tree's bit alone reads no sign-in (the two rights are apart)
          tree: { version: "1.0.0", options: {}, page: { title: "A tree only", ops: ["harness.signin"], harness: true } },
          bad: { version: "1.0.0", options: {}, page: { title: "A bad one", ops: ["provider.login"], subscription: "Not A Provider!" } },
        },
        memory: false,
      }),
    );
    await work(h);
  } finally {
    await h.stop();
  }
}

async function session(h: Harness): Promise<{ cookie: string }> {
  const cookie = await h.login();
  return { cookie };
}

test("a page's own op: its extension's whole id before the dot (a dashed id's too), never another id it begins", () => {
  assert.equal(pageMayAsk("page-op", "page-op.run"), true);
  assert.equal(pageMayAsk("optest", "optest-two.echo"), false);
  assert.equal(pageMayAsk("optest", "optestx.echo"), false);
  assert.equal(pageMayAsk("page", "page-op.run"), false);
});

test("the rows: an extension's ops only, never one of a core namespace, a hand-off naming its own extension's op", () => {
  const h = { path: "" };
  void h;
  // read through the same function the server uses
  const dir = process.env.TMPDIR ?? "/tmp";
  const path = `${dir}/abox-ext-ops-${process.pid}.json`;
  writeFileSync(path, JSON.stringify(ROWS));
  const rows = extOpsOf(path);
  assert.deepEqual(Object.keys(rows).sort(), ["optest.begin", "optest.echo", "optest.finish", "optest.seal", "other.echo"]);
  assert.equal(rows["auth.status"], undefined, "a core namespace's row is never an extension's");
  assert.equal(rows["optest.cross"], undefined, "a hand-off's callback is its own extension's");
  assert.deepEqual(extOpsOf(`${path}.missing`), {});
});

test("POST /api/ops: an extension's declared op is asked; an undeclared one and a callback are not", () =>
  withWeb(async (h) => {
    const s = await session(h);
    const ok = await h.post("/api/ops/optest.echo", { word: "hi" }, { cookie: s.cookie });
    assert.equal(ok.status, 200, ok.text);
    assert.equal(h.helper.requests.at(-1)?.op, "optest.echo");
    for (const op of ["optest.nope", "optest.finish", "nope.echo"]) {
      const asked = h.helper.requests.length;
      const res = await h.post(`/api/ops/${op}`, {}, { cookie: s.cookie });
      assert.equal(res.status, 404, `${op}: ${res.text}`);
      assert.equal(h.helper.requests.length, asked, `${op} never reaches the helper`);
    }
    // the file is read at each request: an extension removed takes its ops with it, no restart
    writeFileSync(h.extOpsPath, JSON.stringify({}));
    const gone = await h.post("/api/ops/optest.echo", {}, { cookie: s.cookie });
    assert.equal(gone.status, 404);
  }));

test("a page asks its own extension's declared ops and the core's reads; never another extension's, a core write or an undeclared one; a harness's page writes its admin tree", () =>
  withWeb(async (h) => {
    const s = await session(h);
    const asPage = (page: string) => ({ cookie: s.cookie, headers: { "x-abox-page": page } });
    assert.equal((await h.post("/api/ops/optest.echo", {}, asPage("optest"))).status, 200);
    assert.equal((await h.post("/api/ops/ext.status", { id: "optest" }, asPage("optest"))).status, 200);
    const asked = h.helper.requests.length;
    for (const [op, page, why] of [
      ["other.echo", "optest", "another extension's"],
      ["optest.seal", "optest", "does not declare"],
      ["optest.echo", "other", "another extension's"],
      ["auth.status", "other", "does not declare"],
      ["optest.echo", "Not An Id", "not a page's id"],
      ["prompts.write", "optest", "reads only"],
      ["provider.login", "optest", "reads only"],
      ["harness.files_write", "optest", "reads only"],
      ["harness.files_write", "sub", "reads only"],
    ] as const) {
      const res = await h.post(`/api/ops/${op}`, {}, asPage(page));
      assert.equal(res.status, 403, `${op} from ${page}: ${res.text}`);
      assert.match(res.text, new RegExp(why));
    }
    assert.equal((await h.post("/api/ops/optest.finish", {}, asPage("optest"))).status, 404, "a callback is the server's own");
    assert.equal(h.helper.requests.length, asked, "no refused request reaches the helper");
    // the summary the broker reads leaves another extension's op out of the page's list
    assert.deepEqual(pagesOf(h.extensionsPath).find((p) => p.id === "optest")?.ops, ["optest.echo", "optest.begin", "optest.finish", "auth.status", "ext.status"]);
    // a harness's page: the admin tree's write too
    assert.deepEqual(pagesOf(h.extensionsPath).find((p) => p.id === "hrn")?.ops, ["harness.files_list", "harness.files_write"]);
    const written = await h.post("/api/ops/harness.files_write", { kind: "agent", name: "x", text: "", step: "plan" }, asPage("hrn"));
    assert.notEqual(written.status, 403, written.text);
    assert.equal(h.helper.requests.at(-1)?.op, "harness.files_write");
  }));

test("a harness's page seals its own subscription provider's key, and no other; any other page none", () =>
  withWeb(async (h) => {
    const s = await session(h);
    const asPage = (page: string) => ({ cookie: s.cookie, headers: { "x-abox-page": page } });
    // the summary's subscription lets provider.login through, and nothing else of the writes (no admin tree's either)
    assert.deepEqual(pagesOf(h.extensionsPath).find((p) => p.id === "sub")?.ops, ["provider.login", "harness.signin"]);
    assert.equal(pagesOf(h.extensionsPath).find((p) => p.id === "sub")?.subscription, "anthropic");
    assert.deepEqual(pagesOf(h.extensionsPath).find((p) => p.id === "bad")?.ops, [], "a subscription that is no provider's id is none");
    const sealed = await h.post("/api/ops/provider.login", { id: "anthropic", key: "k", test: false }, asPage("sub"));
    assert.notEqual(sealed.status, 403, sealed.text);
    assert.equal(h.helper.requests.at(-1)?.op, "provider.login");
    const asked = h.helper.requests.length;
    for (const [args, page, why] of [
      [{ id: "openai", key: "k" }, "sub", "only its own provider's key \\(anthropic\\)"],
      [{ key: "k" }, "sub", "only its own provider's key"],
      [[], "sub", "only its own provider's key"],
      [{ id: "anthropic", key: "k" }, "hrn", "reads only"],
      [{ id: "anthropic", key: "k" }, "optest", "reads only"],
      [{ id: "anthropic", key: "k" }, "bad", "reads only"],
    ] as const) {
      const res = await h.post("/api/ops/provider.login", args, asPage(page));
      assert.equal(res.status, 403, `${JSON.stringify(args)} from ${page}: ${res.text}`);
      assert.match(res.text, new RegExp(why));
    }
    assert.equal((await h.post("/api/ops/provider.logout", { id: "anthropic" }, asPage("sub"))).status, 403, "only provider.login");
    assert.equal(h.helper.requests.length, asked, "no refused request reaches the helper");
    // the UI's own request (no page) is not held to a provider
    assert.notEqual((await h.post("/api/ops/provider.login", { id: "openai", key: "k" }, { cookie: s.cookie })).status, 403);
  }));

test("a harness's page reads its own harness's sign-in, and no other's; any other page none", () =>
  withWeb(async (h) => {
    const s = await session(h);
    const asPage = (page: string) => ({ cookie: s.cookie, headers: { "x-abox-page": page } });
    assert.ok(!pagesOf(h.extensionsPath).find((p) => p.id === "optest")?.ops.includes("harness.signin"), "a page that is no harness's never lists it");
    assert.deepEqual(pagesOf(h.extensionsPath).find((p) => p.id === "tree")?.ops, [], "the admin tree's bit alone lists no sign-in");
    // Claude's page (no admin tree) reads its own sign-in
    assert.equal(pageMayAsk("sub", "harness.signin", { own_harness: true }), true);
    assert.equal(pageMayAsk("sub", "harness.signin", { harness: true }), false);
    const own = await h.post("/api/ops/harness.signin", { id: "sub" }, asPage("sub"));
    assert.notEqual(own.status, 403, own.text);
    assert.equal(h.helper.requests.at(-1)?.op, "harness.signin");
    const asked = h.helper.requests.length;
    for (const [args, page, why] of [
      [{ id: "other" }, "sub", "Only a harness's own page can read its sign-in."],
      [{}, "sub", "Only a harness's own page can read its sign-in."],
      [[], "sub", "Only a harness's own page can read its sign-in."],
      [{ id: "optest" }, "optest", "Only a harness's own page can read its sign-in."],
      [{ id: "hrn" }, "hrn", "does not declare"],
      [{ id: "tree" }, "tree", "Only a harness's own page can read its sign-in."],
    ] as const) {
      const res = await h.post("/api/ops/harness.signin", args, asPage(page));
      assert.equal(res.status, 403, `${JSON.stringify(args)} from ${page}: ${res.text}`);
      assert.match(res.text, new RegExp(why));
    }
    assert.equal(h.helper.requests.length, asked, "no refused request reaches the helper");
    // the UI's own request (no page) reads any harness's
    assert.notEqual((await h.post("/api/ops/harness.signin", { id: "other" }, { cookie: s.cookie })).status, 403);
  }));

const STATE = "7c".repeat(32);

test("an extension op's hand-off: its fields in the form, keep kept here, the callback gets {code, kept} and never the state", () =>
  withWeb(async (h) => {
    h.helper.answer = (r) => {
      if (r.op === "optest.begin") {
        return {
          id: r.id,
          ok: true,
          result: {
            post_url: `https://forms.example/new?x=1&state=${STATE}`,
            fields: { manifest: '{"a":"<b>"}', extra: "1" },
            keep: { owner: "acme" },
            state: STATE,
            expires_at: new Date(h.clock.now + 15 * 60_000).toISOString(),
          },
        };
      }
      return { id: r.id, ok: true, result: { done: true } };
    };
    const s = await session(h);
    const begun = await h.post("/api/ops/optest.begin", { return_path: "/settings/x/optest" }, { cookie: s.cookie, headers: { "x-abox-page": "optest" } });
    assert.equal(begun.status, 200, begun.text);
    assert.equal((h.helper.requests.at(-1)?.args as Record<string, unknown>).return_origin, `http://127.0.0.1:${h.port}`);
    assert.ok(!begun.text.includes(STATE) && !begun.text.includes("acme") && !begun.text.includes("manifest"), begun.text);
    const flow = begun.json().result.flow as string;
    const page = await h.get(`/handoff/new?flow=${flow}`, { cookie: s.cookie });
    assert.equal(page.status, 200, page.text);
    assert.match(String(page.headers["content-security-policy"] ?? ""), /form-action https:\/\/forms\.example;/);
    assert.ok(page.text.includes('name="manifest" value="{&quot;a&quot;:&quot;&lt;b&gt;&quot;}"') && page.text.includes('name="extra" value="1"'), page.text);
    assert.ok(!page.text.includes("acme"), "keep never reaches the browser");
    const back = await h.get(`/api/handoff/callback?code=abc&state=${STATE}`);
    assert.equal(back.status, 200, back.text);
    const cb = h.helper.requests.at(-1);
    assert.equal(cb?.op, "optest.finish");
    assert.deepEqual(cb?.args, { code: "abc", kept: { owner: "acme" } });
  }));

test("an extension op's begin with a state of its own, or keep over 4 KiB, is no hand-off", () =>
  withWeb(async (h) => {
    const s = await session(h);
    for (const result of [
      { post_url: `https://forms.example/new?state=${"00".repeat(32)}`, fields: {}, state: STATE, expires_at: "x" },
      { post_url: `https://forms.example/new?state=${STATE}`, fields: {}, keep: { k: "x".repeat(4100) }, state: STATE, expires_at: "x" },
      { post_url: `https://forms.example/new?state=${STATE}`, fields: { "bad name": "v" }, state: STATE, expires_at: "x" },
    ]) {
      h.helper.answer = (r) => ({ id: r.id, ok: true, result });
      const res = await h.post("/api/ops/optest.begin", { return_path: "/settings/x/optest" }, { cookie: s.cookie });
      assert.equal(res.status, 502, res.text);
    }
  }));

test("an extension op's refused begin ({error}, no hand-off) reaches its page as the op's answer, with no flow", () =>
  withWeb(async (h) => {
    const s = await session(h);
    h.helper.answer = (r) => ({ id: r.id, ok: true, result: { error: "the box already acts as a GitHub App" } });
    const res = await h.post("/api/ops/optest.begin", { return_path: "/settings/x/optest" }, { cookie: s.cookie });
    assert.equal(res.status, 200, res.text);
    assert.deepEqual(res.json().result, { error: "the box already acts as a GitHub App" });
  }));
