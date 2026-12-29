// The github extension's admin operations (extensions/github/src/ops/ops.ts, the entry main.ts's ops) on a fake GitHub
// API on this machine: each op's answer (what it seals and sets, its refusals as result.error with nothing sealed).
import type { BoxFacts, OpRequest } from "abox:ext";
import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { test, type TestContext } from "node:test";

import {
  APP_KEY,
  TOKEN,
  apiOf,
  appStatus,
  setApp,
  setToken,
  status,
  testOp,
  use,
  type OpContext,
} from "../src/ops/ops.ts";
import { appBegin, appConvert } from "../src/ops/create-app.ts";
import { HINTS } from "../src/auth/hints.ts";

const pem = generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" }).toString();
const GOOD_TOKEN = "ghp_" + "a".repeat(36);
const PERMS = { metadata: "read", contents: "write", issues: "write", pull_requests: "write" };

interface Fake {
  url: string;
  asked: string[];
}

/** GitHub's API: the token's user, the App (id 42) and one installation of acme with acme/web, a manifest code `c0de`. */
const DOWN_TOKEN = "ghp_" + "5".repeat(36);
const LIMITED_TOKEN = "ghp_" + "4".repeat(36);

/** GitHub's 401 for the JWT of a box whose clock is wrong. */
const LATE = "'Expiration time' claim ('exp') is too far in the future";

async function fakeGitHub(t: TestContext, options: { owner?: string; perms?: Record<string, string>; rejectKey?: boolean; rejectSays?: string } = {}): Promise<Fake> {
  const asked: string[] = [];
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const at = `${req.method} ${req.url}`;
      asked.push(at);
      const auth = String(req.headers.authorization ?? "");
      const send = (code: number, body: unknown, headers: Record<string, string> = {}): void => {
        res.writeHead(code, { "Content-Type": "application/json", ...headers });
        res.end(JSON.stringify(body));
      };
      if (at === "GET /user") {
        // GitHub's outage and its rate limit, by the token asked with
        if (auth === `Bearer ${DOWN_TOKEN}`) return send(503, { message: "Service Unavailable" });
        if (auth === `Bearer ${LIMITED_TOKEN}`) return send(403, { message: "API rate limit exceeded for user ID 1." }, { "x-ratelimit-remaining": "0" });
        return auth === `Bearer ${GOOD_TOKEN}` ? send(200, { login: "octo" }, { "X-OAuth-Scopes": "repo, workflow" }) : send(401, { message: "Bad credentials" });
      }
      if (at === "GET /app") return auth.split(".").length === 3 && options.rejectKey !== true ? send(200, { id: 42, slug: "abox-box", name: "abox-box", permissions: options.perms ?? PERMS }) : send(401, options.rejectSays === undefined ? {} : { message: options.rejectSays });
      if (at.startsWith("GET /app/installations")) return send(200, [{ id: 7, account: { login: "acme", type: "Organization" }, permissions: PERMS }]);
      if (at === "POST /app/installations/7/access_tokens") return send(201, { token: "ghs_" + "b".repeat(36), expires_at: "2030-01-01T00:00:00Z" });
      if (at.startsWith("GET /installation/repositories")) return send(200, { repositories: [{ full_name: "acme/web", default_branch: "main", private: false }] });
      if (at === "POST /app-manifests/c0de/conversions") {
        return send(201, { id: 42, slug: "abox-box", html_url: "https://github.com/apps/abox-box", owner: { login: options.owner ?? "acme" }, pem });
      }
      send(404, { message: "Not Found" });
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, asked };
}

// the op's name only labels the call: the request abox:ext gives an op has none
const request = (_op: string, args: Record<string, unknown> = {}, options: Record<string, unknown> = {}, box: BoxFacts = {}): OpRequest =>
  ({ args, options, box });
const context = (api: string, sealed: Record<string, string> = {}): OpContext => ({ api, credential: (name) => sealed[name] ?? null, host: "my-box" });
const appKey = `app_id=42\n${pem.trim()}\n`;

test("set_token: a token GitHub accepts is sealed, auth token only when asked; a rejected one seals nothing", async (t) => {
  const gh = await fakeGitHub(t);
  const used = await setToken(request("set_token", { token: GOOD_TOKEN, use: true }), context(gh.url));
  assert.deepEqual(used.seal, { [TOKEN]: GOOD_TOKEN });
  assert.deepEqual(used.set, { auth: "token" });
  assert.equal(used.result.login, "octo");
  const kept = await setToken(request("set_token", { token: GOOD_TOKEN }), context(gh.url));
  assert.equal(kept.set, undefined);
  const bad = await setToken(request("set_token", { token: "ghp_wrong" }), context(gh.url));
  assert.equal(bad.seal, undefined);
  assert.match(String(bad.result.error), /rejected the token/);
  assert.doesNotMatch(JSON.stringify(bad), /ghp_wrong/);
});

test("set_app: the id and key sealed as app_id=N then the key, auth app; a key of another App or lacking permissions refused", async (t) => {
  const gh = await fakeGitHub(t);
  const ok = await setApp(request("set_app", { app_id: "42", key: pem }), context(gh.url));
  assert.deepEqual(ok.seal, { [APP_KEY]: appKey });
  assert.deepEqual(ok.set, { auth: "app" });
  assert.doesNotMatch(JSON.stringify(ok.result), /PRIVATE KEY/);
  const other = await setApp(request("set_app", { app_id: "43", key: pem }), context(gh.url));
  assert.equal(other.seal, undefined);
  assert.match(String(other.result.error), /not 43/);
  const notPem = await setApp(request("set_app", { app_id: "42", key: "nope" }), context(gh.url));
  assert.equal(notPem.seal, undefined);
  const weak = await fakeGitHub(t, { perms: { metadata: "read" } });
  const lacking = await setApp(request("set_app", { app_id: "42", key: pem }), context(weak.url));
  assert.equal(lacking.seal, undefined);
  assert.match(String(lacking.result.error), /contents, issues, pull_requests/);
});

// use tests the credential with GitHub first, and refuses one GitHub rejects with the table's hint
test("use: a credential GitHub accepts is switched to; a rejected one, or none, is refused with the table's hint", async (t) => {
  const gh = await fakeGitHub(t);
  const token = await use(request("use", { mode: "token" }), context(gh.url, { [TOKEN]: GOOD_TOKEN }));
  assert.deepEqual([token.set, token.result.login], [{ auth: "token" }, "octo"]);
  const app = await use(request("use", { mode: "app" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual(app.set, { auth: "app" });
  const badToken = await use(request("use", { mode: "token" }), context(gh.url, { [TOKEN]: "ghp_" + "b".repeat(36) }));
  assert.equal(badToken.set, undefined);
  assert.ok(String(badToken.result.error).endsWith(HINTS.tokenRejected), String(badToken.result.error));
  // GitHub's outage, its rate limit or its silence is not a rejected token: no hint to replace it
  for (const [api, value, said] of [[gh.url, DOWN_TOKEN, "GitHub answered HTTP 503"], [gh.url, LIMITED_TOKEN, "GitHub rate-limited the token (HTTP 403)"],
    ["http://127.0.0.1:1", GOOD_TOKEN, "no answer from GitHub"]] as const) {
    const unanswered = await use(request("use", { mode: "token" }), context(api, { [TOKEN]: value }));
    assert.deepEqual([unanswered.set, unanswered.result.error], [undefined, `the box was not switched to the token: ${said}.`]);
  }
  const rejecting = await fakeGitHub(t, { rejectKey: true });
  const badKey = await use(request("use", { mode: "app" }), context(rejecting.url, { [APP_KEY]: appKey }));
  assert.equal(badKey.set, undefined);
  assert.ok(String(badKey.result.error).endsWith(HINTS.appKeyRejected), String(badKey.result.error));
  // a wrong clock is not a refused key
  const late = await fakeGitHub(t, { rejectKey: true, rejectSays: LATE });
  const lateKey = await use(request("use", { mode: "app" }), context(late.url, { [APP_KEY]: appKey }));
  assert.ok(String(lateKey.result.error).endsWith(HINTS.clock), String(lateKey.result.error));
  for (const answer of [await setApp(request("set_app", { app_id: "42", key: appKey.slice(appKey.indexOf("-----")) }), context(late.url)),
    await appStatus(request("app_status", {}), context(late.url, { [APP_KEY]: appKey }))]) {
    assert.ok(String(answer.result.error).endsWith(HINTS.clock), String(answer.result.error));
  }
  const unread = await use(request("use", { mode: "app" }), context(gh.url, { [APP_KEY]: "app_id=42\nnope\n" }));
  assert.ok(String(unread.result.error).endsWith(HINTS.appKeyUnread), String(unread.result.error));
  const noKey = await use(request("use", { mode: "app" }), context(gh.url, { [TOKEN]: GOOD_TOKEN }));
  assert.deepEqual([noKey.set, noKey.result.error], [undefined, HINTS.useNoAppKey]);
  const noToken = await use(request("use", { mode: "token" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual([noToken.set, noToken.result.error], [undefined, "The box has no token to switch to. Run sudo abox github token to add one."]);
});

// The installer does not seal a credential whose test says `rejected`: only GitHub's refusal of it, or a key that does
// not read, says so.
test("test: a credential is `rejected` only when GitHub refuses it or it does not read", async (t) => {
  const gh = await fakeGitHub(t);
  const rejecting = await fakeGitHub(t, { rejectKey: true });
  const late = await fakeGitHub(t, { rejectKey: true, rejectSays: LATE });
  const weak = await fakeGitHub(t, { perms: { metadata: "read" } });
  const one = async (kind: "token" | "app", api: string, value: string): Promise<unknown[]> => {
    const { result } = await testOp(request("test", {}, { auth: kind }), context(api, { [kind === "token" ? TOKEN : APP_KEY]: value }));
    return [result.ok, (result[kind] as { rejected?: boolean }).rejected];
  };
  assert.deepEqual(await one("token", gh.url, GOOD_TOKEN), [true, undefined]);
  assert.deepEqual(await one("token", gh.url, "ghp_wrong"), [false, true]);
  assert.deepEqual(await one("token", gh.url, DOWN_TOKEN), [false, undefined]);
  assert.deepEqual(await one("token", gh.url, LIMITED_TOKEN), [false, undefined]);
  assert.deepEqual(await one("app", gh.url, appKey), [true, undefined]);
  assert.deepEqual(await one("app", rejecting.url, appKey), [false, true]);
  assert.deepEqual(await one("app", gh.url, "app_id=42\nnope\n"), [false, true]);
  assert.deepEqual(await one("app", gh.url, appKey.replace("42", "43")), [false, true]);
  assert.deepEqual(await one("app", late.url, appKey), [false, undefined], "the box's clock is not the key's fault");
  assert.deepEqual(await one("app", weak.url, appKey), [false, undefined], "a missing permission is granted on GitHub");
  assert.deepEqual(await one("app", "http://127.0.0.1:1", appKey), [false, undefined]);
});

test("the hint table: every hint names an abox github command or timedatectl, and no file of the extension names a command that is not there", () => {
  for (const [name, hint] of Object.entries(HINTS)) {
    assert.match(hint, /sudo abox github( (setup|app|token))?\b|timedatectl/, name);
    assert.doesNotMatch(hint, /auth set|ext op github set_|personal access token/, name);
  }
  const root = join(import.meta.dirname, "..");
  const files = ["extension.json", ...["auth", "http", "host", "ops", "api"].flatMap((dir) =>
    readdirSync(join(root, "src", dir)).filter((f) => f.endsWith(".ts")).map((f) => join("src", dir, f)))];
  for (const file of files) {
    assert.doesNotMatch(readFileSync(join(root, file), "utf8"), /auth set github_|ext op github set_|github set_(token|app)\)/, file);
  }
  assert.doesNotMatch(readFileSync(join(root, "extension.json"), "utf8"), /personal access token/i);
});

test("status and test: the sealed state, the login of the mode in use, each probe", async (t) => {
  const gh = await fakeGitHub(t);
  const sealed = { [TOKEN]: GOOD_TOKEN, [APP_KEY]: appKey };
  const app = await status(request("status", {}, { auth: "app" }), context(gh.url, sealed));
  assert.deepEqual(app.result.sealed, { [TOKEN]: true, [APP_KEY]: true });
  assert.equal(app.result.login, "abox-box[bot]");
  const token = await status(request("status", {}, { auth: "token" }), context(gh.url, { [TOKEN]: GOOD_TOKEN }));
  assert.equal(token.result.login, "octo");
  // the App's permissions from the box (permissions.json), for abox github setup's registration link
  assert.deepEqual(token.result.permissions, { required: PERMS, optional: { workflows: "write" } });
  const both = await testOp(request("test"), context(gh.url, sealed));
  assert.equal((both.result.token as { ok: boolean }).ok, true);
  assert.equal(both.result.ok, true);
  assert.deepEqual((both.result.app as { installations: unknown }).installations, [{ id: 7, account: "acme", type: "Organization" }]);
  const one = await testOp(request("test", { which: "token" }), context(gh.url, {}));
  assert.deepEqual(Object.keys(one.result), ["token", "ok"]);
  assert.equal((one.result.token as { sealed: boolean }).sealed, false);
  assert.equal(one.result.ok, false, "nothing sealed is not a pass");
});

// `test` probes the mode's credential only; the other is not used, the mode's unsealed one not connected
test("test per mode: the App's key alone in App mode, the token alone in PAT mode, which overrides the mode", async (t) => {
  const gh = await fakeGitHub(t);
  const app = await testOp(request("test", {}, { auth: "app" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual(app.result.token, { ok: true, status: "not used" });
  assert.equal((app.result.app as { ok: boolean }).ok, true);
  assert.equal(app.result.ok, true, "no token sealed in App mode is no failure");
  const pat = await testOp(request("test", {}, { auth: "token" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual(pat.result.token, { ok: false, sealed: false, status: "not connected",
    error: `not connected. ${HINTS.notConnected}` });
  assert.deepEqual(pat.result.app, { ok: true, status: "not used" });
  assert.equal(pat.result.ok, false, "the mode's credential not sealed fails");
  const noKey = await testOp(request("test", {}, { auth: "app" }), context(gh.url, { [TOKEN]: GOOD_TOKEN }));
  assert.equal((noKey.result.app as { status: string }).status, "not connected");
  assert.match(String((noKey.result.app as { error: string }).error), /^not connected\. The box is not connected to GitHub yet\. Run sudo abox github setup /);
  assert.equal(noKey.result.ok, false);
  // which=app in PAT mode tests the App's key, and nothing else
  const which = await testOp(request("test", { which: "app" }, { auth: "token" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual(Object.keys(which.result), ["app", "ok"]);
  assert.equal((which.result.app as { slug: string }).slug, "abox-box");
  assert.equal(which.result.ok, true);
});

test("app_begin: GitHub's manifest form back to the web's callback, the owner kept; refused while an App is in use", async () => {
  const begun = await appBegin(request("app_begin", { owner: "acme", workflows: true }, { auth: "token" }, { callback_url: "http://127.0.0.1:7777/api/handoff/callback" }), context(""));
  assert.equal(begun.handoff?.action, "https://github.com/settings/apps/new");
  const manifest = JSON.parse(begun.handoff?.fields.manifest ?? "{}") as { name: string; redirect_url: string; public: boolean; default_permissions: Record<string, string> };
  assert.equal(manifest.name, "abox-my-box");
  assert.equal(manifest.redirect_url, "http://127.0.0.1:7777/api/handoff/callback");
  assert.equal(manifest.public, false);
  assert.equal(manifest.default_permissions.workflows, "write");
  assert.deepEqual(begun.handoff?.keep, { owner: "acme", workflows: true });
  const org = await appBegin(request("app_begin", { org: "acme" }, {}, { callback_url: "http://127.0.0.1:1/api/handoff/callback" }), context(""));
  assert.equal(org.handoff?.action, "https://github.com/organizations/acme/settings/apps/new");
  const noOwner = await appBegin(request("app_begin", {}, { auth: "token" }, { callback_url: "http://127.0.0.1:1/api/handoff/callback" }), context(""));
  assert.equal(noOwner.handoff, undefined);
  assert.match(String(noOwner.result.error), /owner/);
  const inUse = await appBegin(request("app_begin", {}, { auth: "app" }, { callback_url: "x" }), context("", { [APP_KEY]: appKey }));
  assert.equal(inUse.handoff, undefined);
});

// a box whose App was deleted can make a new one; a key GitHub accepts is kept
test("app_begin and app_convert: a sealed key GitHub rejects lets a new App be made; one it accepts is refused", async (t) => {
  const box = { callback_url: "http://127.0.0.1:7777/api/handoff/callback" };
  const gh = await fakeGitHub(t);
  const accepted = await appBegin(request("app_begin", { owner: "acme" }, { auth: "app" }, box), context(gh.url, { [APP_KEY]: appKey }));
  assert.equal(accepted.handoff, undefined);
  assert.ok(String(accepted.result.error).endsWith(HINTS.appKeyWorks), String(accepted.result.error));
  const kept = await appConvert(request("app_convert", { code: "c0de", kept: { owner: "acme" } }, { auth: "app" }), context(gh.url, { [APP_KEY]: appKey }));
  assert.equal(kept.seal, undefined);
  // a key whose state is unknown is kept too, and is not called accepted: no answer, or the box's clock
  for (const [api, cause] of [["http://127.0.0.1:1", "no answer from GitHub"], [(await fakeGitHub(t, { rejectKey: true, rejectSays: LATE })).url, HINTS.clock]] as const) {
    const unknown = await appBegin(request("app_begin", { owner: "acme" }, { auth: "app" }, box), context(api, { [APP_KEY]: appKey }));
    assert.equal(unknown.handoff, undefined);
    assert.ok(String(unknown.result.error).includes(`could not test its key: ${cause}`), String(unknown.result.error));
    assert.doesNotMatch(String(unknown.result.error), /new key/);
    const unsealed = await appConvert(request("app_convert", { code: "c0de", kept: { owner: "acme" } }, { auth: "app" }), context(api, { [APP_KEY]: appKey }));
    assert.equal(unsealed.seal, undefined);
  }
  const rejecting = await fakeGitHub(t, { rejectKey: true });
  const begun = await appBegin(request("app_begin", { owner: "acme" }, { auth: "app" }, box), context(rejecting.url, { [APP_KEY]: appKey }));
  assert.equal(begun.result.error, undefined);
  assert.equal(begun.handoff?.action, "https://github.com/settings/apps/new");
  assert.deepEqual(rejecting.asked.filter((a) => a === "GET /app"), ["GET /app"], "one call to test the key");
  const converted = await appConvert(request("app_convert", { code: "c0de", kept: { owner: "acme" } }, { auth: "app" }), context(rejecting.url, { [APP_KEY]: "app_id=42\nnot a key\n" }));
  assert.equal(converted.result.error, undefined);
  assert.deepEqual(converted.set, { auth: "app" });
});

test("app_convert: the code's App sealed, auth app; an App of another owner refused, nothing sealed", async (t) => {
  const gh = await fakeGitHub(t);
  const done = await appConvert(request("app_convert", { code: "c0de", kept: { owner: "ACME" } }, { auth: "token" }), context(gh.url));
  assert.deepEqual(done.seal, { [APP_KEY]: appKey });
  assert.deepEqual(done.set, { auth: "app" });
  assert.equal(done.result.install_url, "https://github.com/apps/abox-box/installations/new");
  const elsewhere = await fakeGitHub(t, { owner: "someone" });
  const wrong = await appConvert(request("app_convert", { code: "c0de", kept: { owner: "acme" } }), context(elsewhere.url));
  assert.equal(wrong.seal, undefined);
  assert.match(String(wrong.result.error), /created under someone/);
  const noOwner = await appConvert(request("app_convert", { code: "c0de", kept: {} }), context(gh.url));
  assert.equal(noOwner.seal, undefined);
  assert.match(String(noOwner.result.error), /kept no owner/);
  const badCode = await appConvert(request("app_convert", { code: "../x", kept: {} }), context(gh.url));
  assert.equal(badCode.seal, undefined);
});

test("app_status: each installation's repositories", async (t) => {
  const gh = await fakeGitHub(t);
  const got = await appStatus(request("app_status"), context(gh.url, { [APP_KEY]: appKey }));
  assert.deepEqual(got.result.installations, [{ id: 7, account: "acme", type: "Organization", missing: [], repos: ["acme/web"], truncated: false }]);
  assert.match(String((await appStatus(request("app_status"), context(gh.url))).result.error), /no App key/);
});

test("the API: a fake only on this machine's loopback", () => {
  assert.equal(apiOf({}), "https://api.github.com");
  assert.equal(apiOf({ ABOX_GITHUB_API: "http://127.0.0.1:9" }), "http://127.0.0.1:9");
  assert.throws(() => apiOf({ ABOX_GITHUB_API: "https://evil.example" }));
});

test("the API: the test build never calls GitHub", () => {
  assert.throws(() => apiOf({ ABOX_TEST_BUILD: "1" }), /the test build never calls GitHub: set ABOX_GITHUB_API/);
  assert.throws(() => apiOf({ ...process.env, ABOX_GITHUB_API: undefined }), /the test build never calls GitHub/);
  assert.equal(apiOf({ ABOX_TEST_BUILD: "1", ABOX_GITHUB_API: "http://127.0.0.1:9" }), "http://127.0.0.1:9");
});

