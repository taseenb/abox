// The github extension's App tokens (extensions/github/src/auth/app.ts) against its vectors (cli/testdata/github-app-vectors.json:
// the JWT, the permissions per use, the headers, each error kind) and the App's tokens and identity (`mintUse`,
// `identity`), on a fake GitHub API on this machine; AppTokens' cache over it (a second
// grant within the window asks nothing, one five minutes before the expiry mints again). The reads in App mode
// (reads.ts: repos, repo, files, checks) on a fake GitHub of installations (paging past 100, an empty repository's 404
// and 409, a suspended installation, one not installed) and the doctor's texts.
import assert from "node:assert/strict";
import { generateKeyPairSync, verify, type KeyObject } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { test, type TestContext } from "node:test";

import { HostError } from "../contracts/trigger@1/types.ts";
import { Redactor } from "../lib/redact.ts";
import { GitHubApp, appOf, type AppUse } from "../src/auth/app.ts";
import { HINTS } from "../src/auth/hints.ts";
import { AppError, GitHubAppKeyError, NO_ANSWER_HINT } from "../src/http/errors.ts";
import { appJwt, parseAppCredential, permissionsFor } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { GitHubHost, type HostClient } from "../src/host/host.ts";
import { tokensFromEnv } from "../src/auth/credentials.ts";

const testdata = join(import.meta.dirname, "..", "..", "..", "cli", "testdata");
const vectors = JSON.parse(readFileSync(join(testdata, "github-app-vectors.json"), "utf8")) as {
  jwt: { app_id: number; now: number; header: string; claims: string };
  headers: Record<string, string>;
  permissions: Array<{ use: AppUse; installation: Record<string, string> | null; want: Record<string, string> }>;
  mint_request: { repo: string; use: AppUse; body: string };
  errors: Array<{ code: number; body: string; want: string }>;
  mint_errors: Array<{ name: string; install_code: number; code: number; body: string; want: string }>;
  mint_repositories: Array<{ name: string; repositories: string; want: string }>;
};
/** A promise's failure as the App's kind and detail; null when it did not fail. */
const failureOf = (promise: Promise<unknown>): Promise<{ kind: string; detail: string } | null> =>
  promise.then(
    () => null,
    (error: unknown) => (error instanceof AppError ? { kind: error.kind, detail: error.detail } : { kind: "thrown", detail: String(error) }),
  );

// one key for the file (a 2048-bit key takes a moment); no key is committed (tests/secrets.test.sh)
const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const keyPem = (key: KeyObject): string => key.export({ type: "pkcs1", format: "pem" }).toString();
const credentialText = (id: number): string => `app_id=${id}\n${keyPem(pair.privateKey)}`;
const noSleep = async (): Promise<void> => {};

interface Asked {
  method: string;
  url: string;
  headers: IncomingMessage["headers"];
  body: string;
}
type Answer = [number, string] | [number, string, Record<string, string>];

/** A fake GitHub API: every request recorded; one without the vectors' headers is a 400, as the Go test's fake. */
async function fakeApi(t: TestContext, answer: (asked: Asked) => Answer): Promise<{ url: string; asked: Asked[] }> {
  const asked: Asked[] = [];
  const server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (c: Buffer) => chunks.push(c));
    req.on("end", () => {
      const one: Asked = { method: req.method ?? "", url: req.url ?? "", headers: req.headers, body: Buffer.concat(chunks).toString("utf8") };
      asked.push(one);
      // git's push check (access) is not an API call: it sends none of the API's headers
      const git = /\.git\/info\/refs$/.test(new URL(one.url, "http://github").pathname);
      const wrong = !git && Object.entries(vectors.headers).some(([name, want]) => req.headers[name.toLowerCase()] !== want);
      const [status, body, headers = {}] = wrong ? [400, '{"message":"headers"}'] : answer(one);
      res.writeHead(status, { "Content-Type": "application/json", ...headers });
      res.end(body);
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, asked };
}

/** The request's bearer, and whether it is a JWT the test's key signed. */
function bearer(asked: Asked): { value: string; jwt: boolean } {
  const value = String(asked.headers.authorization ?? "").replace(/^Bearer /, "");
  const [header, claims, sig] = value.split(".");
  const jwt = header !== undefined && claims !== undefined && sig !== undefined &&
    verify("sha256", Buffer.from(`${header}.${claims}`), pair.publicKey, Buffer.from(sig, "base64url"));
  return { value, jwt };
}

const app = (api: string, now?: () => number) => new GitHubApp({ credential: parseAppCredential(credentialText(42)), api, sleep: noSleep, ...(now ? { now } : {}) });

test("the JWT: the vectors' header and claims for a fixed clock, signed RS256 by the App's key", () => {
  const jwt = appJwt(parseAppCredential(credentialText(vectors.jwt.app_id)), vectors.jwt.now * 1000);
  const [header, claims, sig] = jwt.split(".");
  assert.equal(Buffer.from(header ?? "", "base64url").toString(), vectors.jwt.header);
  assert.equal(Buffer.from(claims ?? "", "base64url").toString(), vectors.jwt.claims);
  assert.ok(verify("sha256", Buffer.from(`${header}.${claims}`), pair.publicKey, Buffer.from(sig ?? "", "base64url")));
  // the clock's milliseconds do not move it
  assert.equal(appJwt(parseAppCredential(credentialText(vectors.jwt.app_id)), vectors.jwt.now * 1000 + 999).split(".")[1], claims);
});

test("the credential: app_id=N, then the key; anything else refused, never quoting the key", () => {
  const pem = keyPem(pair.privateKey);
  assert.equal(parseAppCredential(credentialText(123456)).appId, 123456);
  assert.equal(parseAppCredential(`app_id=9007199254740991\r\n${pem}`).appId, 9007199254740991);
  assert.equal(parseAppCredential(`app_id=42\n\n  ${pem}\n\n`).appId, 42);
  const pkcs8 = pair.privateKey.export({ type: "pkcs8", format: "pem" }).toString();
  assert.equal(parseAppCredential(`app_id=7\n${pkcs8}`).appId, 7);
  const small = keyPem(generateKeyPairSync("rsa", { modulusLength: 1024 }).privateKey);
  for (const [name, text] of Object.entries({
    "no preamble": pem,
    "zero id": `app_id=0\n${pem}`,
    "leading zero": `app_id=012\n${pem}`,
    negative: `app_id=-1\n${pem}`,
    "not a number": `app_id=abc\n${pem}`,
    "too large": `app_id=9007199254740992\n${pem}`,
    spaces: `app_id= 12\n${pem}`,
    "two lines": `app_id=12\nx\n${pem}`,
    "no newline": `app_id=12${pem}`,
    "small key": `app_id=12\n${small}`,
    "no key": "app_id=12\n",
    oversized: `app_id=12\n${pem}${" ".repeat(16 << 10)}`,
    "other key after": `app_id=12\n${pem}${pem}`,
    "an EC key": `app_id=12\n${generateKeyPairSync("ec", { namedCurve: "P-256" }).privateKey.export({ type: "pkcs8", format: "pem" })}`,
  })) {
    assert.throws(() => parseAppCredential(text), (error: Error) => {
      assert.doesNotMatch(error.message, /MII/, `${name}: the error quotes the key`);
      return true;
    }, name);
  }
});

test("the permissions per use: the vectors'", () => {
  for (const p of vectors.permissions) {
    assert.deepEqual(permissionsFor(p.use, p.installation), p.want, `${p.use} with ${JSON.stringify(p.installation)}`);
  }
});

test("every request carries the vectors' headers and the App's JWT or the token; the mint asks the vectors' body", async (t) => {
  const { url, asked } = await fakeApi(t, (a) => {
    if (a.method === "GET" && a.url === "/repos/alice/site/installation") return [200, '{"id":77,"account":{"login":"alice"},"permissions":{}}'];
    if (a.method === "POST" && a.url === "/app/installations/77/access_tokens") {
      return [201, '{"token":"ghs_appTest0000000001","expires_at":"2030-01-01T10:00:00Z","permissions":{"contents":"write","metadata":"read"},"repositories":[{"full_name":"alice/site"}]}'];
    }
    return [404, '{"message":"Not Found"}'];
  });
  const grant = await app(url).mintUse(vectors.mint_request.repo, vectors.mint_request.use, 0);
  assert.deepEqual(grant, { token: "ghs_appTest0000000001", expiresAt: "2030-01-01T10:00:00Z", installation: 77, permissions: { contents: "write", metadata: "read" } });
  assert.deepEqual(asked.map((a) => `${a.method} ${a.url}`), ["GET /repos/alice/site/installation", "POST /app/installations/77/access_tokens"]);
  for (const a of asked) {
    for (const [name, want] of Object.entries(vectors.headers)) assert.equal(a.headers[name.toLowerCase()], want);
    assert.ok(bearer(a).jwt, `${a.method} ${a.url}: the App's JWT`);
  }
  assert.equal(asked[1]?.body, vectors.mint_request.body);
  assert.equal(asked[1]?.headers["content-type"], "application/json");
});

test("each error kind: the vectors' installation answers, mints and narrowed mints", async (t) => {
  for (const e of vectors.errors) {
    const { url } = await fakeApi(t, () => [e.code, e.body]);
    await assert.rejects(app(url).installation("alice/site"), (error: AppError) => error instanceof AppError && error.kind === e.want, `${e.code} ${e.body}`);
    // and a git token's failure says the kind
    assert.equal((await failureOf(app(url).mintUse("alice/site", "git", 0)))?.kind, e.want, `${e.code} ${e.body}: a git token`);
  }
  for (const e of vectors.mint_errors) {
    const { url } = await fakeApi(t, (a) =>
      a.method === "GET" ? (e.install_code === 404 ? [404, '{"message":"Not Found"}'] : [200, '{"id":77}']) : [e.code, e.body]);
    await assert.rejects(app(url).mintFor("alice/site", 0, permissionsFor("api")), (error: AppError) => error.kind === e.want, e.name);
  }
  for (const e of vectors.mint_repositories) {
    const list = e.repositories === "" ? "" : `,"repositories":${e.repositories}`;
    const { url } = await fakeApi(t, () => [201, `{"token":"ghs_appTest0000000001","expires_at":"2030-01-01T10:00:00Z","permissions":{}${list}}`]);
    const minted = app(url).mint(8, "alice/site", permissionsFor("api"));
    if (e.want === "") await minted;
    else await assert.rejects(minted, (error: AppError) => error.kind === e.want, e.name);
  }
  // no answer at all: unavailable, the address never in the text
  await assert.rejects(app("http://127.0.0.1:1").app(), (error: AppError) => error.kind === "unavailable" && !error.message.includes("127.0.0.1"));
});

test("the App's tokens per use, its identity and bot, and each failure GitHub answers", async (t) => {
  const token = `ghs_42_fake.installation-token-${"x".repeat(400)}.000001`;
  const appJson = '{"id":42,"slug":"abox-test","name":"abox-test","permissions":{"metadata":"read","contents":"write","issues":"write","pull_requests":"write"},"events":[]}';
  let installations = '[{"id":7,"account":{"login":"alice"}}]';
  let installation: Answer = [200, '{"id":7,"account":{"login":"alice"},"permissions":{"metadata":"read","contents":"write","workflows":"write"},"suspended_at":null}'];
  let mint: Answer | null = null;
  const { url, asked } = await fakeApi(t, (a) => {
    if (a.url === "/app") return [200, appJson];
    if (a.url.startsWith("/app/installations?")) return [200, installations];
    if (a.url === "/users/abox-test%5Bbot%5D") return [200, '{"login":"abox-test[bot]","id":4242,"type":"Bot"}'];
    if (a.url === "/repos/alice/site/installation") return installation;
    if (a.method === "POST" && /^\/app\/installations\/7\/access_tokens$/.test(a.url)) {
      if (mint) return mint;
      const body = JSON.parse(a.body) as { permissions: Record<string, string> };
      return [201, JSON.stringify({ token, expires_at: "2099-01-01T00:00:00Z", permissions: body.permissions, repositories: [{ full_name: "alice/site" }] })];
    }
    return [404, '{"message":"Not Found"}'];
  });
  const gh = app(url);
  const apiToken = { token, expiresAt: "2099-01-01T00:00:00Z", installation: 7, permissions: { contents: "read", issues: "write", metadata: "read", pull_requests: "write" } };
  assert.deepEqual(await gh.mintUse("alice/site", "api", 0), apiToken);
  assert.deepEqual(await gh.mintUse("alice/site", "git", 7), { ...apiToken, permissions: { contents: "write", metadata: "read", workflows: "write" } });
  const identity = { app_id: 42, slug: "abox-test", name: "abox-test", bot_login: "abox-test[bot]", bot_id: 4242, permissions: { contents: "write", issues: "write", metadata: "read", pull_requests: "write" }, events: [] };
  assert.deepEqual(await gh.identity(), identity);
  // the bot's id is asked with a token for the first installation, read-only
  const all = asked.find((a) => a.method === "POST" && JSON.parse(a.body).repositories === undefined);
  assert.equal(all?.body, '{"permissions":{"metadata":"read"}}');
  assert.equal(bearer(asked.find((a) => a.url.startsWith("/users/")) ?? asked[0]!).value, token);
  installations = "[]";
  assert.deepEqual(await gh.identity(), { ...identity, bot_id: null });
  // each failure the App answers from GitHub
  const api = (): Promise<unknown> => gh.mintUse("alice/site", "api", 0);
  installation = [401, '{"message":"Bad credentials"}'];
  assert.deepEqual(await failureOf(api()), { kind: "key-rejected", detail: "Bad credentials" });
  installation = [404, '{"message":"Not Found"}'];
  assert.deepEqual(await failureOf(api()), { kind: "not-installed", detail: "Not Found" });
  installation = [301, '{"message":"Moved Permanently"}'];
  assert.deepEqual(await failureOf(api()), { kind: "moved", detail: "Moved Permanently" });
  installation = [200, '{"id":7,"account":{"login":"alice"},"permissions":{},"suspended_at":"2026-01-01T00:00:00Z"}'];
  assert.deepEqual(await failureOf(api()), { kind: "suspended", detail: "the installation on alice is suspended" });
  installation = [200, '{"id":7,"account":{"login":"alice"},"permissions":{}}'];
  mint = [422, '{"message":"The permissions requested are not granted to this installation."}'];
  assert.deepEqual(await failureOf(api()), { kind: "permission-denied", detail: "The permissions requested are not granted to this installation." });
  // a stale installation id (another api token's) is looked up again; a repository that is not one is refused (a
  // `.git` name, as the host's reads refuse it)
  mint = null;
  assert.deepEqual(await gh.mintUse("alice/site", "api", 9), apiToken);
  for (const repo of ["alice", "o/site.git", "-x/site"]) assert.equal((await failureOf(gh.mintUse(repo, "api", 0)))?.kind, "bad-request", repo);
});

test("a key that does not read: every request answers key-unread, the reason without the key", async () => {
  const failed = appOf("app_id=42\n");
  assert.ok(failed instanceof AppError);
  assert.deepEqual({ kind: failed.kind, detail: failed.detail }, { kind: "key-unread", detail: "the GitHub App credential: no private key in it" });
  const tokens = new AppTokens({ app: failed });
  await assert.rejects(tokens.token("alice/site", "api"), (e: unknown) => e instanceof GitHubAppKeyError && /no private key in it/.test(e.message));
  await assert.rejects(tokens.whoami(), GitHubAppKeyError);
});

test("the cache: a second grant within the window asks nothing; one five minutes before the expiry mints again", async (t) => {
  const start = Date.parse("2030-01-01T09:00:00Z");
  let clock = start;
  let minted = 0;
  const { url, asked } = await fakeApi(t, (a) => {
    if (a.url === "/repos/alice/site/installation") return [200, '{"id":7,"account":{"login":"alice"},"permissions":{}}'];
    if (a.method === "POST") {
      minted += 1;
      const expires = new Date(clock + 60 * 60_000).toISOString().replace(/\.\d{3}Z$/, "Z");
      return [201, JSON.stringify({ token: `ghs_appTest${String(minted).padStart(10, "0")}`, expires_at: expires, permissions: {}, repositories: [{ full_name: "alice/site" }] })];
    }
    return [404, '{"message":"Not Found"}'];
  });
  const held: string[] = [];
  const tokens = new AppTokens({ app: app(url, () => clock), now: () => clock, onToken: (token) => held.push(token) });
  const first = await tokens.grant("alice/site", "api");
  assert.equal(first.token, "ghs_appTest0000000001");
  assert.equal(first.expiresAt, start + 60 * 60_000);
  clock = start + 30 * 60_000;
  assert.equal((await tokens.grant("alice/site", "api")).token, first.token);
  assert.equal(minted, 1, "a second grant within the window asks nothing");
  clock = first.expiresAt - 5 * 60_000;
  const renewed = await tokens.grant("alice/site", "api");
  assert.equal(renewed.token, "ghs_appTest0000000002");
  assert.equal(minted, 2, "five minutes before the expiry it mints again");
  // the installation id it cached is passed back: an api token asks no second lookup
  assert.deepEqual(asked.map((a) => `${a.method} ${a.url}`), [
    "GET /repos/alice/site/installation",
    "POST /app/installations/7/access_tokens",
    "POST /app/installations/7/access_tokens",
  ]);
  // a git token is its own (another use), and every token minted reaches the redaction
  assert.notEqual((await tokens.grant("alice/site", "git")).token, renewed.token);
  assert.deepEqual(held, ["ghs_appTest0000000001", "ghs_appTest0000000002", "ghs_appTest0000000003"]);
});

// ---------------------------------------------------------------------------------------------------------------------
// The chassis's reads in App mode (reads.ts)

interface FakeRepo {
  name: string;
  default_branch?: string;
  private?: boolean;
  files?: Record<string, string>;
  dirs?: string[];
  /** No commit yet: GitHub's contents answer 404 "This repository is empty." (or 409, from its git endpoints). */
  empty?: 404 | 409;
}

interface FakeInstallation {
  id: number;
  account: string;
  type?: "User" | "Organization";
  /** What its owner accepted (default: all abox needs). */
  permissions?: Record<string, string>;
  suspended?: boolean;
  /** Its repositories' listing is refused (403). */
  unlisted?: boolean;
  repos: FakeRepo[];
}

interface FakeGitHub {
  /** `GET /app`'s fields over the default App's (abox-test, what abox needs, no events). */
  app?: Record<string, unknown>;
  /** GitHub refuses the App's key: every call with its JWT is a 401. */
  rejectKey?: boolean;
  /** `GET /app`'s answer instead of the App. */
  appAnswer?: Answer;
  installations: FakeInstallation[];
  /** `GET /repos/O/N/installation`'s answer instead of the world's, when it gives one. */
  installationAnswer?: (slug: string) => Answer | undefined;
}

const NEEDED = { metadata: "read", contents: "write", issues: "write", pull_requests: "write" };
const NOT_FOUND: Answer = [404, '{"message":"Not Found"}'];

/**
 * GitHub's App API over installations: the App, its installations (paged), an installation per repository, tokens (a
 * narrowed one covers its one repository), an installation's repositories (paged), a repository, its root and files.
 */
function githubOf(world: FakeGitHub): (asked: Asked) => Answer {
  const tokens = new Map<string, { installation: FakeInstallation; only: string | null }>();
  let minted = 0;
  const page = <T>(list: T[], url: URL): T[] => {
    const per = Number(url.searchParams.get("per_page") ?? 30);
    const n = Number(url.searchParams.get("page") ?? 1);
    return list.slice((n - 1) * per, n * per);
  };
  const find = (owner: string, name: string) => {
    for (const installation of world.installations) {
      const repo = installation.account.toLowerCase() === owner.toLowerCase() ? installation.repos.find((r) => r.name === name) : undefined;
      if (repo) return { installation, repo };
    }
    return null;
  };
  const account = (i: FakeInstallation) => ({ login: i.account, type: i.type ?? "User" });
  return (a) => {
    const url = new URL(a.url, "http://github");
    const path = url.pathname;
    let m: RegExpExecArray | null;
    if (world.rejectKey && bearer(a).jwt) return [401, '{"message":"Bad credentials"}'];
    if (path === "/app" && world.appAnswer) return world.appAnswer;
    if (path === "/app") return [200, JSON.stringify({ id: 42, slug: "abox-test", name: "abox-test", permissions: NEEDED, events: [], ...world.app })];
    if (path === "/app/installations") {
      return [200, JSON.stringify(page(world.installations, url).map((i) => ({ id: i.id, account: account(i), permissions: i.permissions ?? NEEDED })))];
    }
    if ((m = /^\/users\/(.+)$/.exec(path))) return [200, JSON.stringify({ login: decodeURIComponent(m[1] ?? ""), id: 4242, type: "Bot" })];
    if ((m = /^\/repos\/([^/]+)\/([^/]+)\/installation$/.exec(path))) {
      const given = world.installationAnswer?.(`${m[1]}/${m[2]}`);
      if (given) return given;
      const found = find(m[1] ?? "", m[2] ?? "");
      if (!found) return NOT_FOUND;
      const i = found.installation;
      return [200, JSON.stringify({ id: i.id, account: account(i), permissions: i.permissions ?? NEEDED, suspended_at: i.suspended ? "2026-01-01T00:00:00Z" : null })];
    }
    if ((m = /^\/app\/installations\/(\d+)\/access_tokens$/.exec(path)) && a.method === "POST") {
      const installation = world.installations.find((i) => i.id === Number(m?.[1]));
      if (!installation) return NOT_FOUND;
      if (installation.suspended) return [403, '{"message":"This installation has been suspended"}'];
      const body = JSON.parse(a.body) as { permissions: Record<string, string>; repositories?: string[] };
      const only = body.repositories?.[0];
      if (only !== undefined && !installation.repos.some((r) => r.name === only)) {
        return [422, '{"message":"There is at least one repository that does not exist or is not accessible to the parent installation."}'];
      }
      minted += 1;
      const token = `ghs_appTest${String(minted).padStart(10, "0")}`;
      tokens.set(token, { installation, only: only === undefined ? null : `${installation.account}/${only}` });
      return [201, JSON.stringify({
        token, expires_at: "2099-01-01T00:00:00Z", permissions: body.permissions,
        ...(only !== undefined ? { repositories: [{ full_name: `${installation.account}/${only}` }] } : {}),
      })];
    }
    if ((m = /^\/([^/]+)\/([^/]+)\.git\/info\/refs$/.exec(path))) {
      // git's push check (access): a token minted for the repository's installation, as basic auth
      const basic = Buffer.from(String(a.headers.authorization ?? "").replace(/^Basic /, ""), "base64").toString("utf8");
      const git = tokens.get(basic.replace(/^x-access-token:/, ""));
      if (!git) return [401, '{"message":"Bad credentials"}'];
      const found = find(m[1] ?? "", m[2] ?? "");
      return found && found.installation === git.installation ? [200, "001f# service=git-receive-pack\n0000"] : NOT_FOUND;
    }
    const held = tokens.get(bearer(a).value);
    if (path === "/installation/repositories") {
      if (!held) return [401, '{"message":"Bad credentials"}'];
      if (held.installation.unlisted) return [403, '{"message":"Resource not accessible by integration"}'];
      const i = held.installation;
      return [200, JSON.stringify({ total_count: i.repos.length, repositories: page(i.repos, url).map((r) =>
        ({ full_name: `${i.account}/${r.name}`, default_branch: r.default_branch ?? "main", private: r.private ?? false })) })];
    }
    if ((m = /^\/repos\/([^/]+)\/([^/]+)(\/contents\/(.*))?$/.exec(path))) {
      if (!held) return [401, '{"message":"Bad credentials"}'];
      const slug = `${m[1]}/${m[2]}`;
      const found = find(m[1] ?? "", m[2] ?? "");
      if (!found || found.installation !== held.installation || (held.only !== null && held.only.toLowerCase() !== slug.toLowerCase())) return NOT_FOUND;
      const repo = found.repo;
      if (m[3] === undefined) return [200, JSON.stringify({ full_name: slug, default_branch: repo.default_branch ?? "main", private: repo.private ?? false })];
      const name = decodeURIComponent(m[4] ?? "");
      if (name === "") {
        if (repo.empty === 404) return [404, '{"message":"This repository is empty.","status":"404"}'];
        if (repo.empty === 409) return [409, '{"message":"Git Repository is empty.","status":"409"}'];
        return [200, JSON.stringify([...(repo.dirs ?? []).map((n) => ({ name: n, type: "dir" })), ...Object.keys(repo.files ?? {}).map((n) => ({ name: n, type: "file" }))])];
      }
      const text = repo.files?.[name];
      if (text === undefined) return NOT_FOUND;
      return [200, JSON.stringify({ encoding: "base64", content: Buffer.from(text).toString("base64").replace(/(.{60})/g, "$1\n") })];
    }
    return NOT_FOUND;
  };
}

/** The host in App mode over a fake GitHub: its tokens' App client asks it; each token minted is held. */
async function appHost(t: TestContext, world: FakeGitHub): Promise<{ host: GitHubHost; tokens: AppTokens; asked: Asked[]; held: string[] }> {
  const { url, asked } = await fakeApi(t, githubOf(world));
  const client = app(url);
  const held: string[] = [];
  const tokens = new AppTokens({ app: client, onToken: (token) => void held.push(token) });
  return { host: new GitHubHost({ gh: {} as HostClient, tokens }), tokens, asked, held };
}

const refusedWith = (text: string) => (error: unknown): boolean => {
  assert.ok(error instanceof HostError, String(error));
  assert.deepEqual([error.kind, error.message], ["refused", text]);
  return true;
};

const ALICE: FakeInstallation = {
  id: 7, account: "alice", repos: [
    { name: "site", default_branch: "trunk", private: true, files: { "package.json": '{"scripts":{}}', "notes.txt": "" }, dirs: ["src"] },
    { name: "api" },
    { name: "new", empty: 404 },
    { name: "fresh", empty: 409 },
  ],
};

test("App mode: the server's App credential carries its client for the reads, or why its key does not read", () => {
  const dir = mkdtempSync("/tmp/abox-app-");
  try {
    const redactor = new Redactor();
    writeFileSync(join(dir, "github_app_key"), credentialText(42));
    const tokens = tokensFromEnv({ GITHUB_AUTH: "app", CREDENTIALS_DIRECTORY: dir }, { redactor, api: "http://127.0.0.1:1" });
    assert.ok(tokens instanceof AppTokens && tokens.app instanceof GitHubApp);
    writeFileSync(join(dir, "github_app_key"), "app_id=42\n");
    const bad = tokensFromEnv({ GITHUB_AUTH: "app", CREDENTIALS_DIRECTORY: dir }, { redactor });
    assert.ok(bad instanceof AppTokens && bad.app instanceof AppError);
    assert.equal(bad.app.detail, "the GitHub App credential: no private key in it");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("App mode repos: every installation's repositories, a suspended or unlisted one a note; paging past 100, truncated at 500", async (t) => {
  const world: FakeGitHub = {
    installations: [
      ALICE,
      { id: 9, account: "acme", type: "Organization", suspended: true, repos: [{ name: "web" }] },
      { id: 11, account: "bob", unlisted: true, repos: [{ name: "z" }] },
      { id: 12, account: "carol", permissions: { metadata: "read", contents: "read" }, repos: [{ name: "read-only", private: true }] },
    ],
  };
  const { host, held } = await appHost(t, world);
  assert.deepEqual(await host.repos(), {
    repos: [
      { slug: "alice/api", default_branch: "main", can_push: true, private: false },
      { slug: "alice/fresh", default_branch: "main", can_push: true, private: false },
      { slug: "alice/new", default_branch: "main", can_push: true, private: false },
      { slug: "alice/site", default_branch: "trunk", can_push: true, private: true },
      { slug: "carol/read-only", default_branch: "main", can_push: false, private: true },
    ],
    truncated: false,
    notes: [
      "installation 9 (acme): could not list its repositories: suspended: This installation has been suspended",
      "installation 11 (bob): could not list its repositories: permission-denied: Resource not accessible by integration",
    ],
  });
  assert.ok(held.length >= 3, "each listing's token is held for the redaction");
  // ghapp_test.go: 103 repositories on two pages; five full pages are all it reads
  for (const [count, truncated] of [[103, false], [500, true], [501, true]] as const) {
    const many = await appHost(t, { installations: [{ id: 7, account: "alice", repos: Array.from({ length: count }, (_, i) => ({ name: `r${String(i).padStart(3, "0")}` })) }] });
    const list = await many.host.repos();
    assert.deepEqual([list.repos.length, list.truncated], [Math.min(count, 500), truncated], `${count}`);
    assert.equal(many.asked.filter((a) => a.url.startsWith("/installation/repositories?")).length, Math.min(Math.ceil((count + 1) / 100), 5), `${count}`);
  }
  // the installations' own listing refused: the key's failure, its hint
  const rejected = await appHost(t, { installations: [ALICE], rejectKey: true });
  await assert.rejects(rejected.host.repos(), (error: unknown) => error instanceof HostError && error.kind === "auth" && error.hint === "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.");
});

test("App mode repo and files: a repository, its root and texts; empty (404 and 409), not installed, suspended, refused", async (t) => {
  const { host, tokens, held, asked } = await appHost(t, {
    installations: [ALICE, { id: 9, account: "acme", type: "Organization", suspended: true, repos: [{ name: "web" }] }],
  });
  // whoami first (the service's first health asks it): the App's slug, which the not-installed text links
  assert.equal((await tokens.whoami()).bot_login, "abox-test[bot]");
  assert.deepEqual(await host.repo({ slug: "alice/site" }), { slug: "alice/site", exists: true, default_branch: "trunk", can_push: true, private: true });
  // one token for the read alone, narrowed to the repository, read-only
  const mint = asked.filter((a) => a.method === "POST").at(-1);
  assert.equal(mint?.body, '{"permissions":{"contents":"read","metadata":"read"},"repositories":["site"]}');
  await assert.rejects(host.repo({ slug: "carol/x" }),
    refusedWith("the GitHub App is not installed on carol/x: https://github.com/apps/abox-test/installations/new"));
  await assert.rejects(host.repo({ slug: "acme/web" }), refusedWith("the GitHub App's installation for acme/web is suspended"));
  assert.deepEqual(await host.files({ slug: "alice/site", names: ["package.json", "notes.txt", "src", "Makefile"] }), {
    empty: false,
    root: [{ name: "src", type: "dir" }, { name: "package.json", type: "file" }, { name: "notes.txt", type: "file" }],
    // an empty file is a text too (the Go client's FileText)
    files: [{ name: "package.json", text: '{"scripts":{}}' }, { name: "notes.txt", text: "" }],
  });
  // GitHub's 404 on an empty repository's contents asks the repository; a 409 is empty at once
  assert.deepEqual(await host.files({ slug: "alice/new", names: ["package.json"] }), { empty: true, root: [], files: [] });
  assert.deepEqual(await host.files({ slug: "alice/fresh" }), { empty: true, root: [], files: [] });
  const empties = asked.filter((a) => a.method === "GET" && /^\/repos\/alice\/(new|fresh)/.test(a.url)).map((a) => a.url);
  assert.deepEqual(empties, ["/repos/alice/new/installation", "/repos/alice/new/contents/", "/repos/alice/new",
    "/repos/alice/fresh/installation", "/repos/alice/fresh/contents/"]);
  await assert.rejects(host.files({ slug: "carol/x" }), refusedWith("the GitHub App is not installed on carol/x: https://github.com/apps/abox-test/installations/new"));
  // no token is cached for the reads, and agentd's view of the App is as it was: no repository marked unavailable
  assert.deepEqual((await host.health()).unavailable, {});
  assert.equal(new Set(held).size, held.length);
});

// GitHub's silence or its rate limit says nothing about the key: `checks` fails as the host does, never with a row
test("App mode checks: no answer, a 503 and a rate limit are the host's failure, not the key's", async (t) => {
  const o: FakeInstallation = { id: 7, account: "o", repos: [{ name: "r" }] };
  const failed = async (world: Omit<FakeGitHub, "installations">): Promise<(string | undefined)[]> => {
    const { host } = await appHost(t, { installations: [o], ...world });
    const error = await host.checks({ repos: ["o/r"], managed: ["o/r"] }).then(() => null, (e: unknown) => e);
    assert.ok(error instanceof HostError, String(error));
    return [error.kind, error.hint ?? error.message];
  };
  const down: Answer = [503, '{"message":"Service Unavailable"}'];
  const limited: Answer = [429, '{"message":"API rate limit exceeded"}'];
  const words = `GitHub answered 503: Service Unavailable. ${NO_ANSWER_HINT}`;
  assert.deepEqual(await failed({ appAnswer: down }), ["transient", words]);
  assert.deepEqual(await failed({ appAnswer: limited }), ["rate", "GitHub rate-limited the App; try again later"]);
  // once GitHub accepted the key, one repository's failed read is that row's alone, and the other rows stay
  const one = async (answer: Answer) => {
    const { host } = await appHost(t, { installations: [{ ...o, repos: [{ name: "r" }, { name: "s" }] }], installationAnswer: (slug) => (slug === "o/s" ? answer : undefined) });
    const { checks } = await host.checks({ repos: ["o/r", "o/s"], managed: ["o/r", "o/s"] });
    assert.equal(checks[0]?.level, "ok");
    assert.equal(checks.find((row) => row.name === "github access o/r")?.level, "ok");
    const row = checks.find((r) => r.name === "github app install");
    return `${row?.level}: ${row?.text}`;
  };
  assert.equal(await one(down), `warn: not checked: ${words}`);
  assert.equal(await one(limited), "warn: not checked: GitHub rate-limited the App; try again later");
  assert.equal(await one([451, '{"message":"Repository access blocked"}']), "fail: GitHub refused the App on o/s: GitHub answered 451: Repository access blocked");
  const silent = new GitHubHost({ gh: {} as HostClient, tokens: new AppTokens({ app: app("http://127.0.0.1:1") }) });
  await assert.rejects(silent.checks({ repos: ["o/r"] }), (e: unknown) => e instanceof HostError && e.kind === "transient" && e.hint === `no answer from GitHub. ${NO_ANSWER_HINT}`);
});

const KEY_REJECTED = "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.";

test("App mode checks: the doctor's rows when all is well, and when something is wrong (checks_github_test.go's texts)", async (t) => {
  const rows = async (world: FakeGitHub, repos: string[], managed: string[]) =>
    (await (await appHost(t, world)).host.checks({ repos, managed })).checks;
  const o: FakeInstallation = { id: 7, account: "o", repos: [{ name: "r" }, { name: "t" }] };
  assert.deepEqual(await rows({ installations: [o] }, ["o/r"], ["o/r", "o/t"]), [
    { name: "github credential", level: "ok", text: "sealed; App key accepted (app abox-test, acting as abox-test[bot])", about: "credential" },
    { name: "github app permissions", level: "ok", text: "what abox needs, nothing more" },
    { name: "github app install", level: "ok", text: "on every enabled repository (1)" },
    { name: "installation reach", level: "ok", text: "only the configured repositories" },
    { name: "github access o/r", level: "ok", text: "can push and open pull requests", about: "access", repo: "o/r" },
  ]);
  // permissions beyond, events, not installed, and an installation that can see more (past 500: "and more")
  const wide: FakeInstallation = { id: 8, account: "alice", repos: Array.from({ length: 500 }, (_, i) => ({ name: `r${String(i).padStart(3, "0")}` })) };
  const wrong = await rows({ app: { permissions: { ...NEEDED, administration: "write" }, events: ["push", "issues"] }, installations: [wide] }, ["o/r"], ["o/r"]);
  assert.deepEqual(wrong.slice(0, 4), [
    { name: "github credential", level: "ok", text: "sealed; App key accepted (app abox-test, acting as abox-test[bot])", about: "credential" },
    { name: "github app permissions", level: "warn", text: "the App has more permissions than abox needs: administration write. Remove the extra ones in the App's settings" },
    { name: "github app events", level: "warn", text: "the App subscribes to 2 event(s), but abox needs none. Turn its webhook off in the App's settings" },
    { name: "github app install", level: "fail", text: "o/r not installed. Install or fix it at https://github.com/apps/abox-test/installations/new" },
  ]);
  assert.equal(wrong[4]?.name, "installation reach");
  assert.equal(wrong[4]?.level, "warn");
  assert.match(wrong[4]?.text ?? "", /^the App can also see alice\/r000 alice\/r001 .* alice\/r499 \(and more\): least privilege says to install it on the configured repositories only$/);
  // a permission the App lacks: the probe stopped there
  assert.deepEqual(await rows({ app: { permissions: { metadata: "read", contents: "write", pull_requests: "write" } }, installations: [o] }, ["o/r"], ["o/r"]), [
    { name: "github credential", level: "ok", text: "sealed; App key accepted (app abox-test, acting as abox-test[bot])", about: "credential" },
    { name: "github app permissions", level: "fail", text: "the App lacks issues. Add the missing permissions in the App's settings on GitHub, under Permissions" },
  ]);
  // the key rejected; the key that does not read
  assert.deepEqual(await rows({ rejectKey: true, installations: [o] }, ["o/r"], []), [{ name: "github credential", level: "fail", text: KEY_REJECTED, about: "credential" }]);
  const unread = new AppTokens({ app: new AppError("key-unread", "the GitHub App credential: no private key in it") });
  assert.deepEqual((await new GitHubHost({ gh: {} as HostClient, tokens: unread }).checks({ repos: ["o/r"] })).checks, [{
    name: "github credential", level: "fail",
    text: "The box cannot read its App key. Run sudo abox github app to give a new key.",
    about: "credential",
  }]);
  // the box's clock; a refusal that is not the key's
  assert.deepEqual(await rows({ appAnswer: [401, '{"message":"\'Issued at\' claim (\'iat\') must be an Integer"}'], installations: [o] }, ["o/r"], []),
    [{ name: "github credential", level: "fail", text: HINTS.clock, about: "credential" }]);
  assert.deepEqual(await rows({ appAnswer: [403, '{"message":"Blocked"}'], installations: [o] }, ["o/r"], []),
    [{ name: "github credential", level: "fail", text: "GitHub refused the App: Blocked", about: "credential" }]);
  assert.deepEqual((await rows({ installations: [o], installationAnswer: () => [403, '{"message":"Blocked"}'] }, ["o/r"], ["o/r"])).find((row) => row.name === "github app install"),
    { name: "github app install", level: "fail", text: "GitHub refused the App on o/r: Blocked" });
  // the suspended, the permissions not accepted, the moved: each said, a failure
  const mixed = await rows({
    installations: [o, { id: 9, account: "acme", suspended: true, repos: [{ name: "s" }] },
      { id: 10, account: "bob", permissions: { metadata: "read", contents: "write", issues: "write" }, repos: [{ name: "q" }] }],
    installationAnswer: (slug) => (slug === "o/m" ? [301, '{"message":"Moved Permanently"}'] : undefined),
  }, ["o/r", "acme/s", "bob/q", "o/m"], ["o/r", "acme/s", "bob/q", "o/m", "o/t"]);
  assert.deepEqual(mixed.find((row) => row.name === "github app install"), { name: "github app install", level: "fail",
    text: "acme/s: the installation is suspended; bob/q: the installation has not accepted pull_requests; o/m was renamed or transferred" +
      ". Install or fix it at https://github.com/apps/abox-test/installations/new" });
});

// one access row per enabled repository, from git's own push check with a token of the repository's installation
test("App mode checks: the access rows, with and without push on one of two repositories", async (t) => {
  const { host } = await appHost(t, { installations: [
    { id: 7, account: "o", repos: [{ name: "r" }] },
    { id: 9, account: "bob", permissions: { ...NEEDED, contents: "read" }, repos: [{ name: "q" }] },
  ] });
  const rows = (await host.checks({ repos: ["o/r", "bob/q"], managed: ["o/r", "bob/q"] })).checks.filter((row) => row.name.startsWith("github access"));
  assert.deepEqual(rows, [
    { name: "github access o/r", level: "ok", text: "can push and open pull requests", about: "access", repo: "o/r" },
    { name: "github access bob/q", level: "fail", text: "cannot push. Accept the GitHub App's Contents write permission in its installation settings for bob/q", about: "access", repo: "bob/q" },
  ]);
});

test("App mode checks: a partial installation links each owner's page", async (t) => {
  const checks = async (world: FakeGitHub, repos: string[]) => (await (await appHost(t, world)).host.checks({ repos, managed: repos })).checks;
  const install = (rows: Array<{ name: string; level: string; text: string }>) => rows.filter((row) => row.name === "github app install");
  const o: FakeInstallation = { id: 7, account: "o", repos: [{ name: "r" }] };
  assert.deepEqual(install(await checks({ installations: [o] }, ["o/r", "o/s", "bob/z"])), [{ name: "github app install", level: "warn",
    text: "on 1 of 3 enabled repositories; not watched: o/s (add it to the App's installation: https://github.com/settings/installations/7); " +
      "bob/z (add it to the App's installation: https://github.com/apps/abox-test/installations/new)" }]);
  assert.deepEqual(install(await checks({ installations: [{ ...o, type: "Organization" }] }, ["o/r", "o/s", "o/u"])), [{ name: "github app install", level: "warn",
    text: "on 1 of 3 enabled repositories; not watched: o/s, o/u (add them to the App's installation: https://github.com/organizations/o/settings/installations/7)" }]);
  // a suspended installation among them is a failure, not a partial installation
  const suspended = install(await checks({ installations: [o, { id: 9, account: "acme", suspended: true, repos: [{ name: "s" }] }] }, ["o/r", "acme/s", "o/s"]));
  assert.equal(suspended[0]?.level, "fail");
  assert.match(suspended[0]?.text ?? "", /^acme\/s: the installation is suspended; o\/s not installed\. Install or fix it at /);
});
