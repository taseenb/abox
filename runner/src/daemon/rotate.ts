/**
 * Session rotation: at a lead's idle in a build or a correction, with an accepted handoff in the session past its point
 * (or asked for by the core), the run settles the subagents, stores the handoff, runs the checks, adds the session's
 * cost to the run's and opens the next lead session with the handoff. `poll.ts` only calls it.
 *
 * A restart in the middle reads the same handoff from the same idle session and resumes: the store and the subagents'
 * stop are marked on the run's `rotation`, and the cost is settled in the same save that moves the run to the new
 * session (`beginTurn`'s `ready`), so nothing is counted twice. Recovery's one line: a new session saved whose first
 * prompt never went (`resumeRotatedPrompt`) is prompted from the stored handoff, its tree never prepared again.
 */
import { checkHandoff } from "../../../contracts/agent-harness@1/handoff.js";
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import { settleRun } from "../budgets.js";
import { modelString } from "../config.js";
import type { Session } from "../contracts.js";
import { buildHandoffPrompt } from "../run/handoff-prompt.js";
import type { ActiveRun } from "../state.js";
import { errorMessage, nowIso } from "../util.js";
import { runChecksGate } from "./checksgate.js";
import { models, repoFor, secrets, workspaceOfRun } from "./context.js";
import type { Deps } from "./deps.js";
import { readHandoff, storeHandoff } from "./handoffs.js";
import { rotationOf, type Rotation } from "./handoffpoint.js";
import { runtimeFor } from "./harnesses.js";
import { ledgerKeys } from "./items.js";
import { block, endIfStopped } from "./outcome.js";
import { askedEnd, endAsked, pauseRun, pauseWithoutHandoff } from "./pause.js";
import { runTimeoutMs } from "./project-run.js";
import { beginTurn, leadPhase } from "./session.js";
import { steerSection, takeSteers } from "./steerqueue.js";
import { decisionsSection } from "./decisions.js";
import { noteQuestions } from "./answers.js";
import { planRestartPrompt, rotatePlanning } from "./plan-session.js";
import { recordOf } from "./threads.js";

/** How long the subagents may go on after the lead handed off. */
const SETTLE_MS = 5 * 60_000;


/**
 * The session's handoff, checked again (untrusted), when it rotates: past its point, or asked, or the task's last. A
 * read that no longer shows it (a harness that reads only a session's newest messages: a lead woken again by a subagent
 * pushes the call out) gives the one stored at its first read, masked.
 */
function rotatingHandoff(d: Deps, active: ActiveRun, info: Session, rotation: Rotation): Handoff | null {
  if (info.handoff === null || info.handoff === undefined) {
    return rotation.stored === rotation.n ? (readHandoff(d, active, rotation.stored)?.fields ?? null) : null;
  }
  const checked = checkHandoff(info.handoff);
  if (!("handoff" in checked)) {
    d.log({ level: "warn", msg: "the session's handoff is malformed: the phase ends as without one", ...ledgerKeys(active), problem: checked.problem });
    return null;
  }
  const tokens = info.context?.tokens;
  const past = typeof tokens === "number" && Number.isFinite(tokens) && tokens >= rotation.point;
  return past || rotation.ask !== undefined || rotation.last === true ? checked.handoff : null;
}

/**
 * At a lead's idle (`working`: the sessions under it still in a turn): true when a rotation started as the run's step.
 * A handoff with subagents still working holds the run (the descendants' wait) up to 5 minutes from when it was read.
 */
export function rotateAtIdle(d: Deps, active: ActiveRun, info: Session, working: number): boolean {
  if (!leadPhase(active.phase)) return false;
  const rotation = rotationOf(active);
  if (!rotation) return false;
  // the lead's questions: the session counts as asked (`answers`), its handoff ends the run waiting on them
  noteQuestions(d, active, info);
  const handoff = rotatingHandoff(d, active, info, rotation);
  if (!handoff) {
    // a lead asked to hand off for a pause or a budget (or that asked the people) that ended its turn without one:
    // abox's own handoff
    if (!askedEnd(rotation.ask) || working > 0) return false;
    d.steps.start(active.run_id, async () => {
      await pauseWithoutHandoff(d, active);
    }, "verifying");
    return true;
  }
  const now = d.now();
  if (rotation.seen_at === undefined || !Number.isFinite(Date.parse(rotation.seen_at))) {
    // stored at its first read: a later read may no longer show it
    if (rotation.stored === undefined) storeRotating(d, active, info, handoff, rotation);
    rotation.seen_at = new Date(now).toISOString();
    d.state.save();
    d.log({ level: "info", msg: "the lead handed off: the run rotates its session", ...ledgerKeys(active), working });
  }
  if (working > 0 && now - Date.parse(rotation.seen_at) < SETTLE_MS) return false;
  d.steps.start(active.run_id, async () => {
    try {
      await rotate(d, active, info, handoff, rotation);
    } catch (error) {
      d.log({ level: "error", msg: "the session's rotation failed", ...ledgerKeys(active), error: errorMessage(error) });
      if (d.store.get(active.run_id)) await block(d, active, `could not start the next session: ${errorMessage(error)}`);
      return;
    }
    await endIfStopped(d, active);
  }, "verifying");
  return true;
}

/** Each session under the lead still in a turn interrupted; their titles. */
async function stopDescendants(d: Deps, active: ActiveRun): Promise<string[]> {
  const runtime = runtimeFor(d, active);
  const working = (d.costs.live(active)?.sessions ?? []).filter((entry) => entry.id !== active.session_id && entry.state === "active");
  const names: string[] = [];
  for (const entry of working) {
    let title = entry.agent ? `${entry.agent} ${entry.id}` : entry.id;
    try {
      title = (await runtime.session({ id: entry.id })).title ?? title;
    } catch {
      // the id names it
    }
    try {
      await runtime.interrupt({ id: entry.id });
    } catch (error) {
      d.log({ level: "warn", msg: "could not stop a subagent before the rotation", ...ledgerKeys(active), session_id: entry.id, error: errorMessage(error) });
    }
    names.push(title);
  }
  if (names.length > 0) d.log({ level: "info", msg: "stopped the subagents still working 5 minutes after the handoff", ...ledgerKeys(active), stopped: names.length });
  return names;
}

/** The handoff stored, masked, and marked on the rotation and the record; saved by the caller. */
function storeRotating(d: Deps, active: ActiveRun, info: Session, handoff: Handoff, rotation: Rotation): void {
  const reason = rotation.ask ?? ((info.context?.tokens ?? 0) >= rotation.point ? "point" : "limit");
  storeHandoff(d, active, { session: rotation.n, at: nowIso(), run: active.run_id, reason, fields: handoff }, secrets(d));
  rotation.stored = rotation.n;
  const record = recordOf(d, active);
  if (record) record.handoff = rotation.n;
}

async function rotate(d: Deps, active: ActiveRun, info: Session, handoff: Handoff, rotation: Rotation): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  // (a) the subagents settled
  if (rotation.stopped === undefined) {
    rotation.stopped = await stopDescendants(d, active);
    d.state.save();
  }
  // (b) the handoff stored, masked (at its first read; here when a restart cut that read's save)
  if (rotation.stored === undefined) {
    storeRotating(d, active, info, handoff, rotation);
    d.state.save();
  }
  const max = d.config.limits.max_sessions;
  // a pause's or a budget's handoff, the lead's questions', or the task's last session's: the run ends paused (or
  // waiting on its budget, or on answers), no session opened
  if (askedEnd(rotation.ask)) {
    await endAsked(d, active, rotation.ask);
    return;
  }
  if (rotation.last === true) {
    await pauseRun(d, active, "limit");
    return;
  }
  const repo = repoFor(d, active.repo);
  if (!repo) {
    await block(d, active, `repository ${active.repo} is no longer configured`);
    return;
  }
  // a planning lead's next session: no checks gate, no builders, the plan prompt (`plan-session.ts`)
  if (active.phase === "planning") return rotatePlanning(d, active, info, handoff, rotation, repo);
  // (c) the checks gate
  const checks = await runChecksGate(d, active);
  if (!d.store.get(active.run_id)) return;
  // (e) the next lead session; (d) its cost settled in the same save that moves the run to it
  const from = active.session_id;
  const tokens = info.context?.tokens ?? null;
  const next = rotation.n + 1;
  const stopped = rotation.stopped ?? [];
  const correcting = active.phase === "correcting";
  await beginTurn(d, active, {
    phase: active.phase,
    agent: "lead",
    directory: workspaceOfRun(d, active),
    title: `abox ${correcting ? "correction" : "build"} ${active.thread} session ${next}`,
    model: models(d, active).lead,
    timeoutMs: runTimeoutMs(d, active, repo),
    builders: true,
    rotates: true,
    prompt: () => {
      const steers = steerSection(d, active);
      return {
        text: buildHandoffPrompt({ task: active.thread, session: next, max, checks: checks.text, stopped, steers: steers.text, decisions: decisionsSection(d, active), handoff }),
        taken: steers.taken,
      };
    },
    ready: () => settleRun(active, d.costs.measuredCost(active, info)),
    ledger: (session) => ({
      ...ledgerKeys(active),
      stage: "rotated",
      session,
      from,
      number: next,
      ...(tokens !== null ? { tokens } : {}),
      checks: checks.pass ? "pass" : "fail",
      model: modelString(models(d, active).lead),
      ...(stopped.length > 0 ? { subagents_stopped: stopped.length } : {}),
    }),
  });
}

/** The checks' line of a first prompt sent again after a restart. */
export const RESTART_CHECKS = "abox restarted before this session began, so the checks did not run again.";

/** A rotated build's or correction's first prompt after a restart: the checks not run again, the stored handoff. */
function restartBuildPrompt(d: Deps, active: ActiveRun, session: number, handoff: Handoff): { text: string; taken: number } {
  const steers = steerSection(d, active);
  return {
    text: buildHandoffPrompt({ task: active.thread, session, max: d.config.limits.max_sessions, checks: RESTART_CHECKS, steers: steers.text, decisions: decisionsSection(d, active), handoff }),
    taken: steers.taken,
  };
}

/**
 * Recovery: a rotated lead session created and saved whose first prompt never went is prompted from the stored handoff
 * (never prepared again: its tree holds the work). True when it handled the run; false: the build's recovery goes on.
 */
export async function resumeRotatedPrompt(d: Deps, active: ActiveRun): Promise<boolean> {
  const rotation = rotationOf(active);
  if (active.prompt_queued !== false || !rotation || rotation.n < 2) return false;
  if (!leadPhase(active.phase)) return false;
  const stored = readHandoff(d, active, rotation.n - 1);
  if (!stored) return false;
  try {
    const runtime = runtimeFor(d, active);
    const info = await runtime.session({ id: active.session_id });
    // busy or ended: the prompt did reach it, and the build's recovery goes on (a restarted server's wake)
    const reached = info.busy !== null || info.outcome !== null;
    if (!reached) {
      // a planning session's: the plan prompt with the stored handoff
      const prompt = active.phase === "planning" ? await planRestartPrompt(d, active, rotation.n, stored.fields) : restartBuildPrompt(d, active, rotation.n, stored.fields);
      await runtime.prompt({ id: active.session_id, text: prompt.text, first: true });
      takeSteers(d, active, prompt.taken, active.session_id);
      d.log({ level: "info", msg: "sent a rotated session's first prompt after a restart", ...ledgerKeys(active), number: rotation.n });
    }
    active.prompt_queued = true;
    d.state.save();
    if (reached) return false;
  } catch (error) {
    await block(d, active, `could not start the next session after a restart: ${errorMessage(error)}`);
  }
  return true;
}
