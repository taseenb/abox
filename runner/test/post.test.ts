/**
 * The one posting function: the text it posts (redacted, the footer, the marker last), its failure, and the rules of a
 * stale reply, each stale and not, read from memory right before the post.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { eventsOf } from "../src/daemon/items.js";
import { throttled } from "../src/daemon/intents-split.js";
import { post, STALE, type PostSpec } from "../src/daemon/post.js";
import type { ResolvedThread } from "../src/route.js";
import { staleWhy } from "../src/daemon/stale.js";
import type { PendingMention, ThreadRecord } from "../src/state.js";
import { KEY, rig, SECRET, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1", repo: "o/a" };
type Sent = { thread: string; text: string; run_id?: string; reply_to?: string };
const sent = (r: Rig): Sent[] => (eventsOf(r.d, "fake") as unknown as { replies: Sent[] }).replies;
const record = (r: Rig, fields: Partial<ThreadRecord>): void => {
  r.d.state.data.threads[KEY] = { state: "working", rounds: 1, repo: "o/a", ...fields } as ThreadRecord;
};
const holding = (r: Rig, ...verbs: Array<"go" | "stop" | "resume" | "pause" | "status" | null>): void => {
  r.d.discovery.held = new Map([[KEY, verbs]]);
};

test("post redacts the body, appends the footer and the marker last, and passes the run, the target and the mention", async (t) => {
  const r = rig(t);
  const spec: PostSpec = { kind: "answer", run: { run_id: "20261218T110000000Z-oa1", cost_usd: 0.5, own: true }, once: "<!-- m -->", replyTo: "c:1", mention: "alice" };
  const id = await post(r.d, AT, `the key is ${SECRET}`, spec);
  assert.notEqual(id, null);
  const [one] = sent(r);
  assert.equal(one!.thread, "o/a#1");
  assert.doesNotMatch(one!.text, new RegExp(SECRET));
  assert.match(one!.text, /\n\n<sub>abox · answer · \$0\.50 · run 000Z-oa1<\/sub>\n\n<!-- m -->$/u);
  // the fake source writes the mention at the start, as GitHub's does
  assert.match(one!.text, /^@alice the key is /u);
  assert.deepEqual([one!.run_id, one!.reply_to], ["20261218T110000000Z-oa1", "c:1"]);
});

test("post with no footer goes on another thread; a failure returns null, or throws when the caller handles it", async (t) => {
  const r = rig(t);
  await post(r.d, AT, "the summary", { kind: null, on: "o/a#2", runId: "run1" });
  assert.deepEqual([sent(r)[0]!.thread, sent(r)[0]!.text, sent(r)[0]!.run_id], ["o/a#2", "the summary", "run1"]);
  const source = eventsOf(r.d, "fake") as unknown as { reply: () => Promise<never> };
  source.reply = async () => {
    throw new Error("boom");
  };
  assert.equal(await post(r.d, AT, "x", { kind: "reply" }), null);
  await assert.rejects(post(r.d, AT, "x", { kind: "reply", raise: true }), /boom/);
});

test("a stale reply is not posted, answers as posted, and the log says so", async (t) => {
  const r = rig(t);
  record(r, {});
  const logs: Array<Record<string, unknown>> = [];
  const log = r.d.log;
  r.d.log = (entry) => {
    logs.push(entry as Record<string, unknown>);
    log(entry);
  };
  assert.equal(await post(r.d, AT, "Comment `/abox` to start.", { kind: "hint", stale: "hint" }), STALE, "settled, and told apart from a post");
  assert.equal(sent(r).length, 0);
  assert.ok(logs.some((entry) => entry.msg === "a reply was not posted: the thread moved on" && entry.kind === "hint" && entry.rule === "hint"));
});

test("a Did you mean dropped as stale answers but leaves the hour free: the next one is posted", async (t) => {
  const r = rig(t);
  record(r, { state: "working" });
  const thread = AT as unknown as ResolvedThread;
  const stop = { suggest: ["stop"], from: "working" as const };
  holding(r, "stop");
  assert.equal(await throttled(r.d, thread, "suggested", AT, "Did you mean `/abox stop`?", stop), true, "answered");
  assert.equal(sent(r).length, 0, "nothing posted");
  assert.equal(r.d.state.data.threads[KEY]?.suggested, undefined, "the hour not stamped");
  r.d.discovery.held = undefined;
  assert.equal(await throttled(r.d, thread, "suggested", AT, "Did you mean `/abox stop`?", stop), true);
  assert.equal(sent(r).length, 1, "the next one is posted");
  assert.ok(r.d.state.data.threads[KEY]?.suggested, "and stamps the hour");
  assert.equal(await throttled(r.d, thread, "suggested", AT, "Did you mean `/abox stop`?", stop), false, "once an hour");
});

test("the hint: stale once the thread has a record or a command is held", (t) => {
  const r = rig(t);
  assert.equal(staleWhy(r.d, AT, "hint"), null);
  holding(r, null);
  assert.equal(staleWhy(r.d, AT, "hint"), "hint");
  r.d.discovery.held = undefined;
  r.d.state.data.mentions.pending.push({ source: "fake", thread: "o/a#1", repo: "o/a", item_thread: "o/a#1", queued_at: "2026-12-18T12:00:00.000Z", item: "i", author: "alice", message: "/abox" } as PendingMention);
  assert.equal(staleWhy(r.d, AT, "hint"), "hint");
  r.d.state.data.mentions.pending.length = 0;
  record(r, {});
  assert.equal(staleWhy(r.d, AT, "hint"), "hint");
});

test("Did you mean go: stale once a go is held, or the task no longer waits for approval or answers", (t) => {
  const r = rig(t);
  const go = { suggest: ["go"], from: "waiting" as const };
  record(r, { state: "waiting", on: "approval" });
  assert.equal(staleWhy(r.d, AT, go), null);
  record(r, { state: "waiting" });
  assert.equal(staleWhy(r.d, AT, go), null);
  holding(r, "go");
  assert.equal(staleWhy(r.d, AT, go), "suggest");
  r.d.discovery.held = undefined;
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, go), "suggest", "a go went first meanwhile");
  assert.equal(staleWhy(r.d, AT, { suggest: ["go"], from: "working" }), null, "read on the working run, it stands");
});

test("another Did you mean: stale once its verb is held, or the task moved on to a state that no longer takes it", (t) => {
  const r = rig(t);
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, { suggest: ["stop"], from: "working" }), null);
  holding(r, "stop");
  assert.equal(staleWhy(r.d, AT, { suggest: ["stop"], from: "working" }), "suggest");
  r.d.discovery.held = undefined;
  record(r, { state: "blocked" });
  assert.equal(staleWhy(r.d, AT, { suggest: ["retry"], from: "blocked" }), null);
  record(r, { state: "done" });
  assert.equal(staleWhy(r.d, AT, { suggest: ["retry"], from: "blocked" }), "suggest");
  record(r, { state: "paused" });
  assert.equal(staleWhy(r.d, AT, { suggest: ["stop"], from: "working" }), null, "the new state takes it too");
});

test("Did you mean retry: stale once an /abox TEXT waits in the blocked task's inbox, never for a plain message there", (t) => {
  const r = rig(t);
  const retry = { suggest: ["retry"], from: "blocked" as const };
  const message = { by: "alice", at: "2026-12-18T12:00:00.000Z", text: "try again", item: "c:2", reply_to: "c:2", got: "2026-12-18T12:00:00.000Z" };
  record(r, { state: "blocked", inbox: [message] });
  assert.equal(staleWhy(r.d, AT, retry), null, "a plain message in the inbox is no command");
  record(r, { state: "blocked", inbox: [{ ...message, command: true }] });
  assert.equal(staleWhy(r.d, AT, retry), "suggest", "the inbox's /abox TEXT is a retry on blocked");
});

test("the budget wait: stale once a resume is held, or the task no longer waits on its budget", (t) => {
  const r = rig(t);
  record(r, { state: "waiting", on: "budget" });
  assert.equal(staleWhy(r.d, AT, "budget"), null);
  holding(r, "resume");
  assert.equal(staleWhy(r.d, AT, "budget"), "budget");
  r.d.discovery.held = undefined;
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, "budget"), "budget");
  // still waiting, now on a held change to a decision (confirmwait's holdNow): no longer on its budget
  const confirm = { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: "2026-12-18T12:00:00.000Z", from: "working", text: "x" };
  record(r, { state: "waiting", on: "confirm", confirm } as Partial<ThreadRecord>);
  assert.equal(staleWhy(r.d, AT, "budget"), "budget", "waiting on a confirmation, not on the budget");
});

test("which question: stale once the round has no open question", (t) => {
  const r = rig(t);
  record(r, { state: "waiting", round: { n: 1, open: [2], at: "2026-12-18T12:00:00.000Z", by: "lead" } } as Partial<ThreadRecord>);
  assert.equal(staleWhy(r.d, AT, "round"), null);
  record(r, { state: "waiting", round: { n: 1, open: [], at: "2026-12-18T12:00:00.000Z", by: "lead" } } as Partial<ThreadRecord>);
  assert.equal(staleWhy(r.d, AT, "round"), "round");
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, "round"), "round");
});

test("a confirmation: stale once the task no longer waits on it", (t) => {
  const r = rig(t);
  const confirm = { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: "2026-12-18T12:00:00.000Z", from: "working", text: "x" };
  record(r, { state: "waiting", on: "confirm", confirm } as Partial<ThreadRecord>);
  assert.equal(staleWhy(r.d, AT, "confirm"), null);
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, "confirm"), "confirm");
});

test("a refusal: stale once a later command the state takes is held", (t) => {
  const r = rig(t);
  record(r, { state: "working" });
  assert.equal(staleWhy(r.d, AT, "refusal"), null);
  holding(r, "resume");
  assert.equal(staleWhy(r.d, AT, "refusal"), null, "a verb the state refuses too");
  holding(r, "stop");
  assert.equal(staleWhy(r.d, AT, "refusal"), "refusal");
  holding(r, null);
  assert.equal(staleWhy(r.d, AT, "refusal"), "refusal", "a plain command is a message the working task takes");
  r.d.discovery.held = undefined;
  r.d.state.data.mentions.pending.push({ source: "fake", thread: "o/a#1", repo: "o/a", item_thread: "o/a#1", queued_at: "2026-12-18T12:00:00.000Z", item: "i", author: "alice", message: "/abox" } as PendingMention);
  assert.equal(staleWhy(r.d, AT, "refusal"), null, "the queue's entry came before (its own start refused)");
  // status is taken in every state, a blocked task's too (it lists none of it)
  record(r, { state: "blocked" });
  holding(r, "status");
  assert.equal(staleWhy(r.d, AT, "refusal"), "refusal", "a later status on a blocked task");
});
