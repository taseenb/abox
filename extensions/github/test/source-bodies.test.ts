// GitHubSource's body mentions: an issue's own body and a pull request review's body are items as a comment's is, read
// from the core's cursor (its since per repository) with an in-memory client.
// The core's cursor is runner/test/source-cursor.test.ts.
import assert from "node:assert/strict";
import { test } from "node:test";

import type { StreamPage } from "../src/api/types.ts";
import { GitHubSource, type SourceClient } from "../src/events/source.ts";

const OLD = "2026-11-22T08:00:00.000Z";
const T1 = "2026-11-22T10:30:00Z";
const T2 = "2026-11-22T10:40:00Z";
const NOW = Date.parse("2026-11-22T12:00:00Z");

/** GitHub's in-memory client: the issue stream answers what `comments` holds now; each poll's `since`, each comment posted. */
function github(
  comments: StreamPage["items"],
  issues: StreamPage["items"] = [],
  edited: Record<number, string> = {},
  reviews: Record<number, StreamPage["items"]> = {},
  inline: StreamPage["items"] = [],
  /** The issues list was cut (more pages than the client reads): it holds what `issues` holds, `truncated` set. */
  cut = false,
) {
  const asked: string[] = [];
  const posted: string[] = [];
  const reacted: string[] = [];
  const gh = {
    listIssuesSince: async (_slug: string, since: string) =>
      ({ items: issues.filter((i) => Date.parse(i.updated_at ?? "") >= Date.parse(since)), truncated: cut }),
    issueBodyEditedAt: async (_slug: string, n: number) => edited[n] ?? null,
    lastEditor: async () => ({ edited: false }) as const,
    listPullReviews: async (_slug: string, n: number) => {
      asked.push(`reviews #${n}`);
      return { items: reviews[n] ?? [], truncated: false };
    },
    reactToIssue: async (slug: string, n: number, content: string) => {
      reacted.push(`${slug}#${n} ${content}`);
    },
    listIssueCommentsSince: async (slug: string, since: string) => {
      asked.push(`${slug} ${since}`);
      return { items: comments.filter((c) => Date.parse(c.updated_at ?? "") >= Date.parse(since)), truncated: false };
    },
    listPullCommentsSince: async (_slug: string, since: string) =>
      ({ items: inline.filter((c) => Date.parse(c.updated_at ?? "") >= Date.parse(since)), truncated: false }),
    comment: async (slug: string, n: number, body: string) => {
      posted.push(`${slug}#${n} ${body.slice(0, 40)}`);
      return `https://github.com/${slug}/issues/${n}#issuecomment-1\n`;
    },
  };
  return { gh: gh as unknown as SourceClient, asked, posted, reacted };
}

/** An issue of the issues list: its number, body, when it was opened and last updated. */
const issue = (number: number, body: string, created: string, updated = created, extra: object = {}): StreamPage["items"][number] =>
  ({ id: 9000 + number, number, body, user: { login: "owner1" }, created_at: created, updated_at: updated, ...extra }) as StreamPage["items"][number];

const T0 = "2026-11-22T10:00:00Z";

test("a mention in an issue's body is an item as a comment's is: opened after the cursor, its body the request", async () => {
  const { gh, reacted } = github([], [
    issue(103, "Please fix the README.\n\n/abox add a usage section", T1),
    issue(104, "> /abox quoted\n\n```\n/abox fenced\n```", T1),
    issue(105, "/abox a pull request's body", T1, T1, { pull_request: { url: "x" } }),
  ]);
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => [i.id, i.kind, i.text, i.thread, i.reply_to, i.person.id, i.ref]), [
    ["o/a#issue-body:103", "command", "add a usage section", "o/a#103", "issue:103", "owner1", undefined],
    // the quoted and the fenced are no command: a new issue with none; the pull request's body is not
    ["o/a#opened:104", "opened", "", "o/a#104", "issue:104", "owner1", undefined],
  ], "one command: the quoted, the fenced and the pull request's body are not");
  await s.ack({ id: "o/a#issue-body:103" });
  assert.deepEqual(reacted, ["o/a#103 eyes"], "its acknowledgement is the issue's own reaction");
  const next = await s.items({ after: page.cursor, repos: ["o/a"], prefix: "/abox" });
  // the new issue at the cursor comes again, as a comment at it does (the core drops the id it settled)
  assert.deepEqual(next.items.map((i) => i.id), ["o/a#opened:104"], "settled by the acknowledgement: the source never gives it again");
});

test("a new issue with no command: `opened`, its title the text; none for a command's, a pull request's, the bot's, an older one", async () => {
  const { gh } = github([], [
    issue(201, "It crashes on start.", T1, T1, { title: "  Crash on start " }),
    issue(202, "/abox fix it", T1, T1, { title: "Fix" }),
    issue(203, "A change", T1, T1, { title: "PR", pull_request: { url: "x" } }),
    issue(204, "From the box", T1, T1, { title: "Own", user: { login: "abox-bot" } }),
    issue(205, "From an App", T1, T1, { title: "App", user: { login: "dependabot[bot]" } }),
    issue(206, "Old one", OLD, T2, { title: "Old" }),
  ]);
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => ({ ...i })), [
    {
      id: "o/a#issue-body:202", source: "github", thread: "o/a#202", thread_short: "issue-202", kind: "command", text: "fix it",
      person: { id: "owner1", name: "owner1" }, reply_to: "issue:202", repo: "o/a", at: T1,
    },
    {
      id: "o/a#opened:201", source: "github", thread: "o/a#201", thread_short: "issue-201", kind: "opened", text: "Crash on start",
      person: { id: "owner1", name: "owner1" }, reply_to: "issue:201", repo: "o/a", at: T1,
    },
  ]);
  // not acknowledged (a reply that failed): given again, the cursor held for its repository
  const again = await s.items({ after: page.cursor, retry: ["o/a#opened:201"], repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(again.items.map((i) => i.id), ["o/a#opened:201"], "the body it took is settled; the new issue comes again");
});

test("an issue opened before the cursor: its body is read only when edited after it, never for another update", async () => {
  const old = [issue(7, "/abox go", OLD, T1)];
  const quiet = github([], old);
  const s = new GitHubSource({ gh: quiet.gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const after = JSON.stringify({ v: 1, since: { "o/a": T0 } });
  assert.deepEqual((await s.items({ after, repos: ["o/a"], prefix: "/abox" })).items, [], "a comment or a label never replays it");
  const edited = github([], old, { 7: T1 });
  const e = new GitHubSource({ gh: edited.gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  assert.deepEqual((await e.items({ after, repos: ["o/a"], prefix: "/abox" })).items.map((i) => i.id), ["o/a#issue-body:7"],
    "an edit that adds the mention is given (the core decides whether it reads it)");
});

test("a body given for its edit is `edited`, as an edited comment is; a new issue's body is not", async () => {
  // 7: opened before the cursor, its body edited after it; 8: opened after the cursor, updated later (a label, an edit)
  const issues = [issue(7, "/abox go", OLD, T1), issue(8, "/abox fix it", T1, T2)];
  const { gh } = github([], issues, { 7: T1, 8: T2 });
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => [i.id, i.at, i.edited]), [
    ["o/a#issue-body:7", OLD, true],
    ["o/a#issue-body:8", T1, undefined],
  ], "the old issue's body is an edit, written when it was opened; the new issue's is new");
});

/** A submitted review on o/a's pull request PR, as the client gives it (its submitted_at as created and updated). */
const review = (id: number, pr: number, body: string, at: string, state = "CHANGES_REQUESTED"): StreamPage["items"][number] =>
  ({
    id, node_id: `PRR_${id}`, body, state, user: { login: "owner1" }, created_at: at, updated_at: at,
    pull_request_url: `https://api.github.com/repos/o/a/pulls/${pr}`,
  }) as StreamPage["items"][number];

test("a mention in a pull request review's body is an item as a pull request comment's is: any state, an empty body nothing", async () => {
  const pr = (number: number, updated: string) => issue(number, "the agent's change", OLD, updated, { pull_request: { url: "x" } });
  const { gh, asked, reacted } = github([], [pr(104, T1), pr(90, OLD)], {}, {
    104: [
      review(5001, 104, "/abox add a history section to the recipe", T1),
      review(5002, 104, "", T1, "APPROVED"),
      review(5003, 104, "/abox an old review", OLD, "COMMENTED"),
      review(5004, 104, "> /abox quoted", T1, "COMMENTED"),
      review(5005, 104, "Looks good.\n/abox also a short intro", T2, "APPROVED"),
    ],
    90: [review(5006, 90, "/abox not asked: its pull request was not updated after the cursor", T1)],
  });
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => [i.id, i.kind, i.text, i.thread, i.reply_to, i.person.id, i.ref]), [
    ["o/a#review:5001", "command", "add a history section to the recipe", "o/a#104", "issue:104", "owner1", undefined],
    ["o/a#review:5005", "command", "also a short intro", "o/a#104", "issue:104", "owner1", undefined],
  ]);
  assert.ok(!asked.includes("reviews #90"), "a pull request not updated after the cursor is not asked");
  await s.ack({ id: "o/a#review:5001" });
  assert.deepEqual(reacted, [], "GitHub has no reaction on a review: no ack call");
});

/** A comment on o/a's issue or pull request N: its conversation's (`issue_url`) or, with `inline`, a review comment's. */
const remark = (id: number, n: number, body: string, at: string, inline = false): StreamPage["items"][number] =>
  ({
    id, node_id: `IC_${id}`, body, user: { login: "stranger1" }, created_at: at, updated_at: at,
    ...(inline
      ? { pull_request_url: `https://api.github.com/repos/o/a/pulls/${n}`, path: "README.md", line: 3 }
      : { issue_url: `https://api.github.com/repos/o/a/issues/${n}` }),
  }) as StreamPage["items"][number];

test("a signal on a closed thread is `closed`, from the issues list the poll read: a closed issue, a merged pull request", async () => {
  const merged = { pull_request: { url: "x", merged_at: T1 }, state: "closed" };
  const { gh } = github(
    [remark(1, 301, "/abox please look", T1), remark(2, 302, "/abox and this", T1), remark(3, 303, "/abox open one", T1), remark(4, 305, "/abox not listed", T1)],
    [
      issue(301, "Closed issue", OLD, T1, { state: "closed" }),
      issue(302, "A merged change", OLD, T1, merged),
      issue(303, "Open issue", OLD, T1, { state: "open" }),
      issue(304, "Opened and closed at once", T1, T1, { title: "Gone", state: "closed" }),
    ],
    {},
    {},
    [remark(5, 302, "/abox on the diff", T2, true)],
  );
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => [i.id, i.thread, i.closed]), [
    ["o/a#issue:1", "o/a#301", true],
    ["o/a#issue:2", "o/a#302", true],
    ["o/a#issue:3", "o/a#303", undefined],
    // a thread the list does not hold: not known, unset
    ["o/a#issue:4", "o/a#305", undefined],
    ["o/a#inline:5", "o/a#302", true],
    ["o/a#opened:304", "o/a#304", true],
  ]);
  assert.ok(!("closed" in page.items[2]!), "an open thread's signal has no `closed` at all");
});

test("a cut issues list: a thread it does not hold stays unset, one it holds is still known", async () => {
  // the list holds 401 only (its next pages, 402 among them, were not read)
  const { gh } = github(
    [remark(1, 401, "/abox first", T1), remark(2, 402, "/abox second", T2)],
    [issue(401, "Closed", OLD, T1, { state: "closed" })],
    {},
    {},
    [],
    true,
  );
  const s = new GitHubSource({ gh, prefix: () => "/abox", botLogin: "abox-bot", now: () => new Date(NOW) });
  const page = await s.items({ after: JSON.stringify({ v: 1, since: { "o/a": T0 } }), repos: ["o/a"], prefix: "/abox" });
  assert.deepEqual(page.items.map((i) => [i.id, i.closed]), [
    ["o/a#issue:1", true],
    ["o/a#issue:2", undefined],
  ]);
});
