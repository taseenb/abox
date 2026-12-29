/** The end of a session's turn, by the run's phase, and the issues and PRs closed under a run. */
import { contextOf, finalText, lastIdleError, sessionUsage } from "../harness/neutral.js";
import type { Message, Session } from "../contracts.js";
import { ledgerKeys } from "./items.js";
import { reviewState } from "../run/reviews.js";
import type { RepoConfig } from "../config.js";
import type { Change } from "../contracts.js";
import { RECONCILE_RUN_ID } from "../ledger.js";
import { COMPLETED_KEEP_DAYS, type ActiveRun, type RunPhase } from "../state.js";
import { errorMessage, nowIso } from "../util.js";
import { hostSource } from "./bound.js";
import { endRun, safeInterrupt } from "./context.js";
import { finishDelivery } from "./deliver.js";
import { noteHeldEnd, projectEnd, verdictPull, type TerminalPull } from "./finish-project.js";
import { dropThread, followed, noteCompleted, recordOf, setState, threadKey, threadOfChange, type ThreadRef } from "./threads.js";
import { noteClosed } from "./closed.js";
import type { Deps } from "./deps.js";
import { block } from "./outcome.js";
import { REVIEW_LIMIT_NO_SUMMARY } from "./review.js";
import { finishTriage } from "./triage.js";
import { runtimeFor } from "./harnesses.js";

export async function finish(d: Deps, active: ActiveRun, info: Session): Promise<void> {
  if (active.push !== undefined) return finishDelivery(d, active, info, active.push.summary);
  await d.trails.drainTrail(active, info);

  let messages: Message[] | null = null;
  let text = "";
  try {
    messages = await contextOf(runtimeFor(d, active), active.session_id);
    text = finalText(messages);
  } catch (error) {
    // During delivery recovery the code outcome is decided: a transcript read failure must not turn it into a blocked
    // run.
    if (active.phase !== "delivering") {
      await block(d, active, `could not read the session transcript: ${errorMessage(error)}`);
      return;
    }
    d.log({
      level: "warn",
      msg: "could not read the transcript during delivery recovery",
      repo: active.repo,
      thread: active.thread,
      error: errorMessage(error),
    });
  }
  const idleError = messages ? lastIdleError(messages) : null;
  if (messages && active.phase !== "triaging") d.review.setReview(active, reviewState(messages));
  const usage = sessionUsage(info);
  // a step put off (a retry) ends the same turn again: said once per run and session
  if (d.finished.first(`${active.run_id}:${active.session_id}`)) {
    d.log({
      level: "info",
      msg: "session finished",
      repo: active.repo,
      thread: active.thread,
      phase: active.phase,
      session_id: active.session_id,
      outcome: info.outcome ?? null,
      cost_usd: usage.costUSD,
      tokens: { input: usage.input, output: usage.output },
      idle_error: idleError,
    });
  }

  // A turn interrupted at the review limit ends as `interrupted`; what the lead had done is delivered (or blocked) like
  // any other turn.
  const cutShort = info.outcome === "interrupted" && active.review_limit?.stopped === true;
  if (info.outcome !== "succeeded" && !cutShort) {
    await block(d, active, `session ${info.outcome ?? undefined}${idleError ? `: ${idleError}` : ""}`);
    return;
  }
  if (cutShort && !text) text = REVIEW_LIMIT_NO_SUMMARY;
  if (messages && active.phase !== "triaging") d.review.reconcileReviewLimit(active);

  const handler = FINISH[active.phase] as FinishHandler | undefined;
  if (!handler) {
    await block(d, active, `unexpected run phase: ${active.phase}`);
    return;
  }
  await handler(d, active, info, text);
}

type FinishHandler = (d: Deps, run: ActiveRun, info: Session, text: string) => Promise<void>;

const FINISH: Record<RunPhase, FinishHandler> = {
  triaging: finishTriage,
  // the planning run's delivery: its own target (`plan-deliver.ts`), chosen in `finishDelivery`
  planning: finishDelivery,
  building: finishDelivery,
  correcting: finishDelivery,
  delivering: finishDelivery,
  waiting: async () => {},
};

export async function handleClosedIssue(d: Deps, active: ActiveRun): Promise<void> {
  if (active.session_id && active.session_id !== "pending") {
    await safeInterrupt(d, active);
  }
  d.log({
    level: "warn",
    msg: "thread closed; stopping",
    ...ledgerKeys(active),
    phase: active.phase,
  });
  // its explorer stopped
  await noteClosed(d, active);
  await setState(d, active, "done", "done", { from: "working", run_id: active.run_id });
  dropThread(d, active, { verdict: true });
  d.state.save();
  await d.trails.drainTrail(active);
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "thread_closed",
    phase: active.phase,
    change: active.change,
  });
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_finished",
    verdict: "thread-closed",
    change: active.change,
  });
  await endRun(d, active);
}

export async function handleTerminalPull(d: Deps, slug: string, at: ThreadRef, pull: TerminalPull): Promise<void> {
  const previous = recordOf(d, at)?.completed;
  if (previous?.change === pull.id && previous.commented !== false) {
    if (followed(recordOf(d, at))) {
      dropThread(d, at, { verdict: true });
      d.state.save();
    }
    return;
  }

  const state = pull.state.toUpperCase() === "MERGED" ? "merged" : "closed";
  // the change ended: the thread leaves review (its source clears a run's mark too), done when merged, else blocked;
  // one that waited or was paused (a plan at its approval) leaves that state, so its mark goes; nothing is posted: the
  // source shows the merge or the close itself
  const own = recordOf(d, at)?.state;
  const from = own === "waiting" || own === "paused" ? own : "review";
  await setState(d, at, state === "merged" ? "merged" : "closed", state === "merged" ? "done" : "blocked", { from });

  const first = !previous || previous.change !== pull.id;
  noteCompleted(d, at, {
    state,
    change: pull.id,
    // another change's end is timed now: a close after a retry is the block's, not the first close
    at: first ? nowIso() : previous.at,
    commented: true,
  });
  dropThread(d, at, { verdict: true });
  d.state.save();
  if (first || previous?.commented === false) {
    d.ledger.appendEvent({
      run_id: RECONCILE_RUN_ID,
      source: at.source,
      thread: at.thread,
      repo: slug,
      stage: "change_ended",
      status: state,
      change: pull.id,
    });
  }
  d.log({
    level: "info",
    msg: "reconciled an ended change",
    repo: slug,
    thread: at.thread,
    change: pull.id,
    status: state,
  });
}

/**
 * The thread a change was for: the one that recorded it, else the host's word (a thread of the repo host's own
 * source). With no such source the change is left, said once: never sent to another source.
 */
function changeThread(d: Deps, pull: Change, repo: string): ThreadRef | null {
  const bound = d.bound();
  for (const source of bound.sources) {
    const recorded = threadOfChange(d, source, { id: pull.id, head: pull.head, repo });
    if (recorded) return recorded;
  }
  if (!pull.thread) return null;
  const own = hostSource(bound);
  if (own !== null) return { source: own, thread: pull.thread };
  if (d.discovery.left.first(pull.id)) {
    d.log({ level: "info", msg: "a change the core never recorded is left: no event source is the repo host's", change: pull.id, thread: pull.thread });
  }
  return null;
}

/** The mark's margin: the host's `updated_at` and the clock it compares `since` with may disagree by this much. */
const CHANGES_MARGIN_MS = 5 * 60_000;

/**
 * The agent's changes that ended since the core last looked, each announced on its thread once. Reads the changes
 * updated since the repository's mark less `CHANGES_MARGIN_MS` (with no mark yet, the last `COMPLETED_KEEP_DAYS`: an
 * older ended change would be forgotten at once); the mark is held at the oldest change left for a later pass, so
 * nothing is missed. A followed thread ends at one of its recorded changes; a merged change of an unfollowed plain
 * thread is recorded `completed`, so routing still knows it merged. Answers the threads this pass saw merged: a
 * followed thread's at its verdict, an unfollowed plain thread's at any merged change of it.
 */
export async function reconcileTerminalPulls(d: Deps, repo: RepoConfig): Promise<Set<string>> {
  const merged = new Set<string>();
  const mark = d.state.data.changes_seen?.[repo.slug];
  const from = mark === undefined ? d.now() - COMPLETED_KEEP_DAYS * 86_400_000 : Date.parse(mark) - CHANGES_MARGIN_MS;
  const since = new Date(from).toISOString();
  let pulls: Change[];
  try {
    pulls = (await d.host.changes({ slug: repo.slug, state: "all", since })).changes;
  } catch (error) {
    if (d.backoff.noteHostFailure("change reconciliation", error)) return merged;
    d.log({
      level: "warn",
      msg: "could not list the repo host's changes",
      repo: repo.slug,
      error: errorMessage(error),
    });
    return merged;
  }

  const seen = new Mark();
  let remembered = false;
  let noted = false;
  for (const pull of pulls) {
    seen.read(pull);
    // A fork's branch can carry any name; only the agent's own branches count.
    if (pull.cross_repository === true) continue;
    const at = changeThread(d, pull, repo.slug);
    if (at === null) continue;
    const pullState = pull.state === "merged" ? "MERGED" : pull.state === "closed" ? "CLOSED" : "";
    if (pullState !== "MERGED" && pullState !== "CLOSED") continue;
    const record = recordOf(d, at);
    const follows = followed(record);
    // one end rule for a followed thread, plain or a project's: its end is one of its recorded changes, and it is
    // merged at its verdict (a project's when every change of its task is). An unfollowed thread keeps its layout's.
    const byChanges = follows || record?.project !== undefined;
    if (pullState === "MERGED" && !byChanges) merged.add(threadKey(at));

    if (d.store.forThread(at.source, at.thread)) {
      // a recorded change's end is noted while the run goes on; the pull is held for the verdict after the run
      if (byChanges && noteHeldEnd(d, at, repo.slug, pull, pullState)) noted = true;
      seen.hold(pull);
      continue;
    }
    const completed = record?.completed;
    const matchesCompleted = completed?.change === pull.id;
    if (matchesCompleted && completed.commented !== false) continue;
    if (byChanges) {
      const step = await reconcileRecordedEnd(d, repo.slug, at, { pull, state: pullState, pulls, follows });
      if (step.noted) noted = true;
      if (step.merged) merged.add(threadKey(at));
      if (step.hold) seen.hold(pull);
      continue;
    }
    // an unfollowed plain thread: a merged change is remembered as its end; a failed comment is announced again
    if (!matchesCompleted) {
      if (pullState === "MERGED" && rememberMerged(d, at, pull)) remembered = true;
      continue;
    }

    await handleTerminalPull(d, repo.slug, at, { id: pull.id, ...(pull.number !== undefined ? { number: pull.number } : {}), url: pull.url, state: pullState });
    if (recordOf(d, at)?.completed?.commented === false) seen.hold(pull);
  }
  const next = seen.next(mark);
  const moved = next !== undefined && next !== mark;
  if (moved) d.state.data.changes_seen = { ...d.state.data.changes_seen, [repo.slug]: next };
  if (moved || remembered || noted) d.state.save();
  return merged;
}

interface RecordedStep {
  /** A recorded change's end was noted (the state to save). */
  noted: boolean;
  /** The verdict: every change merged. */
  merged: boolean;
  /** Left for a later pass. */
  hold: boolean;
}

/**
 * A followed thread's ended change, any layout, or an unfollowed project's. Followed: its end noted when it is one of
 * its recorded changes (else skipped), and the verdict once every change ended. An unfollowed project's, after the
 * verdict: its comment again when it failed; a member's end is never remembered over it.
 */
async function reconcileRecordedEnd(
  d: Deps,
  slug: string,
  at: ThreadRef,
  ended: { pull: Change; state: "MERGED" | "CLOSED"; pulls: readonly Change[]; follows: boolean },
): Promise<RecordedStep> {
  const none: RecordedStep = { noted: false, merged: false, hold: false };
  const failed = (): boolean => recordOf(d, at)?.completed?.commented === false;
  if (!ended.follows) {
    const completed = recordOf(d, at)?.completed;
    if (completed?.commented !== false) return none;
    const again = await verdictPull(d, at, ended.pull, completed);
    if (again === null) return { ...none, hold: true };
    await handleTerminalPull(d, slug, at, again);
    return { ...none, hold: failed() };
  }
  const end = await projectEnd(d, at, slug, ended.pull, ended.state, ended.pulls);
  if (end.kind === "skip") return none;
  if (end.kind === "wait") return { noted: end.noted, merged: false, hold: end.retry };
  await handleTerminalPull(d, end.repo, at, end.pull);
  return { noted: end.noted, merged: end.merged, hold: failed() };
}

/** A merged change of a thread the core holds nothing for: kept as ended, unless older than it keeps. */
function rememberMerged(d: Deps, at: ThreadRef, pull: Change): boolean {
  const ended = Date.parse(pull.updated_at ?? "");
  const when = Number.isFinite(ended) ? (pull.updated_at as string) : nowIso();
  if (d.now() - Date.parse(when) > COMPLETED_KEEP_DAYS * 86_400_000) return false;
  noteCompleted(d, at, { state: "merged", change: pull.id, at: when });
  return true;
}

/**
 * A reconcile's new mark: the newest `updated_at` it read, but no newer than the oldest change it left for a later
 * pass; one left with no `updated_at` keeps the old mark.
 */
class Mark {
  private newest: { at: number; text: string } | undefined;
  private held: { at: number; text: string } | undefined;
  private stuck = false;

  read(change: Change): void {
    const at = Date.parse(change.updated_at ?? "");
    if (Number.isFinite(at) && (this.newest === undefined || at > this.newest.at)) this.newest = { at, text: change.updated_at as string };
  }

  hold(change: Change): void {
    const at = Date.parse(change.updated_at ?? "");
    if (!Number.isFinite(at)) this.stuck = true;
    else if (this.held === undefined || at < this.held.at) this.held = { at, text: change.updated_at as string };
  }

  next(mark: string | undefined): string | undefined {
    if (this.stuck || this.newest === undefined) return mark;
    return this.held !== undefined && this.held.at < this.newest.at ? this.held.text : this.newest.text;
  }
}
