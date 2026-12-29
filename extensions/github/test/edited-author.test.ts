// A mention's author is whoever last edited it. A person who edits someone's comment, review or issue body to add `/abox`
// is the item's author, not the writer; when GitHub names no person, the author is `ghost` (GitHub's own name for an
// unknown actor).
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { pollMentions, type DiscoveryApi, type LastEdit } from "../src/events/discovery.ts";
import type { StreamPage } from "../src/api/types.ts";
import type { ApiStreamComment } from "../src/events/mention.ts";
import { GitHub } from "../src/api/client.ts";
import type { Fetch } from "../src/api/types.ts";
import { FAKE_PAT, fakeGitHub } from "./fake-github.ts";

const T0 = Date.parse("2026-11-01T10:00:00Z");
const at = (minutes: number) => new Date(T0 + minutes * 60_000).toISOString();
const none: StreamPage = { items: [], truncated: false };

function comment(id: number, created: string, updated: string): ApiStreamComment {
  return { id, node_id: `IC_${id}`, body: "/abox fix it", user: { login: "alice" }, created_at: created, updated_at: updated,
    issue_url: "https://api.github.com/repos/o/r/issues/7" };
}

function api(o: { comments?: ApiStreamComment[]; bodies?: ApiStreamComment[]; edited?: Record<number, string>; editors?: Record<string, string | null> }) {
  const gh: DiscoveryApi = {
    listIssueCommentsSince: async () => ({ items: o.comments ?? [], truncated: false }),
    listPullCommentsSince: async () => none,
    listIssuesSince: async () => ({ items: o.bodies ?? [], truncated: false }),
    issueBodyEditedAt: async (_s, n) => o.edited?.[n] ?? null,
    listPullReviews: async () => none,
    getIssueRoutingState: async () => {
      throw new Error("not asked here");
    },
    lastEditor: async (_s, target) => {
      const key = "issue" in target ? `issue:${target.issue}` : target.node;
      return { edited: true, login: o.editors?.[key] ?? null };
    },
  };
  return { gh };
}

const poll = (gh: DiscoveryApi) =>
  pollMentions({ api: gh, repo: "o/r", cursor: { since: at(10) }, prefix: "/abox", botLogin: "bot", now: new Date(at(20)) });

test("an owner's old comment edited by a collaborator to add /abox is the collaborator's", async () => {
  const { gh } = api({ comments: [comment(1, at(1), at(12))], editors: { IC_1: "bob" } });
  const out = await poll(gh);
  assert.equal(out.kind, "polled");
  if (out.kind !== "polled") return;
  assert.equal(out.mentions.length, 1);
  assert.equal(out.mentions[0]!.comment.login, "bob");
});

test("a person's account is their number on GitHub: the writer's, the last editor's after an edit, none for a bot or an editor with no name", async () => {
  const by = (user: ApiStreamComment["user"]): ApiStreamComment => ({ ...comment(1, at(1), at(12)), user });
  const accountOf = async (user: ApiStreamComment["user"], edit: LastEdit): Promise<string | undefined> => {
    const { gh } = api({ comments: [by(user)] });
    const out = await poll({ ...gh, lastEditor: async () => edit });
    if (out.kind !== "polled") throw new Error("baseline");
    return out.mentions[0]!.comment.account;
  };
  const alice = { login: "alice", id: 11, type: "User" };
  assert.equal(await accountOf(alice, { edited: false }), "11");
  assert.equal(await accountOf(alice, { edited: true, login: "bob", account: "22" }), "22");
  assert.equal(await accountOf(alice, { edited: true, login: null }), undefined, "never the writer's for an unknown editor");
  assert.equal(await accountOf({ ...alice, type: "Bot" }, { edited: false }), undefined);
});

test("an edited comment whose editor GitHub cannot name is ghost's", async () => {
  const { gh } = api({ comments: [comment(2, at(1), at(12))] });
  const out = await poll(gh);
  if (out.kind !== "polled") throw new Error("baseline");
  assert.equal(out.mentions[0]!.comment.login, "ghost");
});

test("an owner's own edit keeps the owner", async () => {
  const own = api({ comments: [comment(3, at(1), at(12))], editors: { IC_3: "alice" } });
  const a = await poll(own.gh);
  if (a.kind !== "polled") throw new Error("baseline");
  assert.equal(a.mentions[0]!.comment.login, "alice");
});

test("an issue body the owner wrote, edited by a collaborator, is the collaborator's", async () => {
  const body: ApiStreamComment = { id: 900, number: 9, body: "/abox go", user: { login: "alice" }, created_at: at(1), updated_at: at(12) };
  const { gh } = api({ bodies: [body], edited: { 9: at(12) }, editors: { "issue:9": "bob" } });
  const out = await poll(gh);
  if (out.kind !== "polled") throw new Error("baseline");
  assert.equal(out.mentions.length, 1);
  assert.equal(out.mentions[0]!.comment.login, "bob");
});

test("the client names GitHub's editor, says never edited, and gives null for an editor who is no person's account", async () => {
  const answers: unknown[] = [
    { data: { repository: { id: "R" }, node: { lastEditedAt: at(3), editor: { __typename: "User", login: "bob", databaseId: 22 } } } },
    { data: { repository: { issue: { lastEditedAt: null, editor: null } } } },
    { data: { repository: { issue: { lastEditedAt: at(3), editor: null } } } },
    { data: { repository: { issue: { lastEditedAt: at(3), editor: { __typename: "Bot", login: "alice", databaseId: 11 } } } } },
  ];
  const sent: string[] = [];
  const fetch = (async (_url: string, init?: { body?: string }) => {
    sent.push(String(init?.body ?? ""));
    return new Response(JSON.stringify(answers.shift()), { status: 200, headers: { "content-type": "application/json" } });
  }) as unknown as Fetch;
  const gh = new GitHub({ token: "t", fetch });
  assert.deepEqual(await gh.lastEditor("o/r", { node: "IC_1" }), { edited: true, login: "bob", account: "22" });
  assert.deepEqual(await gh.lastEditor("o/r", { issue: 9 }), { edited: false });
  assert.deepEqual(await gh.lastEditor("o/r", { issue: 9 }), { edited: true, login: null });
  assert.deepEqual(await gh.lastEditor("o/r", { issue: 9 }), { edited: true, login: null });
  assert.match(sent[0]!, /"node":"IC_1"/);
});

test("over the fake GitHub: an edited comment, review and issue body are the newest editor's, also when the times are equal", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-edited-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const write = (name: string, value: unknown) => writeFileSync(join(dir, name), JSON.stringify(value));
  const by = (id: number, edits?: string[]) => ({ id, body: "/abox go", user: { login: "alice" }, created_at: at(12), updated_at: at(12), ...(edits ? { edits } : {}) });
  const onIssue = { issue_url: "https://api.github.com/repos/o/r/issues/7" };
  write("stream-issues.json", [{ ...by(1, ["bob", "alice"]), ...onIssue }, { ...by(2), ...onIssue }]);
  write("stream-bodies.json", [{ ...by(900, ["bob", "alice"]), number: 9 }, { ...by(901), number: 101, pull_request: {} }]);
  write("reviews-101.json", [{ ...by(3, ["bob"]), submitted_at: at(12) }, { ...by(4), submitted_at: at(12) }]);
  const out = await poll(new GitHub({ token: FAKE_PAT, fetch: fakeGitHub(dir) }));
  if (out.kind !== "polled") throw new Error("baseline");
  assert.deepEqual(Object.fromEntries(out.mentions.map((m) => [`${m.comment.kind}:${m.comment.id}`, m.comment.login])),
    { "issue:1": "bob", "issue:2": "alice", "review:3": "bob", "review:4": "alice", "issue-body:9": "bob" });
});
