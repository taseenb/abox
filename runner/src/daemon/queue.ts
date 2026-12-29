/**
 * A task's `queued` state, beside its entry in `state.mentions.pending` (the queue is the state file's). A start or a
 * retry that waits for a slot sets it, from the state the task left (`queued_from`); the start sets `working`; an
 * unqueue or a dropped entry takes it back there. At agentd's start a queued task keeps its state while its entry is
 * pending, else it is taken back. None of these saves: the caller saves once.
 */
import type { PendingMention } from "../state.js";
import type { Deps } from "./deps.js";
import { incomingOf, type Incoming } from "./items.js";
import { isQueued, recordOf, refOfKey, setState, type ThreadRef } from "./threads.js";

/** The task waits for a slot: `queued`, from the state it left. */
export async function markQueued(d: Deps, at: ThreadRef): Promise<void> {
  await setState(d, at, "queue", "queued");
}

/** The queued start taken back (a person's unqueue: `stop`; a dropped entry: `release`): the state it left. */
export async function takeBackQueued(d: Deps, at: ThreadRef, event: "stop" | "release"): Promise<void> {
  const record = recordOf(d, at);
  if (record?.state !== "queued") return;
  await setState(d, at, event, record.queued_from ?? "idle");
}

/** At agentd's start: each queued task with no pending entry is taken back; one whose entry is pending stays queued. */
export async function recoverQueued(d: Deps): Promise<boolean> {
  let changed = false;
  for (const [key, record] of Object.entries(d.state.data.threads)) {
    if (record.state !== "queued") continue;
    const at = refOfKey(key);
    if (isQueued(d, at)) continue;
    await takeBackQueued(d, at, "release");
    changed = true;
  }
  return changed;
}

/**
 * A queued request as the item it came from. Its text is never read for a verb again: a plain "go" or "retry logic
 * should back off" is what a person said, whole. A stored `retry` stays one; any other is read by its task's state.
 */
export function queuedIncoming(next: PendingMention): Incoming | null {
  const incoming = incomingOf(
    {
      id: next.item,
      source: next.item_source ?? next.source,
      thread: next.item_thread,
      thread_short: "",
      kind: "command",
      text: next.message,
      person: { id: next.by ?? next.author, name: next.author, ...(next.account !== undefined ? { account: next.account } : {}) },
      reply_to: next.reply_to ?? "",
      repo: next.repo,
      at: next.queued_at,
      ...(next.ref !== undefined ? { ref: next.ref } : {}),
      ...(next.location !== undefined ? { location: next.location } : {}),
    },
    { fromQueue: true },
  );
  if (incoming === null) return null;
  const { go: _go, ...rest } = incoming;
  return { ...rest, reserved: next.verb ?? null, message: next.message.trim() };
}
