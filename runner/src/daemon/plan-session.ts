/**
 * A planning session's rotation and recovery. A planning lead only reads the repository, asks the people and writes the
 * plan folder: its next session after a handoff runs no checks gate (the tests do not apply to a plan), has no builders
 * and reads the plan prompt (`planSessionPrompt`), never a build's. `rotate.ts` and `recovery.ts` only call it: the
 * next session, a rotated session's first prompt after a restart, a first prompt never queued.
 */
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import { settleRun } from "../budgets.js";
import { modelString, type RepoConfig } from "../config.js";
import type { Session } from "../contracts.js";
import { renderSteerPrompt } from "../feedback.js";
import { withoutOptions } from "../grammar.js";
import { sessionBlockEnd, stoppedLine } from "../run/handoff-prompt.js";
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import { RESUMED_NOTE } from "./cancelwords.js";
import { models, repoFor, workspaceOfRun } from "./context.js";
import type { Deps } from "./deps.js";
import type { Rotation } from "./handoffpoint.js";
import { runtimeFor } from "./harnesses.js";
import { ledgerKeys, threadContext, wordsOf } from "./items.js";
import { block } from "./outcome.js";
import { planningDir, planSessionPrompt } from "./plan.js";
import { keptOnBranch, prepareRun, runTimeoutMs } from "./project-run.js";
import { beginTurn, resetTurn } from "./session.js";
import { takeSteers } from "./steerqueue.js";

const NO_PLAN_FOLDER = "the planning task kept no plan folder";

/** The line above a rotated planning session's handoff: its number in the task, and the subagents stopped. */
function planSessionLine(task: string, session: number, max: number, stopped: readonly string[] = []): string {
  const line = `[abox · plan for ${task} · session ${session} of ${sessionBlockEnd(session, max)}] A fresh planning session continuing from a handoff. Keep planning until the plan folder is written. Follow any [abox] reminder.`;
  return stopped.length > 0 ? `${line}\n\n${stoppedLine(stopped)}` : line;
}

/**
 * The next planning session after a handoff (`rotate`, past the stores and the ends it shares with a build's): no checks
 * gate, no builders, the title "abox plan THREAD session N", the plan prompt with the handoff. Its cost is settled as a
 * build's rotation does, in the save that moves the run to it.
 */
export async function rotatePlanning(d: Deps, active: ActiveRun, info: Session, handoff: Handoff, rotation: Rotation, repo: RepoConfig): Promise<void> {
  const dir = planningDir(d, active);
  if (dir === null) return block(d, active, NO_PLAN_FOLDER);
  const detail = await threadContext(d, active);
  if (!d.store.get(active.run_id)) return;
  const from = active.session_id;
  const tokens = info.context?.tokens ?? null;
  const next = rotation.n + 1;
  const stopped = rotation.stopped ?? [];
  await beginTurn(d, active, {
    phase: "planning",
    agent: "lead",
    directory: workspaceOfRun(d, active),
    title: `abox plan ${active.thread} session ${next}`,
    model: models(d, active).lead,
    timeoutMs: runTimeoutMs(d, active, repo),
    builders: false,
    rotates: true,
    prompt: () => planSessionPrompt(d, repo, active, dir, detail, planSessionLine(active.thread, next, d.config.limits.max_sessions, stopped), handoff),
    ready: () => settleRun(active, d.costs.measuredCost(active, info)),
    ledger: (session) => ({
      ...ledgerKeys(active),
      stage: "rotated",
      planning: true,
      session,
      from,
      number: next,
      ...(tokens !== null ? { tokens } : {}),
      checks: "skipped",
      model: modelString(models(d, active).lead),
      ...(stopped.length > 0 ? { subagents_stopped: stopped.length } : {}),
    }),
  });
}

/** A rotated planning session's first prompt after a restart, from the stored handoff; throws when it cannot be built. */
export async function planRestartPrompt(d: Deps, active: ActiveRun, session: number, handoff: Handoff): Promise<{ text: string; taken: number }> {
  const dir = planningDir(d, active);
  if (dir === null) throw new Error(NO_PLAN_FOLDER);
  const repo = repoFor(d, active.repo);
  if (!repo) throw new Error(`repository ${active.repo} is no longer configured`);
  const detail = await threadContext(d, active);
  return planSessionPrompt(d, repo, active, dir, detail, planSessionLine(active.thread, session, d.config.limits.max_sessions), handoff);
}

/** The words that asked for a revision, in the steer's frame; none: a retry that said nothing. */
function directionOf(d: Deps, active: ActiveRun): string | undefined {
  const trigger = active.trigger;
  const body = withoutOptions(trigger?.message ?? "");
  if (trigger === undefined || body === "") return undefined;
  return renderSteerPrompt([{ id: 0, source: trigger.kind === "admin" ? "admin" : "thread", author: trigger.author, body, createdAt: active.started_at }], wordsOf(d, active.source));
}

/**
 * Recovery: a planning run whose first prompt was never queued (its session not busy, not ended) gets the plan prompt
 * again, with the queued steers, as a build's recovery does. A record with no plan folder blocks.
 */
export async function resumeUnqueuedPlan(d: Deps, active: ActiveRun, info: Session): Promise<void> {
  const dir = planningDir(d, active);
  if (dir === null) return block(d, active, NO_PLAN_FOLDER);
  const repo = repoFor(d, active.repo);
  if (!repo) return block(d, active, `repository ${active.repo} is no longer configured`);
  try {
    const detail = await threadContext(d, active);
    // a revision's: the draft's branch, and the words that asked for it (the run keeps them)
    await prepareRun(d, active, { correction: active.correction });
    const above = keptOnBranch(d, active).length > 0 ? RESUMED_NOTE : "";
    const prompt = planSessionPrompt(d, repo, active, dir, detail, above, null, active.correction ? directionOf(d, active) : undefined);
    resetTurn(active, active.session_id, info.idle ?? 0, runTimeoutMs(d, active, repo), d.now());
    d.state.save();
    await runtimeFor(d, active).prompt({ id: active.session_id, text: prompt.text, first: true });
    takeSteers(d, active, prompt.taken, active.session_id);
    active.prompt_queued = true;
    d.state.save();
    d.ledger.appendEvent({ ...ledgerKeys(active), stage: "build_resumed", planning: true, session: active.session_id, branch: active.branch });
    d.log({ level: "info", msg: "resumed a planning run whose prompt was never admitted", ...ledgerKeys(active), session_id: active.session_id });
  } catch (error) {
    await block(d, active, `could not resume the planning after a restart: ${errorMessage(error)}`);
  }
}
