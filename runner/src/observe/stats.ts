import { BadQuery, type Index } from "./index.js";
import { OVERVIEW_DAYS_DEFAULT, percentile } from "./overview.js";
import type { StatsBy, StatsView, StepStats } from "./types.js";

/** No trail is read, so a run whose trail was pruned still counts. */

const STATS_BY: readonly StatsBy[] = ["model", "provider", "role"];

/** verify.ts `DELIVERY_STEPS` in order; a test keeps the two the same. */
export const STEP_ORDER: readonly string[] = ["export", "tests", "scan", "push", "change"];

interface StatsQuery {
  by?: string;
  from?: string;
  to?: string;
  repo?: string;
}

const DAY_MS = 86_400_000;
const dayOf = (ms: number): string => new Date(ms).toISOString().slice(0, 10);
const isDay = (value: string): boolean => /^[0-9]{4}-[0-9]{2}-[0-9]{2}$/.test(value) && !Number.isNaN(Date.parse(value)) && dayOf(Date.parse(value)) === value;
const usd = (n: number): number => Math.round(n * 1e6) / 1e6;

export function stats(index: Index, query: StatsQuery, now: number): StatsView {
  const by = (query.by ?? "model") as StatsBy;
  if (!STATS_BY.includes(by)) throw new BadQuery("by must be model, provider or role");
  for (const name of ["from", "to"] as const) {
    const value = query[name];
    if (value !== undefined && !isDay(value)) throw new BadQuery(`${name} must be a day (YYYY-MM-DD)`);
  }
  const to = query.to ?? dayOf(now);
  const from = query.from ?? dayOf(Date.parse(to) - (OVERVIEW_DAYS_DEFAULT - 1) * DAY_MS);
  if (from > to) throw new BadQuery("from is after to");
  const repo = query.repo ?? null;

  const data = index.breakdown(by, from, to, repo);
  const rows = data.groups.map((group) => {
    const spans = data.spans.get(group.key) ?? [];
    const median = percentile(spans, 50);
    return { ...group, cost_usd: usd(group.cost_usd), median_session_s: median === null ? null : Math.round(median * 10) / 10 };
  });
  const attributed = data.groups.reduce((sum, group) => sum + group.cost_usd, 0);
  const unitemised = { runs: data.bare.runs, cost_usd: usd(Math.max(0, data.total_usd - attributed)) };

  const times = new Map<string, { ms: number[]; failed: number }>();
  for (const entry of data.steps) {
    const step = times.get(entry.step) ?? { ms: [], failed: 0 };
    step.ms.push(entry.ms); // sorted by the query
    if (entry.failed) step.failed += 1;
    times.set(entry.step, step);
  }
  const rank = (step: string): number => (STEP_ORDER.includes(step) ? STEP_ORDER.indexOf(step) : STEP_ORDER.length);
  const steps: StepStats[] = [...times]
    .sort(([a], [b]) => rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0))
    .map(([step, { ms, failed }]) => ({ step, count: ms.length, failed, median_ms: percentile(ms, 50), p90_ms: percentile(ms, 90) }));
  return { by, from, to, repo, rows, unitemised, steps };
}
