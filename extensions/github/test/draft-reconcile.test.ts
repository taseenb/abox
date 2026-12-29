// a second draft on the same branch answers the open pull request; the App's problem cache is cleared by a
// read that succeeds; the first reconcile's list is bounded (90 days, 10 pages without `since`, the caller's give-up).

import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, request } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { test } from "node:test";

import { GitHub } from "../src/api/client.ts";
import { PULLS_MAX_PAGES } from "../src/api/queries.ts";
import { GitHubApp } from "../src/auth/app.ts";
import { parseAppCredential } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { PatTokens } from "../src/auth/token.ts";
import { GitHubHost } from "../src/host/host.ts";
import { hostErrorOf } from "../src/http/errors.ts";
import type { Fetch } from "../src/http/rest.ts";
import { serve } from "../src/serve/serve.ts";

const json = (status: number, body: unknown): Response => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

/** A fake GitHub of o/r's pulls: `count` pull requests, one updated every `everyHours` back from now, `pages` the pages asked. */
function pullsFake(count: number, everyHours: number, delayMs = 0): { fetch: Fetch; pages: number[] } {
  const pages: number[] = [];
  const now = Date.now();
  const fetch: Fetch = async (url) => {
    const u = new URL(url);
    if (u.pathname !== "/repos/o/r/pulls") return json(404, { message: "Not Found" });
    const page = Number(u.searchParams.get("page") ?? "1");
    const size = Number(u.searchParams.get("per_page") ?? "30");
    pages.push(page);
    if (delayMs > 0) await new Promise((resolve) => setTimeout(resolve, delayMs));
    const body = [];
    for (let n = (page - 1) * size; n < Math.min(count, page * size); n += 1) {
      body.push({ number: count - n, html_url: `https://github.com/o/r/pull/${count - n}`, state: "closed", head: { ref: `abox/issue-${n}` }, updated_at: new Date(now - n * everyHours * 3_600_000).toISOString() });
    }
    return json(200, body);
  };
  return { fetch, pages };
}

test("a second draft on the same branch answers the open pull request; any other 422 stays refused", async () => {
  const asked: string[] = [];
  let said = "A pull request already exists for o:abox/issue-1.";
  const fetch: Fetch = async (url, init) => {
    const u = new URL(url);
    asked.push(`${init.method ?? "GET"} ${u.pathname}${u.search}`);
    if (init.method === "POST") return json(422, { message: "Validation Failed", errors: [{ resource: "PullRequest", code: "custom", message: said }] });
    return json(200, [{ number: 5, html_url: "https://github.com/o/r/pull/5", draft: true, head: { ref: "abox/issue-1" } }]);
  };
  const host = new GitHubHost({ gh: new GitHub({ token: "ghp_test", api: "https://api.github.test", fetch }), tokens: new PatTokens("ghp_test") });
  const draft = { slug: "o/r", head: "abox/issue-1", base: "main", title: "t", body: "b" };
  const change = await host.draft(draft);
  assert.deepEqual([change.id, change.url], ["o/r#5", "https://github.com/o/r/pull/5"], "the open pull request of the head");
  assert.deepEqual(asked, ["POST /repos/o/r/pulls", "GET /repos/o/r/pulls?head=o%3Aabox%2Fissue-1&state=open&per_page=1"]);

  said = "No commits between main and abox/issue-1";
  asked.length = 0;
  const error = await host.draft(draft).then(() => null, (e: unknown) => e);
  assert.equal(hostErrorOf(error).kind, "refused", "another 422: refused");
  assert.match(String((error as Error).message), /No commits between/);
  assert.deepEqual(asked, ["POST /repos/o/r/pulls"], "no open pull request asked");
});

test("the first reconcile's list is bounded: 10 pages without since, the last 90 days with it", async () => {
  const { fetch, pages } = pullsFake(2000, 3);
  const gh = new GitHub({ token: "ghp_test", api: "https://api.github.test", fetch });
  const all = await gh.listPulls("o/r", "all");
  assert.equal(PULLS_MAX_PAGES, 10);
  assert.deepEqual([pages.length, all.length], [10, 1000], "without since: 10 pages, the 1,000 most recently updated");

  // agentd's first reconcile (no mark) asks the last 90 days (daemon/finish.ts): 720 of the 2,000 here
  pages.length = 0;
  const host = new GitHubHost({ gh, tokens: new PatTokens("ghp_test") });
  const since = new Date(Date.now() - 90 * 86_400_000).toISOString();
  const { changes } = await host.changes({ slug: "o/r", state: "all", since });
  assert.ok(pages.length <= 10, `${pages.length} pages`);
  assert.equal(changes.length, 720);
});

test("a caller that gives up (agentd's 120 s) stops the paging: no page is asked after its connection closed", async (t) => {
  const { fetch, pages } = pullsFake(2000, 0.001, 100);
  const dir = mkdtempSync("/tmp/abox-gh-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const serving = await serve({ events: join(dir, "e.sock"), repoHost: join(dir, "h.sock"), tokens: new PatTokens("ghp_test"), api: "https://api.github.test", fetch });
  t.after(() => serving.close());
  await new Promise<void>((resolve) => {
    const req = request({ socketPath: join(dir, "h.sock"), method: "GET", path: "/changes?slug=o%2Fr&state=all", headers: { Host: "github" } });
    req.on("error", () => resolve());
    req.end();
    // the caller's bound: past it, it destroys the request (contracts-http.ts)
    setTimeout(() => {
      req.destroy();
      resolve();
    }, 250);
  });
  const atClose = pages.length;
  await new Promise((resolve) => setTimeout(resolve, 400));
  assert.ok(atClose >= 1 && atClose <= 4, `${atClose} pages before the caller gave up`);
  assert.ok(pages.length <= atClose + 1, `${pages.length} pages: at most the one in flight after the caller gave up`);
});

const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const credential = parseAppCredential(`app_id=42\n${pair.privateKey.export({ type: "pkcs1", format: "pem" }).toString()}`);

test("an App installed after a refusal serves the next push at once once a read of the repository succeeded", async (t) => {
  let installed = false;
  let mints = 0;
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const path = new URL(req.url ?? "", "http://github").pathname;
      let answer: [number, unknown] = [404, { message: "Not Found" }];
      if (path === "/repos/o/r/installation" && installed) {
        answer = [200, { id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read", contents: "write" } }];
      } else if (path === "/app/installations/7/access_tokens") {
        mints += 1;
        answer = [201, { token: `ghs_${String(mints).padStart(36, "0")}`, expires_at: "2099-01-01T00:00:00Z", repositories: [{ full_name: "o/r" }] }];
      } else if (path === "/repos/o/r") {
        answer = [200, { full_name: "o/r", default_branch: "main", private: true }];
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
  const lines: Array<Record<string, unknown>> = [];
  const tokens = new AppTokens({ app: new GitHubApp({ credential, api: url }), log: (event) => void lines.push(event) });
  const host = new GitHubHost({ gh: new GitHub({ tokens, api: url }), tokens });

  await assert.rejects(host.credential({ slug: "o/r", use: "push" }), /not installed|install/i, "not installed");
  installed = true;
  await assert.rejects(host.credential({ slug: "o/r", use: "push" }), /not installed|install/i, "the cached problem, GitHub not asked");
  assert.equal(mints, 0);

  const repo = await host.repo({ slug: "o/r" });
  assert.deepEqual([repo.exists, repo.default_branch], [true, "main"], "the read (the doctor's, repos add's) succeeds");
  const push = await host.credential({ slug: "o/r", use: "push" });
  assert.match(push.password, /^ghs_/, "the next push is minted at once, not after 10 minutes");
  assert.deepEqual(tokens.unavailable(), {});
  assert.equal(lines.filter((line) => line.msg === "the GitHub App serves this repository again").length, 1, "said once");
});
