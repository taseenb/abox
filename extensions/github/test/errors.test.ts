// The github extension's one map of GitHub's failed answers (src/http/errors.ts): the client's calls, the token's and
// the App's reads, and the App's own calls. GitHub's JWT texts are not in any fake: the clock is matched on `iat` or `exp`.
import assert from "node:assert/strict";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { test, type TestContext } from "node:test";

import { GitHub } from "../src/api/client.ts";
import { GitHubApp } from "../src/auth/app.ts";
import { parseAppCredential } from "../src/auth/app-seal.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { AppReads, PatReads } from "../src/host/host.ts";
import { CLOCK_HINT, GitHubApiError, GitHubAppRepoError, classify, hostErrorOf } from "../src/http/errors.ts";
import { isRateLimitError } from "./kinds.ts";
import { HostError } from "../contracts/trigger@1/types.ts";

const TOKEN = `ghp_${"a1".repeat(18)}`;
const IAT = "'Issued at' claim ('iat') must be an Integer representing the time that the assertion was issued";
const EXP = "'Expiration time' claim ('exp') is too far in the future";

/** A failure as the fields a caller reads. */
function shown(error: unknown): { kind: string; message: string; hint?: string; retry_after?: number } {
  const host = hostErrorOf(error);
  return {
    kind: host.kind,
    message: host.message,
    ...(host.hint !== undefined ? { hint: host.hint } : {}),
    ...(host.retry_after !== undefined ? { retry_after: host.retry_after } : {}),
  };
}

/** The client's failure for one answer (a label added: a call whose failure throws). */
async function clientFailure(status: number, message: string, headers: Record<string, string> = {}): Promise<ReturnType<typeof shown>> {
  const gh = new GitHub({
    token: TOKEN,
    api: "https://api.github.test",
    fetch: async () => new Response(JSON.stringify({ message }), { status, headers: { "Content-Type": "application/json", ...headers } }),
  });
  try {
    await gh.addLabel("o/r", 1, "agent");
  } catch (error) {
    return shown(error);
  }
  return assert.fail("the call did not fail");
}

const PATH = "GitHub POST /repos/o/r/issues/1/labels failed";

test("the client's failed answers: rate with retry_after, refused with its hint, transient, the clock's 401", async () => {
  assert.deepEqual(await clientFailure(429, "Too many requests", { "Retry-After": "600" }),
    { kind: "rate", message: `${PATH}: Too many requests (HTTP 429)`, retry_after: 600 });
  const reset = Math.floor(Date.now() / 1000) + 120;
  const primary = await clientFailure(403, "API rate limit exceeded for installation", { "x-ratelimit-remaining": "0", "x-ratelimit-reset": String(reset) });
  assert.equal(primary.kind, "rate");
  assert.ok(primary.retry_after !== undefined && primary.retry_after >= 118 && primary.retry_after <= 120, String(primary.retry_after));
  // no word of a limit, but no request left: still the limit
  assert.equal((await clientFailure(403, "Forbidden", { "x-ratelimit-remaining": "0", "x-ratelimit-reset": String(reset) })).kind, "rate");
  // a secondary limit with neither header waits a minute
  assert.deepEqual(await clientFailure(403, "You have exceeded a secondary rate limit"),
    { kind: "rate", message: `${PATH}: You have exceeded a secondary rate limit (HTTP 403)`, retry_after: 60 });

  assert.deepEqual(await clientFailure(403, "Resource not accessible by integration", { "x-accepted-github-permissions": "pull_requests=write" }), {
    kind: "refused",
    message: `${PATH}: Resource not accessible by integration (HTTP 403)`,
    hint: "The credential lacks GitHub's permission pull_requests=write. Grant it to the token, or accept it in the App's installation settings.",
  });
  assert.equal((await clientFailure(403, "Resource not accessible by personal access token")).hint,
    "The credential lacks a permission this call needs. Grant it to the token, or accept it in the App's installation settings.");
  assert.deepEqual(await clientFailure(404, "Not Found"), {
    kind: "refused",
    message: `${PATH}: Not Found (HTTP 404)`,
    hint: "The credential cannot see this repository. It has no access, or the repository does not exist.",
  });
  for (const status of [403, 409, 422]) {
    const refused = await clientFailure(status, "Conflict");
    assert.equal(refused.kind, "refused", String(status));
    assert.match(refused.hint ?? "", /^GitHub (refused|reports)/, `${status}: every refusal has a hint`);
  }
  assert.deepEqual(await clientFailure(502, "Bad Gateway"), { kind: "transient", message: `${PATH}: Bad Gateway (HTTP 502)` });

  // a 401: the credential's hint, unless GitHub names the JWT's iat or exp
  const rejected = await clientFailure(401, "Bad credentials");
  assert.equal(rejected.kind, "auth");
  assert.notEqual(rejected.hint, CLOCK_HINT);
  assert.deepEqual(await clientFailure(401, IAT), { kind: "auth", message: `${PATH}: ${IAT} (HTTP 401)`, hint: CLOCK_HINT });
});

// GraphQL's errors, a token's redirect and the rate words go through the one map
test("GraphQL's errors by type, a token's 3xx refused, and 429 in a number or a name is not a rate limit", async () => {
  const graphql = (body: unknown): GitHub => new GitHub({
    token: TOKEN,
    api: "https://api.github.test",
    fetch: async () => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } }),
  });
  const notFound = (n: number) => ({ data: { repository: { issue: null } }, errors: [{ type: "NOT_FOUND", path: ["repository", "issue"], message: `Could not resolve to an Issue with the number of ${n}.` }] });
  assert.deepEqual(await graphql(notFound(5)).viewIssue("o/r", 5).then(() => null, shown),
    { kind: "refused", message: "GitHub POST /graphql failed: Could not resolve to an Issue with the number of 5." });
  assert.equal((await graphql(notFound(429)).viewIssue("o/r", 429).then(() => null, shown))?.kind, "refused", "issue #429: no such thread, not a rate limit");
  const forbidden = { data: { repository: null }, errors: [{ type: "FORBIDDEN", path: ["repository"], message: "Resource not accessible by integration" }] };
  assert.deepEqual(await graphql(forbidden).viewIssue("o/r", 5).then(() => null, shown), {
    kind: "refused",
    message: "GitHub POST /graphql failed: Resource not accessible by integration",
    hint: "The credential lacks a permission this call needs. Grant it to the token, or accept it in the App's installation settings.",
  });
  const other = { errors: [{ type: "SERVICE_UNAVAILABLE", message: "Something went wrong" }] };
  assert.equal((await graphql(other).viewIssue("o/r", 5).then(() => null, shown))?.kind, "transient");
  const limited = { errors: [{ type: "RATE_LIMITED", message: "API rate limit exceeded" }] };
  assert.equal((await graphql(limited).viewIssue("o/r", 5).then(() => null, shown))?.kind, "rate");
  assert.deepEqual(await clientFailure(301, "Moved Permanently"), {
    kind: "refused",
    message: `${PATH}: GitHub answered a redirect`,
    hint: "The repository was renamed or transferred on GitHub. Update the box's configuration to its new name.",
  });
  for (const status of [307, 308]) assert.equal((await clientFailure(status, "")).kind, "refused", String(status));
  assert.equal(shown(new Error("GitHub POST /graphql failed: unexpected answer for acme/http-429")).kind, "transient", "a name holding 429");
  assert.equal(shown(new GitHubAppRepoError("not-installed", "acme/http-429", "the GitHub App is not installed on acme/http-429")).kind, "refused");
});

test("no answer is transient", async () => {
  const gh = new GitHub({ token: TOKEN, api: "https://api.github.test", fetch: async () => Promise.reject(new TypeError("fetch failed")) });
  const failure = await gh.addLabel("o/r", 1, "agent").then(() => null, shown);
  assert.equal(failure?.kind, "transient");
});

const pair = generateKeyPairSync("rsa", { modulusLength: 2048 });
const credential = parseAppCredential(`app_id=42\n${pair.privateKey.export({ type: "pkcs1", format: "pem" }).toString()}`);

type Answer = [number, unknown, Record<string, string>?];

/** A fake GitHub: the App's installation and mint for o/r, and `read` for every other path. */
async function fakeGitHub(t: TestContext, read: () => Answer, installation?: () => Answer): Promise<string> {
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const path = new URL(req.url ?? "", "http://github").pathname;
      let answer: Answer;
      if (path === "/repos/o/r/installation") {
        answer = installation?.() ?? [200, { id: 7, account: { login: "o", type: "User" }, permissions: { metadata: "read", contents: "write" } }];
      } else if (path === "/app/installations/7/access_tokens") {
        answer = [201, { token: `ghs_${"b2".repeat(18)}`, expires_at: "2099-01-01T00:00:00Z", repositories: [{ full_name: "o/r" }] }];
      } else {
        answer = read();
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
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

const settled = (promise: Promise<unknown>): Promise<unknown> => promise.then((value) => ({ value }), (error: unknown) => shown(error));

test("the App's reads and the token's give the same result for the same answer (one map)", async (t) => {
  const answers: Array<[string, Answer]> = [
    ["refused, a permission", [403, { message: "Resource not accessible by integration" }, { "x-accepted-github-permissions": "contents=read" }]],
    ["rate", [429, { message: "Too many requests" }, { "Retry-After": "600" }]],
    ["transient", [502, { message: "Bad Gateway" }]],
    ["refused, a conflict", [409, { message: "Conflict" }]],
    ["not found", [404, { message: "Not Found" }]],
    // a token's 3xx is refused as the App's `moved` is, never transient
    ["moved", [301, { message: "Moved Permanently" }, { Location: "https://api.github.com/repositories/1" }]],
    ["redirected", [307, { message: "Temporary Redirect" }]],
    ["a repository", [200, { full_name: "o/r", default_branch: "main", private: true, permissions: { push: true } }]],
  ];
  for (const [name, answer] of answers) {
    const url = await fakeGitHub(t, () => answer);
    const token = new PatReads(new GitHub({ token: TOKEN, api: url }));
    const app = new AppReads(new AppTokens({ app: new GitHubApp({ credential, api: url, sleep: async () => {} }) }));
    assert.deepEqual(await settled(app.repo("o/r")), await settled(token.repo("o/r")), `repo: ${name}`);
    assert.deepEqual(await settled(app.files("o/r", ["README.md"])), await settled(token.files("o/r", ["README.md"])), `files: ${name}`);
  }
});

test("the App's own calls: a 401 naming iat or exp is the clock, a rate limit keeps its wait", async (t) => {
  for (const said of [IAT, EXP]) {
    const url = await fakeGitHub(t, () => [500, {}], () => [401, { message: said }]);
    const reads = new AppReads(new AppTokens({ app: new GitHubApp({ credential, api: url, sleep: async () => {} }) }));
    const failure = await settled(reads.repo("o/r"));
    assert.deepEqual(failure, { kind: "auth", message: `GitHub rejected the App key (HTTP 401): ${said}`, hint: CLOCK_HINT });
  }
  const limited = await fakeGitHub(t, () => [500, {}], () => [429, { message: "Too many requests" }, { "Retry-After": "600" }]);
  const reads = new AppReads(new AppTokens({ app: new GitHubApp({ credential, api: limited, sleep: async () => {} }) }));
  assert.deepEqual(await settled(reads.repo("o/r")), { kind: "rate", message: "GitHub App: rate limit: Too many requests", retry_after: 600 });

  // the tokens agentd asks for: the clock's hint on the key's error
  const tokens = new AppTokens({
    app: { mintUse: async () => Promise.reject(classify(401, JSON.stringify({ message: EXP }))), identity: async () => Promise.reject(new Error("unused")) },
  });
  const minted = await settled(tokens.token("o/r", "api"));
  assert.deepEqual(minted, { kind: "auth", message: `GitHub rejected the App key (HTTP 401): ${EXP}`, hint: CLOCK_HINT });
});

test("a host's failure is a rate limit only when its kind is rate: a refusal, a transient failure and a credential's are not retried as one", () => {
  assert.equal(isRateLimitError(new HostError("rate", "GitHub's rate limit is spent", { retry_after: 60 })), true);
  for (const kind of ["refused", "transient", "auth"] as const) {
    assert.equal(isRateLimitError(new HostError(kind, `GitHub said no (${kind}), 429 in its words`)), false, kind);
  }
});

// GitHub's own answer decides (its status and its message), never a failure's text
test("rate-limit responses are recognised and ordinary failures are not", () => {
  const answer = (status: number, message: string): GitHubApiError =>
    new GitHubApiError(`GitHub GET /repos/o/r/issues failed: ${message} (HTTP ${status})`, { status, text: JSON.stringify({ message }), headers: new Headers() });
  assert.equal(isRateLimitError(answer(403, "API rate limit exceeded for 1.2.3.4")), true);
  assert.equal(isRateLimitError(answer(429, "Too Many Requests")), true);
  assert.equal(isRateLimitError(answer(403, "You have exceeded a secondary rate limit; try again later")), true);
  assert.equal(isRateLimitError(answer(403, "abuse detection mechanism")), true);
  assert.equal(isRateLimitError(new HostError("rate", "GitHub App: rate limit: slow down", { retry_after: 60 })), true);
  assert.equal(isRateLimitError(answer(404, "Not Found")), false);
  assert.equal(isRateLimitError(new Error("Bad credentials")), false);
  assert.equal(isRateLimitError(new Error("API rate limit exceeded")), false, "a text alone is not GitHub's answer");
});
