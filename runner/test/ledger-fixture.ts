/**
 * A small `runs.jsonl` (a run by its source and thread, its change by the repo host's id) with every
 * outcome `abox history` knows, a retried thread, a correction, fractional timestamps and the junk a crash or a foreign
 * writer can leave (torn line, non-object, bad timestamp). Shared by the observe and web tests.
 */

export interface Ev {
  ts: string;
  run_id: string;
  source: string;
  thread: string;
  repo: string;
  stage: string;
  [key: string]: unknown;
}

export const NOW = Date.parse("2026-11-03T12:00:00Z");

const REPO = "acme/web";

/** Issue `n` of the repository as GitHub's source names it, and its link. */
const thread = (n: number): string => `${REPO}#${n}`;
const change = (n: number): string => `${REPO}#${n}`;

const sessions = (cost: number, model = "deepseek/deepseek-flash") => [
  { id: "ses_lead", agent: "lead", parent: null, model, cost_usd: cost * 0.5, tokens: { input: 4000, output: 800 } },
  { id: "ses_builder", agent: "builder", parent: "ses_lead", model: "deepseek/flash", cost_usd: cost * 0.4, tokens: { input: 9000, output: 2100 } },
  { id: "ses_reviewer", agent: "reviewer", parent: "ses_lead", model, cost_usd: cost * 0.1, tokens: { input: 1500, output: 300 } },
];

const start = (run_id: string, ts: string, issue: number, extra: Record<string, unknown> = {}): Ev => ({
  ts,
  run_id,
  source: "github",
  thread: thread(issue),
  repo: REPO,
  stage: "run_started",
  title: `Issue ${issue}`,
  branch: `abox/${issue}`,
  base: "main",
  thread_url: `https://github.com/${REPO}/issues/${issue}`,
  trigger: { ref: "1", author: "alice" },
  ...extra,
});

export const R_DELIVERED = "20261101T100000000-aaaaaaaa";
export const R_BLOCKED = "20261101T110000000-bbbbbbbb";
export const R_RETRY = "20261101T120000000-cccccccc";
export const R_CORRECTION = "20261101T130000000-dddddddd";
export const R_RUNNING = "20261103T110000000-eeeeeeee";
export const R_RELEASED = "20261101T140000000-ffffffff";
export const R_BUDGET = "20261102T090000000-11111111";
export const R_NEEDS_INFO = "20261102T100000000-22222222";
export const R_PRE_04 = "20261030T080000000-33333333";

export function sampleEvents(): Ev[] {
  const ev = (run_id: string, ts: string, issue: number, stage: string, extra: Record<string, unknown> = {}): Ev => ({
    ts,
    run_id,
    source: "github",
    thread: thread(issue),
    repo: REPO,
    stage,
    ...extra,
  });
  return [
    start(R_DELIVERED, "2026-11-01T10:00:00.123Z", 7),
    ev(R_DELIVERED, "2026-11-01T10:00:20.000Z", 7, "triage_verdict", { actionable: true, confidence: 0.9, risk: "low", plan: ["a", "b"], cost_usd: 0.01, tokens: { input: 900, output: 90 } }),
    ev(R_DELIVERED, "2026-11-01T10:01:00.000Z", 7, "build_started", { model: "deepseek/deepseek-flash" }),
    ev(R_DELIVERED, "2026-11-01T10:06:00.000Z", 7, "tests", { status: "passed", validation: [{ command: "npm test", code: 0 }] }),
    ev(R_DELIVERED, "2026-11-01T10:06:30.500Z", 7, "delivery", { status: "delivered", change: change(12), change_url: "https://github.com/acme/web/pull/12", validation: [{ command: "npm test", code: 0 }], cost_total_usd: 0.3, sessions: sessions(0.3), review_rounds: 2, last_review_verdict: "approve" }),
    ev(R_DELIVERED, "2026-11-01T10:06:31.000Z", 7, "run_finished", { verdict: "delivered", change: change(12), cost_total_usd: 0.31, sessions: sessions(0.31), review_rounds: 2, last_review_verdict: "approve" }),

    start(R_BLOCKED, "2026-11-01T11:00:00.000Z", 8),
    ev(R_BLOCKED, "2026-11-01T11:03:00.000Z", 8, "delivery", { status: "blocked", reason: "tests failed: npm test exited 1" }),
    ev(R_BLOCKED, "2026-11-01T11:03:01.000Z", 8, "blocked", { phase: "build", reason: "tests failed: npm test exited 1\nmore output\u0001here", class: "tests", cost_total_usd: 0.22, review_rounds: 3, last_review_verdict: "changes_requested", review_limit: "reached" }),

    start(R_RETRY, "2026-11-01T12:00:00.000Z", 8, { trigger: { ref: "2", author: "bob" } }),
    ev(R_RETRY, "2026-11-01T12:08:00.000Z", 8, "delivery", { status: "delivered", change: change(13), change_url: "https://github.com/acme/web/pull/13", cost_total_usd: 0.4, sessions: sessions(0.4) }),
    ev(R_RETRY, "2026-11-01T12:08:00.500Z", 8, "run_finished", { verdict: "delivered", change: change(13), cost_total_usd: 0.4, sessions: sessions(0.4), review_rounds: 1, last_review_verdict: "approve" }),

    start(R_CORRECTION, "2026-11-01T13:00:00.000Z", 8, { correction: true, change: change(13) }),
    ev(R_CORRECTION, "2026-11-01T13:02:00.000Z", 8, "correction_delivery", { status: "delivered", change: change(13) }),
    ev(R_CORRECTION, "2026-11-01T13:02:01.000Z", 8, "run_finished", { verdict: "delivered", change: change(13), cost_total_usd: 0.12, sessions: sessions(0.12) }),

    start(R_RELEASED, "2026-11-01T14:00:00.000Z", 9),
    ev(R_RELEASED, "2026-11-01T14:00:40.000Z", 9, "claim_released", { phase: "triage", reason: "the issue was closed" }),

    start(R_BUDGET, "2026-11-02T09:00:00.000Z", 10),
    ev(R_BUDGET, "2026-11-02T09:20:00.000Z", 10, "blocked", { phase: "build", reason: "run budget reached: $0.50 of $0.50", class: "budget-run", cost_total_usd: 0.5, cost_unpriced: true }),

    start(R_NEEDS_INFO, "2026-11-02T10:00:00.000Z", 11),
    ev(R_NEEDS_INFO, "2026-11-02T10:00:30.000Z", 11, "run_finished", { verdict: "needs-info", triage_rounds: 1, cost_usd: 0.01, tokens: { input: 500, output: 40 } }),

    ev(R_PRE_04, "2026-10-30T08:00:00.000Z", 5, "triage_verdict", { actionable: true }),
    ev(R_PRE_04, "2026-10-30T08:09:00.000Z", 5, "run_finished", { verdict: "answered", cost_total_usd: 0.05 }),

    start(R_RUNNING, "2026-11-03T11:00:00.000Z", 12),
    ev(R_RUNNING, "2026-11-03T11:01:00.000Z", 12, "build_started", { model: "deepseek/deepseek-flash" }),
  ];
}

export const R_PROJECT = "20261102T110000000-44444444";

/** A project run: issue 14 of acme/web, the project `shop` also holding acme/api; kept apart from the sample. */
export function projectEvents(): Ev[] {
  const at = (ts: string, stage: string, extra: Record<string, unknown> = {}): Ev => ({ ts, run_id: R_PROJECT, source: "github", thread: thread(14), repo: REPO, stage, ...extra });
  return [
    start(R_PROJECT, "2026-11-02T11:00:00.000Z", 14, { project: "shop", repos: [REPO, "acme/api"] }),
    at("2026-11-02T11:05:00.000Z", "delivery", { status: "delivered", change: change(15), cost_total_usd: 0.2, sessions: sessions(0.2) }),
    at("2026-11-02T11:05:01.000Z", "run_finished", { verdict: "delivered", change: change(15), cost_total_usd: 0.2, sessions: sessions(0.2) }),
  ];
}

export function sampleLedger(events: Ev[] = sampleEvents()): string {
  const junk = [
    "",
    "not json at all",
    "[1,2,3]",
    '{"run_id":"nots","stage":"x"}',
    '{"run_id":"badts","ts":"2026-13-45","stage":"x"}',
    '{"ts":"2026-11-01T10:00:00.000Z","stage":"no-run-id"}',
    '{"run_id":"torn","ts":"2026-11-0',
  ];
  const lines = events.map((event) => JSON.stringify(event));
  lines.splice(3, 0, junk[1] as string, junk[2] as string, junk[3] as string, junk[4] as string, junk[5] as string);
  return `${lines.join("\n")}\n${junk[6]}`;
}
