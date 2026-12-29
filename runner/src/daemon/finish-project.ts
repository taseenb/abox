/**
 * A project task is done when its changes are. Between runs, each member change that ended gets its end on the thread's
 * record; once every recorded change has ended, the task's verdict: all merged, done; one closed unmerged, blocked (the
 * closed one is the change it names). Until then the thread waits, its issue closed or not (the origin's merge closes
 * it). During a run, the run's own change ending reads every other member's before the verdict. A followed plain thread
 * ends by the same rule over its one recorded change: a pull it never recorded is skipped between runs.
 */
import type { Change } from "../contracts.js";

import { changesOf } from "../state-changes.js";
import { errorMessage, nowIso } from "../util.js";
import type { Deps } from "./deps.js";
import { noteMemberEnded, recordOf, type ThreadRef } from "./threads.js";

/** A change agentd opened, merged or closed, as `handleTerminalPull` announces it. */
export interface TerminalPull {
  id: string;
  number?: number;
  url: string;
  state: string;
}

/**
 * What an ended member change makes of its project's thread. `skip`: not one of its recorded changes. `wait`: another
 * change is still open (or the closed one could not be read: the pass retries). `verdict`: the change to announce, in
 * `repo`, and whether every change merged.
 */
export type ProjectEnd =
  | { kind: "skip" }
  | { kind: "wait"; noted: boolean; retry: boolean }
  | { kind: "verdict"; noted: boolean; repo: string; pull: TerminalPull; merged: boolean };

export function terminalPullOf(pull: Change, state: "MERGED" | "CLOSED"): TerminalPull {
  return { id: pull.id, ...(pull.number !== undefined ? { number: pull.number } : {}), url: pull.url, state };
}

/**
 * A recorded change's end on the thread's record (its time the change's `updated_at`, else now); false when the record
 * does not hold the change or knew its end. The in-run poll notes it while a run holds the thread, its verdict left for
 * after the run.
 */
export function noteHeldEnd(d: Deps, at: ThreadRef, repo: string, pull: Change, state: "MERGED" | "CLOSED"): boolean {
  const ended = Date.parse(pull.updated_at ?? "");
  const when = Number.isFinite(ended) ? (pull.updated_at as string) : nowIso();
  return noteMemberEnded(d, at, repo, pull.id, { state: state === "MERGED" ? "merged" : "closed", at: when });
}

/**
 * The ended change `pull` (in `repo`, listed with `pulls`) of a followed thread `at`, any layout: its end noted, then
 * the verdict.
 */
export async function projectEnd(d: Deps, at: ThreadRef, repo: string, pull: Change, state: "MERGED" | "CLOSED", pulls: readonly Change[]): Promise<ProjectEnd> {
  const record = recordOf(d, at);
  if (record === undefined || !changesOf(record).some((member) => member.repo === repo && member.change === pull.id)) return { kind: "skip" };
  const noted = noteHeldEnd(d, at, repo, pull, state);

  const recorded = changesOf(record).filter((member) => member.change !== undefined);
  const open = recorded.filter((member) => member.ended === undefined);
  if (open.length > 0) {
    if (noted) {
      d.log({ level: "info", msg: "a project's change ended; its task waits for the others", repo, thread: at.thread, change: pull.id, status: state.toLowerCase(), waiting: open.map((member) => member.repo) });
    }
    return { kind: "wait", noted, retry: false };
  }
  const closed = recorded.find((member) => member.ended?.state === "closed");
  if (closed === undefined) return { kind: "verdict", noted, repo, pull: terminalPullOf(pull, state), merged: true };
  if (closed.repo === repo && closed.change === pull.id) return { kind: "verdict", noted, repo, pull: terminalPullOf(pull, "CLOSED"), merged: false };

  // the closed change ended before: read again for its number and link
  const id = closed.change as string;
  const listed = closed.repo === repo ? pulls.find((entry) => entry.id === id) : undefined;
  if (listed !== undefined) return { kind: "verdict", noted, repo: closed.repo, pull: terminalPullOf(listed, "CLOSED"), merged: false };
  try {
    const read = await d.host.change({ id });
    return { kind: "verdict", noted, repo: closed.repo, pull: terminalPullOf(read, "CLOSED"), merged: false };
  } catch (error) {
    if (!d.backoff.noteHostFailure("change reconciliation", error)) {
      d.log({ level: "warn", msg: "could not read a project's closed change; discovery will retry", repo: closed.repo, thread: at.thread, change: id, error: errorMessage(error) });
    }
    return { kind: "wait", noted, retry: true };
  }
}

/** The change a project's verdict named, read again to announce it once more (its comment failed); null when it cannot be read. */
export async function verdictPull(d: Deps, at: ThreadRef, pull: Change, completed: { change: string; state: "merged" | "closed" }): Promise<TerminalPull | null> {
  const state = completed.state === "merged" ? "MERGED" : "CLOSED";
  if (completed.change === pull.id) return terminalPullOf(pull, state);
  try {
    return terminalPullOf(await d.host.change({ id: completed.change }), state);
  } catch (error) {
    if (!d.backoff.noteHostFailure("change reconciliation", error)) {
      d.log({ level: "warn", msg: "could not read a project's ended change; discovery will retry", thread: at.thread, change: completed.change, error: errorMessage(error) });
    }
    return null;
  }
}

/** The thread is a project's with a recorded member change still open: it waits for it, its issue closed or not. */
export function waitsForMembers(d: Deps, at: ThreadRef): boolean {
  const record = recordOf(d, at);
  return record?.project !== undefined && changesOf(record).some((member) => member.change !== undefined && member.ended === undefined);
}

/** The repository in which the thread recorded the change `id`, any layout, or undefined. */
export function recordedRepoOf(d: Deps, at: ThreadRef, id: string): string | undefined {
  const record = recordOf(d, at);
  return record === undefined ? undefined : changesOf(record).find((member) => member.change === id)?.repo;
}

/**
 * The in-run poll over the other members: each recorded change still open but `except` is read, and its end noted. A
 * read that fails leaves the change open (the verdict waits, and discovery reads it again after the run).
 */
export async function noteOtherMembers(d: Deps, at: ThreadRef, except: string): Promise<void> {
  const record = recordOf(d, at);
  if (record === undefined) return;
  for (const member of changesOf(record)) {
    if (member.change === undefined || member.change === except || member.ended !== undefined) continue;
    try {
      const read = await d.host.change({ id: member.change });
      if (read.state !== "merged" && read.state !== "closed") continue;
      const ended = Date.parse(read.updated_at ?? "");
      noteMemberEnded(d, at, member.repo, member.change, { state: read.state, at: Number.isFinite(ended) ? (read.updated_at as string) : nowIso() });
    } catch (error) {
      if (!d.backoff.noteHostFailure("change reconciliation", error)) {
        d.log({ level: "warn", msg: "could not read a project member's change", repo: member.repo, thread: at.thread, change: member.change, error: errorMessage(error) });
      }
    }
  }
}

