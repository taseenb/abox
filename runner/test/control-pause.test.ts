/**
 * Pause and resume: a pause on a build's lead asks it to hand off (an idle lead prompted), stores the
 * handoff at its idle and ends the run with its work kept, the task `paused`; no handoff in 10 minutes: interrupted and a
 * handoff of reason `none` stored; a pause in a step waits for its end; a queued or a waiting task pauses at once; every
 * other state refuses with the verb that applies; a resume refused where the task is not paused; the direction above the
 * handoff; a reloaded state keeps the task paused. On the rotation rig (`rotate-rig.ts`).
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { pauseOn, resumeFromBox, directionOf } from "../src/daemon/control-pause.js";
import { readHandoff } from "../src/daemon/handoffs.js";
import { NONE_NEXT, notPausedText, PAUSE_PROMPT } from "../src/daemon/pause.js";
import { buildHandoffPrompt, sessionBlockEnd } from "../src/run/handoff-prompt.js";
import type { ThreadRecord } from "../src/state.js";
import { validateThreads } from "../src/state-threads.js";
import type { TaskState } from "../src/task.js";
import { sessionAt } from "./harness-fixtures.js";
import { building, HANDOFF, idleLead, KEY, pollAt, rig, RUN, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1" };

/** The lead in a turn (busy), its context below the point. */
function busyLead(r: Rig): void {
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }, { outcome: null, context: { tokens: 10_000, window: 1_000_000 }, handoff: null }));
}

test("a pause on a working build asks its lead to hand off; at its idle the handoff is stored and the run ends paused", async (t) => {
  const r = rig(t);
  building(r);
  busyLead(r);
  const answer = await pauseOn(r.d, AT, "working", "alice");
  assert.deepEqual(answer, { answer: "accepted", why: "The task pauses after it hands off." });
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_run", ask: "pause" }]);
  assert.equal(r.h.prompts.length, 0, "a busy lead gets the reminder after its next tool call, not a prompt");
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, "pause");
  // again: answered, nothing asked twice
  assert.equal((await pauseOn(r.d, AT, "working", "bob")).why, "A pause was asked already. The task pauses after it hands off.");

  // the lead hands off below its point and ends its turn: no session opened, the run ends paused
  idleLead(r, 20_000, HANDOFF);
  const run = await pollAt(r, "12:01:00");
  assert.equal(run, null);
  assert.equal(r.h.created.length, 0, "a pause opens no session");
  const record = r.d.state.data.threads[KEY];
  assert.equal(record?.state, "paused");
  assert.deepEqual([record?.paused?.by, record?.paused?.reason], ["alice", "person"]);
  assert.equal(readHandoff(r.d, AT)?.reason, "pause");
  assert.equal(readHandoff(r.d, AT)?.fields.goal, HANDOFF.goal);
  const line = r.ledger.find((event) => event.stage === "paused");
  assert.equal(line?.reason, "person");
  // who paused it is the pause's reply, in one line with its verbs (no status on the thread); the reply's mention
  // names the person, so the line does not
  assert.match(r.io.events.replies.at(-1)?.text ?? "", /^@alice Paused\. The work and the handoff are kept\. `\/abox resume` continues it, `\/abox stop` ends it\.\n\n<sub>abox · reply/);
});

test("an idle lead is prompted with the reminder's words", async (t) => {
  const r = rig(t);
  building(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens: 10_000, window: 1_000_000 }, handoff: null }));
  await pauseOn(r.d, AT, "working", "alice");
  assert.deepEqual(r.h.prompts.map((prompt) => [prompt.id, prompt.text]), [["ses_run", PAUSE_PROMPT]]);
});

test("no handoff within 10 minutes: the lead is interrupted, a handoff of reason none stored, the task paused", async (t) => {
  const r = rig(t);
  building(r);
  busyLead(r);
  r.clock.now = Date.parse("2026-12-18T12:00:00Z");
  await pauseOn(r.d, AT, "working", "alice");
  assert.notEqual(await pollAt(r, "12:09:59"), null, "still within the 10 minutes");
  assert.deepEqual(r.h.interrupts, []);
  assert.equal(await pollAt(r, "12:10:00"), null);
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  const stored = readHandoff(r.d, AT);
  assert.equal(stored?.reason, "none");
  assert.deepEqual([stored?.fields.goal, stored?.fields.next], ["t", [NONE_NEXT]], "the goal from the thread's title when no handoff was kept");
  assert.equal(r.d.state.data.threads[KEY]?.state, "paused");
});

test("a pause in delivery waits for the step's end; a queued or a waiting task pauses at once", async (t) => {
  const r = rig(t);
  const run = building(r);
  run.phase = "delivering";
  r.d.store.save(run);
  assert.deepEqual(await pauseOn(r.d, AT, "working", "alice"), { answer: "queued", why: "The task pauses after this step." });
  assert.equal(r.d.store.get(RUN)?.pause?.step, true);
  assert.deepEqual(r.h.handoffOps, []);

  r.d.state.data.threads["fake:o/a#2"] = { state: "queued", rounds: 0, repo: "o/a" } as ThreadRecord;
  r.d.state.data.mentions.pending.push({ source: "fake", thread: "o/a#2", repo: "o/a", item: "1", author: "alice", message: "go", item_thread: "o/a#2", queued_at: "2026-12-18T11:00:00.000Z" } as never);
  const queued = await pauseOn(r.d, { source: "fake", thread: "o/a#2" }, "queued", "alice");
  assert.deepEqual(queued, { answer: "accepted", why: "The task was paused. Its queued start was dropped." });
  assert.equal(r.d.state.data.mentions.pending.length, 0);
  assert.equal(r.d.state.data.threads["fake:o/a#2"]?.state, "paused");

  r.d.state.data.threads["fake:o/a#3"] = { state: "waiting", on: "answers", rounds: 1, repo: "o/a" } as ThreadRecord;
  assert.deepEqual(await pauseOn(r.d, { source: "fake", thread: "o/a#3" }, "waiting", "alice"), { answer: "accepted", why: "The task was paused." });
  assert.equal(r.d.state.data.threads["fake:o/a#3"]?.state, "paused");
});

test("a pause or a resume refused elsewhere names the verb that applies", async (t) => {
  const r = rig(t);
  const pause: Array<[TaskState, string]> = [
    ["review", "It is in review. A comment starts a correction, and `/abox stop` ends the task."],
    ["blocked", "It is blocked, so there is nothing to pause. `/abox retry` runs it again."],
    ["cancelled", "It is stopped, so there is nothing to pause. `/abox retry` continues it."],
    ["paused", "It is paused already. `/abox resume` continues it."],
    ["idle", "Nothing is running here, so there is nothing to pause."],
    ["done", "Nothing is running here, so there is nothing to pause."],
  ];
  for (const [state, why] of pause) {
    r.d.state.data.threads[KEY] = { state, rounds: 1, repo: "o/a" } as ThreadRecord;
    assert.deepEqual(await pauseOn(r.d, AT, state, "alice"), { answer: "refused", why }, state);
  }
  const resume: Array<[TaskState, RegExp]> = [
    ["working", /^It is not paused: it is working\. .*`\/abox pause` to pause it\.$/],
    ["waiting", /^It is not paused: it waits for answers\./],
    ["review", /^It is in review\./],
    ["blocked", /`\/abox retry` runs it again\./],
    ["cancelled", /`\/abox retry` runs it again\./],
    ["idle", /^Nothing is paused here\./],
  ];
  for (const [state, why] of resume) {
    r.d.state.data.threads[KEY] = { state, rounds: 1, repo: "o/a", ...(state === "waiting" ? { on: "answers" } : {}) } as ThreadRecord;
    const got = await resumeFromBox(r.d, { ...AT, repo: "o/a" }, "cli", "go on");
    assert.equal(got?.answer, "refused", state);
    assert.match(got?.why ?? "", why, state);
  }
});

test("a resume's direction goes above the handoff, after the checks; its options are not part of it", () => {
  const text = buildHandoffPrompt({
    task: "o/a#1", session: 3, max: 50, checks: "The checks passed.", steers: "## Messages\n\n- a steer", handoff: HANDOFF,
    direction: { by: "alice", text: "add a test" },
  });
  const order = ["## Checks", "## A new direction", "## Messages", "## The handoff"].map((part) => text.indexOf(part));
  assert.ok(order.every((at, i) => at >= 0 && (i === 0 || at > (order[i - 1] ?? 0))), JSON.stringify(order));
  assert.match(text, /A new direction from @alice\. It replaces the handoff's next steps where they differ:\n\nadd a test/);
  assert.doesNotMatch(buildHandoffPrompt({ task: "x", session: 2, max: 50, checks: "c", handoff: HANDOFF, direction: { text: "  " } }), /new direction/);
});

test("a reloaded state keeps the task paused, who paused it and why", async (t) => {
  const r = rig(t);
  building(r);
  busyLead(r);
  await pauseOn(r.d, AT, "working", "alice");
  idleLead(r, 20_000, HANDOFF);
  await pollAt(r, "12:01:00");
  const saved = JSON.parse(JSON.stringify(r.d.state.data.threads)) as unknown;
  const loaded = validateThreads(saved)[KEY];
  assert.equal(loaded?.state, "paused");
  assert.deepEqual([loaded?.paused?.by, loaded?.paused?.reason], ["alice", "person"]);
  assert.equal(loaded?.handoff, 1);
  assert.equal(readHandoff(r.d, AT)?.reason, "pause", "the handoff is on disk");
  // a paused field on a record that is not paused is dropped
  assert.equal(validateThreads({ [KEY]: { ...(saved as Record<string, object>)[KEY], state: "blocked" } })[KEY]?.paused, undefined);
});

test("a resume's direction drops the budget option and is capped", (t) => {
  const r = rig(t);
  assert.equal(directionOf(r.d, "budget=+10 add a test\nand a fixture"), "add a test\nand a fixture");
  assert.equal(directionOf(r.d, undefined), "");
  assert.ok(directionOf(r.d, "x".repeat(100_000)).length < 100_000);
});

test("the session header counts in blocks of the limit: a resume past it reads session 51 of 100", () => {
  assert.deepEqual([1, 50, 51, 100, 101].map((n) => sessionBlockEnd(n, 50)), [50, 50, 100, 100, 150]);
  const text = buildHandoffPrompt({ task: "o/a#1", session: 51, max: 50, checks: "ok", handoff: HANDOFF });
  assert.match(text, /^\[abox · task o\/a#1 · session 51 of 100\]/);
});

test("a queued pause that cannot apply says the task's state in its words", () => {
  assert.deepEqual(
    (["review", "blocked", "done"] as const).map(notPausedText),
    ["The task is in review now, so it did not pause.", "The task is blocked now, so it did not pause.", "The task is done, so it did not pause."],
  );
});
