/**
 * GitHub's source's cursor, kept by the core (state.json), passed back as `after`; JSON, opaque to the core:
 *
 *   {"v":1,"since":{"acme/web":"2026-11-22T10:30:00Z"}}                       acknowledged: each repository's `since`
 *   {"v":1,"since":{…},"next":{"acme/web":"2026-11-22T10:42:00Z"}}            an answer: each polled repository's next
 *
 * `since` is inclusive (a comment at it comes again; the core drops the settled id). An acknowledgement moves each
 * polled repository to its `next` but one with a retried item. An unreadable cursor starts every repository from now,
 * never from the start of its history. `bodies`: each repository's issue bodies the core settled; never given again,
 * kept while the repository is configured, never pruned by count or age (the core's settled set forgets).
 */
import { errorMessage } from "../../lib/text.ts";

interface Cursor {
  /** Each repository's `since` (ISO 8601). */
  since: Record<string, string>;
  /** An answer's: each repository it polled, where its acknowledgement moves it. */
  next?: Record<string, string>;
  /** Each repository's settled issue bodies, by issue number (sorted). */
  bodies?: Record<string, number[]>;
  /** An answer's: the issue bodies it gives, each repository's. */
  taken?: Record<string, number[]>;
}

/**
 * An item's id is its comment's key (`owner/name#issue:ID`, `owner/name#inline:ID`, `owner/name#issue-body:N`,
 * `owner/name#review:ID`) or a new issue's (`owner/name#opened:N`): its repository.
 */
const ITEM_REPO = /^([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)#(?:issue|inline|issue-body|review|opened):[1-9][0-9]*$/;

const isTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));

function times(value: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  if (value === null || typeof value !== "object" || Array.isArray(value)) return out;
  for (const [repo, at] of Object.entries(value)) if (isTime(at)) out[repo] = at;
  return out;
}

function numbers(value: unknown): Record<string, number[]> {
  const out: Record<string, number[]> = {};
  if (value === null || typeof value !== "object" || Array.isArray(value)) return out;
  for (const [repo, list] of Object.entries(value)) {
    if (!Array.isArray(list)) continue;
    const kept = [...new Set(list.filter((n): n is number => typeof n === "number" && Number.isSafeInteger(n) && n > 0))].sort((a, b) => a - b);
    if (kept.length > 0) out[repo] = kept;
  }
  return out;
}

const some = (value: Record<string, number[]> | undefined): value is Record<string, number[]> =>
  value !== undefined && Object.keys(value).length > 0;

export function encodeCursor(cursor: Cursor): string {
  return JSON.stringify({
    v: 1,
    since: cursor.since,
    ...(cursor.next ? { next: cursor.next } : {}),
    ...(some(cursor.bodies) ? { bodies: cursor.bodies } : {}),
    ...(some(cursor.taken) ? { taken: cursor.taken } : {}),
  });
}

/** `after` as a cursor; none (every repository from now) when absent or unreadable (said). */
export function readCursor(after: string | undefined, log: (event: Record<string, unknown>) => void = () => {}): Cursor | null {
  if (after === undefined || after === "") return null;
  let raw: unknown;
  try {
    raw = JSON.parse(after);
  } catch (error) {
    log({ level: "warn", msg: "the mention cursor does not read; every repository starts from now", error: errorMessage(error) });
    return null;
  }
  const object = raw !== null && typeof raw === "object" && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
  if (object.v !== 1) {
    log({ level: "warn", msg: "the mention cursor is not one of version 1; every repository starts from now" });
    return null;
  }
  return {
    since: times(object.since),
    ...(object.next !== undefined ? { next: times(object.next) } : {}),
    bodies: numbers(object.bodies),
    taken: numbers(object.taken),
  };
}

const BODY_ID = /^([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)#issue-body:([1-9][0-9]*)$/;

/** The settled issue bodies once `cursor` is acknowledged: its own, and its answer's taken ones but those in `retry`. */
export function settledBodies(cursor: Cursor | null, retry: ReadonlySet<string>): Record<string, number[]> {
  if (!cursor) return {};
  const retried = new Set<string>();
  for (const id of retry) {
    const m = BODY_ID.exec(id);
    if (m?.[1] && m[2]) retried.add(`${m[1]}#${m[2]}`);
  }
  const out: Record<string, number[]> = {};
  for (const [repo, list] of Object.entries(cursor.bodies ?? {})) out[repo] = [...list];
  for (const [repo, list] of Object.entries(cursor.taken ?? {})) {
    for (const n of list) if (!retried.has(`${repo}#${n}`)) (out[repo] ??= []).push(n);
  }
  return numbers(out);
}

/** Where each repository is once acknowledged: polled ones move to `next`, but one with an item in `retry` holds. */
export function acknowledged(cursor: Cursor | null, retry: ReadonlySet<string>, log: (event: Record<string, unknown>) => void = () => {}): Record<string, string> {
  if (!cursor) return {};
  const since = { ...cursor.since };
  const held = new Set<string>();
  for (const id of retry) {
    const repo = ITEM_REPO.exec(id)?.[1];
    if (repo) held.add(repo);
  }
  for (const [repo, next] of Object.entries(cursor.next ?? {})) {
    if (held.has(repo)) {
      log({ level: "info", msg: "mention cursor held: an item comes again", repo });
      continue;
    }
    since[repo] = next;
  }
  return since;
}

/** Only the repositories named (the core's configured ones). */
export function keepOnly<T>(since: Record<string, T>, repos: readonly string[]): Record<string, T> {
  const named = new Set(repos);
  return Object.fromEntries(Object.entries(since).filter(([repo]) => named.has(repo)));
}
