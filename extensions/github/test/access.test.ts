// The access read (repo-host@1's GET /repo/access) of the github extension, per mode on fake GitHubs: a
// token's (classic or fine-grained) through a Fetch in process, the App's through a local HTTP server. Push is git's
// receive-pack check with the credential as basic auth, its status only; pull requests per kind (an empty POST for a
// fine-grained token); a minute's cache per repository and question; a success clears the App's cached problem. The
// contract's fake answers it from its seed, and a host without it refuses it with 404.
import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import { FIXTURE, fakeRepoHost } from "../../../contracts/repo-host@1/fake.ts";
import { GitHub } from "../src/api/client.ts";
import { GitHubApp } from "../src/auth/app.ts";
import { parseAppCredential } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { PatTokens } from "../src/auth/token.ts";
import { HINTS } from "../src/auth/hints.ts";
import { HostError } from "../contracts/trigger@1/types.ts";
import { NO_ANSWER_HINT } from "../src/http/errors.ts";
import { ACCESS_CACHE_MS, ACCESS_REFUSED_MS, NOT_CHECKED, gitWebOf } from "../src/host/access.ts";
import { GitHubHost } from "../src/host/host.ts";
import type { Fetch } from "../src/http/rest.ts";

const TOKEN = "ghp_accessTestToken0123456789";
const API = "http://127.0.0.1:9";
const BASIC = (password: string): string => `Basic ${Buffer.from(`x-access-token:${password}`).toString("base64")}`;

interface TokenWorld {
  /** The classic token's scopes header; null: a fine-grained token (no header). */
  scopes: string | null;
  /** The receive-pack check's status. */
  refs: number;
  /** The empty POST's answer (a fine-grained token's pull requests). */
  pulls?: { status: number; message?: string; accepted?: string };
  /** Per repository, over `refs` and `pulls` (the doctor's rows). */
  refsOf?: Record<string, number>;
  pullsOf?: Record<string, { status: number; message?: string; accepted?: string }>;
  /** How far the clock moves at each push check (the doctor's budget). */
  refsMs?: number;
  /** The repositories it holds (acme/web by default): another's push check is a 404. */
  repos?: string[];
  /** `GET /user`'s answer when not the token's login (`none`: no answer at all). */
  user?: { status: number; message: string; headers?: Record<string, string> } | "none";
}

/** A token's host on a fake GitHub in process: what it was asked (`calls`) and with which Authorization (`auth`). */
function tokenHost(world: TokenWorld, clock: { now: number } = { now: 1_000_000 }) {
  const calls: string[] = [];
  const auth: string[] = [];
  const urls: string[] = [];
  const fetch: Fetch = async (url, init) => {
    const target = new URL(url);
    const headers = new Headers(init.headers);
    const method = init.method ?? "GET";
    calls.push(`${method} ${target.pathname}${target.search}`);
    auth.push(headers.get("authorization") ?? "");
    urls.push(url);
    const json = (status: number, body: unknown, extra: Record<string, string> = {}) =>
      new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...extra } });
    if (method === "GET" && target.pathname === "/user") {
      if (world.user === "none") throw new TypeError("fetch failed");
      if (world.user !== undefined) return json(world.user.status, { message: world.user.message }, world.user.headers ?? {});
      return json(200, { login: "octobot" }, world.scopes === null ? {} : { "X-OAuth-Scopes": world.scopes });
    }
    const refs = /^\/(acme\/[^/]+)\.git\/info\/refs$/.exec(target.pathname);
    if (method === "GET" && refs) {
      assert.equal(target.search, "?service=git-receive-pack");
      assert.equal(headers.get("authorization"), BASIC(TOKEN), "the token as git sends it");
      clock.now += world.refsMs ?? 0;
      const slug = refs[1] ?? "";
      const status = world.refsOf?.[slug] ?? ((world.repos ?? ["acme/web"]).includes(slug) ? world.refs : 404);
      return new Response(status === 200 ? "001f# service=git-receive-pack\n0000" : "denied", { status });
    }
    const posted = /^\/repos\/(acme\/[^/]+)\/pulls$/.exec(target.pathname);
    if (method === "POST" && posted) {
      assert.equal(init.body, "{}", "the empty POST");
      const pulls = world.pullsOf?.[posted[1] ?? ""] ?? world.pulls ?? { status: 422, message: "Validation Failed" };
      return json(pulls.status, { message: pulls.message ?? "" }, pulls.accepted ? { "X-Accepted-GitHub-Permissions": pulls.accepted } : {});
    }
    return json(404, { message: "Not Found" });
  };
  const tokens = new PatTokens(TOKEN);
  const host = new GitHubHost({ gh: new GitHub({ tokens, api: API, fetch }), tokens, api: API, fetch, identity: { login: "octobot", author: null }, now: () => clock.now });
  return { host, calls, auth, urls, clock };
}

test("a classic token with push: push and pull requests yes, its login and kind; the token only in the basic header", async () => {
  const { host, calls, urls } = tokenHost({ scopes: "repo", refs: 200 });
  const answer = await host.access({ slug: "acme/web", change: "1" });
  assert.deepEqual(answer, { push: { ok: true }, change: { ok: true }, login: "octobot", kind: "classic", credential: "The box's token" });
  assert.deepEqual(calls, ["GET /user", "GET /acme/web.git/info/refs?service=git-receive-pack"], "a classic token's pull requests ask nothing more");
  assert.ok(urls.every((url) => !url.includes(TOKEN)), "never in a URL");
  // push alone: no change field
  assert.deepEqual(await host.access({ slug: "acme/other" }).catch(() => null), {
    push: { ok: false, why: "Check that acme/other exists, and give octobot write access to it on GitHub." }, login: "octobot", kind: "classic", credential: "The box's token",
  });
});

test("a classic token read-only (403) and without access (404): no push, the fix named for its account", async () => {
  const readOnly = await tokenHost({ scopes: "repo, read:org", refs: 403 }).host.access({ slug: "acme/web", change: "1" });
  assert.deepEqual(readOnly, {
    push: { ok: false, why: "Give octobot write access to acme/web on GitHub." },
    change: { ok: false, why: "Give octobot write access to acme/web on GitHub." },
    login: "octobot",
    kind: "classic",
    credential: "The box's token",
  });
  const none = await tokenHost({ scopes: "repo", refs: 404 }).host.access({ slug: "acme/web" });
  assert.equal(none.push.ok, false);
  assert.match(none.push.why ?? "", /Check that acme\/web exists, and give octobot write access/);
  assert.ok(!JSON.stringify([readOnly, none]).includes(TOKEN));
});

test("a fine-grained token's pull requests: the empty POST's 403 is no (the permission named), 422 yes, 500 not checked", async () => {
  const refused = tokenHost({ scopes: null, refs: 200, pulls: { status: 403, message: "Resource not accessible by personal access token", accepted: "pull_requests=write" } });
  assert.deepEqual(await refused.host.access({ slug: "acme/web", change: "1" }), {
    push: { ok: true },
    change: { ok: false, why: "Grant the fine-grained token the permission pull_requests=write on acme/web on GitHub." },
    login: "octobot",
    kind: "fine-grained",
    credential: "The box's token",
  });
  assert.equal(refused.auth[2], `Bearer ${TOKEN}`, "the POST carries the token in its header");
  const granted = tokenHost({ scopes: null, refs: 200, pulls: { status: 422, message: "Validation Failed" } });
  assert.deepEqual((await granted.host.access({ slug: "acme/web", change: "1" })).change, { ok: true });
  const unknown = tokenHost({ scopes: null, refs: 200, pulls: { status: 500, message: "boom" } });
  assert.deepEqual((await unknown.host.access({ slug: "acme/web", change: "1" })).change, { ok: true, why: NOT_CHECKED });
  // not asked: no POST at all
  const pushOnly = tokenHost({ scopes: null, refs: 403 });
  assert.deepEqual(await pushOnly.host.access({ slug: "acme/web" }), {
    push: { ok: false, why: "Grant the fine-grained token Contents write access on acme/web on GitHub." }, login: "octobot", kind: "fine-grained", credential: "The box's token",
  });
  assert.ok(!pushOnly.calls.some((call) => call.startsWith("POST")));
});

test("the cache: a second read within a minute asks GitHub nothing; past it, again; a refs answer it cannot read is transient", async () => {
  const world = tokenHost({ scopes: "repo", refs: 200 });
  await world.host.access({ slug: "acme/web", change: "1" });
  const asked = world.calls.length;
  await world.host.access({ slug: "acme/web", change: "1" });
  assert.equal(world.calls.length, asked, "within the minute");
  await world.host.access({ slug: "acme/web" });
  assert.equal(world.calls.length, asked + 2, "another question is its own");
  world.clock.now += ACCESS_CACHE_MS + 1;
  await world.host.access({ slug: "acme/web", change: "1" });
  assert.equal(world.calls.length, asked + 4, "past the minute");
  await assert.rejects(tokenHost({ scopes: "repo", refs: 500 }).host.access({ slug: "acme/web" }), (error: Error & { kind?: string }) => {
    assert.equal(error.kind, "transient");
    assert.match(error.message, /HTTP 500 to the push check of acme\/web/);
    return true;
  });
  await assert.rejects(world.host.access({ slug: "not a slug" }), /not a GitHub repository/);
  assert.equal(gitWebOf("https://api.github.com/"), "https://github.com");
});

const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const credential = parseAppCredential(`app_id=42\n${pair.privateKey.export({ type: "pkcs1", format: "pem" }).toString()}`);

interface AppWorld {
  installed: boolean;
  permissions: Record<string, string>;
  refs: number;
  mints: number;
  refsAuth: string[];
  /** GitHub's accounts by login; with them the App lists its installation. */
  users?: Record<string, unknown>;
}

/** The App's host on a local fake GitHub (the App's own calls are real HTTP). */
async function appHost(t: TestContext, world: AppWorld) {
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const url = new URL(req.url ?? "", "http://github");
      let answer: [number, unknown] = [404, { message: "Not Found" }];
      if (url.pathname === "/app") answer = [200, { id: 42, slug: "abox-app", name: "abox", permissions: {}, events: [] }];
      else if (url.pathname === "/app/installations") answer = [200, world.users ? [{ id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read" } }] : []];
      else if (url.pathname.startsWith("/users/") && world.users?.[url.pathname.slice(7)] !== undefined) answer = [200, world.users[url.pathname.slice(7)]];
      else if (url.pathname === "/repos/o/r/installation" && world.installed) {
        answer = [200, { id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read", ...world.permissions } }];
      } else if (url.pathname === "/app/installations/7/access_tokens") {
        world.mints += 1;
        answer = [201, { token: `ghs_${String(world.mints).padStart(36, "0")}`, expires_at: "2099-01-01T00:00:00Z", repositories: [{ full_name: "o/r" }] }];
      } else if (url.pathname === "/o/r.git/info/refs") {
        world.refsAuth.push(req.headers.authorization ?? "");
        answer = [world.refs, world.refs === 200 ? "ok" : { message: "denied" }];
      }
      res.writeHead(answer[0], { "Content-Type": "application/json" });
      res.end(JSON.stringify(answer[1]));
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const tokens = new AppTokens({ app: new GitHubApp({ credential, api: url, sleep: async () => {} }), repoRetryMs: 600_000 });
  const identify = async () => ({ login: (await tokens.whoami()).bot_login, author: null });
  const clock = { now: 1_000_000 };
  return { host: new GitHubHost({ gh: new GitHub({ tokens, api: url }), tokens, identify, now: () => clock.now }), tokens, clock };
}

test("account is a person's number on GitHub, read with a token and as the App; a login that is no person's is refused", async (t) => {
  const users: Record<string, unknown> = {
    alice: { login: "Alice", id: 583231, type: "User" }, acme: { login: "acme", id: 9, type: "Organization" }, moved: { login: "other", id: 10, type: "User" },
  };
  const paths: string[] = [];
  const fetch: Fetch = async (url) => {
    const path = new URL(url).pathname;
    paths.push(path);
    const user = users[path.slice("/users/".length)];
    return new Response(JSON.stringify(user ?? { message: "Not Found" }), { status: user === undefined ? 404 : 200, headers: { "Content-Type": "application/json" } });
  };
  const tokens = new PatTokens(TOKEN);
  const app = await appHost(t, appWorld({ users }));
  for (const host of [new GitHubHost({ gh: new GitHub({ tokens, api: API, fetch }), tokens, api: API, fetch }), app.host]) {
    assert.deepEqual(await host.account({ handle: "alice" }), { account: "583231" });
    for (const [handle, why] of [["acme", /acme is not a person's account/], ["moved", /moved is not a person's account/], ["nobody", /no account nobody/], ["../user", /not a GitHub login/], ["", /not a GitHub login/]] as const) {
      await assert.rejects(host.account({ handle }), (e: unknown) => e instanceof HostError && e.kind === "refused" && why.test(e.message), handle);
    }
  }
  assert.ok(paths.every((path) => path.startsWith("/users/")), "nothing else is asked");
  await assert.rejects((await appHost(t, appWorld({}))).host.account({ handle: "alice" }), /not installed on any account/);
});

const appWorld = (over: Partial<AppWorld>): AppWorld => ({ installed: true, permissions: {}, refs: 200, mints: 0, refsAuth: [], ...over });

test("the App installed with contents and pull requests write: yes and yes, the check with a git token minted for it", async (t) => {
  const world = appWorld({ permissions: { contents: "write", pull_requests: "write" } });
  const { host } = await appHost(t, world);
  assert.deepEqual(await host.access({ slug: "o/r", change: "1" }), { push: { ok: true }, change: { ok: true }, login: "abox-app[bot]", kind: "app", credential: "The box's GitHub App" });
  assert.equal(world.mints, 1);
  assert.equal(world.refsAuth[0], BASIC(`ghs_${"1".padStart(36, "0")}`));
});

test("the App installed without contents or pull requests write: no and no, the fix named, no token minted", async (t) => {
  const world = appWorld({ permissions: { contents: "read", pull_requests: "read" } });
  const { host } = await appHost(t, world);
  assert.deepEqual(await host.access({ slug: "o/r", change: "1" }), {
    push: { ok: false, why: "Accept the GitHub App's Contents write permission in its installation settings for o/r." },
    change: { ok: false, why: "Accept the GitHub App's Pull requests write permission in its installation settings for o/r." },
    login: "abox-app[bot]",
    kind: "app",
    credential: "The box's GitHub App",
  });
  assert.equal(world.mints, 0);
  // write granted but git refuses the push: no
  const denied = appWorld({ permissions: { contents: "write", pull_requests: "write" }, refs: 403 });
  assert.deepEqual((await (await appHost(t, denied)).host.access({ slug: "o/r" })).push, { ok: false, why: "Give the GitHub App write access to o/r in its installation settings." });
});

test("the App not installed: no, the why its install link; installed later, a success clears its cached problem", async (t) => {
  const world = appWorld({ installed: false, permissions: { contents: "write", pull_requests: "write" } });
  const { host, tokens, clock } = await appHost(t, world);
  const answer = await host.access({ slug: "o/r", change: "1" });
  const why = "Install the GitHub App on o/r at https://github.com/apps/abox-app/installations/new.";
  assert.deepEqual(answer, { push: { ok: false, why }, change: { ok: false, why }, login: "abox-app[bot]", kind: "app", credential: "The box's GitHub App" });
  // agentd's push is refused and the problem cached
  await assert.rejects(host.credential({ slug: "o/r", use: "push" }), /not installed/);
  assert.deepEqual(tokens.unavailable(), { "o/r": "not-installed" });
  world.installed = true;
  // a refusal is kept ACCESS_REFUSED_MS (a loop of refused reads mints nothing), then asked again
  assert.deepEqual(await host.access({ slug: "o/r", change: "1" }), answer, "the same question within the window: the refusal kept");
  clock.now += ACCESS_REFUSED_MS + 1;
  assert.deepEqual(await host.access({ slug: "o/r", change: "1" }), { push: { ok: true }, change: { ok: true }, login: "abox-app[bot]", kind: "app", credential: "The box's GitHub App" },
    "the same question after the window: asked again");
  assert.deepEqual((await host.access({ slug: "o/r" })).push, { ok: true }, "another question: asked again at once");
  assert.deepEqual(tokens.unavailable(), {}, "the cached problem is gone");
  const push = await host.credential({ slug: "o/r", use: "push" });
  assert.match(push.password, /^ghs_/, "agentd's next push is minted at once");
});

// the gateway's route in a loop on a refused repository mints one App token a window, not one a read
test("a refused access read is kept ACCESS_REFUSED_MS: two reads within it mint once; after it, again", async (t) => {
  const world = appWorld({ refs: 403, permissions: { contents: "write", pull_requests: "write" } });
  const { host, clock } = await appHost(t, world);
  const first = await host.access({ slug: "o/r" });
  assert.equal(first.push.ok, false);
  assert.equal(world.mints, 1);
  clock.now += ACCESS_REFUSED_MS - 1;
  assert.deepEqual(await host.access({ slug: "o/r" }), first, "within the window: the refusal kept");
  assert.equal(world.mints, 1, "no token minted for the second read");
  clock.now += 2;
  assert.equal((await host.access({ slug: "o/r" })).push.ok, false);
  assert.equal(world.mints, 2, "after the window: asked again");
  world.refs = 200;
  clock.now += ACCESS_REFUSED_MS + 1;
  assert.deepEqual((await host.access({ slug: "o/r" })).push, { ok: true });
  clock.now += ACCESS_REFUSED_MS + 1;
  await host.access({ slug: "o/r" });
  assert.equal(world.mints, 3, "a yes is kept its minute");
});

// `paths`, whether the credential can push a change to these files
const CI = [".github/workflows/ci.yml"];
const APP_NO_WORKFLOWS = "The GitHub App has no permission for workflows, so GitHub refuses a push that changes `.github/workflows/`. " +
  "Give it the Workflows write permission in the App's settings, then accept it in its installation settings for o/r.";
const CLASSIC_NO_WORKFLOWS = "The token has no workflow scope, so GitHub refuses a push that changes `.github/workflows/`. " +
  "Give the token the workflow scope on GitHub, or seal a token that has it.";

test("paths: a classic token's workflow scope tells; a fine-grained token's is not checked; nothing more is asked of GitHub", async () => {
  const without = tokenHost({ scopes: "repo", refs: 200 });
  assert.deepEqual(await without.host.access({ slug: "acme/web", change: "1", paths: ["README.md", ...CI] }), {
    push: { ok: true }, change: { ok: true }, paths: { ok: false, why: CLASSIC_NO_WORKFLOWS }, login: "octobot", kind: "classic", credential: "The box's token",
  });
  assert.equal(without.calls.length, 2);
  assert.deepEqual((await tokenHost({ scopes: "repo, workflow", refs: 200 }).host.access({ slug: "acme/web", paths: CI })).paths, { ok: true });
  assert.deepEqual((await tokenHost({ scopes: null, refs: 200 }).host.access({ slug: "acme/web", paths: CI })).paths, { ok: true, why: NOT_CHECKED });
});

test("paths: none under .github/workflows/ follows push, a refused push gives its reason, and none asked is no field", async () => {
  const { host } = tokenHost({ scopes: "repo", refs: 200 });
  for (const path of ["CODEOWNERS", ".github/actions/x/action.yml", ".gitlab-ci.yml", "docs/.github/workflows/ci.yml", ".github/workflows.md"]) {
    assert.deepEqual((await host.access({ slug: "acme/web", paths: [path] })).paths, { ok: true }, path);
  }
  assert.equal("paths" in await host.access({ slug: "acme/web", paths: [] }), false);
  const why = "Give octobot write access to acme/web on GitHub.";
  for (const paths of [CI, ["CODEOWNERS"]]) {
    const refused = await tokenHost({ scopes: "repo", refs: 403 }).host.access({ slug: "acme/web", paths });
    assert.deepEqual([refused.push, refused.paths], [{ ok: false, why }, { ok: false, why }]);
  }
});

test("paths: at most 50, each at most 1,024 characters; past either the call is refused and GitHub is not asked", async () => {
  const { host, calls } = tokenHost({ scopes: "repo", refs: 200 });
  const refusal = async (paths: string[]): Promise<string[]> => {
    const error = await host.access({ slug: "acme/web", paths }).then(() => null, (e: unknown) => e);
    assert.ok(error instanceof HostError, String(error));
    return [error.kind, error.message];
  };
  assert.deepEqual(await refusal(Array.from({ length: 51 }, () => "a")), ["refused", "repo-host@1 access: 51 paths, at most 50"]);
  assert.deepEqual(await refusal(["a", "b".repeat(1025)]), ["refused", "repo-host@1 access: a path of 1025 characters, at most 1024"]);
  assert.deepEqual(calls, []);
  assert.deepEqual((await host.access({ slug: "acme/web", paths: Array.from({ length: 50 }, () => "b".repeat(1024)) })).paths, { ok: true });
});

test("paths: the cache keeps the question about workflows apart, not the paths; a no is asked again within seconds", async () => {
  const world: TokenWorld = { scopes: "repo", refs: 200 };
  const { host, calls, clock } = tokenHost(world);
  await host.access({ slug: "acme/web" });
  assert.deepEqual((await host.access({ slug: "acme/web", paths: ["CODEOWNERS"] })).paths, { ok: true });
  assert.equal("paths" in await host.access({ slug: "acme/web" }), false, "the kept answer has no paths of another question");
  assert.equal(calls.length, 2, "no workflow asked about: push's kept answer");
  assert.equal((await host.access({ slug: "acme/web", paths: CI })).paths?.ok, false);
  assert.equal((await host.access({ slug: "acme/web", paths: [".github/workflows/other.yml"] })).paths?.ok, false);
  assert.equal(calls.length, 4, "workflows: one question, whatever the files");
  world.scopes = "repo, workflow";
  clock.now += ACCESS_REFUSED_MS + 1;
  assert.deepEqual((await host.access({ slug: "acme/web", paths: CI })).paths, { ok: true });
  clock.now += ACCESS_REFUSED_MS + 1;
  await host.access({ slug: "acme/web", paths: CI });
  assert.equal(calls.length, 6, "a yes is kept its minute");
});

test("paths: the App's accepted workflows permission tells; once it is accepted, the next push gets a token that has it", async (t) => {
  const world = appWorld({ permissions: { contents: "write", pull_requests: "write" } });
  const { host, clock } = await appHost(t, world);
  const before = await host.credential({ slug: "o/r", use: "push" });
  assert.deepEqual(await host.access({ slug: "o/r", paths: CI }), {
    push: { ok: true }, paths: { ok: false, why: APP_NO_WORKFLOWS }, login: "abox-app[bot]", kind: "app", credential: "The box's GitHub App",
  });
  assert.deepEqual((await host.access({ slug: "o/r", paths: ["CODEOWNERS"] })).paths, { ok: true });
  world.permissions.workflows = "write";
  clock.now += ACCESS_REFUSED_MS + 1;
  assert.deepEqual((await host.access({ slug: "o/r", paths: CI })).paths, { ok: true });
  assert.notEqual((await host.credential({ slug: "o/r", use: "push" })).password, before.password, "never the token of before");
  // no push: its reason
  const none = await appHost(t, appWorld({ permissions: { contents: "read", workflows: "write" } }));
  const refused = await none.host.access({ slug: "o/r", paths: CI });
  assert.deepEqual([refused.push.ok, refused.paths], [false, refused.push]);
});

test("the contract's fake answers access from its seed; a host without it refuses it with 404", async () => {
  const host = fakeRepoHost({ ...FIXTURE, access: { "acme/ro": { push: { ok: false, why: "Give fake write access to acme/ro." }, kind: "fine-grained" } } });
  assert.deepEqual(await host.access({ slug: "acme/web", change: "1" }), { push: { ok: true }, change: { ok: true }, login: "fake", kind: "classic", credential: "The box's token" });
  assert.deepEqual(await host.access({ slug: "acme/web" }), { push: { ok: true }, login: "fake", kind: "classic", credential: "The box's token" });
  assert.deepEqual(await host.access({ slug: "acme/ro" }), { push: { ok: false, why: "Give fake write access to acme/ro." }, login: "fake", kind: "fine-grained", credential: "The box's token" });
  assert.deepEqual((await host.access({ slug: "acme/none" })).push, { ok: false, why: "The fake holds no repository acme/none." });
  // revision 3: paths only when asked, push's verdict unless seeded
  assert.deepEqual((await host.access({ slug: "acme/web", paths: [".ci/build.yml"] })).paths, { ok: true });
  assert.deepEqual((await host.access({ slug: "acme/ro", paths: [".ci/build.yml"] })).paths, { ok: false, why: "Give fake write access to acme/ro." });
  const seeded = fakeRepoHost({ ...FIXTURE, access: { "acme/web": { paths: { ok: false, why: "No permission for CI files." } } } });
  assert.deepEqual((await seeded.access({ slug: "acme/web", paths: [".ci/build.yml"] })).paths, { ok: false, why: "No permission for CI files." });
  // seeded as an App's host, its kind is the App's, as the Go fake's
  const app = fakeRepoHost({ ...FIXTURE, health: { auth: "app", login: "abox-app[bot]" } });
  assert.deepEqual(await app.access({ slug: "acme/web" }), { push: { ok: true }, login: "abox-app[bot]", kind: "app", credential: "The box's fake App" });
  const older = fakeRepoHost({ ...FIXTURE, access: false });
  await assert.rejects(older.access({ slug: "acme/web" }), (error: Error & { kind?: string; status?: number }) => {
    assert.deepEqual([error.kind, error.status], ["refused", 404]);
    return true;
  });
});

// the doctor's `github access OWNER/REPO` rows from the access read, within its budget
const accessRowsOf = async (host: GitHubHost, repos: string[]) =>
  (await host.checks({ repos, managed: repos })).checks.filter((row) => row.name.startsWith("github access")).map((row) => `${row.level} ${row.name}: ${row.text}`);

test("the doctor's access rows: a classic read-only token fails with the fix; a fine-grained token is checked per repository", async () => {
  assert.deepEqual(await accessRowsOf(tokenHost({ scopes: "repo", refs: 403 }).host, ["acme/web"]), [
    "fail github access acme/web: cannot push or open pull requests. Give octobot write access to acme/web on GitHub",
  ]);
  const fine = tokenHost({ scopes: null, refs: 200, refsOf: { "acme/api": 404 }, repos: ["acme/web", "acme/ok"],
    pullsOf: { "acme/web": { status: 403, message: "Resource not accessible by personal access token", accepted: "pull_requests=write" } } });
  assert.deepEqual(await accessRowsOf(fine.host, ["acme/api", "acme/web", "acme/ok"]), [
    "fail github access acme/api: cannot push. Add acme/api to the fine-grained token's repositories on GitHub, with Contents write access",
    "fail github access acme/web: can push, but cannot open pull requests. Grant the fine-grained token the permission pull_requests=write on acme/web on GitHub",
    "ok github access acme/ok: can push and open pull requests as octobot",
  ]);
  // a refusal is kept ACCESS_REFUSED_MS, then asked again at the next doctor; a yes is kept a minute
  const posts = fine.calls.filter((call) => call.startsWith("POST ")).length;
  await accessRowsOf(fine.host, ["acme/api", "acme/web", "acme/ok"]);
  assert.equal(fine.calls.filter((call) => call.startsWith("POST ")).length, posts, "within the window: nothing asked");
  fine.clock.now += ACCESS_REFUSED_MS + 1;
  await accessRowsOf(fine.host, ["acme/api", "acme/web", "acme/ok"]);
  assert.equal(fine.calls.filter((call) => call.startsWith("POST ")).length, posts + 2);
});

// "rejected" only for a 401; GitHub's silence or its rate limit is the host's failure, as in App mode
test("the token's doctor row: rejected only on a 401; a 503, a rate answer or no answer is the host's failure", async () => {
  const rowsOf = async (user: TokenWorld["user"]) =>
    (await tokenHost({ scopes: "repo", refs: 200, user }).host.checks({ repos: ["acme/web"], managed: ["acme/web"] })).checks.map((row) => `${row.level} ${row.name}: ${row.text}`);
  assert.deepEqual(await rowsOf({ status: 401, message: "Bad credentials" }), [`fail github credential: ${HINTS.tokenRejected}`]);
  // any other answer is GitHub's, in its words
  assert.deepEqual(await rowsOf({ status: 403, message: "Sorry. Your account was suspended." }), ["fail github credential: GitHub refused the token: Sorry. Your account was suspended."]);
  const failed = async (user: TokenWorld["user"]): Promise<string[]> => {
    const error = await rowsOf(user).then(() => null, (e: unknown) => e);
    assert.ok(error instanceof HostError, String(error));
    return [error.kind, error.hint ?? error.message];
  };
  assert.deepEqual(await failed({ status: 503, message: "Service Unavailable" }), ["transient", `GitHub did not answer (HTTP 503). ${NO_ANSWER_HINT}`]);
  assert.deepEqual(await failed({ status: 403, message: "API rate limit exceeded for user ID 1.", headers: { "x-ratelimit-remaining": "0" } }),
    ["rate", "GitHub rate-limited the token; try again later"]);
  assert.deepEqual(await failed("none"), ["transient", `GitHub did not answer. ${NO_ANSWER_HINT}`]);
});

test("the doctor's access rows keep to its budget: past it, one row says how many were not checked", async () => {
  const slow = tokenHost({ scopes: "repo", refs: 200, refsMs: 60_000, repos: ["acme/a", "acme/b", "acme/c"] });
  assert.deepEqual(await accessRowsOf(slow.host, ["acme/a", "acme/b", "acme/c"]), [
    "ok github access acme/a: can push and open pull requests as octobot",
    "ok github access acme/b: can push and open pull requests as octobot",
    "warn github access: 1 of 3 enabled repositories not checked: the doctor's time ran out. Run sudo abox doctor again to check them",
  ]);
  assert.equal(slow.calls.filter((call) => call.includes(".git/info/refs")).length, 2, "no push check past the budget");
});
