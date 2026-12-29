/**
 * The review loop seen from outside, and the review limit (`limits.max_fix_loops`), which steers the lead once and then
 * interrupts it.
 */
import type { Session } from "../contracts.js";
import { contextOf } from "../harness/neutral.js";
import type { RunCost } from "../budgets.js";
import { blockHead, classifyBlock, reviewLimitReason } from "../run/blockclass.js";
import { limitReached, NO_REVIEW, reviewCallsInFlight, reviewState, type ReviewState } from "../run/reviews.js";
import type { ActiveRun, RunStatus } from "../state.js";
import { errorMessage, nowIso } from "../util.js";
import { safeInterrupt } from "./context.js";
import { ledgerKeys } from "./items.js";
import type { Deps } from "./deps.js";
import { runtimeFor } from "./harnesses.js";

function reviewLimitSteer(rounds: number, reason: "rounds" | "repeated"): string {
  const why =
    reason === "repeated"
      ? "the reviewer sent back the same blocking findings twice in a row"
      : `the reviewer has reviewed ${rounds} times and still asks for changes`;
  return [
    `Review limit reached: ${why}.`,
    "Do not call the builder or the reviewer again.",
    "Finish now with your summary: say what is done, and list the findings that are still open.",
  ].join(" ");
}

const REVIEW_RECHECKS = 3;

export const REVIEW_LIMIT_NO_SUMMARY = "The review loop was stopped at the review limit before the lead wrote its summary.";

const MAX_STEER_FAILURES = 3;

export class ReviewTracker {
  private readonly deps: () => Deps;

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  private readonly reviewRead = new Map<string, { signature: string; recheck: number }>();

  /** Read only when the child sessions change; a failed read never affects the run. */
  async refreshReview(active: ActiveRun, info: Session, live: RunCost): Promise<void> {
    if (live.sessions.length < 2) return;
    const signature = live.signature ?? live.sessions.map((entry) => entry.id).join(",");
    const seen = this.reviewRead.get(active.run_id);
    const sameChildren = seen?.signature === signature;
    if (sameChildren && (seen?.recheck ?? 0) <= 0) return;
    try {
      const messages = await contextOf(runtimeFor(this.d, active), info.id);
      this.setReview(active, reviewState(messages));
      const inFlight = reviewCallsInFlight(messages) > 0;
      const recheck = !inFlight ? 0 : sameChildren ? Math.max(0, (seen?.recheck ?? 0) - 1) : REVIEW_RECHECKS;
      this.reviewRead.set(active.run_id, { signature, recheck });
      for (const runId of this.reviewRead.keys()) if (!this.d.store.get(runId)) this.reviewRead.delete(runId);
    } catch (error) {
      this.d.log({
        level: "warn",
        msg: "could not read the transcript for the review state",
        repo: active.repo,
        thread: active.thread,
        error: errorMessage(error),
      });
    }
  }

  /**
   * The verdict is the reviewer model's opinion and only paces the loop; the tests and the human merge stay the gates.
   * Delivery decides: a draft with a caveat when the checks pass, a `review-limit` block when they fail.
   */
  async enforceReviewLimit(active: ActiveRun): Promise<void> {
    const limit = this.d.config.limits.max_fix_loops;
    const review = active.review;
    const record = active.review_limit;

    if (!record) {
      if (!review || !limitReached(review, limit)) return;
      const reason = review.rounds >= limit ? "rounds" : "repeated";
      let told = true;
      try {
        await runtimeFor(this.d, active).prompt({ id: active.session_id, text: reviewLimitSteer(review.rounds, reason), first: false });
        delete active.review_steer_failures;
      } catch (error) {
        const failures = (active.review_steer_failures ?? 0) + 1;
        active.review_steer_failures = failures;
        told = false;
        this.d.state.save();
        this.d.log({
          level: "warn",
          msg: "could not steer the lead at the review limit",
          repo: active.repo,
          thread: active.thread,
          failures,
          error: errorMessage(error),
        });
        if (failures < MAX_STEER_FAILURES) return;
      }
      active.review_limit = {
        steered_at: nowIso(),
        rounds: review.rounds,
        children: this.d.costs.liveTree(active.run_id)?.sessions.length ?? 0,
        ticks: 0,
        reason,
        findings: review.blocking,
        ...(told ? {} : { stopped: true }),
      };
      this.d.state.save();
      if (!told) {
        this.d.ledger.appendEvent({
          ...ledgerKeys(active),
          stage: "review_limit",
          action: "interrupted",
          review_rounds: review.rounds,
          reason: "steer_failed",
        });
        await safeInterrupt(this.d, active);
        return;
      }
      this.d.log({
        level: "info",
        msg: "review limit reached; told the lead to stop reviewing",
        repo: active.repo,
        thread: active.thread,
        review_rounds: review.rounds,
        reason,
      });
      this.d.ledger.appendEvent({
        ...ledgerKeys(active),
        stage: "review_limit",
        action: "steered",
        review_rounds: review.rounds,
        reason,
      });
      return;
    }

    if (record.stopped) return;
    if (!review || !limitReached(review, limit)) {
      delete active.review_limit;
      this.d.state.save();
      this.d.log({ level: "info", msg: "review limit lifted; the reviewer no longer asks for changes", repo: active.repo, thread: active.thread });
      return;
    }
    record.ticks += 1;
    const children = this.d.costs.liveTree(active.run_id)?.sessions.length ?? 0;
    const wentOn = review.rounds > record.rounds || children > record.children;
    if (!wentOn && record.ticks < this.d.tuning.reviewSteerTicks) {
      this.d.state.save();
      return;
    }
    record.stopped = true;
    this.d.state.save();
    this.d.log({
      level: "warn",
      msg: "the lead did not stop reviewing; interrupting it",
      repo: active.repo,
      thread: active.thread,
      ticks: record.ticks,
      went_on: wentOn,
    });
    this.d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "review_limit",
      action: "interrupted",
      review_rounds: review.rounds,
      ticks: record.ticks,
    });
    await safeInterrupt(this.d, active);
  }

  /**
   * A lead that stopped on its own the very tick the limit became visible was never steered, but its result still says
   * so; a steer a later approval made moot is dropped.
   */
  reconcileReviewLimit(active: ActiveRun): void {
    const limit = this.d.config.limits.max_fix_loops;
    const review = active.review;
    const reached = review !== undefined && limitReached(review, limit);
    const record = active.review_limit;
    if (record && !reached) {
      delete active.review_limit;
      this.d.state.save();
      return;
    }
    if (!record && reached && review) {
      active.review_limit = {
        steered_at: nowIso(),
        rounds: review.rounds,
        children: this.d.costs.liveTree(active.run_id)?.sessions.length ?? 0,
        ticks: 0,
        reason: review.rounds >= limit ? "rounds" : "repeated",
        findings: review.blocking,
        reached: true,
      };
      this.d.state.save();
      this.d.log({
        level: "info",
        msg: "the lead ended its turn with the review limit reached",
        repo: active.repo,
        thread: active.thread,
        review_rounds: review.rounds,
      });
    }
  }

  withReviewLimit(active: ActiveRun, reason: string): string {
    const limit = active.review_limit;
    if (!limit) return reason;
    // a project's reason (its head names a member) keeps its own words: the review limit wraps a one-repository reason
    if (blockHead(reason).own !== reason) return reason;
    const kind = classifyBlock(reason);
    return kind === "tests" || kind === "setup" ? reviewLimitReason(limit.rounds, reason) : reason;
  }

  setReview(active: ActiveRun, review: ReviewState): void {
    const before = active.review ?? NO_REVIEW;
    if (JSON.stringify(before) === JSON.stringify(review)) return;
    // A transcript only grows: a read with fewer rounds (a windowed list) must not lower the record.
    if (review.rounds < before.rounds) {
      this.d.log({
        level: "warn",
        msg: "ignored a transcript with fewer review rounds than were already seen",
        repo: active.repo,
        thread: active.thread,
        seen: before.rounds,
        read: review.rounds,
      });
      return;
    }
    active.review = review;
    this.d.state.save();
    this.d.log({
      level: "info",
      msg: "review state",
      repo: active.repo,
      thread: active.thread,
      review_rounds: review.rounds,
      last_review_verdict: review.lastVerdict,
      repeated: review.repeated,
    });
  }

  reviewStatus(active: ActiveRun): Pick<RunStatus, "review_rounds" | "last_review_verdict"> {
    return {
      review_rounds: active.review?.rounds ?? 0,
      last_review_verdict: active.review?.lastVerdict ?? null,
    };
  }

  ledgerReview(active: ActiveRun): Record<string, unknown> {
    return {
      ...(active.review ? { review_rounds: active.review.rounds, last_review_verdict: active.review.lastVerdict } : {}),
      ...(active.review_limit
        ? { review_limit: active.review_limit.stopped ? "stopped" : active.review_limit.reached ? "reached" : "steered" }
        : {}),
    };
  }
}
