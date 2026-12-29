import { test } from "node:test";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import assert from "node:assert/strict";

import { API_ANSWER_MAX_BYTES } from "../src/api/queries.ts";
import { GitHubApiError, GitHubAuthError } from "../src/http/errors.ts";
import { isAuthError, isRateLimitError } from "./kinds.ts";
import { GitHub } from "../src/api/client.ts";
import { GitHubSource } from "../src/events/source.ts";
import type { Fetch } from "../src/api/types.ts";
import { PatReads } from "../src/host/host.ts";

const API = "https://api.github.com/";

/** A call as the fakes record it: a GET's path below the API, any other its method, path and body. */
const callOf = (url: string, init: RequestInit): string => {
  const path = url.slice(API.length);
  const method = init.method ?? "GET";
  return method === "GET" ? path : `${method} ${path} ${String(init.body ?? "")}`.trimEnd();
};

/** GitHub's API answering scripted bodies by path (a list: one a call, the last again), 404 for any other. */
function fakeApi(responses: Record<string, string | string[]>): { gh: GitHub; calls: () => string[] } {
  const log: string[] = [];
  const served = new Map<string, number>();
  const fetch: Fetch = async (url, init) => {
    log.push(callOf(url, init));
    const endpoint = url.slice(API.length);
    let value = responses[endpoint] ?? responses[endpoint.split("?")[0] as string];
    if (Array.isArray(value)) {
      const index = served.get(endpoint) ?? 0;
      served.set(endpoint, index + 1);
      value = value[Math.min(index, value.length - 1)];
    }
    if (value === undefined) return new Response(JSON.stringify({ message: `no scripted response for ${endpoint}` }), { status: 404 });
    return new Response(value, { status: 200 });
  };
  return { gh: new GitHub({ token: "test-token", fetch }), calls: () => log };
}

function comments(count: number, start = 1): Array<{ id: number }> {
  return Array.from({ length: count }, (_, index) => ({ id: start + index }));
}

test("listIssueCommentsSince asks for the updated-ascending stream from the cursor", async () => {
  const since = "2026-11-01T10:00:00Z";
  const endpoint = `repos/o/r/issues/comments?since=${since}&sort=updated&direction=asc&per_page=100&page=1`;
  const { gh, calls } = fakeApi({ [endpoint]: JSON.stringify([{ id: 7 }]) });

  const result = await gh.listIssueCommentsSince("o/r", since);

  assert.deepEqual(result.items, [{ id: 7 }]);
  assert.equal(result.truncated, false);
  assert.deepEqual(calls(), [endpoint]);
});

test("the stream is read with an explicit page loop that stops at a short page", async () => {
  const since = "2026-11-01T10:00:00Z";
  const page = (n: number) =>
    `repos/o/r/issues/comments?since=${since}&sort=updated&direction=asc&per_page=100&page=${n}`;
  const { gh, calls } = fakeApi({
    [page(1)]: JSON.stringify(comments(100)),
    [page(2)]: JSON.stringify(comments(3, 101)),
  });

  const result = await gh.listIssueCommentsSince("o/r", since);

  assert.equal(result.items.length, 103);
  assert.equal(result.truncated, false);
  assert.equal(calls().length, 2);
});

test("a stream longer than the page cap is reported as truncated, oldest first", async () => {
  const since = "2026-11-01T10:00:00Z";
  const page = (n: number) =>
    `repos/o/r/issues/comments?since=${since}&sort=updated&direction=asc&per_page=100&page=${n}`;
  const full = JSON.stringify(comments(100));
  const { gh, calls } = fakeApi({ [page(1)]: full, [page(2)]: full, [page(3)]: full });

  const result = await gh.listIssueCommentsSince("o/r", since, { maxPages: 3 });

  assert.equal(result.items.length, 300);
  assert.equal(result.truncated, true);
  assert.equal(calls().length, 3);
});

test("listPullCommentsSince reads the inline review comment stream", async () => {
  const since = "2026-11-01T10:00:00Z";
  const endpoint = `repos/o/r/pulls/comments?since=${since}&sort=updated&direction=asc&per_page=100&page=1`;
  const { gh, calls } = fakeApi({ [endpoint]: JSON.stringify([{ id: 9, path: "a.ts" }]) });

  const result = await gh.listPullCommentsSince("o/r", since);

  assert.deepEqual(result.items, [{ id: 9, path: "a.ts" }]);
  assert.deepEqual(calls(), [endpoint]);
});

test("react posts an eyes reaction to an issue comment", async () => {
  const endpoint = "repos/o/r/issues/comments/5/reactions";
  const { gh, calls } = fakeApi({ [endpoint]: "{}" });

  await gh.react("o/r", 5, "eyes", false);

  assert.deepEqual(calls(), [`POST ${endpoint} {"content":"eyes"}`]);
});

test("react uses the review comment endpoint for an inline comment", async () => {
  const endpoint = "repos/o/r/pulls/comments/5/reactions";
  const { gh, calls } = fakeApi({ [endpoint]: "{}" });

  await gh.react("o/r", 5, "eyes", true);

  assert.deepEqual(calls(), [`POST ${endpoint} {"content":"eyes"}`]);
});

test("getIssueRoutingState reads state and labels of a plain issue in one call", async () => {
  const { gh, calls } = fakeApi({
    "repos/o/r/issues/3": JSON.stringify({
      number: 3,
      title: "Add a feature",
      state: "open",
      labels: [{ name: "agent:blocked" }, { name: "bug" }],
    }),
  });

  const thread = await gh.getIssueRoutingState("o/r", 3);

  assert.deepEqual(thread, {
    number: 3,
    title: "Add a feature",
    state: "open",
    labels: ["agent:blocked", "bug"],
    isPull: false,
    merged: false,
    headRef: null,
    crossRepository: false,
    body: "",
    url: "",
    author: "",
  });
  assert.equal(calls().length, 1);
});

test("getIssueRoutingState follows a pull request to its head branch and merge state", async () => {
  const { gh, calls } = fakeApi({
    "repos/o/r/issues/101": JSON.stringify({
      number: 101,
      title: "Draft",
      state: "closed",
      labels: [],
      pull_request: { url: "https://api.github.com/repos/o/r/pulls/101" },
    }),
    "repos/o/r/pulls/101": JSON.stringify({
      number: 101,
      state: "closed",
      merged: true,
      head: { ref: "agent/issue-1-add-a-feature", repo: { full_name: "o/r" } },
    }),
  });

  const thread = await gh.getIssueRoutingState("o/r", 101);

  assert.equal(thread.isPull, true);
  assert.equal(thread.state, "closed");
  assert.equal(thread.merged, true);
  assert.equal(thread.headRef, "agent/issue-1-add-a-feature");
  assert.equal(thread.crossRepository, false);
  assert.equal(calls().length, 2);
});

test("a malformed issue payload is an error, never a guess", async () => {
  const { gh } = fakeApi({ "repos/o/r/issues/3": JSON.stringify({ title: "no number" }) });

  await assert.rejects(() => gh.getIssueRoutingState("o/r", 3), /unexpected issue payload/);
});

test("a pull request from a fork, or from a deleted fork, is cross-repository", async () => {
  for (const head of [{ ref: "agent/issue-1-x", repo: { full_name: "someone/r" } }, { ref: "agent/issue-1-x", repo: null }]) {
    const { gh } = fakeApi({
      "repos/o/r/issues/101": JSON.stringify({
        number: 101,
        title: "From a fork",
        state: "open",
        labels: [],
        pull_request: { url: "https://api.github.com/repos/o/r/pulls/101" },
      }),
      "repos/o/r/pulls/101": JSON.stringify({ number: 101, state: "open", merged: false, head }),
    });

    const thread = await gh.getIssueRoutingState("o/r", 101);

    assert.equal(thread.crossRepository, true, JSON.stringify(head));
  }
});

test("the head repository is compared without regard to case", async () => {
  const { gh } = fakeApi({
    "repos/Org/Repo/issues/7": JSON.stringify({ number: 7, title: "t", state: "open", labels: [], pull_request: {} }),
    "repos/Org/Repo/pulls/7": JSON.stringify({ number: 7, state: "open", merged: false, head: { ref: "agent/issue-1", repo: { full_name: "org/repo" } } }),
  });
  assert.equal((await gh.getIssueRoutingState("Org/Repo", 7)).crossRepository, false);
});

/** GitHub answering every call `status` with `message` (null: no answer at all). */
function failing(answer: [number, string] | null): { gh: GitHub } {
  const fetch: Fetch = async () => {
    if (answer === null) throw new TypeError("fetch failed", { cause: new Error("getaddrinfo ENOTFOUND api.github.com") });
    return new Response(JSON.stringify({ message: answer[1] }), { status: answer[0] });
  };
  return { gh: new GitHub({ token: "test-token", fetch }) };
}

// a rejected credential is GitHub's 401, whatever its message
const REJECTED_TOKEN: Array<[number, string]> = [[401, "Bad credentials"], [401, "Requires authentication"]];

const NOT_A_REJECTED_TOKEN: Array<[number, string] | null> = [
  [403, "Resource not accessible by personal access token"],
  [404, "Not Found"],
  [403, "API rate limit exceeded for user ID 1."],
  [422, "Validation Failed"],
  null,
  // a message that speaks of a 401 is not one: only the status counts
  [422, "the comment body said: HTTP 401 Bad credentials"],
  [404, "see: Bad credentials (HTTP 401)"],
];

test("a rejected token is an auth error, whatever GitHub's message", async () => {
  for (const stderr of REJECTED_TOKEN) {
    const { gh } = failing(stderr);
    await assert.rejects(gh.login(), (error: unknown) => {
      assert.ok(error instanceof GitHubAuthError, String(stderr));
      assert.ok(isAuthError(error), String(stderr));
      assert.equal(isRateLimitError(error), false, String(stderr));
      assert.match((error as Error).message, /401/);
      return true;
    });
  }
});

test("other GitHub failures are not auth errors", async () => {
  for (const stderr of NOT_A_REJECTED_TOKEN) {
    const { gh } = failing(stderr);
    await assert.rejects(gh.login(), (error: unknown) => {
      assert.equal(isAuthError(error), false, String(stderr));
      assert.ok(!(error instanceof GitHubAuthError), String(stderr));
      return true;
    });
  }
});

// only GitHub's own answer counts (its status and `said`), never the call's text
test("a number in the call's path is not a rate limit; GitHub's status and its message are what count", () => {
  const failure = (status: number, message: string, path = "/repos/o/r/issues/429"): Error =>
    new GitHubApiError(`GitHub GET ${path} failed: ${message || "no message"} (HTTP ${status})`, { status, text: JSON.stringify({ message }), headers: new Headers() });
  assert.equal(isRateLimitError(failure(404, "Not Found")), false, "issue #429 does not exist");
  assert.equal(isRateLimitError(failure(404, "Not Found", "/repos/o/r/issues/1429")), false);
  assert.equal(isRateLimitError(failure(403, "API rate limit exceeded for user ID 1.")), true);
  assert.equal(isRateLimitError(failure(403, "You have exceeded a secondary rate limit")), true);
  assert.equal(isRateLimitError(failure(429, "")), true);
  assert.equal(isRateLimitError(new Error("GitHub POST /graphql failed: Could not resolve to an Issue with the number of 429.")), false, "a text holding 429");
  assert.equal(isRateLimitError(new Error("API rate limit exceeded")), false, "a bare text is not GitHub's answer");
});

const reviewPage = (page: number): string => `repos/o/r/pulls/5/comments?sort=created&direction=asc&per_page=100&page=${page}`;

test("reviewThreadBefore reads the pull request's review comments until the mention's page and returns its thread", async () => {
  const first = Array.from({ length: 100 }, (_, index) => ({ id: index + 1, body: `other ${index + 1}`, user: { login: "x" } }));
  const second = [
    { id: 101, body: "root", user: { login: "bob" }, created_at: "2026-11-01T10:00:00Z" },
    { id: 102, body: "/abox fix", user: { login: "alice" }, in_reply_to_id: 101, created_at: "2026-11-01T10:01:00Z" },
  ];
  const { gh, calls } = fakeApi({
    [reviewPage(1)]: JSON.stringify(first),
    [reviewPage(2)]: JSON.stringify(second),
    [reviewPage(3)]: JSON.stringify([]),
  });

  const thread = await gh.reviewThreadBefore("o/r", 5, 102);

  assert.deepEqual(thread, [{ author: "bob", createdAt: "2026-11-01T10:00:00Z", body: "root" }]);
  assert.deepEqual(calls(), [reviewPage(1), reviewPage(2)], "reading stops at the page that has the mention");
});

test("reviewThreadBefore stops after a short page, and after the page cap, without looping", async () => {
  const short = fakeApi({ [reviewPage(1)]: JSON.stringify([{ id: 1, body: "only", user: { login: "bob" } }]) });
  assert.equal(await short.gh.reviewThreadBefore("o/r", 5, 99), null, "a comment that was never seen is not an empty thread");
  assert.equal(short.calls().length, 1);

  const full = JSON.stringify(Array.from({ length: 100 }, (_, index) => ({ id: index + 1, body: "x", user: { login: "x" } })));
  const capped = fakeApi({ [reviewPage(1)]: full, [reviewPage(2)]: full, [reviewPage(3)]: full });
  assert.equal(await capped.gh.reviewThreadBefore("o/r", 5, 99999, { maxPages: 2 }), null);
  assert.equal(capped.calls().length, 2);
});

test("reviewThreadBefore fails on a payload that is not a list, so the caller can decide", async () => {
  const { gh } = fakeApi({ [reviewPage(1)]: JSON.stringify({ message: "Not Found" }) });
  await assert.rejects(gh.reviewThreadBefore("o/r", 5, 1), /unexpected pull request review comments payload/);
});



test("an answer past its bound is a failed one: a file's text is left out, a stream page is an error", async () => {
  const b64 = (text: string): string => Buffer.from(text).toString("base64");
  // a body that never ends: a MiB at a time, one past API_ANSWER_MAX_BYTES before the reader lets go
  const endless = (): Response => {
    const chunk = new Uint8Array(1 << 20).fill(0x20);
    let sent = 0;
    return new Response(new ReadableStream({
      pull(controller) {
        sent += chunk.length;
        if (sent > API_ANSWER_MAX_BYTES + chunk.length) controller.close();
        else controller.enqueue(chunk);
      },
    }), { status: 200 });
  };
  const fetch: Fetch = async (url) => {
    const endpoint = url.slice(API.length);
    const json = (value: unknown): Response => new Response(JSON.stringify(value), { status: 200 });
    if (endpoint === "repos/o/r") return json({ default_branch: "main", private: false });
    if (endpoint === "repos/o/r/contents/") return json([{ type: "file", name: "package.json" }, { type: "file", name: "README.md" }]);
    if (endpoint === "repos/o/r/contents/package.json") return endless();
    if (endpoint === "repos/o/r/contents/README.md") return json({ content: `${b64("# hi")}\n` });
    if (endpoint.startsWith("repos/o/r/issues/comments")) return endless();
    return new Response("{}", { status: 404 });
  };
  const gh = new GitHub({ token: "test-token", fetch });
  const answer = await gh.apiAnswer("o/r", "repos/o/r/contents/package.json");
  assert.deepEqual([answer.ok, answer.text, answer.detail], [false, "", `the answer was cut at ${API_ANSWER_MAX_BYTES >> 20} MiB`]);
  const files = await new PatReads(gh).files("o/r", ["package.json", "README.md"]);
  assert.deepEqual(files.files, [{ name: "README.md", text: "# hi" }], "the cut text is left out, as a file GitHub did not give whole");
  await assert.rejects(gh.listIssueCommentsSince("o/r", "2026-11-01T10:00:00Z"), /the answer was cut at 32 MiB/);
});

// the calls gh made are the API's own; each keeps what gh did
test("the API calls gh's commands became: a diff's media type, a branch's own head, Link pages, an issue's comment pages", async () => {
  const seen: Array<{ call: string; accept: string | null }> = [];
  const fetch: Fetch = async (url, init) => {
    seen.push({ call: callOf(url, init), accept: new Headers(init.headers).get("accept") });
    const path = url.slice(API.length);
    const json = (value: unknown, headers: Record<string, string> = {}): Response => new Response(JSON.stringify(value), { status: 200, headers });
    if (path === "repos/o/r/pulls/3") return new Response("diff --git a/x b/x\n", { status: 200 });
    if (path.startsWith("repos/o/r/pulls?head=")) return json([{ number: 4, html_url: "u4", state: "open", draft: true, head: { ref: "agent/issue-1-x" } }]);
    if (path === "repos/o/r/issues/1/comments?per_page=100") return json([{ id: 1 }], { Link: `<${API}repos/o/r/issues/1/comments?per_page=100&page=2>; rel="next", <${API}repos/o/r/issues/1/comments?per_page=100&page=2>; rel="last"` });
    if (path === "repos/o/r/issues/1/comments?per_page=100&page=2") return json([{ id: 2 }]);
    if (path === "graphql") {
      const after = (JSON.parse(String(init.body)) as { variables: { after: string | null } }).variables.after;
      const page = (n: number, next: boolean) => ({
        data: { repository: { issue: {
          number: 1, title: "t", body: "b", url: "u", state: "OPEN", updatedAt: "now", author: { login: "alice" }, labels: { nodes: [{ name: "bug" }] },
          comments: { nodes: [{ author: { login: `c${n}` }, body: `#${n}`, createdAt: "at" }], pageInfo: { hasNextPage: next, endCursor: next ? "cursor" : null } },
        } } },
      });
      return json(after === null ? page(1, true) : page(2, false));
    }
    return new Response("{}", { status: 404 });
  };
  const gh = new GitHub({ token: "t", fetch });
  assert.equal(await gh.pullDiff("o/r", 3), "diff --git a/x b/x\n");
  assert.equal(seen.at(-1)?.accept, "application/vnd.github.diff");
  assert.deepEqual(await gh.openPullForBranch("o/r", "agent/issue-1-x"), { number: 4, url: "u4", headRefName: "agent/issue-1-x", isDraft: true });
  assert.equal(seen.at(-1)?.call, "repos/o/r/pulls?head=o%3Aagent%2Fissue-1-x&state=open&per_page=1", "the head is this repository's branch");
  assert.deepEqual((await gh.conversationComments("o/r", 1)).map((c) => c.id), [1, 2], "Link's next page followed, as --paginate did");
  const issue = await gh.viewIssue("o/r", 1);
  assert.deepEqual([issue.state, issue.labels, issue.author, issue.comments.map((c) => c.body)], ["OPEN", [{ name: "bug" }], { login: "alice" }, ["#1", "#2"]]);
});

test("a conversation of any size is read within a bound: its newest comments, and the answer says that older ones were left out", async () => {
  const bodies = (page: number) => Array.from({ length: 100 }, (_, i) => `${page}.${i} `.padEnd(65_536, "x"));
  const fetch: Fetch = async (url, init) => {
    if (!url.endsWith("graphql")) {
      const second = url.endsWith("page=2");
      const next = `<${API}repos/o/r/issues/1/comments?per_page=100&page=2>; rel="next"`;
      return new Response(JSON.stringify(bodies(second ? 2 : 1).map((body, id) => ({ id, body }))), { status: 200, headers: second ? {} : { Link: next } });
    }
    const first = (JSON.parse(String(init.body)) as { variables: { after: string | null } }).variables.after === null;
    const comments = { nodes: bodies(first ? 1 : 2).map((body) => ({ author: { login: "c" }, body, createdAt: "at" })), pageInfo: { hasNextPage: first, endCursor: "c" } };
    return new Response(JSON.stringify({ data: { repository: { issue: { number: 1, title: "t", body: "b", url: "u", state: "OPEN", updatedAt: "now", labels: { nodes: [] }, comments } } } }), { status: 200 });
  };
  const gh = new GitHub({ token: "t", fetch });
  const source = new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b" });
  const thread = await source.context({ thread: "o/r#1" });
  assert.equal(thread.comments_cut, true);
  for (const comments of [thread.comments, await gh.conversationComments("o/r", 1)]) {
    assert.deepEqual([comments.length, comments[0]?.body?.slice(0, 5), comments.at(-1)?.body?.slice(0, 5)], [128, "1.72 ", "2.99 "], "8 MiB: the newest");
  }
});

test("a label already there is created; one the issue lacks is removed; any other refusal fails, the token never in it", async () => {
  const answers: Record<string, [number, unknown]> = {
    "POST repos/o/r/labels": [422, { message: "Validation Failed", errors: [{ resource: "Label", code: "already_exists", field: "name" }] }],
    "DELETE repos/o/r/issues/1/labels/agent%3Aworking": [404, { message: "Label does not exist" }],
    "DELETE repos/o/r/issues/2/labels/agent%3Aworking": [403, { message: "Resource not accessible by integration" }],
  };
  const fetch: Fetch = async (url, init) => {
    const [status, body] = answers[`${init.method} ${url.slice(API.length)}`] ?? [500, {}];
    return new Response(JSON.stringify(body), { status });
  };
  const gh = new GitHub({ token: "ghp_secret_value_0001", fetch });
  await gh.createLabel("o/r", "agent:working", "fbca04", "An abox run is active");
  await gh.removeLabel("o/r", 1, "agent:working");
  await assert.rejects(gh.removeLabel("o/r", 2, "agent:working"), (error: unknown) => {
    assert.match((error as Error).message, /^GitHub DELETE \/repos\/o\/r\/issues\/2\/labels\/agent%3Aworking failed: Resource not accessible by integration \(HTTP 403\)$/);
    assert.doesNotMatch((error as Error).message, /ghp_secret/);
    return true;
  });
});

// a request with a key never follows a redirect: the token reaches no other path or host, and the call fails
test("a redirect from the API is a failed call, never followed", async () => {
  const listen = (server: Server): Promise<string> =>
    new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(`http://127.0.0.1:${(server.address() as AddressInfo).port}`)));
  let reached = 0;
  const other = createServer((_req, res) => (reached += 1, res.end('{"login":"elsewhere"}')));
  const otherUrl = await listen(other);
  const api = createServer((_req, res) => (res.writeHead(302, { Location: `${otherUrl}/user` }), res.end()));
  const apiUrl = await listen(api);
  try {
    const gh = new GitHub({ token: "test-token", api: apiUrl });
    await assert.rejects(gh.login(), /redirect/);
    assert.equal(reached, 0, "the redirect's target got no request");
  } finally {
    api.close();
    other.close();
  }
});

test("an API call runs no program: the token goes only in its Authorization header, never its URL", async () => {
  const seen: Array<{ url: string; authorization: string | null }> = [];
  const fetch: Fetch = async (url, init) => {
    seen.push({ url, authorization: new Headers(init.headers).get("authorization") });
    return new Response("[]", { status: 200 });
  };
  await new GitHub({ token: "ghp_test", fetch }).listLabels("alice/site");
  assert.deepEqual(seen, [{ url: "https://api.github.com/repos/alice/site/labels?per_page=100", authorization: "Bearer ghp_test" }]);
});
