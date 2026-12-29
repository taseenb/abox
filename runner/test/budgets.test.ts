import { NO_HOST_EXTENSIONS, NO_HOST_INSTANCE } from "./isolate-host.js";
import { recoveryOf } from "../src/run/blockclass.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import {
  accrueCost,
  budgetBlockReason,
  budgetHit,
  costBreakdown,
  dailyRefusal,
  dayCapReached,
  formatUSD,
  isBudgetReason,
  isRunBudgetReason,
  LEDGER_PATHS_MAX,
  LEDGER_SESSIONS_MAX,
  ledgerPaths,
  ledgerSessionFields,
  ledgerSessions,
  costExtras,
  limitLine,
  noteActivity,
  noteProgress,
  noteUnpriced,
  outputTokens,
  pricedUSD,
  unpricedModels,
  settleRun,
  spendOn,
  utcDay,
  type RunCost,
  type SessionCost,
} from "../src/budgets.js";
import { costNotices } from "../src/notices.js";
import { StateStore } from "../src/state.js";

test("utcDay is the UTC calendar day, whatever the local zone", () => {
  assert.equal(utcDay(Date.parse("2026-11-01T23:59:59.999Z")), "2026-11-01");
  assert.equal(utcDay(Date.parse("2026-11-02T00:00:00.000Z")), "2026-11-02");
  assert.equal(utcDay(Date.parse("2026-01-05T00:30:00+05:00")), "2026-01-04", "00:30 at +05:00 is still the day before in UTC");
});

test("pricedUSD: an unpriced session's figure is never charged (a subscription's estimate, a free model)", () => {
  const row = (costUSD: number, unpriced: boolean): SessionCost => ({ id: "s", agent: "lead", parent: null, model: "a/b", costUSD, tokens: { input: 1, output: 1 }, unpriced });
  assert.equal(pricedUSD({ totalUSD: 0.7, sessions: [row(0.5, false), row(0.2, false)] }), 0.7);
  assert.equal(pricedUSD({ totalUSD: 0.75, sessions: [row(0.5, true), row(0.25, false)] }), 0.25);
  assert.equal(pricedUSD({ totalUSD: 0.5, sessions: [row(0.5, true)] }), 0);
  assert.equal(pricedUSD({ totalUSD: 0, sessions: [row(0, true)] }), 0);
});

test("accrueCost: spend grows by what the run spent since the last look, prior sessions included", () => {
  const spend: Record<string, number> = {};
  const run: { cost_prior_usd?: number; cost_usd?: number } = { cost_prior_usd: 0.25 };
  const noon = Date.parse("2026-11-01T12:00:00Z");

  assert.equal(accrueCost(spend, run, 0.1, noon), 0.35, "the first look sees prior + live");
  assert.equal(run.cost_usd, 0.35);
  assert.equal(spend["2026-11-01"], 0.35);

  assert.ok(Math.abs(accrueCost(spend, run, 0.4, noon) - 0.3) < 1e-9, "only the increase is added");
  assert.ok(Math.abs((spend["2026-11-01"] ?? 0) - 0.65) < 1e-9);
  assert.equal(run.cost_usd, 0.65);
});

test("accrueCost: a lower reading never lowers the total (a child row can vanish)", () => {
  const spend: Record<string, number> = {};
  const run: { cost_usd?: number } = {};
  const noon = Date.parse("2026-11-01T12:00:00Z");
  accrueCost(spend, run, 1, noon);

  assert.equal(accrueCost(spend, run, 0.4, noon), 0);
  assert.equal(run.cost_usd, 1);
  assert.equal(spend["2026-11-01"], 1);
});

test("accrueCost: spend lands on the UTC day it happened, so the next day starts at zero", () => {
  const spend: Record<string, number> = {};
  const run: { cost_usd?: number } = {};
  accrueCost(spend, run, 1, Date.parse("2026-11-01T23:59:50Z"));
  accrueCost(spend, run, 1.5, Date.parse("2026-11-02T00:00:05Z"));

  assert.equal(spend["2026-11-01"], 1);
  assert.equal(spend["2026-11-02"], 0.5);
  assert.equal(spendOn(spend, Date.parse("2026-11-02T00:00:06Z")), 0.5);
  assert.equal(spendOn(spend, Date.parse("2026-11-03T00:00:00Z")), 0, "a day with no spend reads zero");
});

test("accrueCost keeps 14 days of spend for status and drops the rest", () => {
  const spend: Record<string, number> = {};
  for (let day = 1; day <= 20; day += 1) {
    spend[`2026-10-${String(day).padStart(2, "0")}`] = 1;
  }
  accrueCost(spend, {}, 0.5, Date.parse("2026-10-20T12:00:00Z"));

  const days = Object.keys(spend).sort();
  assert.equal(days.length, 14);
  assert.equal(days[0], "2026-10-07");
  assert.equal(days.at(-1), "2026-10-20");
});

test("settleRun moves the finished sessions into the prior cost without changing the total", () => {
  const spend: Record<string, number> = {};
  const run: { cost_prior_usd?: number; cost_usd?: number; cost_prior_sessions?: SessionCost[] } = {};
  const noon = Date.parse("2026-11-01T12:00:00Z");
  const triage: RunCost = {
    totalUSD: 0.0005,
    sessions: [{ id: "ses_triage", agent: "triage", parent: null, model: "deepseek/deepseek-flash", costUSD: 0.0005, tokens: { input: 10, output: 5 }, unpriced: false }],
    unpriced: false,
  };
  accrueCost(spend, run, triage.totalUSD, noon);

  settleRun(run, triage);
  assert.equal(run.cost_prior_usd, 0.0005);
  assert.deepEqual(run.cost_prior_sessions?.map((entry) => entry.id), ["ses_triage"]);

  assert.equal(accrueCost(spend, run, 0, noon), 0);
  assert.equal(run.cost_usd, 0.0005);
  assert.equal(accrueCost(spend, run, 0.002, noon), 0.002);
  assert.ok(Math.abs((run.cost_usd ?? 0) - 0.0025) < 1e-9);

  // Settling twice for the same session would double count; the caller settles once.
});

const LIMITS = { max_cost_per_run_usd: 2, max_cost_per_day_usd: 15 };

test("budgetHit: the per-run cap fires above the limit, not at it", () => {
  assert.equal(budgetHit(LIMITS, 2, 0), null);
  const hit = budgetHit(LIMITS, 2.01, 3);
  assert.deepEqual(hit, { kind: "run", spentUSD: 2.01, limitUSD: 2 });
});

test("budgetHit: the daily cap fires once the day reaches the limit", () => {
  assert.equal(budgetHit(LIMITS, 0.5, 14.99), null);
  assert.deepEqual(budgetHit(LIMITS, 0.5, 15), { kind: "day", spentUSD: 15, limitUSD: 15 });
});

test("budgetHit: the run cap is reported first when both are over", () => {
  assert.equal(budgetHit(LIMITS, 5, 20)?.kind, "run");
});

test("budgetHit: 0 disables a cap, and a run that costs nothing never hits", () => {
  assert.equal(budgetHit({ max_cost_per_run_usd: 0, max_cost_per_day_usd: 15 }, 100, 1), null);
  assert.equal(budgetHit({ max_cost_per_run_usd: 2, max_cost_per_day_usd: 0 }, 1, 1000), null);
  assert.equal(budgetHit({ max_cost_per_run_usd: 0, max_cost_per_day_usd: 0 }, 1e6, 1e6), null);
  assert.equal(budgetHit(LIMITS, 0, 0), null, "an unpriced run adds zero, so no cap can fire for it");
});

test("formatUSD shows cents, and four places for amounts under a cent", () => {
  assert.equal(formatUSD(0), "$0.00");
  assert.equal(formatUSD(0.0071), "$0.0071");
  assert.equal(formatUSD(0.5), "$0.50");
  assert.equal(formatUSD(2), "$2.00");
  assert.equal(formatUSD(12.5), "$12.50");
});

test("the budget wording names the number, the limit and the setting, and never starts a line with the mention prefix", () => {
  const run = budgetBlockReason({ kind: "run", spentUSD: 2.31, limitUSD: 2 }, "/abox");
  assert.match(run, /^run budget reached: this run spent \$2\.31, over the limit of \$2\.00/);
  assert.match(run, /limits\.max_cost_per_run_usd/);
  assert.match(run, /Comment `\/abox retry` to run it again with a new budget\.$/);
  assert.equal(isBudgetReason(run), true);

  // an approved plan's budget is not the run's setting, and its retry starts no new one
  const plan = budgetBlockReason({ kind: "run", spentUSD: 9.2, limitUSD: 9 }, "/abox", true);
  assert.equal(plan, "run budget reached: the plan spent $9.20, over its approved budget of $9.00. Comment `/abox retry`, then `/abox resume budget=+10` to continue with $10 more.");
  assert.equal(isRunBudgetReason(plan), true);
  // the amount named is one a resume takes, and past the most one adds it says so; the steps name none
  const over = (spentUSD: number): string => budgetBlockReason({ kind: "run", spentUSD, limitUSD: 45 }, "/abox", true);
  assert.match(over(60), /`\/abox resume budget=\+16` to continue with \$16 more\.$/);
  assert.match(over(145), /The task needs \$101 more, and one resume adds at most \$100, so no resume can continue it\. `\/abox stop` ends it\.$/);
  assert.equal(recoveryOf(over(60)).at(-1), "Recover: reply to try again. abox then says which /abox resume budget=+N continues it.");

  const day = budgetBlockReason({ kind: "day", spentUSD: 15.2, limitUSD: 15 }, "/abox");
  assert.match(day, /^daily budget reached: \$15\.20 of \$15\.00 spent today/);
  assert.match(day, /00:00 UTC/);
  assert.equal(isBudgetReason(day), true);
  assert.equal(isBudgetReason("tests failed: x"), false);

  const refusal = dailyRefusal(15.2, 15, "/abox");
  assert.match(refusal, /daily budget reached: \$15\.20 of \$15\.00/);
  assert.match(refusal, /resets at 00:00 UTC/);
  assert.match(refusal, /`\/abox`/);
  for (const text of [run, day, refusal]) {
    assert.equal(text.split("\n").some((line) => line.trimStart().startsWith("/abox")), false);
  }
});

test("noteUnpriced records each model once with the day it was last seen and forgets old ones", () => {
  const seen: Record<string, string> = { "acme/old": "2026-10-01T00:00:00.000Z" };
  const now = Date.parse("2026-11-01T12:00:00Z");

  noteUnpriced(seen, ["acme/fast", "acme/fast", "acme/slow"], now);

  assert.deepEqual(Object.keys(seen).sort(), ["acme/fast", "acme/slow"]);
  assert.equal(seen["acme/fast"], "2026-11-01T12:00:00.000Z");
});

function tempState(): { dir: string; store: StateStore } {
  const dir = mkdtempSync(join(tmpdir(), "budgets-state-"));
  return { dir, store: new StateStore(join(dir, "state.json")) };
}

test("state: spend and the unpriced record round-trip, and a state without them loads empty", (t) => {
  const { dir, store } = tempState();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = store.load();
  assert.deepEqual(state.spend, {});
  assert.deepEqual(state.unpriced_models, {});

  state.spend["2026-11-01"] = 1.25;
  state.unpriced_models["acme/fast"] = "2026-11-01T10:00:00.000Z";
  store.save(state);

  const again = store.load();
  assert.deepEqual(again.spend, { "2026-11-01": 1.25 });
  assert.deepEqual(again.unpriced_models, { "acme/fast": "2026-11-01T10:00:00.000Z" });
  assert.equal(again.schema_version, 1, "the state schema does not move");
});

test("state: a malformed spend entry is dropped, the rest kept", (t) => {
  const { dir, store } = tempState();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const raw = {
    ...store.load(),
    spend: { "2026-11-01": 2, "not-a-day": 5, "2026-11-02": -1, "2026-11-03": "9", "2026-11-04": null },
    unpriced_models: { "acme/fast": "2026-11-01T10:00:00.000Z", "acme/bad": "yesterday", "acme/num": 4 },
  };
  writeFileSync(store.file, JSON.stringify(raw));

  const state = store.load();
  assert.deepEqual(state.spend, { "2026-11-01": 2 });
  assert.deepEqual(state.unpriced_models, { "acme/fast": "2026-11-01T10:00:00.000Z" });
});

test("state: a restart mid-run keeps the settled cost, the run total and the settled sessions", (t) => {
  const { dir, store } = tempState();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = store.load();
  const settled: SessionCost = {
    id: "ses_triage",
    agent: "triage",
    parent: null,
    model: "deepseek/deepseek-flash",
    costUSD: 0.0005,
    tokens: { input: 10, output: 5 },
    unpriced: false,
  };
  state.runs = [{
    run_id: "run1",
    source: "github",
    thread: "o/r#1",
    repo: "o/r",
    number: 1,
    title: "t",
    phase: "building",
    session_id: "ses_lead",
    branch: "agent/issue-1-t",
    base: "main",
    change: null,
    started_at: "2026-11-01T10:00:00.000Z",
    timeout_at: "2026-11-01T11:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    cost_prior_usd: 0.0005,
    cost_usd: 0.0031,
    cost_prior_sessions: [settled],
  }];
  store.save(state);

  const active = store.load().runs[0];
  assert.equal(active?.cost_prior_usd, 0.0005);
  assert.equal(active?.cost_usd, 0.0031);
  assert.deepEqual(active?.cost_prior_sessions, [settled]);
});

test("state: a nonsense cost on the active run is dropped rather than trusted", (t) => {
  const { dir, store } = tempState();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = store.load();
  state.runs = [{
    run_id: "run1", source: "github", thread: "o/r#1", repo: "o/r", number: 1, title: "t", phase: "building", session_id: "ses_lead",
    branch: "b", base: "main", change: null, started_at: "2026-11-01T10:00:00.000Z", timeout_at: "2026-11-01T11:00:00.000Z",
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false,
    verdict: null, resume_sent: false, wake_at: null,
  }];
  const raw = JSON.parse(JSON.stringify(state));
  raw.runs[0].cost_prior_usd = "lots";
  raw.runs[0].cost_usd = -3;
  raw.runs[0].cost_prior_sessions = [{ id: 7 }, { id: "ses_ok", agent: null, parent: null, model: null, costUSD: 1, tokens: { input: 1, output: 1 }, unpriced: false }];
  writeFileSync(store.file, JSON.stringify(raw));

  const active = store.load().runs[0];
  assert.equal(active?.cost_prior_usd, undefined);
  assert.equal(active?.cost_usd, undefined);
  assert.deepEqual(active?.cost_prior_sessions?.map((entry) => entry.id), ["ses_ok"]);
});

test("noteProgress: the first look stamps the run; only more output or more cost moves the stamp", () => {
  const run: { last_progress_at?: string; output_tokens?: number; cost_usd?: number } = {};
  const at = (minutes: number): number => Date.parse("2026-11-01T10:00:00Z") + minutes * 60_000;
  const iso = (minutes: number): string => new Date(at(minutes)).toISOString();

  assert.equal(noteProgress(run, 0, 0, at(0)), false, "a run that has produced nothing yet has not moved");
  assert.equal(run.last_progress_at, iso(0), "but it is stamped, so the clock starts at the first look");

  assert.equal(noteProgress(run, 0, 0, at(5)), false);
  assert.equal(run.last_progress_at, iso(0), "no new output and no new cost: the stamp stays");

  assert.equal(noteProgress(run, 0, 40, at(6)), true, "output tokens rose");
  assert.equal(run.last_progress_at, iso(6));
  assert.equal(run.output_tokens, 40);

  assert.equal(noteProgress(run, 0, 40, at(9)), false);
  assert.equal(run.last_progress_at, iso(6));

  assert.equal(noteProgress(run, 0.002, 40, at(10)), true, "cost rose with the tokens flat (reasoning, an unpriced turn)");
  assert.equal(run.last_progress_at, iso(10));
});

test("noteActivity: the newest of the harness's activity over the tree, else of updated and the root's; never before the start, past now or back", () => {
  const at = (minutes: number): number => Date.parse("2026-11-01T10:00:00Z") + minutes * 60_000;
  const iso = (minutes: number): string => new Date(at(minutes)).toISOString();
  const cost = (extra: Partial<RunCost>): RunCost => ({ totalUSD: 0, sessions: [], unpriced: false, ...extra });
  const run: { started_at: string; last_activity_at?: string } = { started_at: iso(0) };

  noteActivity(run, cost({ activity: { ses_root: at(2), ses_child: at(4) } }), at(1), at(5));
  assert.equal(run.last_activity_at, iso(4), "the newest session of the tree, the root's own updated not read beside activity");
  noteActivity(run, cost({ activity: { ses_root: at(3) } }), at(9), at(6));
  assert.equal(run.last_activity_at, iso(4), "an older answer does not move it back");
  noteActivity(run, cost({ activity: { ses_root: at(30) } }), at(0), at(7));
  assert.equal(run.last_activity_at, iso(7), "never past now");

  const plain: { started_at: string; last_activity_at?: string } = { started_at: iso(0) };
  noteActivity(plain, cost({ updated: { ses_child: at(3) } }), at(2), at(5));
  assert.equal(plain.last_activity_at, iso(3), "without activity: the newest updated");
  noteActivity(plain, cost({}), at(4), at(5));
  assert.equal(plain.last_activity_at, iso(4), "without either (the lead alone): the root's updated");

  const old: { started_at: string; last_activity_at?: string } = { started_at: iso(10) };
  noteActivity(old, cost({ activity: { ses_old: at(1) } }), at(1), at(11));
  assert.equal(old.last_activity_at, iso(10), "a session idle since before the run: the run's start");
  noteActivity(old, cost({ activity: "soon" as unknown as Record<string, number> }), at(1), at(12));
  assert.equal(old.last_activity_at, iso(10), "a malformed map gives no time");
});

test("noteProgress: a count that falls (a child row went missing) is not progress and is not forgotten", () => {
  const run: { last_progress_at?: string; output_tokens?: number } = { output_tokens: 90, last_progress_at: "2026-11-01T10:00:00.000Z" };
  assert.equal(noteProgress(run, 0, 60, Date.parse("2026-11-01T10:30:00Z")), false);
  assert.equal(run.output_tokens, 90);
  assert.equal(run.last_progress_at, "2026-11-01T10:00:00.000Z");
  assert.equal(noteProgress(run, 0, 91, Date.parse("2026-11-01T10:31:00Z")), true, "the high-water mark is what must be beaten");
});

test("outputTokens: the run's output is its settled sessions plus the tree in flight", () => {
  const settled = [session("ses_t", "triage", null, 0.001, { tokens: { input: 100, output: 30 } })];
  const live = [
    session("ses_l", "lead", null, 0.01, { tokens: { input: 900, output: 200 } }),
    session("ses_b", "builder", "ses_l", 0.02, { tokens: { input: 400, output: 70 } }),
  ];
  assert.equal(outputTokens(settled, live), 300);
  assert.equal(outputTokens([], []), 0);
  assert.equal(outputTokens([], [...settled, ...live]), outputTokens(settled, live));
});

const session = (id: string, agent: string, parent: string | null, costUSD: number, over: Partial<SessionCost> = {}): SessionCost => ({
  id,
  agent,
  parent,
  model: "deepseek/deepseek-flash",
  costUSD,
  tokens: { input: 10, output: 5 },
  unpriced: false,
  ...over,
});

test("costBreakdown groups sessions by stage and model, in the order the stages first appear", () => {
  const cost: RunCost = {
    totalUSD: 0.0121,
    unpriced: false,
    sessions: [
      session("t", "triage", null, 0.0005, { model: "acme/small" }),
      session("l", "lead", null, 0.0024),
      session("b", "builder", "l", 0.0043),
      session("r1", "reviewer", "l", 0.0021),
      session("r2", "reviewer", "l", 0.0028),
    ],
  };

  assert.deepEqual(costBreakdown(cost), [
    { agent: "triage", model: "acme/small", costUSD: 0.0005, sessions: 1, unpriced: false },
    { agent: "lead", model: "deepseek/deepseek-flash", costUSD: 0.0024, sessions: 1, unpriced: false },
    { agent: "builder", model: "deepseek/deepseek-flash", costUSD: 0.0043, sessions: 1, unpriced: false },
    { agent: "reviewer", model: "deepseek/deepseek-flash", costUSD: 0.0049, sessions: 2, unpriced: false },
  ]);
});

test("costBreakdown names a session without an agent or a model", () => {
  const cost: RunCost = { totalUSD: 1, unpriced: false, sessions: [session("x", "", null, 1, { agent: null, model: null })] };
  assert.deepEqual(costBreakdown(cost), [{ agent: "session", model: null, costUSD: 1, sessions: 1, unpriced: false }]);
});



test("unpricedModels lists each model that used tokens without a cost once", () => {
  const cost: RunCost = {
    totalUSD: 0.1,
    unpriced: true,
    sessions: [
      session("a", "lead", null, 0, { model: "acme/free", unpriced: true }),
      session("b", "builder", "a", 0, { model: "acme/free", unpriced: true }),
      session("c", "reviewer", "a", 0.1, { model: "acme/paid" }),
      session("d", "triage", null, 0, { model: null, unpriced: true }),
    ],
  };
  assert.deepEqual(unpricedModels(cost), ["acme/free", "an unnamed model"]);
});

test("the suite does not read the host's instance manifest nor its extensions' summary (isolate-host)", () => {
  assert.equal(process.env.ABOX_INSTANCE, NO_HOST_INSTANCE);
  assert.equal(existsSync(NO_HOST_INSTANCE), false);
  assert.equal(process.env.ABOX_EXTENSIONS, NO_HOST_EXTENSIONS);
  assert.equal(existsSync(NO_HOST_EXTENSIONS), false);
  assert.deepEqual(costNotices(), []);
  assert.equal(costExtras({ runUSD: 5, unpriced: false, limitUSD: 2 }), "Over the per-run limit of $2.00.");
});

test("limitLine shows the figure against its limit, or says there is no limit", () => {
  assert.equal(limitLine(0.4, 15), "$0.40 of $15.00");
  assert.equal(limitLine(0.4, 0), "$0.40 (no limit)");
});

test("ledgerSessions is the compact per-session record, with the unpriced flag only when set", () => {
  const rows = ledgerSessions([session("l", "lead", null, 0.0024), session("b", "builder", "l", 0, { unpriced: true })]);
  const tokens = { input: 10, output: 5, reasoning: 0, cache_read: 0, cache_write: 0 };
  assert.deepEqual(rows, [
    { id: "l", agent: "lead", parent: null, model: "deepseek/deepseek-flash", cost_usd: 0.0024, tokens },
    { id: "b", agent: "builder", parent: "l", model: "deepseek/deepseek-flash", cost_usd: 0, tokens, unpriced: true },
  ]);
});

test("ledgerSessions keeps each session's span, its variant and every token kind", () => {
  const rows = ledgerSessions([
    session("l", "lead", null, 0.5, {
      variant: "high",
      startedAt: "2026-11-18T10:00:00.000Z",
      endedAt: "2026-11-18T10:05:00.000Z",
      tokens: { input: 100, output: 50, reasoning: 20, cacheRead: 400, cacheWrite: 30 },
    }),
    session("b", "builder", "l", 0.1, { startedAt: "2026-11-18T10:01:00.000Z" }),
  ]);
  assert.deepEqual(rows[0], {
    id: "l",
    agent: "lead",
    parent: null,
    model: "deepseek/deepseek-flash",
    variant: "high",
    started_at: "2026-11-18T10:00:00.000Z",
    ended_at: "2026-11-18T10:05:00.000Z",
    cost_usd: 0.5,
    tokens: { input: 100, output: 50, reasoning: 20, cache_read: 400, cache_write: 30 },
  });
  assert.equal(rows[1]?.started_at, "2026-11-18T10:01:00.000Z");
  assert.equal("ended_at" in (rows[1] ?? {}), false, "a session still working has no end");
  assert.equal("variant" in (rows[1] ?? {}), false);
});

test("a closing line lists at most 64 sessions and counts the rest with their cost", () => {
  const many = Array.from({ length: LEDGER_SESSIONS_MAX + 3 }, (_, i) => session(`s${i}`, "builder", "l", 0.25));
  const fields = ledgerSessionFields(many);
  assert.equal((fields.sessions as unknown[]).length, LEDGER_SESSIONS_MAX);
  assert.deepEqual(fields.sessions_more, { count: 3, cost_usd: 0.75 });
  const few = ledgerSessionFields(many.slice(0, 2));
  assert.equal((few.sessions as unknown[]).length, 2);
  assert.equal("sessions_more" in few, false);
});

test("ledgerSessions: a session's state (status.json's agents) is never in the ledger", () => {
  const active: SessionCost = { id: "s", agent: "builder", parent: null, model: "p/m", costUSD: 0.1, tokens: { input: 1, output: 1 }, unpriced: false, state: "active" };
  assert.equal("state" in (ledgerSessions([active])[0] as object), false);
});

test("a delivery's paths are the first 200, the rest counted", () => {
  const paths = Array.from({ length: LEDGER_PATHS_MAX + 5 }, (_, i) => `src/f${i}.ts`);
  assert.deepEqual(ledgerPaths(paths), { paths: paths.slice(0, LEDGER_PATHS_MAX), paths_more: 5 });
  assert.deepEqual(ledgerPaths(["a", "b"]), { paths: ["a", "b"] });
});

test("state: a settled session keeps its fields, and one with a malformed time is dropped", (t) => {
  const { dir, store } = tempState();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = store.load();
  const good = session("g", "lead", null, 0.1, {
    variant: "high",
    startedAt: "2026-11-18T10:00:00.000Z",
    endedAt: "2026-11-18T10:02:00.000Z",
    tokens: { input: 1, output: 2, reasoning: 3, cacheRead: 4, cacheWrite: 5 },
  });
  const bad = session("b", "lead", null, 0.1, { startedAt: "yesterday" });
  const badState = session("c", "lead", null, 0.1, { state: "sleeping" as never });
  state.runs = [{
    run_id: "run1", source: "github", thread: "o/r#1", repo: "o/r", number: 1, title: "t", phase: "building", session_id: "ses_lead", branch: "agent/issue-1-t",
    base: "main", change: null, started_at: "2026-11-01T10:00:00.000Z", timeout_at: "2026-11-01T11:00:00.000Z",
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false,
    verdict: null, resume_sent: false, wake_at: null, cost_prior_sessions: [good, bad, badState],
  }];
  store.save(state);
  assert.deepEqual(store.load().runs[0]?.cost_prior_sessions, [good]);
});

test("dayCapReached gives today's spend once it reaches the limit, and never when the limit is off", () => {
  const noon = Date.parse("2026-11-01T12:00:00Z");
  const spend = { "2026-11-01": 15, "2026-10-31": 99 };
  assert.equal(dayCapReached(LIMITS, spend, noon), 15);
  assert.equal(dayCapReached(LIMITS, { "2026-11-01": 14.99 }, noon), null);
  assert.equal(dayCapReached(LIMITS, spend, Date.parse("2026-11-02T00:00:00Z")), null, "a new UTC day starts at zero");
  assert.equal(dayCapReached({ ...LIMITS, max_cost_per_day_usd: 0 }, spend, noon), null);
});

test("the budget wording keeps the figures apart when they round to the same cents", () => {
  const run = budgetBlockReason({ kind: "run", spentUSD: 2.004, limitUSD: 2 }, "/abox");
  assert.match(run, /this run spent \$2\.0040, over the limit of \$2\.00/);
  const day = budgetBlockReason({ kind: "day", spentUSD: 15.003, limitUSD: 15 }, "/abox");
  assert.match(day, /\$15\.0030 of \$15\.00 spent today/);
  assert.match(dailyRefusal(15.003, 15, "/abox"), /\$15\.0030 of \$15\.00/);
});

test("isRunBudgetReason tells the two budget reasons apart without a string of its own", () => {
  assert.equal(isRunBudgetReason(budgetBlockReason({ kind: "run", spentUSD: 3, limitUSD: 2 }, "/abox")), true);
  assert.equal(isRunBudgetReason(budgetBlockReason({ kind: "day", spentUSD: 16, limitUSD: 15 }, "/abox")), false);
  assert.equal(isRunBudgetReason("tests failed: x"), false);
});

