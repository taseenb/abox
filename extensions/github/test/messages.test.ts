// Plain messages: a comment with no prefix on a thread the core follows (`items`' `follow`) comes as a
// `message` signal, its text the whole body, from the streams (issue and pull request comments, inline review
// comments, review bodies). A bot's is ignored; an unfollowed thread's gives nothing; `/abox` stays a command.
import { test } from "node:test";
import assert from "node:assert/strict";

import { pollMentions, type DiscoveryApi } from "../src/events/discovery.ts";
import { GitHubSource, type SourceClient } from "../src/events/source.ts";
import type { StreamPage } from "../src/api/types.ts";
import type { ApiStreamComment } from "../src/events/mention.ts";

const CURSOR = { since: "2026-11-01T10:00:00.000Z" };

function comment(id: number, body: string, at: string, on: { issue?: number; pull?: number }, login = "alice", extra: Partial<ApiStreamComment> = {}): ApiStreamComment {
  return {
    id, node_id: `IC_${id}`, body, user: { login }, created_at: at, updated_at: at,
    ...(on.issue !== undefined ? { issue_url: `https://api.github.com/repos/o/r/issues/${on.issue}` } : {}),
    ...(on.pull !== undefined ? { pull_request_url: `https://api.github.com/repos/o/r/pulls/${on.pull}` } : {}),
    ...extra,
  };
}

function api(options: { issues?: ApiStreamComment[]; pulls?: ApiStreamComment[]; bodies?: ApiStreamComment[]; reviews?: ApiStreamComment[] }): DiscoveryApi {
  const page = (items: ApiStreamComment[] = []): StreamPage => ({ items, truncated: false });
  return {
    async listIssueCommentsSince() { return page(options.issues); },
    async listPullCommentsSince() { return page(options.pulls); },
    async listIssuesSince() { return page(options.bodies); },
    async issueBodyEditedAt() { return null; },
    async listPullReviews() { return page(options.reviews); },
    async lastEditor() { return { edited: false } as const; },
    async getIssueRoutingState() { throw new Error("not asked"); },
  };
}

const base = { repo: "o/r", prefix: "/abox", botLogin: "abox-bot", cursor: CURSOR, now: new Date("2026-11-01T12:00:00Z") };

async function polled(fake: DiscoveryApi, follow?: string[]): Promise<Array<[string, number, string, boolean]>> {
  const outcome = await pollMentions({ ...base, api: fake, ...(follow ? { follow: new Set(follow) } : {}) });
  assert.equal(outcome.kind, "polled");
  if (outcome.kind !== "polled") return [];
  return outcome.mentions.map((m) => [m.comment.kind, m.comment.id, m.message, m.plain === true]);
}

test("a plain comment on a followed issue and on its pull request: messages, their text the whole body", async () => {
  const fake = api({
    issues: [
      comment(1, "1 yes\n2: use the cache", "2026-11-01T10:01:00Z", { issue: 4 }),
      comment(2, "looks good, also add a test", "2026-11-01T10:02:00Z", { issue: 101 }),
      comment(3, "/abox stop", "2026-11-01T10:03:00Z", { issue: 4 }),
    ],
  });
  assert.deepEqual(await polled(fake, ["o/r#4", "o/r#101"]), [
    ["issue", 1, "1 yes\n2: use the cache", true],
    ["issue", 2, "looks good, also add a test", true],
    ["issue", 3, "stop", false],
  ]);
});

test("an inline review comment and a review body on a followed pull request are messages", async () => {
  const fake = api({
    pulls: [comment(9, "rename this", "2026-11-01T10:01:00Z", { pull: 101 }, "bob", { path: "src/a.ts", line: 3 })],
    bodies: [{ id: 0, number: 101, pull_request: {}, user: { login: "bob" }, created_at: "2026-11-01T09:00:00Z", updated_at: "2026-11-01T10:05:00Z" }],
    reviews: [comment(77, "a few nits", "2026-11-01T10:04:00Z", { pull: 101 }, "bob")],
  });
  assert.deepEqual(await polled(fake, ["o/r#101"]), [
    ["inline", 9, "rename this", true],
    ["review", 77, "a few nits", true],
  ]);
});

test("a bot's plain comment is ignored, and an unfollowed thread's gives nothing", async () => {
  const fake = api({
    issues: [
      comment(1, "abox is working on it", "2026-11-01T10:01:00Z", { issue: 4 }, "abox-bot"),
      comment(2, "ci passed", "2026-11-01T10:02:00Z", { issue: 4 }, "ci[bot]"),
      comment(3, "random chatter", "2026-11-01T10:03:00Z", { issue: 5 }),
    ],
  });
  assert.deepEqual(await polled(fake, ["o/r#4"]), []);
  // no `follow`: no message at all
  assert.deepEqual(await polled(api({ issues: [comment(1, "hello", "2026-11-01T10:01:00Z", { issue: 4 })] })), []);
});

test("the source's signal: kind message, its reply_to, ref and location as a command's", async () => {
  const fake = {
    ...api({ pulls: [comment(9, "rename this", "2026-11-01T10:01:00Z", { pull: 101 }, "bob", { path: "src/a.ts", line: 3 })] }),
    window: () => null,
  };
  const source = new GitHubSource({ gh: fake as unknown as SourceClient, repos: () => ["o/r"], prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date("2026-11-01T10:00:00.000Z") });
  const first = await source.items({ repos: ["o/r"] });
  const page = await source.items({ after: first.cursor, repos: ["o/r"], follow: ["o/r#101"] });
  assert.deepEqual(page.items, [{
    id: "o/r#inline:9", source: "github", thread: "o/r#101", thread_short: "issue-101", kind: "message", text: "rename this",
    person: { id: "bob", name: "bob" }, reply_to: "pull:101", repo: "o/r", at: "2026-11-01T10:01:00Z",
    location: { path: "src/a.ts", line: 3 }, ref: "9",
  }]);
});

test("follow_only: the plain messages on its threads from what the last poll read, no stream read; the cursor as it came", async () => {
  let reads = 0;
  const base = api({ issues: [
    comment(1, "on an old thread", "2026-11-01T10:01:00Z", { issue: 4 }),
    comment(2, "/abox go", "2026-11-01T10:02:00Z", { issue: 4 }),
    comment(3, "on a recent one", "2026-11-01T10:03:00Z", { issue: 5 }),
  ] });
  const fake = { ...base, window: () => null, async listIssueCommentsSince(slug: string, since: string) { reads++; return base.listIssueCommentsSince(slug, since); } };
  const make = () => new GitHubSource({ gh: fake as unknown as SourceClient, repos: () => ["o/r"], prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date("2026-11-01T10:00:00.000Z") });
  const source = make();
  const after = (await source.items({ repos: ["o/r"] })).cursor;
  const page = await source.items({ after, repos: ["o/r"], follow: ["o/r#5"] });
  assert.deepEqual(page.items.map((item) => [item.id, item.kind]), [["o/r#issue:2", "command"], ["o/r#issue:3", "message"]]);
  assert.equal(reads, 1);
  const only = await source.items({ after, repos: ["o/r"], follow: ["o/r#4"], follow_only: true });
  assert.deepEqual(only.items.map((item) => [item.id, item.kind]), [["o/r#issue:1", "message"]], "no command again");
  assert.equal(only.cursor, after, "the cursor as it came");
  assert.equal(reads, 1, "no stream read again");
  // a restarted source has read nothing: it reads the streams itself
  assert.deepEqual((await make().items({ after, repos: ["o/r"], follow: ["o/r#4"], follow_only: true })).items.map((item) => item.id), ["o/r#issue:1"]);
  assert.equal(reads, 2);
});
