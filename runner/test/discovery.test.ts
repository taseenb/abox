// The core's reading of a thread: a source's routing context mapped to the thread routing reads (daemon/items.ts
// threadOf), the shown state against the core's, and the routing target. GitHub's polling and its contexts are
// extensions/github/test/poll-context.test.ts.
import { test } from "node:test";
import assert from "node:assert/strict";

import type { ThreadContext } from "../src/contracts.js";
import { adoptedState as routedState } from "../src/task.js";
import { threadOf } from "../src/daemon/items.js";

test("routing reads the shown state when it differs from the core's, the core's while a run is here or none is shown", () => {
  assert.equal(routedState("blocked", "idle", false), "idle", "a removed block");
  assert.equal(routedState("idle", "review", false), "review", "an added review label");
  assert.equal(routedState("review", "review", false), "review");
  for (const own of ["idle", "done", "cancelled"] as const) assert.equal(routedState(own, "idle", false), own, `${own} shows no mark`);
  assert.equal(routedState("blocked", undefined, false), "blocked", "a source with no channel state");
  assert.equal(routedState("working", "idle", true), "working", "a run in flight here");
});

/** A source's routing context for thread o/r#N (no comments asked), as trigger@1 gives it. */
function context(fields: Partial<ThreadContext>): ThreadContext {
  return { title: "Add a feature", body: "", url: "", author: "", labels: [], comments: [], open: true, ...fields };
}

/** The item's own fields, as an item on o/r#N gives them. */
const itemOn = (n: number, reply = "issue") => ({
  source: "github", repo: "o/r", thread: `o/r#${n}`, thread_short: `issue-${n}`, reply_to: `${reply}:${n}`,
});

test("a thread's context maps to the thread routing reads: its number, title, shown mark and reply", () => {
  assert.deepEqual(threadOf(itemOn(4), context({ number: 4, reply_to: "issue:4", thread: "o/r#4", thread_short: "issue-4", shown: "waiting" })), {
    source: "github", repo: "o/r", thread: "o/r#4", thread_short: "issue-4", number: 4, title: "Add a feature", url: "", subject: "thread",
    open: true, state: "waiting", change: null, replyTo: "issue:4",
  });
});

test("a context naming the agent's change is the change's thread: its canonical thread, the change, the reply the context's", () => {
  const resolved = threadOf(itemOn(101, "pull"), context({ number: 4, change: "o/r#101", reply_to: "pull:101", thread: "o/r#4", thread_short: "issue-4", shown: "review" }));
  assert.deepEqual([resolved.subject, resolved.number, resolved.change, resolved.thread, resolved.thread_short, resolved.state, resolved.replyTo],
    ["own-change", 4, "o/r#101", "o/r#4", "issue-4", "review", "pull:101"]);
  assert.equal(threadOf(itemOn(101, "pull"), context({ change: "o/r#101", open: false })).open, false, "a closed thread through its open change");
});

test("a foreign context is a foreign change whatever its mark; a fork's names no change", () => {
  const foreign = threadOf(itemOn(101, "pull"), context({ number: 101, change: "o/r#101", foreign: true, shown: "review" }));
  assert.deepEqual([foreign.subject, foreign.change, foreign.thread, foreign.state], ["foreign-change", "o/r#101", "o/r#101", "idle"]);
  const fork = threadOf(itemOn(101, "pull"), context({ number: 101, foreign: true, fork: true }));
  assert.deepEqual([fork.subject, fork.change], ["foreign-change", null]);
});

test("a context with no thread or reply of its own keeps the item's", () => {
  const resolved = threadOf(itemOn(7), context({}));
  assert.deepEqual([resolved.thread, resolved.thread_short, resolved.replyTo, resolved.state, "number" in resolved], ["o/r#7", "issue-7", "issue:7", "idle", false]);
});





