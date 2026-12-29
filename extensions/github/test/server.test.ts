// The github extension's service (extensions/github/src/server.ts) on two temporary sockets with the e2e
// suite's fake GitHub API answering in process: each contract's check.ts against it; each GET's query decoded by its
// operation; a failure answers its kind's status and hint, never a token; one log line a request; and, run by plain node
// (its own type stripping), its sockets 0666, a SIGTERM that removes nothing it should not, and no gh anywhere
// (its calls are the API's). The chassis's reads (repos, repo, files, checks) in token mode: the Go probe's reads
// as REST calls, the doctor's rows (cli/internal/diag's TestCheckCredentials, TestCheckTokenExpiry, TestCheckTokenReach),
// and the shell suites' fake API (tests/lib/github-api.mjs) answering them as the suites set it. Under systemd
// it serves on the socket handed to it by name (contracts/lib/listen.ts), its path argument left alone.
import assert from "node:assert/strict";
import { type ChildProcess, execFile, spawn } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import { createServer as createHttpServer, request } from "node:http";
import { generateKeyPairSync } from "node:crypto";
import { createServer as createNetServer } from "node:net";
import { join } from "node:path";
import { test, type TestContext } from "node:test";

import { HostError } from "../contracts/trigger@1/types.ts";
import { jsonLog } from "../lib/log.ts";
import { Redactor } from "../lib/redact.ts";
import { GitHub } from "../src/api/client.ts";
import { PatTokens, TOKEN_REJECTED_HINT } from "../src/auth/token.ts";
import type { Fetch, TokenSource } from "../src/api/types.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { appFailure, fakeApp } from "./fake-app.ts";
import { GitHubHost, type HostClient } from "../src/host/host.ts";
import { expiryRow } from "../src/host/checks.ts";
import { tokensFromEnv } from "../src/auth/credentials.ts";
import { HINTS } from "../src/auth/hints.ts";
import { serve, type ServeOptions } from "../src/serve/serve.ts";
import { FAKE_PAT, fakeGitHub, type FakeGhRepo } from "./fake-github.ts";

const root = join(import.meta.dirname, "..", "..", "..");
const SERVER = join(import.meta.dirname, "..", "src", "server.ts");
const EVENTS_CHECK = join(import.meta.dirname, "..", "..", "..", "contracts", "trigger@1", "check.ts");
const HOST_CHECK = join(import.meta.dirname, "..", "..", "..", "contracts", "repo-host@1", "check.ts");
const TOKEN = FAKE_PAT;

interface World {
  dir: string;
  data: string;
  events: string;
  repoHost: string;
  env: NodeJS.ProcessEnv;
  /** How the server's calls reach GitHub: the fake API, in this process. */
  fetch: Fetch;
}

/** A short folder (macOS allows 104 bytes a socket path): the fake API's fixtures in gh/, the sockets in run/. */
function world(t: TestContext, fake?: Fetch): World {
  const dir = mkdtempSync("/tmp/abox-gh-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const sub of ["gh", "home", "run"]) mkdirSync(join(dir, sub), { mode: 0o700 });
  const data = join(dir, "gh");
  writeFileSync(join(data, "view.json"), JSON.stringify({
    number: 1, title: "The README is out of date", body: "It still names the old command.", labels: [], comments: [],
    author: { login: "alice" }, updatedAt: "2026-11-22T09:00:00Z", url: "https://github.com/acme/web/issues/1", state: "OPEN",
  }));
  writeFileSync(join(data, "issues.json"), JSON.stringify([
    { number: 1, title: "The README is out of date", state: "OPEN", labels: [{ name: "agent:review" }], url: "https://github.com/acme/web/issues/1" },
  ]));
  // the environment a server run by plain node gets: a home that holds nothing
  const env: NodeJS.ProcessEnv = { ...process.env, HOME: join(dir, "home") };
  delete env.GH_TOKEN;
  delete env.NODE_OPTIONS;
  return { dir, data, events: join(dir, "run", "trigger-1.sock"), repoHost: join(dir, "run", "repo-host-1.sock"), env, fetch: fake ?? fakeGitHub(data) };
}

/** The unit's credentials folder, the token sealed in it. */
function sealed(w: World): string {
  const dir = join(w.dir, "credentials");
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, "github_token"), `${TOKEN}\n`);
  return dir;
}

async function started(t: TestContext, w: World, options: Partial<ServeOptions> = {}): Promise<void> {
  const serving = await serve({ events: w.events, repoHost: w.repoHost, tokens: new PatTokens(TOKEN), fetch: w.fetch, ...options });
  t.after(() => serving.close());
}

function ask(
  socket: string,
  method: string,
  path: string,
  body?: unknown,
  headers: Record<string, string> = {},
): Promise<{ status: number; body: Record<string, any>; text: string }> {
  return new Promise((resolve, reject) => {
    const data = body === undefined ? undefined : typeof body === "string" ? body : JSON.stringify(body);
    const req = request({ socketPath: socket, method, path, headers: { Host: "github", ...headers } }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => {
        const text = Buffer.concat(chunks).toString("utf8");
        let parsed: Record<string, any> = {};
        try {
          parsed = JSON.parse(text) as Record<string, any>;
        } catch {
          // not JSON: the test reads `text`
        }
        resolve({ status: res.statusCode ?? 0, body: parsed, text });
      });
    });
    req.setTimeout(60_000, () => req.destroy(new Error("no answer within 60 s")));
    req.on("error", reject);
    req.end(data);
  });
}

/** A contract's check.ts run by plain node: its exit status and what it said. */
function check(file: string, socket: string): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [file, socket], { timeout: 60_000 }, (error, stdout, stderr) => {
      resolve({ code: error ? (typeof error.code === "number" ? error.code : 1) : 0, out: stdout, err: stderr });
    });
  });
}

const ghCalls = (w: World): string[] =>
  existsSync(join(w.data, "gh-calls.txt")) ? readFileSync(join(w.data, "gh-calls.txt"), "utf8").split("\n").filter(Boolean) : [];

// `paths` is a list, and the most it takes passes Node's own bound on a request line
test("access over the socket: paths repeated, the largest question read, one path more refused", async (t) => {
  const w = world(t);
  await started(t, w);
  const access = (paths: string[]) => ask(w.repoHost, "GET", `/repo/access?${new URLSearchParams([["slug", "acme/web"], ...paths.map((p) => ["paths", p])])}`);
  const two = await access(["CODEOWNERS", ".github/workflows/ci.yml"]);
  assert.equal(two.status, 200, two.text);
  assert.equal(typeof two.body.paths?.ok, "boolean");
  const most = Array.from({ length: 50 }, (_, i) => `.github/workflows/${i}`.padEnd(1024, "x"));
  assert.equal((await access(most)).status, 200);
  const more = await access([...most.slice(1), "a", "b"]);
  assert.deepEqual([more.status, more.body], [403, { error: "repo-host@1 access: 51 paths, at most 50", kind: "refused" }]);
});

test("each contract's check.ts against the server, the fake API answering", async (t) => {
  const w = world(t);
  await started(t, w);
  // both contracts' first health at once: one question of who it acts as
  const healths = await Promise.all([ask(w.events, "GET", "/health"), ask(w.repoHost, "GET", "/health")]);
  assert.deepEqual(healths.map((h) => [h.status, h.body.login]), [[200, "bot"], [200, "bot"]]);
  assert.deepEqual(healths[0]?.body.marks, { working: "agent:working", waiting: "agent:waiting", paused: "agent:paused", review: "agent:review", blocked: "agent:blocked" });
  assert.deepEqual(healths[0]?.body.words, { thread: "issue", threads: "issues" });
  // GitHub's words; no protected paths of its own (the core's list has GitHub's)
  assert.deepEqual(healths[1]?.body, {
    status: "ok", auth: "token", login: "bot", author: { name: "abox", email: "noreply@abox.my" }, unavailable: {},
    words: { change: "pull request", changes: "pull requests", short: "PR" },
  });
  const events = await check(EVENTS_CHECK, w.events);
  assert.equal(events.code, 0, events.err);
  assert.equal(events.out, "ok trigger@1: 10 operations\n");
  // who it acts as was asked once, at the first health; the reply and the labels went to GitHub as API calls
  assert.equal(ghCalls(w).filter((call) => call === "GET /user").length, 1);
  assert.ok(ghCalls(w).includes("POST /repos/acme/web/issues/1/comments"));
  assert.ok(!ghCalls(w).some((call) => call.startsWith("PATCH /repos/acme/web/issues/comments/")), "a reply never edits a comment");
  assert.equal(ghCalls(w).filter((call) => call.startsWith("POST /repos/acme/web/labels ")).length, 5, "the five labels made");

  // every route of repo-host@1, the chassis's reads (repos, repo, files, checks) included, from the fake API's fixture
  const host = await check(HOST_CHECK, w.repoHost);
  assert.equal(host.code, 0, host.err);
  assert.equal(host.out, "ok repo-host@1: 11 operations\n");
  assert.ok(ghCalls(w).includes('POST /repos/acme/web/pulls {"title":"repo-host@1\'s check","head":"abox-check","base":"main","draft":true}'), ghCalls(w).join("\n"));
  assert.ok(ghCalls(w).filter((call) => call === "GET /user").length >= 2, "the checks asked who the token is");
});

test("a GET's query is decoded by its operation: lists, numbers, booleans; anything else one string", async (t) => {
  const w = world(t);
  await started(t, w);
  const cursor = (since: Record<string, string>, next?: Record<string, string>) =>
    encodeURIComponent(JSON.stringify({ v: 1, since, ...(next ? { next } : {}) }));
  const since = (answer: { body: Record<string, any> }) => (JSON.parse(String(answer.body.cursor)) as { since: Record<string, string> }).since;
  const at = "2026-11-22T10:00:00Z";
  const later = "2026-11-22T10:05:00Z";
  // `repos` named once is a list of one: the acknowledgement keeps only it
  const one = await ask(w.events, "GET", `/items?limit=0&repos=acme%2Fweb&after=${cursor({ "acme/web": at, "acme/old": at })}`);
  assert.equal(one.status, 200, one.text);
  assert.deepEqual(since(one), { "acme/web": at });
  const two = await ask(w.events, "GET", `/items?limit=0&repos=acme%2Fweb&repos=acme%2Fapi&after=${cursor({ "acme/web": at, "acme/api": at, "acme/old": at })}`);
  assert.deepEqual(since(two), { "acme/web": at, "acme/api": at });
  // a poll (`limit` above 0) keeps every repository's settled bodies (one not asked this time keeps its
  // own); the acknowledgement keeps the configured ones only: one no longer configured drops
  const bodied = encodeURIComponent(JSON.stringify({ v: 1, since: { "acme/web": at }, bodies: { "acme/web": [1], "acme/old": [3] } }));
  const polled = await ask(w.events, "GET", `/items?limit=5&repos=acme%2Fweb&after=${bodied}`);
  assert.equal(polled.status, 200, polled.text);
  const bodiesOf = (answer: { body: { cursor?: unknown } }) => (JSON.parse(String(answer.body.cursor)) as { bodies?: Record<string, number[]> }).bodies;
  assert.deepEqual(bodiesOf(polled), { "acme/web": [1], "acme/old": [3] });
  const kept = await ask(w.events, "GET", `/items?limit=0&repos=acme%2Fweb&after=${encodeURIComponent(String(polled.body.cursor))}`);
  assert.deepEqual(bodiesOf(kept), { "acme/web": [1] });
  // `retry` (one id: a list) holds its repository where it was; without it the answer's next is acknowledged
  const after = cursor({ "acme/web": at }, { "acme/web": later });
  assert.deepEqual(since(await ask(w.events, "GET", `/items?limit=0&retry=acme%2Fweb%23issue%3A5&after=${after}`)), { "acme/web": at });
  assert.deepEqual(since(await ask(w.events, "GET", `/items?limit=0&wait=0&after=${after}`)), { "acme/web": later });
  // `follow_only=true`: only the plain messages of its threads, from what the last poll read: no call, the cursor as it came
  const before = ghCalls(w).length;
  const polledAt = String(polled.body.cursor);
  const only = await ask(w.events, "GET", `/items?repos=acme%2Fweb&follow=acme%2Fweb%231&follow_only=true&after=${bodied}`);
  assert.equal(only.status, 200, only.text);
  assert.equal(ghCalls(w).length, before, `no call: ${ghCalls(w).slice(before).join(", ")}; ${polledAt.length}`);
  assert.equal(only.body.cursor, decodeURIComponent(bodied));
  // `comments=false` is the routing's context (one REST call: the issue's labels shown), `true` the issue's view
  const routing = await ask(w.events, "GET", "/threads/context?thread=acme%2Fweb%231&comments=false");
  assert.equal(routing.status, 200, routing.text);
  assert.equal(routing.body.shown, "review");
  assert.ok(ghCalls(w).includes("GET /repos/acme/web/issues/1"));
  const full = await ask(w.events, "GET", "/threads/context?thread=acme%2Fweb%231&comments=true");
  assert.equal(full.body.title, "The README is out of date");
  // what an operation cannot take: refused, 422, the field named
  for (const [path, field] of [
    ["/items?limit=x", "limit"],
    ["/items?wait=", "wait"],
    ["/items?follow_only=1", "follow_only"],
    ["/items?prefix=abox", "prefix"],
    ["/threads/context?thread=acme%2Fweb%231&comments=maybe", "comments"],
    ["/threads/shown?repo=a&repo=b&state=working", "repo"],
  ] as const) {
    const refused = await ask(w.events, "GET", path);
    assert.equal(refused.status, 422, path);
    assert.equal(refused.body.kind, "refused");
    assert.match(String(refused.body.error), new RegExp(field));
  }
  const notJson = await ask(w.events, "POST", "/items/ack", "[1]", { "Content-Type": "application/json" });
  assert.deepEqual([notJson.status, notJson.body.kind], [422, "refused"]);
  const route = await ask(w.repoHost, "GET", "/items");
  assert.deepEqual([route.status, route.body.kind], [404, "refused"]);
  assert.match(String(route.body.error), /not an operation of repo-host@1/);
});

/** A GitHub that answers every call as it does a rejected token. */
const REJECTING_API: Fetch = async () => new Response(JSON.stringify({ message: "Bad credentials" }), { status: 401 });

test("a failure answers its kind's status and hint, and never a token", async (t) => {
  // a rejected credential: auth, 401, the hint agentd's status shows, on both contracts
  const rejected = world(t, REJECTING_API);
  await started(t, rejected, { tokens: new PatTokens("ghp-test-secret-0001") });
  for (const socket of [rejected.repoHost, rejected.events]) {
    const health = await ask(socket, "GET", "/health");
    assert.equal(health.status, 401);
    assert.deepEqual([health.body.kind, health.body.hint], ["auth", TOKEN_REJECTED_HINT]);
    assert.doesNotMatch(health.text, /ghp-test-secret-0001/);
  }

  // a GitHub that echoes the token it was given: transient, 503, the token redacted from the error
  const echo = world(t);
  const wrong = "wrong-token-0123456789";
  await started(t, echo, { tokens: new PatTokens(wrong) });
  const echoed = await ask(echo.repoHost, "GET", "/health");
  assert.equal(echoed.status, 503);
  assert.equal(echoed.body.kind, "transient");
  assert.doesNotMatch(echoed.text, new RegExp(wrong));
  assert.match(String(echoed.body.error), /missing or wrong token: \[REDACTED\]/);

  // a rate limit: rate, 429; a thread that is not GitHub's: refused, 403
  const w = world(t);
  await started(t, w);
  writeFileSync(join(w.data, "rate-limit.json"), JSON.stringify({ match: "POST /graphql", message: "API rate limit exceeded for test" }));
  const rate = await ask(w.events, "GET", "/threads/open?threads=acme%2Fweb%231");
  assert.deepEqual([rate.status, rate.body.kind], [429, "rate"]);
  const refused = await ask(w.events, "GET", "/threads/open?threads=acme%2Fweb%231&threads=not-a-thread");
  assert.deepEqual([refused.status, refused.body.kind], [403, "refused"]);

  // a repository the App cannot serve: refused, its retry_after in seconds as the App says it (fractional)
  const app = world(t);
  const notInstalled = new AppTokens({ app: fakeApp(() => appFailure("not-installed", "Not Found")), repoRetryMs: 1500 });
  await started(t, app, { tokens: notInstalled });
  const credential = await ask(app.repoHost, "POST", "/repo/credential", { slug: "acme/web", use: "fetch" });
  assert.equal(credential.status, 403);
  assert.deepEqual([credential.body.kind, credential.body.retry_after], ["refused", 1.5]);
  assert.match(String(credential.body.error), /not installed on acme\/web/);
});

test("health answers in time when GitHub does not, says why, and takes the late answer after", async (t) => {
  // GitHub's packets dropped: its answer comes only when the test lets it
  let release = (): void => {};
  const open = new Promise<void>((resolve) => { release = resolve; });
  const silent = world(t);
  await started(t, silent, { fetch: async (url, init) => { await open; return silent.fetch(url, init); } });
  const began = performance.now();
  for (const health of await Promise.all([silent.repoHost, silent.events].map((socket) => ask(socket, "GET", "/health")))) {
    assert.deepEqual([health.status, health.body.kind, health.body.error], [503, "transient", "no answer from GitHub in 3 s"]);
    // agentd waits for a host whose failure has a hint
    assert.match(String(health.body.hint), /^no answer from GitHub in 3 s\. Check the box's network/);
  }
  assert.ok(performance.now() - began < 4_500, "less than the 5 s its callers wait");
  release();
  assert.equal((await ask(silent.repoHost, "GET", "/health")).status, 200);
});

test("the credentials from the environment: a token, the App's key, or a hint that says which is missing", async (t) => {
  const redactor = new Redactor();
  assert.throws(() => tokensFromEnv({}, { redactor }), /GITHUB_AUTH must be app or token, got ""/);
  assert.throws(() => tokensFromEnv({ GITHUB_AUTH: "oauth" }, { redactor }), /GITHUB_AUTH must be app or token/);
  const hint = HINTS.notConnected;
  for (const auth of ["token", "app"]) {
    const w = world(t);
    await started(t, w, { tokens: tokensFromEnv({ GITHUB_AUTH: auth, CREDENTIALS_DIRECTORY: join(w.dir, "none") }, { redactor }) });
    const health = await ask(w.repoHost, "GET", "/health");
    assert.deepEqual([health.status, health.body.kind, health.body.hint], [401, "auth", hint], auth);
    // the chassis's reads say so too: checks as its one failing row, the others as health does
    const checks = await ask(w.repoHost, "GET", "/checks?repos=acme%2Fweb&managed=acme%2Fweb");
    assert.deepEqual([checks.status, checks.body], [200, { checks: [{ name: "github credential", level: "fail", text: hint, about: "credential" }] }], auth);
    const repos = await ask(w.repoHost, "GET", "/repos");
    assert.deepEqual([repos.status, repos.body.kind, repos.body.hint], [401, "auth", hint], auth);
    assert.deepEqual(ghCalls(w), [], "no API call without a credential");
  }
  // github_token from $CREDENTIALS_DIRECTORY (trimmed), held by the redactor; GH_TOKEN alone is no token
  const w = world(t);
  const credentials = sealed(w);
  const tokens = tokensFromEnv({ GITHUB_AUTH: "token", CREDENTIALS_DIRECTORY: credentials, GH_TOKEN: "other-token-0001" }, { redactor });
  assert.equal(await tokens.token(null, "api"), TOKEN);
  assert.equal(redactor.redact(`gh said ${TOKEN}`), "gh said [REDACTED]");
  const outside = tokensFromEnv({ GITHUB_AUTH: "token", GH_TOKEN: "other-token-0001", ABOX_TEST_BUILD: "1" }, { redactor });
  await assert.rejects(outside.token(null, "api"), /no github_token credential is sealed for the github extension/);
  // the App's key: a source of its own tokens (one that does not read says so at its first use)
  writeFileSync(join(credentials, "github_app_key"), "app_id=42\n");
  const app = tokensFromEnv({ GITHUB_AUTH: "app", CREDENTIALS_DIRECTORY: credentials }, { redactor });
  assert.ok(app instanceof AppTokens);
  await assert.rejects(app.token("acme/web", "git"), /the box cannot read its App key: the GitHub App credential: no private key in it/);
});

test("the log: one line a request but a healthy health, every token redacted", async (t) => {
  const w = world(t);
  const lines: string[] = [];
  const redactor = new Redactor();
  const tokens: TokenSource = new PatTokens(TOKEN);
  await started(t, w, { tokens, redactor, log: jsonLog(redactor, (line) => void lines.push(line)) });
  assert.equal((await ask(w.repoHost, "GET", "/health")).status, 200);
  const credential = await ask(w.repoHost, "POST", "/repo/credential", { slug: "acme/web", use: "fetch" });
  assert.equal(credential.body.password, TOKEN, "the credential itself is the answer");
  await ask(w.events, "GET", "/threads/open?threads=nonsense");
  const events = lines.map((line) => JSON.parse(line) as Record<string, unknown>);
  assert.deepEqual(events.map((e) => [e.contract, e.op, e.status]), [
    ["repo-host@1", "credential", 200],
    ["trigger@1", "open", 403],
  ]);
  assert.deepEqual([events[0]?.repo, events[0]?.use, events[0]?.msg], ["acme/web", "fetch", "served"]);
  assert.deepEqual([events[1]?.msg, events[1]?.kind], ["failed", "refused"]);
  assert.ok(lines.every((line) => !line.includes(TOKEN)));
  // a line that would hold a token holds the mark instead
  jsonLog(redactor, (line) => void lines.push(line))({ level: "warn", msg: "GitHub said", error: `missing or wrong token: ${TOKEN}` });
  assert.match(lines.at(-1) ?? "", /missing or wrong token: \[REDACTED\]/);
});

const get = (path: string): string => `GET /${path}`;
const writeJson = (w: World, name: string, value: unknown): void => writeFileSync(join(w.data, name), JSON.stringify(value));

test("the chassis's reads in token mode: repos, repo and files, the Go probe's reads as REST calls", async (t) => {
  const w = world(t);
  writeJson(w, "gh-repos.json", [
    {
      full_name: "acme/web", default_branch: "main", permissions: { push: true }, dirs: ["src"],
      files: { "package.json": '{"scripts":{}}', Makefile: "test:\n\tgo test ./...\n", "big.txt": "x".repeat(262_145), "logo.bin": { base64: "/w==" } },
    },
    { full_name: "Acme/Secret", default_branch: "trunk", private: true, permissions: { push: true } },
    { full_name: "other/readonly", permissions: { push: false } },
    { full_name: "alice/new", permissions: { push: true }, empty: true },
  ] satisfies FakeGhRepo[]);
  await started(t, w);
  // every repository it can push to, sorted by name, case aside
  assert.deepEqual((await ask(w.repoHost, "GET", "/repos")).body, {
    repos: [
      { slug: "Acme/Secret", default_branch: "trunk", can_push: true, private: true },
      { slug: "acme/web", default_branch: "main", can_push: true, private: false },
      { slug: "alice/new", default_branch: "main", can_push: true, private: false },
    ],
    truncated: false,
  });
  assert.deepEqual((await ask(w.repoHost, "GET", "/repo?slug=acme%2Fweb")).body,
    { slug: "acme/web", exists: true, default_branch: "main", can_push: true, private: false });
  assert.deepEqual((await ask(w.repoHost, "GET", "/repo?slug=other%2Freadonly")).body,
    { slug: "other/readonly", exists: true, default_branch: "main", can_push: false, private: false });
  // GitHub's 404: a repository the token cannot see does not exist
  assert.deepEqual((await ask(w.repoHost, "GET", "/repo?slug=acme%2Fgone")).body, { slug: "acme/gone", exists: false, default_branch: null, can_push: false });
  // the root, and the texts of the names asked that are root files of UTF-8 text, 256 KiB at most
  const names = ["package.json", "Makefile", "pyproject.toml", "src", "big.txt", "logo.bin"].map((n) => `names=${encodeURIComponent(n)}`).join("&");
  assert.deepEqual((await ask(w.repoHost, "GET", `/repo/files?slug=acme%2Fweb&${names}`)).body, {
    empty: false,
    root: [
      { name: "Makefile", type: "file" }, { name: "big.txt", type: "file" }, { name: "logo.bin", type: "file" },
      { name: "package.json", type: "file" }, { name: "src", type: "dir" },
    ],
    files: [{ name: "package.json", text: '{"scripts":{}}' }, { name: "Makefile", text: "test:\n\tgo test ./...\n" }],
  });
  // an empty repository (GitHub's 404 "This repository is empty."), one the token cannot see, a name that is not one
  assert.deepEqual((await ask(w.repoHost, "GET", "/repo/files?slug=alice%2Fnew&names=package.json")).body, { empty: true, root: [], files: [] });
  const gone = await ask(w.repoHost, "GET", "/repo/files?slug=acme%2Fgone");
  assert.deepEqual([gone.status, gone.body.kind, gone.body.error], [403, "refused", "GitHub has no repository acme/gone the token can see"]);
  const before = ghCalls(w).length;
  for (const path of ["/repo?slug=..%2F..%2Fuser", "/repo/files?slug=acme", "/checks?repos=acme%2Fweb%2F..%2F.."]) {
    const bad = await ask(w.repoHost, "GET", path);
    assert.deepEqual([bad.status, bad.body.kind], [403, "refused"], path);
    assert.match(String(bad.body.error), /is not a GitHub repository \(owner\/name\)/, path);
  }
  assert.equal(ghCalls(w).length, before, "a name that is not a repository's reaches no API call");
  // the Go probe's reads: candidates; the repository; inspect's, its root, each file's content
  const calls = ghCalls(w);
  for (const want of [
    get("user/repos?per_page=100&page=1&sort=full_name"),
    get("repos/acme/web"),
    get("repos/acme/web/contents/"),
    get("repos/acme/web/contents/package.json"),
    get("repos/acme/web/contents/Makefile"),
  ]) assert.ok(calls.includes(want), want);
  assert.ok(!calls.some((call) => /contents\/(pyproject\.toml|src)\b/.test(call)), "a name not a root file is never asked");
});

test("the token's list: a second page past a hundred, truncated at five full pages", async (t) => {
  for (const [count, pages, truncated] of [[103, 2, false], [500, 5, true]] as const) {
    const w = world(t);
    writeJson(w, "gh-repos.json", Array.from({ length: count }, (_, i) => ({ full_name: `acme/r${String(i).padStart(3, "0")}`, permissions: { push: i % 2 === 0 } })));
    await started(t, w);
    const list = await ask(w.repoHost, "GET", "/repos");
    assert.deepEqual([list.body.repos.length, list.body.truncated], [Math.ceil(count / 2), truncated], `${count}`);
    assert.equal(ghCalls(w).filter((call) => call.startsWith("GET /user/repos?")).length, pages, `${count}`);
  }
});

const ROTATE = "Run sudo abox github token to replace the token.";
const REACH_WARNING = "A classic repo-scope token reaches every repository its account can write to. Use a dedicated bot account that is a " +
  `collaborator only on the repositories in the config. See https://abox.my/docs/installation/github-app-or-token/`;
const NARROW = "Use a token with the repo scope only, or a fine-grained token";
const PROBE_FAILED = { name: "github credential", level: "fail", text: "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.", about: "credential" };

test("checks in token mode: the doctor's rows (github credential, same account, token reach) and their failures", async (t) => {
  const w = world(t);
  const user = { login: "abox-test-bot", scopes: "read:org, repo, workflow" };
  writeJson(w, "gh-user.json", user);
  writeJson(w, "gh-repos.json", [
    { full_name: "o/r", permissions: { push: true }, owner: { login: "ABOX-Test-Bot" } },
    { full_name: "O/T", permissions: { push: true } },
    { full_name: "other/unmanaged", permissions: { push: true } },
    { full_name: "team/private-tool", permissions: { push: true }, private: true },
    { full_name: "x/readable-only", permissions: { push: false } },
  ] satisfies FakeGhRepo[]);
  await started(t, w);
  const checks = await ask(w.repoHost, "GET", "/checks?repos=o%2Fr&managed=o%2Fr&managed=o%2Ft");
  assert.equal(checks.status, 200, checks.text);
  assert.deepEqual(checks.body.checks, [
    { name: "github credential", level: "ok", text: "sealed; classic token accepted (login abox-test-bot)", about: "credential" },
    { name: "github token scopes", level: "warn", text: `the classic token has scopes abox does not need: read:org. ${NARROW}` },
    { name: "same account", level: "warn", text: "the token's account owns o/r. Its own comments are ignored, so /abox typed as that account does " +
      "nothing. Run sudo abox github setup to give the box its own GitHub App." },
    { name: "token reach", level: "warn", text: `the token can push to 2 repositories abox does not manage: other/unmanaged, team/private-tool. ${REACH_WARNING}` },
    { name: "github access o/r", level: "ok", text: "can push and open pull requests as abox-test-bot", about: "access", repo: "o/r" },
  ]);
  for (const want of [get("user"), get("repos/o/r"), get("user/repos?per_page=100&page=1&sort=full_name")]) {
    assert.ok(ghCalls(w).includes(want), want);
  }
  // no enabled repository: no same account row; every repository it can push to configured: its reach is fine
  const quiet = await ask(w.repoHost, "GET", "/checks?managed=o%2Fr&managed=O%2FT&managed=other%2Funmanaged&managed=team%2Fprivate-tool");
  assert.deepEqual(quiet.body.checks.slice(2), [{ name: "token reach", level: "ok", text: "the token can push only to configured repositories" }]);
  // a token without the repo scope, or GitHub's listing refused
  writeJson(w, "gh-user.json", { ...user, scopes: "read:org, workflow" });
  assert.deepEqual((await ask(w.repoHost, "GET", "/checks?repos=o%2Fr")).body.checks, [{ ...PROBE_FAILED,
    text: "The token has no repo scope. Run sudo abox github token to replace it with one that has the repo scope." }]);
  writeJson(w, "gh-user.json", user);
  writeFileSync(join(w.data, "fail-user-repos"), "");
  assert.deepEqual((await ask(w.repoHost, "GET", "/checks")).body.checks.at(-1), { name: "token reach", level: "warn",
    text: "could not list the repositories the token can reach because GitHub refused or failed the listing. Nothing was checked" });
  // a rejected token: its one failing row
  const rejected = world(t, REJECTING_API);
  await started(t, rejected);
  assert.deepEqual((await ask(rejected.repoHost, "GET", "/checks?repos=o%2Fr")).body.checks, [PROBE_FAILED]);
});

// in-process: the header itself is read in the shell suites' fake's case below (GH_TOKEN_EXPIRES)
test("the token's expiry: the doctor's days and words (TestCheckTokenExpiry's cases), its header's layouts", () => {
  const now = Date.parse("2026-11-13T12:00:00Z");
  for (const [expires, want] of [
    [undefined, null],
    ["2026-12-13 12:00:00 UTC", ["ok", "expires in 30 days (2026-12-13 12:00:00 UTC)"]],
    ["2026-11-21 05:00:00 -0700", ["ok", "expires in 8 days (2026-11-21 05:00:00 -0700)"]],
    ["2026-11-20 12:00:00 +0000 UTC", ["warn", `expires in 7 day(s) (2026-11-20 12:00:00 +0000 UTC). ${ROTATE}`]],
    ["2026-11-16 12:00:00 UTC", ["warn", `expires in 3 day(s) (2026-11-16 12:00:00 UTC). ${ROTATE}`]],
    ["2026-11-13 14:00:00 UTC", ["warn", `expires in less than a day (2026-11-13 14:00:00 UTC). ${ROTATE}`]],
    ["2026-11-13T00:00:00Z", ["warn", `expires in less than a day (2026-11-13T00:00:00Z). ${ROTATE}`]],
    ["2026-11-11 12:00:00 UTC", ["warn", `the expiry date (2026-11-11 12:00:00 UTC) has passed. ${ROTATE}`]],
    ["next tuesday", null],
    ["2026-13-01 12:00:00 UTC", null],
  ] as const) {
    assert.deepEqual(expiryRow(expires ?? "", now), want === null ? null : { name: "github token expiry", level: want[0], text: want[1] }, String(expires));
  }
});

test("checks is bounded: past its budget it answers a transient failure", async () => {
  const gh = { apiAnswer: () => new Promise<never>(() => {}) } as unknown as HostClient;
  const host = new GitHubHost({ gh, tokens: new PatTokens(TOKEN), checksBudgetMs: 50 });
  await assert.rejects(host.checks({ repos: ["acme/web"] }),
    (error: unknown) => error instanceof HostError && error.kind === "transient" && /checks did not finish within/.test(error.message));
});

/** The shell suites' fake GitHub API (tests/lib/github-api.mjs) on a loopback port of its own, its knobs in DIR/api.json. */
async function suitesApi(t: TestContext): Promise<{ api: string; knobs: (vars: Record<string, string>) => void }> {
  const dir = mkdtempSync("/tmp/abox-gh-api-");
  const child = spawn(process.execPath, [join(root, "tests", "lib", "github-api.mjs"), dir], { stdio: "ignore", env: { PATH: "/nonexistent" } });
  t.after(() => {
    child.kill("SIGKILL");
    rmSync(dir, { recursive: true, force: true });
  });
  const deadline = Date.now() + 10_000;
  while (!existsSync(join(dir, "port")) || readFileSync(join(dir, "port"), "utf8") === "") {
    if (child.exitCode !== null || Date.now() > deadline) assert.fail("the suites' fake API did not listen");
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return {
    api: `http://127.0.0.1:${readFileSync(join(dir, "port"), "utf8")}`,
    knobs: (vars) => writeFileSync(join(dir, "api.json"), JSON.stringify(vars)),
  };
}

test("the shell suites' fake API (tests/lib/github-api.mjs) answers the token's reads", async (t) => {
  const { api, knobs } = await suitesApi(t);
  const stubbed = (vars: Record<string, string> = {}) => {
    knobs(vars);
    const tokens = new PatTokens("stub-token");
    return new GitHubHost({ gh: new GitHub({ tokens, api }), tokens, api, now: () => Date.parse("2026-11-13T12:00:00Z") });
  };
  const rows = async (vars: Record<string, string>) =>
    (await stubbed(vars).checks({ repos: ["o/r"], managed: ["o/r", "o/t"] })).checks.map((row) => `${row.level} ${row.name}: ${row.text}`);
  assert.deepEqual(await rows({}), [
    "ok github credential: sealed; classic token accepted (login abox-test-bot)",
    "ok same account: the token's account owns no configured repository",
    "ok token reach: the token can push only to configured repositories",
    "ok github access o/r: can push and open pull requests as abox-test-bot",
  ]);
  // a scope abox does not ask for: the warning, after the credential
  assert.equal((await rows({ GH_SCOPES: "read:org, repo, workflow" }))[1], `warn github token scopes: the classic token has scopes abox does not need: read:org. ${NARROW}`);
  const broad = await rows({ GH_REPO_OWNER: "ABOX-Test-Bot", GH_USER_REPOS: "true\to/r\ntrue\tother/unmanaged\ntrue\tteam/private-tool\nfalse\tx/readable-only" });
  assert.match(broad[1] ?? "", /^warn same account: the token's account owns o\/r\. /);
  assert.equal(broad[2], `warn token reach: the token can push to 2 repositories abox does not manage: other/unmanaged, team/private-tool. ${REACH_WARNING}`);
  assert.match((await rows({ GH_USER_REPOS_FAIL: "1" }))[2] ?? "", /^warn token reach: could not list the repositories the token can reach/);
  assert.equal((await rows({ GH_TOKEN_EXPIRES: "2026-11-16 12:00:00 UTC" }))[1], `warn github token expiry: expires in 3 day(s) (2026-11-16 12:00:00 UTC). ${ROTATE}`);
  // 4.6's words: a token GitHub refuses, and one it accepts without the repo scope
  assert.deepEqual(await rows({ GH_UNAUTHORIZED: "1" }), [`fail github credential: ${PROBE_FAILED.text}`]);
  assert.deepEqual(await rows({ GH_SCOPES: "read:user" }), ["fail github credential: The token has no repo scope. Run sudo abox github token to replace it with one that has the repo scope."]);
  // repo: GH_DEFAULT_BRANCH, GH_REPO_404 (the fake's repository is public, no push permission)
  assert.deepEqual(await stubbed({ GH_DEFAULT_BRANCH: "trunk" }).repo({ slug: "o/r" }), { slug: "o/r", exists: true, default_branch: "trunk", can_push: false, private: false });
  assert.deepEqual(await stubbed({ GH_REPO_404: "1" }).repo({ slug: "o/missing" }), { slug: "o/missing", exists: false, default_branch: null, can_push: false });
  // repos: GH_USER_REPOS, those it can push to
  assert.deepEqual(await stubbed({ GH_USER_REPOS: "true\to/one\nfalse\to/two\ntrue\to/three" }).repos(), {
    repos: [
      { slug: "o/one", default_branch: "main", can_push: true, private: false },
      { slug: "o/three", default_branch: "main", can_push: true, private: false },
    ],
    truncated: false,
  });
  // files: the fake has no root listing, so no entries and no texts
  assert.deepEqual(await stubbed().files({ slug: "o/r", names: ["package.json"] }), { empty: false, root: [], files: [] });
});

// in App mode the App's own calls (its JWT's, the installation tokens') go to ABOX_GITHUB_API too
test("run by plain node in App mode: the App's calls go to ABOX_GITHUB_API", async (t) => {
  const w = world(t);
  const seen: string[] = [];
  const fake = createHttpServer((req, res) => {
    seen.push(`${req.method} ${req.url}`);
    res.writeHead(404, { "content-type": "application/json" }).end('{"message":"Not Found"}');
  });
  await new Promise<void>((resolve) => fake.listen(0, "127.0.0.1", resolve));
  t.after(() => fake.close());
  const port = (fake.address() as { port: number }).port;
  const credentials = join(w.dir, "credentials");
  mkdirSync(credentials);
  const key = generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" }).toString();
  writeFileSync(join(credentials, "github_app_key"), `app_id=42\n${key}`);
  const { child, out } = await runServer(t, w, {
    ...w.env, GITHUB_AUTH: "app", CREDENTIALS_DIRECTORY: credentials, ABOX_GITHUB_API: `http://127.0.0.1:${port}`,
  });
  await ask(w.repoHost, "POST", "/repo/credential", { slug: "acme/web", use: "fetch" });
  assert.ok(seen.includes("GET /repos/acme/web/installation"), `the fake saw: ${JSON.stringify(seen)}; ${out()}`);
  child.kill("SIGTERM");
  assert.equal(await exited(child), 0, out());
});

/** `node src/server.ts EVENTS REPO_HOST` (plain node: its own type stripping), its "listening" line awaited. */
async function runServer(t: TestContext, w: World, env: NodeJS.ProcessEnv): Promise<{ child: ChildProcess; out: () => string }> {
  const child = spawn(process.execPath, [SERVER, w.events, w.repoHost], { env, stdio: ["ignore", "pipe", "pipe"] });
  t.after(() => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
  });
  let out = "";
  child.stdout?.on("data", (c: Buffer) => void (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => void (out += c.toString("utf8")));
  const deadline = Date.now() + 20_000;
  while (!out.includes('"msg":"listening"')) {
    if (child.exitCode !== null || Date.now() > deadline) assert.fail(`the server did not listen: ${out}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return { child, out: () => out };
}

const exited = (child: ChildProcess): Promise<number | null> =>
  child.exitCode !== null ? Promise.resolve(child.exitCode) : new Promise((resolve) => child.once("exit", (code) => resolve(code)));

test("run by plain node: its sockets 0666, a stale one replaced; a SIGTERM removes its own sockets and nothing else", async (t) => {
  const w = world(t);
  // the test build refuses to start without a fake GitHub (ABOX_GITHUB_API): the suites' fake
  const { api } = await suitesApi(t);
  const env = { ...w.env, GITHUB_AUTH: "token", CREDENTIALS_DIRECTORY: sealed(w), ABOX_TEST_BUILD: "1", ABOX_GITHUB_API: api };
  // a stale socket's place (a file the last run left) is taken at once
  writeFileSync(w.events, "stale");
  const { child, out } = await runServer(t, w, env);
  for (const socket of [w.events, w.repoHost]) {
    assert.ok(lstatSync(socket).isSocket(), socket);
    assert.equal(statSync(socket).mode & 0o777, 0o666, socket);
  }
  const remote = await ask(w.repoHost, "GET", "/repo/remote?slug=acme%2Fweb");
  assert.deepEqual(remote.body, { url: "https://github.com/acme/web.git" });
  writeFileSync(join(w.dir, "run", "neighbour"), "kept");
  child.kill("SIGTERM");
  assert.equal(await exited(child), 0, out());
  assert.equal(existsSync(w.events), false);
  assert.equal(existsSync(w.repoHost), false);
  assert.equal(readFileSync(join(w.dir, "run", "neighbour"), "utf8"), "kept");
  assert.match(out(), /"msg":"stopped","signal":"SIGTERM"/);
  assert.doesNotMatch(out(), new RegExp(TOKEN));

  // a socket another run made in its place since (a restart's) is not this one's to remove
  const again = await runServer(t, w, env);
  rmSync(w.events);
  writeFileSync(w.events, "the next run's");
  again.child.kill("SIGTERM");
  assert.equal(await exited(again.child), 0, again.out());
  assert.equal(readFileSync(w.events, "utf8"), "the next run's");
  assert.equal(existsSync(w.repoHost), false);
});

// the service runs no gh: with nothing on its PATH it serves, its calls GitHub's API (here the suites' fake)
test("run by plain node with an empty PATH: no gh, its calls go to the API", async (t) => {
  const w = world(t);
  const { api } = await suitesApi(t);
  const empty = join(w.dir, "empty");
  mkdirSync(empty);
  const { child, out } = await runServer(t, w, { HOME: "/", PATH: empty, GITHUB_AUTH: "token", CREDENTIALS_DIRECTORY: sealed(w), ABOX_TEST_BUILD: "1", ABOX_GITHUB_API: api });
  const health = await ask(w.repoHost, "GET", "/health");
  assert.deepEqual([health.status, health.body.login], [200, "abox-test-bot"], health.text);
  const repo = await ask(w.repoHost, "GET", "/repo?slug=o%2Fr");
  assert.deepEqual([repo.status, repo.body.default_branch], [200, "main"], repo.text);
  child.kill("SIGTERM");
  assert.equal(await exited(child), 0, out());
  // only a fake on this machine may stand in for GitHub
  const elsewhere = spawn(process.execPath, [SERVER, w.events, w.repoHost], {
    env: { HOME: "/", PATH: empty, GITHUB_AUTH: "token", CREDENTIALS_DIRECTORY: sealed(w), ABOX_GITHUB_API: "https://example.com" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let said = "";
  elsewhere.stdout?.on("data", (c: Buffer) => void (said += c.toString("utf8")));
  assert.equal(await exited(elsewhere), 2);
  assert.match(said, /ABOX_GITHUB_API may only name a fake GitHub on this machine/);
});

// systemd's socket activation: a listening socket as fd 3, LISTEN_FDS=1, LISTEN_FDNAMES=repo-host-1 and LISTEN_PID the
// service's own (a shell that execs node keeps its pid). repo-host@1 answers on that socket, its path argument is never
// made, trigger@1 (no fd of its name) listens on its path, and a SIGTERM leaves systemd's socket where it is.
test("run by plain node under systemd: it serves on the socket handed to it by name", async (t) => {
  const w = world(t);
  const bound = join(w.dir, "run", "bound.sock");
  const held = join(w.dir, "run", "held.sock");
  const listener = createNetServer();
  await new Promise<void>((resolve) => listener.listen(bound, resolve));
  const fd = (listener as unknown as { _handle: { fd: number } })._handle.fd;
  const { api } = await suitesApi(t);
  const env = { ...w.env, GITHUB_AUTH: "token", CREDENTIALS_DIRECTORY: sealed(w), ABOX_TEST_BUILD: "1", ABOX_GITHUB_API: api, LISTEN_FDS: "1", LISTEN_FDNAMES: "repo-host-1" };
  const child = spawn("/bin/sh", ["-c", 'LISTEN_PID=$$; export LISTEN_PID; exec "$0" "$@"', process.execPath, SERVER, w.events, w.repoHost],
    { env, stdio: ["ignore", "pipe", "pipe", fd] });
  t.after(() => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
  });
  // the child holds the socket now: this process lets go of it, its name moved first (Node unlinks the name it bound)
  renameSync(bound, held);
  await new Promise<void>((resolve) => listener.close(() => resolve()));
  let out = "";
  child.stdout?.on("data", (c: Buffer) => void (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => void (out += c.toString("utf8")));
  const deadline = Date.now() + 20_000;
  while (!out.includes('"msg":"listening"')) {
    if (child.exitCode !== null || Date.now() > deadline) assert.fail(`the server did not listen: ${out}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  assert.match(out, new RegExp(`"events":"${w.events}","repo_host":"fd 3 \\(repo-host-1\\)"`));
  const remote = await ask(held, "GET", "/repo/remote?slug=acme%2Fweb");
  assert.deepEqual(remote.body, { url: "https://github.com/acme/web.git" });
  assert.equal(existsSync(w.repoHost), false);
  assert.ok(lstatSync(w.events).isSocket());
  child.kill("SIGTERM");
  assert.equal(await exited(child), 0, out);
  assert.equal(existsSync(w.events), false);
  assert.ok(lstatSync(held).isSocket());
});

test("run by plain node: a usage or an environment it cannot serve stops it, said", async (t) => {
  const w = world(t);
  const usage = spawn(process.execPath, [SERVER], { env: w.env, stdio: ["ignore", "pipe", "pipe"] });
  let err = "";
  usage.stderr?.on("data", (c: Buffer) => void (err += c.toString("utf8")));
  assert.equal(await exited(usage), 2);
  assert.match(err, /usage: node src\/server\.ts EVENTS_SOCKET REPO_HOST_SOCKET/);
  // the API is checked first (the App's calls need it), then GITHUB_AUTH
  const noAuth = spawn(process.execPath, [SERVER, w.events, w.repoHost], { env: { ...w.env, ABOX_GITHUB_API: "http://127.0.0.1:1" }, stdio: ["ignore", "pipe", "pipe"] });
  let out = "";
  noAuth.stdout?.on("data", (c: Buffer) => void (out += c.toString("utf8")));
  assert.equal(await exited(noAuth), 2);
  assert.match(out, /"msg":"the github extension cannot start","error":"GITHUB_AUTH must be app or token, got \\"\\""/);
  assert.equal(existsSync(w.events), false);
});
