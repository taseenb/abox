import { existsSync } from "node:fs";

import { NO_RUN_STAGES, RECONCILE_RUN_ID } from "../src/ledger.js";
import { foldRun, isRunLine, parseLedgerLine, type LedgerLine } from "../src/observe/runs.js";
import { scanFile, trailPath } from "../src/observe/trail.js";
import type { RunRow, TrailRecord } from "../src/observe/types.js";

/** A line that is a stage of a run, else null. */
export function parseRunLine(line: string): LedgerLine | null {
  const event = parseLedgerLine(line);
  return event !== null && isRunLine(event) ? event : null;
}

export function sortEvents(events: LedgerLine[]): LedgerLine[] {
  return [...events].sort((a, b) => (a.ts < b.ts ? -1 : a.ts > b.ts ? 1 : 0));
}

/**
 * The observe tests' oracle: a ledger's text folded whole into its runs, and a run's trail read whole. The web server
 * reads both through the index (observe/index.ts); these give what it must agree with.
 */
export function parseLedger(text: string): LedgerLine[] {
  const events: LedgerLine[] = [];
  for (const line of text.split("\n")) {
    const event = parseLedgerLine(line);
    if (event) events.push(event);
  }
  return events;
}

export function foldLedger(events: LedgerLine[], now: number): RunRow[] {
  const groups = new Map<string, LedgerLine[]>();
  for (const event of events) {
    // as history's noRunLine (cli/internal/box/ledger_norun.go): a stage of no run, a reconcile line, or no run id
    if ((typeof event.stage === "string" && NO_RUN_STAGES.includes(event.stage)) || event.run_id === RECONCILE_RUN_ID || event.run_id === "") continue;
    const group = groups.get(event.run_id);
    if (group) group.push(event);
    else groups.set(event.run_id, [event]);
  }
  const rows = [...groups.values()].map((group) => foldRun(sortEvents(group), now));
  rows.sort((a, b) => (a.started < b.started ? -1 : a.started > b.started ? 1 : a.run_id < b.run_id ? -1 : a.run_id > b.run_id ? 1 : 0));
  markRetried(rows);
  return rows;
}

/** A blocked run with a later run on its thread was retried. */
function markRetried(rows: RunRow[]): void {
  const latest = new Map<string, string>();
  for (const row of rows) {
    const key = `${row.source}:${row.thread}`;
    const at = latest.get(key);
    if (at === undefined || row.started > at) latest.set(key, row.started);
  }
  for (const row of rows) row.retried = row.outcome === "blocked" && (latest.get(`${row.source}:${row.thread}`) ?? "") > row.started;
}

export function readTrail(stateDir: string, runId: string): TrailRecord[] {
  const path = trailPath(stateDir, runId);
  if (path === null || !existsSync(path)) return [];
  const records: TrailRecord[] = [];
  scanFile(path, 0, ({ value }) => records.push(value));
  return records;
}
