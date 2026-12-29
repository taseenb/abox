/**
 * A run named by its id or its last 8 hex digits, as `abox history` and the web take it. Apart from
 * `index.ts`, which may not grow (`test/source-size.test.ts`).
 */
import type { Index } from "./index.js";

/** A run id's last 8 hex digits (`ledger.ts` `newRunID`). */
const SHORT_RUN_ID = /^[0-9a-f]{8}$/;
const RESOLVE_MAX = 20;
/** The runs read for a short id (`Index.runs`' `q`, its page's most): those whose text holds it; ids ending in it kept. */
const SCAN = 200;

/**
 * The runs an id names: the one run with that id, else, for 8 hex digits, every run whose id ends `-SHORT` (newest
 * first, at most `RESOLVE_MAX`: a forged ledger cannot make the answer large). None is `[]`.
 */
export function resolveRun(index: Index, runId: string): string[] {
  if (runId === "") return [];
  if (index.detail(runId) !== null) return [runId];
  if (!SHORT_RUN_ID.test(runId)) return [];
  const ids = index.runs({ q: runId, limit: SCAN }).runs.map((row) => row.run_id).filter((id) => id.endsWith(`-${runId}`));
  return [...new Set(ids)].sort().reverse().slice(0, RESOLVE_MAX);
}
