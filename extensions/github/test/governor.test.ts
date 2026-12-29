// GitHub's governor (the rate limit's last word, `next_ms` doubling the interval under pressure) and the
// source's cursor when a pass asks only some repositories (the others keep their `since` and their settled bodies).
// One window per credential (an App installation's, a token's). A fake clock, no sleep.
import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import type { StreamPage } from "../src/api/types.ts";
import { GitHubSource, type SourceClient } from "../src/events/source.ts";
import { GOVERNOR_FLOOR_MS, Governor, Governors, TOKEN_WINDOW } from "../src/http/governor.ts";
import { GitHub } from "../src/api/client.ts";
import { GitHubApp } from "../src/auth/app.ts";
import { parseAppCredential } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { AppReads } from "../src/host/host.ts";
import type { Fetch } from "../src/http/rest.ts";
import { fakeApp } from "./fake-app.ts";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const T0 = "2026-11-22T10:00:00Z";
const T1 = "2026-11-22T10:30:00Z";

const rate = (remaining: number, resetAt: number, resource = "core"): Headers =>
  new Headers({ "x-ratelimit-remaining": String(remaining), "x-ratelimit-reset": String(Math.floor(resetAt / 1000)), "x-ratelimit-resource": resource,
    "x-ratelimit-limit": "5000" });

test("the governor: no pressure, no floor; pressed, twice the interval between two asks (15 s at least, the reset at most)", () => {
  const clock = { at: NOW };
  const g = new Governor(() => clock.at);
  const reset = NOW + 3_600_000;
  assert.equal(g.nextMs(20_000), null, "nothing seen yet: no floor");
  // 10 requests in 100 s: 360 expected before the reset, against 4,000 left
  for (let i = 0; i < 10; i += 1) {
    g.saw(rate(4_000, reset));
    clock.at += 10_000;
  }
  assert.equal(g.pressed(), false);
  assert.equal(g.nextMs(20_000), null);
  // 600 left: 360 expected pass half of it
  g.saw(rate(600, reset));
  assert.equal(g.pressed(), true);
  assert.equal(g.nextMs(20_000), 40_000, "twice the interval it saw");
  assert.equal(g.nextMs(3_000), GOVERNOR_FLOOR_MS, "15 s at least");
  assert.equal(g.nextMs(null), null, "the first ask has no interval");
  clock.at = reset - 5_000;
  g.saw(rate(0, reset));
  assert.equal(g.nextMs(60_000), 5_000, "until the reset at most");
});

test("the governor: a 304 counts for the rate (GitHub's remaining stands), a new window starts the count, GraphQL's limit is not REST's", () => {
  const clock = { at: NOW };
  const g = new Governor(() => clock.at);
  const reset = NOW + 3_600_000;
  // a 304 carries the remaining GitHub did not lower: 60 of them in 60 s are a rate of one a second
  for (let i = 0; i < 60; i += 1) {
    g.saw(rate(5_000, reset));
    clock.at += 1_000;
  }
  assert.equal(g.pressed(), true, "3,540 expected before the reset pass half of 5,000");
  g.saw(rate(4_000, reset, "graphql"));
  assert.equal(g.pressed(), true, "GraphQL's remaining is not the REST API's");
  // the reset moved: a new window, its rate from its first request
  g.saw(rate(5_000, clock.at + 3_600_000));
  assert.equal(g.pressed(), false);
});

/** GitHub's in-memory client: each repository's issue stream holds `comments`; each poll's repository is counted. */
function github(comments: StreamPage["items"], issues: StreamPage["items"] = [], windows: Record<string, string> = {}) {
  const asked: string[] = [];
  const gh = {
    window: (repo: string) => windows[repo] ?? TOKEN_WINDOW,
    listIssuesSince: async (_slug: string, since: string) =>
      ({ items: issues.filter((i) => Date.parse(i.updated_at ?? "") >= Date.parse(since)), truncated: false }),
    issueBodyEditedAt: async () => null,
    lastEditor: async () => ({ edited: false }) as const,
    listPullReviews: async () => ({ items: [], truncated: false }),
    listIssueCommentsSince: async (slug: string, since: string) => {
      asked.push(slug);
      return { items: comments.filter((c) => Date.parse(c.updated_at ?? "") >= Date.parse(since)), truncated: false };
    },
    listPullCommentsSince: async () => ({ items: [], truncated: false }),
  };
  return { gh: gh as unknown as SourceClient, asked };
}

test("the source answers the governor's next_ms under pressure: twice the interval between its last two polls", async () => {
  const clock = { at: NOW };
  const pressed = { on: false };
  const governor = { nextMs: (interval: number | null) => (pressed.on && interval !== null ? Math.max(2 * interval, GOVERNOR_FLOOR_MS) : null) };
  const { gh } = github([]);
  const s = new GitHubSource({ gh, governor, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(clock.at) });
  const after = JSON.stringify({ v: 1, since: { "o/a": T0 } });
  assert.equal((await s.items({ after, repos: ["o/a"] })).next_ms, undefined, "no pressure: no floor");
  clock.at += 30_000;
  pressed.on = true;
  assert.equal((await s.items({ after, repos: ["o/a"] })).next_ms, 60_000);
  assert.equal((await s.items({ after, limit: 0, repos: ["o/a"] })).next_ms, undefined, "the acknowledgement is no poll");
});

test("a pass asking only some repositories: the others keep their since and their settled bodies through the acknowledgement", async () => {
  const body = { id: 9103, number: 103, body: "/abox go", user: { login: "owner1" }, created_at: T1, updated_at: T1 } as StreamPage["items"][number];
  const { gh, asked } = github([], [body]);
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const start = JSON.stringify({ v: 1, since: { "o/a": T0, "o/b": T0 } });
  // both asked: o/b's body is settled by the acknowledgement
  const both = await s.items({ after: start, repos: ["o/a", "o/b"], prefix: "/abox" });
  assert.deepEqual(both.items.map((i) => i.id).sort(), ["o/a#issue-body:103", "o/b#issue-body:103"]);
  const acked = await s.items({ after: both.cursor, limit: 0, repos: ["o/a", "o/b"] });
  const sinceB = JSON.parse(acked.cursor).since["o/b"];
  // only o/a is due: o/b is not asked, and keeps its since and its settled body through the acknowledgement
  asked.length = 0;
  const one = await s.items({ after: acked.cursor, repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(asked, ["o/a"], "only the repository due is read");
  const kept = JSON.parse((await s.items({ after: one.cursor, limit: 0, repos: ["o/a", "o/b"] })).cursor);
  assert.equal(kept.since["o/b"], sinceB, "o/b's since holds");
  assert.deepEqual(kept.bodies["o/b"], [103], "o/b's settled body holds");
  // o/b asked again: its settled body is not given again
  const again = await s.items({ after: JSON.stringify(kept), repos: ["o/a", "o/b"], prefix: "/abox" });
  assert.deepEqual(again.items.map((i) => i.id), [], "nothing comes again");
});

/** `count` answers `ms` apart in `window`, `remaining` left before a reset an hour away. */
function feed(g: Governors, clock: { at: number }, window: string | undefined, remaining: number, count = 10, ms = 10_000): void {
  for (let i = 0; i < count; i += 1) {
    g.saw(rate(remaining, NOW + 3_600_000), ...(window === undefined ? [] : [window]));
    clock.at += ms;
  }
}

test("one window per installation: a poll of the pressed one's repositories gets next_ms, one of the other's none", async () => {
  const clock = { at: NOW };
  const g = new Governors(() => clock.at);
  // installation 2 not pressed (4,000 left), installation 1 pressed (100 left, over 300 expected)
  feed(g, clock, "installation:2", 4_000);
  feed(g, clock, "installation:1", 100);
  assert.equal(g.nextMs(20_000, ["installation:2"]), null, "the other installation is not pressed");
  assert.equal(g.nextMs(20_000, ["installation:1"]), 40_000);
  assert.equal(g.nextMs(20_000, ["installation:2", "installation:1"]), 40_000, "the largest a window asked needs");
  assert.equal(g.nextMs(20_000, [TOKEN_WINDOW]), null, "the token's window saw nothing");
  // the source: each repository polled names its window
  const { gh } = github([], [], { "o/a": "installation:1", "o/b": "installation:2" });
  const s = new GitHubSource({ gh, governor: g, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(clock.at) });
  const after = JSON.stringify({ v: 1, since: { "o/a": T0, "o/b": T0, "o/c": T0 } });
  assert.equal((await s.items({ after, repos: ["o/b"] })).next_ms, undefined, "the first ask has no interval");
  clock.at += 30_000;
  assert.equal((await s.items({ after, repos: ["o/b"] })).next_ms, undefined, "only the unpressed installation's repository");
  clock.at += 30_000;
  assert.equal((await s.items({ after, repos: ["o/a", "o/b"] })).next_ms, 60_000, "the pressed installation's repository polled");
  // a repository whose installation is not known yet counts as the token's window: not pressed, then pressed
  clock.at += 30_000;
  assert.equal((await s.items({ after, repos: ["o/c"] })).next_ms, undefined);
  feed(g, clock, undefined, 100);
  const asked = await s.items({ after, repos: ["o/c"] });
  assert.equal(asked.next_ms, 2 * 100_000, "the token's window, pressed: twice the interval");
});

test("a token has a single window; the client names each answer's window (an installation once a mint said it)", async () => {
  const clock = { at: NOW };
  const g = new Governors(() => clock.at);
  feed(g, clock, undefined, 600);
  assert.equal(g.nextMs(20_000, [TOKEN_WINDOW]), 40_000, "the token's window, as one governor");
  assert.equal(g.nextMs(null, [TOKEN_WINDOW]), null);
  assert.equal(new GitHub({ token: "t".repeat(40) }).window("o/a"), TOKEN_WINDOW, "a token: one window for every repository");
  // App mode: the client asks the tokens which installation serves the repository
  const seen: string[] = [];
  const app = fakeApp((ask) => ({
    token: `ghs_${"x".repeat(36)}`,
    expiresAt: new Date(NOW + 3_600_000).toISOString(),
    installation: ask.repo === "o/a" ? 11 : 22,
    permissions: null,
  }));
  const tokens = new AppTokens({ app, now: () => NOW });
  const fetch: Fetch = async () => new Response("[]", { status: 200, headers: rate(4_000, NOW + 3_600_000) });
  const gh = new GitHub({ tokens, fetch, governor: { saw: (_headers, window) => seen.push(window) } });
  assert.equal(gh.window("o/a"), TOKEN_WINDOW, "not known yet: the token's window");
  await gh.listIssueCommentsSince("o/a", T0);
  await gh.listIssueCommentsSince("o/b", T0);
  assert.deepEqual(seen, ["installation:11", "installation:22"]);
  assert.equal(gh.window("o/a"), "installation:11");
});

const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const credential = parseAppCredential(`app_id=42\n${pair.privateKey.export({ type: "pkcs1", format: "pem" }).toString()}`);

/** A fake GitHub: the App's installation (7) and mint for o/r, and o/r itself with GitHub's rate headers. */
async function fakeApi(t: TestContext): Promise<string> {
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const path = new URL(req.url ?? "", "http://github").pathname;
      let answer: [number, unknown, Record<string, string>];
      if (path === "/repos/o/r/installation") {
        answer = [200, { id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read", contents: "write" } }, {}];
      } else if (path === "/app/installations/7/access_tokens") {
        answer = [201, { token: `ghs_${"b2".repeat(18)}`, expires_at: "2099-01-01T00:00:00Z", repositories: [{ full_name: "o/r" }] }, {}];
      } else {
        answer = [200, { full_name: "o/r", default_branch: "main", private: true, permissions: { push: true } },
          Object.fromEntries(rate(0, NOW + 3_600_000).entries())];
      }
      const [status, body, headers] = answer;
      res.writeHead(status, { "Content-Type": "application/json", ...headers });
      res.end(JSON.stringify(body));
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

test("the App's per-read clients feed the governor, in their installation's window", async (t) => {
  const url = await fakeApi(t);
  const g = new Governors(() => NOW);
  const reads = new AppReads(new AppTokens({ app: new GitHubApp({ credential, api: url, sleep: async () => {} }) }), g);
  assert.equal(g.nextMs(20_000, ["installation:7"]), null, "nothing seen yet");
  await reads.repo("o/r");
  assert.equal(g.nextMs(20_000, ["installation:7"]), 40_000, "nothing left in its window: pressed");
  assert.equal(g.nextMs(20_000, [TOKEN_WINDOW]), null, "not the token's window");
});
