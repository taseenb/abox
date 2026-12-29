/**
 * The `stop` verb on a source's thread: a run in flight is cancelled with its work kept (one whose code was pushed is
 * delivered: refused), a queued start taken back, a waiting, paused, review or blocked task cancelled. A stop with no
 * run is the same from every channel (`stopWithoutRun`).
 */
import type { ResolvedThread } from "../route.js";
import type { ActiveRun } from "../state.js";
import { cancelTask } from "./cancel.js";
import { commandReply } from "./command-reply.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import type { Deps } from "./deps.js";
import { type Incoming, marksOf, wordsOf } from "./items.js";
import { dequeue, settle, type MentionResult } from "./mentions.js";
import { stopRun } from "./outcome.js";
import { takeBackQueued } from "./queue.js";
import { dropBare, recordOf, type ThreadRef } from "./threads.js";
import type { TaskState } from "../task.js";

export async function stopFromMention(d: Deps, active: ActiveRun, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  // a run whose code was pushed is delivered, not stopped
  if (active.delivery) return refuseOn(d, incoming, thread, deliveredWhy(d, thread));
  // Steers are coalesced per poll and sent at its end: a stop in the same poll makes them moot (an unprocessed steer
  // would restart the run the user stopped).
  await d.steer.settleSteers(active.run_id);
  // The stop is acknowledged before the step is aborted, so the reaction comes before the run's blocked comment.
  const said: { result: MentionResult } = { result: "done" };
  await stopRun(d, active, "user", async () => {
    said.result = await settle(d, incoming);
  }, incoming.comment.person.id);
  return said.result === "retry" ? AGAIN : done(said.result, "The run was stopped.");
}

/** The refusal of a stop on a run whose code was pushed. */
export function deliveredWhy(d: Deps, at: { source: string }): string {
  return `It was delivered. Close the ${wordsOf(d, at.source).change} to end the task.`;
}

/** The states a stop with no run cancels (the table's `stop: cancelled`); the kept work and the handoffs stay. */
const CANCELLED_BY_STOP: readonly TaskState[] = ["waiting", "paused", "review", "blocked"];

/** The refusal of a box's stop on a task with nothing to stop (idle, done, cancelled). */
export const NOTHING_TO_STOP = "Nothing is running or waiting for this task.";

/**
 * A stop with no run, from a source or the box: a pending start taken back (`queued`: the thread has a queue entry), a
 * waiting, paused, review or blocked task cancelled (its kept work and handoffs stay). `person`: the stopper's source
 * id (none: an admin). Null: nothing to stop (idle, done, cancelled).
 */
export async function stopWithoutRun(d: Deps, at: ThreadRef, state: TaskState, queued: boolean, person?: string): Promise<string | null> {
  if (queued) return unqueue(d, at, person);
  if (!CANCELLED_BY_STOP.includes(state)) return null;
  // a wait for answers says so; one for a budget, a confirmation or an approval is a stop as any other
  const answers = state === "waiting" && (recordOf(d, at)?.on ?? "answers") === "answers";
  const mark = answers ? marksOf(d, at.source)?.waiting : undefined;
  const note = answers ? `Stopped waiting for answers${mark ? ` and removed \`${mark}\`` : ""}${person === undefined ? ", as an admin asked" : ""}.` : undefined;
  await cancelTask(d, at, state, person, note);
  return answers ? "abox stopped waiting for answers." : "The task was stopped.";
}

/** A queued start taken back: its entry dropped, the task back to the state it left; the stopper is answered. */
async function unqueue(d: Deps, at: ThreadRef, person: string | undefined): Promise<string> {
  dequeue(d, (entry) => entry.source === at.source && entry.thread === at.thread);
  await takeBackQueued(d, at, "stop");
  // a task that was only queued ends here (a review's goes on)
  const note = `Removed from the queue; nothing will start for this ${wordsOf(d, at.source).thread}.`;
  dropBare(d, at);
  d.state.save();
  await commandReply(d, at, note, person);
  return note;
}

/** The stop of a question's reply. */
export const STOPPED_ANSWERING = "Stopped answering the question.";

/**
 * A stop on a thread with no task to stop, whose question was dropped or whose explorer was stopped: the command's one
 * line.
 */
export async function stoppedAnswering(d: Deps, incoming: Incoming): Promise<Step> {
  const at = { source: incoming.item.source, thread: incoming.item.thread, repo: incoming.comment.repo };
  await commandReply(d, at, STOPPED_ANSWERING, incoming.comment.person.id);
  return done(await settle(d, incoming), STOPPED_ANSWERING);
}
