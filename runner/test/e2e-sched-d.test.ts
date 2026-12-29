/** e2e family SCHED: waiting runs in one repository. The rig: `e2e-sched-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { join } from "node:path";

import { goldens, mention } from "./e2e-harness.js";
import { daemon, events, finished, idle, over, runOf, sched, until } from "./e2e-sched-rig.js";

goldens({ byRun: true });

test("SCHED8: a correction beside a build: its pull request's files decide", async (t) => {
  const s = await sched(t, {
    test: ["true"],
    areas: { 1: ["docs"], 2: ["src"] },
    leadTurns: [{ file: "docs/one.md" }, { file: "src/two.ts", polls: 60 }, { file: "docs/one.md", content: "corrected\n" }],
  });
  mention(s.h, 1, "/abox");
  daemon(s);
  await until(s, over(s.h, 1));
  mention(s.h, 2, "/abox");
  await until(s, () => runOf(s.h, 2)?.phase === "building" && existsSync(join(s.h.workspace, "src", "two.ts")));
  mention(s.h, 1, "/abox please also mention the API");
  await until(s, () => events(s.h, 1, "correction_started").length === 1);
  const [decision] = events(s.h, 1, "scheduled");
  assert.equal(decision?.decision, "run");
  assert.deepEqual(decision?.areas, ["docs/one.md"]);
  assert.equal(runOf(s.h, 1)?.slot, 1, "the correction works in the worktree beside #2's clone");
  await until(s, () => events(s.h, 1, "run_finished").length === 2 && finished(s.h, 2)());
  await idle(s);
});
test("SCHED11: a correction alone names its pull request's files: a build of another area runs beside it", async (t) => {
  const s = await sched(t, {
    test: ["true"],
    areas: { 1: ["docs"], 2: ["src"] },
    leadTurns: [{ file: "docs/one.md" }, { file: "docs/one.md", content: "corrected\n", polls: 60 }, { file: "src/two.ts" }],
  });
  mention(s.h, 1, "/abox");
  daemon(s);
  await until(s, over(s.h, 1));
  // nothing else in flight: the correction starts alone and still reads its areas
  mention(s.h, 1, "/abox please also mention the API");
  await until(s, () => events(s.h, 1, "correction_started").length === 1);
  assert.deepEqual(runOf(s.h, 1)?.areas, ["docs/one.md"]);
  assert.equal(events(s.h, 1, "scheduled").length, 0, "alone, nothing is decided");
  mention(s.h, 2, "/abox");
  await until(s, () => events(s.h, 2, "scheduled").length === 1);
  const [decision] = events(s.h, 2, "scheduled");
  assert.equal(decision?.decision, "run", decision?.reason);
  assert.deepEqual(
    (decision?.others ?? []).map((other: Record<string, any>) => [Number(/#(\d+)$/.exec(String(other.thread))?.[1]), other.areas]),
    [[1, ["docs/one.md"]]],
    "decided against the correction in flight",
  );
  assert.equal(runOf(s.h, 2)?.slot, 1, "the build works in the worktree beside the correction's clone");
  await until(s, () => events(s.h, 1, "run_finished").length === 2 && finished(s.h, 2)());
  await idle(s);
});
