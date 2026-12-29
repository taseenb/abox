/**
 * A box's steer (`abox steer`, the web's): an admin's message for the task, the way a source's goes. It is sent to the
 * run's session when the session takes it (building or correcting, its turn on, no step in flight), else kept for the
 * task's next session. A task with no run and no queued start takes none: a retry with the message does.
 */
import { renderSteerPrompt } from "../feedback.js";
import { isComplete } from "../harness/neutral.js";
import type { ActiveRun } from "../state.js";
import type { QueuedSteer } from "../state-threads.js";
import { errorMessage, nowIso, truncate } from "../util.js";
import type { Deps } from "./deps.js";
import { runtimeFor } from "./harnesses.js";
import { MAX_TRIGGER_MESSAGE, wordsOf } from "./items.js";
import { leadPhase } from "./session.js";
import { appliedOn, keepSteer, noteSteers, steerFeedback, type Applied } from "./steerqueue.js";
import { isQueued, recordOf, type ThreadRef } from "./threads.js";

interface SteerOutcome {
  answer: "accepted" | "queued" | "refused";
  why: string;
  applied?: Applied;
}

export async function steerFromBox(d: Deps, run: ActiveRun | null, at: ThreadRef & { repo: string }, text: string | undefined, via: "cli" | "web"): Promise<SteerOutcome> {
  const body = truncate((text ?? "").trim(), MAX_TRIGGER_MESSAGE);
  if (body === "") return { answer: "refused", why: "A steer needs a text." };
  const steer: QueuedSteer = { by: "admin", text: body, at: nowIso(), via };
  if (run !== null && (await sent(d, run, steer))) {
    const applied = appliedOn(d, run);
    noteSteers(d, run, "sent", [steer], run.session_id);
    return applied === "now"
      ? { answer: "accepted", why: "The message was sent to the run. The agent reads it at its next step.", applied }
      : { answer: "queued", why: "The message was sent to the run. The agent reads it after this step.", applied };
  }
  if (run === null && !isQueued(d, at) && recordOf(d, at)?.state !== "queued") {
    return { answer: "refused", why: "Nothing is running or queued for this task, so there is nothing to steer. Retry it with the message instead." };
  }
  keepSteer(d, at, steer);
  d.state.save();
  noteSteers(d, at, "queued", [steer]);
  return { answer: "queued", why: "The message is queued. The agent reads it after this step.", applied: "after-step" };
}

/** Sent to the run's session: building or correcting, a live session, no step in flight, its turn not ended. */
async function sent(d: Deps, run: ActiveRun, steer: QueuedSteer): Promise<boolean> {
  const live = run.session_id !== "" && run.session_id !== "pending";
  if (!leadPhase(run.phase) || !live || d.steps.has(run.run_id)) return false;
  try {
    const runtime = runtimeFor(d, run);
    if (isComplete(await runtime.session({ id: run.session_id }), run.baseline_idle)) return false;
    await runtime.prompt({ id: run.session_id, text: renderSteerPrompt(steerFeedback([steer]), wordsOf(d, run.source)), first: false });
    return true;
  } catch (error) {
    d.log({ level: "warn", msg: "could not steer the active session; the message is queued for its next session", repo: run.repo, thread: run.thread, error: errorMessage(error) });
    return false;
  }
}
