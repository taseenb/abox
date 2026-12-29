/**
 * The one posting function: every comment abox posts goes through `post`. It redacts, appends the footer, checks right
 * before the call that the thread's newer state does not make the reply wrong (`stale.ts`), and posts through the
 * source's trigger@1 `reply`.
 */
import type { FooterKind } from "../run/footer.js";
import { errorMessage, redact } from "../util.js";
import { secrets } from "./context.js";
import type { Deps } from "./deps.js";
import { footerOf, type FooterRun } from "./footer.js";
import { eventsOf } from "./items.js";
import { staleWhy, type StaleRule } from "./stale.js";

/** Where a comment goes: its thread (the footer reads its record), and the repository the log names. */
interface PostAt {
  source: string;
  thread: string;
  repo?: string;
}

/** A reply's place: its thread, and where on it the reply goes (`replyTo`) and whom it names (`mention`). */
export type Place = PostAt & { replyTo?: string; mention?: string };

/**
 * What a comment is: its footer's kind and detail (`null`: no footer, a PR's summary), and how it is posted. `run`: the
 * run it belongs to (its id to the source, and the footer's spend); `once`: its marker (appended last, posted once);
 * `on`: another thread than `at`'s (the PR); `stale`: the rule that may leave it unposted. `failed`: the log's words
 * when it fails; `raise`: the caller handles a failure itself (the error is thrown, nothing logged).
 */
export interface PostSpec {
  kind: FooterKind | null;
  detail?: string;
  run?: FooterRun;
  /** The run's id to the source when the footer names no run (a phase's wait, a round's questions, a PR's summary). */
  runId?: string;
  once?: string;
  replyTo?: string;
  mention?: string;
  on?: string;
  stale?: StaleRule;
  failed?: string;
  raise?: true;
}

/** `post`'s answer for a reply dropped as stale: nothing was posted, the caller settles its item. */
export const STALE = Symbol("stale");

/**
 * Posts `body` on `at`'s thread (or `spec.on`). Returns the posted comment's id (`""` when the source gave none),
 * `STALE` when the reply was stale (not posted: the caller settles its item as posted, and stamps nothing), or `null`
 * when it failed (backed off, or logged).
 */
export async function post(d: Deps, at: PostAt, body: string, spec: PostSpec): Promise<string | typeof STALE | null> {
  const footer = spec.kind === null ? "" : `\n\n${footerOf(d, at, { kind: spec.kind, ...(spec.detail !== undefined ? { detail: spec.detail } : {}) }, spec.run)}`;
  const text = redact(`${body}${footer}`, secrets(d)) + (spec.once !== undefined ? `\n\n${spec.once}` : "");
  // right before the call, from memory only
  const why = spec.stale === undefined ? null : staleWhy(d, at, spec.stale);
  if (why !== null) {
    d.log({ level: "info", msg: "a reply was not posted: the thread moved on", kind: spec.kind ?? "summary", rule: why, ...(at.repo ? { repo: at.repo } : {}), thread: at.thread });
    return STALE;
  }
  try {
    const posted = await eventsOf(d, at.source).reply({
      thread: spec.on ?? at.thread,
      text,
      ...(spec.replyTo !== undefined ? { reply_to: spec.replyTo } : {}),
      ...(spec.mention !== undefined ? { mention: spec.mention } : {}),
      ...(spec.runId !== undefined || spec.run !== undefined ? { run_id: spec.runId ?? spec.run!.run_id } : {}),
      ...(spec.once !== undefined ? { once: spec.once } : {}),
    });
    return posted?.id ?? "";
  } catch (error) {
    if (spec.raise === true) throw error;
    if (!d.backoff.noteHostFailure("mention reply", error)) {
      d.log({ level: "warn", msg: spec.failed ?? "could not reply to a mention", ...(at.repo !== undefined ? { repo: at.repo } : {}), thread: at.thread, error: errorMessage(error) });
    }
    return null;
  }
}

/** A place's reply target and mention (`replyTo`, `mention`), as `post`'s spec takes them. */
export function aimOf(place: { replyTo?: string; mention?: string }): Pick<PostSpec, "replyTo" | "mention"> {
  return { ...(place.replyTo !== undefined ? { replyTo: place.replyTo } : {}), ...(place.mention !== undefined ? { mention: place.mention } : {}) };
}
