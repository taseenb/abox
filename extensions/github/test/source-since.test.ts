// `items`' `since`: with no `after`, a first sight starts from the time asked (the core's skip), not from
// the ask, so a comment written in between is read; never later than now; ignored with an `after`. A comment edited
// after it was written comes `edited`; an unedited one and a body do not. GitHub stamps whole seconds: the
// skip's milliseconds do not drop a comment of its own second.
import { test } from "node:test";
import assert from "node:assert/strict";

import { GitHubSource, type SourceClient } from "../src/events/source.ts";
import type { StreamPage } from "../src/api/types.ts";
import type { ApiStreamComment } from "../src/events/mention.ts";

const NOW = "2026-11-01T10:00:00.000Z";
const SKIP = "2026-11-01T09:59:50.000Z";

function comment(id: number, body: string, at: string, issue: number, updated = at): ApiStreamComment {
  return { id, node_id: `IC_${id}`, body, user: { login: "alice" }, created_at: at, updated_at: updated, issue_url: `https://api.github.com/repos/o/r/issues/${issue}` };
}

function source(issues: ApiStreamComment[], asked: string[] = []): GitHubSource {
  const page = (items: ApiStreamComment[] = []): StreamPage => ({ items, truncated: false });
  const gh = {
    async listIssueCommentsSince(_repo: string, since: string) { asked.push(since); return page(issues); },
    async listPullCommentsSince() { return page(); },
    async listIssuesSince() { return page(); },
    async issueBodyEditedAt() { return null; },
    async listPullReviews() { return page(); },
    async lastEditor() { return { edited: false } as const; },
    async getIssueRoutingState() { throw new Error("not asked"); },
    window: () => null,
  };
  return new GitHubSource({ gh: gh as unknown as SourceClient, repos: () => ["o/r"], prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
}

const since = (cursor: string): unknown => (JSON.parse(cursor) as { since: unknown }).since;

test("a first sight starts from `since`: a comment between the skip and the ask is read", async () => {
  const github = source([comment(1, "/abox go", "2026-11-01T09:59:55Z", 4)]);
  const first = await github.items({ repos: ["o/r"], since: SKIP });
  assert.deepEqual(since(first.cursor), { "o/r": SKIP }, "the baseline is the skip's time, not now");
  const next = await github.items({ after: first.cursor, repos: ["o/r"] });
  assert.deepEqual(next.items.map((item) => item.id), ["o/r#issue:1"]);
});

test("no `since`: now; one later than now: now; with an `after`: ignored", async () => {
  const github = source([comment(1, "/abox go", "2026-11-01T09:59:55Z", 4)]);
  const plain = await github.items({ repos: ["o/r"] });
  assert.deepEqual(since(plain.cursor), { "o/r": NOW });
  assert.deepEqual((await github.items({ after: plain.cursor, repos: ["o/r"] })).items, [], "written before now: not read");
  assert.deepEqual(since((await github.items({ repos: ["o/r"], since: "2026-11-01T11:00:00.000Z" })).cursor), { "o/r": NOW });
  assert.deepEqual(since((await github.items({ repos: ["o/r"], since: "not a time" })).cursor), { "o/r": NOW });
  // a cursor that names no repository: a first sight with an `after` starts from now
  const after = JSON.stringify({ v: 1, since: {} });
  assert.deepEqual(since((await github.items({ after, repos: ["o/r"], since: SKIP })).cursor), { "o/r": NOW });
});

test("a comment edited after it was written comes edited; an unedited one does not", async () => {
  const github = source([
    comment(1, "/abox go", "2026-11-01T10:01:00Z", 4, "2026-11-01T10:03:00Z"),
    comment(2, "/abox stop", "2026-11-01T10:02:00Z", 4),
  ]);
  const first = await github.items({ repos: ["o/r"] });
  const page = await github.items({ after: first.cursor, repos: ["o/r"] });
  assert.deepEqual(page.items.map((item) => [item.id, item.edited]), [["o/r#issue:2", undefined], ["o/r#issue:1", true]]);
});

test("GitHub's whole seconds: a comment stamped in the skip's own second is read, one the second before is not", async () => {
  const at = "2026-11-01T09:59:50.365Z";
  const asked: string[] = [];
  const github = source([comment(1, "/abox go", "2026-11-01T09:59:50Z", 4), comment(2, "/abox stop", "2026-11-01T09:59:49Z", 4)], asked);
  const first = await github.items({ repos: ["o/r"], since: at });
  const next = await github.items({ after: first.cursor, repos: ["o/r"] });
  assert.deepEqual(next.items.map((item) => item.id), ["o/r#issue:1"], "09:59:50Z is not before 09:59:50.365Z at GitHub's precision");
  assert.deepEqual(asked, ["2026-11-01T09:59:50.000Z"], "GitHub is asked from the second, not past it");
});
