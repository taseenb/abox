/**
 * The queued steers' end and their ledger line, apart from `steerqueue.ts` so the thread records (`threads.ts`) and the
 * command replies (`command-reply.ts`) read them without an import cycle.
 */
import type { QueuedSteer, ThreadRecord } from "../state-threads.js";
import type { TaskState } from "../task.js";
import type { Deps } from "./deps.js";
import { refNumber } from "./items.js";
import type { ThreadRef } from "./threads.js";

/** What became of steers, as the ledger's `steer` line names it. */
export type SteerFate = "sent" | "queued" | "first_prompt" | "unused";

/**
 * The ledger's `steer` line: what became of the steers, and whose they were. None on a task with no run: a line with no
 * run id is no run's; its steers are recorded when a run takes them (`first_prompt`) or drops them.
 */
export function steerLine(d: Pick<Deps, "ledger">, keys: ThreadRef & { run_id: string; repo: string }, steers: SteerFate, comments: ReadonlyArray<Pick<QueuedSteer, "by" | "ref" | "location">>, session?: string): void {
  if (keys.run_id === "") return;
  d.ledger?.appendEvent({
    run_id: keys.run_id,
    source: keys.source,
    thread: keys.thread,
    repo: keys.repo,
    stage: "steer",
    steers,
    ...(session !== undefined ? { session } : {}),
    comments: comments.map((steer) => ({ id: refNumber(steer.ref), source: steer.location ? "inline" : "thread", author: steer.by })),
  });
}

/** The states that end a task (`idle`: a queued start taken back), where its steers are dropped. */
const ENDS: readonly TaskState[] = ["done", "blocked", "cancelled", "idle"];

/** A task that ends with steers queued drops them: how many, for the end's comment (`steers_unused`) and the ledger. */
export function endSteers(d: Pick<Deps, "ledger" | "log">, at: ThreadRef, record: ThreadRecord, runId: string | undefined): void {
  if (!ENDS.includes(record.state)) {
    delete record.steers_unused;
    return;
  }
  const steers = record.steers ?? [];
  delete record.steers;
  if (steers.length === 0) return;
  record.steers_unused = steers.length;
  d.log({ level: "info", msg: "a task ended with queued messages; they were not used", thread: at.thread, messages: steers.length });
  steerLine(d, { ...at, run_id: runId ?? "", repo: record.repo ?? "" }, "unused", steers);
}

/** The line above the footer of the comment that ends a task: its messages not used, or none. */
export function unusedText(n: number): string | undefined {
  if (n === 0) return undefined;
  return n === 1 ? "1 message was not used." : `${n} messages were not used.`;
}

/** An ended task's unused steers, as the stop's reply says them, or none. */
export function unusedNote(record: ThreadRecord | undefined): string | undefined {
  if (!ENDS.includes(record?.state ?? "idle")) return undefined;
  return unusedText(record?.steers_unused ?? 0);
}
