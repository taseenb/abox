import { costNotices, unpricedWarning } from "./notices.js";
import { inlineCode } from "./safetext.js";

/**
 * Pure. Run cost = triage + the lead + every descendant session of the lead: a harness adds a step's cost to the session
 * that ran it, so a parent's `cost` never includes its children. No price is ever guessed.
 */

export interface SessionCost {
  id: string;
  agent: string | null;
  parent: string | null;
  model: string | null;
  variant?: string;
  startedAt?: string;
  endedAt?: string;
  costUSD: number;
  tokens: { input: number; output: number; reasoning?: number; cacheRead?: number; cacheWrite?: number };
  unpriced: boolean;
  /** What the session was doing when measured; never written to the ledger. */
  state?: AgentState;
}

export type AgentState = "active" | "idle" | "done";

export interface RunCost {
  totalUSD: number;
  sessions: SessionCost[];
  unpriced: boolean;
  /** Children and when each last finished a turn (sorted): a change means the transcript is worth rereading. */
  signature?: string;
  /** Each session's `time.updated` (ms) when measured, where the server gives it: the trail skips one that has not moved. */
  updated?: Record<string, number>;
  /** Each session's last activity (ms), the harness's: a message, a tool call or result, a call running within its bound. */
  activity?: Record<string, number>;
}

const SPEND_DAYS_KEPT = 14;

const DAY_MS = 86_400_000;

export function utcDay(ms: number): string {
  return new Date(ms).toISOString().slice(0, 10);
}

export function isDayKey(value: string): boolean {
  return /^\d{4}-\d{2}-\d{2}$/.test(value) && Number.isFinite(Date.parse(`${value}T00:00:00Z`));
}

export function spendOn(spend: Readonly<Record<string, number>>, ms: number): number {
  return spend[utcDay(ms)] ?? 0;
}

function pruneSpend(spend: Record<string, number>, nowMs: number): void {
  const oldest = utcDay(nowMs - (SPEND_DAYS_KEPT - 1) * DAY_MS);
  for (const day of Object.keys(spend)) {
    if (day < oldest) delete spend[day];
  }
}

interface CostBook {
  cost_prior_usd?: number;
  cost_usd?: number;
}

/** Add the run's spend increase to today's; the run total is a high-water mark a vanished child row must not lower. */
export function accrueCost(spend: Record<string, number>, run: CostBook, liveUSD: number, nowMs: number): number {
  const known = run.cost_usd ?? 0;
  const total = Math.max(known, (run.cost_prior_usd ?? 0) + Math.max(0, liveUSD));
  const delta = total - known;
  run.cost_usd = total;
  if (delta > 0) {
    const day = utcDay(nowMs);
    spend[day] = (spend[day] ?? 0) + delta;
  }
  pruneSpend(spend, nowMs);
  return delta;
}

/** What the caps count of a measured tree: its total less any unpriced session's figure. */
export function pricedUSD(cost: Pick<RunCost, "totalUSD" | "sessions">): number {
  const unpriced = cost.sessions.reduce((sum, entry) => sum + (entry.unpriced ? Math.max(0, entry.costUSD) : 0), 0);
  return Math.max(0, cost.totalUSD - unpriced);
}

interface ProgressBook {
  last_progress_at?: string;
  output_tokens?: number;
}

export function outputTokens(settled: readonly SessionCost[], live: readonly SessionCost[]): number {
  return [...settled, ...live].reduce((sum, entry) => sum + Math.max(0, entry.tokens.output), 0);
}

/** Whether the run moved since the last look; a falling count is not progress and does not lower the mark. */
export function noteProgress(run: ProgressBook, costAddedUSD: number, outputTokenCount: number, nowMs: number): boolean {
  const known = run.output_tokens ?? 0;
  const moved = costAddedUSD > 0 || outputTokenCount > known;
  run.output_tokens = Math.max(known, outputTokenCount);
  if (moved || run.last_progress_at === undefined) run.last_progress_at = new Date(nowMs).toISOString();
  return moved;
}

interface ActivityBook {
  started_at: string;
  last_activity_at?: string;
}

/** The finite times of a harness's map (a malformed one gives none). */
function timesOf(map: unknown): number[] {
  if (map === null || typeof map !== "object" || Array.isArray(map)) return [];
  return Object.values(map).filter((t): t is number => typeof t === "number" && Number.isFinite(t));
}

/**
 * The run's last activity: the newest of the harness's `activity` over the tree, else of `updated` and the root's own
 * `updated`; never before the run's start, never past now, never back.
 */
export function noteActivity(run: ActivityBook, cost: RunCost, rootUpdatedMs: number, nowMs: number): void {
  const times = cost.activity !== undefined ? timesOf(cost.activity) : [...timesOf(cost.updated), rootUpdatedMs];
  const newest = Math.min(nowMs, Math.max(0, ...times));
  const known = Date.parse(run.last_activity_at ?? run.started_at) || 0;
  if (newest > known || run.last_activity_at === undefined) run.last_activity_at = new Date(Math.max(newest, known)).toISOString();
}

/** Call once per replaced session. */
export function settleRun(
  run: CostBook & { cost_prior_sessions?: SessionCost[] },
  finished: RunCost,
): void {
  run.cost_prior_usd = (run.cost_prior_usd ?? 0) + finished.totalUSD;
  run.cost_prior_sessions = [...(run.cost_prior_sessions ?? []), ...finished.sessions];
}

interface BudgetLimits {
  max_cost_per_run_usd: number;
  max_cost_per_day_usd: number;
}

export type BudgetHit = { kind: "run" | "day"; spentUSD: number; limitUSD: number };

/** `0` disables a cap. The per-run cap fires above its limit, the daily cap once the day reaches it. */
export function budgetHit(limits: BudgetLimits, runUSD: number, dayUSD: number): BudgetHit | null {
  if (limits.max_cost_per_run_usd > 0 && runUSD > limits.max_cost_per_run_usd) {
    return { kind: "run", spentUSD: runUSD, limitUSD: limits.max_cost_per_run_usd };
  }
  if (limits.max_cost_per_day_usd > 0 && dayUSD >= limits.max_cost_per_day_usd) {
    return { kind: "day", spentUSD: dayUSD, limitUSD: limits.max_cost_per_day_usd };
  }
  return null;
}

export function dayCapReached(limits: BudgetLimits, spend: Readonly<Record<string, number>>, nowMs: number): number | null {
  const spent = spendOn(spend, nowMs);
  return limits.max_cost_per_day_usd > 0 && spent >= limits.max_cost_per_day_usd ? spent : null;
}

/** A new run starts only when today's spend, the in-flight runs' remaining caps and one run's cap fit in the day's cap. */
export function reservationFits(
  limits: BudgetLimits,
  spentTodayUSD: number,
  inFlight: ReadonlyArray<{ cost_usd?: number | null }>,
): boolean {
  const dayCap = limits.max_cost_per_day_usd;
  if (dayCap <= 0) return true;
  if (spentTodayUSD >= dayCap) return false;
  const runCap = limits.max_cost_per_run_usd;
  if (inFlight.length === 0 || runCap <= 0) return true;
  const reserved = inFlight.reduce((sum, run) => sum + Math.max(0, runCap - (run.cost_usd ?? 0)), 0);
  return spentTodayUSD + reserved + runCap <= dayCap;
}

export function formatUSD(value: number): string {
  const amount = Number.isFinite(value) && value > 0 ? value : 0;
  return amount > 0 && amount < 0.01 ? `$${amount.toFixed(4)}` : `$${amount.toFixed(2)}`;
}

/** The dollars a resume's example adds, and the most one resume adds (`parseBudget`). */
const EXAMPLE_USD = 10;
const MAX_RAISE_USD = 100;

/** A task's budget: its limit, and what it spent of it (USD). */
type Spent = { limit_usd: number; spent_usd: number };

/** The least whole dollars that leave more budget than the task spent. */
export const leastRaise = (budget: Spent): number => Math.max(1, Math.floor(budget.spent_usd - budget.limit_usd) + 1);

/** The dollars a resume's example adds: 10, or more where 10 leaves nothing to spend. */
export const exampleRaise = (budget: Spent): number => Math.min(MAX_RAISE_USD, Math.max(EXAMPLE_USD, leastRaise(budget)));

/** Where even the most one resume adds is not enough: said, with the one way left; else null. */
export function pastRaiseText(prefix: string, budget: Spent): string | null {
  const least = leastRaise(budget);
  if (least <= MAX_RAISE_USD) return null;
  return `The task needs $${least} more, and one resume adds at most $${MAX_RAISE_USD}, so no resume can continue it. \`${prefix} stop\` ends it.`;
}

const RUN_REASON = "run budget reached:";
const PLAN_REASON = `${RUN_REASON} the plan spent`;
const DAY_REASON = "daily budget reached:";

/** The spend gets four places when both round to the same cents. */
function spentAndLimit(spentUSD: number, limitUSD: number): { spent: string; limit: string } {
  const spent = formatUSD(spentUSD);
  const limit = formatUSD(limitUSD);
  return { spent: spent === limit && spentUSD > limitUSD ? `$${spentUSD.toFixed(4)}` : spent, limit };
}

/**
 * The block reason of a cap stop in a step with no session to hand off (triage, delivery), in public
 * words, and how to go on; the daily figure is a cross-repository total, a number only. `plan`: the run spends an
 * approved plan's budget, which its retry does not renew.
 */
export function budgetBlockReason(hit: BudgetHit, prefix: string, plan = false): string {
  const { spent, limit } = spentAndLimit(hit.spentUSD, hit.limitUSD);
  if (hit.kind === "run" && plan) {
    const budget = { limit_usd: hit.limitUSD, spent_usd: hit.spentUSD };
    const usd = exampleRaise(budget);
    const next = pastRaiseText(prefix, budget) ?? `Comment \`${prefix} retry\`, then \`${prefix} resume budget=+${usd}\` to continue with $${usd} more.`;
    return `${PLAN_REASON} ${spent}, over its approved budget of ${limit}. ${next}`;
  }
  if (hit.kind === "run") {
    return (
      `${RUN_REASON} this run spent ${spent}, over the limit of ${limit} (\`limits.max_cost_per_run_usd\`). ` +
      `Comment \`${prefix} retry\` to run it again with a new budget.`
    );
  }
  return (
    `${DAY_REASON} ${spent} of ${limit} spent today (UTC), ` +
    "so this run was stopped (`limits.max_cost_per_day_usd`). The budget resets at 00:00 UTC. " +
    `Comment \`${prefix} retry\` after that to run it again.`
  );
}

export function isBudgetReason(reason: string): boolean {
  return reason.startsWith(RUN_REASON) || reason.startsWith(DAY_REASON);
}

/** A run stopped at its approved plan's budget. */
export function isPlanBudgetReason(reason: string): boolean {
  return reason.startsWith(PLAN_REASON);
}

export function isRunBudgetReason(reason: string): boolean {
  return reason.startsWith(RUN_REASON);
}

/** The day's cap holds a question for the explorer: it is answered when the day turns. */
export function dailyQuestionWait(spentUSD: number, limitUSD: number): string {
  const { spent, limit } = spentAndLimit(spentUSD, limitUSD);
  return `${DAY_REASON} ${spent} of ${limit} spent today (UTC). abox answers this question after the budget resets at 00:00 UTC.`;
}

export function dailyRefusal(spentUSD: number, limitUSD: number, prefix: string): string {
  const { spent, limit } = spentAndLimit(spentUSD, limitUSD);
  return (
    `${DAY_REASON} ${spent} of ${limit} spent today (UTC), so nothing was started. ` +
    `The budget resets at 00:00 UTC; comment \`${prefix}\` again after that, ` +
    "or raise `limits.max_cost_per_day_usd` (`0` disables it)."
  );
}

/** For `abox doctor`; entries older than the spend window are dropped. */
export function noteUnpriced(seen: Record<string, string>, models: readonly string[], nowMs: number): void {
  const stamp = new Date(nowMs).toISOString();
  for (const model of models) seen[model] = stamp;
  const cutoff = nowMs - SPEND_DAYS_KEPT * DAY_MS;
  for (const [model, at] of Object.entries(seen)) {
    if (!(Date.parse(at) >= cutoff)) delete seen[model];
  }
}

interface CostStage {
  agent: string;
  model: string | null;
  costUSD: number;
  sessions: number;
  unpriced: boolean;
}

export function costBreakdown(cost: RunCost): CostStage[] {
  const stages = new Map<string, CostStage>();
  for (const entry of cost.sessions) {
    const agent = entry.agent || "session";
    const key = `${agent}\u0000${entry.model ?? ""}`;
    const stage = stages.get(key) ?? { agent, model: entry.model, costUSD: 0, sessions: 0, unpriced: false };
    stage.costUSD += entry.costUSD;
    stage.sessions += 1;
    stage.unpriced ||= entry.unpriced;
    stages.set(key, stage);
  }
  return [...stages.values()];
}

export function unpricedModels(cost: Pick<RunCost, "sessions">): string[] {
  const models: string[] = [];
  for (const entry of cost.sessions) {
    if (!entry.unpriced) continue;
    const model = entry.model ?? "an unnamed model";
    if (!models.includes(model)) models.push(model);
  }
  return models;
}

/** The cost a comment's extras read (`RenderContext.cost`'s shape). */
type CostFacts = { runUSD: number; unpriced: boolean; limitUSD?: number; unpricedModels?: readonly string[]; override?: string };

/**
 * A cost's extras, one line above a comment's footer (which holds the spend): the model override, "over the
 * per-run limit", the extensions' notices and the unpriced warning; null when there is none.
 */
export function costExtras(cost: CostFacts | undefined): string | null {
  if (!cost) return null;
  const parts: string[] = [];
  if (cost.override) parts.push(`Model override ${inlineCode(cost.override)}.`);
  if (cost.limitUSD !== undefined && cost.limitUSD > 0 && cost.runUSD > cost.limitUSD) parts.push(`Over the per-run limit of ${formatUSD(cost.limitUSD)}.`);
  parts.push(...costNotices());
  if (cost.unpriced) parts.push(unpricedWarning(cost.unpricedModels ?? []));
  return parts.length > 0 ? parts.join(" ") : null;
}

export function limitLine(spentUSD: number, limitUSD: number): string {
  return limitUSD > 0 ? `${formatUSD(spentUSD)} of ${formatUSD(limitUSD)}` : `${formatUSD(spentUSD)} (no limit)`;
}

export function ledgerSessions(sessions: readonly SessionCost[]): Array<Record<string, unknown>> {
  return sessions.map((entry) => ({
    id: entry.id,
    agent: entry.agent,
    parent: entry.parent,
    model: entry.model,
    ...(entry.variant ? { variant: entry.variant } : {}),
    ...(entry.startedAt ? { started_at: entry.startedAt } : {}),
    ...(entry.endedAt ? { ended_at: entry.endedAt } : {}),
    cost_usd: entry.costUSD,
    tokens: {
      input: entry.tokens.input,
      output: entry.tokens.output,
      reasoning: entry.tokens.reasoning ?? 0,
      cache_read: entry.tokens.cacheRead ?? 0,
      cache_write: entry.tokens.cacheWrite ?? 0,
    },
    ...(entry.unpriced ? { unpriced: true } : {}),
  }));
}

export const LEDGER_SESSIONS_MAX = 64;

export function ledgerSessionFields(sessions: readonly SessionCost[]): Record<string, unknown> {
  const listed = sessions.slice(0, LEDGER_SESSIONS_MAX);
  const rest = sessions.slice(LEDGER_SESSIONS_MAX);
  return {
    sessions: ledgerSessions(listed),
    ...(rest.length > 0
      ? { sessions_more: { count: rest.length, cost_usd: Math.round(rest.reduce((sum, entry) => sum + entry.costUSD, 0) * 1e6) / 1e6 } }
      : {}),
  };
}

export const HIGH_RISK_MAX = 20;

export function ledgerHighRisk(paths: readonly string[]): { high_risk: string[]; high_risk_more?: number } {
  return paths.length > HIGH_RISK_MAX ? { high_risk: paths.slice(0, HIGH_RISK_MAX), high_risk_more: paths.length - HIGH_RISK_MAX } : { high_risk: [...paths] };
}

/** A change's security-sensitive files on a ledger line; none: nothing. */
export function ledgerGuarded(paths: readonly string[]): { guarded?: string[]; guarded_more?: number } {
  if (paths.length === 0) return {};
  return { guarded: paths.slice(0, HIGH_RISK_MAX), ...(paths.length > HIGH_RISK_MAX ? { guarded_more: paths.length - HIGH_RISK_MAX } : {}) };
}

export const LEDGER_PATHS_MAX = 200;

export function ledgerPaths(paths: readonly string[]): { paths: string[]; paths_more?: number } {
  return paths.length > LEDGER_PATHS_MAX ? { paths: paths.slice(0, LEDGER_PATHS_MAX), paths_more: paths.length - LEDGER_PATHS_MAX } : { paths: [...paths] };
}
