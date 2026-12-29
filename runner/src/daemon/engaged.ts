/**
 * Engaged threads: a task's thread from the `/abox` that starts it until it ends. Its plain messages are the core's
 * (`follow` in `items`; `inbox.ts`). No source call here.
 */
import type { TaskState } from "../contracts.js";
import type { ThreadRecord } from "../state.js";
import { changesOf } from "../state-changes.js";
import type { Deps } from "./deps.js";
import type { ThreadRef } from "./threads.js";

/**
 * The states of an engaged thread; `idle` and `cancelled` are not (a `done` task is engaged until its thread closes,
 * `closed.ts`; `/abox stop` quiets a thread until the next `/abox`).
 */
const ENGAGED_STATES: readonly TaskState[] = ["queued", "working", "waiting", "paused", "review", "blocked", "done"];

/**
 * The most threads and changes one `items` ask's `follow` names: it travels in a GET query, and Node refuses a request
 * head over 16 KiB (about 400 names). Past it the core asks again, 200 at a time, `follow_only` (`discover.ts`
 * `readItems`): every engaged thread is read.
 */
export const MAX_FOLLOW = 200;

interface EngagedThread {
  thread: string;
  /** Its open changes (a project's: each member's), as the source names them. */
  changes: string[];
  active?: string;
}

export function engaged(record: ThreadRecord | undefined): boolean {
  return record !== undefined && ENGAGED_STATES.includes(record.state) && record.closed === undefined;
}

function openChanges(record: ThreadRecord): string[] {
  return changesOf(record).flatMap((member) => (member.change !== undefined && member.ended === undefined ? [member.change] : []));
}

/** The source's engaged threads, the most recently active first (its polling clock, else when it entered its state). */
export function engagedThreads(d: Deps, source: string): EngagedThread[] {
  const found: EngagedThread[] = [];
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (!key.startsWith(`${source}:`) || !engaged(record)) continue;
    const active = record.active ?? record.since;
    found.push({ thread: key.slice(source.length + 1), changes: openChanges(record), ...(active !== undefined ? { active } : {}) });
  }
  const at = (entry: EngagedThread): number => Date.parse(entry.active ?? "") || 0;
  return found.sort((a, b) => at(b) - at(a));
}

/**
 * What `items`' `follow` names for `source`, in asks of `MAX_FOLLOW` names at most: each engaged thread, then its open
 * changes, the most recently active first (none: no ask names any).
 */
export function followOf(d: Deps, source: string): string[][] {
  const names = new Set<string>();
  for (const entry of engagedThreads(d, source)) {
    for (const name of [entry.thread, ...entry.changes]) names.add(name);
  }
  const all = [...names];
  const asks: string[][] = [];
  for (let at = 0; at < all.length; at += MAX_FOLLOW) asks.push(all.slice(at, at + MAX_FOLLOW));
  return asks;
}

/**
 * The engaged thread a plain message on `thread` is for: its own record, else the one whose open changes hold it (a
 * message on a change resolves to its thread, as a command does); null when none is engaged.
 */
export function engagedThreadOf(d: Deps, at: ThreadRef & { repo?: string }): ThreadRef | null {
  if (engaged(d.state.data.threads[`${at.source}:${at.thread}`])) return { source: at.source, thread: at.thread };
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (!key.startsWith(`${at.source}:`) || !engaged(record)) continue;
    const held = changesOf(record).some((member) =>
      member.change === at.thread && member.ended === undefined && (at.repo === undefined || member.repo.toLowerCase() === at.repo.toLowerCase()));
    if (held) return { source: at.source, thread: key.slice(at.source.length + 1) };
  }
  return null;
}
