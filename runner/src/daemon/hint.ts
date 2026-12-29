/**
 * The new-thread hint: a source's `opened` (a new thread with no command) from a person on the people list, on an
 * enabled repository of the box whose `new_thread_hint` is not false, gets one reply that says how to start (no model
 * call), and restarts the thread's clock. Any other `opened` (an unlisted author's, a repository the box does not have,
 * the switch off, a thread already closed) is settled with no reply. Settled once by its id; a reply that fails is
 * given again. One whose thread has a command in the same page is settled with no hint (`sourcePass`); `post`'s check
 * (`stale.ts`) drops it once the thread has a record or a command is held.
 */
import type { Signal } from "../contracts.js";
import { renderHint } from "../run/comments.js";
import { admitTarget, targetOf } from "./admit.js";
import { enabledRepo } from "./context.js";
import type { Deps } from "./deps.js";
import { markDone, type MentionResult } from "./mentions.js";
import { aimOf, post } from "./post.js";
import { noteActive } from "./threads.js";

export async function hintNewThread(d: Deps, item: Signal): Promise<MentionResult> {
  // the people list of the target's repository, as a command's
  if (admitTarget(d.config, item) !== "route") {
    markDone(d, { item });
    return "done";
  }
  const target = targetOf(d.config, item);
  const slug = target !== null && "repo" in target ? target.repo : null;
  const repo = enabledRepo(d, slug);
  // a thread already closed (the source's `closed`) gets no hint
  if (repo !== undefined && repo.new_thread_hint !== false && item.closed !== true) {
    const place = { source: item.source, repo: repo.slug, thread: item.thread, replyTo: item.reply_to };
    if ((await post(d, place, renderHint(d.config.mentions.prefix), { kind: "hint", ...aimOf(place), stale: "hint" })) === null) return "retry";
    d.log({ level: "info", msg: "hinted a new thread", repo: repo.slug, thread: item.thread, author: item.person.name });
  }
  noteActive(d, { source: item.source, thread: item.thread });
  markDone(d, { item });
  return "done";
}
