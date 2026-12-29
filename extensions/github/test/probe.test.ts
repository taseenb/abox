// The github extension's one credential probe (extensions/github/src/auth/probe.ts), which the ops and the doctor's
// `github credential` row read: a classic token with and without `repo`, a fine-grained token (no scopes header:
// accepted), GitHub's 401, no answer and the expiry header, on a fake GitHub API on this machine.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import { probeToken } from "../src/auth/probe.ts";
import { PatReads } from "../src/host/host.ts";
import { Budget } from "../src/host/reads.ts";
import type { ApiAnswer } from "../src/api/types.ts";
import { testOp, type OpContext } from "../src/ops/ops.ts";

const TOKEN = "ghp_" + "a".repeat(36);

/** A `GET /user` that answers `status` with `headers` for the token, 401 for any other. */
async function fakeUser(t: TestContext, headers: Record<string, string>, status = 200): Promise<string> {
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const mine = req.headers.authorization === `Bearer ${TOKEN}`;
      res.writeHead(mine ? status : 401, { "Content-Type": "application/json", ...(mine ? headers : {}) });
      res.end(JSON.stringify(mine && status === 200 ? { login: "octo" } : { message: "Bad credentials" }));
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

test("the token probe: classic with repo, classic without, fine-grained, 401, no answer, the expiry header", async (t) => {
  const classic = await probeToken(TOKEN, await fakeUser(t, { "X-OAuth-Scopes": "repo, workflow" }));
  assert.deepEqual(classic, { ok: true, error: "", login: "octo", scopes: ["repo", "workflow"], expires: "" });
  const narrow = await probeToken(TOKEN, await fakeUser(t, { "X-OAuth-Scopes": "public_repo, repo:status" }));
  assert.deepEqual(narrow, { ok: false, error: "the token has no repo scope", login: "octo", scopes: ["public_repo", "repo:status"], expires: "" });
  const fine = await probeToken(TOKEN, await fakeUser(t, { "GitHub-Authentication-Token-Expiration": "2030-01-01 00:00:00 UTC" }));
  assert.deepEqual(fine, { ok: true, error: "", login: "octo", scopes: null, expires: "2030-01-01 00:00:00 UTC" }, "a fine-grained token names no scopes");
  const rejected = await probeToken("ghp_wrong", await fakeUser(t, {}));
  assert.deepEqual([rejected.ok, rejected.error, rejected.login], [false, "GitHub rejected the token (HTTP 401)", ""]);
  const down = await probeToken(TOKEN, await fakeUser(t, {}, 502));
  assert.deepEqual([down.ok, down.error], [false, "GitHub answered HTTP 502"]);
  const none = await probeToken(TOKEN, "http://127.0.0.1:1");
  assert.deepEqual([none.ok, none.error], [false, "no answer from GitHub"]);
});

test("the ops read the probe: a fine-grained token passes `test`, a classic one without repo is refused", async (t) => {
  const context = (api: string): OpContext => ({ api, credential: (name) => (name === "github_token" ? TOKEN : null), host: "my-box" });
  const fine = await testOp({ args: { which: "token" }, options: {}, box: {} }, context(await fakeUser(t, {})));
  assert.deepEqual(fine.result.token, { ok: true, login: "octo", kind: "fine-grained", scopes: null, expires: null });
  assert.equal(fine.result.ok, true);
  const narrow = await testOp({ args: { which: "token" }, options: {}, box: {} }, context(await fakeUser(t, { "X-OAuth-Scopes": "public_repo" })));
  assert.deepEqual(narrow.result.token, { ok: false, login: "octo", kind: "classic", scopes: ["public_repo"], expires: null, error: "the token has no repo scope",
    warning: `the classic token has scopes abox does not need: public_repo. Use a token with the repo scope only, or a fine-grained token` });
  assert.equal(narrow.result.ok, false);
});

test("the doctor's `github credential` row passes a fine-grained token and fails a classic one without repo", async () => {
  const user = (headers: Record<string, string>): ApiAnswer => ({ ok: true, status: 200, headers: new Headers(headers), text: '{"login":"octo"}', detail: "" });
  const rows = async (answer: ApiAnswer) => {
    const gh = { apiAnswer: async (_repo: string | null, path: string): Promise<ApiAnswer> => (path === "user" ? answer : { ok: true, status: 200, headers: new Headers(), text: "[]", detail: "" }) };
    return new PatReads(gh).checks([], [], new Budget(10_000));
  };
  assert.deepEqual((await rows(user({})))[0], { name: "github credential", level: "ok", text: "sealed; fine-grained token accepted (login octo)", about: "credential" });
  assert.deepEqual((await rows(user({ "X-OAuth-Scopes": "repo" })))[0], { name: "github credential", level: "ok", text: "sealed; classic token accepted (login octo)", about: "credential" });
  const refused = (await rows(user({ "X-OAuth-Scopes": "public_repo" })))[0];
  assert.equal(refused?.level, "fail");
  assert.equal(refused?.name, "github credential");
});

// the token's kind named; a classic token's scopes beyond repo (and workflow, the App's optional
// workflows: write) are a warning with the fix
test("the token's kind in the doctor's rows and in `test`: classic with repo only, classic with admin:org, fine-grained", async (t) => {
  const user = (headers: Record<string, string>): ApiAnswer => ({ ok: true, status: 200, headers: new Headers(headers), text: '{"login":"octo"}', detail: "" });
  const rows = async (answer: ApiAnswer) => {
    const gh = { apiAnswer: async (_repo: string | null, path: string): Promise<ApiAnswer> => (path === "user" ? answer : { ok: true, status: 200, headers: new Headers(), text: "[]", detail: "" }) };
    return (await new PatReads(gh).checks([], [], new Budget(10_000))).filter((row) => row.name.startsWith("github "));
  };
  const scopesRow = (extra: string) => ({ name: "github token scopes", level: "warn",
    text: `the classic token has scopes abox does not need: ${extra}. Use a token with the repo scope only, or a fine-grained token` });
  assert.deepEqual(await rows(user({ "X-OAuth-Scopes": "repo" })), [{ name: "github credential", level: "ok", text: "sealed; classic token accepted (login octo)", about: "credential" }]);
  assert.deepEqual(await rows(user({ "X-OAuth-Scopes": "repo, workflow" })), [{ name: "github credential", level: "ok", text: "sealed; classic token accepted (login octo)", about: "credential" }]);
  assert.deepEqual(await rows(user({ "X-OAuth-Scopes": "repo, admin:org" })), [
    { name: "github credential", level: "ok", text: "sealed; classic token accepted (login octo)", about: "credential" }, scopesRow("admin:org")]);
  assert.deepEqual(await rows(user({})), [{ name: "github credential", level: "ok", text: "sealed; fine-grained token accepted (login octo)", about: "credential" }]);
  const context = (api: string): OpContext => ({ api, credential: (name) => (name === "github_token" ? TOKEN : null), host: "my-box" });
  const tested = async (headers: Record<string, string>) =>
    (await testOp({ args: {}, options: { auth: "token" }, box: {} }, context(await fakeUser(t, headers)))).result.token as Record<string, unknown>;
  const classic = await tested({ "X-OAuth-Scopes": "repo" });
  assert.deepEqual([classic.ok, classic.kind, classic.warning], [true, "classic", undefined]);
  const broad = await tested({ "X-OAuth-Scopes": "repo, admin:org" });
  assert.deepEqual([broad.ok, broad.kind, broad.warning], [true, "classic", scopesRow("admin:org").text]);
  const fine = await tested({});
  assert.deepEqual([fine.ok, fine.kind, fine.warning], [true, "fine-grained", undefined]);
});
