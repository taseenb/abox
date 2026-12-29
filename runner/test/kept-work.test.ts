/**
 * The task's kept work and its sessions, per task. A run's end with nothing new to keep (a clean tree: the branch still
 * holds the earlier kept commit) keeps naming the earlier keep, until a delivery or a new task. A tree on a branch
 * other than the run's keeps nothing. A new task on a thread counts its sessions from 1 and reads only its own
 * handoffs. The real-git paths (pause, resume, pause, resume; a stop then a retry) are e2e-rot's ROT5 and ROT6.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync } from "node:fs";

import { noteKept } from "../src/daemon/cancel.js";
import { releaseRunSlot } from "../src/daemon/context.js";
import { startOver } from "../src/daemon/control-start.js";
import { countHandoffs, EARLIER_TASKS_KEPT, handoffsDir, readHandoff, storeHandoff } from "../src/daemon/handoffs.js";
import { noneHandoff } from "../src/daemon/pause.js";
import { forgetKept, setState } from "../src/daemon/threads.js";
import type { KeptWork } from "../src/state-threads.js";
import { building, HANDOFF, KEY, rig, RUN, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1" };
const BRANCH = "agent/issue-1";
const FIRST: KeptWork = { repo: "o/a", branch: BRANCH, base: "a".repeat(40) };

test("a clean tree's end keeps naming the earlier keep; a new keep replaces it; a delivery forgets it", async (t) => {
  const r = rig(t);
  building(r);
  assert.deepEqual(noteKept(r.d, AT, [FIRST]), [FIRST]);
  // the resumed run paused (or stopped, or held) again before it changed a file: nothing new kept
  assert.deepEqual(noteKept(r.d, AT, []), [FIRST], "the branch still holds the first keep");
  assert.deepEqual(r.d.state.data.threads[KEY]?.kept, [FIRST]);
  const second = { ...FIRST, base: "b".repeat(40) };
  assert.deepEqual(noteKept(r.d, AT, [second]), [second], "the repository's new keep replaces its earlier one");
  await setState(r.d, AT, "deliver", "review", { from: "working", run_id: RUN });
  assert.equal(r.d.state.data.threads[KEY]?.kept, undefined, "a delivery pushed it: no resume from it");
});

test("one repository's kept work is forgotten alone; the last one leaves none", (t) => {
  const r = rig(t);
  building(r);
  const other = { ...FIRST, repo: "o/b" };
  noteKept(r.d, AT, [FIRST, other]);
  forgetKept(r.d, AT, "o/a");
  assert.deepEqual(r.d.state.data.threads[KEY]?.kept, [other]);
  forgetKept(r.d, AT, "o/b");
  assert.equal(r.d.state.data.threads[KEY]?.kept, undefined);
});

/** The workspace helper's release answering `branch` as the kept tree's, and agentd's prepared ref for every branch. */
function keepsOn(r: Rig, branch: string): Array<Record<string, unknown>> {
  const logs: Array<Record<string, unknown>> = [];
  const git = { forRepo: () => git, run: async () => `${"c".repeat(40)}\n`, tryRun: async () => ({ code: 0, stdout: "", stderr: "" }) };
  Object.assign(r.d, {
    git,
    workspace: { release: async () => ({ branch, head: "d".repeat(40) }) },
    log: (event: Record<string, unknown>) => logs.push(event),
  });
  return logs;
}

test("a stopped run's tree on another prepared branch keeps nothing, and says so; the run's own branch is kept", async (t) => {
  const r = rig(t);
  const run = building(r);
  const logs = keepsOn(r, "agent/issue-2");
  assert.deepEqual(await releaseRunSlot(r.d, run, true), []);
  const line = logs.find((event) => /another branch/.test(String(event.msg)));
  assert.deepEqual([line?.branch, line?.expected], ["agent/issue-2", BRANCH]);

  keepsOn(r, BRANCH);
  assert.deepEqual(await releaseRunSlot(r.d, run, true), [{ repo: "o/a", branch: BRANCH, base: "c".repeat(40) }]);
});

test("a new task starts at session 1, its handoffs its own; the earlier task's set aside (the last 3 kept)", async (t) => {
  const r = rig(t);
  building(r, 50);
  const record = r.d.state.data.threads[KEY]!;
  record.handoff = 50;
  storeHandoff(r.d, AT, { session: 50, at: "2026-12-18T12:00:00.000Z", run: RUN, reason: "limit", fields: HANDOFF }, []);
  assert.equal(noneHandoff(r.d, { ...AT, title: "New work" }).goal, HANDOFF.goal, "before: the old task's goal");

  for (let n = 0; n <= EARLIER_TASKS_KEPT; n += 1) {
    storeHandoff(r.d, AT, { session: 1, at: "2026-12-18T12:00:00.000Z", run: RUN, reason: "pause", fields: HANDOFF }, []);
    r.clock.now += 1_000;
    startOver(r.d, AT);
  }
  assert.equal(record.sessions, undefined, "the next session is the task's first");
  assert.equal(record.handoff, undefined);
  assert.equal(countHandoffs(r.d, AT), 0);
  assert.equal(readHandoff(r.d, AT), null);
  assert.equal(noneHandoff(r.d, { ...AT, title: "New work" }).goal, "New work", "the pause's fallback has no old goal");
  const aside = readdirSync(handoffsDir(r.d, AT)).filter((name) => name.startsWith("earlier-"));
  assert.equal(aside.length, EARLIER_TASKS_KEPT, "the oldest set aside goes");
  // a thread with no handoffs starts over with nothing to move
  startOver(r.d, { source: "fake", thread: "o/a#9" });
  assert.equal(existsSync(handoffsDir(r.d, { source: "fake", thread: "o/a#9" })), false);
});
