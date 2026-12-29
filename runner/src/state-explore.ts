/**
 * A thread's question for the explorer, kept on its record as `explore`: the asked messages, queued until the
 * repository's explorer is free, then its run. The explorer is a lane beside the runs: it is never one of the runs in
 * flight and never holds a slot (`daemon/explore.ts`, `daemon/explore-run.ts`). Checked at each load: a malformed entry
 * goes.
 */

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));
const isUsd = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value) && value >= 0;

/** The most messages a question holds, their text in all (bytes), and one's text (characters, as a steer's). */
export const MAX_ASKED = 5;
export const MAX_ASKED_BYTES = 16 * 1024;
export const MAX_ASKED_TEXT = 4_000;
/** A question is started at most this many times: a harness restart or a lost session queues it again once. */
export const MAX_EXPLORE_ATTEMPTS = 2;

/**
 * One asked message: who, when, its text (masked, cut), its id (the 👀 goes on it; none: an admin's retry), where a
 * reply goes (none: on the thread), its place.
 */
export interface ExploreAsked {
  by: string;
  at: string;
  text: string;
  item?: string;
  reply_to?: string;
  ref?: string;
  location?: { path: string; line?: number };
}

/** The explorer's run: never an `ActiveRun`. `baseline`: the session's turns before the prompt. */
interface ExploreRun {
  run_id: string;
  /** The harness's id ("": the default while it is unnamed). */
  harness: string;
  session_id: string;
  instance?: string;
  started_at: string;
  timeout_at: string;
  baseline: number;
  /** What it spent so far (USD, priced): the task's budget and the day's spend got each increase. */
  cost_usd: number;
  model: string;
  /** What its tree holds: the ref and its commit. */
  target: { ref: string; commit: string };
  /** Its session's last activity (ISO): the stall's clock. */
  activity_at?: string;
}

export interface ExploreEntry {
  state: "queued" | "running";
  /** The thread's own repository: its tree's. */
  repo: string;
  asked: ExploreAsked[];
  /** When it was queued: the repository's queue is the oldest first. */
  at: string;
  attempts: number;
  run?: ExploreRun;
  /** Messages asked while it runs: the next question, queued when this one ends. */
  next?: ExploreAsked[];
  /** It was told that it waits (once). */
  told?: true;
  /** It was told that the day's cap holds it (once): it is answered when the day turns. */
  capped?: true;
}

function validAsked(value: unknown): ExploreAsked | null {
  if (!isObject(value) || !isText(value.by) || !isIsoTime(value.at) || typeof value.text !== "string") return null;

  const location = isObject(value.location) && isText(value.location.path) ? value.location : undefined;
  const line = typeof location?.line === "number" && Number.isSafeInteger(location.line) && location.line > 0 ? location.line : undefined;
  return {
    by: value.by, at: value.at, text: value.text.slice(0, MAX_ASKED_TEXT),
    ...(isText(value.item) ? { item: value.item } : {}), ...(isText(value.reply_to) ? { reply_to: value.reply_to } : {}),
    ...(isText(value.ref) ? { ref: value.ref } : {}),
    ...(location !== undefined ? { location: { path: location.path as string, ...(line !== undefined ? { line } : {}) } } : {}),
  };
}

/** The messages kept: the well-formed ones, each cut, the first `MAX_ASKED` within `MAX_ASKED_BYTES`. */
function capAsked(messages: readonly unknown[]): ExploreAsked[] {
  const kept: ExploreAsked[] = [];
  let bytes = 0;
  for (const value of messages) {
    const message = validAsked(value);
    if (message === null) continue;
    const size = Buffer.byteLength(message.text, "utf8");
    if (kept.length >= MAX_ASKED || bytes + size > MAX_ASKED_BYTES) break;
    kept.push(message);
    bytes += size;
  }
  return kept;
}

/**
 * `more` joined after `held` within the cap: the list kept, and the well-formed messages of `more` it left out (the
 * newest, once the cap is reached).
 */
export function joinAsked(held: readonly ExploreAsked[], more: readonly unknown[]): { kept: ExploreAsked[]; left: ExploreAsked[] } {
  const all = [...held, ...more].map(validAsked).filter((message): message is ExploreAsked => message !== null);
  const kept = capAsked(all);
  return { kept, left: all.slice(kept.length) };
}

function validRun(value: unknown): ExploreRun | undefined {
  if (!isObject(value) || !isText(value.run_id) || typeof value.harness !== "string" || !isText(value.session_id)) return undefined;
  if (!isIsoTime(value.started_at) || !isIsoTime(value.timeout_at) || typeof value.baseline !== "number" || !Number.isFinite(value.baseline)) return undefined;
  if (!isUsd(value.cost_usd) || typeof value.model !== "string") return undefined;
  const target = value.target;
  if (!isObject(target) || !isText(target.ref) || !isText(target.commit)) return undefined;
  return {
    run_id: value.run_id, harness: value.harness, session_id: value.session_id,
    ...(isText(value.instance) ? { instance: value.instance } : {}),
    started_at: value.started_at, timeout_at: value.timeout_at, baseline: value.baseline, cost_usd: value.cost_usd, model: value.model,
    target: { ref: target.ref, commit: target.commit },
    ...(isIsoTime(value.activity_at) ? { activity_at: value.activity_at } : {}),
  };
}

/** The record's `explore` at a load: a malformed one goes (a running one with no valid run, one with no message). */
export function validExplore(value: unknown): ExploreEntry | undefined {
  if (!isObject(value) || (value.state !== "queued" && value.state !== "running") || !isText(value.repo) || !isIsoTime(value.at)) return undefined;
  const asked = Array.isArray(value.asked) ? capAsked(value.asked) : [];
  if (asked.length === 0) return undefined;
  const attempts = typeof value.attempts === "number" && Number.isSafeInteger(value.attempts) && value.attempts >= 0 ? Math.min(value.attempts, MAX_EXPLORE_ATTEMPTS) : 0;
  const run = value.state === "running" ? validRun(value.run) : undefined;
  if (value.state === "running" && run === undefined) return undefined;
  const next = Array.isArray(value.next) ? capAsked(value.next) : [];
  return {
    state: value.state, repo: value.repo, asked, at: value.at, attempts,
    ...(run !== undefined ? { run } : {}),
    ...(next.length > 0 ? { next } : {}),
    ...(value.told === true ? { told: true as const } : {}),
    ...(value.capped === true ? { capped: true as const } : {}),
  };
}
