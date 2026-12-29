/**
 * A mention on another member's change of a project's task: the source calls it `foreign-change` (its
 * branch names the origin); the core finds the project thread whose recorded member changes hold it and routes it as
 * that thread's own change. `findAgentPull` looks in every member's recorded change, the mention's repository first.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { findAgentPull } from "../src/daemon/correction.js";
import type { Deps } from "../src/daemon/deps.js";
import { memberThreadOf, resolveThread } from "../src/daemon/threads.js";
import { emptyState } from "../src/state.js";

const BRANCH = "agent/r-issue-1-a-feature";
const ISSUE = { title: "A feature", body: "", url: "https://example.invalid/o/r/issues/1", author: "bob", labels: [], comments: [], open: true, number: 1, thread: "o/r#1", thread_short: "issue-1", reply_to: "issue:1" };
const SIBLING = { title: "A feature", body: "", url: "u", author: "abox", labels: [], comments: [], open: true, number: 1, change: "o/site#1", foreign: true, head: BRANCH, thread: "o/site#1", reply_to: "pull:1" };

function deps(threads: Record<string, unknown>, host?: ReturnType<typeof fakeRepoHost>): Deps {
  const events = fakeEvents({ threads: threads as never });
  const d = {
    sources: () => new Map([[events.name, events]]),
    state: { data: emptyState(), save: () => {} },
    store: { forThread: () => null },
    ...(host ? { host } : {}),
    log: () => {},
  } as unknown as Deps;
  d.state.data.threads["fake:o/r#1"] = {
    state: "review",
    rounds: 1,
    repo: "o/r",
    project: "shop",
    changes: [
      { repo: "o/r", branch: BRANCH, change: "o/r#1" },
      { repo: "o/site", branch: BRANCH, change: "o/site#1" },
    ],
  };
  return d;
}

const incoming = (thread: string, repo: string) =>
  ({ item: { source: "fake", thread, repo }, comment: { kind: "issue", repo, number: 1, id: 1, author: "bob", body: "/abox fix", url: "" }, message: "fix", reserved: null }) as never;

test("the lookup: a member's recorded change by its id or its branch, in that repository only", () => {
  const d = deps({});
  assert.deepEqual(memberThreadOf(d, "fake", { id: "o/site#1", repo: "o/site" }), { source: "fake", thread: "o/r#1", repo: "o/r" });
  assert.deepEqual(memberThreadOf(d, "fake", { id: "o/site#9", repo: "o/site", head: BRANCH }), { source: "fake", thread: "o/r#1", repo: "o/r" });
  assert.equal(memberThreadOf(d, "fake", { id: "o/x#1", repo: "o/x", head: BRANCH }), null, "another repository's branch");
  assert.equal(memberThreadOf(d, "fake", { id: "o/site#9", repo: "o/site", head: "elsewhere" }), null);
  assert.equal(memberThreadOf(d, "other", { id: "o/site#1", repo: "o/site" }), null, "another source's");
});

test("a mention on a sibling's change routes as the project thread's own change; replies go on the thread", async () => {
  const d = deps({ "o/r#1": ISSUE, "o/site#1": SIBLING });
  const thread = await resolveThread(d, incoming("o/site#1", "o/site"));
  assert.deepEqual(
    [thread.subject, thread.source, thread.thread, thread.thread_short, thread.repo, thread.change, thread.state],
    ["own-change", "fake", "o/r#1", "issue-1", "o/r", "o/site#1", "review"],
  );
  assert.equal(thread.replyTo, "issue:1", "the thread's own (the source addresses a reply in the thread's repository)");
});

test("a foreign change no project thread recorded stays foreign (and a fork's)", async () => {
  for (const extra of [{ change: "o/site#7", head: "elsewhere" }, { fork: true }]) {
    const d = deps({ "o/r#1": ISSUE, "o/site#1": { ...SIBLING, ...extra } });
    const thread = await resolveThread(d, incoming("o/site#1", "o/site"));
    assert.equal(thread.subject, "foreign-change", JSON.stringify(extra));
    assert.equal(thread.thread, "o/site#1");
  }
});

test("findAgentPull over a project's members: the mention's repository first, then the origin's; a plain thread's only its own", async () => {
  const host = fakeRepoHost();
  await host.draft({ slug: "o/r", head: BRANCH, base: "main", title: "A feature", body: "" });
  await host.draft({ slug: "o/site", head: BRANCH, base: "main", title: "A feature", body: "" });
  const d = deps({}, host);
  const at = { source: "fake", thread: "o/r#1" };
  const repo = (slug: string) => ({ slug, base: "main" }) as never;
  assert.equal((await findAgentPull(d, repo("o/site"), at))?.id, "o/site#1");
  assert.equal((await findAgentPull(d, repo("o/site"), at))?.repo, undefined, "the mention's own");
  assert.equal((await findAgentPull(d, repo("o/r"), at))?.id, "o/r#1");

  // the mention on the issue's repository with no change of its own open there: a sibling's
  const d2 = deps({}, host);
  d2.state.data.threads["fake:o/r#1"]!.changes = [{ repo: "o/site", branch: BRANCH, change: "o/site#1" }];
  d2.state.data.threads["fake:o/r#1"]!.repo = "o/x";
  const found = await findAgentPull(d2, repo("o/x"), at);
  assert.deepEqual([found?.id, found?.repo], ["o/site#1", "o/site"]);

  // an ended member's change is not looked for
  const d3 = deps({}, host);
  d3.state.data.threads["fake:o/r#1"]!.repo = "o/x";
  d3.state.data.threads["fake:o/r#1"]!.changes = [{ repo: "o/site", branch: BRANCH, change: "o/site#1", ended: { state: "merged", at: "2026-12-06T00:00:00Z" } }];
  assert.equal(await findAgentPull(d3, repo("o/x"), at), null);

  // a plain thread: only the mention's repository
  const d4 = deps({}, host);
  delete d4.state.data.threads["fake:o/r#1"]!.project;
  assert.equal(await findAgentPull(d4, repo("o/x"), at), null);
});
