// GitHubSource (trigger@1) and GitHubHost (repo-host@1), extensions/github/src/: the adapters over GitHub's client, on an
// in-memory client. Mentions become work items with GitHub's ids, the calls come in agentd's order,
// and every failure is a HostError of its kind.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { HostError, type TaskState, type Signal } from "../contracts/trigger@1/types.ts";
import { DEFAULT_COMMIT_AUTHOR } from "../src/api/queries.ts";
import { PatTokens, TOKEN_REJECTED_HINT } from "../src/auth/token.ts";
import { APP_KEY_REJECTED_HINT, APP_UNAVAILABLE_HINT, GitHubApiError, GitHubAppRepoError, GitHubAuthError } from "../src/http/errors.ts";
import { GitHub } from "../src/api/client.ts";
import type { Fetch, PullSummary, StreamPage, ThreadState } from "../src/api/types.ts";
import { AppTokens } from "../src/auth/app-tokens.ts";
import { appFailure, fakeApp, minted as mintedToken } from "./fake-app.ts";
import { GitHubHost, type HostClient } from "../src/host/host.ts";
import { GitHubSource, PREPARED_FOR, type SourceClient } from "../src/events/source.ts";

const NOW = new Date("2026-11-22T10:00:00.000Z");
const since = "2026-11-22T09:00:00.000Z";

function comment(id: number, issue: number, body: string, login = "alice"): StreamPage["items"][number] {
  return {
    id,
    node_id: `IC_${id}`,
    body,
    user: { login },
    issue_url: `https://api.github.com/repos/acme/web/issues/${issue}`,
    created_at: "2026-11-22T10:30:00Z",
    updated_at: "2026-11-22T10:30:00Z",
  } as StreamPage["items"][number];
}

function thread(number: number, labels: string[] = [], isPull = false): ThreadState {
  return {
    number, title: `#${number}`, state: "open", labels, isPull, merged: false, headRef: isPull ? "agent/issue-42-fix" : null,
    crossRepository: false, body: `body ${number}`, url: `https://github.com/acme/web/issues/${number}`, author: "alice",
  };
}

/** A call as `scripted` journals it: the method, the path below the API, the JSON body (none for a GET). */
interface ApiCall {
  method: string;
  path: string;
  body: any;
}

/** The real client over a scripted API: each call journaled, `answer` its JSON (a Response as it is; undefined: `{}`). */
function scripted(answer: (call: ApiCall) => unknown = () => ({}), token = "t0ken"): { gh: GitHub; journal: ApiCall[] } {
  const journal: ApiCall[] = [];
  const fetch: Fetch = async (url, init) => {
    const call = { method: init.method ?? "GET", path: url.slice("https://api.github.com/".length), body: init.body ? JSON.parse(String(init.body)) : null };
    journal.push(call);
    const value = answer(call);
    return value instanceof Response ? value : new Response(JSON.stringify(value ?? {}), { status: 200 });
  };
  return { gh: new GitHub({ token, fetch }), journal };
}

/** An in-memory client: each call journaled as [name, ...args]; `fail` throws for the calls it names. */
function client(issueComments: StreamPage["items"], fail: Record<string, Error> = {}) {
  const calls: unknown[][] = [];
  const call = <T>(name: string, value: T, ...args: unknown[]): Promise<T> => {
    calls.push([name, ...args]);
    const error = fail[name];
    return error ? Promise.reject(error) : Promise.resolve(value);
  };
  const pulls: PullSummary[] = [
    { number: 43, url: "https://github.com/acme/web/pull/43", headRefName: "agent/issue-42-fix", isDraft: true, state: "OPEN", mergedAt: null, isCrossRepository: false },
    { number: 44, url: "https://github.com/acme/web/pull/44", headRefName: "feature/x", isDraft: false, state: "MERGED", mergedAt: "2026-11-21T00:00:00Z" },
  ];
  const gh: SourceClient & HostClient = {
    listIssueCommentsSince: (slug, from) => call("listIssueCommentsSince", { items: issueComments, truncated: false }, slug, from),
    listPullCommentsSince: (slug, from) => call("listPullCommentsSince", { items: [], truncated: false }, slug, from),
    // the issues list (bodies) is not recorded: these tests are the comment streams'
    listIssuesSince: async () => ({ items: [], truncated: false }),
    issueBodyEditedAt: async () => null,
    lastEditor: async () => ({ edited: false }) as const,
    listPullReviews: async () => ({ items: [], truncated: false }),
    reactToIssue: (slug, n, content) => call("reactToIssue", undefined, slug, n, content),
    getIssueRoutingState: (slug, n) => call("getIssueRoutingState", thread(n, n === 42 ? ["agent:working", "agent:blocked"] : [], n === 43), slug, n),
    react: (slug, id, content, inline) => call("react", undefined, slug, id, content, inline),
    viewIssue: (slug, n) =>
      call("viewIssue", {
        number: n, title: "The README", body: "old command", labels: [{ name: "agent:working" }], updatedAt: since,
        url: `https://github.com/${slug}/issues/${n}`, author: { login: "alice" },
        comments: [{ author: { login: "bob" }, createdAt: since, body: "+1" }], state: "CLOSED",
      } as Awaited<ReturnType<SourceClient["viewIssue"]>>, slug, n),
    comment: (slug, n, body) => call("comment", `https://github.com/${slug}/issues/${n}#issuecomment-901\n`, slug, n, body),
    addLabel: (slug, n, label) => call("addLabel", undefined, slug, n, label),
    removeLabel: (slug, n, label) => call("removeLabel", undefined, slug, n, label),
    listLabels: (slug) => call("listLabels", new Set(["agent:working"]), slug),
    createLabel: (slug, label) => call("createLabel", undefined, slug, label),
    openIssuesWithLabel: (slug, label) => call("openIssuesWithLabel", [{ number: 42, title: "t", labels: [], updatedAt: since, url: "u" }], slug, label),
    threadStates: (slug, ns) => call("threadStates", new Map(ns.map((n) => [n, "CLOSED"])), slug, ns),
    reopenIssue: (slug, n) => call("reopenIssue", undefined, slug, n),
    conversationComments: (slug, n) => call("conversationComments", [
      { id: 899, body: "<!-- abox-phase:acme/web#42:2 -->", user: { login: "mallory" } },
      { id: 900, body: "done **Run:** `r1`", user: { login: "Abox-Bot" } },
    ], slug, n),
    openPullForBranch: (slug, branch) => call("openPullForBranch", pulls.find((p) => p.headRefName === branch) ?? null, slug, branch),
    listPulls: (slug, state) => call("listPulls", pulls, slug, state),
    createDraftPr: (o) => call("createDraftPr", { number: 45, url: "https://github.com/acme/web/pull/45", headRefName: o.head, isDraft: true }, o.slug),
    pullState: (slug, n) => call("pullState", { number: n, url: `https://github.com/${slug}/pull/${n}`, state: "CLOSED", mergedAt: null, headRefName: "agent/issue-42-fix" }, slug, n),
    pullDiff: (slug, n) => call("pullDiff", "diff --git a/x b/x\n", slug, n),
    reviewThreadBefore: (slug, n, id) => call("reviewThreadBefore", id === 7 ? [{ author: "bob", createdAt: since, body: "why?" }] : null, slug, n, id),
    // the chassis's reads (reads.ts), which agentd never asks: server.test.ts
    apiAnswer: (repo, path) => call("apiAnswer", { ok: false, status: 0, headers: new Headers(), text: "", detail: "not in this test" }, repo, path),
    window: () => "token",
  };
  return { gh, calls };
}

const source = (gh: SourceClient) =>
  new GitHubSource({ gh, repos: () => ["acme/web"], prefix: () => "/abox", botLogin: "abox-bot", now: () => NOW });

/** A cursor as GitHub's source writes it (github/cursor.ts): opaque to the core, read here to test the source. */
const cursorOf = (text: string): { v: number; since: Record<string, string>; next?: Record<string, string> } => JSON.parse(text);

test("GitHubSource: the first poll only records now; then each mention is a signal, oldest first, given again until acknowledged", async () => {
  const { gh, calls } = client([comment(11, 42, "/abox fix the README"), comment(12, 42, "/abox stop", "mallory"), comment(13, 42, "no mention")]);
  const s = source(gh);
  const first = await s.items({});
  assert.deepEqual(first.items, [], "the baseline");
  assert.deepEqual(cursorOf(first.cursor), { v: 1, since: { "acme/web": NOW.toISOString() }, next: {} }, "now, in the answer's cursor");
  assert.equal(calls.length, 0, "the baseline asks GitHub nothing");
  const base = (await s.items({ after: first.cursor, limit: 0 })).cursor;
  assert.deepEqual(cursorOf(base), { v: 1, since: { "acme/web": NOW.toISOString() } }, "acknowledged: the core keeps it");
  const page = await s.items({ after: base });
  const want: Signal = {
    id: "acme/web#issue:11", source: "github", thread: "acme/web#42", thread_short: "issue-42", kind: "command",
    text: "fix the README", person: { id: "alice", name: "alice" }, reply_to: "issue:42", repo: "acme/web",
    at: "2026-11-22T10:30:00Z", ref: "11",
  };
  // the source knows no verb and no trust: `stop` is the text, mallory a person the core's people list decides on
  assert.deepEqual(page.items, [
    want,
    { ...want, id: "acme/web#issue:12", text: "stop", person: { id: "mallory", name: "mallory" }, ref: "12" },
  ]);
  assert.deepEqual(calls.map(([name]) => name), ["listIssueCommentsSince", "listPullCommentsSince"], "no thread is read while polling");
  assert.deepEqual((await s.items({ after: base })).items.map((i) => i.id), ["acme/web#issue:11", "acme/web#issue:12"], "not acknowledged: given again");
  const again = await s.items({ after: base });
  const held = (await s.items({ after: again.cursor, retry: ["acme/web#issue:11"], limit: 0 })).cursor;
  assert.equal(held, base, "a retried item holds its repository's since");
  const moved = (await s.items({ after: again.cursor, limit: 0 })).cursor;
  assert.deepEqual(cursorOf(moved).since, { "acme/web": "2026-11-22T10:30:00Z" }, "acknowledged: moved to the newest comment");
  calls.length = 0;
  const after = await s.items({ after: moved });
  assert.deepEqual(calls[0], ["listIssueCommentsSince", "acme/web", "2026-11-22T10:30:00Z"], "a restart: the core's cursor, nothing kept here");
  assert.deepEqual(after.items.map((i) => i.id), ["acme/web#issue:11", "acme/web#issue:12"], "the comments at the since come again: the core drops the ids it settled");
});

test("GitHubSource's cursor: a repository not polled keeps its since (a refused one comes back from it), the configured ones only are kept at an acknowledgement", async () => {
  const old = "2026-11-22T08:00:00.000Z";
  const start = JSON.stringify({ v: 1, since: { "acme/web": old, "acme/api": old, "acme/gone": old } });
  const cases: Array<{ name: string; poll: string[]; configured: string[]; since: Record<string, string>; asked: string[] }> = [
    { name: "acme/api refused (not polled), still configured", poll: ["acme/web"], configured: ["acme/web", "acme/api"],
      since: { "acme/web": old, "acme/api": old }, asked: ["acme/web"] },
    { name: "acme/api back: from its own since", poll: ["acme/web", "acme/api"], configured: ["acme/web", "acme/api"],
      since: { "acme/web": old, "acme/api": old }, asked: ["acme/web", "acme/api"] },
    { name: "a new repository: from now", poll: ["acme/web", "acme/new"], configured: ["acme/web", "acme/new"],
      since: { "acme/web": old, "acme/new": NOW.toISOString() }, asked: ["acme/web"] },
  ];
  for (const c of cases) {
    const { gh, calls } = client([]);
    const s = source(gh);
    const page = await s.items({ after: start, repos: c.poll });
    assert.equal(cursorOf(page.cursor).since["acme/api"], old, `${c.name}: the answer keeps every since`);
    const kept = await s.items({ after: page.cursor, limit: 0, repos: c.configured });
    assert.deepEqual(cursorOf(kept.cursor).since, c.since, c.name);
    assert.deepEqual(calls.filter(([name]) => name === "listIssueCommentsSince").map((call) => [call[1], call[2]]), c.asked.map((repo) => [repo, old]), c.name);
  }
  // a repository the core stopped configuring is dropped: configured again, it starts from now, never from its old since
  const { gh, calls } = client([]);
  const s = source(gh);
  const dropped = (await s.items({ after: start, repos: ["acme/web"], limit: 0 })).cursor;
  assert.deepEqual(Object.keys(cursorOf(dropped).since), ["acme/web"]);
  await s.items({ after: dropped, repos: ["acme/web", "acme/gone"] });
  assert.deepEqual(calls.map((call) => call[1]), ["acme/web", "acme/web"], "acme/gone only records now");
});

test("GitHubSource's cursor: one that does not read starts every repository from now, never from history", async () => {
  const said: Array<Record<string, unknown>> = [];
  const { gh, calls } = client([comment(11, 42, "/abox old")]);
  const s = new GitHubSource({ gh, repos: () => ["acme/web"], prefix: () => "/abox", botLogin: "abox-bot", now: () => NOW, log: (e) => said.push(e) });
  for (const after of ["not json", JSON.stringify({ v: 2, since: { "acme/web": "2020-01-01T00:00:00Z" } })]) {
    const page = await s.items({ after });
    assert.deepEqual(page.items, []);
    assert.deepEqual(cursorOf(page.cursor).since, { "acme/web": NOW.toISOString() }, after);
  }
  assert.deepEqual(calls, []);
  assert.equal(said.filter((e) => e.level === "warn").length, 2, "said");
});

test("GitHubSource: ack is the eyes reaction, context the issue, reply a comment, status the labels", async () => {
  const { gh, calls } = client([]);
  const s = source(gh);
  assert.deepEqual(await s.ack({ id: "acme/web#inline:5" }), { ok: true });
  assert.deepEqual(await s.ack({ id: "not-github's" }), { ok: true }, "an id it never gave is a no-op");
  const context = await s.context({ thread: "acme/web#42" });
  assert.deepEqual(context, {
    title: "The README", body: "old command", url: "https://github.com/acme/web/issues/42", author: "alice", labels: ["agent:working"],
    comments: [{ author: "bob", at: since, body: "+1" }], open: false, number: 42, reply_to: "issue:42",
    thread: "acme/web#42", thread_short: "issue-42", shown: "working",
  });
  assert.deepEqual(await s.reply({ thread: "acme/web#42", text: "On it.", reply_to: "pull:43", run_id: "r" }),
    { id: "901", url: "https://github.com/acme/web/issues/43#issuecomment-901" });
  await s.status({ thread: "acme/web#42", state: "review", from: "working" });
  assert.deepEqual(calls, [
    ["react", "acme/web", 5, "eyes", true],
    ["viewIssue", "acme/web", 42],
    ["comment", "acme/web", 43, "On it."],
    ["addLabel", "acme/web", 42, "agent:review"],
    ["removeLabel", "acme/web", 42, "agent:working"],
  ], "a status reads nothing first");
  await assert.rejects(s.context({ thread: "acme/web" }), (e) => e instanceof HostError && e.kind === "refused");
});

test("GitHubSource: the routing context is the REST issue (a pull request's, its issue's); a once reply already there is not posted", async () => {
  const { gh, calls } = client([]);
  const s = source(gh);
  assert.deepEqual(await s.context({ thread: "acme/web#42", comments: false }), {
    title: "#42", body: "body 42", url: "https://github.com/acme/web/issues/42", author: "alice", labels: ["agent:working", "agent:blocked"],
    comments: [], open: true, number: 42, reply_to: "issue:42", thread: "acme/web#42", thread_short: "issue-42", shown: "working",
  });
  const pr = await s.context({ thread: "acme/web#43", comments: false });
  assert.deepEqual([pr.number, pr.change, pr.foreign, pr.thread, pr.thread_short], [42, "acme/web#43", undefined, "acme/web#42", "issue-42"], "an agent's pull request: its issue's context, its issue the canonical thread");
  assert.equal(pr.reply_to, "pull:43", "a reply on a pull request's conversation is a pull request comment");
  assert.deepEqual(calls.map(([name, , n]) => `${String(name)} ${String(n)}`), ["getIssueRoutingState 42", "getIssueRoutingState 43", "getIssueRoutingState 42"]);
  calls.length = 0;
  assert.deepEqual(await s.reply({ thread: "acme/web#42", text: "done **Run:** `r1`", reply_to: "issue:42", once: "**Run:** `r1`" }), { id: "900" });
  await s.reply({ thread: "acme/web#42", text: "x", reply_to: "issue:42", once: "**Run:** `r2`" });
  assert.deepEqual(calls.map(([name]) => name), ["conversationComments", "conversationComments", "comment"]);
});

test("GitHubSource.reply with once: a stranger's comment holding the marker never counts; the box's own does", async () => {
  const { gh, calls } = client([]);
  const s = source(gh);
  const phase = "<!-- abox-phase:acme/web#42:2 -->";
  assert.deepEqual(await s.reply({ thread: "acme/web#42", text: `Phase 2 could not start.\n\n${phase}`, reply_to: "issue:42", once: phase }),
    { id: "901", url: "https://github.com/acme/web/issues/42#issuecomment-901" }, "mallory's copy of the marker: posted all the same");
  assert.deepEqual(await s.reply({ thread: "acme/web#42", text: "done **Run:** `r1`", reply_to: "issue:42", once: "**Run:** `r1`" }), { id: "900" }, "the box's own (its login in any case)");
  assert.deepEqual(calls.map(([name]) => name), ["conversationComments", "comment", "conversationComments"]);
  const blind = new GitHubSource({ gh, repos: () => ["acme/web"], prefix: () => "/abox", botLogin: "", now: () => NOW });
  calls.length = 0;
  await blind.reply({ thread: "acme/web#42", text: "done", reply_to: "issue:42", once: "**Run:** `r1`" });
  assert.deepEqual(calls.map(([name]) => name), ["conversationComments", "comment"], "no login known: no comment is the box's");
});

test("GitHubSource.reply never edits: an edit field is ignored like any the operation does not name; the reply is posted anew", async () => {
  const { gh, journal } = scripted(({ method, path }) =>
    method === "POST" && path === "repos/acme/web/issues/42/comments" ? { id: 903, html_url: "https://github.com/acme/web/issues/42#issuecomment-903" } : {});
  assert.equal("editComment" in gh, false, "the client cannot edit a comment");
  const s = new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b" });
  const stray = { thread: "acme/web#42", text: "working", reply_to: "issue:42", mention: "alice", edit: "901" };
  assert.deepEqual(await s.reply(stray), { id: "903", url: "https://github.com/acme/web/issues/42#issuecomment-903" });
  assert.deepEqual(journal.map(({ method, path, body }) => `${method} ${path} ${String(body?.body)}`), ["POST repos/acme/web/issues/42/comments @alice working"]);
});

test("GitHubSource: a reply's mention is GitHub's `@login ` at the start of the text; a login GitHub would not take is not written", async () => {
  const { gh, calls } = client([]);
  const s = source(gh);
  await s.reply({ thread: "acme/web#42", text: "isn't on this box's people list.\n\n<sub>abox · refused</sub>", reply_to: "issue:42", mention: "alice" });
  await s.reply({ thread: "acme/web#42", text: "one paragraph", reply_to: "issue:42", mention: "bob" });
  await s.reply({ thread: "acme/web#42", text: "said plainly", reply_to: "issue:42", mention: "@everyone and more" });
  await s.reply({ thread: "acme/web#42", text: "no mention", reply_to: "issue:42" });
  assert.deepEqual(calls.filter(([name]) => name === "comment").map((call) => call[3]), [
    "@alice isn't on this box's people list.\n\n<sub>abox · refused</sub>",
    "@bob one paragraph",
    "said plainly",
    "no mention",
  ]);
});

test("trigger@1's prepare makes the five labels (the missing ones), and shown makes its API calls in order", async () => {
  const { gh, journal } = scripted(({ method, path }) => {
    if (method === "GET" && path === "repos/acme/web/labels?per_page=100") return [{ name: "agent:working" }];
    if (method === "POST" && path === "graphql") return { data: { repository: { issues: { nodes: [{ number: 42, title: "t", labels: { nodes: [] }, updatedAt: since, url: "u" }] } } } };
    return {};
  });
  const s = new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b" });
  const answers = [
    await s.prepare({ repo: "acme/web" }),
    await s.shown({ repo: "acme/web", state: "working" }),
    await s.shown({ repo: "acme/web", state: "done" }),
  ];
  assert.deepEqual(journal.map(({ method, path, body }) => `${method} ${path} ${body?.name ?? body?.variables?.label ?? ""}`.trimEnd()), [
    "GET repos/acme/web/labels?per_page=100",
    "POST repos/acme/web/labels agent:waiting",
    "POST repos/acme/web/labels agent:paused",
    "POST repos/acme/web/labels agent:review",
    "POST repos/acme/web/labels agent:blocked",
    "POST graphql agent:working",
  ]);
  assert.deepEqual(answers, [{ ok: true }, { threads: ["acme/web#42"] }, { threads: [] }], "a state with no label shows nowhere");
});

/** GitHub's answer to issueOrPullRequest by number (fixtures/github-graphql-threads.json). */
const LIVE = JSON.parse(readFileSync(new URL("./fixtures/github-graphql-threads.json", import.meta.url), "utf8")) as {
  code: number;
  stderr: string;
  answer: { data: { repository: Record<string, { __typename: string; state: string } | null> }; errors: Array<{ type: string; path: string[]; message: string }> };
};

/**
 * GitHub answering GraphQL as it does (LIVE's shape, a 200 whatever its errors): each alias `tN` its number's state in
 * `states` (by repository), null and a NOT_FOUND error for one it does not hold.
 */
function graphqlApi(states: Record<string, Record<number, string>>): { gh: GitHub; journal: ApiCall[] } {
  return scripted(({ body }) => {
    const held = states[`${body.variables.owner}/${body.variables.name}`] ?? {};
    const repository: Record<string, unknown> = {};
    const errors: unknown[] = [];
    for (const [, n] of String(body.query).matchAll(/t([0-9]+): issueOrPullRequest\(number: \1\)/g)) {
      const state = held[Number(n)];
      repository[`t${n}`] = state ? { state } : null;
      if (!state) errors.push({ type: "NOT_FOUND", path: ["repository", `t${n}`], message: `Could not resolve to an issue or pull request with the number of ${n}.` });
    }
    return { data: { repository }, ...(errors.length > 0 ? { errors } : {}) };
  });
}

const graphqlSource = (gh: GitHub) => new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b" });
/** A client whose every call GitHub answers with `answer`, a 200. */
const answering = (answer: unknown): GitHub => scripted(() => answer).gh;

test("trigger@1's open: one GraphQL call for a repository's threads, closed iff CLOSED (a merged pull request, a number GitHub does not resolve: not)", async () => {
  const { gh, journal } = graphqlApi({ "acme/web": { 42: "CLOSED", 43: "MERGED", 44: "OPEN" } });
  const s = graphqlSource(gh);
  assert.deepEqual(await s.open({ threads: ["acme/web#42", "acme/web#43", "acme/web#44", "acme/web#45"] }), { closed: ["acme/web#42"] });
  assert.equal(journal.length, 1, "one call for the four");
  assert.deepEqual(journal[0], {
    method: "POST",
    path: "graphql",
    body: {
      query: "query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { " +
        ["42", "43", "44", "45"].map((n) => `t${n}: issueOrPullRequest(number: ${n}) { ... on Issue { state } ... on PullRequest { state } }`).join(" ") + " } }",
      variables: { owner: "acme", name: "web" },
    },
  }, "the query on one line, the repository as variables");
  assert.deepEqual(await s.open({ threads: [] }), { closed: [] });
  assert.equal(journal.length, 1, "none asked: no call");
});

test("trigger@1's open: 120 threads are 2 calls (100 a call), two repositories one call each", async () => {
  const many = Array.from({ length: 120 }, (_, i) => i + 1);
  const { gh, journal } = graphqlApi({ "acme/web": Object.fromEntries(many.map((n) => [n, n % 2 === 0 ? "CLOSED" : "OPEN"])), "acme/api": { 7: "CLOSED" } });
  const s = graphqlSource(gh);
  const { closed } = await s.open({ threads: [...many.map((n) => `acme/web#${n}`), "acme/api#7", "acme/api#8"] });
  assert.deepEqual(journal.map(({ body }) => [body.variables.name, (String(body.query).match(/issueOrPullRequest/g) ?? []).length]), [
    ["web", 100],
    ["web", 20],
    ["api", 2],
  ]);
  assert.deepEqual(closed, [...many.filter((n) => n % 2 === 0).map((n) => `acme/web#${n}`), "acme/api#7"]);
});

test("trigger@1's open reads GitHub's real answer: merged pull requests and unresolved numbers are not closed; any other error fails", async () => {
  const gh = answering(LIVE.answer);
  assert.deepEqual(await gh.threadStates("acme/widgets", [1, 2, 19, 22, 999999]), new Map([[1, "MERGED"], [2, "MERGED"], [19, null], [22, "MERGED"], [999999, null]]));
  // the same answer with one CLOSED issue: closed
  const closedOne = structuredClone(LIVE.answer);
  closedOne.data.repository.t2 = { __typename: "Issue", state: "CLOSED" };
  const s = graphqlSource(answering(closedOne));
  assert.deepEqual(await s.open({ threads: [1, 2, 19, 22, 999999].map((n) => `acme/widgets#${n}`) }), { closed: ["acme/widgets#2"] });

  const failing = async (answer: unknown): Promise<HostError> => {
    const one = graphqlSource(answering(answer));
    try {
      await one.open({ threads: ["acme/web#1"] });
    } catch (error) {
      assert.ok(error instanceof HostError, String(error));
      return error;
    }
    throw new Error("no failure");
  };
  const rate = await failing({ errors: [{ type: "RATE_LIMITED", message: "API rate limit exceeded" }] });
  assert.equal(rate.kind, "rate");
  // every error NOT_FOUND or FORBIDDEN is refused (still the call's failure, not a thread not closed)
  const gone = await failing({ data: { repository: null }, errors: [{ type: "NOT_FOUND", path: ["repository"], message: "Could not resolve to a Repository" }] });
  assert.equal(gone.kind, "refused", "a repository GitHub does not resolve is the call's failure, not a thread not closed");
  const other = await failing({ data: { repository: { t1: null } }, errors: [{ type: "FORBIDDEN", path: ["repository", "t1"], message: "no" }] });
  assert.match(other.message, /GitHub POST \/graphql failed: no/);
  assert.equal(other.kind, "refused");
  const mixed = await failing({ data: { repository: { t1: null } }, errors: [{ type: "FORBIDDEN", message: "no" }, { type: "INTERNAL", message: "oops" }] });
  assert.equal(mixed.kind, "transient", "an error of another type: asked again");
  await assert.rejects(graphqlSource(answering({})).open({ threads: ["acme/web#1"] }), /unexpected answer for acme\/web/);
  await assert.rejects(graphqlSource(gh).open({ threads: ["acme/web#1", "not-a-thread"] }), (e) => e instanceof HostError && e.kind === "refused");
});

test("trigger@1's reopen: an issue's state set open (Issues write); a pull request is refused, never patched", async () => {
  const { gh, journal } = scripted((call) => (call.method === "GET" && call.path === "repos/acme/web/issues/43" ? { number: 43, pull_request: { url: "u" } } : { number: 42 }));
  const s = graphqlSource(gh);
  assert.deepEqual(await s.reopen({ thread: "acme/web#42" }), { ok: true });
  assert.deepEqual(journal.map((c) => [c.method, c.path, c.body]), [["GET", "repos/acme/web/issues/42", null], ["PATCH", "repos/acme/web/issues/42", { state: "open" }]]);
  journal.length = 0;
  await assert.rejects(s.reopen({ thread: "acme/web#43" }), (e) => e instanceof HostError && e.kind === "refused" && /pull request/.test(e.message));
  assert.deepEqual(journal.map((c) => c.method), ["GET"], "a pull request is never patched");
  await assert.rejects(s.reopen({ thread: "not-a-thread" }), (e) => e instanceof HostError && e.kind === "refused");
  // GitHub's refusal (the App without Issues write): the call's failure, as a HostError
  const denied = scripted((call) => (call.method === "PATCH" ? new Response(JSON.stringify({ message: "Resource not accessible by integration" }), { status: 403 }) : { number: 42 }));
  await assert.rejects(graphqlSource(denied.gh).reopen({ thread: "acme/web#42" }), (e) => e instanceof HostError);
});

test("trigger@1's prepare is cached per repository for a day; a failed label write of status drops it", async () => {
  const { gh, calls } = client([], {});
  let now = NOW.getTime();
  const s = new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b", now: () => new Date(now) });
  const lists = () => calls.filter(([name]) => name === "listLabels").map(([, slug]) => slug);
  await s.prepare({ repo: "acme/web" });
  assert.equal(calls.filter(([name]) => name === "createLabel").length, 4, "the four missing labels made (of the five)");
  calls.length = 0;
  now += PREPARED_FOR - 1;
  assert.deepEqual(await s.prepare({ repo: "acme/web" }), { ok: true });
  assert.deepEqual(await s.prepare({ repo: "Acme/Web" }), { ok: true }, "a repository's name in any case");
  assert.deepEqual(calls, [], "within the day: no call");
  await s.prepare({ repo: "acme/api" });
  assert.deepEqual(lists(), ["acme/api"], "another repository is its own");
  calls.length = 0;
  now += 1;
  await s.prepare({ repo: "acme/web" });
  assert.deepEqual(lists(), ["acme/web"], "a day on: one label list");
  calls.length = 0;
  await s.status({ thread: "acme/web#42", state: "working" });
  await s.prepare({ repo: "acme/web" });
  assert.deepEqual(lists(), [], "a status written: still cached");
  const failing = client([], { addLabel: new Error("gh: HTTP 422 label not found") });
  const t = new GitHubSource({ gh: failing.gh, repos: () => [], prefix: () => "/abox", botLogin: "b", now: () => new Date(now) });
  await t.prepare({ repo: "acme/web" });
  await t.prepare({ repo: "acme/api" });
  await assert.rejects(t.status({ thread: "acme/web#42", state: "working" }));
  failing.calls.length = 0;
  await t.prepare({ repo: "acme/web" });
  await t.prepare({ repo: "acme/api" });
  assert.deepEqual(failing.calls.filter(([name]) => name === "listLabels").map(([, slug]) => slug), ["acme/web"],
    "after a failed label write: one label list on that repository only");
  failing.calls.length = 0;
  failing.gh.listLabels = () => Promise.resolve(new Set());
  failing.gh.createLabel = () => Promise.reject(new Error("gh: HTTP 403"));
  now += PREPARED_FOR;
  await assert.rejects(t.prepare({ repo: "acme/web" }));
  failing.gh.createLabel = () => Promise.resolve();
  let listed = 0;
  failing.gh.listLabels = () => (listed++, Promise.resolve(new Set()));
  await t.prepare({ repo: "acme/web" });
  assert.equal(listed, 1, "a failed prepare is not cached");
});

test("GitHubSource: items take the repositories and the prefix the core names; each item's ref is its comment's id", async () => {
  const issue = comment(21, 42, "/bot fix it");
  const onPull = comment(22, 43, "/bot again");
  const inline = {
    ...comment(23, 0, "/bot this line"), issue_url: undefined, pull_request_url: "https://api.github.com/repos/acme/api/pulls/43",
    path: "src/x.ts", line: 7,
  } as unknown as StreamPage["items"][number];
  const { gh, calls } = client([issue, onPull]);
  gh.listPullCommentsSince = async (slug, from) => {
    calls.push(["listPullCommentsSince", slug, from]);
    return { items: slug === "acme/api" ? [inline] : [], truncated: false };
  };
  const s = new GitHubSource({ gh, repos: () => ["acme/other"], prefix: () => "/abox", botLogin: "abox-bot", now: () => NOW });
  const first = await s.items({ repos: ["acme/web", "acme/api"], prefix: "/bot" });
  const page = await s.items({ after: first.cursor, repos: ["acme/web", "acme/api"], prefix: "/bot" });
  assert.deepEqual(calls.map((c) => `${String(c[0])} ${String(c[1])}`), [
    "listIssueCommentsSince acme/web", "listPullCommentsSince acme/web", "listIssueCommentsSince acme/api", "listPullCommentsSince acme/api",
  ], "the repositories named, in their order; the closure's are not read");
  // the core names a signal's message from its ref (a string) and place (daemon/items.ts incomingOf)
  const items = page.items.map((item) => [item.id, item.ref, item.location ? "inline" : "issue"]);
  assert.deepEqual(items, [
    ["acme/web#issue:21", "21", "issue"],
    ["acme/api#issue:21", "21", "issue"],
    ["acme/web#issue:22", "22", "issue"],
    ["acme/api#issue:22", "22", "issue"],
    ["acme/api#inline:23", "23", "inline"],
  ], "an issue's comment, a pull request's conversation comment (#43), a review comment: the prefix named");
  assert.deepEqual(page.items.at(-1)?.location, { path: "src/x.ts", line: 7 });
});

test("health answers what the adapters know, no GitHub call: the source's login, marks and words, the host's auth, login, author, refusals, words and domains", async () => {
  const { gh, calls } = client([]);
  assert.deepEqual(await source(gh).health(), {
    status: "ok", login: "abox-bot",
    marks: { working: "agent:working", waiting: "agent:waiting", paused: "agent:paused", review: "agent:review", blocked: "agent:blocked" },
    words: { thread: "issue", threads: "issues" },
  });
  const words = { change: "pull request", changes: "pull requests", short: "PR" };
  const pat = new GitHubHost({ gh, tokens: { token: async () => "t" }, identity: { login: "alice", author: null } });
  assert.deepEqual(await pat.health(), { status: "ok", auth: "token", login: "alice", author: DEFAULT_COMMIT_AUTHOR, unavailable: {}, words });
  const app = new AppTokens({
    app: fakeApp((ask) => appFailure(ask.repo === "acme/api" ? "not-installed" : "unavailable")),
  });
  await assert.rejects(app.token("acme/api", "git"));
  const bot = { name: "abox-app[bot]", email: "41+abox-app[bot]@users.noreply.github.com" };
  const host = new GitHubHost({ gh, tokens: app, identity: { login: "abox-app[bot]", author: bot } });
  assert.deepEqual(await host.health(), { status: "ok", auth: "app", login: "abox-app[bot]", author: bot, unavailable: { "acme/api": "not-installed" }, words });
  assert.deepEqual(calls, [], "no GitHub call");
});

test("an auth HostError carries the admin's hint, the rotate command of the credential's mode; GitHub's silence its own", async () => {
  assert.deepEqual([TOKEN_REJECTED_HINT, APP_KEY_REJECTED_HINT, APP_UNAVAILABLE_HINT], [
    "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.",
    "GitHub rejected the box's App key. The App or this key may have been deleted. Run sudo abox github app to give a new key.",
    "GitHub App tokens are unavailable because GitHub does not answer. Run sudo abox doctor to see why.",
  ], "the core shows the hint as it is");
  // a personal access token GitHub rejects: its 401
  const rejected = scripted(() => new Response('{"message":"Bad credentials"}', { status: 401 }), "ghp_x").gh;
  const s = new GitHubSource({ gh: rejected, repos: () => [], prefix: () => "/abox", botLogin: "b" });
  await assert.rejects(s.open({ threads: ["acme/web#42"] }), (e) => e instanceof HostError && e.kind === "auth" && e.hint === TOKEN_REJECTED_HINT);
  // the App's key GitHub rejects, and GitHub not answering the App
  const { gh } = client([]);
  const answers: Record<string, ReturnType<typeof appFailure>> = { "acme/web": appFailure("key-rejected", "401"), "acme/api": appFailure("unavailable") };
  const app = new AppTokens({ app: fakeApp((ask) => answers[ask.repo ?? ""] ?? mintedToken("", "")) });
  const host = new GitHubHost({ gh, tokens: app });
  await assert.rejects(host.credential({ slug: "acme/web", use: "push" }), (e) => e instanceof HostError && e.kind === "auth" && e.hint === APP_KEY_REJECTED_HINT);
  await assert.rejects(host.credential({ slug: "acme/api", use: "fetch" }), (e) => e instanceof HostError && e.kind === "transient" && e.hint === APP_UNAVAILABLE_HINT);
  // a failure of another kind has none
  const other = client([], { pullState: new Error("gh pr view failed: HTTP 502") });
  await assert.rejects(new GitHubHost({ gh: other.gh, tokens: app }).change({ id: "acme/web#1" }), (e) => e instanceof HostError && e.hint === undefined);
});

test("GitHubHost's credential answers the App token's expiry, the same on a renewal a PAT cannot make; a PAT's never expires", async () => {
  const { gh } = client([]);
  const now = Date.parse("2026-11-22T10:00:00Z");
  let minted = 0;
  const app = new AppTokens({
    now: () => now,
    app: fakeApp(() => {
      minted += 1;
      return mintedToken(`ghs_${String(minted).padStart(36, "0")}`, now + minted * 3_600_000, 7, null);
    }),
  });
  const host = new GitHubHost({ gh, tokens: app });
  const first = await host.credential({ slug: "acme/web", use: "push" });
  assert.deepEqual([first.username, first.expires_at], ["x-access-token", "2026-11-22T11:00:00.000Z"]);
  assert.deepEqual(await host.credential({ slug: "acme/web", use: "push" }), first, "the cached token, its expiry");
  const renewed = await host.credential({ slug: "acme/web", use: "push", renew: true });
  assert.deepEqual([renewed.password === first.password, renewed.expires_at], [false, "2026-11-22T12:00:00.000Z"]);
  const token = new GitHubHost({ gh, tokens: new PatTokens("ghp_same") });
  assert.equal((await token.credential({ slug: "acme/web", use: "fetch" })).expires_at, null);
  assert.equal((await token.credential({ slug: "acme/web", use: "fetch", renew: true })).expires_at, null);
});

test("GitHubHost's credential is refused for a use that is neither fetch nor push, and no token is asked", async () => {
  let asked = 0;
  const host = new GitHubHost({ gh: client([]).gh, tokens: { token: async () => (asked += 1, "ghp_same") } });
  for (const body of [{ slug: "acme/web", use: "x" }, { slug: "acme/web" }]) {
    await assert.rejects(host.credential(body as Parameters<typeof host.credential>[0]), (e) => e instanceof HostError && e.kind === "refused");
  }
  assert.equal(asked, 0);
});

/**
 * Each transition the core makes, its status body, and the `gh` argv GitHub's source writes for it: agentd's label
 * writes at that step, in their order (the real client, its process call stubbed).
 */
const TRANSITIONS: Array<[string, { state: TaskState; from?: TaskState; undo?: boolean }, string[]]> = [
  ["a claim starts (idle, done, cancelled: nothing taken away)", { state: "working" }, ["+agent:working"]],
  ["a claim from a state with no label", { state: "working", from: "idle" }, ["+agent:working"]],
  ["a re-triage starts", { state: "working", from: "waiting" }, ["+agent:working", "-agent:waiting"]],
  ["a retry starts (its block stays) or a correction is admitted (its review stays)", { state: "working" }, ["+agent:working"]],
  ["a retry's run is admitted", { state: "working", from: "blocked" }, ["-agent:blocked"]],
  ["a claim's start taken back", { state: "idle", from: "working", undo: true }, ["-agent:working"]],
  ["a re-triage's start taken back", { state: "waiting", from: "working", undo: true }, ["-agent:working", "+agent:waiting"]],
  ["a retry's start taken back", { state: "blocked", from: "working", undo: true }, ["-agent:working"]],
  ["a correction's start taken back (recovery)", { state: "review", from: "working", undo: true }, ["-agent:working"]],
  ["triage asks questions, or a re-triage could not start", { state: "waiting", from: "working" }, ["+agent:waiting", "-agent:working"]],
  ["triage answers", { state: "done", from: "working" }, ["-agent:working", "-agent:review"]],
  ["a delivery or a correction's delivery", { state: "review", from: "working" }, ["+agent:review", "-agent:working"]],
  ["a run blocks", { state: "blocked", from: "working" }, ["+agent:blocked", "-agent:working"]],
  ["the issue closes under a run, or a closed thread is pruned", { state: "done", from: "working" }, ["-agent:working", "-agent:review"]],
  ["a recovered thread whose run is gone", { state: "blocked", from: "working" }, ["+agent:blocked", "-agent:working"]],
  ["a start waits for a slot (queued shows working)", { state: "queued", from: "idle" }, ["+agent:working"]],
  ["a queued task starts", { state: "working", from: "queued" }, ["+agent:working"]],
  ["a queued task stopped", { state: "cancelled", from: "queued" }, ["-agent:working", "-agent:review"]],
  ["a correction stopped", { state: "cancelled", from: "working" }, ["-agent:working", "-agent:review"]],
  ["a paused correction stopped", { state: "cancelled", from: "paused" }, ["-agent:paused", "-agent:review"]],
  ["a task paused", { state: "paused", from: "working" }, ["+agent:paused", "-agent:working"]],
  ["the change merged", { state: "done", from: "review" }, ["-agent:working", "-agent:review"]],
  ["the change closed", { state: "blocked", from: "review" }, ["-agent:working", "-agent:review", "+agent:blocked"]],
  ["the change closed while the task waits: its mark goes, and a correction's review", { state: "blocked", from: "waiting" }, ["+agent:blocked", "-agent:waiting", "-agent:review"]],
  ["the change closed while the task is paused", { state: "blocked", from: "paused" }, ["+agent:blocked", "-agent:paused", "-agent:review"]],
  ["the change merged while the task waits", { state: "done", from: "waiting" }, ["-agent:waiting", "-agent:review"]],
  ["a review with no change left", { state: "idle", from: "review" }, ["-agent:review"]],
  ["the questions released (stop)", { state: "idle", from: "waiting" }, ["-agent:waiting"]],
  ["a state with no label to another", { state: "done", from: "idle" }, []],
];

test("GitHubSource.status: each transition's label calls, in order, as API calls", async () => {
  for (const [what, body, want] of TRANSITIONS) {
    const { gh, journal } = scripted();
    const s = new GitHubSource({ gh, repos: () => [], prefix: () => "/abox", botLogin: "b" });
    await s.status({ thread: "acme/web#42", ...body });
    const expected = want.map((call) => call.startsWith("+")
      ? { method: "POST", path: "repos/acme/web/issues/42/labels", body: { labels: [call.slice(1)] } }
      : { method: "DELETE", path: `repos/acme/web/issues/42/labels/${encodeURIComponent(call.slice(1))}`, body: null });
    assert.deepEqual(journal, expected, what);
  }
});

test("GitHubSource.status: a failed label write does not stop the next; the one that backs off is thrown after", async () => {
  const rate = new GitHubApiError("GitHub DELETE /repos/acme/web/issues/42/labels failed: API rate limit exceeded (HTTP 429)",
    { status: 429, text: JSON.stringify({ message: "API rate limit exceeded" }), headers: new Headers() });
  const { gh, calls } = client([], { addLabel: new Error("HTTP 502: bad gateway"), removeLabel: rate });
  const s = source(gh);
  await assert.rejects(s.status({ thread: "acme/web#42", state: "blocked", from: "working" }), (e) => e instanceof HostError && e.kind === "rate");
  assert.deepEqual(calls.map((c) => c[0]), ["addLabel", "removeLabel"], "both tried, in order");
});

test("GitHubHost: changes, a draft, a change, its diff, feedback and comments over the pull request calls", async () => {
  const { gh, calls } = client([]);
  const h = new GitHubHost({ gh, tokens: { token: async () => "t0ken-value" } });
  assert.deepEqual((await h.changes({ slug: "acme/web", head: "agent/issue-42-fix" })).changes, [
    { id: "acme/web#43", url: "https://github.com/acme/web/pull/43", state: "open", head: "agent/issue-42-fix", ready: false, merged_at: null, cross_repository: false, number: 43, thread: "acme/web#42" },
  ]);
  assert.deepEqual((await h.changes({ slug: "acme/web", state: "all", branch: "feature/" })).changes.map((c) => [c.id, c.state]), [["acme/web#44", "merged"]]);
  assert.deepEqual(await h.draft({ slug: "acme/web", head: "agent/issue-42-fix", base: "main", title: "t", body: "b" }),
    { id: "acme/web#45", url: "https://github.com/acme/web/pull/45", state: "open", head: "agent/issue-42-fix", ready: false, number: 45, thread: "acme/web#42" });
  assert.equal((await h.change({ id: "acme/web#43" })).state, "closed");
  assert.deepEqual(await h.diff({ id: "acme/web#43" }), { diff: "diff --git a/x b/x\n" });
  assert.deepEqual(await h.feedback({ id: "acme/web#43", before: "acme/web#inline:7" }), { found: true, comments: [{ author: "bob", at: since, body: "why?" }] });
  assert.deepEqual(await h.feedback({ id: "acme/web#43", before: "acme/web#inline:8" }), { found: false, comments: [] });
  assert.deepEqual(await h.remote({ slug: "acme/web" }), { url: "https://github.com/acme/web.git" });
  assert.deepEqual(await h.credential({ slug: "acme/web", use: "push" }), { username: "x-access-token", password: "t0ken-value", expires_at: null });
  assert.deepEqual(calls.map(([name]) => name), ["openPullForBranch", "listPulls", "createDraftPr", "pullState", "pullDiff", "reviewThreadBefore", "reviewThreadBefore"]);
});

/** GitHub's answer to the REST pull request list, the fields that are read (fixtures/github-rest-pulls.json). */
const LIVE_PULLS = JSON.parse(readFileSync(new URL("./fixtures/github-rest-pulls.json", import.meta.url), "utf8")) as Array<Record<string, any>>;

/**
 * GitHub answering `GET /repos/O/R/pulls?…` as it does (LIVE_PULLS' shape): `count` pull requests of acme/web, #N updated
 * `stamp(N)`, the most recently updated first, `per_page` a page; #3 a fork's.
 */
function pullsApi(count: number, stamp: (n: number) => string): { gh: GitHub; journal: ApiCall[] } {
  const all = Array.from({ length: count }, (_, i) => i + 1).map((n) => ({
    number: n, html_url: `https://github.com/acme/web/pull/${n}`, state: n % 5 === 0 ? "closed" : "open", draft: n % 2 === 0,
    merged_at: n % 10 === 0 ? stamp(n) : null, updated_at: stamp(n),
    head: { ref: `agent/issue-${n}-x`, repo: n === 3 ? { full_name: "mallory/web" } : { full_name: "acme/web" } },
    base: { ref: "main", repo: { full_name: "acme/web" } },
  })).sort((x, y) => Date.parse(y.updated_at) - Date.parse(x.updated_at) || y.number - x.number);
  return scripted(({ path }) => {
    const params = new URLSearchParams(path.split("?")[1]);
    const per = Number(params.get("per_page")), page = Number(params.get("page"));
    return all.slice((page - 1) * per, page * per);
  });
}

test("repo-host@1's changes over the REST list: 250 pull requests are 3 pages; since stops at the first page that ends older; a fork's marked", async () => {
  const minute = (n: number): string => new Date(Date.parse("2026-11-24T00:00:00Z") + n * 60_000).toISOString().replace(".000", "");
  const { gh, journal: argv } = pullsApi(250, minute);
  const every = await gh.listPulls("acme/web", "all");
  assert.equal(every.length, 250);
  assert.deepEqual(argv.map((a) => a.path), [1, 2, 3].map((page) => `repos/acme/web/pulls?state=all&sort=updated&direction=desc&per_page=100&page=${page}`));
  assert.deepEqual(every.find((p) => p.number === 10), {
    number: 10, url: "https://github.com/acme/web/pull/10", headRefName: "agent/issue-10-x", isDraft: true, state: "MERGED",
    mergedAt: minute(10), baseRefName: "main", isCrossRepository: false, updatedAt: minute(10),
  });
  assert.equal(every.find((p) => p.number === 5)?.state, "CLOSED");
  assert.equal(every.find((p) => p.number === 3)?.isCrossRepository, true, "a fork's");

  argv.length = 0;
  const recent = await gh.listPulls("acme/web", "all", minute(160));
  assert.equal(argv.length, 1, "page 1 ends at #151, older than since: the pages stop");
  assert.deepEqual(recent.map((p) => p.number), Array.from({ length: 91 }, (_, i) => 250 - i), "those at or after since only");
  argv.length = 0;
  assert.equal((await gh.listPulls("acme/web", "open", minute(150))).length, 101, "#150 updated at since is kept");
  assert.equal(argv.length, 2, "page 1's last (#151) is not older: page 2 too");
  assert.match(argv[0]?.path ?? "", /state=open&/);

  // two updated in the same second across a page edge: neither lost; one moved up between two pages comes once
  const same = pullsApi(101, (n) => (n <= 2 ? "2026-11-24T00:00:00Z" : minute(n)));
  const host = new GitHubHost({ gh: same.gh, tokens: { token: async () => "t" } });
  const both = (await host.changes({ slug: "acme/web", state: "all", since: "2026-11-24T00:00:00Z" })).changes;
  assert.deepEqual(both.slice(-2).map((c) => [c.id, c.updated_at]), [["acme/web#2", "2026-11-24T00:00:00Z"], ["acme/web#1", "2026-11-24T00:00:00Z"]]);
  assert.equal(same.journal.length, 2);
  const twice = scripted(({ path }) => (path.endsWith("page=1") ? Array.from({ length: 100 }, () => LIVE_PULLS[0]) : [LIVE_PULLS[0]])).gh;
  assert.equal((await twice.listPulls("acme/widgets", "all")).length, 1);
  await assert.rejects(host.changes({ slug: "acme/web", state: "all", since: "yesterday" }), (e) => e instanceof HostError && e.kind === "refused");
});

test("repo-host@1's changes read GitHub's REST answer: merged pull requests, their heads, bases and update times", async () => {
  const host = new GitHubHost({ gh: answering(LIVE_PULLS), tokens: { token: async () => "t" } });
  const { changes } = await host.changes({ slug: "acme/widgets", state: "all" });
  assert.deepEqual(changes.map((c) => [c.id, c.state, c.head, c.base, c.cross_repository, c.ready, c.updated_at]), [
    ["acme/widgets#22", "merged", "feature/change-12", "main", false, true, "2026-01-05T17:30:00Z"],
    ["acme/widgets#21", "merged", "feature/change-11", "main", false, true, "2026-01-05T08:15:00Z"],
    ["acme/widgets#20", "merged", "feature/change-10", "main", false, true, "2026-01-05T06:08:00Z"],
    ["acme/widgets#18", "merged", "feature/change-8", "main", false, true, "2026-01-04T07:45:00Z"],
    ["acme/widgets#17", "merged", "feature/change-7", "main", false, true, "2026-01-04T04:10:00Z"],
  ]);
  assert.deepEqual(changes[0], {
    id: "acme/widgets#22", url: "https://github.com/acme/widgets/pull/22", state: "merged", head: "feature/change-12", ready: true, base: "main",
    merged_at: "2026-01-05T17:30:00Z", cross_repository: false, number: 22, updated_at: "2026-01-05T17:30:00Z",
  });
  const since = (await host.changes({ slug: "acme/widgets", state: "all", since: "2026-01-05T06:08:00Z" })).changes;
  assert.deepEqual(since.map((c) => c.number), [22, 21, 20], "those updated at or after since");
});

test("GitHubHost's credential: the App's read use for a fetch, its git use for a push; renew drops the App's token, a PAT's stays", async () => {
  const { gh } = client([]);
  const asked: string[] = [];
  const renewed: string[] = [];
  let minted = 0;
  const app = {
    async token(repo: string | null, use: "api" | "git" | "read"): Promise<string> {
      asked.push(`${repo} ${use}`);
      minted += 1;
      return `ghs_${minted}`;
    },
    renew(repo: string | null, use: "api" | "git" | "read", token: string): boolean {
      renewed.push(`${repo} ${use} ${token}`);
      return true;
    },
  };
  const h = new GitHubHost({ gh, tokens: app });
  assert.equal((await h.credential({ slug: "acme/web", use: "fetch" })).password, "ghs_1");
  assert.equal((await h.credential({ slug: "acme/web", use: "push" })).password, "ghs_2");
  assert.deepEqual(await h.credential({ slug: "acme/web", use: "push", renew: true }), { username: "x-access-token", password: "ghs_3", expires_at: null });
  assert.deepEqual(asked, ["acme/web read", "acme/web git", "acme/web git"], "a fetch is the App's read use, a push its git use");
  assert.deepEqual(renewed, ["acme/web git ghs_2"], "the token given last is the one dropped");
  // a personal access token cannot be renewed: the same one, and no second ask of the source
  let pats = 0;
  const pat = new GitHubHost({ gh, tokens: { token: async () => ((pats += 1), "ghp_same") } });
  await pat.credential({ slug: "acme/web", use: "push" });
  assert.equal((await pat.credential({ slug: "acme/web", use: "push", renew: true })).password, "ghp_same");
  assert.equal(pats, 1);
});

// a refused stream (a token's 403 or 404) was skipped without a line and listed nowhere
test("a refused comment stream is logged once a repository and message, listed in the host's health, cleared when read again", async () => {
  const refused = new GitHubApiError("GitHub GET /repos/acme/web/issues/comments failed: Not Found (HTTP 404)",
    { status: 404, text: JSON.stringify({ message: "Not Found" }), headers: new Headers() });
  const fail: Record<string, Error> = { listIssueCommentsSince: refused };
  const { gh } = client([], fail);
  const lines: Array<Record<string, unknown>> = [];
  const s = new GitHubSource({ gh, repos: () => ["acme/web"], prefix: () => "/abox", botLogin: "abox-bot", now: () => NOW, log: (line) => lines.push(line) });
  const after = (await s.items({})).cursor;
  assert.deepEqual((await s.items({ after })).items, []);
  await s.items({ after });
  const warned = lines.filter((line) => line.level === "warn");
  assert.equal(warned.length, 1, JSON.stringify(lines));
  assert.deepEqual([warned[0]?.repo, warned[0]?.error], ["acme/web", refused.message]);
  assert.deepEqual(s.unavailable(), { "acme/web": "refused" });
  const host = new GitHubHost({ gh, tokens: { token: async () => "x" }, identity: { login: "abox-bot", author: null }, unavailable: () => s.unavailable() });
  assert.deepEqual((await host.health()).unavailable, { "acme/web": "refused" });
  delete fail.listIssueCommentsSince;
  await s.items({ after });
  assert.deepEqual(s.unavailable(), {});
  assert.deepEqual((await host.health()).unavailable, {});
});

// every operation that takes a slug refuses a bad one before any GitHub call
test("remote, credential, changes and draft refuse a slug that is not a GitHub repository, before any call", async () => {
  const { gh, calls } = client([]);
  let asked = 0;
  const host = new GitHubHost({ gh, tokens: { token: async () => { asked += 1; return "x"; } }, identity: { login: "abox-bot", author: null } });
  for (const slug of ["acme/web/../../user", "../x", "acme", ""]) {
    const refusedKind = (e: unknown) => e instanceof HostError && e.kind === "refused";
    await assert.rejects(host.remote({ slug }), refusedKind, `remote ${slug}`);
    await assert.rejects(host.credential({ slug, use: "push" }), refusedKind, `credential ${slug}`);
    await assert.rejects(host.changes({ slug }), refusedKind, `changes ${slug}`);
    await assert.rejects(host.draft({ slug, head: "agent/issue-1-x", base: "main", title: "t", body: "b" }), refusedKind, `draft ${slug}`);
  }
  assert.deepEqual([calls.length, asked], [0, 0]);
  assert.deepEqual(await host.remote({ slug: "acme/web" }), { url: "https://github.com/acme/web.git" });
});

test("the adapters' failures are HostErrors: a rejected token auth, a rate limit rate, an App's repository refused", async () => {
  const cases: Array<[Error, string]> = [
    [new GitHubAuthError("gh api failed: HTTP 401"), "auth"],
    [new GitHubApiError("GitHub GET /repos/acme/web/pulls/1 failed: API rate limit exceeded (HTTP 403)",
      { status: 403, text: JSON.stringify({ message: "API rate limit exceeded" }), headers: new Headers() }), "rate"],
    [new GitHubAppRepoError("not-installed", "acme/web", "not installed"), "refused"],
    // a repository named with 429 is not a rate limit
    [new GitHubAppRepoError("not-installed", "acme/http-429", "the GitHub App is not installed on acme/http-429"), "refused"],
    [new Error("gh pr view failed: something else"), "transient"],
  ];
  for (const [error, kind] of cases) {
    const { gh } = client([], { pullState: error, listIssueCommentsSince: error });
    await assert.rejects(new GitHubHost({ gh, tokens: { token: async () => "x" } }).change({ id: "acme/web#1" }),
      (e) => e instanceof HostError && e.kind === kind && e.message === error.message, kind);
    const s = source(gh);
    const after = (await s.items({})).cursor;
    // a poll that fails: the core backs off for auth and rate; another kind is the repository's alone (logged, skipped)
    if (kind === "auth" || kind === "rate") await assert.rejects(s.items({ after }), (e) => e instanceof HostError && e.kind === kind, `${kind}: items`);
    else assert.deepEqual((await s.items({ after })).items, [], `${kind}: items`);
  }
});
