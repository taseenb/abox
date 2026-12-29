/**
 * A message abox read already, edited: the source gives it again, `edited` (trigger@1), and the core drops its id as
 * seen. abox reads a message once (reading an edit could make an old command act again), so on a thread it follows it
 * says so to a listed person, once a thread an hour (the record's `editedHint`). `edited` says the message was edited
 * once, not since abox read it: only a text other than the one read (its hash, kept when settled: `mentions.ts`) is an
 * edit; the version told becomes the one known, so its re-deliveries stay silent. A message settled with no text kept
 * (from the queue) is never told. `discover.ts` decides on an edited message that was never seen.
 */
import type { Signal } from "../contracts.js";
import { admitTarget } from "./admit.js";
import type { Deps } from "./deps.js";
import { engagedThreadOf } from "./engaged.js";
import { noteRead, readOf, textHash } from "./mentions.js";
import { post } from "./post.js";
import { recordOf } from "./threads.js";

export const EDITED_REPLY = "abox reads a comment once, so it did not read this edit. Post the change as a new comment.";

const HOUR_MS = 3_600_000;

export async function editedSeen(d: Deps, item: Signal): Promise<void> {
  if (item.edited !== true || item.closed === true || admitTarget(d.config, item) !== "route") return;
  const read = readOf(d, item);
  if (read === undefined || read === textHash(item.text)) return;
  const at = { source: item.source, thread: item.thread, ...(item.repo !== undefined ? { repo: item.repo } : {}) };
  const thread = engagedThreadOf(d, at);
  const record = thread === null ? undefined : recordOf(d, thread);
  if (record === undefined) return;
  const last = Date.parse(record.editedHint ?? "");
  if (Number.isFinite(last) && d.now() - last < HOUR_MS) return;
  const posted = await post(d, at, EDITED_REPLY, { kind: "reply", replyTo: item.reply_to });
  if (posted === null) return;
  record.editedHint = new Date(d.now()).toISOString();
  noteRead(d, item);
  d.state.save();
}
