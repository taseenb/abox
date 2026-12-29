/**
 * Adaptive polling: each repository is due at the interval its fastest engaged thread asks. A thread's clock (`active`,
 * threads.ts `noteActive`) restarts at every abox message a person may answer and at every signal from a listed person:
 * 15 s for 5 minutes, 30 s until 15 minutes, then the idle rate (`tickMs × discoveryEveryTicks`, the discovery's own
 * cadence, which asks every repository). A thread is engaged while it has a run in flight, a queued request, an engaged
 * state (`engaged.ts`) or a question for the explorer. An `items` answer's `next_ms` holds the source's next ask (all
 * its repositories) back at least that long. A pumped source is not scheduled (pump.ts). A source whose cursor a skip
 * dropped is owed an ask at once, every repository, so its "from now" is the skip's moment: its floor and a back-off
 * still hold it, and it stays owed until a page is read.
 */
import type { RepoConfig } from "../config.js";
import type { ItemsPage } from "../contracts.js";
import type { Deps } from "./deps.js";
import { engaged } from "./engaged.js";
import { threadKey } from "./threads.js";

export const FAST_MS = 15_000;
const MID_MS = 30_000;
const FAST_FOR_MS = 5 * 60_000;
const MID_FOR_MS = 15 * 60_000;

/** What the scheduler keeps, in memory: each source's repositories' last ask, each source's floor (ms), the asks a skip owes. */
export interface Polling {
  asked: Map<string, number>;
  floor: Map<string, number>;
  owed: Set<string>;
}

export function newPolling(): Polling {
  return { asked: new Map<string, number>(), floor: new Map<string, number>(), owed: new Set<string>() };
}

/** A skip owes `sources` an ask at once; each one held back answers when it can be asked (ms), else none. */
export function oweAsks(d: Deps, sources: readonly string[]): Map<string, number> {
  const held = new Map<string, number>();
  const now = d.now();
  for (const source of sources) {
    // a pumped source reads again at once, from no cursor (pump.ts)
    if (d.discovery.pumped.has(source)) continue;
    d.discovery.polling.owed.add(source);
    const from = Math.max(d.discovery.polling.floor.get(source) ?? 0, d.backoff.waitsUntil(source));
    if (from > now) held.set(source, from);
  }
  return held;
}

/** Whether a skip still owes a bound, scheduled source its ask. */
export function owesAsk(d: Deps): boolean {
  const bound = d.bound().sources;
  return [...d.discovery.polling.owed].some((source) => bound.includes(source) && !d.discovery.pumped.has(source));
}

function idleMs(d: Pick<Deps, "tuning">): number {
  return d.tuning.tickMs * d.tuning.discoveryEveryTicks;
}

/** The interval a thread's clock asks `sinceMs` after it last restarted; never slower than the idle rate. */
export function curveMs(idle: number, sinceMs: number): number {
  if (sinceMs < FAST_FOR_MS) return Math.min(FAST_MS, idle);
  if (sinceMs < MID_FOR_MS) return Math.min(MID_MS, idle);
  return idle;
}

const same = (a: string | undefined, b: string): boolean => a !== undefined && a.toLowerCase() === b.toLowerCase();

/** The clocks (ISO, none: never restarted) of `repo`'s engaged threads. */
function engagedClocks(d: Deps, repo: string): Array<string | undefined> {
  const keys = new Set<string>();
  for (const run of d.store.list()) if (same(run.repo, repo)) keys.add(threadKey(run));
  for (const entry of d.state.data.mentions.pending) if (same(entry.repo, repo)) keys.add(threadKey(entry));
  // every engaged thread (paused, blocked and done too) and one its explorer answers
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (same(record.repo, repo) && (engaged(record) || record.explore !== undefined)) keys.add(key);
  }
  return [...keys].map((key) => d.state.data.threads[key]?.active);
}

/** The interval `repo` is due at now: its fastest engaged thread's, else the idle rate. */
export function repoIntervalMs(d: Deps, repo: string, now: number = d.now()): number {
  const idle = idleMs(d);
  let interval = idle;
  for (const clock of engagedClocks(d, repo)) {
    const at = clock === undefined ? Number.NaN : Date.parse(clock);
    if (Number.isFinite(at)) interval = Math.min(interval, curveMs(idle, Math.max(0, now - at)));
  }
  return interval;
}

const askKey = (source: string, repo: string): string => `${source}\n${repo}`;

/**
 * The repositories of `repos` to ask `source` for now; null: none (its floor holds, or none is due). `all` (the
 * discovery's own cadence) or an ask a skip owes: every repository; else those whose interval, faster than the idle rate, has passed since
 * their last ask (one never asked waits for the discovery's cadence).
 */
export function dueRepos(d: Deps, source: string, repos: RepoConfig[], all: boolean): RepoConfig[] | null {
  const now = d.now();
  if ((d.discovery.polling.floor.get(source) ?? 0) > now) return null;
  if (all || d.discovery.polling.owed.has(source)) return repos;
  const idle = idleMs(d);
  const due = repos.filter((repo) => {
    const last = d.discovery.polling.asked.get(askKey(source, repo.slug));
    if (last === undefined) return false;
    const interval = repoIntervalMs(d, repo.slug, now);
    return interval < idle && now - last >= interval;
  });
  return due.length > 0 ? due : null;
}

/** `source` was asked for `repos` now; its answer's `next_ms` (none when the read failed) is its floor; a page read pays a skip's ask. */
export function noteAsked(d: Deps, source: string, repos: readonly string[], page: ItemsPage | null): void {
  const now = d.now();
  const polling = d.discovery.polling;
  for (const repo of repos) polling.asked.set(askKey(source, repo), now);
  if (page !== null) polling.owed.delete(source);
  const next = page?.next_ms;
  if (next !== undefined && next > 0) polling.floor.set(source, now + next);
  else polling.floor.delete(source);
}
