import { isComplete } from "../harness/neutral.js";
import { renderSteerPrompt, type Feedback, type ThreadComment } from "../feedback.js";
import type { ResolvedThread } from "../route.js";
import { errorMessage, truncate } from "../util.js";
import type { ActiveRun } from "../state.js";
import { MAX_TRIGGER_MESSAGE, type Incoming, refNumber, wordsOf } from "./items.js";
import { done, type Step } from "./control-step.js";
import { reviewThread } from "./correction.js";
import type { Deps } from "./deps.js";
import { settle } from "./mentions.js";
import { runtimeFor } from "./harnesses.js";
import { leadPhase } from "./session.js";
import { appliedOn, noteSteers, queueSteer, steerOf } from "./steerqueue.js";

interface SteerEntry {
  runId: string;
  incoming: Incoming;
  thread: ResolvedThread;
  earlier: ThreadComment[];
}

export class SteerBatch {
  /** The daemon's deps, read when used: `makeDeps` builds them with this part in them. */
  private readonly deps: () => Deps;

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  steerBatch: SteerEntry[] = [];

  /**
   * A message for the run in flight. In `building` or `correcting`, with a session and no turn's end in flight: it is
   * batched and sent at the poll's end, answered `accepted` (applied now) on a harness whose steer reaches the model at
   * its next step, else `queued` (after the step). Otherwise it is queued in the task's record, settled at once.
   */
  async batchSteer(active: ActiveRun, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
    const trigger = active.trigger;
    if (trigger && trigger.item !== "" && trigger.item === incoming.item.id) {
      // The run was started by this very comment; a restart delivered it again.
      return done(await settle(this.d, incoming), "The message was sent to the run.");
    }
    if (!incoming.message.trim()) return done(await settle(this.d, incoming), "The message was sent to the run.");
    const live = active.session_id && active.session_id !== "pending";
    if (!leadPhase(active.phase) || !live || this.d.steps.has(active.run_id)) return queueSteer(this.d, incoming, thread);
    const earlier = await reviewThread(this.d, incoming);
    if (earlier === "retry") return queueSteer(this.d, incoming, thread);
    this.steerBatch.push({ runId: active.run_id, incoming, thread, earlier });
    const applied = appliedOn(this.d, active);
    return applied === "now"
      ? { result: "done", answer: "accepted", why: "The message was sent to the run. The agent reads it at its next step.", applied }
      : { result: "done", answer: "queued", why: "The message was sent to the run. The agent reads it after this step.", applied };
  }

  async settleSteers(runId: string): Promise<void> {
    const moot = this.steerBatch.filter((entry) => entry.runId === runId);
    this.steerBatch = this.steerBatch.filter((entry) => entry.runId !== runId);
    for (const { incoming } of moot) await settle(this.d, incoming);
  }

  async flushSteers(): Promise<void> {
    const batch = this.steerBatch;
    this.steerBatch = [];
    const byRun = new Map<string, SteerEntry[]>();
    for (const entry of batch) byRun.set(entry.runId, [...(byRun.get(entry.runId) ?? []), entry]);
    for (const [runId, entries] of byRun) await this.flushRun(this.d.store.get(runId), entries);
  }

  /** When it cannot send (the run gone, its turn ended, the send failed), the steers are queued in the task's record. */
  private async flushRun(active: ActiveRun | null, batch: SteerEntry[]): Promise<void> {
    if (batch.length === 0) return;
    const queue = async (): Promise<void> => {
      for (const { incoming, thread } of batch) await queueSteer(this.d, incoming, thread);
    };
    if (!active || !active.session_id || active.session_id === "pending" || this.d.steps.has(active.run_id)) return queue();
    try {
      const info = await runtimeFor(this.d, active).session({ id: active.session_id });
      if (isComplete(info, active.baseline_idle)) return queue();
      const feedback: Feedback[] = batch.map(({ incoming, thread, earlier }) => ({
        id: refNumber(incoming.comment.ref),
        source: incoming.comment.location ? "inline" : thread.subject !== "thread" ? "change" : "thread",
        author: incoming.comment.person.name,
        body: truncate(incoming.message.trim(), MAX_TRIGGER_MESSAGE),
        createdAt: incoming.comment.at,
        ...(incoming.comment.location ? { path: incoming.comment.location.path } : {}),
        ...(incoming.comment.location?.line ? { line: incoming.comment.location.line } : {}),
        ...(earlier.length > 0 ? { thread: earlier } : {}),
      }));
      await runtimeFor(this.d, active).prompt({ id: active.session_id, text: renderSteerPrompt(feedback, wordsOf(this.d, active.source)), first: false });
    } catch (error) {
      this.d.log({
        level: "warn",
        msg: "could not steer the active session; the messages are queued for its next session",
        repo: active.repo,
        thread: active.thread,
        session_id: active.session_id,
        error: errorMessage(error),
      });
      return queue();
    }
    for (const { incoming } of batch) await settle(this.d, incoming);
    noteSteers(this.d, active, "sent", batch.map(({ incoming }) => steerOf(incoming)), active.session_id);
    this.d.log({
      level: "info",
      msg: "steered the active session",
      repo: active.repo,
      thread: active.thread,
      session_id: active.session_id,
      comments: batch.length,
    });
    // a steer applied posts nothing: the 👀 says it was read
  }
}
