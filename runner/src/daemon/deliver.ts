/**
 * The end of a build's (`DRAFT`) or a correction's (`EXISTING`) turn over the run's unit: verify, deliver, reply,
 * state, ledger. A nested unit's record adds `members`, its reply lists them, its ledger pair adds `changes`.
 */
import { sessionUsage } from "../harness/neutral.js";
import type { Session } from "../contracts.js";
import { renderCorrectionComment, renderCorrectionSummary } from "../run/build.js";
import { changeLabel } from "../run/footer.js";
import { workKind, workOf } from "../run/work-words.js";
import { ledgerHighRisk, ledgerPaths } from "../budgets.js";
import type { RepoConfig } from "../config.js";
import type { LedgerEvent } from "../contracts.js";
import type { ActiveRun, DeliveryMember, DeliveryRecord } from "../state.js";
import { changesOf } from "../state-changes.js";
import { NO_CHANGES_REASON, noChangesReason } from "../run/blockclass.js";
import { renderDelivered } from "../run/comments.js";
import type { ThreadView } from "../run/prompts.js";
import { errorMessage, redact } from "../util.js";
import type { DeliveryResult } from "../run/verify.js";
import { endRun, repoFor, secrets, validationLine } from "./context.js";
import { ledgerKeys, threadContext, wordsOf } from "./items.js";
import { publicScope, renderContext } from "./links.js";
import type { Deps } from "./deps.js";
import { post } from "./post.js";
import { footerOf } from "./footer.js";
import { block, stopReason } from "./outcome.js";
import { cancelRun } from "./cancel.js";
import { runTimeoutMs } from "./project-run.js";
import { noteChanges, recordOf, setState, noteActive } from "./threads.js";
import { unitPass } from "./unit-pass.js";
import { correctWithSteers } from "./steerqueue.js";
import { planBlocked, planTarget } from "./plan-deliver.js";
import { phaseTarget } from "./phases.js";
import { guardedLine, guardedOf, holdForPush, pushAgain } from "./pushwait.js";

type Blocked = Extract<DeliveryResult, { status: "blocked" }>;
type Verified = Extract<DeliveryResult, { status: "delivered" | "answered" }>;

/** A saved outcome the completion can finish: its record, the change, its link (a draft's) and the repository. */
export interface Settled {
  record: DeliveryRecord;
  change: string;
  url: string;
  repo: RepoConfig | undefined;
}

export interface Target {
  word: string;
  notifications: string;
  /** The record's flag the reply sets (the one the target's record starts false). */
  commented: "thread_commented" | "change_commented";
  commentFailed: string;
  /** Why the run cannot deliver to this target at all, else null. */
  unready(d: Deps, active: ActiveRun): string | null;
  verify(d: Deps, active: ActiveRun, repo: RepoConfig, detail: ThreadView, info: Session, summary: string): Promise<DeliveryResult>;
  /** A retryable blocked delivery: what the ledger keeps of it. */
  pending(d: Deps, active: ActiveRun, reason: string): void;
  /** A blocked delivery: its ledger line, and the reason the run blocks with. */
  blocked(d: Deps, active: ActiveRun, result: Blocked, summary: string): Promise<string>;
  record(d: Deps, active: ActiveRun, result: Verified): DeliveryRecord;
  settled(d: Deps, active: ActiveRun): Settled | string;
  /** Out of the back-off: the thread's record names the change. */
  note(d: Deps, active: ActiveRun, settled: Settled): void;
  /**
   * The comment on the thread (its footer in it), `null` for none (a phase's, `phases.ts`). `summary`: the full
   * summary, posted on the change first. `onChange`: the full summary on the change whenever it can be reached there,
   * however the run was asked (a phase's).
   */
  reply(d: Deps, active: ActiveRun, settled: Settled, summary: string, onChange?: true): Promise<{ text: string | null; reply_to?: string; summary?: string }>;
  /** The delivery's ledger line and the run's last, written once. */
  ledger(d: Deps, active: ActiveRun, settled: Settled, info: Session): [LedgerEvent, LedgerEvent];
  done(d: Deps, active: ActiveRun, settled: Settled): void;
  /** The task's next state once delivered, when not review (a plan waits for approval: `plan-deliver.ts`). */
  end?(d: Deps, active: ActiveRun, settled: Settled): Promise<void>;
  /** Once the run ended (its slot free): a phase's next run (`phases.ts`). */
  after?(d: Deps, active: ActiveRun): Promise<void>;
}

/** The record's `members`: a nested unit's result names them (a flat unit's one member is the result itself). */
function withMembers(record: DeliveryRecord, result: Verified): DeliveryRecord {
  if (result.status !== "delivered" || !result.members) return record;
  const members: DeliveryMember[] = result.members.map((member) => ({
    repo: member.repo,
    change: member.change.id,
    change_url: member.change.url,
    ...(member.change.number !== undefined ? { change_number: member.change.number } : {}),
    validation: member.validation.map(validationLine),
    paths: ledgerPaths(member.paths).paths,
    high_risk: ledgerHighRisk(member.highRisk).high_risk,
    ...(member.opened ? { opened: true } : {}),
  }));
  return { ...record, members };
}

/** The ledger pair's `changes`: a record with `members` (a nested unit's) lists each, with its link; a flat unit's line is its own. */
function withChanges(record: DeliveryRecord, [delivery, finished]: [LedgerEvent, LedgerEvent]): [LedgerEvent, LedgerEvent] {
  if (!record.members) return [delivery, finished];
  const changes = record.members.map((member) => ({ repo: member.repo, change: member.change, ...(member.change_url ? { url: member.change_url } : {}) }));
  return [{ ...delivery, changes } as LedgerEvent, { ...finished, changes } as LedgerEvent];
}

/** Every change of the task, one line per repository: this delivery's with its link, an earlier one by its id. */
function taskChanges(d: Deps, active: ActiveRun, members: readonly DeliveryMember[]): string {
  const opened = members.filter((member) => member.opened).map((member) => member.repo);
  const lines = new Map<string, string>();
  for (const entry of changesOf(recordOf(d, active) ?? active)) if (entry.change !== undefined) lines.set(entry.repo, entry.change);
  for (const member of members) lines.set(member.repo, member.change_url || member.change);
  const list = [...lines].map(([repo, change]) => `- ${repo}: ${change}`);
  return [`This correction opened a draft change in ${opened.join(", ")}. The task's changes:`, ...list].join("\n");
}

function usageOf(d: Deps, active: ActiveRun, info: Session): Record<string, unknown> {
  // an approved push opened no session: the run that made the change holds the cost
  if (active.push) return { cost_usd: 0, tokens: { input: 0, output: 0 }, cost_total_usd: 0 };
  const usage = sessionUsage(info);
  return { cost_usd: usage.costUSD, tokens: { input: usage.input, output: usage.output }, ...d.costs.ledgerCost(active, info) };
}

/** A build: a new draft change, its link said on the thread. */
const DRAFT: Target = {
  word: "delivery",
  notifications: "delivery notifications",
  commented: "thread_commented",
  commentFailed: "could not comment the change's link; the run stays active for a retry",
  unready: () => null,
  verify: (d, active, repo, detail, info, summary) => unitPass(d, active, repo, detail, info, summary, false),
  pending(d, active, reason) {
    d.ledger.appendEvent({ ...ledgerKeys(active), stage: "delivery_pending", change: active.change, reason });
  },
  async blocked(d, active, result, summary) {
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "delivery",
      status: "blocked",
      reason: redact(result.reason, secrets(d)),
      validation: result.validation.map(validationLine),
    });
    return planBlocked(d, active, result) ?? (result.reason === NO_CHANGES_REASON
      ? noChangesReason(summary, (await publicScope(d, active.repo, active.project, active.members)).otherRepos)
      : d.review.withReviewLimit(active, result.reason));
  },
  record(_d, active, result) {
    if (result.status !== "delivered" || !result.change) throw new Error("a draft delivery without its change");
    const change = result.change;
    active.change = change.id;
    if (change.number !== undefined) active.change_number = change.number;
    return withMembers({
      status: "delivered",
      change: change.id,
      change_url: change.url,
      ...(change.number !== undefined ? { change_number: change.number } : {}),
      validation: result.validation.map(validationLine),
      ...ledgerHighRisk(result.highRisk),
      ...guardedOf(active, result),
      ...ledgerPaths(result.paths),
      ...(result.diff ? { diff: result.diff } : {}),
      thread_commented: false,
      change_commented: true,
      logged: false,
    }, result);
  },
  settled(_, active) {
    const record = active.delivery;
    if (!record || record.change === null || !record.change_url) return "the delivery record is incomplete";
    return { record, change: record.change, url: record.change_url, repo: undefined };
  },
  // the delivery's changes: a nested unit's members, a flat unit's one
  note(d, active, { record, change }) {
    if (noteChanges(d, active, active.branch, record.members ?? [{ repo: active.repo, change }])) d.state.save();
  },
  // a nested unit's lists every member's change
  async reply(d, active, { record, change, url }, summary) {
    // a project's every member's by its full id; one change as the footer names it (`#179`)
    const members = record.members?.map((member) => ({ id: member.change, url: member.change_url })) ?? [{ id: change, url }];
    const changes = members.length === 1 ? members.map((one) => ({ ...one, id: changeLabel(one.id, active.repo) })) : members;
    const text = renderDelivered(changes, summary, await renderContext(d, active));
    return { text: redact(`${text}\n\n${footerOf(d, active, { kind: "delivered" }, active)}`, secrets(d)) };
  },
  ledger(d, active, { record, change, url }, info) {
    return withChanges(record, [
      {
        ...ledgerKeys(active),
        stage: "delivery",
        status: "delivered",
        change,
        change_url: url,
        validation: record.validation,
        high_risk: record.high_risk,
        ...(record.high_risk_more ? { high_risk_more: record.high_risk_more } : {}),
        ...guardedLine(record),
        paths: record.paths,
        ...(record.paths_more ? { paths_more: record.paths_more } : {}),
        ...(record.diff ? { diff: record.diff } : {}),
        ...usageOf(d, active, info),
      },
      { ...ledgerKeys(active), stage: "run_finished", verdict: "delivered", change, ...usageOf(d, active, info) },
    ]);
  },
  done(d, active, { change, url }) {
    d.log({ level: "info", msg: "build delivered", repo: active.repo, thread: active.thread, change, url });
  },
};

/**
 * A correction: additive, the same branch pushed fast-forward, the change's body untouched, no second change. A lead's
 * answer without code changes is the outcome (`answered`).
 */
const EXISTING: Target = {
  word: "correction delivery",
  notifications: "correction notifications",
  commented: "change_commented",
  commentFailed: "could not comment the correction result; the run stays active for a retry",
  unready: (d, active) => (active.change === null ? `the correction has no ${wordsOf(d, undefined).change}` : null),
  verify: (d, active, repo, detail, info, summary) => unitPass(d, active, repo, detail, info, summary, true),
  // nothing was committed: the next tick delivers again (the push credential was missing)
  pending: () => {},
  async blocked(d, active, result) {
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "correction_delivery",
      status: "blocked",
      change: active.change,
      reason: redact(result.reason, secrets(d)),
      validation: result.validation.map(validationLine),
    });
    return d.review.withReviewLimit(active, result.reason);
  },
  record(_d, active, result) {
    return withMembers({
      status: result.status === "delivered" ? "delivered" : "answered",
      change: active.change,
      change_url: null,
      validation: result.validation.map(validationLine),
      ...ledgerHighRisk(result.highRisk),
      ...guardedOf(active, result),
      ...ledgerPaths(result.paths),
      ...(result.status === "delivered" && result.diff ? { diff: result.diff } : {}),
      thread_commented: true,
      change_commented: false,
      logged: false,
    }, result);
  },
  settled(d, active) {
    const repo = repoFor(d, active.repo);
    if (!repo) return `repository ${active.repo} is no longer configured`;
    const record = active.delivery;
    if (!record || active.change === null) return "the correction delivery record is incomplete";
    return { record, change: active.change, url: "", repo };
  },
  // the run's change was noted when the correction began; a nested unit's members' changes here
  note(d, active, { record }) {
    if (record.members && noteChanges(d, active, active.branch, record.members)) d.state.save();
  },
  async reply(d, active, { record }, summary, onChange) {
    // the trigger's target (a mention on the change, or the admin's retry: none, the thread itself)
    const replyTo = active.trigger?.reply_to;
    const context = await renderContext(d, active);
    const facts = {
      summary,
      changed: record.status === "delivered",
      validation: record.validation,
      highRisk: record.high_risk,
      ...(record.high_risk_more ? { highRiskMore: record.high_risk_more } : {}),
      ...(record.guarded ? { guarded: record.guarded } : {}),
      ...(record.approved_by ? { approvedBy: record.approved_by } : {}),
      context,
      modelKeys: secrets(d),
    };
    // asked on the thread: there at most 5 lines and the change's link, the full summary on the change
    const asked = onChange === true || (active.change !== active.thread && active.trigger?.on_change !== true);
    const change = active.change !== null && asked && !context.otherSource ? active.change : null;
    const fullOn = change === null ? {} : { fullOn: { id: changeLabel(change, active.repo), url: active.change_url ?? "" } };
    const text = renderCorrectionComment({ ...facts, ...fullOn });
    // a nested correction that opened a draft lists every change of the task
    const listed = record.members?.some((member) => member.opened) ? `${text}\n\n${taskChanges(d, active, record.members)}` : text;
    // a phase's footer names its phase
    const footer = footerOf(d, active, { kind: workKind(workOf(recordOf(d, active)?.plan, true)) }, active);
    return {
      text: `${listed}\n\n${footer}`,
      ...(replyTo !== undefined ? { reply_to: replyTo } : {}),
      ...(change !== null ? { summary: `${renderCorrectionSummary(facts)}\n\n${footer}` } : {}),
    };
  },
  ledger(d, active, { record, change }, info) {
    const delivered = record.status === "delivered";
    return withChanges(record, [
      {
        ...ledgerKeys(active),
        stage: "correction_delivery",
        status: delivered ? "delivered" : "answered",
        change,
        validation: record.validation,
        high_risk: record.high_risk,
        ...(record.high_risk_more ? { high_risk_more: record.high_risk_more } : {}),
        ...guardedLine(record),
        paths: record.paths,
        ...(record.paths_more ? { paths_more: record.paths_more } : {}),
        ...(record.diff ? { diff: record.diff } : {}),
        ...usageOf(d, active, info),
      },
      { ...ledgerKeys(active), stage: "run_finished", verdict: delivered ? "corrected" : "answered", change, ...usageOf(d, active, info) },
    ]);
  },
  done(d, active, { record, change }) {
    d.log({ level: "info", msg: "correction finished", repo: active.repo, thread: active.thread, change, branch: active.branch, status: record.status });
  },
};

/** A build's target or a correction's, over the run's unit (the unit decides what differs, in each target's step). */
function baseTarget(active: ActiveRun): Target {
  return active.correction ? EXISTING : DRAFT;
}

/** A plan's delivery is its own over either target (`plan-deliver.ts`), a phase's over a correction's. */
function targetOf(d: Deps, active: ActiveRun): Target {
  const base = baseTarget(active);
  return planTarget(d, active, base) ?? phaseTarget(d, active, base) ?? base;
}

export function stepWord(active: ActiveRun): string {
  if (active.phase === "triaging") return "triage verdict";
  const target = baseTarget(active);
  return active.delivery ? target.notifications : target.word;
}

/** Verify and deliver once (the record saved), then complete; waits on the source's back-off (the reply goes there). */
export async function finishDelivery(d: Deps, active: ActiveRun, info: Session, summary: string): Promise<void> {
  const target = targetOf(d, active);
  const repo = repoFor(d, active.repo);
  if (!repo) {
    await block(d, active, `repository ${active.repo} is no longer configured`);
    return;
  }

  // an approved push that failed keeps its change for another try
  const failed = (reason: string): Promise<void> => (active.push ? pushAgain(d, active, reason) : block(d, active, reason));
  if (!active.delivery) {
    if (d.backoff.sourceWaits(active.source)) {
      d.backoff.deferLog(target.word, active.source, { repo: active.repo, thread: active.thread });
      return;
    }
    const unready = target.unready(d, active);
    if (unready) {
      await failed(unready);
      return;
    }
    // the first attempt: the delivery has the session's timeout from here, its pending line is written once
    const first = active.phase !== "delivering";
    if (first) {
      active.phase = "delivering";
      // a project run's: the project's timeout (its unit's), each member's tests their own
      active.timeout_at = new Date(d.now() + runTimeoutMs(d, active, repo)).toISOString();
      d.state.save();
    }

    try {
      const detail = await threadContext(d, active);
      const result = await target.verify(d, active, repo, detail, info, summary);

      if (result.status === "stopped") {
        // a stop is a cancel: the run's work is kept for a retry
        await cancelRun(d, d.store.get(active.run_id) ?? active, stopReason(d.store.get(active.run_id) ?? active));
        return;
      }
      if (result.status === "blocked") {
        if (result.retryable) {
          const reason = redact(result.reason, secrets(d));
          if (overdue(d, active)) {
            await failed(`${target.word} did not complete within the session timeout (the work is on branch ${active.branch}): ${reason}`);
            return;
          }
          d.log({
            level: "warn",
            msg: `${target.word} is pending; the run stays active for a retry`,
            repo: active.repo,
            thread: active.thread,
            reason,
          });
          if (first) target.pending(d, active, reason);
          return;
        }
        await failed(await target.blocked(d, active, result, summary));
        return;
      }

      d.ledger.appendEvent({
        ...ledgerKeys(active),
        stage: "tests",
        status: result.validation.length > 0 ? "passed" : "skipped",
        validation: result.validation.map(validationLine),
      });
      if (result.status === "held") {
        await holdForPush(d, active, info, result, summary);
        return;
      }
      active.delivery = target.record(d, active, result);
      if (active.push) delete recordOf(d, active)?.push;
      d.state.save();
    } catch (error) {
      if (d.backoff.noteHostFailure(target.word, error)) {
        d.log({
          level: "warn",
          msg: `${target.word} is pending on ${d.backoff.backoffName(active.source)}; the run stays active`,
          repo: active.repo,
          thread: active.thread,
        });
        return;
      }
      await failed(`${target.word} failed: ${errorMessage(error)}`);
      return;
    }
  }

  await completeDelivery(d, active, info, summary, target);
}

/** A delivery still retrying past its timeout (set when it began). */
function overdue(d: Deps, active: ActiveRun): boolean {
  const timeout = Date.parse(active.timeout_at);
  return Number.isFinite(timeout) && d.now() > timeout;
}

/** Every step is idempotent. */
async function completeDelivery(d: Deps, active: ActiveRun, info: Session, summary: string, target: Target): Promise<void> {
  const settled = target.settled(d, active);
  if (typeof settled === "string") {
    await block(d, active, settled);
    return;
  }
  const { record, change } = settled;

  if (d.backoff.sourceWaits(active.source)) {
    d.backoff.deferLog(target.notifications, active.source, { repo: active.repo, thread: active.thread, change });
    return;
  }
  target.note(d, active, settled);

  if (!record[target.commented]) {
    // the delivery's own marker: the run's other notices (Waiting, ...) carry its footer, never this
    const marker = `<!-- abox-delivery:${active.run_id} -->`;
    try {
      const { text, reply_to, summary: full } = await target.reply(d, active, settled, summary);
      // the full summary on the change first, once: the thread's comment links it
      const kept = `<!-- abox-summary:${active.run_id} -->`;
      if (full !== undefined && active.change) await post(d, active, full, { kind: null, on: active.change, runId: active.run_id, once: kept, raise: true });
      // `once`: a comment with this marker already there (a restart after it was posted) is not posted again; a phase's
      // posts nothing on the thread (its end may post the delivery, `phases.ts`)
      if (text !== null) await post(d, active, text, { kind: null, ...(reply_to !== undefined ? { replyTo: reply_to } : {}), runId: active.run_id, once: marker, raise: true });
      // a change in review a person may answer: the thread's polling clock restarts (polling.ts)
      noteActive(d, active);
    } catch (error) {
      if (d.backoff.noteHostFailure(target.notifications, error)) return;
      // The code is already pushed: a failed notification blocks the run only past the session's timeout.
      if (overdue(d, active)) {
        await block(d, active, `could not post the ${target.word}'s result within the session timeout; the code is pushed (${settled.url || `branch ${active.branch} of ${change}`}): ${errorMessage(error)}`);
        return;
      }
      d.log({
        level: "warn",
        msg: target.commentFailed,
        repo: active.repo,
        thread: active.thread,
        change,
        error: errorMessage(error),
      });
      return;
    }
    record[target.commented] = true;
    active.delivery = record;
    d.state.save();
  }

  if (target.end) await target.end(d, active, settled);
  else {
    await setState(d, active, "deliver", "review", { from: "working", run_id: active.run_id });
  }

  if (!record.logged) {
    for (const event of target.ledger(d, active, settled, info)) d.ledger.appendEvent(event);
    record.logged = true;
    active.delivery = record;
    d.state.save();
  }

  target.done(d, active, settled);
  await endRun(d, active);
  // messages queued during the delivery start a correction with them, as a person's comment on review does
  if (target.after) await target.after(d, active);
  else if (!target.end) await correctWithSteers(d, active);
}
