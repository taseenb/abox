// An engaged thread's close (`daemon/closed.ts`): the record marked closed and followed no more
// (after a restart too; a task in review or blocked too), with nothing posted (no close notice); the
// thread's explorer stopped with it; the reopen by a listed person's `PREFIX TEXT`, the refusal for a source without
// `reopen`, a stranger's nothing. The close ends the task from the state it held (its mark taken off), a closed
// record takes no state from its channel, and one left blocked beside `closed` is ended by the prune.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents, type FakeEventsSeed } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { HostError } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions, pruneClosedThreads } from "../src/daemon/discover.js";
import { resolveThread } from "../src/daemon/threads.js";
import { StateStore, type ThreadRecord } from "../src/state.js";
import { closedCommand } from "../src/daemon/closed.js";
import { engaged } from "../src/daemon/engaged.js";
import type { Incoming } from "../src/daemon/items.js";
import type { ResolvedThread } from "../src/route.js";
import { item, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-12-18T12:00:00Z");
const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const SINCE = "2026-12-18T11:00:00.000Z";
const NOW_ISO = new Date(NOW).toISOString();

function rig(t: { after: (fn: () => void) => void }, seed: FakeEventsSeed = {}, dir = mkdtempSync(join(tmpdir(), "abox-closed-"))) {
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const a = fakeEvents({ name: "a", login: "a-bot", ...seed });
  const logged: Array<Record<string, unknown>> = [];
  const external = testExternal({
    config: { repos: [REPO], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["a:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(a),
    host: fakeRepoHost(),
    bound: () => ({ host: "a", sources: ["a"] }),
    isPaused: () => false,
    log: (line: Record<string, unknown>) => logged.push(line),
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), a, dir, logged };
}

const closeIn = (a: ReturnType<typeof fakeEvents>, thread: string): void =>
  void a.threads.set(thread, { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false });
const notices = (a: ReturnType<typeof fakeEvents>): string[] => a.replies.map((r) => r.text);

test("a done task's issue that closes gets no notice and is followed no more, after a restart too", async (t) => {
  const { d, a, dir } = rig(t);
  // an answered question's task (`done`, no change) and a merged one's (its `completed` keeps the record)
  d.state.data.threads["a:o/a#1"] = { state: "done", rounds: 0, repo: "o/a", since: SINCE };
  d.state.data.threads["a:o/a#2"] = { state: "done", rounds: 0, repo: "o/a", since: SINCE, completed: { state: "merged", change: "o/a#9", at: SINCE, commented: true } };
  d.state.save();
  await pruneClosedThreads(d, REPO);
  assert.equal(notices(a).length, 0, "open: nothing");
  closeIn(a, "o/a#1");
  closeIn(a, "o/a#2");
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(notices(a), [], "no close notice");
  assert.equal(d.state.data.threads["a:o/a#1"], undefined, "the record goes");
  const kept = d.state.data.threads["a:o/a#2"];
  assert.equal(kept?.state, "done");
  assert.equal(engaged(kept), false, "kept for its `completed` only, not engaged");

  await pruneClosedThreads(d, REPO);
  // a restart: the same state, a new agentd
  const again = rig(t, {}, dir);
  closeIn(again.a, "o/a#2");
  assert.equal(again.d.state.data.threads["a:o/a#2"]?.closed, NOW_ISO, "the restart loaded the closed record");
  await pruneClosedThreads(again.d, REPO);
  assert.equal(notices(a).length + notices(again.a).length, 0, "nothing");
  assert.deepEqual(again.a.calls.filter((c) => c.op === "open"), [], "a closed record is not asked again");
});

test("a cancelled task's thread and a pull request's thread close with no notice", async (t) => {
  const { d, a } = rig(t);
  d.state.data.threads["a:o/a#3"] = { state: "cancelled", rounds: 1, repo: "o/a", since: SINCE };
  d.state.data.threads["a:o/a#4"] = { state: "review", rounds: 1, repo: "o/a", since: SINCE, changes: [{ repo: "o/a", branch: "agent/x", change: "o/a#4" }] };
  closeIn(a, "o/a#3");
  closeIn(a, "o/a#4");
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(notices(a), []);
  assert.equal(d.state.data.threads["a:o/a#3"], undefined);
  assert.equal(d.state.data.threads["a:o/a#4"], undefined);
});

test("a repository task's issue that closes in review or blocked ends done, with no notice", async (t) => {
  const { d, a } = rig(t);
  d.state.data.threads["a:o/a#7"] = { state: "review", rounds: 1, repo: "o/a", since: SINCE, changes: [{ repo: "o/a", branch: "agent/issue-7", change: "o/a#9" }] };
  d.state.data.threads["a:o/a#8"] = { state: "blocked", rounds: 1, repo: "o/a", since: SINCE };
  d.state.save();
  closeIn(a, "o/a#7");
  closeIn(a, "o/a#8");
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(notices(a), [], "no close notice");
  for (const thread of ["o/a#7", "o/a#8"]) {
    assert.deepEqual(a.statuses.filter((s) => s.thread === thread).map((s) => s.state), ["done"], thread);
    assert.equal(d.state.data.threads[`a:${thread}`], undefined, `${thread}: the record goes`);
  }
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(notices(a), []);
});

test("a closed thread's queued question is dropped with it, with no reply", async (t) => {
  const { d, a } = rig(t);
  d.state.data.threads["a:o/a#5"] = {
    state: "done", rounds: 0, repo: "o/a", since: SINCE,
    explore: { state: "queued", repo: "o/a", asked: [{ by: "alice", at: SINCE, text: "Why?", item: "i1", reply_to: "issue:5" }], at: SINCE, attempts: 0 },
  };
  closeIn(a, "o/a#5");
  await pruneClosedThreads(d, REPO);
  assert.equal(d.state.data.threads["a:o/a#5"], undefined);
  assert.deepEqual(notices(a), []);
});

function closedThread(subject: ResolvedThread["subject"] = "thread"): ResolvedThread {
  return { source: "a", repo: "o/a", thread: "o/a#6", thread_short: "issue-6", title: "", url: "", subject, open: false, state: "idle", change: null, replyTo: "issue:6" };
}

function said(text: string, reserved: Incoming["reserved"] = null): Incoming {
  const one = item("o/a", 6, 60, text);
  return {
    item: { ...one, source: "a" } as unknown as Incoming["item"], comment: { person: { id: "alice", name: "alice" }, repo: "o/a", at: one.at, ref: "60" },
    message: text, reserved,
  } as unknown as Incoming;
}

test("a listed person's PREFIX TEXT on a closed issue reopens it; a verb, a pull request, no reopen or a failed one are refused", async (t) => {
  const { d, a } = rig(t);
  closeIn(a, "o/a#6");
  const thread = closedThread();
  assert.equal(await closedCommand(d, said("add a test"), thread), null, "reopened: the caller goes on as on an idle thread");
  assert.equal(thread.open, true);
  assert.equal(a.threads.get("o/a#6")?.open, true);
  assert.deepEqual(a.calls.filter((c) => c.op === "reopen").map((c) => c.arg), [{ thread: "o/a#6" }]);

  const refusals = (): string[] => a.replies.map((r) => r.text);
  await closedCommand(d, said("stop", "stop"), closedThread());
  await closedCommand(d, said("add a test"), closedThread("own-change"));
  assert.equal(refusals().filter((text) => /This is closed \(or its .* was merged\), so nothing will happen\./.test(text)).length, 2, "the old answer");
  assert.equal(a.calls.filter((c) => c.op === "reopen").length, 1, "never reopened");

  a.reopen = async () => {
    throw new HostError("refused", "Resource not accessible by integration");
  };
  assert.notEqual(await closedCommand(d, said("add a test"), closedThread()), null);
  assert.match(refusals().at(-1)!, /This is closed\. Reopen it, then comment again\./);

  const chat = rig(t, { reopen: false });
  assert.notEqual(await closedCommand(chat.d, said("add a test"), closedThread()), null);
  assert.match(chat.a.replies.at(-1)!.text, /This is closed\. Reopen it, then comment again\./);
});

test("a stranger's PREFIX TEXT on a closed issue reopens nothing", async (t) => {
  const { d, a } = rig(t);
  closeIn(a, "o/a#1");
  a.push({ ...item("o/a", 1, 7, "/abox add a test", { person: { id: "m", name: "mallory" } }), source: "a" });
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(a.calls.filter((c) => c.op === "reopen"), []);
  assert.equal(a.threads.get("o/a#1")?.open, false);
});

/** A task whose change closed unmerged (blocked, its `completed` keeps the record) on an issue labelled blocked. */
function blockedOnClosed(d: Deps, a: ReturnType<typeof fakeEvents>, record: Partial<ThreadRecord> = {}): void {
  const completed = { state: "closed" as const, change: "o/a#13", at: SINCE, commented: true };
  d.state.data.threads["a:o/a#12"] = { state: "blocked", rounds: 0, repo: "o/a", since: SINCE, completed, ...record };
  a.threads.set("o/a#12", { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false, shown: "blocked" });
}

function on12(text: string): Incoming {
  const one = item("o/a", 12, 120, text);
  return { item: { ...one, source: "a" }, comment: { person: { id: "alice", name: "alice" }, repo: "o/a", at: one.at, ref: "120" }, message: text, reserved: null } as unknown as Incoming;
}

test("a blocked task's issue that closes ends done from blocked, so the source takes its mark off", async (t) => {
  const { d, a, logged } = rig(t);
  blockedOnClosed(d, a);
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(a.statuses.filter((s) => s.thread === "o/a#12"), [{ thread: "o/a#12", state: "done", from: "blocked" }], "not `from: working`");
  assert.equal(d.state.data.threads["a:o/a#12"]?.state, "done");
  assert.equal(logged.some((line) => line.msg === "a task's change is not in its table"), false, "the table has the close");
});

test("an item on a closed task's thread whose channel still shows its old state adopts nothing", async (t) => {
  const { d, a, logged } = rig(t);
  blockedOnClosed(d, a);
  await pruneClosedThreads(d, REPO);
  // a plain message read before the close, passed after the prune: the channel still shows `blocked`
  await resolveThread(d, on12("closing this"));
  d.state.save();
  const record = new StateStore(join(d.paths.stateDir, "state.json")).load().threads["a:o/a#12"];
  assert.equal(record?.state, "done", "not blocked beside `closed` (a record no prune asks again)");
  assert.equal(record?.closed, NOW_ISO);
  assert.equal(logged.some((line) => line.msg === "the thread's state as its channel shows it is taken as the admin's"), false);
});

test("a record left blocked beside `closed` ends as the prune ends a closed thread", async (t) => {
  const { d, a } = rig(t);
  blockedOnClosed(d, a, { closed: SINCE });
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(a.statuses.filter((s) => s.thread === "o/a#12").map((s) => [s.state, s.from]), [["done", "blocked"]]);
  const record = d.state.data.threads["a:o/a#12"];
  assert.equal(record?.state, "done");
  assert.equal(record?.completed?.change, "o/a#13", "kept for its `completed`");
  assert.equal(engaged(record), false);
  await pruneClosedThreads(d, REPO);
  assert.equal(a.calls.filter((c) => c.op === "open").length, 1, "asked once: it is done now");
});
