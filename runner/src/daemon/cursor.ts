/**
 * The event source's cursor is the core's: the source keeps no state. The core keeps the cursor each source answered
 * its last acknowledgement with, in state.json's `sources.NAME.cursor`, opaque, with the acknowledgement's time (`at`),
 * and passes it back as `after` at the next pass. A dry run passes it and stores nothing. `abox restore` keeps the live
 * cursor (restore.ts).
 *
 * The control verb `skip` drops every cursor: each source then starts from now, as at its first pass, and the backlog
 * it held is never read. That pass is asked at once (polling.ts `oweAsks`), unless the source is held back (`from`).
 * The skip's time is kept in the cursor's place (`since`) and passed as `items`' `since` until the source's first
 * acknowledgement, so a source that takes it reads from the skip itself, not from its first ask a few seconds later.
 */
import type { DaemonState } from "../state.js";

/** The cursor the core keeps for the source `name`; none before its first acknowledgement (the source starts from now). */
export function cursorOf(state: DaemonState, name: string): string | undefined {
  return state.sources?.[name]?.cursor;
}

/** The skip's time a source with no cursor reads from (`items`' `since`); none once a cursor is kept. */
export function sinceOf(state: DaemonState, name: string): string | undefined {
  const kept = state.sources?.[name];
  return kept?.cursor === undefined ? kept?.since : undefined;
}

/** The cursor the source answered an acknowledgement with, and when (ISO), kept for its next pass (saved with state.json). */
export function storeCursor(state: DaemonState, name: string, cursor: string, at: string): void {
  state.sources = { ...(state.sources ?? {}), [name]: { cursor, at } };
}

/**
 * A source whose cursor `skip` dropped, with its last acknowledgement's time (absent: not known); `from` (ISO): its
 * floor or a back-off holds its first ask until then: it is asked later and may read from then (one that takes the
 * skip's `since` reads from the skip).
 */
export interface SkippedSource {
  source: string;
  at?: string;
  from?: string;
}

/**
 * Every source's cursor dropped (the caller saves the state): the sources it held, by name. `at` (ISO), the skip's
 * time, is kept in each one's place as its `since`.
 */
export function skipSources(state: DaemonState, at: string): SkippedSource[] {
  const kept = Object.entries(state.sources ?? {}).sort(([a], [b]) => a.localeCompare(b));
  // one with no cursor (a skip's, not asked yet) has no backlog: it is not listed, its `since` moves to this skip
  const skipped = kept.flatMap(([source, entry]) => (entry.cursor === undefined ? [] : [{ source, ...(entry.at !== undefined ? { at: entry.at } : {}) }]));
  state.sources = Object.fromEntries(kept.map(([source]) => [source, { since: at }]));
  if (kept.length === 0) delete state.sources;
  return skipped;
}
