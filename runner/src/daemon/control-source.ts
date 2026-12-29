/**
 * A source's commands into the control API: a listed person's item on its thread (`control.ts` `controlSource`), and
 * the queue's starts when a slot frees.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import type { PendingMention } from "../state.js";
import { errorMessage } from "../util.js";
import { admission } from "./admission.js";
import { repoFor } from "./context.js";
import { controlSource } from "./control.js";
import type { Deps } from "./deps.js";
import { commandInterpreted } from "./intents-command.js";
import { interpretCommand } from "./interpret.js";
import { type Incoming, isNotFound } from "./items.js";
import { dequeue, markDone, type MentionResult } from "./mentions.js";
import { queuedIncoming, takeBackQueued } from "./queue.js";
import { noteRefused, refusedText } from "./refused.js";
import { noteActive, resolveThread } from "./threads.js";

export async function handleMention(d: Deps, repo: RepoConfig, incoming: Incoming): Promise<MentionResult> {
  let thread: ResolvedThread;
  try {
    thread = await resolveThread(d, incoming);
  } catch (error) {
    if (!isNotFound(error)) throw error;
    d.log({
      level: "warn",
      msg: "a mention's thread no longer exists",
      repo: repo.slug,
      comment: incoming.comment.ref,
    });
    markDone(d, incoming);
    return "done";
  }
  // an `/abox TEXT` with no verb on an engaged task: its own interpreter call, settled once applied
  if (commandInterpreted(d, incoming, thread)) {
    noteActive(d, thread);
    return await interpretCommand(d, repo.slug, incoming, thread);
  }
  const step = await controlSource(d, repo, incoming, thread);
  d.log({ level: "info", msg: "mention", repo: repo.slug, thread: thread.thread, comment: incoming.comment.ref, author: incoming.comment.person.name, verb: step.verb, answer: step.answer });
  // a listed person's signal restarts its thread's polling clock (polling.ts; the thread's record, once made)
  noteActive(d, thread);
  return step.result;
}

/** A repository-level wait keeps an entry's place; a box-wide one (slot, memory, disk) ends the walk. */
export async function startPending(d: Deps): Promise<void> {
  const tried = new Set<PendingMention>();
  for (;;) {
    if (d.backoff.rateLimitActive()) return;
    let next: PendingMention | undefined;
    for (const entry of d.state.data.mentions.pending) {
      // an entry whose source is in its back-off, or refuses the repository, keeps its place
      if (tried.has(entry) || d.backoff.sourceWaits(entry.source) || refusedText(d, entry.repo, entry.source) !== null) continue;
      const wait = admission(d, entry.repo, entry);
      if (wait === "repo" || wait === "waiting") continue;
      if (wait !== null) return;
      next = entry;
      break;
    }
    if (!next) return;
    tried.add(next);
    await startQueued(d, next);
  }
}

async function startQueued(d: Deps, next: PendingMention): Promise<void> {
  const drop = async (): Promise<void> => {
    dequeue(d, (entry) => entry === next);
    await takeBackQueued(d, next, "release");
    d.state.save();
  };
  const repo = repoFor(d, next.repo);
  if (!repo || !repo.enabled) {
    await drop();
    return;
  }
  const incoming = queuedIncoming(next);
  if (!incoming) {
    await drop();
    return;
  }
  let result: MentionResult;
  try {
    let thread: ResolvedThread;
    try {
      thread = await resolveThread(d, incoming);
    } catch (error) {
      if (!isNotFound(error)) throw error;
      await drop();
      return;
    }
    const step = await controlSource(d, repo, incoming, thread);
    if (step.held) return;
    result = step.result;
  } catch (error) {
    noteRefused(d, next.repo, error);
    if (!d.backoff.noteHostFailure("queued mention", error)) {
      d.log({
        level: "warn",
        msg: "could not start a queued mention; it stays queued",
        repo: next.repo,
        thread: next.thread,
        error: errorMessage(error),
      });
    }
    return;
  }
  if (result === "done") await drop();
}
