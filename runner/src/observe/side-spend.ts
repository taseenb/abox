import { scrub, type LedgerLine } from "./runs.js";
import type { OverviewDay, StatsBy, StatsRow } from "./types.js";

/**
 * What the explorer and the interpreter spend, which no run holds (their lines are no run's stage,
 * `NO_RUN_STAGES`). One row per explorer run, keyed by its run id and counted once, its last line (a requeued attempt is
 * a new run); one per interpreter line, keyed `interpret:<offset>` (its run id is its task's). The day is the line's
 * UTC day. The runs' tables never hold it: the charts and the statistics add it beside them.
 */
export const SIDE_SPEND_SCHEMA = `CREATE TABLE side_spend (key TEXT PRIMARY KEY, day TEXT NOT NULL, kind TEXT NOT NULL, repo TEXT NOT NULL COLLATE NOCASE, model TEXT, cost_usd REAL NOT NULL);
CREATE INDEX side_spend_day ON side_spend (day);`;

type Param = string | number | null;
type Write = (sql: string, ...params: Param[]) => unknown;
type All = (sql: string, ...params: Param[]) => Array<Record<string, unknown>>;
type Group = Omit<StatsRow, "median_session_s">;

const word = (value: unknown): string | null => (typeof value === "string" && value !== "" ? scrub([...value].slice(0, 200).join("")) : null);

/** Fills `side_spend` from a ledger line; true when it is the explorer's end or the interpreter's line. */
export function putSideSpend(write: Write, line: LedgerLine, off: number): boolean {
  const kind = line.stage === "explore_finished" ? "explorer" : line.stage === "interpret" ? "interpreter" : null;
  if (kind === null) return false;
  const cost = typeof line.cost_usd === "number" && Number.isFinite(line.cost_usd) && line.cost_usd > 0 ? line.cost_usd : 0;
  const key = kind === "explorer" && line.run_id !== "" ? line.run_id : `${kind === "explorer" ? "explore" : "interpret"}:${off}`;
  write(
    `INSERT INTO side_spend (key, day, kind, repo, model, cost_usd) VALUES (?, ?, ?, ?, ?, ?)
     ON CONFLICT (key) DO UPDATE SET day = excluded.day, kind = excluded.kind, repo = excluded.repo, model = excluded.model, cost_usd = excluded.cost_usd`,
    key,
    line.ts.slice(0, 10),
    kind,
    word(line.repo) ?? "",
    word(line.model),
    cost,
  );
  return true;
}

/** The runs' days, each with its side spend (`side_cost_usd`); a day with side spend only is a day of no run. */
export function withSideDays(all: All, days: Array<Omit<OverviewDay, "side_cost_usd">>, from: string, to: string): OverviewDay[] {
  const byDay = new Map<string, OverviewDay>(days.map((d) => [d.day, { ...d, side_cost_usd: 0 }]));
  for (const r of all("SELECT day, SUM(cost_usd) AS cost FROM side_spend WHERE day >= ? AND day <= ? GROUP BY day", from, to)) {
    const day = String(r.day);
    const entry = byDay.get(day) ?? { day, runs: 0, delivered: 0, blocked: 0, cost_usd: 0, input_tokens: 0, output_tokens: 0, side_cost_usd: 0 };
    entry.side_cost_usd = Number(r.cost);
    byDay.set(day, entry);
  }
  return [...byDay.values()].sort((a, b) => (a.day < b.day ? -1 : a.day > b.day ? 1 : 0));
}

const SIDE_COLUMNS: Record<StatsBy, string> = {
  model: "model",
  // providerOf's rule (runs.ts): the model's part before its first slash, none when the slash comes first
  provider: "CASE WHEN instr(model, '/') > 1 THEN substr(model, 1, instr(model, '/') - 1) END",
  role: "kind",
};
const SIDE_PERIOD = "day >= ? AND day <= ? AND (? IS NULL OR repo = ?)";

/** The statistics' groups with the side spend added by model, provider, or role (`explorer`, `interpreter`): no run, no session. */
export function withSideGroups(all: All, groups: Group[], by: StatsBy, from: string, to: string, repo: string | null): Group[] {
  const byKey = new Map(groups.map((group) => [group.key, { ...group }]));
  for (const r of all(`SELECT COALESCE(${SIDE_COLUMNS[by]}, '(unknown)') AS key, SUM(cost_usd) AS cost FROM side_spend WHERE ${SIDE_PERIOD} GROUP BY key`, from, to, repo, repo)) {
    const key = String(r.key);
    const group = byKey.get(key);
    if (group) group.cost_usd += Number(r.cost);
    else byKey.set(key, { key, runs: 0, sessions: 0, cost_usd: Number(r.cost), tokens: { input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 }, unpriced: 0 });
  }
  return [...byKey.values()].sort((a, b) => b.cost_usd - a.cost_usd || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
}

/** The period's side spend, added to the statistics' total: the cost no session accounts for stays the runs'. */
export function sideTotal(all: All, from: string, to: string, repo: string | null): number {
  return Number(all(`SELECT COALESCE(SUM(cost_usd), 0) AS cost FROM side_spend WHERE ${SIDE_PERIOD}`, from, to, repo, repo)[0]?.cost ?? 0);
}
