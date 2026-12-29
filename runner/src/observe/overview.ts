import { AROUND, around, type AroundPaths } from "./around.js";
import { readStatus, STEP_STAGES, type StatusDoc } from "../state.js";
import { stripUnsafeChars } from "../safetext.js";
import { taskTypeOf } from "../task-type.js";
import { owedOf, readLimits } from "./health.js";
import type { Index } from "./index.js";
import type { LiveAgent, LiveView, MetaView, OverviewDay, OverviewView } from "./types.js";

/**
 * A day is the UTC day of a run's first event; a run's cost is `cost_total_usd` of its terminal event (children
 * included); a run is "retried" when it was blocked and a later run exists on its issue.
 */

export const OVERVIEW_DAYS_DEFAULT = 14;
export const OVERVIEW_DAYS_MAX = 90;

const DAY_MS = 86_400_000;
const dayOf = (ms: number): string => new Date(ms).toISOString().slice(0, 10);

export function percentile(sorted: readonly number[], p: number): number | null {
  if (sorted.length === 0) return null;
  const rank = Math.ceil((p / 100) * sorted.length);
  return sorted[Math.min(sorted.length, Math.max(1, rank)) - 1] ?? null;
}

interface OverviewDeps {
  index: Index;
  stateDir: string;
  configPath: string;
  now?: () => number;
}

export function overview(deps: OverviewDeps, days = OVERVIEW_DAYS_DEFAULT): OverviewView {
  const span = Math.min(OVERVIEW_DAYS_MAX, Math.max(1, Math.trunc(days)));
  const now = deps.now?.() ?? Date.now();
  const to = dayOf(now);
  const from = dayOf(now - (span - 1) * DAY_MS);
  const data = deps.index.overviewData(from, to);

  const byDay = new Map<string, OverviewDay>(data.days.map((d) => [d.day, d]));
  const series: OverviewDay[] = [];
  for (let i = 0; i < span; i += 1) {
    const day = dayOf(now - (span - 1 - i) * DAY_MS);
    series.push(byDay.get(day) ?? { day, runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0, side_cost_usd: 0 });
  }
  const totals = series.reduce(
    (sum, d) => ({
      runs: sum.runs + d.runs,
      delivered: sum.delivered + d.delivered,
      blocked: sum.blocked + d.blocked,
      cost_usd: sum.cost_usd + d.cost_usd,
      input_tokens: sum.input_tokens + d.input_tokens,
      output_tokens: sum.output_tokens + d.output_tokens,
    }),
    { runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0 },
  );

  // A run stopped by a budget or an error writes its total without a session list, so the difference is its own line;
  // the models hold the explorer's and the interpreter's spend too, which no run's total holds.
  const attributed = data.models.reduce((sum, m) => sum + m.cost_usd, 0) - series.reduce((sum, d) => sum + d.side_cost_usd, 0);
  const cost_by_model = [...data.models];
  if (totals.cost_usd - attributed > 1e-9) cost_by_model.push({ model: "(not itemised)", cost_usd: totals.cost_usd - attributed, sessions: 0 });

  const status = readStatus(deps.stateDir);
  const limits = readLimits(deps.configPath);
  const fromDaemon = status && status.spend_day === to && typeof status.spend_today_usd === "number";
  const budget = typeof status?.budget_day_usd === "number" ? status.budget_day_usd : (limits?.max_cost_per_day_usd ?? null);

  return {
    days: span,
    from,
    to,
    series,
    totals,
    duration_s: { p50: percentile(data.durations, 50), p90: percentile(data.durations, 90) },
    cost_by_model,
    blocked_classes: data.classes,
    retried: data.retried,
    today: { day: to, spend_usd: fromDaemon ? (status.spend_today_usd as number) : (byDay.get(to)?.cost_usd ?? 0) + (byDay.get(to)?.side_cost_usd ?? 0), budget_usd: budget !== null && budget > 0 ? budget : null },
    ...agentdSays(status),
  };
}

/** What `abox status` prints of agentd's own words: `waiting` (it starts no work) and `warnings`, checked and cut. */
function agentdSays(status: StatusDoc | null): Pick<OverviewView, "waiting" | "warnings"> {
  const out: Pick<OverviewView, "waiting" | "warnings"> = {};
  if (typeof status?.waiting === "string" && status.waiting !== "") out.waiting = status.waiting.slice(0, 200);
  const warnings = Array.isArray(status?.warnings) ? status.warnings.filter((line): line is string => typeof line === "string" && line !== "") : [];
  if (warnings.length > 0) out.warnings = warnings.slice(0, 16).map((line) => line.slice(0, 500));
  return out;
}

interface LiveDeps {
  index: Index;
  stateDir: string;
  around?: AroundPaths | undefined;
}

const whole = (value: unknown, least: number): number | null => (typeof value === "number" && Number.isInteger(value) && value >= least ? value : null);

const TITLE_CHARS = 80;
/** A title is text from outside: one line, and no more of it than a card shows. */
function titleOf(title: string): string {
  const line = stripUnsafeChars(title).replace(/\s+/g, " ").trim();
  return line.length > TITLE_CHARS ? `${line.slice(0, TITLE_CHARS - 1).replace(/[\ud800-\udbff]$/, "")}…` : line;
}

function queueOf(status: StatusDoc | null): LiveView["queue"] {
  return (Array.isArray(status?.queue) ? status.queue.slice(0, 16) : []).flatMap((entry) => {
    if (typeof entry?.source !== "string" || typeof entry.thread !== "string" || typeof entry.repo !== "string") return [];
    const { source, thread, repo, project } = entry;
    return [{ source: source.slice(0, 80), thread: thread.slice(0, 300), repo: repo.slice(0, 200), ...(typeof project === "string" ? { project: project.slice(0, 80) } : {}) }];
  });
}

export function live(deps: LiveDeps, runId: string | null, after: number): LiveView {
  const status = readStatus(deps.stateDir);
  const runs: LiveView["runs"] = [];
  for (const run of Array.isArray(status?.runs) ? status.runs.slice(0, 16) : []) {
    if (typeof run?.repo !== "string" || typeof run.source !== "string" || typeof run.thread !== "string" || typeof run.run_id !== "string") continue;
    runs.push({
      run_id: run.run_id.slice(0, 80),
      source: run.source.slice(0, 80),
      thread: run.thread.slice(0, 300),
      repo: run.repo.slice(0, 200),
      ...(typeof run.project === "string" ? { project: run.project.slice(0, 80) } : {}),
      ...(Array.isArray(run.repos) ? { repos: run.repos.filter((repo): repo is string => typeof repo === "string").slice(0, 32).map((repo) => repo.slice(0, 200)) } : {}),
      title: typeof run.title === "string" && run.title !== "" ? titleOf(run.title) : null,
      thread_url: deps.index.runs({ thread: run.thread, limit: 1 }).runs[0]?.thread_url ?? null,
      type: taskTypeOf(run.type),
      phase: typeof run.phase === "string" ? run.phase.slice(0, 40) : null,
      change: typeof run.change === "string" ? run.change.slice(0, 300) : null,
      started_at: typeof run.started_at === "string" ? run.started_at.slice(0, 40) : null,
      last_activity_at: typeof run.last_activity_at === "string" ? run.last_activity_at.slice(0, 40) : null,
      cost_usd: typeof run.cost_usd === "number" ? run.cost_usd : null,
      step: STEP_STAGES.find((stage) => stage === run.step) ?? null,
      review_rounds: whole(run.review_rounds, 0),
      ...((n) => (n !== null ? { session: n } : {}))(whole(run.session, 2)),
      waiting: typeof run.waiting?.reason === "string" && run.waiting.reason !== "" ? run.waiting.reason.slice(0, 300) : null,
      slot: whole(run.slot, 0),
      ...liveAgents(run.agents, run.agents_more),
    });
  }
  const target = runId ?? runs[0]?.run_id ?? null;
  const records = target === null ? [] : deps.index.after(target, after);
  return {
    runs,
    slots: whole(status?.capacity?.slots, 1),
    queue: queueOf(status),
    ...around(deps.around ?? AROUND),
    records,
    after: records.reduce((max, r) => Math.max(max, r.n), after),
    updated_at: status?.updated_at ?? null,
    ...owedOf(status),
    ...wordsOfStatus(status),
  };
}

// daemon/health.ts' rule: printable, no Markdown metacharacter, no edge space
const WORD = /^(?! )[^\x00-\x1f\x7f\\`*_{}[\]<>()#+!|~]{1,32}(?<! )$/;
const word = (value: unknown): string | undefined => (typeof value === "string" && WORD.test(value) ? value : undefined);

/** The providers' words agentd's status says (`sources.NAME.words`, `repo_host.words`), each one checked; none: absent. */
export function wordsOfStatus(status: StatusDoc | null): Pick<LiveView, "words"> {
  const sources: Record<string, { thread: string; threads: string }> = {};
  for (const [name, entry] of Object.entries(status?.sources ?? {}).slice(0, 16)) {
    const said = (entry?.words ?? null) as Record<string, unknown> | null;
    const thread = word(said?.thread);
    const threads = word(said?.threads);
    if (thread !== undefined && threads !== undefined) sources[name.slice(0, 80)] = { thread, threads };
  }
  const said = (status?.repo_host?.words ?? null) as Record<string, unknown> | null;
  const change = word(said?.change);
  const changes = word(said?.changes);
  const short = word(said?.short);
  const host = change !== undefined && changes !== undefined ? { change, changes, ...(short !== undefined ? { short } : {}) } : undefined;
  if (host === undefined && Object.keys(sources).length === 0) return {};
  return { words: { sources, ...(host !== undefined ? { host } : {}) } };
}

const LIVE_AGENTS_MAX = 16;

function liveAgents(listed: unknown, more: unknown): { agents: LiveAgent[]; agents_more: number } {
  const word = (value: unknown, max: number): string | null => (typeof value === "string" ? value.slice(0, max) : null);
  const agents: LiveAgent[] = [];
  const entries = Array.isArray(listed) ? listed : [];
  for (const entry of entries.slice(0, LIVE_AGENTS_MAX) as Array<Record<string, unknown> | null>) {
    const session = word(entry?.session, 128);
    if (entry === null || typeof entry !== "object" || session === null) continue;
    const state = entry.state === "active" || entry.state === "done" ? entry.state : "idle";
    const cost = typeof entry.cost_usd === "number" && Number.isFinite(entry.cost_usd) ? entry.cost_usd : 0;
    const number = whole(entry.number, 1);
    agents.push({ session, ...(number !== null ? { number } : {}), agent: word(entry.agent, 40), parent: word(entry.parent, 128), model: word(entry.model, 200), state, started_at: word(entry.started_at, 40), cost_usd: cost });
  }
  const counted = typeof more === "number" && Number.isInteger(more) && more > 0 ? more : 0;
  return { agents, agents_more: counted + Math.max(0, entries.length - LIVE_AGENTS_MAX) };
}

export function boxMeta(deps: { index: Index; configPath: string }): Pick<MetaView, "retention" | "index"> {
  const limits = readLimits(deps.configPath);
  deps.index.sync();
  const stats = deps.index.stats();
  return {
    retention: { trail_retention_days: limits?.trail_retention_days ?? null, trail_max_mb: limits?.trail_max_mb ?? null },
    index: { version: stats.version, runs: stats.runs, trail_records: stats.trail_records, rebuilt: stats.rebuilt },
  };
}
