/**
 * The thread state (daemon/threads.ts): every change of a thread's state is sent to its source once, with the body the
 * source shows it from; a change from a state to itself sends nothing; a failed send is tolerated; the channel's own
 * state is taken without sending; the followed threads keep the order they were followed in.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { HostError, type TaskState } from "../src/contracts.js";
import type { TaskEvent } from "../src/task.js";
import type { Deps } from "../src/daemon/deps.js";
import { adopt, dropThread, resolveThread, followedThreads, noteChange, noteClaim, noteCompleted, restOf, setState, threadOfChange, type StateChange } from "../src/daemon/threads.js";
import { emptyState, type ThreadRecord } from "../src/state.js";

function deps(failure?: unknown) {
  const events = fakeEvents();
  if (failure) events.status = async () => Promise.reject(failure);
  const logs: Array<Record<string, unknown>> = [];
  const noted: string[] = [];
  const d = {
    sources: () => new Map([[events.name, events]]),
    state: { data: emptyState(), save: () => {} },
    backoff: { noteHostFailure: (scope: string, error: unknown) => (noted.push(scope), error instanceof HostError && error.kind === "rate") },
    log: (event: Record<string, unknown>) => void logs.push(event),
  } as unknown as Deps;
  return { d, events, logs, noted };
}

const T = "o/r#1";
/** A thread of the fake source (its name: "fake"), with the repository its runs work in. */
const at = (thread: string) => ({ source: "fake", thread, repo: "o/r" });
const TT = at(T);

/**
 * The core's transitions, each code path's (the static list beside the `setState` call sites): the thread
 * before, the event, the change, the body sent, the thread after. Each is in the task table (`task.ts`): none warns.
 */
const TABLE: Array<[string, TaskState | null, TaskEvent, TaskState, StateChange, Record<string, unknown>, Partial<ThreadRecord>]> = [
  // triage.ts: the claim, its start taken back, its question, its answer
  ["a claim starts", null, "claim", "working", { from: null, run_id: "r1" }, { state: "working", run_id: "r1" }, { state: "working", run_id: "r1" }],
  ["a retry starts (its block stays)", "blocked", "retry", "working", { from: null, run_id: "r1" }, { state: "working", run_id: "r1" }, { state: "working", run_id: "r1" }],
  ["a re-triage starts", "waiting", "answer", "working", { from: "waiting", run_id: "r1" }, { state: "working", run_id: "r1", from: "waiting" }, { state: "working" }],
  ["a queued start begins", "queued", "start", "working", { from: null, run_id: "r1" }, { state: "working", run_id: "r1" }, { state: "working" }],
  ["a claim's start taken back", "working", "release", "idle", { from: "working", undo: true }, { state: "idle", from: "working", undo: true }, { state: "idle" }],
  ["a retry's start taken back", "working", "release", "blocked", { from: "working", undo: true }, { state: "blocked", from: "working", undo: true }, { state: "blocked" }],
  ["triage asks", "working", "wait", "waiting", { from: "working", run_id: "r1" }, { state: "waiting", run_id: "r1", from: "working" }, { state: "waiting", on: "answers" }],
  ["triage answers", "working", "done", "done", { from: "working" }, { state: "done", from: "working" }, { state: "done" }],
  // control-start.ts and control-retry.ts: a retry admitted (of a blocked or a cancelled task); a review
  // with no change left; control-stop.ts: a release of the questions
  ["a retry's run is admitted", "working", "retry", "working", { from: "blocked", run_id: "r1" }, { state: "working", run_id: "r1", from: "blocked" }, { state: "working" }],
  ["a cancelled task's retry is admitted", "working", "retry", "working", { from: "cancelled", run_id: "r1" }, { state: "working", run_id: "r1", from: "cancelled" }, { state: "working" }],
  ["the thread's own state by default", "review", "release", "idle", {}, { state: "idle", from: "review" }, { state: "idle" }],
  ["the questions released", "waiting", "stop", "cancelled", { from: "waiting" }, { state: "cancelled", from: "waiting" }, { state: "cancelled", on: undefined }],
  // queue.ts: a start that waits, an unqueue, a dropped entry
  ["a start waits for a slot", "review", "queue", "queued", {}, { state: "queued", from: "review" }, { state: "queued", queued_from: "review" }],
  ["an unqueue goes back", "queued", "stop", "idle", {}, { state: "idle", from: "queued" }, { state: "idle", queued_from: undefined }],
  // correction.ts, deliver.ts, contexts.ts: a correction starts, a delivery, a change ended that waits for its members
  ["a correction starts", "review", "correct", "working", { from: null, run_id: "r1" }, { state: "working", run_id: "r1" }, { state: "working" }],
  ["a delivery", "working", "deliver", "review", { from: "working" }, { state: "review", from: "working" }, { state: "review" }],
  // outcome.ts: a block, a released claim
  ["a block (a correction not yet admitted is the run's too)", "review", "block", "blocked", { from: "working" }, { state: "blocked", from: "working" }, { state: "blocked" }],
  ["a released claim goes back to the queue", "working", "release", "queued", { from: "working", undo: true }, { state: "queued", from: "working", undo: true }, { state: "queued" }],
  // finish.ts and discover.ts: the change merged or closed, the issue closed
  ["the change merged", "review", "merged", "done", { from: "review" }, { state: "done", from: "review" }, { state: "done" }],
  ["the change closed on a blocked thread", "blocked", "closed", "blocked", { from: "review" }, { state: "blocked", from: "review" }, { state: "blocked" }],
  ["the issue closed", "working", "done", "done", { from: "working" }, { state: "done", from: "working" }, { state: "done" }],
  // recovery.ts: a run gone
  ["a recovered thread whose run is gone", "working", "recover", "blocked", { from: "working" }, { state: "blocked", from: "working" }, { state: "blocked" }],
];

test("each transition sends its status once, with its body, and leaves the thread in its state", async () => {
  for (const [what, before, event, state, change, body, after] of TABLE) {
    const { d, events, logs } = deps();
    if (before) d.state.data.threads[`fake:${T}`] = { state: before, rounds: 1, ...(before === "working" ? { run_id: "r0" } : {}) };
    await setState(d, TT, event, state, change);
    assert.deepEqual(events.statuses, [{ thread: T, ...body }], what);
    assert.deepEqual(logs, [], `${what}: in the task table`);
    const record = d.state.data.threads[`fake:${T}`];
    for (const [field, value] of Object.entries(after)) assert.deepEqual(record?.[field as keyof ThreadRecord], value, `${what}: ${field}`);
    if (state !== "working") assert.equal(record?.run_id, undefined, `${what}: no run holds it`);
  }
});

test("a change from a state to itself sends nothing", async () => {
  const { d, events } = deps();
  d.state.data.threads[`fake:${T}`] = { state: "review", rounds: 1 };
  await setState(d, TT, "deliver", "review");
  await setState(d, TT, "block", "blocked", { from: "blocked" });
  assert.deepEqual(events.statuses, []);
  assert.equal(d.state.data.threads[`fake:${T}`]?.state, "review");
});

test("a failed send is tolerated: a back-off noted (scope label update) or a warning, the state kept", async () => {
  const rate = deps(new HostError("rate", "API rate limit exceeded"));
  await setState(rate.d, TT, "block", "blocked", { from: "working" });
  assert.deepEqual(rate.noted, ["label update"]);
  assert.deepEqual(rate.logs, [], "a back-off says it itself");
  assert.equal(rate.d.state.data.threads[`fake:${T}`]?.state, "blocked");
  const other = deps(new HostError("transient", "HTTP 502"));
  await setState(other.d, TT, "deliver", "review", { from: "working" });
  assert.deepEqual(other.logs.map((line) => [line.level, line.msg, line.state]), [["warn", "could not show the thread's state", "review"]]);
});

test("the channel's own state is taken without sending anything", () => {
  const { d, events } = deps();
  d.state.data.threads[`fake:${T}`] = { state: "working", run_id: "r0", rounds: 1 };
  adopt(d, TT, "blocked");
  const { since, ...record } = d.state.data.threads[`fake:${T}`]!;
  assert.deepEqual(record, { state: "blocked", rounds: 1, repo: "o/r" }, "its repository recorded");
  assert.ok(since, "since when");
  assert.deepEqual(events.statuses, []);
  // a hand's waiting waits on answers
  adopt(d, TT, "waiting");
  assert.equal(d.state.data.threads[`fake:${T}`]?.on, "answers");
});

test("a change the task table does not have is logged and still made", async () => {
  const { d, events, logs } = deps();
  d.state.data.threads[`fake:${T}`] = { state: "done", rounds: 1 };
  await setState(d, TT, "deliver", "review");
  assert.equal(d.state.data.threads[`fake:${T}`]?.state, "review");
  assert.equal(events.statuses.length, 1);
  assert.deepEqual(logs.map((line) => [line.msg, line.from, line.event, line.state]), [["a task's change is not in its table", "done", "deliver", "review"]]);
});

test("where a start that does not begin goes back to: the thread's own state, a working one's is idle", () => {
  const { d } = deps();
  assert.equal(restOf(d, TT), "idle");
  d.state.data.threads[`fake:${T}`] = { state: "blocked", rounds: 1 };
  assert.equal(restOf(d, TT), "blocked");
  d.state.data.threads[`fake:${T}`] = { state: "working", rounds: 1 };
  assert.equal(restOf(d, TT), "idle");
});

test("the followed threads: a claim or a change follows, a drop forgets (a change's end stays), a new claim goes last", () => {
  const { d } = deps();
  const threads = (): string[] => followedThreads(d, "o/r").map((ref) => ref.thread);
  noteClaim(d, at("o/r#1"), 1, "agent/issue-1-a");
  noteChange(d, at("o/r#2"), "o/r#20", "agent/issue-2-b");
  adopt(d, at("o/r#3"), "review");
  assert.deepEqual(threads(), ["o/r#1", "o/r#2"], "an adopted state alone is not followed");
  assert.deepEqual(followedThreads(d, "o/s"), [], "another repository's threads are not this one's");
  assert.deepEqual(d.state.data.threads["fake:o/r#1"]?.changes, [{ repo: "o/r", branch: "agent/issue-1-a" }], "a claim records its run's branch");
  noteCompleted(d, at("o/r#1"), { state: "closed", change: "o/r#10", at: "2026-11-22T10:00:00.000Z" });
  dropThread(d, at("o/r#1"));
  assert.deepEqual(d.state.data.threads["fake:o/r#1"], { state: "idle", rounds: 0, repo: "o/r", unit: { name: "o/r", layout: "flat" }, completed: { state: "closed", change: "o/r#10", at: "2026-11-22T10:00:00.000Z" } });
  dropThread(d, at("o/r#2"));
  assert.equal(d.state.data.threads["fake:o/r#2"], undefined, "nothing to remember: gone");
  noteClaim(d, at("o/r#3"), 1, "agent/issue-3-c");
  noteClaim(d, at("o/r#1"), 2, "agent/issue-1-a");
  assert.deepEqual(threads(), ["o/r#3", "o/r#1"], "followed again: last");
  noteChange(d, at("o/r#1"), "o/r#11", "agent/issue-1-a");
  noteClaim(d, at("o/r#1"), 1, "agent/issue-1-a");
  assert.deepEqual(d.state.data.threads["fake:o/r#1"]?.changes, [{ repo: "o/r", branch: "agent/issue-1-a" }], "a claim's triage forgets the previous run's change");
});

test("a change's thread: by the branch or the change the core recorded, else the host's word", () => {
  const { d } = deps();
  noteClaim(d, at("o/r#1"), 1, "agent/issue-1-a");
  noteChange(d, at("o/r#2"), "o/r#20", "agent/issue-2-b");
  noteCompleted(d, at("o/r#3"), { state: "merged", change: "o/r#30", at: "2026-11-22T10:00:00.000Z" });
  const of = (change: { id: string; head: string; thread?: string }) => threadOfChange(d, "fake", change)?.thread ?? null;
  assert.equal(of({ id: "o/r#10", head: "agent/issue-1-a" }), "o/r#1", "its recorded branch");
  assert.equal(of({ id: "o/r#20", head: "renamed" }), "o/r#2", "its recorded change");
  assert.equal(of({ id: "o/r#30", head: "x" }), "o/r#3", "its ended change");
  assert.equal(of({ id: "o/r#40", head: "y", thread: "o/r#4" }), "o/r#4", "the host's word for a thread the core never followed");
  assert.equal(of({ id: "o/r#50", head: "z" }), null, "none: not the agent's");
  assert.equal(threadOfChange(d, "other", { id: "o/r#10", head: "agent/issue-1-a" }), null, "another source's records are not looked at");
});

test("an item on a change another source recorded is that thread's only on the recorded branch, never a fork's", async () => {
  const pull = { title: "t", body: "", url: "u", author: "x", labels: [], comments: [], open: true, number: 5, change: "o/r#5", foreign: true, reply_to: "pull:5", thread: "o/r#5" };
  const cases: Array<[string, Record<string, unknown>, boolean]> = [
    ["the recorded branch", { head: "abox/chat-1" }, true],
    ["a fork's change on the same branch name", { head: "abox/chat-1", fork: true }, false],
    ["another branch", { head: "elsewhere" }, false],
    ["no head given", {}, false],
  ];
  for (const [what, extra, routed] of cases) {
    const a = fakeEvents({ name: "a", threads: { "chat-1": { title: "c", body: "", url: "", author: "", labels: [], comments: [], open: true } } });
    const b = fakeEvents({ name: "b", threads: { "o/r#5": { ...pull, ...extra } } });
    const d = {
      sources: () => new Map([["a", a], ["b", b]]),
      state: { data: emptyState(), save: () => {} },
      store: { forThread: () => null },
      log: () => {},
    } as unknown as Deps;
    d.state.data.threads["a:chat-1"] = { state: "review", rounds: 1, changes: [{ repo: "o/r", branch: "abox/chat-1", change: "o/r#5" }] };
    const comment = { kind: "issue", repo: "o/r", number: 5, id: 1, author: "bob", body: "/abox fix", url: "" };
    const incoming = { item: { source: "b", thread: "o/r#5", repo: "o/r" }, comment, message: "fix", reserved: null } as never;
    const thread = await resolveThread(d, incoming);
    assert.equal(thread.thread === "chat-1" && thread.source === "a", routed, `${what}: ${JSON.stringify(thread)}`);
  }
});

test("an earlier task's change that waited for its push is forgotten by the next task, so no later go pushes it", () => {
  const push = { at: "2026-12-27T10:00:00.000Z" } as never;
  const { d } = deps();
  adopt(d, TT, "waiting");
  const record = (): ThreadRecord => d.state.data.threads[`fake:${T}`]!;
  record().push = push;
  adopt(d, TT, "waiting");
  assert.equal(record().push, push, "the same wait keeps it");
  adopt(d, TT, "idle");
  assert.equal(record().push, undefined, "the mark taken away by hand");
  record().push = push;
  noteClaim(d, TT, 1, "agent/issue-1");
  assert.equal(record().push, undefined, "a new claim");
});
