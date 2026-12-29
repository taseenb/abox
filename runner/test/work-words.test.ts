/**
 * A run's words follow its work: a build, a correction, a revision of the plan, phase N of M; each kind's
 * commit tail, footer kind and `go`'s answer.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { commitTail, goAnswer, workKind, workOf } from "../src/run/work-words.js";
import type { TaskPlan } from "../src/state-plan.js";

const PHASES = [{ file: "phase-1-a.md", title: "A", done: 2, total: 2 }, { file: "phase-2-b.md", title: "B", done: 0, total: 3 }];
const plan = (fields: Partial<TaskPlan>): TaskPlan => ({ stage: "planning", dir: "plans/1-a", ...fields });

test("the work: a build, a correction, a revision while the plan is written or waits, phase N of M in the phases", () => {
  assert.equal(workOf(undefined, false), "build");
  assert.equal(workOf(plan({ stage: "planning" }), false), "build", "a first planning run is a build");
  assert.equal(workOf(undefined, true), "correction");
  assert.equal(workOf(plan({ stage: "done", phases: PHASES }), true), "correction", "a correction after the last phase");
  assert.equal(workOf(plan({ stage: "planning" }), true), "revision");
  assert.equal(workOf(plan({ stage: "approval" }), true), "revision");
  assert.deepEqual(workOf(plan({ stage: "phases", phase: 2, phases: PHASES }), true), { phase: 2, of: 2 });
  assert.deepEqual(workOf(plan({ stage: "phases", phases: PHASES }), true), { phase: 1, of: 2 }, "no phase recorded: phase 1");
  assert.deepEqual(workOf(plan({ stage: "phases", phase: 3 }), true), { phase: 3, of: 3 }, "never phase 3 of 1");
});

test("each kind's words: the commit tail, the footer's kind, the status word", () => {
  const phase = { phase: 2, of: 4 };
  assert.deepEqual(["build", "correction", "revision", phase].map((work) => commitTail(work as never)), ["", " [correction]", " [plan]", " [phase 2]"]);
  assert.equal(workKind("correction"), "correction");
  assert.equal(workKind(phase), "phase 2 of 4");
});

test("go's answers: a first approval starts phase 1; a gate's go and a go after open items name the phase", () => {
  const approved = { by: "alice", at: "2026-12-19T10:00:00Z", budget: 4 };
  assert.equal(goAnswer(plan({ stage: "approval" })), "abox approved the plan and started phase 1.");
  assert.equal(goAnswer(plan({ stage: "approval", phase: 2, approved })), "abox started phase 2.", "a gate");
  assert.equal(goAnswer(plan({ stage: "approval", phase: 3, approved, phases: PHASES })), "abox started phase 3.", "after phase 2 left items open");
});
