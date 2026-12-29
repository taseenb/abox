import type { Session } from "../contracts.js";
import { WAKE_TEXT, isComplete } from "../harness/neutral.js";
import { PREPARED_MISSING } from "../run/build.js";
import { isHostError } from "../contracts.js";
import type { ActiveRun } from "../state.js";
import { errorMessage, nowIso } from "../util.js";
import { isNotFound, threadContext, ledgerKeys, eventsOf } from "./items.js";
import { repoFor, isPrepared, endRun, safeInterrupt } from "./context.js";
import type { Deps } from "./deps.js";
import { recoverQueued } from "./queue.js";
import { checkContexts, stopIfContextGone } from "./contexts.js";
import { hostSource } from "./bound.js";
import { noteRefused } from "./refused.js";
import { recordOf, refOfKey, restOf, setState, type ThreadRef } from "./threads.js";
import { buildPromptOf } from "./build.js";
import { takeSteers, withSteers } from "./steerqueue.js";
import { prepareRun, runTimeoutMs } from "./project-run.js";
import { block, endIfStopped } from "./outcome.js";
import { resetTurn } from "./session.js";
import { recoverTrees } from "./recovery-slots.js";
import { followRenames } from "./renames.js";
import { waitAgain } from "./waiting.js";
import { resumeRotatedPrompt } from "./rotate.js";
import { harnessOfRun, runtimeFor } from "./harnesses.js";
import { heldHarnesses, recordServerInstance } from "./instances.js";
import { modelsBeforeWork } from "./modelsowed.js";
import { recoverExplorers } from "./explore-run.js";
import { resumeUnqueuedPlan } from "./plan-session.js";
import { holdUnbegun } from "./phases.js";
import type { TaskState } from "../task.js";

/** The states whose mark a start may have taken away already: shown again, never only `working` removed. */
const MARKED: readonly TaskState[] = ["blocked", "waiting", "paused", "queued"];

/**
 * A start cut before its first prompt: the task, and its plan, as the start left them, so what asked for it asks again.
 * Between two phases it left none (the task worked): a person's `go` starts the phase.
 */
async function takeBack(d: Deps, active: ActiveRun): Promise<void> {
  const plan = recordOf(d, active)?.plan;
  const { state, stage } = active.left ?? { state: active.correction ? ("review" as const) : restOf(d, active) };
  if (state === "working" && plan?.stage === "phases") return holdUnbegun(d, active);
  if (plan !== undefined && stage !== undefined) plan.stage = stage;
  await setState(d, active, "release", state === "working" ? "review" : state, { from: "working", ...(MARKED.includes(state) ? {} : { undo: true }), run_id: active.run_id });
}

/** A harness does not resume orphaned turns: after a new `instance` the daemon sends exactly one wake. */
export async function startup(d: Deps): Promise<void> {
  // the renames applied while agentd was down (renames.ts)
  followRenames(d);
  const changed = await recordInstances(d);

  for (const run of d.store.list().filter((entry) => entry.ending)) {
    d.watchdog.mark(`ending ${run.run_id}`);
    await endRun(d, run);
  }

  await recoverThreads(d);
  // the explorers: a kept session polled on, a lost one queued again, a left tree removed
  await recoverExplorers(d);

  for (const run of [...d.store.list()]) {
    d.watchdog.mark(`reconciling ${run.run_id}`);
    await reconcileRun(d, run, changed.has(harnessOfRun(d, run)));
  }

  await recoverTrees(d);
}

async function reconcileRun(d: Deps, active: ActiveRun, instanceChanged: boolean): Promise<void> {
  // The model went away mid-run: stop and block it (it cannot be delivered without).
  if (d.modelProblem && active.push === undefined) {
    if (active.session_id && active.session_id !== "pending") await safeInterrupt(d, active);
    await block(d, active, 
      "no usable model, so this run was stopped. " +
        `Once a model is configured (sudo abox model set default PROVIDER/MODEL), comment \`${d.config.mentions.prefix}\` to try again.`,
    );
    return;
  }

  if (await endIfStopped(d, active)) return;

  // A rate limit met here starts one cooldown for the pass: the runs after it skip the check.
  const context = (await checkContexts(d, [active], true, "run reconciliation")).get(active.run_id);
  if (context && (await stopIfContextGone(d, active, context))) return;

  // an approved push needs no session and no tree: its next tick goes on with it
  if (active.phase === "waiting" || active.push !== undefined) return;

  if (active.resuming) {
    if (active.session_id === "pending" || active.prompt_queued === false) {
      if (active.session_id && active.session_id !== "pending") await safeInterrupt(d, active);
      d.log({ level: "info", msg: "a run cut while it resumed waits again", ...ledgerKeys(active) });
      await waitAgain(d, active, active.resuming);
      return;
    }
    delete active.resuming;
    d.store.save(active);
  }

  // a rotation cut after its new session was saved: that session gets its first prompt
  if (await resumeRotatedPrompt(d, active)) return;
  if (
    active.prompt_queued === false &&
    (active.phase === "triaging" || active.phase === "correcting")
  ) {
    d.log({
      level: "info",
      msg: "releasing a claim whose prompt never reached the model",
      ...ledgerKeys(active),
      phase: active.phase,
    });
    if (active.session_id && active.session_id !== "pending") {
      await safeInterrupt(d, active);
    }
    // a re-triage's questions show again; any other start is taken back to the state it left
    if (active.phase === "triaging" && (active.triage_rounds ?? 1) > 1) {
      await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
    } else {
      await takeBack(d, active);
    }
    await endRun(d, active);
    return;
  }

  // A run whose branch agentd did not prepare worked in a tree the agents' account cannot reach: stop it before any
  // session is touched.
  if (!(await isPrepared(d, active.repo, active.branch))) {
    if (active.session_id && active.session_id !== "pending") await safeInterrupt(d, active);
    await block(d, active, PREPARED_MISSING);
    return;
  }

  let info: Session;
  try {
    info = await runtimeFor(d, active).session({ id: active.session_id });
  } catch (error) {
    if (isNotFound(error)) {
      await block(d, active, "the harness session no longer exists");
    } else {
      d.log({
        level: "warn",
        msg: "could not inspect the active session at startup",
        session_id: active.session_id,
        error: errorMessage(error),
      });
    }
    return;
  }

  if (typeof active.baseline_idle !== "number") {
    active.baseline_idle = active.phase === "delivering" ? 0 : (info.idle ?? 0);
  }
  if (typeof active.last_idle_ms !== "number") active.last_idle_ms = info.idle ?? 0;
  if (typeof active.resume_sent !== "boolean") active.resume_sent = false;

  // A normal build persisted `phase=building` before the prompt was admitted: reset and re-prompt rather than wait for
  // the timeout. If the session is busy or complete, the prompt did reach it: just mark it queued. A planning run's the
  // same, prompted with the plan prompt again.
  if (((active.phase === "building" && !active.correction) || active.phase === "planning") && active.prompt_queued === false) {
    const alreadyRunning =
      info.busy !== null ||
      info.outcome !== null ||
      isComplete(info, active.baseline_idle);
    if (alreadyRunning) {
      active.prompt_queued = true;
      d.state.save();
    } else {
      await (active.phase === "planning" ? resumeUnqueuedPlan(d, active, info) : resumeUnqueuedBuild(d, active, info));
      return;
    }
  }

  const orphaned = info.busy !== null && !isComplete(info, active.baseline_idle);
  if (instanceChanged && orphaned && !active.resume_sent) {
    try {
      await runtimeFor(d, active).prompt({ id: active.session_id, text: WAKE_TEXT, first: false, wake: true });
      active.resume_sent = true;
      active.wake_at = nowIso();
      d.log({
        level: "info",
        msg: "woke an orphaned session after a server restart",
        session_id: active.session_id,
      });
    } catch (error) {
      d.log({
        level: "warn",
        msg: "could not wake the orphaned session",
        session_id: active.session_id,
        error: errorMessage(error),
      });
    }
  }
  d.state.save();
}

/**
 * At the start, a thread `working` with no run here lost its run: it is blocked (the log says why), and its status is
 * sent again. Per source: the threads it shows `working` (a label a crash or a hand left is taken back too), then the
 * core's own. A second start finds none.
 */
async function recoverThreads(d: Deps): Promise<void> {
  const enabled = d.config.repos.filter((entry) => entry.enabled);
  const host = hostSource(d.bound());
  const runHere = (at: ThreadRef): boolean => d.store.forThread(at.source, at.thread) !== null;
  let recovered = false;
  const recover = async (at: ThreadRef, why: string): Promise<void> => {
    d.log({ level: "info", msg: "a thread working with no run here is blocked", thread: at.thread, why });
    await setState(d, at, "recover", "blocked", { from: "working" });
    recovered = true;
  };
  for (const source of d.bound().sources) {
    for (const repo of enabled) {
      let shown: string[];
      try {
        shown = (await eventsOf(d, source).shown({ repo: repo.slug, state: "working" })).threads;
      } catch (error) {
        if (isHostError(error) && error.kind === "refused") {
          // kept per provider: the repo host's speaks for the repository, another's for its own channel there
          noteRefused(d, repo.slug, error);
          continue;
        }
        d.log({ level: "warn", msg: "could not list the threads shown working", repo: repo.slug, ...(source !== host ? { source } : {}), error: errorMessage(error) });
        continue;
      }
      // a queued task shows working too: `recoverQueued` keeps it or takes it back
      for (const thread of shown) if (!runHere({ source, thread }) && recordOf(d, { source, thread })?.state !== "queued") await recover({ source, thread }, "shown");
    }
    for (const [key, record] of Object.entries(d.state.data.threads)) {
      const at = refOfKey(key);
      if (record.state !== "working" || at.source !== source || runHere(at)) continue;
      if (!enabled.some((repo) => record.repo === repo.slug)) continue;
      await recover(at, "held");
    }
  }
  // a queued task keeps its state while its entry is pending (the queue is the state file's)
  if (await recoverQueued(d)) recovered = true;
  if (recovered) d.state.save();
}

async function resumeUnqueuedBuild(d: Deps, active: ActiveRun, info: Session): Promise<void> {
  const repo = repoFor(d, active.repo);
  if (!repo) {
    await block(d, active, `repository ${active.repo} is no longer configured`);
    return;
  }
  if (!active.verdict) {
    await block(d, active, "the build prompt was never queued and no triage verdict is stored");
    return;
  }
  try {
    const detail = await threadContext(d, active);
    await prepareRun(d, active);
    // the build's first prompt never went: it takes the queued steers, as a build's start does
    const prompt = withSteers(d, active, buildPromptOf(d, repo, active, active.verdict, detail));
    resetTurn(active, active.session_id, info.idle ?? 0, runTimeoutMs(d, active, repo), d.now());
    d.state.save();
    await runtimeFor(d, active).prompt({ id: active.session_id, text: prompt.text, first: true });
    takeSteers(d, active, prompt.taken, active.session_id);
    active.prompt_queued = true;
    d.state.save();
    d.ledger.appendEvent({
      ...ledgerKeys(active),
      stage: "build_resumed",
      session: active.session_id,
      branch: active.branch,
    });
    d.log({
      level: "info",
      msg: "resumed a build whose prompt was never admitted",
      repo: active.repo,
      thread: active.thread,
      session_id: active.session_id,
    });
  } catch (error) {
    await block(d, active, `could not resume the build after a restart: ${errorMessage(error)}`);
  }
}

/**
 * At the start, each harness's instance now against the one its runs were last on: the default's from its model check,
 * every other harness a run holds a session on asked its health (one that does not answer stays as recorded, its runs
 * checked as they are). Gives the harnesses whose instance changed: their orphaned turns are woken once. A harness's
 * service starts on use: one only waiting runs are on is not asked, and the default's model check, deferred while it
 * was idle, is made now when a run holds a session on it (its runs need its models).
 */
async function recordInstances(d: Deps): Promise<Set<string>> {
  const own = d.defaultHarness ?? "";
  let dirty = false;
  const changed = new Set<string>();
  const held = heldHarnesses(d);
  if (held.has(own) && !(await modelsBeforeWork(d, own))) throw new Error("the harness server did not answer the model check at the start");
  d.instances.checked = new Set(held);
  for (const id of new Set([...(d.reload.checkDeferred ? [] : [own]), ...held])) {
    let instance = d.harness.instance;
    if (id !== own) {
      try {
        instance = (await runtimeFor(d, { harness: id }).health()).instance;
      } catch (error) {
        d.log({ level: "warn", msg: "could not read the harness's instance at startup", harness: id, error: errorMessage(error) });
        continue;
      }
    }
    const previous = d.state.data.server_instances[id] ?? "";
    if (previous === instance) continue;
    if (previous !== "") changed.add(id);
    d.log({ level: "info", msg: "server pid recorded", ...(id === own ? {} : { harness: id }), previous_instance: previous, instance, ...(id === own ? { version: d.server.version } : {}) });
    recordServerInstance(d, id, instance);
    dirty = true;
  }
  if (dirty) d.state.save();
  return changed;
}
