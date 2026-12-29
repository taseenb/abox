/**
 * A `retry` from the box (`abox retry RUN`, the web): the run's thread checked as a mention's is (its repository, a run
 * in flight, the queue, the harness and model, the day's budget, the repository's reach, the thread open), then a
 * correction when abox's change is open, else a triage. Null: nothing was answered (the source or the repo host waits),
 * asked again at the next tick. Only a task the table lets retry (blocked, cancelled) is retried; a refusal names the
 * verb that applies (`retryRefusal`).
 */
import { dayCapReached, formatUSD } from "../budgets.js";
import type { Feedback } from "../feedback.js";
import { parseBudget, withoutOptions } from "../grammar.js";
import { QUEUE_REASONS } from "../route.js";
import type { ThreadView } from "../run/prompts.js";
import type { RunTrigger, ThreadRecord } from "../state.js";
import { decide, type TaskState } from "../task.js";
import { redact, truncate } from "../util.js";
import type { Words } from "../words.js";
import { pushWaitRefusal } from "../run/held-text.js";
import { admission } from "./admission.js";
import { budgetWaitRefusal, waitsOnBudget } from "./budgetwait.js";
import { confirmRefusal } from "./pause.js";
import { enabledRepo, hostUnread, maskedLine, secrets } from "./context.js";
import { findAgentPull, startCorrection } from "./correction.js";
import type { Deps } from "./deps.js";
import { MAX_TRIGGER_MESSAGE, threadContext, wordsOf } from "./items.js";
import { unreachable, unreachableReason } from "./reach.js";
import { noteRefused, refusedText } from "./refused.js";
import { harnessOfWork, triggerHarness } from "./runharness.js";
import { retriedReply } from "./command-reply.js";
import { threadRefusalOf } from "./thread-unit.js";
import { needsDraft, noDraftText, retriedChange, retriedStage, retryOpens, retryWaitRefusal, retryWaits, REVISING } from "./plan-retry.js";
import { isQueued, recordOf, setState, type ThreadRef } from "./threads.js";
import { startTriage } from "./triage.js";

export function adminRetryFeedback(w: Words): string {
  return `(no message: the admin retried this run from the box; check the ${w.change} against the ${w.thread} and fix what is missing)`;
}

/** A retry refused in a state (`record`: the task's, for what a waiting one waits on): the verb that applies. */
export function retryRefusal(state: TaskState, record: ThreadRecord | undefined, p: string): string {
  switch (state) {
    case "working":
      return `It is working, so there is nothing to retry. \`${p} stop\` stops it.`;
    case "queued":
      return `It is queued, so it starts on its own. \`${p} stop\` takes it back.`;
    case "paused":
      return `It is paused. \`${p} resume\` continues it, and \`${p} stop\` ends it.`;
    case "waiting": {
      if (waitsOnBudget(record)) return budgetWaitRefusal(p, record);
      if (record?.on === "confirm") return confirmRefusal(p);
      if (record?.on === "push") return pushWaitRefusal(p);
      if (record?.on === "approval") return `Its plan waits for approval. \`${p} go\` approves it, and \`${p} stop\` ends it.`;
      return `It waits for answers. Reply to answer, or \`${p} go\` to take the recommended answers.`;
    }
    case "review":
      return `It is in review. A comment starts a correction, and \`${p} stop\` ends the task.`;
    default:
      return `Nothing here is blocked or stopped, so there is nothing to retry. Comment \`${p}\` with a request to start a task.`;
  }
}

/** `budget=` on a retry's own line, well-formed or not: why it is refused; null for none. */
export function retryBudgetRefusal(text: string | undefined, p: string): string | null {
  if (parseBudget(text ?? "").kind === "none") return null;
  return `\`budget=\` does not apply to a retry. \`${p} resume budget=+N\` adds N dollars (1 to 100) to a task that is paused or waits for budget.`;
}

/** What a box's retry did: refused or queued with why, or started (its run, the change it corrects). */
type RetryOutcome = { answer: "refused" | "queued"; why: string } | { answer: "accepted"; why: string; change?: string };

/** `text`: the retry's direction, as a source's `/abox retry TEXT`: the correction's feedback, the triage's message. */
export async function retryFromBox(d: Deps, at: ThreadRef & { repo: string }, via: "cli" | "web", text?: string): Promise<RetryOutcome | null> {
  const { repo: slug, thread } = at;
  const option = retryBudgetRefusal(text, d.config.mentions.prefix);
  if (option !== null) return { answer: "refused", why: option };
  const repo = enabledRepo(d, slug);
  if (!repo) return { answer: "refused", why: `${slug} is not enabled on this box, so the run cannot be retried.` };
  const running = d.store.forThread(at.source, thread);
  if (running) return { answer: "refused", why: `A run of ${thread} is in flight (${running.run_id}), so there is nothing to retry. Stop it first.` };
  // a thread whose project is gone from the box, or that holds a disabled member's change, runs no more
  const refused = threadRefusalOf(d, at, slug, wordsOf(d, at.source));
  if (refused !== null) return { answer: "refused", why: refused };
  if (isQueued(d, at)) {
    return { answer: "refused", why: `A mention of ${thread} is queued, so it starts on its own. There is nothing to retry.` };
  }
  // the table decides, as for a source's retry: blocked and cancelled only
  const record = recordOf(d, at);
  const prior: TaskState = record?.state ?? "idle";
  if ("refused" in decide(prior, "retry")) return { answer: "refused", why: retryRefusal(prior, record, d.config.mentions.prefix) };
  const said = redact(truncate(withoutOptions(text ?? ""), MAX_TRIGGER_MESSAGE), secrets(d));
  let closed: string | null;
  try {
    closed = await retryWaitRefusal(d, repo, at, said);
  } catch (error) {
    return { answer: "refused", why: hostUnread(d, error) };
  }
  if (closed === "again") return null;
  if (closed !== null) return { answer: "refused", why: closed };
  const waits = await retryWaits(d, at, prior, { by: "admin", text: said, at: new Date(d.now()).toISOString(), via }, undefined);
  if (waits !== null) return { answer: "accepted", why: waits };
  // the run's harness (its repository's, its project's, else the default) not installed or with no usable model; its
  // server not answering the model check is waited for
  let chosen: Awaited<ReturnType<typeof harnessOfWork>>;
  try {
    chosen = await harnessOfWork(d, repo, at, null);
  } catch (error) {
    return { answer: "queued", why: `The run's harness did not answer: ${maskedLine(d, error)}` };
  }
  if (chosen.kind === "refused") return { answer: "refused", why: chosen.reason };
  // the day's cap spent is final for the day, as for a mention
  const limit = d.config.limits.max_cost_per_day_usd;
  const spent = dayCapReached(d.config.limits, d.state.data.spend, d.now());
  if (spent !== null) {
    return { answer: "refused", why: `The day's budget is spent (${formatUSD(spent)} of ${formatUSD(limit)} today, UTC). It resets at 00:00 UTC; retry after that.` };
  }
  const served = refusedText(d, slug, at.source);
  if (served !== null) return { answer: "queued", why: served };
  const wait = admission(d, slug, at);
  if (wait) return { answer: "queued", why: QUEUE_REASONS[wait] };
  if (d.backoff.sourceWaits(at.source)) return null;
  // the box cannot push to the repository: refused with the fix (an admin's retry reads past the cache)
  const out = await unreachable(d, slug, { fresh: true });
  if (out !== null) return { answer: "refused", why: unreachableReason(out, wordsOf(d, at.source)) };

  let detail: ThreadView;
  let pull: Awaited<ReturnType<typeof findAgentPull>>;
  try {
    detail = await threadContext(d, at);
    if (!detail.open) return { answer: "refused", why: `${thread} is closed, so it cannot be retried.` };
    pull = retriedChange(d, at, await findAgentPull(d, repo, at));
  } catch (error) {
    noteRefused(d, slug, error);
    if (d.backoff.noteHostFailure("admin retry", error)) return null;
    return { answer: "refused", why: hostUnread(d, error) };
  }

  // the admin's retry names no item, and its replies go on the thread itself
  const message = truncate((text ?? "").trim(), MAX_TRIGGER_MESSAGE);
  const trigger: RunTrigger = { kind: "admin", via, item: "", author: "", message, ...triggerHarness(d, chosen) };
  const start = {
    ...at,
    thread_short: detail.thread_short ?? "",
    ...(detail.number ? { number: detail.number } : {}),
    title: detail.title,
    url: detail.url,
  };
  // a plan's retry is its phase's run or its revision, never a correction of its draft
  const stage = retriedStage(d, at);
  if (!pull && needsDraft(d, at)) return { answer: "refused", why: noDraftText(d, at) };
  const revises = pull !== null && stage !== null && stage !== "phases";
  const phase = record?.plan?.phase ?? 1;
  let started: "started" | "retry" | "blocked";
  if (pull) {
    const feedback: Feedback = { id: 0, source: "admin", author: "", body: message || adminRetryFeedback(wordsOf(d, at.source)), createdAt: new Date(d.now()).toISOString() };
    started = await startCorrection(d, repo, pull, start, [feedback], trigger, retryOpens(d, repo, at, prior, message, feedback));
  } else {
    started = await startTriage(d, repo, start, { trigger, retry: true });
  }
  if (started === "retry") return null;
  // a run blocked as it began is out of the store already
  const run = d.store.forThread(at.source, thread)?.run_id;
  // the retried run was admitted: the block goes (its start showed it working)
  if (started === "started") {
    if (!revises) await setState(d, at, "retry", "working", { from: prior, ...(run ? { run_id: run } : {}) });
    await retriedReply(d, at, undefined);
  }
  const did = !pull ? "abox is running the task again." : revises ? REVISING : stage === "phases" ? `abox is running phase ${phase} again.` : "abox started a correction.";
  return { answer: "accepted", why: did, ...(pull ? { change: pull.id } : {}) };
}
