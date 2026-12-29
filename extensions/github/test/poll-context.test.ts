// GitHub's source as the core reads it: the three comment streams
// polled from the cursor, the labels it shows, and each thread's routing context (an agent's pull request routes through
// its issue; another's, or a fork's, is foreign). The core's mapping of a context and its routing are
// runner/test/discovery.test.ts. Then the branch's reading: a
// project member's prefixed agent branch names its issue's repository; the core writes it (runner/src/run/branch.ts).
import { test } from "node:test";
import assert from "node:assert/strict";

import { agentBranchOf, issueRepoOf, pollMentions, resolveContext, type DiscoveryApi } from "../src/events/discovery.ts";
import { GitHubHost } from "../src/host/host.ts";
import { GitHubSource, shownOf, type SourceClient } from "../src/events/source.ts";
import type { StreamPage, ThreadState } from "../src/api/types.ts";
import type { ApiStreamComment } from "../src/events/mention.ts";

const CURSOR = { since: "2026-11-01T10:00:00.000Z" };

function issueItem(id: number, body: string, updated: string, overrides: Partial<ApiStreamComment> = {}): ApiStreamComment {
  return {
    id,
    node_id: `IC_${id}`,
    body,
    user: { login: "alice" },
    created_at: updated,
    updated_at: updated,
    issue_url: "https://api.github.com/repos/o/r/issues/4",
    ...overrides,
  };
}

function inlineItem(id: number, body: string, updated: string): ApiStreamComment {
  return {
    id,
    node_id: `PRRC_${id}`,
    body,
    user: { login: "bob" },
    created_at: updated,
    updated_at: updated,
    pull_request_url: "https://api.github.com/repos/o/r/pulls/101",
  };
}

function api(options: {
  issues?: StreamPage;
  pulls?: StreamPage;
  bodies?: StreamPage;
  edited?: Record<number, string>;
  threads?: Record<number, ThreadState>;
}): DiscoveryApi & { sinceSeen: string[] } {
  const sinceSeen: string[] = [];
  return {
    sinceSeen,
    async listIssueCommentsSince(_slug, since) {
      sinceSeen.push(`issues:${since}`);
      return options.issues ?? { items: [], truncated: false };
    },
    async listPullCommentsSince(_slug, since) {
      sinceSeen.push(`pulls:${since}`);
      return options.pulls ?? { items: [], truncated: false };
    },
    async listIssuesSince(_slug, since) {
      sinceSeen.push(`bodies:${since}`);
      return options.bodies ?? { items: [], truncated: false };
    },
    async lastEditor() {
      return { edited: false } as const;
    },
    async issueBodyEditedAt(_slug, number) {
      return options.edited?.[number] ?? null;
    },
    async listPullReviews() {
      return { items: [], truncated: false };
    },
    async getIssueRoutingState(_slug, number) {
      const thread = options.threads?.[number];
      if (!thread) throw new Error(`no scripted thread ${number}`);
      return thread;
    },
  };
}

const base = { repo: "o/r", prefix: "/abox", botLogin: "bot" };

test("first sight of a repo baselines to now and reads no stream", async () => {
  const fake = api({});
  const now = new Date("2026-11-01T12:00:00.000Z");

  const outcome = await pollMentions({ ...base, api: fake, cursor: undefined, now });

  assert.deepEqual(outcome, { kind: "baseline", cursor: { since: "2026-11-01T12:00:00.000Z" } });
  assert.deepEqual(fake.sinceSeen, []);
});

test("the three streams are read from the cursor and merged into oldest-first mentions", async () => {
  const fake = api({
    issues: {
      items: [
        issueItem(1, "no mention here", "2026-11-01T10:01:00Z"),
        issueItem(2, "/abox please do it", "2026-11-01T10:03:00Z"),
      ],
      truncated: false,
    },
    pulls: { items: [inlineItem(9, "/abox rename this", "2026-11-01T10:02:00Z")], truncated: false },
  });

  const outcome = await pollMentions({ ...base, api: fake, cursor: CURSOR, now: new Date() });

  assert.equal(outcome.kind, "polled");
  if (outcome.kind !== "polled") return;
  assert.deepEqual(
    outcome.mentions.map((mention) => [mention.comment.kind, mention.comment.id, mention.message]),
    [
      ["inline", 9, "rename this"],
      ["issue", 2, "please do it"],
    ],
  );
  assert.deepEqual(fake.sinceSeen.sort(), [`bodies:${CURSOR.since}`, `issues:${CURSOR.since}`, `pulls:${CURSOR.since}`]);
  assert.equal(outcome.nextCursor.since, "2026-11-01T10:03:00Z");
  assert.equal(outcome.truncated, false);
});

test("every author's mention is given (the core decides who may act), the bot's skipped", async () => {
  const fake = api({
    issues: {
      items: [
        issueItem(1, "/abox hello", "2026-11-01T10:01:00Z"),
        issueItem(2, "/abox again", "2026-11-01T10:02:00Z"),
        issueItem(3, "/abox from the bot", "2026-11-01T10:03:00Z", { user: { login: "bot" } }),
      ],
      truncated: false,
    },
  });

  const outcome = await pollMentions({
    ...base,
    api: fake,
    cursor: CURSOR,
    now: new Date(),
  });

  assert.equal(outcome.kind, "polled");
  if (outcome.kind !== "polled") return;
  assert.deepEqual(outcome.mentions.map((mention) => mention.comment.id), [1, 2]);
});

test("a truncated stream holds the cursor at the last comment it actually returned", async () => {
  const fake = api({
    issues: {
      items: [issueItem(1, "/abox first", "2026-11-01T10:05:00Z")],
      truncated: true,
    },
    pulls: { items: [inlineItem(9, "/abox later", "2026-11-01T10:50:00Z")], truncated: false },
  });

  const outcome = await pollMentions({ ...base, api: fake, cursor: CURSOR, now: new Date() });

  assert.equal(outcome.kind, "polled");
  if (outcome.kind !== "polled") return;
  assert.equal(outcome.truncated, true);
  // The inline stream is newer than where the issue stream stopped; advancing past 10:05 would skip issue comments
  // never fetched.
  assert.equal(outcome.nextCursor.since, "2026-11-01T10:05:00Z");
});

test("GitHub shows a block over a review label, working over all, and ignores other labels", () => {
  assert.equal(shownOf([]), "idle");
  assert.equal(shownOf(["bug", "good first issue"]), "idle");
  assert.equal(shownOf(["agent:review"]), "review");
  assert.equal(shownOf(["agent:waiting"]), "waiting", "agent:waiting is the wait on a person");
  assert.equal(shownOf(["agent:paused"]), "paused", "a paused task");
  assert.equal(shownOf(["agent:needs-info"]), "idle", "a label that is not abox's is not read");
  assert.equal(shownOf(["agent:review", "agent:blocked"]), "blocked");
  assert.equal(shownOf(["agent:blocked", "agent:working"]), "working");
});

function thread(overrides: Partial<ThreadState> = {}): ThreadState {
  return {
    number: 4,
    title: "Add a feature",
    state: "open",
    labels: [],
    isPull: false,
    merged: false,
    headRef: null,
    crossRepository: false,
    body: "",
    url: "",
    author: "",
    ...overrides,
  };
}

/** The routing context GitHub's source answers for thread `n` of o/r (its comments not asked). */
async function contextOf(fake: DiscoveryApi, n: number): Promise<Record<string, unknown>> {
  const source = new GitHubSource({ gh: fake as unknown as SourceClient, repos: () => [], prefix: () => "/abox", botLogin: "bot" });
  const { body: _body, author: _author, labels: _labels, comments: _comments, ...rest } = await source.context({ thread: `o/r#${n}`, comments: false });
  return rest;
}

test("an issue's context is the issue: its number, title, shown mark, and a reply on it", async () => {
  assert.deepEqual(await contextOf(api({ threads: { 4: thread({ labels: ["agent:waiting"] }) } }), 4), {
    title: "Add a feature", url: "", open: true, number: 4, reply_to: "issue:4", thread: "o/r#4", thread_short: "issue-4", shown: "waiting",
  });
});

test("an agent's pull request routes through its issue: the issue's thread, title and mark, the change named, a reply on the pull request", async () => {
  const context = await contextOf(api({
    threads: {
      101: thread({ number: 101, title: "Draft", isPull: true, headRef: "agent/issue-4-add-a-feature" }),
      4: thread({ labels: ["agent:review"] }),
    },
  }), 101);
  assert.deepEqual(context, {
    title: "Add a feature", url: "", open: true, number: 4, change: "o/r#101", reply_to: "pull:101", thread: "o/r#4", thread_short: "issue-4", shown: "review",
  });
});

test("a pull request the agent did not open is foreign and is never resolved to an issue; its change still named", async () => {
  const context = await contextOf(api({ threads: { 101: thread({ number: 101, isPull: true, headRef: "feature/x" }) } }), 101);
  assert.equal(context.foreign, true);
  assert.equal(context.change, "o/r#101", "still the change it is: a thread of another source may have recorded it");
  assert.deepEqual([context.number, context.thread, context.reply_to], [101, "o/r#101", "pull:101"]);
});

test("an open agent pull request whose issue was closed is not open", async () => {
  const context = await contextOf(api({
    threads: {
      101: thread({ number: 101, isPull: true, headRef: "agent/issue-4-add-a-feature" }),
      4: thread({ state: "closed", labels: ["agent:review"] }),
    },
  }), 101);
  assert.equal(context.change, "o/r#101");
  assert.equal(context.open, false, "nothing runs for a closed issue, even through its open pull request");
});

test("a fork's pull request is foreign even when its branch is named like the agent's, and names no change", async () => {
  const context = await contextOf(api({
    threads: {
      101: thread({ number: 101, isPull: true, headRef: "agent/issue-4-add-a-feature", crossRepository: true }),
      4: thread({ labels: ["agent:review"] }),
    },
  }), 101);
  assert.deepEqual([context.foreign, context.fork, context.thread], [true, true, "o/r#101"], "never routed through the issue the branch name points at");
  assert.equal(context.change, undefined, "a fork's is never a change of the repository");
});

test("a closed or merged pull request and a closed issue are not open", async () => {
  assert.equal((await contextOf(api({ threads: { 4: thread({ state: "closed" }) } }), 4)).open, false);
  const merged = await contextOf(api({
    threads: {
      101: thread({ number: 101, state: "closed", merged: true, isPull: true, headRef: "agent/issue-4-x" }),
      4: thread({ labels: ["agent:review"] }),
    },
  }), 101);
  assert.deepEqual([merged.open, merged.change], [false, "o/r#101"]);
});

test("agentBranchOf reads both forms; issueRepoOf names the issue's repository or none", () => {
  assert.deepEqual(agentBranchOf("agent/issue-3-x"), { issue: 3 });
  assert.deepEqual(agentBranchOf("agent/issue-3"), { issue: 3 });
  assert.equal(agentBranchOf("agent/issue-x"), null);
  assert.equal(agentBranchOf("feature/issue-3"), null);
  assert.equal(agentBranchOf(null), null);
  assert.deepEqual(agentBranchOf("agent/web-issue-12-fix-issue-7"), { issue: 12, prefix: "web" });
  assert.deepEqual(agentBranchOf("agent/my-web.app-issue-5"), { issue: 5, prefix: "my-web.app" });
  assert.deepEqual(agentBranchOf("agent/issue-issue-3-x"), { issue: 3, prefix: "issue" });
  assert.deepEqual(agentBranchOf("agent/acme__web-issue-4-x"), { issue: 4, prefix: "acme__web" });
  assert.equal(issueRepoOf("acme/web", { issue: 3 }), "acme/web");
  assert.equal(issueRepoOf("acme/web", { issue: 3, prefix: "WEB" }), "acme/web");
  assert.equal(issueRepoOf("acme/web", { issue: 3, prefix: "Acme__Web" }), "acme/web");
  assert.equal(issueRepoOf("acme/api", { issue: 3, prefix: "acme__web" }), "acme/web");
  assert.equal(issueRepoOf("acme/api", { issue: 3, prefix: "web" }), null);
  assert.equal(issueRepoOf("acme/api", { issue: 3, prefix: "my-web" }), null);
});

test("resolveContext: a member's pull request resolves to its issue's repository, or to none for a short name", async () => {
  const state = (over: Partial<ThreadState>): ThreadState => ({
    number: 1, title: "t", state: "open", labels: [], isPull: false, merged: false, headRef: null, crossRepository: false, body: "", url: "u", author: "a", ...over,
  });
  const asked: string[] = [];
  const api = {
    getIssueRoutingState: async (slug: string, number: number) => {
      asked.push(`${slug}#${number}`);
      if (slug === "acme/api" && number === 9) return state({ number: 9, isPull: true, headRef: heads.shift() ?? null });
      return state({ number, title: `issue ${slug}#${number}`, labels: ["agent"] });
    },
  } as unknown as DiscoveryApi;
  const heads = ["agent/acme__web-issue-3-x", "agent/web-issue-3-x", "agent/api-issue-4-x", "agent/issue-5-x"];
  const other = await resolveContext(api, "acme/api", 9);
  assert.equal(other.subject, "agent-pr");
  assert.equal(other.issue, 3);
  assert.equal(other.repo, "acme/web");
  assert.equal(other.title, "issue acme/web#3");
  const short = await resolveContext(api, "acme/api", 9);
  assert.equal(short.subject, "foreign-pr");
  assert.equal(short.issue, 9);
  assert.equal(short.head, "agent/web-issue-3-x");
  const own = await resolveContext(api, "acme/api", 9);
  assert.deepEqual([own.subject, own.issue, own.repo], ["agent-pr", 4, undefined]);
  const plain = await resolveContext(api, "acme/api", 9);
  assert.deepEqual([plain.subject, plain.issue, plain.repo], ["agent-pr", 5, undefined]);
  assert.deepEqual(asked, ["acme/api#9", "acme/web#3", "acme/api#9", "acme/api#9", "acme/api#4", "acme/api#9", "acme/api#5"]);
});

test("a change's thread: its own repository's issue, another's by OWNER__REPO, none for another's short name", async () => {
  const heads: Record<number, string> = { 1: "agent/issue-3-x", 2: "agent/API-issue-3-x", 3: "agent/acme__web-issue-3-x", 4: "agent/web-issue-3-x", 5: "agent/issue-issue-3-x" };
  const gh = { pullState: async (_slug: string, number: number) => ({ number, url: `u${number}`, state: "OPEN", headRefName: heads[number] }) };
  const host = new GitHubHost({ gh: gh as never, tokens: (() => undefined) as never });
  const threads = await Promise.all([1, 2, 3, 4, 5].map(async (n) => (await host.change({ id: `acme/api#${n}` })).thread));
  assert.deepEqual(threads, ["acme/api#3", "acme/api#3", "acme/web#3", undefined, undefined]);
});
