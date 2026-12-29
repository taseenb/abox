/**
 * Approval's rules: who waits for it, each refusal (an invalid plan, the day's cap, a gate's
 * budget at or below what was spent), the budget an approval sets (N, the estimate, the run's cap), and the box's
 * `go` refused on a task that waits for nothing to approve.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { approvalBudget, approvalRefusal, approvedText, approveFromBox, awaitingApproval, NOTHING_TO_APPROVE } from "../src/daemon/approve.js";
import type { Deps } from "../src/daemon/deps.js";
import type { ThreadRecord } from "../src/state.js";
import { utcDay } from "../src/budgets.js";

const AT = { source: "fake", thread: "o/a#1", repo: "o/a" };
const NOW = Date.parse("2026-12-19T10:00:00Z");

function deps(record: Partial<ThreadRecord> | undefined, spentToday = 0): Deps {
  return {
    config: { mentions: { prefix: "/abox" }, limits: { max_cost_per_run_usd: 2, max_cost_per_day_usd: 15 }, repos: [] },
    state: { data: { threads: record ? { "fake:o/a#1": { repo: "o/a", ...record } } : {}, spend: { [utcDay(NOW)]: spentToday }, mentions: { pending: [] } }, save: () => {} },
    store: { forThread: () => null },
    modelsUnpriced: false,
    now: () => NOW,
  } as unknown as Deps;
}

const PLAN = { stage: "approval" as const, dir: "plans/1-a", phases: [{ file: "phase-1-a.md", title: "A", done: 0, total: 2 }] };

test("who waits for approval: a plan on approval, a gate; never a held confirmation, a budget wait or another state", () => {
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "approval", plan: PLAN }), AT, "waiting"), true);
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "approval", plan: { ...PLAN, stage: "phases", phase: 2 } }), AT, "waiting"), true, "a gate");
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "answers", plan: { ...PLAN, stage: "phases" } }), AT, "waiting"), false, "a phase's round");
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "confirm", plan: PLAN, confirm: { changes: [], by: "p", at: "", from: "waiting", text: "" } as never }), AT, "waiting"), false);
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "budget", plan: PLAN, budget: { limit_usd: 2, spent_usd: 2, hit: "run" } }), AT, "waiting"), false);
  assert.equal(awaitingApproval(deps({ state: "review", plan: PLAN }), AT, "review"), false);
  assert.equal(awaitingApproval(deps({ state: "waiting", on: "answers" }), AT, "waiting"), false, "no plan");
});

test("refusals: an invalid plan, the day's cap, a gate's budget at or below what the task spent", () => {
  const invalid = deps({ state: "waiting", on: "approval", plan: { stage: "approval", dir: "plans/1-a", invalid: "The plan has no phase file (phase-1-NAME.md)." } });
  assert.equal(approvalRefusal(invalid, AT, {}), "The plan is not valid: the plan has no phase file (phase-1-NAME.md). Reply to change it first.");
  assert.equal(approvalRefusal(deps({ state: "waiting", on: "approval", plan: PLAN }), AT, { budget: 3 }), null);
  assert.match(approvalRefusal(deps({ state: "waiting", on: "approval", plan: PLAN }, 15), AT, {}) ?? "", /The box reached its daily budget of \$15\.00\./);
  const gate = (spent: number) => deps({ state: "waiting", on: "approval", plan: { ...PLAN, stage: "phases", phase: 2 }, budget: { limit_usd: 4, spent_usd: spent } });
  assert.equal(approvalRefusal(gate(3.5), AT, { budget: 6 }), null, "above what was spent");
  assert.equal(approvalRefusal(gate(3.5), AT, { budget: 3 }), "The task spent $3.50 already. Give a budget above that.");
  assert.equal(approvalRefusal(gate(3.5), AT, {}), null, "a gate's go with no budget keeps it");
  const held = deps({ state: "waiting", on: "approval", plan: { ...PLAN, phase: 2, approved: { by: "p", at: "2026-12-19T09:00:00Z", budget: 4 } }, budget: { limit_usd: 4, spent_usd: 3.5 } });
  assert.equal(approvalRefusal(held, AT, { budget: 3 }), "The task spent $3.50 already. Give a budget above that.", "a gate's wait (stage approval, approved kept)");
  assert.equal(approvalRefusal(deps(undefined), AT, {}), NOTHING_TO_APPROVE);
});

test("the budget: N, else the plan's estimate, else the run's cap", () => {
  const d = deps(undefined);
  assert.equal(approvalBudget(d, { estimate: 4 }, 3), 3);
  assert.equal(approvalBudget(d, { estimate: 4 }), 4);
  assert.equal(approvalBudget(d, {}), 2);
  // a person: the reply's mention names them; an admin: in the line
  assert.equal(approvedText(undefined, 3), "Approved, budget $3.00.");
  assert.equal(approvedText("an admin", 3), "Approved by an admin, budget $3.00.");
});

test("the box's go: refused on a task that waits for nothing to approve (an answers wait, review, no task)", async () => {
  for (const record of [{ state: "waiting" as const, on: "answers" as const }, { state: "review" as const, plan: PLAN }, undefined]) {
    assert.deepEqual(await approveFromBox(deps(record), AT, "cli", {}), { answer: "refused", why: NOTHING_TO_APPROVE });
  }
  const invalid = deps({ state: "waiting", on: "approval", plan: { stage: "approval", dir: "plans/1-a", invalid: "No README.md." } });
  assert.deepEqual(await approveFromBox(invalid, AT, "web", { budget: 3 }), { answer: "refused", why: "The plan is not valid: no README.md. Reply to change it first." });
});

test("the box's go on a busy box is refused with the reason and keeps nothing (never `queued`)", async () => {
  const d = deps({ state: "waiting", on: "approval", plan: PLAN });
  Object.assign(d, {
    config: { ...d.config, repos: [{ slug: "o/a", enabled: true }] },
    restartOwed: () => "a harness",
    reload: { checkOwed: false },
  });
  const out = await approveFromBox(d, AT, "cli");
  assert.equal(out?.answer, "refused");
  assert.match(out?.why ?? "", /^The plan is not approved yet: waiting for the harness to restart\. Ask again when a run can start\.$/);
  const record = d.state.data.threads["fake:o/a#1"]!;
  assert.equal(record.plan?.approved, undefined, "nothing kept");
  assert.equal(record.plan?.stage, "approval");
});
