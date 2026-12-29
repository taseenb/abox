// an in-call wait is 5 s at most; a stream URL sends its last ETag and a 304 is nothing new; a fetch's
// credential is a read token, a push's the git one.

import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import { GitHub } from "../src/api/client.ts";
import { GitHubApp } from "../src/auth/app.ts";
import { parseAppCredential } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { PatTokens } from "../src/auth/token.ts";
import { GitHubHost } from "../src/host/host.ts";
import { hostErrorOf } from "../src/http/errors.ts";
import { MAX_WAIT_MS, rest } from "../src/http/rest.ts";

const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const credential = parseAppCredential(`app_id=42\n${pair.privateKey.export({ type: "pkcs1", format: "pem" }).toString()}`);

type Answer = [number, unknown, Record<string, string>?];

/** A fake GitHub for the App's o/r: its installation, and `mint` for each token asked (the permissions it was asked for recorded). */
async function fakeApp(t: TestContext, mint: (n: number) => Answer): Promise<{ url: string; asked: Array<Record<string, string>> }> {
  const asked: Array<Record<string, string>> = [];
  const server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on("data", (chunk: Buffer) => chunks.push(chunk));
    req.on("end", () => {
      const path = new URL(req.url ?? "", "http://github").pathname;
      let answer: Answer = [404, { message: "Not Found" }];
      if (path === "/repos/o/r/installation") {
        answer = [200, { id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read", contents: "write" } }];
      } else if (path === "/app/installations/7/access_tokens") {
        asked.push((JSON.parse(Buffer.concat(chunks).toString("utf8")) as { permissions: Record<string, string> }).permissions);
        answer = mint(asked.length);
      }
      const [status, body, headers = {}] = answer;
      res.writeHead(status, { "Content-Type": "application/json", ...headers });
      res.end(JSON.stringify(body));
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, asked };
}

const minted = (n: number): Answer =>
  [201, { token: `ghs_${String(n).padStart(36, "0")}`, expires_at: "2099-01-01T00:00:00Z", repositories: [{ full_name: "o/r" }] }];

test("an answer asking for a wait past 5 s ends the call unslept; a shorter one is waited", async () => {
  const waits: number[] = [];
  let calls = 0;
  const policy = { retries: 2, statuses: new Set([429, 503]), delayMs: 1000, sleep: async (ms: number) => void waits.push(ms) };
  const answer = async (status: number, headers: Record<string, string>) => {
    calls = 0;
    return rest({ url: "https://api.github.test/x", timeoutMs: 1000 }, {
      retry: policy,
      fetch: async () => {
        calls += 1;
        return new Response("{}", { status, headers });
      },
    });
  };
  const long = await answer(429, { "Retry-After": "600" });
  assert.deepEqual([long.answered && long.status, calls, waits], [429, 1, []], "600 s asked: answered at once");
  const spent = await answer(429, { "x-ratelimit-remaining": "0", "x-ratelimit-reset": String(Math.floor(Date.now() / 1000) + 120) });
  assert.deepEqual([spent.answered && spent.status, calls, waits], [429, 1, []], "a spent limit two minutes off: answered at once");
  await answer(503, { "Retry-After": "2" });
  assert.deepEqual([calls, waits], [3, [2000, 2000]], "2 s asked: waited, twice");
  waits.length = 0;
  await answer(503, {});
  assert.deepEqual([calls, waits], [3, [1000, 2000]], "none asked: the back-off");
  assert.equal(MAX_WAIT_MS, 5000);
});

test("a token endpoint answering 429 with Retry-After 600: every credential for the repository fails rate within 5 s", async (t) => {
  const { url, asked } = await fakeApp(t, () => [429, { message: "Too many requests" }, { "Retry-After": "600" }]);
  const tokens = new AppTokens({ app: new GitHubApp({ credential, api: url }) });
  const host = new GitHubHost({ gh: new GitHub({ tokens, api: url }), tokens });
  const started = Date.now();
  const outcomes = await Promise.allSettled([
    host.credential({ slug: "o/r", use: "push" }),
    host.credential({ slug: "o/r", use: "push" }),
    tokens.token("o/r", "git"),
  ]);
  const elapsed = Date.now() - started;
  assert.ok(elapsed < MAX_WAIT_MS, `ended in ${elapsed} ms`);
  for (const outcome of outcomes) {
    assert.equal(outcome.status, "rejected");
    const failure = hostErrorOf(outcome.status === "rejected" ? outcome.reason : null);
    assert.deepEqual([failure.kind, failure.retry_after], ["rate", 600]);
  }
  assert.equal(asked.length, 1, "one mint in flight, the others joined it");
});

test("a fetch's credential is a read token, a push's the git one; each renewed on its own; a token's is the same for both", async (t) => {
  const { url, asked } = await fakeApp(t, minted);
  const tokens = new AppTokens({ app: new GitHubApp({ credential, api: url }) });
  const host = new GitHubHost({ gh: new GitHub({ tokens, api: url }), tokens });
  const fetch = await host.credential({ slug: "o/r", use: "fetch" });
  const push = await host.credential({ slug: "o/r", use: "push" });
  assert.notEqual(fetch.password, push.password);
  assert.deepEqual(asked, [{ contents: "read", metadata: "read" }, { contents: "write", metadata: "read" }]);
  assert.deepEqual(await host.credential({ slug: "o/r", use: "fetch" }), fetch, "the cached read token");
  const renewed = await host.credential({ slug: "o/r", use: "push", renew: true });
  assert.notEqual(renewed.password, push.password);
  assert.deepEqual(asked.at(-1), { contents: "write", metadata: "read" }, "a push's renewal is a git token");
  assert.deepEqual(await host.credential({ slug: "o/r", use: "fetch" }), fetch, "a push's renewal leaves the fetch's token");

  const pat = new GitHubHost({ gh: new GitHub({ token: "ghp_same", api: url }), tokens: new PatTokens("ghp_same") });
  assert.deepEqual((await pat.credential({ slug: "o/r", use: "fetch" })).password, (await pat.credential({ slug: "o/r", use: "push" })).password);
});

test("a stream URL sends its last ETag; a 304 is nothing new: the answer it confirms, no call counted twice", async () => {
  const sent: Array<string | null> = [];
  const pages: Array<() => Response> = [
    () => new Response("[]", { status: 200, headers: { ETag: 'W/"empty"' } }),
    () => new Response(null, { status: 304, headers: { ETag: 'W/"empty"' } }),
    () => new Response(JSON.stringify([{ id: 5, updated_at: "2026-12-06T10:00:00Z" }]), { status: 200, headers: { ETag: '"one"' } }),
    () => new Response(null, { status: 304 }),
  ];
  const gh = new GitHub({
    token: "ghp_x",
    api: "https://api.github.test",
    fetch: async (_url, init) => {
      sent.push(new Headers(init.headers).get("if-none-match"));
      return (pages.shift() ?? (() => new Response("[]", { status: 500 })))();
    },
  });
  assert.deepEqual(await gh.listIssueCommentsSince("o/r", "2026-12-06T09:00:00Z"), { items: [], truncated: false });
  assert.deepEqual(await gh.listIssueCommentsSince("o/r", "2026-12-06T09:00:00Z"), { items: [], truncated: false }, "a 304: no item");
  assert.deepEqual(sent, [null, 'W/"empty"']);
  // a page that held the cursor's last item: a 304 answers it again, as GitHub's 200 would (the caller de-duplicates)
  await gh.listPullCommentsSince("o/r", "2026-12-06T10:00:00Z");
  assert.deepEqual((await gh.listPullCommentsSince("o/r", "2026-12-06T10:00:00Z")).items.map((item) => item.id), [5]);
  assert.deepEqual(sent.slice(2), [null, '"one"']);
});
