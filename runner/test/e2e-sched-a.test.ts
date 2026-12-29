/** e2e family SCHED: parallel runs in one repository and the scheduler's waits. The rig: `e2e-sched-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, lstatSync } from "node:fs";
import { join } from "node:path";

import { git, goldens, readJson, shownOn } from "./e2e-harness.js";
import {
  HELD,
  events,
  finished,
  firstBuilds,
  idle,
  leadIn,
  numberOf,
  over,
  prs,
  release,
  runOf,
  runs,
  sched,
  until,
  waitedThenBuilt,
} from "./e2e-sched-rig.js";

goldens({ byRun: true });

test("SCHED1: disjoint areas build at once, in slots 0 and 1, and deliver two pull requests", async (t) => {
  const s = await sched(t, { test: [HELD], areas: { 1: ["docs"], 2: ["src/api"] } });
  await firstBuilds(s);

  await until(s, () => leadIn(s, "o__r@1") !== undefined && runOf(s.h, 2)?.phase === "building");
  assert.deepEqual(
    runs(s.h).map((run) => [numberOf(run), run.slot]),
    [
      [1, 0],
      [2, 1],
    ],
  );
  assert.ok(lstatSync(join(s.h.clone, ".git")).isDirectory(), "the clone");
  assert.ok(lstatSync(join(s.h.workspace, ".git")).isFile(), "slot 0 is a worktree of it");
  assert.ok(lstatSync(join(`${s.h.clone}@1`, ".git")).isFile(), "slot 1 is a worktree of it");
  const [decision] = events(s.h, 2, "scheduled");
  assert.equal(decision?.decision, "run");
  assert.deepEqual(decision?.areas, ["src/api"]);
  assert.deepEqual(decision?.others, [{ run_id: runOf(s.h, 1)?.run_id, thread: "o/r#1", areas: ["docs"], changed: 1 }]);
  assert.equal(events(s.h, 1, "scheduled").length, 0, "the first run had nothing to be decided against");

  release(s, 0);
  await until(s, over(s.h, 1));
  release(s, 1);
  await until(s, finished(s.h, 2));
  await idle(s);

  assert.deepEqual(
    prs(s.h).map((pr) => [pr.number, pr.headRefName]),
    [
      [101, "agent/issue-1-add-a-feature"],
      [102, "agent/issue-2-add-a-second-feature"],
    ],
  );
  assert.equal(readJson<number>(join(s.h.dir, "tested-slot-0"), -1), 0);
  assert.equal(readJson<number>(join(s.h.dir, "tested-slot-1"), -1), 1);
  assert.ok(!existsSync(`${s.h.clone}@1`));
  assert.doesNotMatch(git(["worktree", "list", "--porcelain"], s.h.clone), /o__r@1/);
  assert.ok(!existsSync(s.h.workspace), "slot 0's worktree is released like any");
  assert.doesNotMatch(git(["worktree", "list", "--porcelain"], s.h.clone), /o__r@0/);
});
test("SCHED2: an overlap waits, says so once, and builds from its verdict when the first run ends", async (t) => {
  const s = await sched(t, { areas: { 1: ["src/api"], 2: ["src/api/users.ts"] }, leadPolls: 20 });
  await firstBuilds(s);
  await waitedThenBuilt(s, /run #1 is changing `src\/api`/);
  assert.doesNotMatch(shownOn(s.h, 2), /🤖 \*\*abox\*\*/, "no status comment");
  assert.doesNotMatch(shownOn(s.h, 2), /Waiting: /, "the wait posts no note");
});
test("SCHED3: a verdict with no areas waits", async (t) => {
  const s = await sched(t, { areas: { 1: ["docs"], 2: null }, leadPolls: 20 });
  await firstBuilds(s);
  await waitedThenBuilt(s, /triage named no areas/);
});
