/**
 * The task's queued steers: a person's message for a task that cannot take it now (queued, triaging, delivering, a
 * turn's end in flight, a send that failed) is kept in the thread's record, settled and acknowledged at once. The next
 * session's first prompt (a build's, a correction's, a re-triage's) carries them and the queue empties; a delivery that
 * ends in review with steers queued starts a correction with them; a task that ends drops them, and the stop's reply or
 * the block says how many were not used. The harnesses' `health.steer` says whether a steer sent to a busy session is
 * applied now or after the step.
 */
import type { HarnessHealth } from "../contracts.js";
import { renderSteerPrompt, type Feedback } from "../feedback.js";
import type { ResolvedThread } from "../route.js";
import type { ActiveRun, PendingMention } from "../state.js";
import { MAX_QUEUED_STEERS, type QueuedSteer } from "../state-threads.js";
import { nowIso, truncate } from "../util.js";
import type { Step } from "./control-step.js";
import type { Deps } from "./deps.js";
import { harnessOfRun } from "./harnesses.js";
import { type Incoming, MAX_TRIGGER_MESSAGE, refNumber, wordsOf } from "./items.js";
import { enqueue, settle } from "./mentions.js";
import { markQueued } from "./queue.js";
import { steerLine, type SteerFate } from "./steerrecord.js";
import { ensure, isQueued, recordOf, type ThreadRef } from "./threads.js";

export { MAX_QUEUED_STEERS, type QueuedSteer };
export { endSteers, unusedNote } from "./steerrecord.js";

/** When a steer is applied: at the model's next step, or after the step (the turn's end, the next session). */
export type Applied = "now" | "after-step";

/** A source's message as a queued steer (its text capped as a trigger's message). */
export function steerOf(incoming: Incoming): QueuedSteer {
  return {
    by: incoming.comment.person.name,
    text: truncate(incoming.message.trim(), MAX_TRIGGER_MESSAGE),
    at: incoming.comment.at,
    ...(incoming.comment.ref !== undefined ? { ref: incoming.comment.ref } : {}),
    ...(incoming.comment.location !== undefined ? { location: incoming.comment.location } : {}),
  };
}

/** The steers as the agent reads them: feedback on its work. */
export function steerFeedback(steers: readonly QueuedSteer[]): Feedback[] {
  return steers.map((steer) => ({
    id: refNumber(steer.ref),
    // an admin's steer from the box reads as the admin's
    source: steer.via !== undefined ? "admin" : steer.location ? "inline" : "thread",
    author: steer.by,
    body: steer.text,
    createdAt: steer.at,
    ...(steer.location ? { path: steer.location.path } : {}),
    ...(steer.location?.line ? { line: steer.location.line } : {}),
  }));
}

/** The harnesses' `health.steer`, kept from each read of their health (a turn's start, the instance check). */
export function noteSteerOf(d: Deps, id: string, health: Pick<HarnessHealth, "steer">): void {
  if (health.steer === "now" || health.steer === "turn") d.instances.steer?.set(id, health.steer);
}

/** When a steer sent to the run's session is applied: "now" on a harness that said so, else after the step. */
export function appliedOn(d: Deps, run: Pick<ActiveRun, "harness">): Applied {
  return d.instances.steer?.get(harnessOfRun(d, run)) === "now" ? "now" : "after-step";
}

/** The ledger's `steer` line (`steerrecord.ts`), its run and repository the thread's when not given. */
export function noteSteers(d: Deps, at: ThreadRef & { repo?: string; run_id?: string }, steers: SteerFate, comments: ReadonlyArray<Pick<QueuedSteer, "by" | "ref" | "location">>, session?: string): void {
  const record = recordOf(d, at);
  const run_id = at.run_id ?? record?.run_id ?? d.store?.forThread(at.source, at.thread)?.run_id ?? "";
  steerLine(d, { source: at.source, thread: at.thread, run_id, repo: at.repo ?? record?.repo ?? "" }, steers, comments, session);
}

/** A steer kept in the task's record: the oldest goes past `MAX_QUEUED_STEERS` (logged). */
export function keepSteer(d: Deps, at: ThreadRef & { repo?: string }, steer: QueuedSteer): void {
  const record = ensure(d, at);
  const steers = [...(record.steers ?? []), steer];
  if (steers.length > MAX_QUEUED_STEERS) {
    d.log({ level: "warn", msg: "a task's queued messages are full; the oldest is dropped", thread: at.thread, dropped: steers.length - MAX_QUEUED_STEERS });
  }
  record.steers = steers.slice(-MAX_QUEUED_STEERS);
}

/**
 * A message the task cannot take now, queued: kept in the record, settled and acknowledged (👀) at once, nothing
 * posted. Answered `queued`, applied after the step.
 */
export async function queueSteer(d: Deps, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  const steer = steerOf(incoming);
  // an empty message keeps nothing: settled, the task as it was
  if (steer.text === "") return { result: await settle(d, incoming), answer: "queued", why: "The message is empty, so nothing was kept." };
  keepSteer(d, thread, steer);
  d.state.save();
  noteSteers(d, thread, "queued", [steer]);
  await settle(d, incoming);
  return { result: "done", answer: "queued", why: "The message is queued. The agent reads it after this step.", applied: "after-step" };
}

/** The first prompt of a session that takes steers: the queued ones after it, and their number (none: the prompt as is). */
export function withSteers(d: Deps, at: ThreadRef, prompt: string): { text: string; taken: number } {
  const section = steerSection(d, at);
  return section.taken === 0 ? { text: prompt, taken: 0 } : { text: `${prompt}\n\n${section.text}`, taken: section.taken };
}

/** The task's queued steers as a prompt's section ("" when none), for a prompt that places them itself. */
export function steerSection(d: Deps, at: ThreadRef): { text: string; taken: number } {
  const steers = recordOf(d, at)?.steers ?? [];
  if (steers.length === 0) return { text: "", taken: 0 };
  return { text: renderSteerPrompt(steerFeedback(steers), wordsOf(d, at.source)), taken: steers.length };
}

/** The steers a first prompt carried leave the queue (newer ones, queued meanwhile, stay); its ledger line. */
export function takeSteers(d: Deps, at: ThreadRef & { repo: string; run_id: string }, taken: number, session: string): void {
  if (taken === 0) return;
  const record = recordOf(d, at);
  if (!record?.steers) return;
  const sent = record.steers.slice(0, taken);
  const rest = record.steers.slice(taken);
  if (rest.length > 0) record.steers = rest;
  else delete record.steers;
  noteSteers(d, at, "first_prompt", sent, session);
}

/**
 * A delivery that ended in review with steers queued, or with its change waiting for its push: the oldest becomes the
 * task's queued correction (as a person's comment then), the rest reach its first prompt. An admin's oldest steer
 * starts none.
 */
export async function correctWithSteers(d: Deps, at: ThreadRef & { repo: string; replyTo?: string }): Promise<void> {
  const record = recordOf(d, at);
  const [first, ...rest] = record?.steers ?? [];
  // an admin's steer names no person to quote on the thread: it waits for the next session (a retry starts one)
  const takes = record?.state === "review" || (record?.state === "waiting" && record.on === "push");
  if (!record || !takes || first === undefined || first.via !== undefined) return;
  if (isQueued(d, at)) return;
  if (rest.length > 0) record.steers = rest;
  else delete record.steers;
  const entry: PendingMention = {
    item: "",
    ...(first.ref !== undefined ? { ref: first.ref } : {}),
    ...(first.location !== undefined ? { location: first.location } : {}),
    author: first.by,
    message: first.text,
    source: at.source,
    thread: at.thread,
    repo: at.repo,
    item_thread: at.thread,
    queued_at: nowIso(),
  };
  enqueue(d, entry);
  await markQueued(d, at);
  d.state.save();
}
