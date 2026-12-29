/**
 * The runs' context pass: whether each run's change or thread ended under it, read once for every run a tick polls
 * (`loop.ts`) and for each run at the start (`recovery.ts`). Each source is asked one `open` for its runs' threads
 * (`OPEN_CHUNK` at a time); the repo host is asked each run's change only when the pass is `due` (the discovery
 * cadence). A run whose source waits on its back-off, or the repo host on its, is not asked; a failure that backs off
 * is noted under the pass's scope, and what reads that provider is not asked again in the pass.
 */
import type { Change } from "../contracts.js";
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import { carryEnded } from "./budgetwait.js";
import { endRun, safeInterrupt } from "./context.js";
import { ledgerKeys, eventsOf, OPEN_CHUNK } from "./items.js";
import type { Deps } from "./deps.js";
import { handleClosedIssue, handleTerminalPull } from "./finish.js";
import { noteOtherMembers, projectEnd, recordedRepoOf, terminalPullOf, waitsForMembers, type ProjectEnd } from "./finish-project.js";
import { setState } from "./threads.js";

export interface RunContext {
  /** Its change as the repo host answered (null: it has none, the pass was not due, or the read failed). */
  change: Change | null;
  /** Its thread closed. */
  closed: boolean;
}

/** The answers by run id; a run its back-off kept from being asked has none. */
export async function checkContexts(d: Deps, runs: readonly ActiveRun[], due: boolean, scope: string): Promise<Map<string, RunContext>> {
  const answers = new Map<string, RunContext>();
  const asked = runs.filter((run) => !d.backoff.sourceWaits(run.source));
  for (const run of asked) answers.set(run.run_id, { change: null, closed: false });

  if (due) {
    for (const run of asked) {
      if (run.change === null || d.backoff.rateLimitActive()) continue;
      try {
        answers.get(run.run_id)!.change = await d.host.change({ id: run.change });
      } catch (error) {
        if (d.backoff.noteHostFailure(scope, error)) continue;
        d.log({
          level: "warn",
          msg: "could not read the active change's state",
          repo: run.repo,
          thread: run.thread,
          change: run.change,
          error: errorMessage(error),
        });
      }
    }
  }

  // a run whose change ended is stopped for that: its thread is not asked
  const bySource = new Map<string, ActiveRun[]>();
  for (const run of asked) {
    if (ended(answers.get(run.run_id)!.change)) continue;
    bySource.set(run.source, [...(bySource.get(run.source) ?? []), run]);
  }
  for (const [source, sourceRuns] of bySource) {
    if (d.backoff.sourceWaits(source)) continue;
    const threads = [...new Set(sourceRuns.map((run) => run.thread))];
    const closed = new Set<string>();
    try {
      for (let at = 0; at < threads.length; at += OPEN_CHUNK) {
        for (const thread of (await eventsOf(d, source).open({ threads: threads.slice(at, at + OPEN_CHUNK) })).closed) closed.add(thread);
      }
    } catch (error) {
      if (!d.backoff.noteHostFailure(scope, error)) {
        d.log({
          level: "warn",
          msg: "could not read the active threads' state",
          source,
          threads,
          error: errorMessage(error),
        });
      }
    }
    for (const run of sourceRuns) answers.get(run.run_id)!.closed = closed.has(run.thread);
  }
  return answers;
}

function ended(change: Change | null): boolean {
  return change?.state === "merged" || change?.state === "closed";
}

/** The pass's answer acted on: a run whose change ended, or whose thread closed, is stopped (true). */
export async function stopIfContextGone(d: Deps, active: ActiveRun, context: RunContext): Promise<boolean> {
  const pull = context.change;
  if (pull && ended(pull)) {
    const state = pull.state === "merged" ? "MERGED" : "CLOSED";
    const number = pull.number ?? active.change_number;
    await safeInterrupt(d, active);
    await changeEnded(d, active, number !== undefined ? { ...pull, number } : pull, state);
    await d.trails.drainTrail(active);
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "run_finished",
      verdict: state === "MERGED" ? "change-merged" : "change-closed",
      change: pull.id,
    });
    d.log({
      level: "warn",
      msg: "stopped a run whose change ended",
      repo: active.repo,
      thread: active.thread,
      change: pull.id,
      state,
    });
    // a phase whose draft was closed: a retry after it opens again goes on from what the run spent
    carryEnded(d, active);
    await endRun(d, active);
    return true;
  }
  // a project's issue closed by the origin's merge: the task waits for its other changes, and the run goes on
  if (context.closed && !waitsForMembers(d, active)) {
    await handleClosedIssue(d, active);
    return true;
  }
  return false;
}

/**
 * A run's own change ended. One its thread recorded goes by the recorded-changes rule: every other member's change is
 * read, then the verdict once every change ended (done when all merged, blocked when one closed unmerged), else the
 * thread waits in review. A change the thread never recorded is announced as it is. A merged verdict puts the thread in
 * the merged set, as discovery's pass does.
 */
async function changeEnded(d: Deps, active: ActiveRun, pull: Change, state: "MERGED" | "CLOSED"): Promise<void> {
  const repo = recordedRepoOf(d, active, pull.id);
  const end = repo === undefined ? undefined : await recordedEnd(d, active, repo, pull, state);
  if (end?.kind === "wait") {
    await setState(d, active, "deliver", "review", { from: "working" });
    d.state.save();
    return;
  }
  const verdict = end?.kind === "verdict" ? end : { repo: active.repo, pull: terminalPullOf(pull, state), merged: state === "MERGED" };
  await handleTerminalPull(d, verdict.repo, active, verdict.pull);
}

async function recordedEnd(d: Deps, active: ActiveRun, repo: string, pull: Change, state: "MERGED" | "CLOSED"): Promise<ProjectEnd> {
  await noteOtherMembers(d, active, pull.id);
  return projectEnd(d, active, repo, pull, state, [pull]);
}
