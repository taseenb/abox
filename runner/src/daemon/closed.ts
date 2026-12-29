/**
 * An engaged thread's close, and the reopen. A `done` task stays engaged until its thread closes. When an engaged issue
 * closes (a run's poll sees it, or discovery's `pruneClosedThreads`), its explorer stops (a queued question is
 * dropped), the record is marked `closed`, and the task ends. Nothing is posted: the source shows the close on the
 * thread.
 *
 * A listed person's `PREFIX …` with no verb on a closed issue asks the source to reopen it (trigger@1's optional
 * `reopen`), then goes on as on an idle thread. A source with no `reopen`, or a failed one, gets "This is closed.
 * Reopen it, then comment again." A closed change is never reopened. A stranger never reaches here (the people gate,
 * `admit.ts`).
 */
import type { ResolvedThread } from "../route.js";
import { lacksOptional } from "../contracts-http.js";
import { changesOf } from "../state-changes.js";
import { errorMessage } from "../util.js";
import { refuseOn, type Step } from "./control-step.js";
import type { Deps } from "./deps.js";
import { engaged } from "./engaged.js";
import { stopExplorer } from "./explore.js";
import { eventsOf, type Incoming, wordsOf } from "./items.js";
import { recordOf, refOfKey, type ThreadRef } from "./threads.js";

/**
 * The engaged threads in `repo` (no run in flight is checked here): `pruneClosedThreads` asks them too. So is a record
 * marked closed that is not `done` (agentd stopped between the mark and the task's end): the prune ends it.
 */
export function engagedIn(d: Deps, repo: string): ThreadRef[] {
  return Object.entries(d.state.data.threads).flatMap(([key, record]) => {
    const unended = record.closed !== undefined && record.state !== "done";
    if (!(engaged(record) || unended) || !(record.repo === repo || changesOf(record).some((member) => member.repo === repo))) return [];
    return [refOfKey(key)];
  });
}

/**
 * The thread closed: its explorer stopped and its queued question dropped, the record marked `closed`. Nothing is
 * posted. Call it before the end's state change and drop.
 */
export async function noteClosed(d: Deps, at: ThreadRef): Promise<void> {
  if (recordOf(d, at) === undefined) return;
  await stopExplorer(d, at);
  const now = recordOf(d, at);
  if (now === undefined) return;
  // the end that follows (`done`) keeps no engagement: the record goes, or stays for its `completed` only
  now.closed = new Date(d.now()).toISOString();
  d.state.save();
}

/**
 * A command said before abox saw its thread's change merge (an old mention given again, a source with no cursor): it
 * never claims the thread twice. One said after it is a new request on the open issue.
 */
export function saidBeforeMerge(d: Deps, incoming: Incoming, thread: ThreadRef): boolean {
  const completed = recordOf(d, thread)?.completed;
  if (completed?.state !== "merged") return false;
  const said = Date.parse(incoming.item.at ?? "");
  return Number.isFinite(said) && said <= Date.parse(completed.at);
}

/** The refusal of a command on a closed change, or one said before its change merged. */
export function closedText(d: Deps, source: string): string {
  return `This is closed (or its ${wordsOf(d, source).change} was merged), so nothing will happen.`;
}

/**
 * A command on a closed thread: null when the source reopened the issue (the caller goes on as on an idle thread),
 * else the refusal said on the thread.
 */
export async function closedCommand(d: Deps, incoming: Incoming, thread: ResolvedThread): Promise<Step | null> {
  // a change, or a verb: refused (a closed pull request is never reopened)
  if (thread.subject !== "thread" || incoming.reserved !== null) return await refuseOn(d, incoming, thread, closedText(d, thread.source));
  const source = eventsOf(d, thread.source);
  const cannot = "This is closed. Reopen it, then comment again.";
  if (source.reopen === undefined) return await refuseOn(d, incoming, thread, cannot);
  try {
    await source.reopen({ thread: thread.thread });
  } catch (error) {
    if (!lacksOptional(error, "trigger@1", "reopen") && !d.backoff.noteHostFailure("reopen", error)) {
      d.log({ level: "warn", msg: "could not reopen the thread", thread: thread.thread, error: errorMessage(error) });
    }
    return await refuseOn(d, incoming, thread, cannot);
  }
  thread.open = true;
  d.log({ level: "info", msg: "reopened a closed thread for a command", thread: thread.thread, author: incoming.comment.person.name });
  return null;
}
