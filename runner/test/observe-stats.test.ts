/**
 * `/api/stats` per model, provider and role with each step's times, `/api/live`'s agents; a run whose trail and diff
 * are pruned keeps its timeline and statistics.
 */
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";

import { BadQuery, Index, INDEX_VERSION } from "../src/observe/index.js";
import { live, overview } from "../src/observe/overview.js";
import { stats, STEP_ORDER } from "../src/observe/stats.js";
import type { StatsBy } from "../src/observe/types.js";
import { DELIVERY_STEPS } from "../src/run/verify.js";
import type { Ev } from "./ledger-fixture.js";
import { makeState, type TestState } from "./observe-state.js";

const NOW = Date.parse("2026-11-03T12:00:00Z");
const R_A = "20261102T100000000-aaaa0001";
const R_B = "20261102T120000000-bbbb0002";
const R_C = "20261101T090000000-cccc0003";
const R_D = "20261102T150000000-dddd0004";

const tokens = (input: number, output: number, reasoning = 0, cache_read = 0, cache_write = 0) => ({ input, output, reasoning, cache_read, cache_write });
const span = (from: string, to: string) => ({ started_at: from, ended_at: to });

function ledger(): string {
  const ev = (run_id: string, repo: string, issue: number, ts: string, stage: string, extra: Record<string, unknown> = {}): Ev => ({ ts, run_id, source: "github", thread: `${repo}#${issue}`, repo, stage, ...extra });
  const a = (ts: string, stage: string, extra?: Record<string, unknown>) => ev(R_A, "acme/web", 1, `2026-11-02T${ts}Z`, stage, extra);
  const b = (ts: string, stage: string, extra?: Record<string, unknown>) => ev(R_B, "acme/api", 2, `2026-11-02T${ts}Z`, stage, extra);
  const step = (at: (ts: string, stage: string, extra?: Record<string, unknown>) => Ev, name: string, from: string, to: string, ms: number, outcome = "ok") => [
    at(from, "step", { step: name, phase: "start" }),
    at(to, "step", { step: name, phase: "end", ms, outcome }),
  ];
  const sa = [
    { id: "ses_t", agent: "triage", parent: null, model: "deepseek/deepseek-flash", ...span("2026-11-02T10:00:00.000Z", "2026-11-02T10:00:30.000Z"), cost_usd: 0.01, tokens: tokens(100, 10, 0, 50) },
    { id: "ses_l", agent: "lead", parent: null, model: "deepseek/deepseek-v4", variant: "high", ...span("2026-11-02T10:01:00.000Z", "2026-11-02T10:06:00.000Z"), cost_usd: 0.2, tokens: tokens(1000, 200, 50, 400, 100) },
    { id: "ses_b1", agent: "builder", parent: "ses_l", model: "zai/glm-4.6", ...span("2026-11-02T10:02:00.000Z", "2026-11-02T10:04:00.000Z"), cost_usd: 0.1, tokens: tokens(500, 100) },
    { id: "ses_b2", agent: "builder", parent: "ses_l", model: "zai/glm-4.6", ...span("2026-11-02T10:02:00.000Z", "2026-11-02T10:03:00.000Z"), cost_usd: 0.05, tokens: tokens(200, 50) },
  ];
  const sb = [
    { id: "ses_t2", agent: "triage", parent: null, model: "deepseek/deepseek-flash", ...span("2026-11-02T12:00:00.000Z", "2026-11-02T12:00:20.000Z"), cost_usd: 0.01, tokens: tokens(100, 10) },
    { id: "ses_l2", agent: "lead", parent: null, model: "local-model", ...span("2026-11-02T12:01:00.000Z", "2026-11-02T12:05:00.000Z"), cost_usd: 0, tokens: tokens(3000, 400), unpriced: true },
    { id: "ses_b3", agent: "builder", parent: "ses_l2", model: "zai/glm-4.6", ...span("2026-11-02T12:02:00.000Z", "2026-11-02T12:03:30.000Z"), cost_usd: 0.14, tokens: tokens(700, 90) },
  ];
  const events: Ev[] = [
    a("10:00:00.000", "run_started", { title: "A" }),
    ...step(a, "export", "10:06:00.000", "10:06:01.000", 1000),
    ...step(a, "tests", "10:06:01.100", "10:06:41.100", 40000),
    ...step(a, "scan", "10:06:41.200", "10:06:41.500", 300),
    ...step(a, "push", "10:06:41.600", "10:06:44.600", 3000),
    ...step(a, "change", "10:06:44.700", "10:06:46.700", 2000),
    a("10:06:47.000", "tests", { status: "passed", validation: [{ command: "npm test", code: 0, ms: 39000 }] }),
    a("10:06:48.000", "delivery", { status: "delivered", pr: 5, url: "https://github.com/acme/web/pull/5", validation: [{ command: "npm test", code: 0, ms: 39000 }], paths: ["a.ts", "b.ts"], diff: { files: 2, added: 10, removed: 3, stored: true }, cost_total_usd: 0.36, sessions: sa }),
    a("10:06:49.000", "run_finished", { verdict: "delivered", pr: 5, cost_total_usd: 0.36, sessions: sa }),

    b("12:00:00.000", "run_started", { title: "B" }),
    ...step(b, "export", "12:06:00.000", "12:06:00.800", 800),
    ...step(b, "tests", "12:06:01.000", "12:07:01.000", 60000, "failed"),
    b("12:07:02.000", "delivery", { status: "blocked", reason: "tests failed: npm test exited with code 1", validation: [{ command: "npm test", code: 1, ms: 59000 }] }),
    b("12:07:03.000", "blocked", { phase: "build", reason: "tests failed: npm test exited with code 1", cost_total_usd: 0.15, sessions: sb }),

    ev(R_C, "acme/web", 3, "2026-11-01T09:00:00.000Z", "run_started", { title: "C" }),
    ev(R_C, "acme/web", 3, "2026-11-01T09:10:00.000Z", "run_finished", { verdict: "delivered", cost_total_usd: 0.5 }),

    ev(R_D, "acme/web", 4, "2026-11-02T15:00:00.000Z", "run_started", { title: "D" }),
    ev(R_D, "acme/web", 4, "2026-11-02T15:10:00.000Z", "run_finished", {
      verdict: "delivered",
      cost_total_usd: 1.0,
      sessions: [{ id: "ses_l4", agent: "lead", parent: null, model: "deepseek/deepseek-v4", ...span("2026-11-02T15:00:00.000Z", "2026-11-02T15:10:00.000Z"), cost_usd: 0.6, tokens: tokens(2000, 300) }],
      sessions_more: { count: 70, cost_usd: 0.4 },
    }),
  ];
  return `${events.map((e) => JSON.stringify(e)).join("\n")}\n`;
}

const open = (state: TestState, now = NOW): Index => new Index({ stateDir: state.stateDir, dir: state.own, now: () => now, minSyncMs: 0, retentionDays: () => 30 });

async function withIndex(work: (state: TestState, index: Index) => void | Promise<void>): Promise<void> {
  const state = makeState({ ledger: ledger() });
  const index = open(state);
  try {
    await work(state, index);
  } finally {
    index.close();
    state.cleanup();
  }
}

test("the index's columns: the runs, sessions, steps and diffs of the ledger", async () => {
  const state = makeState({ ledger: ledger() });
  try {
    const index = open(state);
    index.sync(true);
    assert.equal(index.stats().runs, 4);
    index.close();

    const db = new DatabaseSync(state.own.path("index.sqlite"), { readOnly: true });
    try {
      assert.equal((db.prepare("PRAGMA user_version").get() as { user_version: number }).user_version, INDEX_VERSION);
      const keyed = db.prepare("SELECT source, thread, repo FROM runs").all() as Array<{ source: string; thread: string; repo: string }>;
      assert.equal(keyed.length, 4);
      assert.ok(keyed.every((r) => r.source === "github" && r.thread.startsWith(`${r.repo}#`)), "the runs carry their source and thread");
      assert.ok(db.prepare("SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'runs_thread'").get(), "indexed by source and thread");
      assert.equal((db.prepare("SELECT count(*) AS n FROM run_repos").get() as { n: number }).n, 4, "a plain run is on its one repository");
      const lead = db.prepare("SELECT * FROM run_sessions WHERE session = 'ses_l'").get() as Record<string, unknown>;
      assert.deepEqual(
        { ...lead },
        {
          run_id: R_A, session: "ses_l", agent: "lead", parent: null, model: "deepseek/deepseek-v4", provider: "deepseek", variant: "high",
          started_at: "2026-11-02T10:01:00.000Z", ended_at: "2026-11-02T10:06:00.000Z", cost_usd: 0.2, tokens_in: 1000, tokens_out: 200,
          tokens_reasoning: 50, tokens_cache_read: 400, tokens_cache_write: 100, unpriced: 0,
        },
      );
      const local = db.prepare("SELECT provider, unpriced FROM run_sessions WHERE session = 'ses_l2'").get() as Record<string, unknown>;
      assert.deepEqual({ ...local }, { provider: null, unpriced: 1 }, "a label without a prefix has no provider");
      const steps = db.prepare("SELECT run_id, step, ms, outcome FROM run_steps ORDER BY run_id, started").all().map((r) => ({ ...r }));
      assert.deepEqual(
        steps.filter((r) => r.run_id === R_B),
        [
          { run_id: R_B, step: "export", ms: 800, outcome: "ok" },
          { run_id: R_B, step: "tests", ms: 60000, outcome: "failed" },
        ],
      );
      assert.equal(steps.filter((r) => r.run_id === R_A).length, 5);
      const diff = db.prepare("SELECT diff_files, diff_added, diff_removed, diff_stored FROM runs WHERE run_id = ?").get(R_A) as Record<string, unknown>;
      assert.deepEqual({ ...diff }, { diff_files: 2, diff_added: 10, diff_removed: 3, diff_stored: 1 });
      const none = db.prepare("SELECT diff_files, diff_stored FROM runs WHERE run_id = ?").get(R_C) as Record<string, unknown>;
      assert.deepEqual({ ...none }, { diff_files: null, diff_stored: null }, "a run with no diff");
    } finally {
      db.close();
    }
  } finally {
    state.cleanup();
  }
});

test("statistics per model: sessions, runs, cost, every token kind, the unpriced, the median span; what no session accounts for", () =>
  withIndex((_state, index) => {
    const view = stats(index, { by: "model", from: "2026-11-01", to: "2026-11-02" }, NOW);
    assert.equal(view.by, "model");
    assert.deepEqual(
      view.rows.map((r) => [r.key, r.runs, r.sessions, r.cost_usd, r.unpriced, r.median_session_s]),
      [
        ["deepseek/deepseek-v4", 2, 2, 0.8, 0, 300],
        ["zai/glm-4.6", 2, 3, 0.29, 0, 90],
        ["deepseek/deepseek-flash", 2, 2, 0.02, 0, 20],
        ["local-model", 1, 1, 0, 1, 240],
      ],
    );
    assert.deepEqual(view.rows[0]?.tokens, { input: 3000, output: 500, reasoning: 50, cache_read: 400, cache_write: 100 });
    assert.deepEqual(view.unitemised, { runs: 1, cost_usd: 0.9 });
  }));

test("statistics per provider and per role", () =>
  withIndex((_state, index) => {
    const provider = stats(index, { by: "provider", from: "2026-11-01", to: "2026-11-02" }, NOW);
    assert.deepEqual(
      provider.rows.map((r) => [r.key, r.runs, r.sessions, r.cost_usd]),
      [
        ["deepseek", 3, 4, 0.82],
        ["zai", 2, 3, 0.29],
        ["(unknown)", 1, 1, 0],
      ],
    );
    const role = stats(index, { by: "role", from: "2026-11-01", to: "2026-11-02" }, NOW);
    assert.deepEqual(
      role.rows.map((r) => [r.key, r.runs, r.sessions, r.cost_usd, r.unpriced, r.median_session_s]),
      [
        ["lead", 3, 3, 0.8, 1, 300],
        ["builder", 2, 3, 0.29, 0, 90],
        ["triage", 2, 2, 0.02, 0, 20],
      ],
    );
  }));

test("statistics: each step's count, failures, median and 90th percentile, in the delivery's order", () =>
  withIndex((_state, index) => {
    assert.deepEqual(STEP_ORDER, [...DELIVERY_STEPS], "the order is verify.ts's");
    const view = stats(index, { from: "2026-11-01", to: "2026-11-02" }, NOW);
    assert.deepEqual(view.steps, [
      { step: "export", count: 2, failed: 0, median_ms: 800, p90_ms: 1000 },
      { step: "tests", count: 2, failed: 1, median_ms: 40000, p90_ms: 60000 },
      { step: "scan", count: 1, failed: 0, median_ms: 300, p90_ms: 300 },
      { step: "push", count: 1, failed: 0, median_ms: 3000, p90_ms: 3000 },
      { step: "change", count: 1, failed: 0, median_ms: 2000, p90_ms: 2000 },
    ]);
  }));

test("statistics: the period and the repository filter; the defaults; a bad query is a BadQuery", () =>
  withIndex((_state, index) => {
    const api = stats(index, { by: "model", repo: "acme/api", from: "2026-11-01", to: "2026-11-02" }, NOW);
    assert.equal(api.repo, "acme/api");
    assert.deepEqual(api.rows.map((r) => r.key), ["zai/glm-4.6", "deepseek/deepseek-flash", "local-model"]);
    assert.deepEqual(api.unitemised, { runs: 0, cost_usd: 0 });
    assert.deepEqual(api.steps.map((s) => [s.step, s.failed]), [["export", 0], ["tests", 1]]);

    const day = stats(index, { from: "2026-11-02", to: "2026-11-02" }, NOW);
    assert.deepEqual(day.unitemised, { runs: 0, cost_usd: 0.4 }, "C is the day before");

    const defaults = stats(index, {}, NOW);
    assert.deepEqual([defaults.by, defaults.from, defaults.to, defaults.repo], ["model", "2026-10-21", "2026-11-03", null], "the overview's 14 days to today");
    assert.equal(stats(index, { to: "2026-11-01" }, NOW).from, "2026-10-19", "14 days to `to`");

    for (const query of [{ by: "day" }, { by: "toString" }, { from: "2026-13-01" }, { to: "2026-02-30" }, { from: "2026-11-1" }, { from: "2026-11-02", to: "2026-11-01" }]) {
      assert.throws(() => stats(index, query, NOW), BadQuery, JSON.stringify(query));
    }
    assert.throws(() => index.breakdown("constructor" as StatsBy, "2026-11-01", "2026-11-02", null), BadQuery, "the index checks the key too");
  }));

test("the overview's cost by model is the statistics' query, the rest not itemised", () =>
  withIndex((state, index) => {
    const view = overview({ index, stateDir: state.stateDir, configPath: join(state.root, "none.json"), now: () => NOW }, 3);
    const byModel = stats(index, { from: view.from, to: view.to }, NOW);
    assert.deepEqual(
      view.cost_by_model.filter((m) => m.model !== "(not itemised)").map((m) => [m.model, Math.round(m.cost_usd * 1e6) / 1e6, m.sessions]),
      byModel.rows.map((r) => [r.key, r.cost_usd, r.sessions]),
    );
    const rest = view.cost_by_model.find((m) => m.model === "(not itemised)");
    assert.ok(rest && Math.abs(rest.cost_usd - 0.9) < 1e-9);
  }));

test("the overview carries agentd's waiting and warnings from status.json, checked and cut, and neither when it says none", () =>
  withIndex((state, index) => {
    const deps = { index, stateDir: state.stateDir, configPath: join(state.root, "none.json"), now: () => NOW };
    assert.deepEqual([overview(deps).waiting, overview(deps).warnings], [undefined, undefined], "no status.json");
    writeFileSync(join(state.stateDir, "status.json"), JSON.stringify({ state: "waiting", waiting: "repo-host@1", warnings: ["no event source", 7, "", "x".repeat(900)] }));
    const view = overview(deps);
    assert.equal(view.waiting, "repo-host@1");
    assert.deepEqual(view.warnings?.map((line) => line.length), [15, 500], "strings only, each cut to 500");
    writeFileSync(join(state.stateDir, "status.json"), JSON.stringify({ state: "idle", waiting: 3, warnings: [] }));
    assert.ok(!("waiting" in overview(deps)) && !("warnings" in overview(deps)));
  }));

test("a run whose trail and diff were pruned keeps its timeline (sessions, steps) and its statistics, from the ledger", () => {
  const state = makeState({ ledger: ledger() });
  const later = Date.parse("2026-12-20T12:00:00Z");
  const index = open(state, later);
  try {
    const detail = index.detail(R_A);
    assert.ok(detail);
    assert.equal(detail.trail.available, false);
    assert.equal(detail.trail.reason, "retention");
    assert.deepEqual(
      detail.sessions.map((s) => [s.agent, s.started_at, s.ended_at]),
      [
        ["triage", "2026-11-02T10:00:00.000Z", "2026-11-02T10:00:30.000Z"],
        ["lead", "2026-11-02T10:01:00.000Z", "2026-11-02T10:06:00.000Z"],
        ["builder", "2026-11-02T10:02:00.000Z", "2026-11-02T10:04:00.000Z"],
        ["builder", "2026-11-02T10:02:00.000Z", "2026-11-02T10:03:00.000Z"],
      ],
    );
    assert.deepEqual(
      detail.steps.map((s) => [s.step, s.started, s.ended, s.ms, s.outcome]),
      [
        ["export", "2026-11-02T10:06:00.000Z", "2026-11-02T10:06:01.000Z", 1000, "ok"],
        ["tests", "2026-11-02T10:06:01.100Z", "2026-11-02T10:06:41.100Z", 40000, "ok"],
        ["scan", "2026-11-02T10:06:41.200Z", "2026-11-02T10:06:41.500Z", 300, "ok"],
        ["push", "2026-11-02T10:06:41.600Z", "2026-11-02T10:06:44.600Z", 3000, "ok"],
        ["change", "2026-11-02T10:06:44.700Z", "2026-11-02T10:06:46.700Z", 2000, "ok"],
      ],
    );
    assert.ok(detail.stages.every((s) => s.stage !== "step" && !("sessions" in s.fields) && !("paths" in s.fields)), "the steps, sessions and paths are their own lists");
    assert.deepEqual(detail.paths, { list: ["a.ts", "b.ts"], more: 0 });
    assert.deepEqual(detail.run.diff, { files: 2, added: 10, removed: 3, stored: true });
    const diff = index.diff(R_A);
    assert.equal(diff?.stored, false);
    assert.equal(diff?.reason, "pruned");
    assert.equal(stats(index, { by: "role", from: "2026-11-02", to: "2026-11-02" }, later).rows.find((r) => r.key === "builder")?.sessions, 3);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("live: each run's slot and its agents from status.json, checked and cut to 16, the rest counted", () =>
  withIndex((state, index) => {
    const agents = Array.from({ length: 20 }, (_, i) => ({
      session: i === 3 ? 42 : `ses_${i}`,
      agent: i === 0 ? "lead" : "builder",
      parent: i === 0 ? null : "ses_0",
      model: i === 1 ? "m".repeat(500) : "p/m",
      state: i === 0 ? "active" : i === 2 ? "sleeping" : "done",
      started_at: "2026-11-03T11:00:00.000Z",
      cost_usd: i === 4 ? "free" : 0.01,
    }));
    writeFileSync(
      join(state.stateDir, "status.json"),
      JSON.stringify({ state: "running", runs: [{ run_id: R_A, source: "github", thread: "acme/web#1", repo: "acme/web", phase: "building", slot: 2, agents, agents_more: 3 }], updated_at: "2026-11-03T11:59:00.000Z" }),
    );
    const run = live({ index, stateDir: state.stateDir }, null, 0).runs[0];
    assert.ok(run);
    assert.equal(run.slot, 2);
    assert.equal(run.agents.length, 15, "the first 16, less one without a session id");
    assert.equal(run.agents_more, 7, "3 counted by agentd and 4 past the 16");
    assert.deepEqual(run.agents[0], { session: "ses_0", agent: "lead", parent: null, model: "p/m", state: "active", started_at: "2026-11-03T11:00:00.000Z", cost_usd: 0.01 });
    assert.equal(run.agents[1]?.model?.length, 200);
    assert.equal(run.agents[2]?.state, "idle", "a state it does not know is idle");
    assert.equal(run.agents.find((a) => a.session === "ses_4")?.cost_usd, 0);
    writeFileSync(join(state.stateDir, "status.json"), JSON.stringify({ state: "running", runs: [{ run_id: R_A, source: "github", thread: "acme/web#1", repo: "acme/web", slot: -1, agents: "many" }] }));
    const odd = live({ index, stateDir: state.stateDir }, null, 0).runs[0];
    assert.deepEqual([odd?.slot, odd?.agents, odd?.agents_more, odd?.review_rounds, odd?.waiting], [null, [], 0, null, null]);
  }));

test("live: the review rounds, why a run waits, and the box's slots; null where status.json does not say, or says no such thing", () =>
  withIndex((state, index) => {
    const answer = (doc: Record<string, unknown>) => {
      writeFileSync(join(state.stateDir, "status.json"), JSON.stringify({ state: "running", ...doc }));
      const { slots, runs } = live({ index, stateDir: state.stateDir }, null, 0);
      return { slots, runs: runs.map((run) => [run.review_rounds, run.waiting]) };
    };
    const run = (more: Record<string, unknown>) => ({ run_id: R_A, source: "github", thread: "acme/web#1", repo: "acme/web", ...more });
    const waiting = { reason: "run 12 is changing `src`", since: "2026-11-03T11:00:00.000Z", blocker: 12 };
    assert.deepEqual(answer({ capacity: { slots: 5 }, runs: [run({ phase: "building", review_rounds: 2 }), run({ phase: "waiting", review_rounds: 0, waiting })] }), { slots: 5, runs: [[2, null], [0, waiting.reason]] });
    assert.deepEqual(answer({ runs: [run({})] }), { slots: null, runs: [[null, null]] });
    assert.deepEqual(answer({ capacity: { slots: 0 }, runs: [run({ review_rounds: "many", waiting: { reason: 7 } }), run({ waiting: { reason: "x".repeat(900) } })] }), { slots: null, runs: [[null, null], [null, "x".repeat(300)]] });
  }));

test("the statistics add the explorer's and the interpreter's spend by model, provider and role (no run, no session); the overview's cost by model too", () => {
  const side = (o: Record<string, unknown>): string => JSON.stringify({ source: "github", ...o });
  const lines = [
    side({ ts: "2026-11-02T13:00:00.000Z", run_id: "20261102T125900000-eeee0001", thread: "acme/api#9", repo: "acme/api", stage: "explore_finished", outcome: "answered", model: "deepseek/deepseek-flash", cost_usd: 0.05 }),
    side({ ts: "2026-11-02T13:01:00.000Z", run_id: R_A, thread: "acme/web#1", repo: "acme/web", stage: "interpret", via: "source", model: "zai/glm-air", cost_usd: 0.02, ok: true }),
    side({ ts: "2026-11-02T13:02:00.000Z", run_id: "", thread: "acme/web#5", repo: "", stage: "interpret", via: "source", model: "zai/glm-air", cost_usd: 0.01, ok: true }),
    side({ ts: "2026-10-30T13:00:00.000Z", run_id: "", thread: "acme/web#5", repo: "", stage: "interpret", via: "source", model: "zai/glm-air", cost_usd: 1, ok: true }),
  ];
  const state = makeState({ ledger: `${ledger()}${lines.join("\n")}\n` });
  const index = open(state);
  const period = { from: "2026-11-01", to: "2026-11-02" };
  const keys = (by: string, repo?: string) =>
    stats(index, { by, ...period, ...(repo ? { repo } : {}) }, NOW).rows.map((r) => [r.key, r.runs, r.sessions, r.cost_usd, r.median_session_s]);
  try {
    assert.deepEqual(keys("model"), [
      ["deepseek/deepseek-v4", 2, 2, 0.8, 300],
      ["zai/glm-4.6", 2, 3, 0.29, 90],
      ["deepseek/deepseek-flash", 2, 2, 0.07, 20],
      ["zai/glm-air", 0, 0, 0.03, null],
      ["local-model", 1, 1, 0, 240],
    ], "a model's sessions and runs stay the runs'; the day before the period is out");
    assert.deepEqual(keys("provider"), [
      ["deepseek", 3, 4, 0.87, 30],
      ["zai", 2, 3, 0.32, 90],
      ["(unknown)", 1, 1, 0, 240],
    ]);
    assert.deepEqual(keys("role"), [
      ["lead", 3, 3, 0.8, 300],
      ["builder", 2, 3, 0.29, 90],
      ["explorer", 0, 0, 0.05, null],
      ["interpreter", 0, 0, 0.03, null],
      ["triage", 2, 2, 0.02, 20],
    ]);
    const view = stats(index, { by: "role", ...period }, NOW);
    assert.deepEqual(view.unitemised, { runs: 1, cost_usd: 0.9 }, "what no session accounts for stays the runs'");
    assert.deepEqual(view.rows.find((r) => r.key === "explorer")?.tokens, { input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 });
    assert.deepEqual(keys("role", "ACME/API").filter(([key]) => key === "explorer" || key === "interpreter"), [["explorer", 0, 0, 0.05, null]], "a repository's own, case-blind; the interpreter's with no repository is in no repository's");

    const over = overview({ index, stateDir: state.stateDir, configPath: join(state.root, "none.json"), now: () => NOW }, 3);
    assert.deepEqual(
      over.cost_by_model.filter((m) => m.model !== "(not itemised)").map((m) => [m.model, Math.round(m.cost_usd * 1e6) / 1e6, m.sessions]),
      keys("model").map(([key, , sessions, cost]) => [key, cost, sessions]),
    );
    const rest = over.cost_by_model.find((m) => m.model === "(not itemised)");
    assert.ok(rest && Math.abs(rest.cost_usd - 0.9) < 1e-9, "the side spend is not counted as not itemised");
    assert.deepEqual(over.series.map((d) => [d.day, Math.round((d.side_cost_usd ?? -1) * 1e6) / 1e6]), [["2026-11-01", 0], ["2026-11-02", 0.08], ["2026-11-03", 0]]);
    assert.ok(Math.abs(over.today.spend_usd) < 1e-9, "today (no status.json): the index's runs and side spend, none on the 3rd");
  } finally {
    index.close();
    state.cleanup();
  }
});
