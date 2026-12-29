/**
 * The task's budget: a hit in a build asks the lead to hand off (`ask: "budget"`), and at its idle the run ends with
 * its work kept and the task waits on its budget (`waiting`, `on: budget`), with a comment that says how to go on;
 * `resume budget=+N` raises the limit and keeps the spend; a resume with no budget, `+0` or `+101` is refused; the
 * day's cap refuses a resume until the day's spend is under it; a hit in delivery blocks, and its reason says how to go
 * on; the handoff's grace ends at once past a quarter of the budget (at least $0.50) over the hit. On the rotation rig
 * (`rotate-rig.ts`).
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { budgetBlockReason, utcDay } from "../src/budgets.js";
import { budgetWaitText, carryDelivered, graceMarginUSD, raiseBudget, resumeBudgetRefusal } from "../src/daemon/budgetwait.js";
import { pauseOn, resumeFromBox } from "../src/daemon/control-pause.js";
import { readHandoff } from "../src/daemon/handoffs.js";
import { eventsOf } from "../src/daemon/items.js";
import { BUDGET_PROMPT } from "../src/daemon/pause.js";
import type { ThreadRecord } from "../src/state.js";
import { validateThreads } from "../src/state-threads.js";
import { verbsOf } from "../src/task.js";
import { sessionAt } from "./harness-fixtures.js";
import { building, HANDOFF, idleLead, KEY, pollAt, rig, RUN, T, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1" };

function busyLead(r: Rig): void {
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }, { outcome: null, context: { tokens: 10_000, window: 1_000_000 }, handoff: null }));
}

const replies = (r: Rig): string[] => (eventsOf(r.d, "fake") as unknown as { replies: Array<{ text: string }> }).replies.map((reply) => reply.text);

/** A build over its task's $2 budget: asked, then handed off; the task waits on its budget. */
async function overBudget(r: Rig): Promise<ThreadRecord | undefined> {
  building(r);
  r.d.state.data.threads[KEY]!.budget = { limit_usd: 2, spent_usd: 0 };
  busyLead(r);
  r.h.costs.set("ses_run", 2.04);
  assert.notEqual(await pollAt(r, "12:00:00"), null, "a hit in a build does not block");
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_run", ask: "budget" }]);
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, "budget");
  idleLead(r, 20_000, HANDOFF);
  assert.equal(await pollAt(r, "12:01:00"), null, "the run ended at the handoff");
  return r.d.state.data.threads[KEY];
}

test("a hit in a build hands off and the task waits on its budget, with a comment that says how to go on", async (t) => {
  const r = rig(t);
  const record = await overBudget(r);
  assert.equal(record?.state, "waiting");
  assert.equal(record?.on, "budget");
  assert.deepEqual(record?.budget, { limit_usd: 2, spent_usd: 2.04, hit: "run" });
  assert.equal(readHandoff(r.d, AT)?.reason, "budget");
  assert.equal(r.ledger.find((event) => event.stage === "paused")?.reason, "budget");
  assert.equal(r.ledger.some((event) => event.stage === "blocked"), false);
  assert.ok(replies(r).includes("This task reached its budget of $2.00 ($2.04 spent). Reply `/abox resume budget=+10` to continue with $10 more.\n\n<sub>abox · budget</sub>"));
  assert.deepEqual(verbsOf("waiting", "budget"), { verbs: ["resume", "stop", "status"] });
  // a reload keeps the wait
  const loaded = validateThreads(JSON.parse(JSON.stringify(r.d.state.data.threads)))[KEY];
  assert.deepEqual([loaded?.state, loaded?.on, loaded?.budget?.hit], ["waiting", "budget", "run"]);
});

test("an idle lead is prompted with the budget's reminder; no handoff in 10 minutes: abox's own, and the task waits", async (t) => {
  const r = rig(t);
  building(r);
  r.d.state.data.threads[KEY]!.budget = { limit_usd: 2, spent_usd: 1.5 };
  busyLead(r);
  r.h.costs.set("ses_run", 0.6);
  await pollAt(r, "12:00:00");
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_run", ask: "budget" }], "the task's spend before this run counts");
  assert.notEqual(await pollAt(r, "12:09:59"), null);
  assert.equal(await pollAt(r, "12:10:00"), null);
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  assert.equal(readHandoff(r.d, AT)?.reason, "none");
  assert.equal(r.d.state.data.threads[KEY]?.state, "waiting");
  assert.match(BUDGET_PROMPT, /^\[abox\] This task reached its budget\. Hand off now:\n1\. Settle the task/);
});

test("resume budget=+10 raises the limit and keeps the spend; none, +0 and +101 are refused", async (t) => {
  const r = rig(t);
  await overBudget(r);
  const refusals: Array<[string, RegExp]> = [
    ["go on", /^Add budget to continue: `\/abox resume budget=\+10`\.$/],
    ["budget=+0", /N whole dollars from 1 to 100/],
    ["budget=+101", /N whole dollars from 1 to 100/],
  ];
  for (const [text, why] of refusals) {
    const got = await resumeFromBox(r.d, { ...AT, repo: "o/a" }, "cli", text);
    assert.equal(got?.answer, "refused", text);
    assert.match(got?.why ?? "", why, text);
  }
  assert.match((await resumeFromBox(r.d, { ...AT, repo: "o/a" }, "cli", "", 0))?.why ?? "", /N whole dollars from 1 to 100/, "the box's option too");
  assert.equal(resumeBudgetRefusal(r.d, AT, "budget=+10", undefined), null);
  assert.equal(resumeBudgetRefusal(r.d, AT, "", 10), null, "the box's option");
  const raised = raiseBudget(r.d, AT, 10);
  assert.deepEqual(r.d.state.data.threads[KEY]?.budget, { limit_usd: 12, spent_usd: 2.04, hit: "run" });
  raised.done();
  assert.deepEqual(r.d.state.data.threads[KEY]?.budget, { limit_usd: 12, spent_usd: 2.04 }, "the wait is over once the run began");
  // a pause on a task waiting on its budget is refused with the resume that continues it
  r.d.state.data.threads[KEY]!.budget!.hit = "run";
  assert.match((await pauseOn(r.d, AT, "waiting", "alice")).why, /^It waits for budget\. `\/abox resume budget=\+10` continues it/);
});

test("the day's cap: a hit waits with its own words; a resume is refused until the day's spend is under the cap", async (t) => {
  const r = rig(t);
  building(r);
  r.d.state.data.threads[KEY]!.budget = { limit_usd: 2, spent_usd: 0 };
  busyLead(r);
  r.d.state.data.spend[utcDay(T("12:00:00"))] = 15;
  await pollAt(r, "12:00:00");
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_run", ask: "budget" }]);
  idleLead(r, 20_000, HANDOFF);
  await pollAt(r, "12:01:00");
  const record = r.d.state.data.threads[KEY];
  assert.deepEqual([record?.state, record?.on, record?.budget?.hit], ["waiting", "budget", "day"]);
  const words =
    "The box reached its daily budget of $15.00. The task continues when you resume it after the day's spend is under the cap (UTC), or after an admin raises `limits.max_cost_per_day_usd`.";
  assert.ok(replies(r).includes(`${words}\n\n<sub>abox · budget</sub>`));
  assert.equal(budgetWaitText(r.d, { ...record!, budget: record!.budget! }), words);
  const refused = await resumeFromBox(r.d, { ...AT, repo: "o/a" }, "cli", "");
  assert.deepEqual([refused?.answer, refused?.why], ["refused", words]);
  // the next UTC day: accepted (no budget needed for a day's wait)
  r.clock.now = T("12:00:00") + 86_400_000;
  assert.equal(resumeBudgetRefusal(r.d, AT, "", undefined), null);
});

test("a hit in delivery blocks, and its reason says how to go on", async (t) => {
  const r = rig(t);
  const run = building(r);
  r.d.state.data.threads[KEY]!.budget = { limit_usd: 2, spent_usd: 0 };
  run.phase = "delivering";
  r.d.store.save(run);
  busyLead(r);
  r.h.costs.set("ses_run", 2.5);
  assert.equal(await pollAt(r, "12:00:00"), null);
  assert.deepEqual(r.h.handoffOps, [], "no session to hand off");
  const blocked = r.ledger.find((event) => event.stage === "blocked");
  assert.match(String(blocked?.reason), /^run budget reached: this run spent \$2\.50, over the limit of \$2\.00 .* Comment `\/abox retry` to run it again with a new budget\.$/);
  assert.equal(r.d.state.data.threads[KEY]?.state, "blocked");
  assert.match(budgetBlockReason({ kind: "day", spentUSD: 15, limitUSD: 15 }, "/abox"), /Comment `\/abox retry` after that to run it again\.$/);
});

test("a hit in the delivery of an approved plan's phase names the plan's budget, and the resume that adds to it", async (t) => {
  const r = rig(t);
  const run = building(r);
  const record = r.d.state.data.threads[KEY]!;
  record.budget = { limit_usd: 9, spent_usd: 7 };
  record.plan = { stage: "phases", dir: "plans/1-a", phase: 1, approved: { by: "fake:alice", at: "2026-11-22T10:00:00.000Z", budget: 9 } };
  run.phase = "delivering";
  r.d.store.save(run);
  busyLead(r);
  r.h.costs.set("ses_run", 2.5);
  assert.equal(await pollAt(r, "12:00:00"), null);
  const blocked = r.ledger.find((event) => event.stage === "blocked");
  assert.match(String(blocked?.reason), /^run budget reached: the plan spent \$9\.50, over its approved budget of \$9\.00\. /);
  assert.match(String(blocked?.recover), /abox then says which \/abox resume budget=\+N continues it\.$/);
  assert.deepEqual(record.budget, { limit_usd: 9, spent_usd: 9.5 }, "its retry waits for budget");
});

/** A build hit its task's budget of `limit` at a cost of `hit` (asked to hand off); then each cost in turn, a tick each. */
async function graceRun(t: { after: (fn: () => void) => void }, limit: number, hit: number): Promise<Rig> {
  const r = rig(t);
  building(r);
  r.d.state.data.threads[KEY]!.budget = { limit_usd: limit, spent_usd: 0 };
  busyLead(r);
  r.h.costs.set("ses_run", hit);
  await pollAt(r, "12:00:00");
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_run", ask: "budget" }]);
  return r;
}

test("the handoff's grace ends at once past a quarter of the budget over the hit; under it the grace goes on", async (t) => {
  const r = await graceRun(t, 10, 10.04);
  r.h.costs.set("ses_run", 12.5);
  assert.notEqual(await pollAt(r, "12:01:00"), null, "$2.46 over the hit, under the $2.50 margin: the grace goes on");
  assert.deepEqual(r.h.interrupts, []);
  r.h.costs.set("ses_run", 12.6);
  assert.equal(await pollAt(r, "12:02:00"), null, "past the margin, long before the 10 minutes: the grace ends");
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  assert.equal(readHandoff(r.d, AT)?.reason, "none");
  const record = r.d.state.data.threads[KEY];
  assert.deepEqual([record?.state, record?.on, record?.budget?.spent_usd], ["waiting", "budget", 12.6]);
  assert.ok(replies(r).includes("This task reached its budget of $10.00 ($12.60 spent). Reply `/abox resume budget=+10` to continue with $10 more.\n\n<sub>abox · budget</sub>"));
});

test("the grace's margin is at least $0.50; a day's hit counts the day's spend over its cap", async (t) => {
  assert.deepEqual([graceMarginUSD(1), graceMarginUSD(2), graceMarginUSD(10)], [0.5, 0.5, 2.5]);
  const r = await graceRun(t, 1, 1.04);
  r.h.costs.set("ses_run", 1.5);
  assert.notEqual(await pollAt(r, "12:01:00"), null, "$0.46 over a $1 budget's hit: under the $0.50 floor");
  r.h.costs.set("ses_run", 1.6);
  assert.equal(await pollAt(r, "12:02:00"), null, "$0.56 over it: the grace ends");
  assert.equal(r.d.state.data.threads[KEY]?.state, "waiting");

  const day = rig(t);
  building(day);
  day.d.state.data.threads[KEY]!.budget = { limit_usd: 2, spent_usd: 0 };
  busyLead(day);
  day.d.state.data.spend[utcDay(T("12:00:00"))] = 15;
  await pollAt(day, "12:00:00");
  day.h.costs.set("ses_run", 0.4);
  assert.notEqual(await pollAt(day, "12:01:00"), null, "the day's spend $0.40 over its cap: the grace goes on");
  day.h.costs.set("ses_run", 0.6);
  assert.equal(await pollAt(day, "12:02:00"), null, "$0.60 over the day's cap: the grace ends");
  assert.deepEqual([day.d.state.data.threads[KEY]?.state, day.d.state.data.threads[KEY]?.budget?.hit], ["waiting", "day"]);
});

test("a delivered run's cost is added to its task's budget once: a restart delivers again", (t) => {
  const r = rig(t);
  const run = building(r);
  const record = r.d.state.data.threads[KEY]!;
  record.budget = { limit_usd: 9, spent_usd: 3 };
  Object.assign(run, { cost_usd: 1.5, delivery: {} });
  carryDelivered(r.d, run);
  carryDelivered(r.d, run);
  assert.deepEqual(record.budget, { limit_usd: 9, spent_usd: 4.5 });
});
