// The github source keeps the issue bodies the core settled in its own cursor, by issue, for as long as the repository
// is configured: never by count nor by age, so an edit of an old issue's body never starts a second run. The core's
// settled set has a cap: runner/test/route-processed.test.ts.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { DiscoveryApi } from "../src/events/discovery.ts";
import type { StreamPage } from "../src/api/types.ts";
import type { ApiStreamComment } from "../src/events/mention.ts";
import { encodeCursor } from "../src/events/cursor.ts";
import { GitHubSource, type SourceClient } from "../src/events/source.ts";

const T0 = Date.parse("2026-11-01T10:00:00Z");
const at = (minutes: number) => new Date(T0 + minutes * 60_000).toISOString();

function issue(number: number, body: string, created: string, updated = created): ApiStreamComment {
  return { id: 1000 + number, number, body, user: { login: "alice" }, created_at: created, updated_at: updated };
}

function fakeGitHub() {
  const state = { bodies: [] as ApiStreamComment[], edited: {} as Record<number, string> };
  const none: StreamPage = { items: [], truncated: false };
  const gh: DiscoveryApi = {
    async listIssueCommentsSince() {
      return none;
    },
    async listPullCommentsSince() {
      return none;
    },
    async listIssuesSince(_slug, since) {
      return { items: state.bodies.filter((b) => Date.parse(b.updated_at ?? "") >= Date.parse(since)), truncated: false };
    },
    async lastEditor() {
      return { edited: false } as const;
    },
    async issueBodyEditedAt(_slug, number) {
      return state.edited[number] ?? null;
    },
    async listPullReviews() {
      return none;
    },
    async getIssueRoutingState() {
      throw new Error("not asked here");
    },
  };
  return { state, gh };
}

test("600 settled mentions (past the core's 500), then an edit of the first issue's body: its mention is not given again", async () => {
  const { state, gh } = fakeGitHub();
  const source = new GitHubSource({ gh: gh as unknown as SourceClient, prefix: () => "/abox", botLogin: "bot", now: () => new Date(at(10_000)) });
  let after = encodeCursor({ since: { "o/r": at(0) } });
  const given: string[] = [];
  // the first issue's mention, then 600 others, each settled by the core (no retry) and acknowledged with the next ask
  for (let n = 1; n <= 601; n++) {
    state.bodies = [issue(n, "/abox please fix it", at(n))];
    const page = await source.items({ after, repos: ["o/r"], prefix: "/abox" });
    for (const item of page.items) given.push(item.id);
    after = page.cursor;
  }
  assert.equal(given.length, 601);
  assert.equal(given[0], "o/r#issue-body:1");

  // the first issue's body edited now (it adds a line): GitHub lists it again, its body edited after the cursor
  state.bodies = [issue(1, "/abox please fix it\n\nAlso the docs.", at(1), at(700))];
  state.edited[1] = at(700);
  const again = await source.items({ after, repos: ["o/r"], prefix: "/abox" });
  assert.deepEqual(again.items.map((i) => i.id), [], "no second run for an issue body settled long ago");

  // a new issue still is
  state.bodies = [issue(602, "/abox and this one", at(701))];
  const next = await source.items({ after: again.cursor, repos: ["o/r"], prefix: "/abox" });
  assert.deepEqual(next.items.map((i) => i.id), ["o/r#issue-body:602"]);
});

test("a retried issue body is not settled: it comes again", async () => {
  const { state, gh } = fakeGitHub();
  const source = new GitHubSource({ gh: gh as unknown as SourceClient, prefix: () => "/abox", botLogin: "bot", now: () => new Date(at(100)) });
  state.bodies = [issue(1, "/abox fix", at(1))];
  const first = await source.items({ after: encodeCursor({ since: { "o/r": at(0) } }), repos: ["o/r"], prefix: "/abox" });
  assert.deepEqual(first.items.map((i) => i.id), ["o/r#issue-body:1"]);
  const second = await source.items({ after: first.cursor, retry: ["o/r#issue-body:1"], repos: ["o/r"], prefix: "/abox" });
  assert.deepEqual(second.items.map((i) => i.id), ["o/r#issue-body:1"]);
});
