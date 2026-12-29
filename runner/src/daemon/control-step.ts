/**
 * A control verb's step on a source's thread: what the source shows (the 👀 for accepted and queued, a new comment for a
 * refusal) and the answer it gives the caller.
 */
import type { ResolvedThread } from "../route.js";
import type { FooterSpec } from "../run/footer.js";
import type { Deps } from "./deps.js";
import type { Incoming } from "./items.js";
import { settle, type MentionResult } from "./mentions.js";
import { aimOf, post } from "./post.js";

export type ControlAnswerKind = "accepted" | "queued" | "refused";

/** A verb carried out on a thread: the source's result (`retry`: the item is given again) and the answer. */
export interface Step {
  result: MentionResult;
  answer: ControlAnswerKind;
  why: string;
  position?: number;
  /** A queued start that still waits: it keeps its place, unsettled. */
  held?: true;
  /** A steer's: applied at the model's next step, or after the step. */
  applied?: "now" | "after-step";
}

/** The item is given again: nothing was answered yet. */
export const AGAIN: Step = { result: "retry", answer: "queued", why: "abox could not act on this now. It tries again at its next pass." };

/** The verb was carried out: the source's result, the answer `accepted` unless the result gives the item again. */
export function done(result: MentionResult, why: string, answer: ControlAnswerKind = "accepted", position?: number): Step {
  if (result === "retry") return AGAIN;
  return { result, answer, why, ...(position !== undefined ? { position } : {}) };
}

/** A refusal said on the thread as a new comment, then settled. */
export async function refuseOn(d: Deps, incoming: Incoming, thread: ResolvedThread, why: string): Promise<Step> {
  if ((await post(d, thread, why, { kind: "refused", ...aimOf(thread), stale: "refusal" })) === null) return AGAIN;
  return done(await settle(d, incoming), why, "refused");
}

/** A reply on the thread (help, `/abox status` in one line), then settled. `footer`: the reply's. */
export async function answerOn(d: Deps, incoming: Incoming, thread: ResolvedThread, body: string, why: string, footer: FooterSpec | null): Promise<Step> {
  if ((await post(d, thread, body, { kind: footer?.kind ?? null, ...(footer?.detail !== undefined ? { detail: footer.detail } : {}), ...aimOf(thread) })) === null) return AGAIN;
  return done(await settle(d, incoming), why);
}
