/** e2e family SCHED: waiting runs in one repository. The rig: `e2e-sched-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { join } from "node:path";

import { currentState, git, goldens, leadSessionCount, ledgerEvents, mention, shownOn } from "./e2e-harness.js";
import {
  daemon,
  events,
  finished,
  firstBuilds,
  HELD,
  idle,
  over,
  prs,
  release,
  runOf,
  sched,
  until,
  waitedThenBuilt,
} from "./e2e-sched-rig.js";

goldens({ byRun: true });

test("SCHED5: when the first run's changes cannot be read, the second waits", async (t) => {
  // #1's tests are held until #2 has waited and started beside it: #1 is in flight for both of #2's decisions
  const s = await sched(t, { test: [HELD], areas: { 1: ["docs"], 2: ["src"] }, leadPolls: 40 });
  mention(s.h, 1, "/abox");
  daemon(s);
  await until(s, () => runOf(s.h, 1)?.phase === "building" && existsSync(join(s.h.workspace, "feature.txt")));
  // the commit #1 was prepared on is gone from agentd's repository while #2 is decided: its changes cannot be read
  const ref = "refs/abox/prepared/agent/issue-1-add-a-feature";
  const prepared = git(["rev-parse", ref], s.h.repo).trim();
  git(["update-ref", "-d", ref], s.h.repo);
  mention(s.h, 2, "/abox");
  await waitedThenBuilt(s, /what run #1 changed could not be read/, false, async () => {
    git(["update-ref", ref, prepared], s.h.repo);
    await until(s, () => events(s.h, 2, "build_started").length === 1);
    release(s, 0);
    release(s, 1);
  });
});
test("SCHED6: /abox stop ends a waiting run; the first run goes on", async (t) => {
  const s = await sched(t, { areas: { 1: ["src/api"], 2: ["src/api"] }, leadPolls: 40 });
  await firstBuilds(s);
  await until(s, () => runOf(s.h, 2)?.phase === "waiting");
  mention(s.h, 2, "/abox stop");
  // a stop cancels the task: a waiting run holds no slot, so it keeps nothing
  await until(s, over(s.h, 2, "cancelled"));
  assert.match(events(s.h, 2, "cancelled")[0]?.reason ?? "", /stop/i);
  assert.deepEqual(events(s.h, 2, "cancelled")[0]?.kept, []);
  await until(s, finished(s.h, 1));
  await idle(s);
  assert.equal(leadSessionCount(s.server), 1, "the stopped run never built");
  assert.deepEqual(
    prs(s.h).map((pr) => pr.number),
    [101],
  );
});
test("SCHED7: a third request while one runs and one waits is queued, and starts after the waiting one", async (t) => {
  const s = await sched(t, { areas: { 1: ["src/api"], 2: ["src/api/users.ts"], 3: ["cli"] }, leadPolls: 20 });
  await firstBuilds(s);
  await until(s, () => runOf(s.h, 2)?.phase === "waiting");
  mention(s.h, 3, "/abox");
  await until(s, () => (currentState(s.h).mentions?.pending ?? []).some((entry: { thread: string }) => entry.thread.endsWith("#3")));
  assert.doesNotMatch(shownOn(s.h, 3), /Queued: /, "the queue posts no note");
  assert.equal(runOf(s.h, 3), undefined);
  await until(s, () => finished(s.h, 2)() && finished(s.h, 3)());
  await idle(s);
  const all = ledgerEvents(s.h);
  const resumed = all.findIndex((event) => event.thread === "o/r#2" && event.stage === "scheduled" && event.decision === "run");
  const claimed = all.findIndex((event) => event.thread === "o/r#3" && event.stage === "run_started");
  assert.ok(resumed >= 0 && claimed > resumed, "the third run is claimed only after the waiting one starts");
  assert.equal(prs(s.h).length, 3);
});
