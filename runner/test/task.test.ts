/**
 * The task's state machine (task.ts): every state and event, decided as the table says (a refusal with
 * its reason otherwise); `paused` entered by a pause and left by a resume or a stop; the verbs each state offers.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import type { TaskState } from "../src/contracts.js";
import { allows, decide, shownAs, startEvent, TASK_TABLE, verbsOf, type TaskEvent } from "../src/task.js";

const STATES: TaskState[] = ["idle", "queued", "working", "waiting", "paused", "review", "blocked", "cancelled", "done"];
const EVENTS: TaskEvent[] = ["claim", "queue", "start", "phase", "wait", "answer", "deliver", "correct", "merged", "closed", "done", "block", "release", "stop", "retry", "recover", "pause", "resume", "go", "hold", "confirm", "plan", "revision"];

/** Each state's events and where they lead (`back`: the state it left); anything else is refused. `done` from every state but `done`: the thread's close. */
const EXPECTED: Record<TaskState, Partial<Record<TaskEvent, TaskState | "back">>> = {
  idle: { claim: "working", queue: "queued", plan: "working", done: "done" },
  queued: { start: "working", resume: "working", stop: "back", release: "back", queue: "queued", pause: "paused", hold: "waiting", done: "done" },
  working: { phase: "working", wait: "waiting", deliver: "review", done: "done", block: "blocked", release: "back", stop: "cancelled", recover: "blocked", queue: "queued", pause: "paused" },
  waiting: { answer: "working", go: "working", revision: "working", resume: "working", stop: "cancelled", queue: "queued", pause: "paused", confirm: "back", hold: "waiting", merged: "done", closed: "blocked", done: "done" },
  paused: { resume: "working", stop: "cancelled", queue: "queued", hold: "waiting", merged: "done", closed: "blocked", done: "done" },
  review: { correct: "working", merged: "done", closed: "blocked", stop: "cancelled", release: "idle", queue: "queued", hold: "waiting", done: "done" },
  blocked: { retry: "working", stop: "cancelled", queue: "queued", hold: "waiting", done: "done" },
  cancelled: { claim: "working", queue: "queued", plan: "working", retry: "working", done: "done" },
  done: { claim: "working", queue: "queued", plan: "working" },
};

test("every state and event: the table's next state, else a refusal with its reason", () => {
  for (const state of STATES) {
    for (const event of EVENTS) {
      const want = EXPECTED[state][event];
      const got = decide(state, event, "review");
      if (want === undefined) {
        assert.ok("refused" in got && got.refused.includes(state) && got.refused.includes(event), `${state} ${event}: refused, ${JSON.stringify(got)}`);
        assert.equal(allows(state, event, "working"), false, `${state} ${event}`);
      } else {
        assert.deepEqual(got, { to: want === "back" ? "review" : want }, `${state} ${event}`);
        assert.equal(allows(state, event, want === "back" ? "idle" : want), true, `${state} ${event}`);
      }
    }
  }
});

test("a change back to the state it left needs that state; a retry may queue", () => {
  assert.deepEqual(decide("queued", "stop"), { refused: "a stop of a queued task needs the state it left" });
  assert.deepEqual(decide("working", "release", "blocked"), { to: "blocked" });
  assert.equal(allows("blocked", "retry", "queued"), true);
  assert.equal(allows("blocked", "retry", "done"), false);
  assert.equal(allows("review", "closed", "done"), false, "a closed change blocks");
});

test("only a pause enters paused, from working, queued or waiting; a resume may queue", () => {
  for (const state of STATES) {
    for (const event of EVENTS) {
      const entered = (decide(state, event, "idle") as { to?: TaskState }).to === "paused";
      assert.equal(entered, event === "pause" && ["working", "queued", "waiting"].includes(state), `${state} ${event}`);
    }
  }
  assert.equal(allows("paused", "resume", "queued"), true);
  assert.equal(allows("paused", "resume", "review"), false);
  assert.equal(startEvent("paused", "claim"), "resume");
});

test("a start's event: a queued task starts, a blocked or cancelled one retries (a claim or a correction)", () => {
  assert.equal(startEvent("queued", "claim"), "start");
  assert.equal(startEvent("queued", "correct"), "start");
  assert.equal(startEvent("blocked", "claim"), "retry");
  assert.equal(startEvent("blocked", "correct"), "retry", "a retry whose change is open corrects it");
  assert.equal(startEvent("cancelled", "claim"), "retry");
  assert.equal(startEvent("idle", "claim"), "claim");
  assert.equal(startEvent("review", "correct"), "correct");
  for (const state of ["idle", "queued", "blocked", "cancelled", "done", "review"] as const) {
    for (const intent of ["claim", "correct"] as const) {
      if (intent === "claim" && state === "review") continue;
      if (intent === "correct" && (state === "idle" || state === "done")) continue;
      assert.ok(allows(state, startEvent(state, intent), "working"), `${state} ${intent}`);
    }
  }
});

test("what a channel shows: queued shows working; idle, cancelled and done show none", () => {
  assert.equal(shownAs("queued"), "working");
  for (const state of ["idle", "cancelled", "done"] as const) assert.equal(shownAs(state), "idle");
  for (const state of ["working", "waiting", "review", "blocked"] as const) assert.equal(shownAs(state), state);
});

test("the verbs each state offers (the task table's): what a plain message does, then the verbs", () => {
  const of = (state: TaskState): string => `${verbsOf(state).message ?? "-"}: ${verbsOf(state).verbs.join(" ")}`;
  // a plain message steers a working task, and goes with a queued one's start
  assert.equal(of("working"), "steer: message stop status");
  assert.equal(of("queued"), "steer: message stop");
  assert.equal(of("waiting"), "answer: message go stop");
  assert.equal(of("review"), "correct: message");
  assert.equal(of("blocked"), "retry: message");
  assert.equal(of("cancelled"), "start: message");
  assert.equal(of("done"), "-: ", "none once done");
  assert.equal(of("paused"), "-: resume stop status");
  assert.equal(TASK_TABLE.cancelled.words, "stopped");
  assert.equal(TASK_TABLE.waiting.words, "waiting for answers");
  for (const state of STATES) assert.ok(TASK_TABLE[state].words.length > 0, state);
});

test("go takes a waiting task on, as an answer does (a busy slot queues it); confirm's verbs and words", () => {
  assert.deepEqual(decide("waiting", "go"), { to: "working" });
  assert.equal(allows("waiting", "go", "queued"), true);
  for (const state of STATES.filter((s) => s !== "waiting")) assert.ok("refused" in decide(state, "go", "idle"), state);
  assert.deepEqual(verbsOf("waiting", "answers"), { verbs: ["message", "go", "stop"], message: "answer" });
  assert.deepEqual(verbsOf("waiting", "confirm"), { verbs: ["message", "stop"], message: "confirm" });
  assert.deepEqual(verbsOf("waiting", "budget"), { verbs: ["resume", "stop", "status"] });
});

test("plan starts an idle, done or cancelled task as a claim does; a plan waiting for approval", () => {
  for (const state of ["idle", "done", "cancelled"] as const) {
    assert.deepEqual(decide(state, "plan"), { to: "working" }, state);
    assert.equal(allows(state, "plan", "queued"), true, `${state}: a busy slot queues it`);
  }
  for (const state of STATES.filter((s) => !["idle", "done", "cancelled"].includes(s))) assert.ok("refused" in decide(state, "plan", "idle"), state);
  // a revision run of the plan, from the wait alone; go approves it (a busy slot queues it)
  assert.deepEqual(decide("waiting", "revision"), { to: "working" });
  assert.equal(allows("waiting", "revision", "queued"), false);
  for (const state of STATES.filter((s) => s !== "waiting")) assert.ok("refused" in decide(state, "revision", "idle"), state);
  assert.equal(allows("waiting", "go", "queued"), true);
  for (const event of ["stop", "pause", "queue", "hold"] as const) assert.ok("to" in decide("waiting", event), event);
  // the verbs on approval: a message revises the plan, go approves it, stop and pause
  assert.deepEqual(verbsOf("waiting", "approval"), { verbs: ["message", "go", "stop", "pause"], message: "revise-plan" });
  assert.deepEqual(verbsOf("waiting", "answers"), { verbs: ["message", "go", "stop"], message: "answer" }, "answers' unchanged");
});
