/**
 * The control verbs that start work on a source's thread: `start` (a claim), `answer` (a re-triage), `retry` (a
 * correction when abox's change is open, else a triage) and `steer` on `review` (a correction), each checked first (the
 * thread's project, the harness and model, the day's budget, the repository's reach); and the queue for a start that
 * waits for a slot.
 */
import type { RepoConfig } from "../config.js";
import { QUEUE_REASONS, type ResolvedThread, type WaitReason } from "../route.js";
import type { PendingMention, RunTrigger } from "../state.js";
import { accountOf } from "../state-inbox.js";
import type { TaskState } from "../task.js";
import { nowIso, truncate } from "../util.js";
import { startCorrection, findAgentPull, reviewThread, feedbackFor, type AgentChange } from "./correction.js";
import { runUnpriced } from "./costs.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import type { Deps } from "./deps.js";
import { startedOn } from "./harnesses.js";
import { MAX_TRIGGER_MESSAGE, type Incoming, wordsOf } from "./items.js";
import { enqueue, markDone, markThrottle, MAX_PENDING_MENTIONS, settle } from "./mentions.js";
import { markQueued } from "./queue.js";
import { tellUnreachable } from "./reach.js";
import { aimOf, post } from "./post.js";
import { harnessOfWork, triggerHarness } from "./runharness.js";
import { overrideOf } from "./runoverride.js";
import { retriedReply } from "./command-reply.js";
import { forgetDecisions } from "./decisions.js";
import { setAsideHandoffs } from "./handoffs.js";
import { needsDraft, noDraftText, REVISING, retriedChange, retriedStage, retryOpens } from "./plan-retry.js";
import { forgetKept, recordOf, setState, type ThreadRef } from "./threads.js";
import { threadRefusalOf } from "./thread-unit.js";
import { startTriage } from "./triage.js";

/** `plan`: a claim in plan mode (the record's `plan` set by `planModeOf`): triage, then the planning run. */
type WorkMode = "claim" | "correct" | "retriage" | "retry" | "plan";

export function triggerFor(incoming: Incoming, thread: ResolvedThread): RunTrigger {
  return {
    item: incoming.item.id,
    ...(incoming.comment.ref !== undefined ? { ref: incoming.comment.ref } : {}),
    ...(incoming.comment.location !== undefined ? { location: incoming.comment.location } : {}),
    author: incoming.comment.person.name,
    message: truncate(incoming.message, MAX_TRIGGER_MESSAGE),
    reply_to: thread.replyTo,
    ...(thread.via !== undefined ? { via_change: thread.via } : {}),
    // said on the task's change: a correction's reply is whole there
    ...(thread.subject !== "thread" ? { on_change: true as const } : {}),
  };
}

const STARTED: Record<WorkMode, string> = {
  claim: "abox started on this task.",
  plan: "abox started planning this task.",
  correct: "abox started a correction.",
  retriage: "abox is reading the answers.",
  retry: "abox is running the task again.",
};

/** `prior`: the task's state before the verb (a retry takes a `blocked` or a `cancelled` task to working). */
export async function workFromMention(
  d: Deps,
  repo: RepoConfig,
  incoming: Incoming,
  thread: ResolvedThread,
  mode: WorkMode,
  prior: TaskState,
): Promise<Step> {
  // a thread whose project is gone from the box, or that holds a disabled member's change, runs no more: one public
  // line, never a claim
  const refused = threadRefusalOf(d, thread, repo.slug, wordsOf(d, thread.source));
  if (refused !== null) return refuseOn(d, incoming, thread, refused);

  // The run's harness (runharness.ts) not installed, with no model or one its server cannot use: one static reply, never
  // a claim. A model override: runoverride.ts, asked of that harness.
  const chosen = await harnessOfWork(d, repo, thread, incoming.message);
  if (chosen.kind === "refused") return refuseOn(d, incoming, thread, chosen.text);
  const override = await overrideOf(d, incoming.message, thread, chosen);
  if (override.kind === "refused") return refuseOn(d, incoming, thread, override.text);
  let trigger: RunTrigger = { ...triggerFor(incoming, thread), ...triggerHarness(d, chosen), ...(override.kind === "set" ? override.fields : {}) };
  // Nothing new starts once the day's budget is spent (an unpriced run is unlimited): answered once, never claimed
  const refusal = d.costs.dailyBudgetRefusal(runUnpriced(d, { trigger, ...startedOn(d, trigger) }));
  if (refusal) return refuseOn(d, incoming, thread, refusal);
  // the box cannot push to the repository (or open changes on it): no run, said once on the thread
  const reach = await tellUnreachable(d, repo.slug, thread, d.state.data.mentions.throttle, async (body) => (await post(d, thread, body, { kind: "refused", ...aimOf(thread) })) !== null);
  if (reach.mark) markThrottle(d, reach.mark);
  if (reach.result === "retry") return AGAIN;
  if (reach.result !== "ok") {
    const why = "The box cannot push to this repository, so nothing starts. An admin can fix its access.";
    // told within the hour: settled with no 👀 (it reads as accepted), the hour's refusal stands
    if (reach.told) markDone(d, incoming);
    return done(reach.told ? "done" : await settle(d, incoming), why, "refused");
  }
  // refused before for its own repository's access: the claim reads its members past the cache too (the mark is gone)
  if (reach.told) trigger = { ...trigger, refused_before: true };

  if (mode === "retriage") {
    // the bound is the task's question rounds: a triage that asks past them blocks (triage.ts)
    const previous = Math.max(1, recordOf(d, thread)?.rounds ?? 1);
    const started = await startTriage(d, repo, thread, { reTriage: true, rounds: previous + 1, trigger });
    return started === "retry" ? AGAIN : done(await settle(d, incoming), STARTED.retriage);
  }

  // a retry that revises a plan's draft: its start moved the task and its budget already
  const stage = mode === "retry" ? retriedStage(d, thread) : null;
  let revises = false;

  // The block is cleared only once the work was admitted: a start that has to wait keeps the issue's state.
  const admitted = async (started: "started" | "retry" | "blocked"): Promise<Step> => {
    if (started === "retry") return AGAIN;
    if (mode === "retry" && started === "started") {
      // the retry's run was admitted: the block goes (its start showed it working)
      const run = d.store.forThread(thread.source, thread.thread)?.run_id;
      if (!revises) await setState(d, thread, "retry", "working", { from: prior === "cancelled" ? "cancelled" : "blocked", ...(run ? { run_id: run } : {}) });
      await retriedReply(d, thread, incoming.comment.person.id);
    }
    return done(await settle(d, incoming), revises ? REVISING : STARTED[mode]);
  };

  // a new task starts over: a stopped run's kept work is forgotten, its branch reset by the prepare
  if (mode !== "retry") forgetKept(d, thread);
  if ((mode === "claim" || mode === "plan") && (prior === "idle" || prior === "cancelled" || prior === "done")) startOver(d, thread);
  // a plan is a new task: it never corrects an open change of an earlier one
  let pull: AgentChange | null = null;
  try {
    if (mode !== "plan") pull = await findAgentPull(d, repo, thread);
    if (mode === "retry") pull = retriedChange(d, thread, pull);
  } catch (error) {
    if (d.backoff.noteHostFailure("change lookup", error)) return AGAIN;
    throw error;
  }
  if (pull) {
    const earlier = await reviewThread(d, incoming);
    if (earlier === "retry") return AGAIN;
    const feedback = feedbackFor(incoming, thread, earlier, wordsOf(d, thread.source));
    revises = stage !== null && stage !== "phases";
    const opens = mode === "retry" ? retryOpens(d, repo, thread, prior, incoming.message, feedback) : undefined;
    return admitted(await startCorrection(d, repo, pull, thread, [feedback], trigger, opens));
  }
  if (mode === "retry" && needsDraft(d, thread)) return refuseOn(d, incoming, thread, noDraftText(d, thread, prior));

  // a review with no open change any more: the thread leaves review, and a claim starts afresh
  if (mode === "correct") await setState(d, thread, "release", "idle", { from: "review" });
  return admitted(await startTriage(d, repo, thread, { trigger, ...(mode === "retry" ? { retry: true } : {}) }));
}

/** A start that waits for a slot: queued (its position and reason), or its message added to its queued entry. */
export async function queueFromMention(
  d: Deps,
  incoming: Incoming,
  thread: ResolvedThread,
  queue: { position: number; reason: WaitReason },
): Promise<Step> {
  const why = `Queued: ${QUEUE_REASONS[queue.reason]}.`;
  const existing = d.state.data.mentions.pending.find((entry) => entry.source === thread.source && entry.thread === thread.thread);
  if (existing) {
    const extra = incoming.message.trim();
    if (extra) existing.message = truncate(`${existing.message}\n\n${extra}`.trim(), MAX_TRIGGER_MESSAGE);
    d.state.save();
    return done(await settle(d, incoming), why, "queued", queue.position);
  }
  if (d.state.data.mentions.pending.length >= MAX_PENDING_MENTIONS) {
    return refuseOn(d, incoming, thread, `abox is busy and its queue is full (${MAX_PENDING_MENTIONS} waiting). Try again later.`);
  }
  const entry: PendingMention = {
    ...triggerFor(incoming, thread),
    source: thread.source,
    thread: thread.thread,
    repo: thread.repo,
    item_thread: incoming.item.thread,
    by: incoming.comment.person.id,
    ...accountOf(incoming.comment),
    ...(incoming.item.source !== thread.source ? { item_source: incoming.item.source } : {}),
    ...(incoming.reserved === "retry" ? { verb: "retry" as const } : {}),
    queued_at: nowIso(),
  };
  enqueue(d, entry);
  d.state.save();
  // a queued start posts nothing: the 👀 and the label say it
  await markQueued(d, thread);
  return done(await settle(d, incoming), why, "queued", queue.position);
}

/**
 * A new task on the thread starts over: no decisions, its sessions counted from 1 and the earlier task's handoffs set
 * aside (`limits.max_sessions` is a task's). A resume or a retry keeps them.
 */
export function startOver(d: Deps, at: ThreadRef): void {
  forgetDecisions(d, at);
  const record = recordOf(d, at);
  if (record) {
    delete record.sessions;
    delete record.handoff;
  }
  setAsideHandoffs(d, at, d.now());
  d.state.save();
}
