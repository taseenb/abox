import type { LiveAgent, LiveView, OpTaskDetail, OverviewView, RefusalView, RunDetail, RunRow, TrailRecord, TrailState } from "@api/types";


export const runRow = (patch: Partial<RunRow> = {}): RunRow => ({
  run_id: "run-1",
  started: "2026-11-10T10:00:00Z",
  source: "github",
  thread: "acme/api#7",
  repo: "acme/api",
  kind: "run",
  trigger: "label",
  outcome: "delivered",
  reason: null,
  change: "acme/api#12",
  duration_s: 160,
  cost_usd: 0.42,
  review_rounds: 1,
  last_review_verdict: "approved",
  review_limit: null,
  models: ["deepseek/flash"],
  thread_url: "https://github.com/acme/api/issues/7",
  ended: "2026-11-10T10:02:40Z",
  day: "2026-11-10",
  title: "Fix the login redirect",
  tokens: { input: 12_000, output: 3_400 },
  block_class: null,
  retried: false,
  diff: { files: 2, added: 14, removed: 3, stored: true },
  ...patch,
});

/** A project run's own fields: its project and every member, the origin first. */
export const PROJECT_RUN: Partial<RunRow> = { project: "shop", repos: ["acme/api", "acme/web"] };

export const TRAIL_STATE: TrailState = { available: true, reason: null, records: 5, bytes: 4096, truncated: false };

export const runDetail = (patch: Partial<RunDetail> = {}, run: Partial<RunRow> = {}): RunDetail => ({
  run: runRow(run),
  stages: [
    { ts: "2026-11-10T10:00:00Z", stage: "triage_started", fields: { source: "github", thread: "acme/api#7", repo: "acme/api" } },
    { ts: "2026-11-10T10:02:30Z", stage: "tests", fields: { status: "passed" } },
    { ts: "2026-11-10T10:02:40Z", stage: "run_finished", fields: { verdict: "delivered", cost_total_usd: 0.42 } },
  ],
  sessions: [
    { id: "ses_lead", agent: "lead", parent: null, model: "deepseek/flash", variant: null, started_at: "2026-11-10T10:00:05Z", ended_at: "2026-11-10T10:02:20Z", cost_usd: 0.3, tokens: { input: 9_000, output: 2_000, reasoning: 0, cache_read: 0, cache_write: 0 }, unpriced: false },
    { id: "ses_build", agent: "builder", parent: "ses_lead", model: "deepseek/flash", variant: null, started_at: "2026-11-10T10:00:40Z", ended_at: "2026-11-10T10:01:50Z", cost_usd: 0.12, tokens: { input: 3_000, output: 1_400, reasoning: 0, cache_read: 0, cache_write: 0 }, unpriced: false },
  ],
  steps: [],
  paths: { list: ["src/login.ts"], more: 0 },
  high_risk: null,
  guarded: null,
  approved_by: null,
  approves: null,
  tests: { status: "passed", validation: [{ command: "npm test", code: 0, ms: 4_200 }] },
  change_url: "https://github.com/acme/api/pull/12",
  review: { rounds: 1, last_verdict: "approved", limit: null },
  caveat: null,
  trail: TRAIL_STATE,
  ...patch,
});

export const trailRecord = (n: number, patch: Partial<TrailRecord> = {}): TrailRecord => ({
  v: 1,
  ts: `2026-11-10T10:00:${String(10 + n).padStart(2, "0")}Z`,
  run_id: "run-1",
  source: "github",
  thread: "acme/api#7",
  repo: "acme/api",
  session: "ses_lead",
  parent: null,
  agent: "lead",
  n,
  kind: "assistant",
  model: "deepseek-flash",
  finish: "tool-calls",
  duration_ms: 2300,
  cost_usd: 0.01,
  tokens: { input: 1200, output: 300, reasoning: 0, cache_read: 0, cache_write: 0 },
  text_chars: 40,
  preview: `step ${n} text`,
  tool_calls: 1,
  ...patch,
});

export const overview = (patch: Partial<OverviewView> = {}): OverviewView => {
  const days = ["2026-11-08", "2026-11-09", "2026-11-10"];
  const series = [
    { day: days[0] as string, runs: 3, delivered: 2, blocked: 1, cost_usd: 1.2, input_tokens: 40_000, output_tokens: 9_000, side_cost_usd: 0 },
    { day: days[1] as string, runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0, side_cost_usd: 0 },
    { day: days[2] as string, runs: 4, delivered: 2, blocked: 1, cost_usd: 2.3, input_tokens: 61_000, output_tokens: 15_000, side_cost_usd: 0 },
  ];
  return {
    days: 3,
    from: "2026-11-08",
    to: "2026-11-10",
    series,
    totals: { runs: 7, delivered: 4, blocked: 2, cost_usd: 3.5, input_tokens: 101_000, output_tokens: 24_000 },
    duration_s: { p50: 120, p90: 900 },
    cost_by_model: [
      { model: "deepseek/flash", cost_usd: 2.5, sessions: 12 },
      { model: "(not itemised)", cost_usd: 1, sessions: 0 },
    ],
    blocked_classes: [
      { class: "tests", count: 1 },
      { class: "budget-run", count: 1 },
    ],
    retried: 1,
    today: { day: "2026-11-10", spend_usd: 2.3, budget_usd: 5 },
    ...patch,
  };
};

/** A session of a run in flight (`/api/live`'s agents), started `second` seconds after ten. */
export const liveAgent = (session: string, agent: string | null, parent: string | null, second: number, state: LiveAgent["state"] = "active"): LiveAgent => ({
  session,
  agent,
  parent,
  model: "deepseek/flash",
  state,
  started_at: `2026-11-10T10:00:${String(second).padStart(2, "0")}Z`,
  cost_usd: 0.01,
});

export const liveRun = (patch: Partial<LiveView["runs"][number]> = {}): LiveView["runs"][number] => ({
  run_id: "run-1",
  source: "github",
  thread: "acme/api#7",
  repo: "acme/api",
  title: "Rate-limit the login",
  thread_url: "https://github.com/acme/api/issues/7",
  type: "feature",
  phase: "building",
  change: null,
  started_at: "2026-11-10T10:00:00Z",
  last_activity_at: null,
  cost_usd: 0.2,
  step: null,
  review_rounds: 0,
  waiting: null,
  slot: 1,
  agents: [
    liveAgent("tri", "triage", null, 0, "done"),
    liveAgent("lead", "lead", null, 5),
    liveAgent("b2", "builder", "lead", 30),
    liveAgent("b1", "builder", "lead", 20),
    liveAgent("rev", "reviewer", "lead", 40, "idle"),
  ],
  agents_more: 0,
  ...patch,
});

/** One of agentd's refusals of a person not on a people list (health's `refusals`). */
export const refusal = (patch: Partial<RefusalView> = {}): RefusalView => ({
  at: "2026-11-10T11:00:00Z",
  person: "github:Carol",
  name: "carol",
  thread: "acme/api#9",
  repo: "acme/api",
  ...patch,
});

/** A working task, as task.list and task.show answer it. */
export const taskDetail = (over: Partial<OpTaskDetail> = {}): OpTaskDetail => ({
  key: "github:acme/api#7",
  source: "github",
  thread: "acme/api#7",
  repo: "acme/api",
  state: "working",
  phase: "building",
  run_id: "20261218100000000-00000001",
  since: "2026-12-18T10:00:00.000Z",
  cost_usd: 0.42,
  runs: ["20261218100000000-00000001"],
  steers: 0,
  verbs: ["message", "stop", "status"],
  message: "steer",
  ...over,
});
