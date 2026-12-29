/** A correction: a mention on agentd's change runs the lead again on its branch, with the feedback. */
import { buildCorrectionPrompt } from "../run/build.js";
import type { Feedback, ThreadComment } from "../feedback.js";
import { baseModelStrings, type RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { ThreadView } from "../run/prompts.js";
import { errorMessage, redact, truncate } from "../util.js";
import { MAX_TRIGGER_MESSAGE, type Incoming, threadContext, ledgerKeys, refNumber, wordsOf } from "./items.js";
import { models, workspaceOfRun, endRun, repoFor, secrets, safeInterrupt } from "./context.js";
import { startEvent } from "../task.js";
import { noteChange, noteMemberChange, noteRepoStarted, recordOf, setState, threadOfChange, type ThreadRef } from "./threads.js";
import { changesOf } from "../state-changes.js";
import type { Deps } from "./deps.js";
import type { ThreadStart } from "./triage.js";
import { block } from "./outcome.js";
import { memberOutOfReachText, runOutOfReach } from "./reach.js";
import { keptOnBranch, prepareRun, projectContextOf, runTimeoutMs } from "./project-run.js";
import { claimKeys, claimOf, threadUnitOf, type ThreadUnit } from "./thread-unit.js";
import { unitLedgerKeys, unitOfRun } from "../units.js";
import { correctionNamesAreas, othersOf, pullAreas, schedule } from "./schedule.js";
import { beginTurn } from "./session.js";
import { startedOn } from "./harnesses.js";
import { noteTaskHarness } from "./runharness.js";
import { enterWaiting } from "./waiting.js";
import { decisionsSection } from "./decisions.js";
import { RESUMED_NOTE } from "./cancelwords.js";
import { NEUTRAL_WORDS, type Words } from "../words.js";
import { KeptWorkError } from "../run/unit-workspace.js";
import { WorkspaceError } from "../workspace.js";

/** The open change agentd made for a thread: the repo host's id, its number when it has one, its link and branches. */
export interface AgentChange {
  id: string;
  number?: number;
  url: string;
  headRefName: string;
  baseRefName?: string;
  /** A project's: the change's repository, when not the mention's. */
  repo?: string;
}

/** The change as a correction's texts name it: `#N`, else its id. */
const changeText = (pull: Pick<AgentChange, "id" | "number">): string => (pull.number !== undefined ? `#${pull.number}` : pull.id);

export async function startCorrection(
  d: Deps,
  mentioned: RepoConfig,
  pull: AgentChange,
  start: Omit<ThreadStart, "title" | "url">,
  feedback: Feedback[],
  trigger: RunTrigger,
  /** A paused correction's resume: prepared from its kept work, its first session opened from its handoff. */
  resume?: (active: ActiveRun) => Promise<void>,
): Promise<"started" | "retry" | "blocked"> {
  // the thread's unit as its claim recorded it: a plain thread stays plain, a project's keeps its project
  const unit = threadUnitOf(d, start, mentioned.slug);
  const repo = runRepoOf(d, mentioned, start, unit);
  const branch = pull.headRefName;
  // a sibling's change has its own base; the run's is its repository's
  const own = (pull.repo === undefined || pull.repo === repo.slug) && repo.slug === mentioned.slug;
  const base = own ? pull.baseRefName?.trim() || repo.base : repo.base;
  const now = d.now();
  const runID = d.ledger.newRunID();

  let detail: ThreadView;
  try {
    detail = await threadContext(d, start);
  } catch (error) {
    d.log({
      level: "warn",
      msg: "could not read the thread for the correction; the feedback remains pending",
      repo: repo.slug,
      thread: start.thread,
      change: pull.id,
      error: errorMessage(error),
    });
    return "retry";
  }

  let diff = "";
  try {
    diff = (await d.host.diff({ id: pull.id })).diff;
  } catch (error) {
    // The diff is context: do not lose the correction over a failed diff read.
    d.log({
      level: "warn",
      msg: "could not fetch the change's diff",
      repo: repo.slug,
      thread: start.thread,
      change: pull.id,
      error: errorMessage(error),
    });
  }

  const stage = recordOf(d, start)?.plan?.stage;
  const number = start.number ?? (detail.number || undefined);
  // the thread's unit: a nested unit's correction holds its project's slot, with the members it claims
  const keys = claimKeys(claimOf(d, { source: start.source, thread: start.thread, repo: repo.slug }, unit));
  const active: ActiveRun = {
    run_id: runID,
    source: start.source,
    thread: start.thread,
    repo: repo.slug,
    ...(number !== undefined ? { number } : {}),
    title: detail.title,
    phase: "correcting",
    session_id: "pending",
    ...startedOn(d, trigger),
    branch,
    base,
    change: pull.id,
    ...(pull.number !== undefined ? { change_number: pull.number } : {}),
    ...(pull.url ? { change_url: pull.url } : {}),
    started_at: new Date(now).toISOString(),
    timeout_at: new Date(now + runTimeoutMs(d, { repo: repo.slug, ...keys }, repo)).toISOString(),
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 0,
    correction: true,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: false,
    slot: d.store.freeSlot(unitOfRun(d.config, { repo: repo.slug, ...keys })) ?? 0,
    ...keys,
    trigger,
    left: { state: recordOf(d, start)?.state ?? "idle", ...(stage !== undefined ? { stage } : {}) },
  };

  noteRepoStarted(d, repo.slug);
  d.store.save(active);
  noteTaskHarness(d, active);

  d.log({
    level: "info",
    msg: "claiming correction",
    run_id: runID,
    repo: repo.slug,
    thread: start.thread,
    change: pull.id,
    branch,
  });
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_started",
    title: detail.title,
    branch,
    base,
    ...unitLedgerKeys(d.config, active),
    ...(active.harness ? { harness: active.harness } : {}),
    ...(detail.url ? { thread_url: detail.url } : {}),
    change: pull.id,
    correction: true,
    trigger: { ...(trigger.kind ? { kind: trigger.kind, ...(trigger.via ? { via: trigger.via } : {}) } : {}), ...(trigger.ref !== undefined ? { ref: trigger.ref } : {}), ...(trigger.location !== undefined ? { location: trigger.location } : {}), author: trigger.author, ...(trigger.override ? { override: trigger.override } : {}) },
  });

  // The pull request's files are the correction's areas; beside another run past its triage, they decide. A resume
  // decides nothing, as a resumed build skips its triage.
  if (resume === undefined && correctionNamesAreas(d, active)) {
    active.areas = await pullAreas(d, repo.slug, base, branch);
    d.store.save(active);
    if (othersOf(d, active).length > 0) {
      const decision = await schedule(d, active);
      if (decision.decision === "wait") {
        await enterWaiting(d, active, decision, { correction: { change: pull.id, ...(pull.number !== undefined ? { change_number: pull.number } : {}), feedback } });
        return "started";
      }
    }
  }
  return beginCorrection(d, active, repo, pull, detail, diff, feedback, false, resume);
}

/**
 * `resumed`: the correction waited (its request was settled when it began to wait), so a failure blocks it instead of
 * leaving the feedback pending. `blocked`: a project's member out of reach blocked it as it began (the request settles).
 * `resume`: a paused correction's (`startCorrection`).
 */
export async function beginCorrection(
  d: Deps,
  active: ActiveRun,
  repo: RepoConfig,
  pull: AgentChange,
  detail: ThreadView,
  diff: string,
  feedback: Feedback[],
  resumed: boolean,
  resume?: (active: ActiveRun) => Promise<void>,
): Promise<"started" | "retry" | "blocked"> {
  const branch = pull.headRefName;
  const base = pull.baseRefName?.trim() || repo.base;
  const runID = active.run_id;
  let sessionID: string | null = null;
  const continues = keptOnBranch(d, active).length > 0;
  try {
    const workspace = workspaceOfRun(d, active);
    // a project's member's open change the record lacks recorded first
    await noteOpenMembers(d, active);
    // a project's member the box cannot reach: the correction does not start, nothing fetched or pushed
    const out = await runOutOfReach(d, active, recordOf(d, active)?.state);
    if (out !== null) {
      await block(d, active, memberOutOfReachText(out));
      return "blocked";
    }
    // a member whose change has the branch at its head, every other at its base; a stopped run's kept work as it was kept
    await prepareRun(d, active, { correction: true });
    if (resume) {
      noteCorrected(d, active, pull);
      await resume(active);
      return "started";
    }
    const project = projectContextOf(d, active);

    const session = await beginTurn(d, active, {
      phase: "correcting",
      agent: "lead",
      directory: workspace,
      title: `abox correction ${active.thread} ${changeText(pull)}`,
      model: models(d, active).lead,
      timeoutMs: runTimeoutMs(d, active, repo),
      builders: true,
      rotates: true,
      steers: true,
      prompt: () => {
        const text = buildCorrectionPrompt({
          issue: detail,
          repo,
          branch,
          base,
          pr: pull.number ?? pull.id,
          diff,
          feedback,
          words: wordsOf(d, active.source),
          protected: d.health.host?.protected ?? [],
          slot: active.slot ?? 0,
          builders: active.builders ?? 1,
          decisions: decisionsSection(d, active),
          ...(project ? { project } : {}),
        });
        return keptOnBranch(d, active).length > 0 ? `${text}\n\n${RESUMED_NOTE}` : text;
      },
      created: (created) => {
        sessionID = created.id;
      },
      queued: () => noteCorrected(d, active, pull),
      // a correction takes nothing away: its change stays in review while it works
      saved: async () => {
        await setState(d, active, resume ? "resume" : startEvent(recordOf(d, active)?.state ?? "idle", "correct"), "working", { from: null, run_id: runID });
      },
      ledger: (id) => ({
        ...ledgerKeys(active),
        stage: "correction_started",
        session: id,
        change: pull.id,
        branch,
        model: baseModelStrings(models(d, active)).lead,
        ...(active.builders ? { builders: active.builders } : {}),
        comments: feedback.map((comment) => ({
          id: comment.id,
          source: comment.source,
          author: comment.author,
        })),
      }),
    });
    d.log({
      level: "info",
      msg: "correction session admitted",
      repo: repo.slug,
      thread: active.thread,
      change: pull.id,
      session_id: session.id,
      comments: feedback.length,
    });
    return "started";
  } catch (error) {
    if (sessionID) await safeInterrupt(d, { ...active, session_id: sessionID });
    d.backoff.noteHostFailure("correction start", error);
    d.log({
      level: "warn",
      msg: "could not start the correction; the feedback remains pending",
      repo: repo.slug,
      thread: active.thread,
      change: pull.id,
      error: errorMessage(error),
    });
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "correction_start_failed",
      change: pull.id,
      error: redact(errorMessage(error), secrets(d)),
    });
    if (resumed) {
      await block(d, active, `could not start the correction: ${errorMessage(error)}`);
      return "started";
    }
    // kept work that cannot continue (its branch moved on, or is gone) fails every time: said once, never tried again
    if (error instanceof KeptWorkError || (continues && error instanceof WorkspaceError && !error.transient)) {
      await block(d, active, `could not start the correction: ${errorMessage(error)}`);
      return "blocked";
    }
    await endRun(d, active);
    return "retry";
  }
}

/**
 * The thread's open change (`threadOfChange`). A fork's, named alike, is not agentd's. A project's thread: the
 * mention's repository first (the change it came on), then the origin's, then every other member with a recorded change
 * still open; `repo` names the change's repository.
 */
export async function findAgentPull(d: Deps, repo: RepoConfig, at: ThreadRef): Promise<AgentChange | null> {
  const record = recordOf(d, at);
  const slugs = [repo.slug];
  if (record?.project !== undefined) {
    for (const slug of [record.repo, ...changesOf(record).filter((entry) => entry.change !== undefined && entry.ended === undefined).map((entry) => entry.repo)]) {
      if (slug !== undefined && !slugs.includes(slug)) slugs.push(slug);
    }
  }
  for (const slug of slugs) {
    const { changes } = await d.host.changes({ slug });
    const change = changes.find((entry) => {
      if (entry.cross_repository === true || entry.state !== "open") return false;
      const of = threadOfChange(d, at.source, { ...entry, repo: slug });
      return of !== null && of.source === at.source && of.thread === at.thread;
    });
    if (!change) continue;
    return {
      id: change.id,
      ...(change.number !== undefined ? { number: change.number } : {}),
      url: change.url,
      headRefName: change.head,
      ...(change.base ? { baseRefName: change.base } : {}),
      ...(slug !== repo.slug ? { repo: slug } : {}),
    };
  }
  return null;
}

export async function reviewThread(d: Deps, incoming: Incoming): Promise<ThreadComment[] | "retry"> {
  const { comment } = incoming;
  if (!comment.location) return [];
  try {
    // an inline comment's thread is the change it is on
    const feedback = await d.host.feedback({ id: incoming.item.thread, before: incoming.item.id });
    const earlier = feedback.found
      ? feedback.comments.map((entry) => ({ author: entry.author, createdAt: entry.at, body: entry.body }))
      : null;
    if (earlier === null) {
      d.log({
        level: "warn",
        msg: "the review thread did not include the mention (past the page cap, or deleted); continuing without it",
        repo: comment.repo,
        change: incoming.item.thread,
        comment: comment.ref,
      });
      return [];
    }
    d.log({
      level: "info",
      msg: "read the review thread",
      repo: comment.repo,
      change: incoming.item.thread,
      comment: comment.ref,
      earlier: earlier.length,
    });
    return earlier;
  } catch (error) {
    if (d.backoff.noteHostFailure("review thread", error)) return "retry";
    d.log({
      level: "warn",
      msg: "could not read the review thread; continuing without it",
      repo: comment.repo,
      change: incoming.item.thread,
      comment: comment.ref,
      error: errorMessage(error),
    });
    return [];
  }
}

export function feedbackFor(
  incoming: Incoming,
  thread: ResolvedThread,
  earlier: readonly ThreadComment[] = [],
  w: Words = NEUTRAL_WORDS,
): Feedback {
  const { comment } = incoming;
  return {
    id: refNumber(comment.ref),
    source: comment.location ? "inline" : thread.subject !== "thread" ? "change" : "thread",
    author: comment.person.name,
    body: truncate(
      incoming.message.trim() ||
        `(no message: check the ${w.change} against the ${w.thread} and fix what is missing)`,
      MAX_TRIGGER_MESSAGE,
    ),
    createdAt: comment.at,
    ...(comment.location ? { path: comment.location.path } : {}),
    ...(comment.location?.line ? { line: comment.location.line } : {}),
    ...(earlier.length > 0 ? { thread: [...earlier] } : {}),
  };
}

/**
 * A project task's correction runs in its origin's repository (the thread's record), whichever member's change the
 * mention came on; a plain thread's, in the mention's.
 */
function runRepoOf(d: Deps, mentioned: RepoConfig, at: ThreadRef, unit: ThreadUnit): RepoConfig {
  const origin = unit.kind === "project" ? recordOf(d, at)?.repo : undefined;
  if (origin === undefined || origin === mentioned.slug) return mentioned;
  return repoFor(d, origin) ?? mentioned;
}

/** The correction's change on the thread: a project's as its member's (`noteMemberChange`), once; else the thread's. */
function noteCorrected(d: Deps, active: ActiveRun, pull: AgentChange): void {
  if (active.project === undefined) {
    noteChange(d, active, pull.id, active.branch);
    return;
  }
  if (changesOf(recordOf(d, active) ?? {}).some((entry) => entry.change === pull.id)) return;
  noteMemberChange(d, { ...active, project: active.project }, { repo: pull.repo ?? active.repo, branch: active.branch, change: pull.id });
}

/**
 * A correction's start: each member's open change on the task's branch is read, and one the thread's record lacks is
 * recorded before the prepare, so the member is prepared at the branch's head, pushed to as an existing change and
 * routed as the task's. A nested unit's only: a flat unit's one change is the correction's own. A member whose record
 * holds a change already is left as it is (an ended one keeps its end). A host failure throws: the correction's start
 * fails as a whole and retries, so no member is prepared at its base by mistake.
 */
async function noteOpenMembers(d: Deps, active: ActiveRun): Promise<void> {
  const unit = unitOfRun(d.config, active);
  if (unit.layout === "flat") return;
  let noted = false;
  for (const member of unit.members) {
    const slug = member.repo.slug;
    const { changes } = await d.host.changes({ slug, head: active.branch });
    const open = changes.find((change) => change.cross_repository !== true && change.state === "open");
    if (open === undefined) continue;
    const known = changesOf(recordOf(d, active) ?? {}).find((entry) => entry.repo === slug && entry.change !== undefined);
    if (known !== undefined) continue;
    noteMemberChange(d, { ...active, project: unit.name }, { repo: slug, branch: active.branch, change: open.id });
    d.log({ level: "info", msg: "a correction recorded a member's open change", repo: slug, thread: active.thread, change: open.id, branch: active.branch });
    noted = true;
  }
  if (noted) d.state.save();
}
