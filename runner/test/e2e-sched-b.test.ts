/** e2e family SCHED: parallel runs in one repository and the scheduler's waits. The rig: `e2e-sched-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, lstatSync } from "node:fs";
import { join } from "node:path";

import { commentsOn, git, goldens, mention, readJson, writeJson, shownOn } from "./e2e-harness.js";
import {
  HELD,
  daemon,
  events,
  finished,
  firstBuilds,
  idle,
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

test("SCHED4: a hot file on the second run waits", async (t) => {
  const s = await sched(t, { areas: { 1: ["docs"], 2: ["package.json"] }, leadPolls: 20 });
  await firstBuilds(s);
  await waitedThenBuilt(s, /this change touches `package\.json`/);
});
test("SCHED9: agentd killed with a run in slot 1 and one waiting: the restart keeps both and releases a stray @2", async (t) => {
  const s = await sched(t, { test: [HELD], areas: { 1: ["docs"], 2: ["src/api"], 3: ["src/api/users.ts"] } });
  await firstBuilds(s);
  await until(s, () => runOf(s.h, 2)?.phase === "building" && runOf(s.h, 2)?.slot === 1);
  release(s, 0);
  await until(s, over(s.h, 1));
  mention(s.h, 3, "/abox");
  await until(s, () => runOf(s.h, 3)?.phase === "waiting" && existsSync(join(s.h.dir, "held-1")));

  const [first] = s.procs;
  first?.kill("SIGKILL");
  await new Promise((resolve) => first?.once("exit", resolve));
  // a worktree in slot 2 that no run holds, as a crash or a lowered cap leaves one
  // (the clone has no checkout of its own)
  git(["worktree", "add", "-q", "--detach", `${s.h.clone}@2`, "refs/remotes/origin/main"], s.h.clone);

  daemon(s);
  // the helper removes the folder, then prunes git's record of it: the release is over when both are gone
  await until(s, () => !existsSync(`${s.h.clone}@2`) && !/o__r@2/.test(git(["worktree", "list", "--porcelain"], s.h.clone)));
  assert.deepEqual(
    runs(s.h).map((run) => [numberOf(run), run.phase === "waiting" ? "waiting" : run.slot]),
    [
      [2, 1],
      [3, "waiting"],
    ],
  );
  assert.ok(lstatSync(join(`${s.h.clone}@1`, ".git")).isFile(), "slot 1's worktree is kept");

  release(s, 1);
  await until(s, finished(s.h, 3));
  await idle(s);
  assert.deepEqual(
    prs(s.h).map((pr) => pr.number),
    [101, 102, 103],
  );
  assert.deepEqual(
    events(s.h, 3, "scheduled").map((event) => event.decision),
    ["wait", "run"],
  );
  assert.equal(events(s.h, 2, "run_finished").length, 1, "#2 delivered once");
});
test("SCHED10: agentd killed while a waiting run resumes: the restart puts it back to waiting, and it builds later", async (t) => {
  const s = await sched(t, { test: [HELD], areas: { 1: ["src/api"], 2: ["src/api/users.ts"] } });
  await firstBuilds(s);
  await until(s, () => runOf(s.h, 2)?.phase === "waiting" && existsSync(join(s.h.dir, "held-0")));
  const [first] = s.procs;
  first?.kill("SIGKILL");
  await new Promise((resolve) => first?.once("exit", resolve));

  // what a kill leaves between the resume's save and its session: building in slot 1, no session, the wait kept
  const file = join(s.h.state, "state.json");
  const state = readJson<Record<string, any>>(file, {});
  const run = (state.runs as Array<Record<string, any>>).find((entry) => entry.thread === "o/r#2") as Record<string, any>;
  Object.assign(run, { phase: "building", slot: 1, session_id: "pending", prompt_queued: false, resuming: run.waiting });
  delete run.waiting;
  writeJson(file, state);

  daemon(s);
  await until(s, () => runOf(s.h, 2)?.phase === "waiting" && runOf(s.h, 2)?.slot === undefined);
  assert.equal(events(s.h, 2, "blocked").length, 0, "not blocked for a session it never had");
  mention(s.h, 2, "/abox status");
  await until(s, () => /<sub>abox · status/.test(commentsOn(s.h, 2)));
  assert.match(commentsOn(s.h, 2), /· waiting for another run · \$\d+\.\d+ so far\. Follow it: /);

  // #2 starts in slot 0, or in slot 1 when it is decided while #1 still releases slot 0
  release(s, 0);
  release(s, 1);
  await until(s, finished(s.h, 2));
  await idle(s);
  assert.deepEqual(
    prs(s.h).map((pr) => pr.number),
    [101, 102],
  );
  assert.doesNotMatch(shownOn(s.h, 2), /🤖 \*\*abox\*\*/, "no status comment");
  assert.doesNotMatch(shownOn(s.h, 2), /Waiting: /, "the wait posts no note");
});
