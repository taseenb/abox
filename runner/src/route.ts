/** The core's items: the settled ones, why a run waits, the refusals' throttle, a resolved thread. No I/O. (What an item does: `daemon/control.ts`.) */
import type { TaskState } from "./contracts.js";

/** An item settled, `SOURCE:ID` (daemon/mentions.ts `processedKey`), to when it was settled. */
export type ProcessedMentions = Record<string, string>;

const DAY_MS = 86_400_000;

/**
 * Drop entries older than `maxAgeMs`, keep the newest `maxEntries` and all of `sinceMs` or later (when a source was
 * last acknowledged: it may give those messages again, and one that is forgotten would be carried out twice). An edit of a message whose id went is not read
 * (daemon/discover.ts holds it by its time).
 */
export function pruneProcessed(
  processed: Readonly<ProcessedMentions>,
  nowMs: number,
  options: { maxEntries?: number; maxAgeMs?: number; sinceMs?: number } = {},
): ProcessedMentions {
  const maxEntries = options.maxEntries ?? 500;
  const sinceMs = options.sinceMs ?? Infinity;
  const maxAgeMs = options.maxAgeMs ?? 90 * DAY_MS;
  const kept = Object.entries(processed)
    .map(([key, at]) => ({ key, at, ms: Date.parse(at) }))
    .filter((entry) => Number.isFinite(entry.ms) && nowMs - entry.ms <= maxAgeMs)
    .sort((a, b) => b.ms - a.ms)
    .filter((entry, i) => i < maxEntries || entry.ms >= sinceMs);
  return Object.fromEntries(kept.map((entry) => [entry.key, entry.at]));
}

export type RefusalThrottle = Record<string, string>;

const REFUSAL_WINDOW_MS = 3_600_000;

/** The throttle keys a refusal by `SOURCE:THREAD` (the item's own thread or change). */
export function refusalDue(
  throttle: Readonly<RefusalThrottle>,
  thread: string,
  nowMs: number,
): boolean {
  const last = Date.parse(throttle[thread] ?? "");
  return !Number.isFinite(last) || nowMs - last >= REFUSAL_WINDOW_MS;
}

export function recordRefusal(
  throttle: Readonly<RefusalThrottle>,
  thread: string,
  nowMs: number,
): RefusalThrottle {
  const next: RefusalThrottle = {};
  for (const [key, at] of Object.entries(throttle)) {
    const last = Date.parse(at);
    if (Number.isFinite(last) && nowMs - last < REFUSAL_WINDOW_MS) next[key] = at;
  }
  next[thread] = new Date(nowMs).toISOString();
  return next;
}

/** Why a run cannot start now: `waiting` (a repository run first), `budget` (day's cap reserved), `restart-owed`. */
export type WaitReason = "repo" | "waiting" | "slots" | "budget" | "memory" | "disk" | "restart-owed";

export const QUEUE_REASONS: Record<WaitReason, string> = {
  repo: "another job in this repository is running",
  waiting: "another job in this repository is waiting to start",
  slots: "abox is running as many jobs as this box allows",
  budget: "waiting for the runs in flight to finish within today's budget",
  memory: "the box is busy (memory)",
  disk: "the box is busy (disk)",
  "restart-owed": "waiting for the harness to restart",
};

export interface ResolvedThread {
  source: string;
  repo: string;
  /** The thread's canonical id (for a foreign change, its conversation): the core's state and runs are keyed by it. */
  thread: string;
  thread_short: string;
  number?: number;
  title: string;
  url: string;
  subject: "thread" | "own-change" | "foreign-change";
  open: boolean;
  state: TaskState;
  change: string | null;
  replyTo: string;
  /** The change the item was said on, when its thread is another source's: replies go to this thread. */
  via?: string;
}
