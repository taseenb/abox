/** Work items from the sources: the settled ones, the refusals, and the `mentions` state's writes (the queue for a run slot, the throttle). A listed person's command: `control-source.ts`. */
import { createHash } from "node:crypto";

import { pruneProcessed, recordRefusal, refusalDue, type RefusalThrottle } from "../route.js";
import { inlineCode } from "../safetext.js";
import type { PendingMention } from "../state.js";
import { renderRefusal } from "../run/comments.js";
import { errorMessage, nowIso } from "../util.js";
import { eventsOf, type Incoming, OPEN_CHUNK, wordsOf } from "./items.js";
import { threadKey } from "./threads.js";
import { admit } from "./admit.js";
import { acknowledge } from "./replies.js";
import { post } from "./post.js";
import type { Deps } from "./deps.js";
import type { Words } from "../words.js";
import { refusalSent, refusedBefore, toldNow, toldUnlinked } from "./refusals.js";

export const MAX_PENDING_MENTIONS = 20;

/**
 * Replies to strangers per poll: a flood of `/abox` from one hostile account must not flood back. The newest are
 * answered first (`refuseOwed`).
 */
export const MAX_REFUSALS_PER_POLL = 5;

export type MentionResult = "done" | "retry";

/** `SOURCE:ID`: two sources' ids can be equal. */
export function processedKey(item: { source: string; id: string }): string {
  return `${item.source}:${item.id}`;
}

/** Settled items: one given again (delivery is at least once) is dropped, so an id never starts two runs. */
export function seen(d: Deps, item: { source: string; id: string }): boolean {
  return d.state.data.mentions.processed[processedKey(item)] !== undefined;
}

/** The oldest of the sources' last acknowledgements; a source with none yet holds every entry. */
const oldestAck = (d: Deps): number => Math.min(...d.bound().sources.map((name) => Date.parse(d.state.data.sources?.[name]?.at ?? "") || 0));

export function pruneProcessedMentions(d: Deps): void {
  const { mentions } = d.state.data;
  mentions.processed = pruneProcessed(mentions.processed, d.now(), { sinceMs: oldestAck(d) });
  if (mentions.read !== undefined) mentions.read = Object.fromEntries(Object.entries(mentions.read).filter(([key]) => key in mentions.processed));
}

/** A text as abox keeps it beside a settled id: a hash, never the text itself. */
export const textHash = (text: string): string => createHash("sha256").update(text).digest("hex").slice(0, 16);

/** The text abox read of a settled item (its hash), or none (an item from the queue). */
export function readOf(d: Deps, item: { source: string; id: string }): string | undefined {
  return d.state.data.mentions.read?.[processedKey(item)];
}

/** The item's text, as given now, is the one abox knows of (it read it, or said that it did not read it). */
export function noteRead(d: Deps, item: { source: string; id: string; text: string }): void {
  d.state.data.mentions.read = { ...d.state.data.mentions.read, [processedKey(item)]: textHash(item.text) };
}

/**
 * Settled: never acted on again. The text read kept beside it (its hash), so an edit is told apart from a re-delivery
 * (`edited.ts`); a queued item's text is the queue's (`queue.ts`), not the source's: none kept from it.
 */
export function markDone(d: Deps, incoming: Pick<Incoming, "item"> & { fromQueue?: boolean }): void {
  d.state.data.mentions.processed = { ...d.state.data.mentions.processed, [processedKey(incoming.item)]: nowIso() };
  if (incoming.fromQueue !== true && readOf(d, incoming.item) === undefined) noteRead(d, incoming.item);
  d.state.save();
}

type Refused = Incoming["item"];

/** A listed login that is another account now: the admin reads here why it was refused. */
export function logOtherAccount(d: Deps, item: Pick<Refused, "source" | "thread" | "person">): void {
  d.log({ level: "warn", msg: "refused a login on the people list: its account is not the one that the list is fixed to", person: `${item.source}:${item.person.id}`, account: item.person.account ?? "not known", thread: item.thread });
}

/** A refusal a pass owes: its item, its place in the page, and its kind's reply (`refuseMention`, …). */
export interface Owed {
  item: Refused;
  n: number;
  refuse: (budget: { left: number }) => Promise<MentionResult>;
}

/**
 * Which of `threads` are closed now (`SOURCE:THREAD`), by one `open` per source (`OPEN_CHUNK` at a time). A source on
 * its back-off is not asked, and one whose answer fails is logged once (its back-off noted): its threads count as open.
 */
export async function closedNow(d: Deps, threads: ReadonlyArray<{ source: string; thread: string }>, scope: string): Promise<Set<string>> {
  const bySource = new Map<string, string[]>();
  for (const at of threads) {
    const asked = bySource.get(at.source) ?? [];
    if (!asked.includes(at.thread)) bySource.set(at.source, [...asked, at.thread]);
  }
  const closed = new Set<string>();
  for (const [source, asked] of bySource) {
    if (d.backoff.rateLimitActive(source)) continue;
    try {
      for (let at = 0; at < asked.length; at += OPEN_CHUNK) {
        for (const thread of (await eventsOf(d, source).open({ threads: asked.slice(at, at + OPEN_CHUNK) })).closed) closed.add(threadKey({ source, thread }));
      }
    } catch (error) {
      if (!d.backoff.noteHostFailure(scope, error)) d.log({ level: "info", msg: "could not check whether the threads are closed", scope, source, threads: asked.length, error: errorMessage(error) });
    }
  }
  return closed;
}

/**
 * A pass's refusals, after its first loop: one on a closed thread (the signal's `closed`) is settled with no reply and
 * no budget spent; the rest are answered newest first (`at` descending, the page's order on a tie) within
 * `MAX_REFUSALS_PER_POLL`, so a backlog's newest are the ones told. The four kinds share the budget. The poll's
 * `closed` may miss a thread updated a moment ago: the threads it leaves unset are asked first (`closedNow`).
 */
export async function refuseOwed(d: Deps, owed: Owed[]): Promise<void> {
  const budget = { left: MAX_REFUSALS_PER_POLL };
  const unset = owed.filter((one) => one.item.closed !== true);
  const closedSince = unset.length > 0 ? await closedNow(d, unset.map((one) => one.item), "refusal check") : new Set<string>();
  const isClosed = (one: Owed): boolean => one.item.closed === true || closedSince.has(threadKey(one.item));
  const open = owed.filter((one) => !isClosed(one));
  for (const one of owed) {
    if (!isClosed(one)) continue;
    markDone(d, { item: one.item });
    if (one.item.closed !== true) d.log({ level: "info", msg: "a refusal on a thread closed since the poll: nothing posted", source: one.item.source, thread: one.item.thread });
  }
  // an `at` that does not parse sorts as the oldest
  const time = (one: Owed): number => {
    const t = Date.parse(one.item.at);
    return Number.isFinite(t) ? t : -Infinity;
  };
  open.sort((a, b) => (time(b) > time(a) ? 1 : time(b) < time(a) ? -1 : a.n - b.n));
  for (const one of open) await one.refuse(budget);
}

/**
 * An item from a person not on the people list: answered once per person per thread (`refusals.ts` keeps who was told,
 * never in a thread's record; `MAX_REFUSALS_PER_POLL` a pass), settled, never acted on, never acknowledged in the
 * channel. The box keeps each refusal sent (`refusalSent`). A reply that fails is given again.
 */
export async function refuseMention(d: Deps, item: Refused, budget: { left: number }): Promise<MentionResult> {
  if (admit(d.config, item) === "other-account") logOtherAccount(d, item);
  const at = { source: item.source, thread: item.thread };
  const person = `${item.source}:${item.person.id}`.toLowerCase();
  if (!refusedBefore(d, at, person) && budget.left > 0) {
    budget.left -= 1;
    // the source writes the person's mention at the start, in its channel's syntax
    const posted = await post(d, { source: item.source, repo: item.repo ?? "", thread: item.thread }, renderRefusal(), { kind: "refused", replyTo: item.reply_to, mention: item.person.id });
    if (posted === null) return "retry";
    d.state.data.mentions.told = toldNow(d, at, person);
    d.state.data.mentions.refusals = refusalSent(d, item);
    d.log({ level: "info", msg: "refused a mention from a person not on the people list", repo: item.repo, thread: item.thread, author: item.person.name });
  }
  markDone(d, { item });
  return "done";
}

function unconfiguredText(repo: string): string {
  return `${inlineCode(repo)} is not one of this box's repositories; an admin adds it with ${inlineCode(`sudo abox repos add ${repo}`)}`;
}

/** A listed person's item for a repository not the box's: said on its thread (throttled), settled. */
export function refuseUnconfigured(d: Deps, incoming: Incoming, budget: { left: number }): Promise<MentionResult> {
  return refuse(d, incoming.item, budget, unconfiguredText(incoming.comment.repo), "refused a mention for a repository the box does not have");
}

/** A listed person's item for a repository the box has but an admin disabled: as an unconfigured one's. */
export function refuseDisabled(d: Deps, incoming: Incoming, budget: { left: number }): Promise<MentionResult> {
  const repo = incoming.comment.repo;
  return refuse(d, incoming.item, budget, disabledText(repo), "refused a mention for a disabled repository");
}

/** The words for a repository the box has but an admin disabled, and how it is enabled. */
export function disabledText(repo: string): string {
  return `${inlineCode(repo)} is disabled on this box; an admin enables it with ${inlineCode(`sudo abox repos set ${repo} --enabled true`)}`;
}

/** A listed person's item for a project not the box's (named, or its channel's binding's): as a repository's. */
export function refuseUnknownProject(d: Deps, item: Refused, project: string, budget: { left: number }): Promise<MentionResult> {
  const text = `${inlineCode(project)} is not one of this box's projects; an admin adds it with ${inlineCode(`sudo abox project add ${project} OWNER/REPO...`)}`;
  return refuse(d, item, budget, text, "refused a mention for a project the box does not have");
}

/** The words that tell a thread with no target how it gets one. */
function unlinkedText(w: Pick<Words, "thread">): string {
  return `This ${w.thread} is not linked to a repository. An admin can link it in abox's config.`;
}

/**
 * A listed person's item with no target (no repository, no project, a channel no binding links): answered once per
 * thread (`refusals.ts` keeps that it was told; `budget` a pass), settled, never acted on. A reply that fails is given
 * again.
 */
export async function refuseUnlinked(d: Deps, item: Refused, budget: { left: number }): Promise<MentionResult> {
  const at = { source: item.source, thread: item.thread };
  if (!toldUnlinked(d, at) && budget.left > 0) {
    budget.left -= 1;
    const body = unlinkedText(wordsOf(d, item.source));
    const posted = await post(d, { source: item.source, repo: "", thread: item.thread }, body, { kind: "refused", replyTo: item.reply_to });
    if (posted === null) return "retry";
    d.state.data.mentions.told = toldNow(d, at);
    d.log({ level: "info", msg: "told a thread it is not linked to a repository", source: item.source, thread: item.thread, author: item.person.name });
  }
  markDone(d, { item });
  return "done";
}

/**
 * A refused item: answered once per thread per hour and `budget` a pass, then settled; never acted on, never
 * acknowledged in the channel. A reply that fails is given again.
 */
async function refuse(d: Deps, item: Refused, budget: { left: number }, body: string, said: string): Promise<MentionResult> {
  const mentions = d.state.data.mentions;
  const key = `${item.source}:${item.thread}`;
  if (refusalDue(mentions.throttle, key, d.now()) && budget.left > 0) {
    budget.left -= 1;
    const posted = await post(d, { source: item.source, repo: item.repo ?? "", thread: item.thread }, body, { kind: "refused", replyTo: item.reply_to });
    if (posted === null) return "retry";
    mentions.throttle = recordRefusal(mentions.throttle, key, d.now());
    d.log({
      level: "info",
      msg: said,
      ...(item.repo !== undefined ? { repo: item.repo } : { project: item.project }),
      thread: item.thread,
      author: item.person.name,
    });
  }
  markDone(d, { item });
  return "done";
}

export async function settle(d: Deps, incoming: Incoming): Promise<MentionResult> {
  markDone(d, incoming);
  if (!incoming.fromQueue) await acknowledge(d, incoming);
  return "done";
}

/** (The `mentions` field's writes, its owner's.) A start queued for a slot. */
export function enqueue(d: Deps, entry: PendingMention): void {
  d.state.data.mentions.pending.push(entry);
}

/** Queued starts taken out of the queue. */
export function dequeue(d: Deps, drop: (entry: PendingMention) => boolean): void {
  d.state.data.mentions.pending = d.state.data.mentions.pending.filter((entry) => !drop(entry));
}

/** The refusals' throttle moved on (`reach.ts`'s mark). */
export function markThrottle(d: Deps, mark: (throttle: Readonly<RefusalThrottle>) => RefusalThrottle): void {
  d.state.data.mentions.throttle = mark(d.state.data.mentions.throttle);
}
