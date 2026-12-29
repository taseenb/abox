// The record's `plan` at a load: each field kept when well-formed and dropped alone when not; a plan with no
// valid stage or folder goes whole; a waiting task whose plan waits for approval waits `on: approval`; the plan goes with
// its record.
import { test } from "node:test";
import assert from "node:assert/strict";

import { isPlanDir, validPlan, type TaskPlan } from "../src/state-plan.js";
import { ageCompleted, validateThreads } from "../src/state-threads.js";

const AT = "2026-12-18T10:00:00.000Z";
const PHASES = [
  { file: "phase-1-loader.md", title: "The loader", done: 2, total: 3 },
  { file: "phase-2-tests.md", title: "Tests", done: 0, total: 1 },
];
const FULL: TaskPlan = {
  stage: "phases", dir: "plans/7-add-a-loader", change: "12", url: "https://example.invalid/o/r/pull/12", phase: 2, phases: PHASES, gates: "phase",
  approved: { by: "alice", at: AT, budget: 9 }, again: 1, invalid: "phase-3-x.md has no checkbox.", dropped: true,
};

test("a full plan loads as written", () => {
  assert.deepEqual(validPlan(JSON.parse(JSON.stringify(FULL))), FULL);
  for (const stage of ["planning", "approval", "phases", "done"]) assert.equal(validPlan({ stage, dir: "plans/1" })?.stage, stage);
});

test("a plan with no valid stage or folder goes whole", () => {
  for (const bad of [null, "plan", [FULL], { ...FULL, stage: "building" }, { ...FULL, stage: undefined }, { ...FULL, dir: undefined }]) {
    assert.equal(validPlan(bad), undefined, JSON.stringify(bad));
  }
  for (const dir of ["", "/etc", "-x", "plans/../x", "plans//x", "./plans", "plans/.git/x", "a\nb", "a\\b", "p".repeat(201)]) {
    assert.equal(isPlanDir(dir), false, dir);
    assert.equal(validPlan({ ...FULL, dir }), undefined, dir);
  }
  assert.ok(isPlanDir("docs/plans/7-x"));
});

test("each malformed field is dropped alone", () => {
  const without = (field: keyof TaskPlan): Partial<TaskPlan> => {
    const rest = { ...FULL };
    delete rest[field];
    return rest;
  };
  const cases: Array<[keyof TaskPlan, unknown]> = [
    ["change", ""], ["change", 12],
    ["url", ""], ["url", "javascript:alert(1)"], ["url", "https://a b"], ["url", `https://x/${"p".repeat(500)}`],
    ["phase", 0], ["phase", 3], ["phase", 1.5], ["phase", "1"],
    ["gates", "all"], ["gates", true],
    ["approved", { by: "", at: AT, budget: 9 }], ["approved", { by: "a", at: "soon", budget: 9 }], ["approved", { by: "a", at: AT, budget: -1 }],
    ["approved", { by: "a", at: AT, budget: Number.NaN }], ["approved", "alice"],
    ["again", 0], ["again", 6], ["again", 1.5],
    ["invalid", ""], ["invalid", 3],
    // kept only when true
    ["dropped", false], ["dropped", "true"], ["dropped", 1],
  ];
  for (const [field, value] of cases) {
    assert.deepEqual(validPlan({ ...FULL, [field]: value }), without(field), `${field}: ${JSON.stringify(value)}`);
  }
  // the phases are all well-formed or none; with none, `phase` is bounded by 12
  const phases = [
    [], Array.from({ length: 13 }, () => PHASES[0]), [{ ...PHASES[0], file: "phase-1-Bad.md" }], [{ ...PHASES[0], done: 4 }],
    [{ ...PHASES[0], total: 0 }], [{ ...PHASES[0], total: 201, done: 0 }], [{ ...PHASES[0], title: 3 }], [{ ...PHASES[0], title: "t".repeat(161) }],
    [PHASES[0], null], "phase-1",
  ];
  for (const value of phases) {
    assert.deepEqual(validPlan({ ...FULL, phases: value }), without("phases"), JSON.stringify(value).slice(0, 80));
  }
  assert.equal(validPlan({ ...FULL, phases: undefined, phase: 12 })?.phase, 12);
  assert.equal(validPlan({ ...FULL, invalid: "x".repeat(600) })?.invalid?.length, 500);
});

test("the record: the plan loads with it, a bad plan goes alone, a plan waiting for approval waits on approval", () => {
  const threads = validateThreads({
    a: { state: "working", rounds: 1, plan: FULL },
    b: { state: "waiting", rounds: 1, plan: { stage: "approval", dir: "plans/1", invalid: "The plan has no README.md." } },
    c: { state: "waiting", rounds: 1, plan: { stage: "planning", dir: "plans/2" } },
    d: { state: "waiting", rounds: 1, plan: { stage: "approval", dir: "plans/3" }, budget: { limit_usd: 2, spent_usd: 2, hit: "run" } },
    e: { state: "idle", rounds: 1, plan: { stage: "nope", dir: "plans/4" } },
  });
  assert.deepEqual(threads.a?.plan, FULL);
  assert.equal(threads.b?.on, "approval");
  assert.equal(threads.b?.plan?.invalid, "The plan has no README.md.");
  assert.equal(threads.c?.on, "answers");
  assert.equal(threads.d?.on, "budget");
  assert.equal(threads.e?.plan, undefined);
  assert.equal(threads.e?.state, "idle");
});

test("the plan is forgotten when its record goes", () => {
  const old = "2026-01-01T00:00:00.000Z";
  const threads = validateThreads({ k: { state: "done", rounds: 0, closed: old, completed: { state: "merged", change: "12", at: old }, plan: { ...FULL, stage: "done" } } });
  assert.equal(threads.k?.plan?.stage, "done");
  assert.equal(ageCompleted(threads, Date.parse(AT)), 1);
  assert.equal(threads.k, undefined);
});
