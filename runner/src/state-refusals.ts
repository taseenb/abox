/**
 * The refusals agentd sent: a person not on the people list typed a command, and the thread was told once. The daemon's
 * state keeps the last `REFUSALS_KEPT` (`mentions.refusals`, newest first), and status.json shows them as `refusals`,
 * so the web lists each one with a button to add the person.
 *
 * Who was told where (`mentions.told`) is kept here too, never in a thread's record: a stranger's command makes no task
 * state, and the list keeps the newest `TOLD_KEPT` marks, so a flood of strangers cannot grow the state.
 */

const REFUSALS_KEPT = 20;

/** The newest marks of who was told on which thread: past them, an old thread's stranger may be told a second time. */
export const TOLD_KEPT = 500;

export interface Refusal {
  at: string;
  /** `source:id` as the source gave it (the id keeps its case). */
  person: string;
  name: string;
  /** The source's thread id: shown as text, never made into a link. */
  thread: string;
  repo?: string;
}

/** A thread (`SOURCE:THREAD`) told once: that `person` (`source:id`, lower case) is not listed; none: that it has no target. */
export interface Told {
  thread: string;
  person?: string;
}

/** The `mentions` state's refusals: the ones sent (status.json's) and the marks of who was told where. */
export interface RefusalsState {
  /** The refusals sent, newest first, the last 20: status.json's `refusals`. */
  refusals?: Refusal[];
  /** Who was told on which thread, newest first, the last `TOLD_KEPT`. */
  told?: Told[];
}

const isText = (value: unknown): value is string => typeof value === "string" && value !== "";

/** A stored list's well-formed entries (unknown fields left out), the newest `REFUSALS_KEPT`. */
function validRefusals(raw: unknown[]): Refusal[] {
  const out: Refusal[] = [];
  for (const value of raw) {
    if (typeof value !== "object" || value === null || Array.isArray(value)) continue;
    const entry = value as Record<string, unknown>;
    if (!isText(entry.at) || !Number.isFinite(Date.parse(entry.at)) || !isText(entry.person) || typeof entry.name !== "string" || !isText(entry.thread)) continue;
    out.push({ at: entry.at, person: entry.person, name: entry.name, thread: entry.thread, ...(isText(entry.repo) ? { repo: entry.repo } : {}) });
  }
  return out.slice(0, REFUSALS_KEPT);
}

/** `list` with `refusal` first, the newest `REFUSALS_KEPT` kept. */
export function withRefusal(list: readonly Refusal[] | undefined, refusal: Refusal): Refusal[] {
  return [refusal, ...(list ?? [])].slice(0, REFUSALS_KEPT);
}

const sameTold = (a: Told, b: Told): boolean => a.thread === b.thread && a.person === b.person;

/** Whether `list` holds the mark `told`. */
export function toldIn(list: readonly Told[] | undefined, told: Told): boolean {
  return (list ?? []).some((entry) => sameTold(entry, told));
}

/** `list` with `told` first (once), the newest `TOLD_KEPT` kept. */
export function withTold(list: readonly Told[] | undefined, told: Told): Told[] {
  return [told, ...(list ?? []).filter((entry) => !sameTold(entry, told))].slice(0, TOLD_KEPT);
}

/** A stored list's well-formed marks (unknown fields left out), the newest `TOLD_KEPT`. */
function validTold(raw: unknown[]): Told[] {
  const out: Told[] = [];
  for (const value of raw) {
    if (typeof value !== "object" || value === null || Array.isArray(value)) continue;
    const entry = value as Record<string, unknown>;
    if (!isText(entry.thread) || (entry.person !== undefined && !isText(entry.person))) continue;
    out.push({ thread: entry.thread, ...(isText(entry.person) ? { person: entry.person } : {}) });
  }
  return out.slice(0, TOLD_KEPT);
}

/** The stored `mentions` fields of the refusals, each well formed; one malformed or absent is left out. */
export function refusalsAtLoad(raw: Record<string, unknown>): RefusalsState {
  return {
    ...(Array.isArray(raw.refusals) ? { refusals: validRefusals(raw.refusals) } : {}),
    ...(Array.isArray(raw.told) ? { told: validTold(raw.told) } : {}),
  };
}
