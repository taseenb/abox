/**
 * What an interpreted batch does (`interpret.ts`). The batch is split by its messages' intents (`intents-split.ts`: the
 * suggested verbs, the questions, the chatter); the rest act together with the strongest of their intents. Each intent
 * routes content only: a steer (to the run, else kept for the next session; on `review` a correction), the round's
 * answers, a change to a logged decision held for a person's yes (`confirm.ts`); on `done` a new task through triage,
 * on `blocked` a retry with the people's words. A suggestion's verb is never carried out (but a retry's on `blocked`).
 * A failure steers a working run, else keeps the batch for the next session (not on `done`) and says so, every time.
 * The agent always gets the people's own words, never the interpreter's. An acted message gets the 👀.
 *
 * A thread that closed before the batch was read (`closedOn`, asked once, before any branch) gets nothing posted and
 * its task stays as it was: the messages that would act are kept for the next session. On an open thread whose change
 * closed the batch is split as anywhere; the messages that would act never retry, correct or steer the task: they are
 * kept for the next session, and one reply an hour names the retry.
 *
 * A task waiting on a round's answers or on a confirmation hears the batch through the split too: a question to the
 * explorer, chatter recorded, a steer kept; only the answers reach the round (`control-answers.ts`), only a yes or a no
 * the confirmation (`confirm.ts`), and each says what is left every time. A message that is an exact form by itself
 * (`2: …`, a plain yes) is read by code, never by the model's word. A message kept there says what still waits (every
 * time, one reply a batch), and one kept on a paused or budget-waiting task how to go on (once an hour, `keptHint`).
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import type { ActiveRun, ThreadRecord } from "../state.js";
import { changesOf } from "../state-changes.js";
import type { InboxMessage } from "../state-inbox.js";
import { repoFor } from "./context.js";
import { codeAnswers, placedByCode, waitingRound } from "./control-answers.js";
import type { Step } from "./control-step.js";
import { controlSource } from "./control.js";
import type { Deps } from "./deps.js";
import { engaged } from "./engaged.js";
import { confirmAgain, confirmAnswer, confirming, confirmReply, holdForConfirm } from "./confirm.js";
import { approving } from "./plan-revise.js";
import { waitingPush } from "./pushwait.js";
import type { Batch, Interpreted } from "./interpret.js";
import { actingOf, KEPT, keptHint, mainIntent, routeSplit, throttled, waitsOnNothing } from "./intents-split.js";
import { type Incoming, wordsOf } from "./items.js";
import { closedNow } from "./mentions.js";
import { acknowledge } from "./replies.js";
import { aimOf, post, type Place } from "./post.js";
import { queueSteer } from "./steerqueue.js";
import { recordOf, resolveThread, threadKey, type ThreadRef } from "./threads.js";
import { stillOpenText } from "../run/round.js";

/** The batch as one message (its texts joined, oldest first), said by its last message's person, on the task's thread. */
export function batchIncoming(thread: ThreadRef, repo: string, batch: readonly InboxMessage[]): Incoming {
  const last = batch[batch.length - 1]!;
  const text = batch.map((entry) => entry.text).join("\n\n");
  const person = { id: last.by, name: last.by, ...(last.account !== undefined ? { account: last.account } : {}) };
  const ref = last.ref !== undefined ? { ref: last.ref } : {};
  const location = last.location !== undefined ? { location: last.location } : {};
  return {
    item: { id: last.item, source: thread.source, thread: thread.thread, thread_short: "", kind: "message", text, person, reply_to: last.reply_to, at: last.at, repo, ...ref, ...location },
    comment: { ...ref, ...location, person, repo, at: last.at },
    message: text,
    reserved: null,
  };
}

/**
 * The thread as the batch's last message was said: on the task's own change, the change's (replies there, and
 * `triggerFor`'s `on_change`: a correction's whole reply there), as a mention there resolves.
 */
function saidOn(thread: ResolvedThread, batch: readonly InboxMessage[]): ResolvedThread {
  const last = batch[batch.length - 1]!;
  return last.on_change === true && thread.subject === "thread" ? { ...thread, subject: "own-change", replyTo: last.reply_to } : thread;
}

/** With no run in flight, the states where a steer starts one: a correction on `review`, a triage where nothing is waited on. */
const startsFrom = (d: Deps, thread: ResolvedThread): boolean => thread.state === "review" || waitsOnNothing(d, thread);

/**
 * A steer with each person's own words: to the run in flight, a message at a time (one steer: the pass's batch); on
 * `review` a correction, on a task waiting on nothing a triage (the control path: its admission, its queue); else each
 * kept for the next session.
 */
async function steer(d: Deps, repo: RepoConfig, at: ThreadRef, batch: readonly InboxMessage[], thread: ResolvedThread, run: ActiveRun | null): Promise<Step> {
  if (run === null && startsFrom(d, thread)) return await controlSource(d, repo, batchIncoming(at, repo.slug, batch), saidOn(thread, batch));
  let step: Step = { result: "done", answer: "queued", why: "" };
  for (const message of batch) {
    const one = batchIncoming(at, repo.slug, [message]);
    step = run !== null ? await d.steer.batchSteer(run, one, thread) : await queueSteer(d, one, thread);
    if (step.result === "retry") return step;
  }
  // kept on a paused or budget-waiting task: how to go on (once an hour)
  if (run === null && batch.length > 0) await keptHint(d, thread, { source: thread.source, repo: repo.slug, thread: thread.thread, replyTo: batch[batch.length - 1]!.reply_to });
  return step;
}

/**
 * The task is blocked because a person closed its change unmerged (`finish.ts`: nothing posted), not by a run's own
 * block since: the close's time is the block's. A plain reply there is kept for the next session; `PREFIX retry` or
 * `PREFIX TEXT` retries it.
 */
function closedChange(record: ThreadRecord | undefined): boolean {
  const completed = record?.completed;
  return completed?.state === "closed" && Date.parse(record?.since ?? "") <= Date.parse(completed.at);
}

/** What closed: the task's thread (it wins), or one of its changes on the open thread. */
type Closed = "thread" | "change";

/**
 * The task's thread, or one of its open changes, is closed: the record's word (its thread's close, a change a person
 * closed), else one `open` of the thread's source (a change is named by its id). A failed answer: open (null).
 */
async function closedOn(d: Deps, at: ThreadRef): Promise<Closed | null> {
  const record = recordOf(d, at);
  if (record === undefined) return null;
  if (record.closed !== undefined) return "thread";
  if (closedChange(record)) return "change";
  const changes = changesOf(record).flatMap((member) => (member.change !== undefined && member.ended === undefined ? [{ source: at.source, thread: member.change }] : []));
  const closed = await closedNow(d, [at, ...changes], "plain message check");
  return closed.has(threadKey(at)) ? "thread" : closed.size > 0 ? "change" : null;
}

const KEPT_ON_CLOSED_CHANGE = "a reply on a closed change: kept, no retry";

/** Logged when the reply could not be posted (the messages stay kept; no second try). */
const NOT_READ_FAILED = "could not post the reply that abox did not read a batch";

/** Why a batch was not read: the day's spending cap, or a failure. */
const unread = (capped: boolean | undefined): string =>
  capped === true ? "abox reached today's spending cap, so it did not read this." : "abox could not read this message.";

/** The messages kept for the next session as steers, one each (not on `done`: there is none). */
async function keep(d: Deps, repo: RepoConfig, at: ThreadRef, batch: readonly InboxMessage[], thread: ResolvedThread): Promise<void> {
  if (thread.state !== "done") for (const message of batch) await queueSteer(d, batchIncoming(at, repo.slug, [message]), thread);
}

/**
 * The batch on a thread that closed before it was read (or a failure's or a round's on a closed change): nothing
 * posted, the task as it was; the messages that would act (a failure's or a round's: all) kept for the next session as
 * steers, settled.
 */
async function closedBatch(d: Deps, repo: RepoConfig, call: Batch, read: Interpreted | null, thread: ResolvedThread, closed: Closed): Promise<null> {
  const { at } = call;
  await keep(d, repo, at, read === null || call.round === true ? call.batch : actingOf(thread, call.batch, read).batch, thread);
  const msg = closed === "change" ? KEPT_ON_CLOSED_CHANGE : "a plain message on a closed thread: nothing posted";
  d.log({ level: "info", msg, repo: repo.slug, thread: thread.thread, messages: call.batch.length });
  return null;
}

/**
 * The messages that would act, on an open thread whose change closed: no retry, correction or steer; kept for the next
 * session, and one reply an hour (`closedHint`) names the retry.
 */
async function keptOnClosedChange(d: Deps, repo: RepoConfig, at: ThreadRef, batch: readonly InboxMessage[], thread: ResolvedThread, place: Place): Promise<null> {
  await keep(d, repo, at, batch, thread);
  const text = `The ${wordsOf(d, thread.source).change} was closed, so abox did not start this again. \`${d.config.mentions.prefix} retry\` starts it again.`;
  await throttled(d, thread, "closedHint", place, text, "closed");
  d.log({ level: "info", msg: KEPT_ON_CLOSED_CHANGE, repo: repo.slug, thread: thread.thread, messages: batch.length });
  return null;
}

/** What the batch does (`read` null: a failure). A step on the joined acting messages: the 👀 on the others too. */
async function carry(d: Deps, repo: RepoConfig, call: Batch, read: Interpreted | null, thread: ResolvedThread): Promise<{ step: Step; joined: boolean; batch: InboxMessage[] } | null> {
  const { at } = call;
  // a thread closed before the batch was read: asked once, before anything is posted or changed; a closed change on the
  // open thread: a failure or a round kept whole with the one reply an hour, the rest split as anywhere
  const closed = await closedOn(d, at);
  if (closed === "thread") return await closedBatch(d, repo, call, read, thread, closed);
  const run = d.store.forThread(thread.source, thread.thread);
  const prefix = d.config.mentions.prefix;
  const place: Place = { source: thread.source, repo: repo.slug, thread: thread.thread, replyTo: call.batch[call.batch.length - 1]!.reply_to };
  if (closed === "change" && (read === null || call.round === true)) return await keptOnClosedChange(d, repo, at, call.batch, thread, place);
  const waiting = waitsOn(d, thread);
  // not read on a round or a confirmation: why, and what is still open, or how to confirm (never silence)
  if (read === null && waiting !== null) return await unreadOnWait(d, repo, call, waiting, thread, place);
  if (read === null) {
    // a working run gets the batch as a steer
    if (run !== null) return { step: await steer(d, repo, at, call.batch, thread, run), joined: false, batch: call.batch };
    // elsewhere kept for the next session (on `done` there is none), and said every time: never silence
    if (thread.state !== "done") for (const message of call.batch) await queueSteer(d, batchIncoming(at, repo.slug, [message]), thread);
    const kept = thread.state !== "done" ? " It is kept for the agent's next session." : "";
    // the day's spending cap failed it at once: said as the cap; a failed post logged as this reply's
    const text = call.capped === true ? `${unread(true)}${kept}` : `${unread(false)}${kept} Start it with \`${prefix}\` to make it a command.`;
    await post(d, place, text, { kind: "reply", ...aimOf(place), failed: NOT_READ_FAILED });
    return null;
  }
  // on a round or a confirmation a message that is an exact form by itself is code's: never chatter or a question
  const own = waiting === null ? [] : call.batch.filter((message) => byCode(d, thread, waiting, message.text));
  const heard = own.length === 0 ? read : { ...read, messages: read.messages.filter((entry) => !own.includes(call.batch[entry.i]!)) };
  const split = await routeSplit(d, thread, call.batch, heard, place, repo.slug);
  const batch = call.batch.filter((message) => own.includes(message) || split.batch.includes(message));
  const intent = split.intent ?? (own.length > 0 ? "answer" : undefined);
  if (intent === undefined || batch.length === 0) {
    // chatter on a confirmation (a "yes please" the code did not take): how to confirm, every time
    if (waiting === "confirm" && heard.messages.some((entry) => entry.intent === "chatter")) await stillWaits(d, thread, waiting, "");
    return null;
  }
  if (closed === "change") return await keptOnClosedChange(d, repo, at, batch, thread, place);
  const incoming = batchIncoming(at, repo.slug, batch);
  const said = saidOn(thread, batch);
  // on `done` a steer, a correction, an answer or a revise starts a new task through triage, the people's own words its
  // trigger (as `PREFIX TEXT` there)
  if (thread.state === "done") return { step: await controlSource(d, repo, incoming, said), joined: true, batch };
  // a change to a logged decision holds the task until a person confirms it (on `blocked` too)
  if (intent === "revise" && read.revise !== undefined) {
    const held = await holdForConfirm(d, repo, incoming, said, read.revise);
    if (held !== null) return { step: held, joined: true, batch };
  }
  // a round's answers or a confirmation's yes or no; a steer beside them kept
  if (waiting !== null) {
    const intents = batch.map((message) => own.includes(message) ? "answer" : (read.messages.find((entry) => call.batch[entry.i] === message)?.intent ?? "steer"));
    return await waitingReply(d, repo, batch, intents, waiting, thread, own.length === batch.length ? undefined : read.answers);
  }
  // on `blocked` a steer, an answer, a correction, a revise that holds nothing or a suggested retry retries the task,
  // the people's own words its guidance (as `PREFIX TEXT` there: the table's `message: retry`); not on a change a
  // person closed (`keptOnClosedChange`)
  if (thread.state === "blocked") return { step: await controlSource(d, repo, incoming, said), joined: true, batch };
  // a plan waiting for approval: a steer, a correction or an answer revises it (the control path); a change waiting for
  // its push: they change it
  if (approving(d, thread, thread.state) || waitingPush(recordOf(d, thread), thread.state) !== undefined) return { step: await controlSource(d, repo, incoming, said), joined: true, batch };
  // `steer`, `correct` (on review a correction), an `answer` with no round open, a `revise` that holds nothing: a steer
  return { step: await steer(d, repo, at, batch, thread, run), joined: run === null && startsFrom(d, thread), batch };
}

/** What the task waits on a person for: a round's answers (open questions) or a confirmation's yes or no. */
type Waits = "round" | "confirm";

function waitsOn(d: Deps, thread: ResolvedThread): Waits | null {
  if (thread.state !== "waiting") return null;
  if (confirming(d, thread)) return "confirm";
  return (waitingRound(d, thread, thread.state)?.open.length ?? 0) > 0 ? "round" : null;
}

/** A message code reads alone: an exact answer form on a round, a plain yes or no on a confirmation. */
function byCode(d: Deps, thread: ResolvedThread, waiting: Waits, text: string): boolean {
  if (waiting === "confirm") return confirmAnswer(text) !== null;
  const round = waitingRound(d, thread, thread.state);
  return round !== undefined && round.open.length > 0 && placedByCode(d, thread, round, text);
}

/**
 * The acting messages on a round or a confirmation, after the split: a steer (or a correction, or a revise that held
 * nothing) kept for the next session; the answers to the round (code's own forms placed by code, the rest by the
 * interpreter's `answers`), or the rest to the confirmation (a yes, a no, else "Reply yes…"). A message that places
 * nothing gets the round's "could not match" reply. The 👀 on each message carried.
 */
async function waitingReply(
  d: Deps, repo: RepoConfig, batch: readonly InboxMessage[], intents: readonly string[], waiting: Waits, thread: ResolvedThread, mapped?: Interpreted["answers"],
): Promise<{ step: Step; joined: boolean; batch: InboxMessage[] }> {
  const at = { source: thread.source, thread: thread.thread };
  const run = d.store.forThread(thread.source, thread.thread);
  const steering = waiting === "round" ? batch.filter((_, i) => intents[i] !== "answer") : batch.filter((_, i) => intents[i] === "steer" || intents[i] === "correct");
  const answering = batch.filter((message) => !steering.includes(message));
  if (answering.length === 0) {
    // kept while abox's own question still waits on the person: what is still open, every time
    const step = await steer(d, repo, at, steering, thread, run);
    if (run === null && step.result !== "retry") await stillWaits(d, thread, waiting, `${KEPT} `);
    return { step, joined: false, batch: [...steering] };
  }
  const incoming = batchIncoming(at, repo.slug, answering);
  const said = saidOn(thread, answering);
  const step = waiting === "confirm"
    ? await confirmReply(d, repo, incoming, said, true)
    : await controlSource(d, repo, { ...incoming, answers: roundAnswers(d, thread, answering, mapped) }, said);
  if (step.result === "retry" || steering.length === 0) return { step, joined: true, batch: step.result === "retry" ? [...batch] : answering };
  for (const entry of answering.slice(0, -1)) await acknowledge(d, { ...incoming, item: { ...incoming.item, id: entry.item } });
  return { step: await steer(d, repo, at, steering, thread, run), joined: false, batch: [...steering] };
}

/**
 * What still waits on the person, `lead` before it: the round's open questions, or how to confirm. False: nothing waits
 * any more (nothing posted).
 */
async function stillWaits(d: Deps, thread: ResolvedThread, waiting: Waits, lead: string): Promise<boolean> {
  const record = recordOf(d, thread);
  if (waiting === "confirm") {
    if (record?.confirm === undefined) return false;
    await post(d, thread, `${lead}${confirmAgain(record.confirm)}`, { kind: "confirm", ...aimOf(thread), stale: "confirm" });
    return true;
  }
  const open = record?.round?.open ?? [];
  if (open.length === 0) return false;
  await post(d, thread, stillOpenText(lead, d.config.mentions.prefix, open), { kind: "questions", ...aimOf(thread), stale: "round" });
  return true;
}

/**
 * A batch not read on a round or a confirmation: a message that is an exact form by itself is still code's
 * (`waitingReply`); the rest gets why (the day's cap names the cap; else "could not read"), then what is still open or
 * how to confirm, never "could not match" (nothing was read). Not kept: the round or the yes still waits.
 */
async function unreadOnWait(
  d: Deps, repo: RepoConfig, call: Batch, waiting: Waits, thread: ResolvedThread, place: Place,
): Promise<{ step: Step; joined: boolean; batch: InboxMessage[] } | null> {
  const own = call.batch.filter((message) => byCode(d, thread, waiting, message.text));
  const placed = own.length > 0 ? await waitingReply(d, repo, own, own.map(() => "answer"), waiting, thread) : null;
  if (placed?.step.result === "retry") return { ...placed, batch: [...call.batch] };
  if (own.length === call.batch.length) return placed;
  const why = unread(call.capped);
  if (!(await stillWaits(d, thread, waiting, `${why} `))) await post(d, place, why, { kind: "reply", ...aimOf(place), failed: NOT_READ_FAILED });
  return placed;
}

/** The round's answers: each exact message's by code, then the interpreter's for the questions those leave. */
function roundAnswers(d: Deps, thread: ResolvedThread, answering: readonly InboxMessage[], mapped: Interpreted["answers"]): Array<{ n: number; text: string }> {
  const round = waitingRound(d, thread, thread.state);
  const mine = round === undefined ? [] : answering.flatMap((message) => codeAnswers(d, thread, round, message.text).map(({ n, text }) => ({ n, text })));
  return [...mine, ...(mapped ?? []).filter((one) => !mine.some((own) => own.n === one.n))];
}

/** The interpreted batch carried out on its task, when it is still engaged. */
export async function routeInterpreted(d: Deps, call: Batch, read: Interpreted | null): Promise<void> {
  const { at, batch } = call;
  const record = recordOf(d, at);
  const repo = record?.repo !== undefined ? repoFor(d, record.repo) : undefined;
  if (!engaged(record) || repo === undefined || !repo.enabled || batch.length === 0) return;
  const incoming = batchIncoming(at, repo.slug, batch);
  const thread = await resolveThread(d, incoming);
  const done = await carry(d, repo, call, read, thread);
  await d.steer.flushSteers();
  if (done === null) return;
  if (done.step.result === "retry") {
    // the source asked for a retry: the batch goes back to the inbox, read again
    const now = recordOf(d, at);
    if (now !== undefined) now.inbox = [...done.batch, ...(now.inbox ?? [])];
    d.state.save();
    return;
  }
  // the 👀 on each message a joined batch carried (the last one's is the step's own)
  if (done.joined) for (const entry of done.batch.slice(0, -1)) await acknowledge(d, { ...incoming, item: { ...incoming.item, id: entry.item } });
  d.log({ level: "info", msg: "plain messages", repo: repo.slug, thread: thread.thread, messages: done.batch.length, intent: read !== null ? mainIntent(read) : "unread", via: call.via, answer: done.step.answer });
}
