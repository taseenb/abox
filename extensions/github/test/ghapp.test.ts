import { test } from "node:test";
import assert from "node:assert/strict";

import { AppTokens, botAuthor, REPO_RETRY_MS, TOKEN_RENEW_MS } from "../src/auth/app-tokens.ts";
import { type AppAnswer, type AppAsk, appFailure, fakeApp, type FakeApp, IDENTITY, minted } from "./fake-app.ts";
import { GitHub } from "../src/api/client.ts";
import { GitHubAppKeyError, GitHubAppRepoError, GitHubAppUnavailableError } from "../src/http/errors.ts";
import { isAuthError, isRateLimitError } from "./kinds.ts";
import type { Fetch } from "../src/api/types.ts";
import { hostErrorOf } from "../src/http/errors.ts";

const TOKEN = `ghs_42_fake.installation-token-${"x".repeat(400)}.000001`;
const FAILURES: Record<string, string> = {
  "key-rejected": "Bad credentials",
  moved: "Moved Permanently",
  "not-installed": "Not Found",
  "permission-denied": "The permissions requested are not granted to this installation.",
  suspended: "the installation on alice is suspended",
};
const failure = (kind: string): AppAnswer => appFailure(kind, FAILURES[kind] ?? "");

function fake(answer: (ask: AppAsk, n: number) => AppAnswer): { app: FakeApp; requests: AppAsk[] } {
  const app = fakeApp(answer);
  return { app, requests: app.asks };
}

function tokenAnswer(token: string, expiresAt: number, installation = 7): AppAnswer {
  return minted(token, expiresAt, installation);
}

test("a token answer is read, the App is asked for the repository, the use and the cached installation", async () => {
  const b = fake(() => minted(TOKEN, "2099-01-01T00:00:00Z"));
  const held: string[] = [];
  const tokens = new AppTokens({ app: b.app, now: () => Date.parse("2030-01-01T00:00:00Z"), onToken: (t) => held.push(t) });
  assert.equal(await tokens.token("alice/site", "api"), TOKEN);
  assert.deepEqual(b.requests[0], { op: "token", repo: "alice/site", use: "api" });
  await tokens.token("alice/site", "git");
  assert.deepEqual(b.requests[1], { op: "token", repo: "alice/site", use: "git", installation: 7 });
  assert.deepEqual(held, [TOKEN, TOKEN]);
});

// A stateless installation token (ghs_APPID_JWT, about 520 characters) is any run of URL-safe characters up to 8 KiB.
test("a stateless installation token from the App is accepted", async () => {
  const enc = (text: string): string => Buffer.from(text).toString("base64url");
  const token = `ghs_1234567_${enc('{"alg":"RS256","typ":"JWT"}')}.${enc(`{"jti":"${"a1-_".repeat(80)}"}`)}.${Buffer.from("\xfb\xff\xbe".repeat(86), "latin1").toString("base64url")}`;
  assert.ok(token.length > 500 && token.includes(".") && token.includes("-"));
  const tokens = new AppTokens({ app: fake(() => tokenAnswer(token, Date.parse("2030-01-01T01:00:00Z"))).app, now: () => Date.parse("2030-01-01T00:00:00Z") });
  assert.equal(await tokens.token("alice/site", "api"), token);
  for (const bad of ["ghs_a b".padEnd(30, "x"), 'ghs_a"b'.padEnd(30, "x"), "x".repeat(8193)]) {
    const refusing = new AppTokens({ app: fake(() => tokenAnswer(bad, Date.parse("2030-01-01T01:00:00Z"))).app, now: () => Date.parse("2030-01-01T00:00:00Z") });
    await assert.rejects(refusing.token("alice/site", "api"), /no usable token/, bad.slice(0, 12));
  }
});

test("tokens are cached per repository and use, renewed under five minutes, asked once at a time", async () => {
  let now = Date.parse("2030-01-01T00:00:00Z");
  const b = fake((_req, n) => tokenAnswer(`ghs_token${String(n).padStart(20, "0")}`, now + 60 * 60_000));
  const tokens = new AppTokens({ app: b.app, now: () => now });
  const [a, c] = await Promise.all([tokens.token("alice/site", "api"), tokens.token("alice/site", "api")]);
  assert.equal(a, c);
  assert.equal(b.requests.length, 1, "two concurrent asks share one request");
  assert.equal(await tokens.token("alice/site", "api"), a, "cached");
  const git = await tokens.token("alice/site", "git");
  assert.notEqual(git, a, "the git use has its own token");
  await tokens.token("bob/api", "api");
  assert.equal(b.requests.length, 3);
  now += 60 * 60_000 - TOKEN_RENEW_MS + 1;
  const renewed = await tokens.token("alice/site", "api");
  assert.notEqual(renewed, a, "less than five minutes left: asked again");
  assert.equal(b.requests.length, 4);
  const asked = b.requests.length;
  assert.equal(tokens.renew("alice/site", "api", "ghs_someone_else_000000"), true, "not the cached one: asking again gets another");
  assert.equal(await tokens.token("alice/site", "api"), renewed, "the cached token was kept");
  assert.equal(b.requests.length, asked);
  assert.equal(tokens.renew("alice/site", "api", renewed), true);
  assert.notEqual(await tokens.token("alice/site", "api"), renewed);
  assert.equal(tokens.renew(null, "api", renewed), false);
  await assert.rejects(tokens.token(null, "api"), /names none/);
});

// both calls renew once: the second finding the cache empty or already renewed is not "GitHub rejected the App key"
test("two calls refused on the same token both renew, and both get the new one", async () => {
  const b = fake((_req, n) => tokenAnswer(`ghs_token${String(n).padStart(20, "0")}`, Date.now() + 60 * 60_000));
  const tokens = new AppTokens({ app: b.app });
  const [first, second] = await Promise.all([tokens.token("alice/site", "api"), tokens.token("alice/site", "api")]);
  assert.equal(first, second);
  assert.equal(tokens.renew("alice/site", "api", first), true);
  const retry = tokens.token("alice/site", "api"); // the first call's retry, in flight
  assert.equal(tokens.renew("alice/site", "api", second), true, "the second call, while the cache is empty");
  const fresh = await retry;
  assert.notEqual(fresh, first);
  assert.equal(tokens.renew("alice/site", "api", second), true, "the second call, once the cache holds the new token");
  assert.equal(await tokens.token("alice/site", "api"), fresh, "the new token was not dropped for the old one's 401");
  assert.equal(b.requests.length, 2);
});

test("a repository the App cannot serve is that repository's, remembered for ten minutes and logged once", async () => {
  let now = Date.parse("2030-01-01T00:00:00Z");
  const logs: Record<string, unknown>[] = [];
  let failing = true;
  const b = fake(() => (failing ? failure("not-installed") : tokenAnswer("ghs_token000000000000000001", now + 3_600_000)));
  const tokens = new AppTokens({ app: b.app, now: () => now, log: (e) => logs.push(e) });
  await tokens.whoami().catch(() => undefined);
  const err = await tokens.token("alice/site", "api").catch((e: unknown) => e);
  assert.ok(err instanceof GitHubAppRepoError);
  assert.equal(err.kind, "not-installed");
  assert.equal(isAuthError(err), false, "one repository's failure is not the key's");
  assert.deepEqual(tokens.unavailable(), { "alice/site": "not-installed" });
  assert.match(err.message, /not installed on alice\/site/);
  assert.equal(hostErrorOf(err).kind, "refused");
  assert.equal(hostErrorOf(err).retry_after, REPO_RETRY_MS / 1000, "the core leaves the repository alone for the App's window");
  const asked = b.requests.length;
  now += 60_000;
  const again = await tokens.token("alice/site", "git").catch((e: unknown) => e);
  assert.ok(again instanceof GitHubAppRepoError);
  assert.equal(b.requests.length, asked, "not asked again within the window");
  assert.equal(hostErrorOf(again).retry_after, (REPO_RETRY_MS - 60_000) / 1000, "what is left of the window");
  now += REPO_RETRY_MS + 1;
  assert.deepEqual(tokens.unavailable(), { "alice/site": "not-installed" });
  await assert.rejects(tokens.token("alice/site", "api"), GitHubAppRepoError);
  assert.equal(b.requests.length, asked + 1, "asked again after the window");
  assert.equal(logs.filter((e) => e.level === "warn").length, 1, "logged once while the state stays");
  now += REPO_RETRY_MS + 1;
  failing = false;
  assert.equal(await tokens.token("alice/site", "api"), "ghs_token000000000000000001");
  assert.deepEqual(tokens.unavailable(), {});
  assert.equal(logs.at(-1)?.msg, "the GitHub App serves this repository again");
  assert.equal(b.requests.at(-1)?.installation, undefined);
});

test("each per-repository kind is the repository's, the key's refusal stops everything", async () => {
  for (const kind of ["suspended", "permission-denied", "moved"]) {
    const tokens = new AppTokens({ app: fake(() => failure(kind)).app });
    const err = await tokens.token("alice/site", "api").catch((e: unknown) => e);
    assert.ok(err instanceof GitHubAppRepoError, kind);
    assert.equal(err.kind, kind);
  }
  for (const kind of ["key-rejected"]) {
    const tokens = new AppTokens({ app: fake(() => failure(kind)).app });
    const err = await tokens.token("alice/site", "api").catch((e: unknown) => e);
    assert.ok(err instanceof GitHubAppKeyError, kind);
    assert.equal(isAuthError(err), true, `${kind} is the daemon's rejected-credential state`);
    const who = await tokens.whoami().catch((e: unknown) => e);
    assert.ok(who instanceof GitHubAppKeyError, `whoami ${kind}`);
  }
  const limited = new AppTokens({ app: fake(() => appFailure("rate-limited", "slow down")).app });
  const err = await limited.token("alice/site", "api").catch((e: unknown) => e);
  assert.equal(isRateLimitError(err), true);
  for (const bad of [minted("short", "2030-01-01T00:00:00Z"), minted("ghs_token000000000000000001", "")]) {
    const tokens = new AppTokens({ app: fake(() => bad).app });
    await assert.rejects(tokens.token("alice/site", "api"), /usable token/);
  }
});

test("whoami is the App and its bot; the commit author is the bot's", async () => {
  const tokens = new AppTokens({ app: fake(() => IDENTITY).app });
  const id = await tokens.whoami();
  assert.equal(id.bot_login, "abox-test[bot]");
  assert.deepEqual(botAuthor(id), { name: "abox-test[bot]", email: "4242+abox-test[bot]@users.noreply.github.com" });
  const none = await new AppTokens({ app: fake(() => ({ ...IDENTITY, bot_id: null })).app }).whoami();
  assert.equal(botAuthor(none), null);
  await assert.rejects(new AppTokens({ app: fake(() => ({ ...IDENTITY, slug: "Bad Slug", bot_login: "x" })).app }).whoami(), /identity/);
});

test("an API call GitHub refuses (401) is made once more with a renewed token", async () => {
  const log: string[] = [];
  // an empty page
  const fetch: Fetch = async (_url, init) => {
    const token = String(/^Bearer (.*)$/.exec(new Headers(init.headers).get("authorization") ?? "")?.[1]);
    log.push(token);
    return token === "old" ? new Response('{"message":"Bad credentials"}', { status: 401 }) : new Response("[]", { status: 200 });
  };
  let current = "old";
  const renewed: string[] = [];
  const tokens = {
    async token(): Promise<string> {
      return current;
    },
    renew(_repo: string | null, _use: string, token: string): boolean {
      renewed.push(token);
      current = "new";
      return true;
    },
  };
  const gh = new GitHub({ tokens, fetch });
  assert.deepEqual(await gh.conversationComments("alice/site", 1), []);
  assert.deepEqual(renewed, ["old"]);
  assert.deepEqual(log, ["old", "new"]);
  current = "old";
  const pat = new GitHub({ token: "old", fetch });
  await assert.rejects(pat.conversationComments("alice/site", 1), (e: unknown) => isAuthError(e));
  const always = { async token(): Promise<string> { return "old"; }, renew: () => true };
  await assert.rejects(new GitHub({ tokens: always, fetch }).conversationComments("alice/site", 1), (e: unknown) => isAuthError(e));
});

// an App that says GitHub does not answer is its own kind: agentd's start waits for it instead of restarting every
// five seconds
test("an App answering `unavailable` is GitHubAppUnavailableError", async () => {
    const tokens = new AppTokens({ app: fake(() => appFailure("unavailable", "HTTP 502")).app });
    await assert.rejects(tokens.whoami(), (e: unknown) => e instanceof GitHubAppUnavailableError && /^GitHub App: unavailable: HTTP 502$/.test((e as Error).message));
    await assert.rejects(tokens.token("alice/site", "api"), (e: unknown) => e instanceof GitHubAppUnavailableError);
    const rejected = new AppTokens({ app: fake(() => failure("key-rejected")).app });
    await assert.rejects(rejected.whoami(), (e: unknown) => !(e instanceof GitHubAppUnavailableError) && e instanceof GitHubAppKeyError);
});
