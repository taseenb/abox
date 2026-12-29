/**
 * A plain message on an engaged thread (`engaged.ts`): a listed person's goes to the record's inbox (masked, cut as a
 * steer is), the thread's polling clock restarted; a stranger's is dropped with no reply. The batch goes on after
 * `debounceMs` with no new message, or `debounceMaxMs` after its first, or when a message the inbox has no room for
 * comes; a verb on the thread goes at once, never delayed, and the batch is read after it. The text is a person's:
 * never a verb (no grammar reads it).
 *
 * A message is never cut from the inbox: while the thread's batch is read, the inbox grows (`MAX_INBOX_HELD`,
 * `MAX_INBOX_HELD_BYTES`); a message beyond that is not kept and gets one reply. An `/abox TEXT` on an engaged task
 * waits behind the batch said before it (`interpret.ts`).
 *
 * A batch on a task waiting on answers goes to the round's parser (`control-answers.ts`) only when it places exactly
 * (`2: …`, `1 yes`), one on a task waiting on a confirmation to `confirm.ts` only when it is a plain yes or no; every
 * other to the interpreter (`interpret.ts`), whose split hears the rest (`intents.ts`).
 */
import type { Signal } from "../contracts.js";
import { inboxBytes as bytes, MAX_INBOX, MAX_INBOX_BYTES, MAX_INBOX_HELD, MAX_INBOX_HELD_BYTES, MAX_INBOX_TEXT, accountOf, type InboxMessage } from "../state-inbox.js";
import { errorMessage, redact } from "../util.js";
import { admitTarget } from "./admit.js";
import { repoFor, secrets } from "./context.js";
import { placedByCode, waitingRound } from "./control-answers.js";
import { confirmAnswer, confirmReply, confirming } from "./confirm.js";
import { controlSource } from "./control.js";
import type { Deps } from "./deps.js";
import { engaged, engagedThreadOf } from "./engaged.js";
import { batchIncoming } from "./intents.js";
import { interpret, interpreting } from "./interpret.js";
import { isNotFound } from "./items.js";
import { logOtherAccount, markDone } from "./mentions.js";
import { acknowledge } from "./replies.js";
import { post } from "./post.js";
import { noteActive, recordOf, refOfKey, resolveThread, type ThreadRef } from "./threads.js";

type Item = Omit<Signal, "source"> & { source: string };

/** More than one batch: it does not fit. */
const overfull = (messages: readonly InboxMessage[]): boolean => messages.length > MAX_INBOX || bytes(messages) > MAX_INBOX_BYTES;

export const INBOX_FULL_REPLY = "abox got too many messages at once and could not read them all. Please repeat what matters in a new message.";

/** A `message` signal taken: kept in its engaged thread's inbox (a listed person's), else dropped; settled either way. */
export async function takeMessage(d: Deps, item: Item): Promise<void> {
  const at = item.repo !== undefined ? { source: item.source, thread: item.thread, repo: item.repo } : { source: item.source, thread: item.thread };
  const admission = admitTarget(d.config, item);
  if (admission === "other-account") logOtherAccount(d, item);
  const thread = admission !== "route" ? null : engagedThreadOf(d, at);
  const text = redact(item.text.trim().slice(0, MAX_INBOX_TEXT), secrets(d));
  if (thread === null || text === "") {
    markDone(d, { item });
    return;
  }
  const message: InboxMessage = {
    by: item.person.id, ...accountOf(item), at: item.at, text, item: item.id,
    ...(item.ref !== undefined && item.ref !== "" ? { ref: item.ref } : {}),
    ...(item.location !== undefined ? { location: item.location } : {}),
    reply_to: item.reply_to, got: new Date(d.now()).toISOString(),
    // said on one of the task's open changes (engagedThreadOf found it there), not on its thread
    ...(thread.thread !== item.thread ? { on_change: true as const } : {}),
  };
  const held = recordOf(d, thread)?.inbox ?? [];
  // no room: the batch goes on first, then this message starts the next; while the thread's batch is read, the inbox
  // grows instead (a batch given back is never cut)
  if (!interpreting(d, thread) && (held.length >= MAX_INBOX || bytes([...held, message]) > MAX_INBOX_BYTES)) await flushInbox(d, thread);
  const record = recordOf(d, thread);
  if (record === undefined) return markDone(d, { item });
  const now = record.inbox ?? [];
  if (now.length >= MAX_INBOX_HELD || bytes([...now, message]) > MAX_INBOX_HELD_BYTES) {
    await inboxFull(d, thread, item, record.repo);
    return markDone(d, { item });
  }
  delete record.inboxFull;
  record.inbox = [...now, message];
  noteActive(d, thread);
  markDone(d, { item });
}

/**
 * A message beyond the held inbox: not kept, and one reply on its thread until the inbox has room again (the record
 * keeps that it was told, across a restart).
 */
async function inboxFull(d: Deps, thread: ThreadRef, item: Item, repo: string | undefined): Promise<void> {
  d.log({ level: "warn", msg: "a plain message did not fit in the inbox; it was not kept", thread: thread.thread });
  const record = recordOf(d, thread);
  if (record === undefined || record.inboxFull === true) return;
  record.inboxFull = true;
  d.state.save();
  await post(d, { source: item.source, repo: item.repo ?? repo ?? "", thread: item.thread }, INBOX_FULL_REPLY, { kind: "reply", replyTo: item.reply_to });
}

/** Each tick: the batches due, a thread's after `debounceMs` of quiet or `debounceMaxMs` after its first message. */
export async function flushDue(d: Deps): Promise<void> {
  const now = d.now();
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    const inbox = record.inbox;
    if (inbox === undefined || inbox.length === 0) continue;
    const thread = refOfKey(key);
    // a batch with the interpreter waits for its result (`interpret.ts`)
    if (interpreting(d, thread)) continue;
    const first = Date.parse(inbox[0]!.got);
    const last = Date.parse(inbox[inbox.length - 1]!.got);
    // A command, or a round's reply for the interpreter, is never debounced; nor is more than a batch, held while the
    // one before it was read.
    const urgent = overfull(inbox) || inbox.some((entry) => entry.command === true || entry.round === true);
    if (!urgent && now - last < d.tuning.debounceMs && now - first < d.tuning.debounceMaxMs) continue;
    await flushInbox(d, thread, () => true, true);
  }
}

/**
 * The thread's batch (those `take` picks, all by default, the first `MAX_INBOX` and `MAX_INBOX_BYTES` of them) taken out
 * of the inbox and carried; given back whole on a retry. `send`: its steer goes now (the tick's); in a source's pass it
 * joins the pass's steers, sent at its end.
 */
async function flushInbox(d: Deps, thread: ThreadRef, take: (entry: InboxMessage) => boolean = () => true, send = false): Promise<void> {
  const record = recordOf(d, thread);
  const batch = firstBatch((record?.inbox ?? []).filter(take));
  if (record === undefined || batch.length === 0) return;
  const taken = new Set(batch);
  const rest = (record.inbox ?? []).filter((entry) => !taken.has(entry));
  if (rest.length > 0) record.inbox = rest;
  else delete record.inbox;
  d.state.save();
  let again = false;
  try {
    again = await carryBatch(d, thread, batch, send);
  } catch (error) {
    again = !isNotFound(error);
    if (!d.backoff.noteHostFailure("plain messages", error)) {
      d.log({ level: "warn", msg: "could not act on the plain messages; they wait for the next pass", thread: thread.thread, error: errorMessage(error) });
    }
  }
  const now = recordOf(d, thread);
  // given back whole: the messages that came meanwhile wait behind it
  if (again && now !== undefined) now.inbox = [...batch, ...(now.inbox ?? [])];
  d.state.save();
}

/** The leading messages one batch holds (at least one). */
function firstBatch(messages: readonly InboxMessage[]): InboxMessage[] {
  let n = 0;
  while (n < messages.length && n < MAX_INBOX && (n === 0 || bytes(messages.slice(0, n + 1)) <= MAX_INBOX_BYTES)) n++;
  return messages.slice(0, n);
}

/** True when the batch is given back (the source asked for a retry). */
async function carryBatch(d: Deps, at: ThreadRef, batch: readonly InboxMessage[], send: boolean): Promise<boolean> {
  const record = recordOf(d, at);
  const repo = record?.repo !== undefined ? repoFor(d, record.repo) : undefined;
  if (record === undefined || repo === undefined || !repo.enabled) return false;
  const incoming = batchIncoming(at, repo.slug, batch);
  const thread = await resolveThread(d, incoming);
  // a task that ended (a stop before its batch): the batch is dropped, no model asked
  if (!engaged(recordOf(d, at))) {
    d.log({ level: "info", msg: "plain messages on an ended task were dropped", thread: thread.thread, messages: batch.length });
    return false;
  }
  // a round's answer goes to the round's parser (the reply path) when it places exactly; a confirmation's plain yes or
  // no to `confirm.ts` (code, no model); every other batch to the interpreter, kept in the inbox until its result is
  // taken (`interpret.ts`), its split first (`intents.ts`). Each message is judged by itself (as `intents.ts`'s
  // `byCode`; `confirmAnswer` reads each part the blank lines between the messages split): a question after an exact
  // answer never joins it.
  const via = batch.some((entry) => entry.command === true) ? "command" : "plain";
  const confirm = confirming(d, thread);
  const round = waitingRound(d, thread, thread.state);
  const code = confirm
    ? record.confirm?.decided !== undefined || confirmAnswer(incoming.message) !== null
    : round !== undefined && !batch.some((entry) => entry.round === true) && batch.every((entry) => placedByCode(d, thread, round, entry.text));
  if (!code) return (await interpret(d, thread, batch, via, round !== undefined ? { round: true } : {})) !== "failed";
  const step = confirm ? { ...(await confirmReply(d, repo, incoming, thread)), verb: "confirm" } : await controlSource(d, repo, incoming, thread);
  if (send) await d.steer.flushSteers();
  if (step.result === "retry") return true;
  // the 👀 on each message the batch carried (the last one's is the step's own)
  for (const entry of batch.slice(0, -1)) await acknowledge(d, { ...incoming, item: { ...incoming.item, id: entry.item } });
  d.log({ level: "info", msg: "plain messages", repo: repo.slug, thread: thread.thread, messages: batch.length, verb: step.verb, answer: step.answer });
  return false;
}
