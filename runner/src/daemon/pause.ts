/**
 * A task's pause. A pause on a build's or a correction's lead asks it to hand off (the `handoff` op's `ask: "pause"`;
 * an idle lead is prompted with the reminder's words); at its idle `rotate.ts` stores the handoff and ends the run
 * here, the way a stop ends (the work kept as a local commit, the slot released, nothing pushed), and the task is
 * `paused`. No handoff within 10 minutes (or a budget's grace spent, `budgetwait.ts`): the session is interrupted and a
 * handoff of reason `none` is stored. A pause during a step (triage, delivery) is taken at the step's end. The session
 * limit pauses too (reason `limit`). The state, the kept branch and the handoffs are on disk: a restart keeps the task
 * paused.
 */
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import type { ActiveRun } from "../state.js";
import type { PausedBy } from "../state-threads.js";
import { TASK_TABLE, type TaskState } from "../task.js";
import { errorMessage } from "../util.js";
import { safeInterrupt, secrets } from "./context.js";
import type { Deps } from "./deps.js";
import { readHandoff, storeHandoff } from "./handoffs.js";
import { rotationOf } from "./handoffpoint.js";
import { leadPhase } from "./session.js";
import { runtimeFor } from "./harnesses.js";
import { ledgerKeys } from "./items.js";
import { post } from "./post.js";
import { budgetWaitRefusal, budgetWaitText, carrySpend, graceSpent, waitsOnBudget } from "./budgetwait.js";
import type { BudgetHit } from "../budgets.js";
import { pushWaitRefusal } from "../run/held-text.js";
import { pausedReply } from "./command-reply.js";
import { endKept } from "./endkept.js";
import { answersWaitRun } from "./answers.js";
import { confirmWaitRun, holdPending } from "./confirmwait.js";
import { ensure, recordOf, setState, type ThreadRef } from "./threads.js";

/** How long a lead asked to hand off for a pause has before the core interrupts it. */
const PAUSE_BOUND_MS = 10 * 60_000;

/** The prompt an idle lead gets when a pause asks it to hand off: the reminder's words. */
export const PAUSE_PROMPT = [
  "[abox] A person paused this task. Hand off now:",
  "1. Settle the task: wait for running subagents, and stop any that has run more than 5 minutes. " +
    "Finish the file you are in the middle of. Unfinished work is fine: list it.",
  "2. Call the handoff tool with the fields.",
  "3. When it answers Accepted, end your turn.",
].join("\n");

/** The prompt an idle lead gets when the task's budget (or the day's) asks it to hand off. */
export const BUDGET_PROMPT = [
  "[abox] This task reached its budget. Hand off now:",
  ...PAUSE_PROMPT.split("\n").slice(1),
].join("\n");

/** The prompt an idle lead gets when a person's change to a decision holds the task. */
export const CONFIRM_PROMPT = [
  "[abox] A person changed an earlier decision. abox asks them to confirm it. Hand off now:",
  ...PAUSE_PROMPT.split("\n").slice(1),
].join("\n");

/** The next step of a handoff the core writes when the session wrote none. */
export const NONE_NEXT = "Read the kept work and continue.";

declare module "../state.js" {
  interface ActiveRun {
    /** A pause asked: who (a person's id, else `admin`) and when; `step`: taken at the step's end. */
    pause?: { by: string; at: string; step?: true };
  }
}

const isoOf = (d: Pick<Deps, "now">): string => new Date(d.now()).toISOString();

/** Who pauses: a person's id, else the box's admin. */
export function pauserOf(person: string | undefined): string {
  return person !== undefined && person !== "" ? person : "admin";
}

/**
 * A run asked to pause. `asked`: its lead was asked to hand off (between steps of planning, a build or a correction); `step`: the
 * pause waits for the step's end (triage, delivery, a step in flight).
 */
export async function askPause(d: Deps, active: ActiveRun, by: string, atStepEnd = false): Promise<"asked" | "step"> {
  active.pause = { by, at: active.pause?.at ?? isoOf(d) };
  const rotation = rotationOf(active);
  const lead = leadPhase(active.phase) && rotation !== null && active.session_id !== "pending";
  if (!lead || (!atStepEnd && d.steps.has(active.run_id))) {
    active.pause.step = true;
    d.store.save(active);
    return "step";
  }
  await askLead(d, active, rotation, "pause");
  return "asked";
}

/** A lead with a session to ask: its rotation; else null. */
export function leadRotation(active: ActiveRun): NonNullable<ReturnType<typeof rotationOf>> | null {
  const rotation = rotationOf(active);
  const lead = leadPhase(active.phase) && rotation !== null && active.session_id !== "pending";
  return lead ? rotation : null;
}

/** At a step's end: a change to a decision asked during it holds now (a lead asked; a run the step ended, at once). */
export async function takeQueuedHold(d: Deps, run: ActiveRun): Promise<void> {
  const confirm = recordOf(d, run)?.confirm;
  if (confirm === undefined || confirm.held === true) return;
  const current = d.store.get(run.run_id);
  if (!current) return await holdPending(d, run);
  const rotation = leadRotation(current);
  if (rotation === null || rotation.ask !== undefined || current.delivery) return;
  await askLead(d, current, rotation, "confirm");
}

/** The lead asked to hand off (the `handoff` op's `ask`); an idle one gets the reminder as a prompt. */
export async function askLead(d: Deps, active: ActiveRun, rotation: NonNullable<ReturnType<typeof rotationOf>>, ask: "pause" | "budget" | "confirm"): Promise<void> {
  rotation.ask = ask;
  rotation.asked_at = isoOf(d);
  d.store.save(active);
  const runtime = runtimeFor(d, active);
  try {
    await runtime.handoff({ id: active.session_id, ask });
  } catch (error) {
    d.log({ level: "warn", msg: `could not ask the lead to hand off for a ${ask}`, ...ledgerKeys(active), error: errorMessage(error) });
  }
  // an idle lead gets the reminder as a prompt; its idle is counted from the turn it starts
  try {
    const info = await runtime.session({ id: active.session_id });
    if (info.state !== "busy") {
      await runtime.prompt({ id: active.session_id, text: ask === "pause" ? PAUSE_PROMPT : ask === "budget" ? BUDGET_PROMPT : CONFIRM_PROMPT, first: false });
      active.baseline_idle = info.turns;
      d.store.save(active);
    }
  } catch (error) {
    d.log({ level: "warn", msg: `could not prompt the idle lead to hand off for a ${ask}`, ...ledgerKeys(active), error: errorMessage(error) });
  }
  d.log({ level: "info", msg: `a ${ask} asked the lead to hand off`, ...ledgerKeys(active) });
}

/**
 * A budget hit (the task's or the day's) in a run: true when a lead hands off for it (asked now, or asked already: a
 * pause's or a budget's), so the run goes on until its handoff; false when there is no lead to ask (triage, delivery):
 * the caller blocks.
 */
export async function askBudget(d: Deps, active: ActiveRun, hit: BudgetHit): Promise<boolean> {
  const rotation = rotationOf(active);
  if (!leadPhase(active.phase) || rotation === null || active.session_id === "pending") return false;
  // the grace's spend is bounded from the first hit (a pause's handoff too)
  if (active.budget_grace === undefined) {
    active.budget_grace = { kind: hit.kind, at_usd: active.cost_usd ?? 0 };
    d.store.save(active);
  }
  if (rotation.ask !== undefined) return true;
  active.budget_hit = hit.kind;
  await askLead(d, active, rotation, "budget");
  return true;
}

/** The states a step's end can leave a task in where a pause queued during the step cannot apply, said to the person. */
const NOT_PAUSED: readonly TaskState[] = ["review", "done", "blocked"];

/** Why a queued pause did not apply, in the task's state words: "The task is in review now, so it did not pause." */
export function notPausedText(state: TaskState): string {
  const words = TASK_TABLE[state].words;
  const is = state === "review" ? `in ${words} now` : state === "done" ? words : `${words} now`;
  return `The task is ${is}, so it did not pause.`;
}

/** A pause or a resume on a task waiting on a confirmation: how to go on instead. */
export function confirmRefusal(p: string): string {
  return `It waits for a yes or a no to a change to its decisions. Reply yes or no, or \`${p} stop\` to end it.`;
}

/**
 * Why a queued pause leaves a task's wait alone, as `pauseOn` refuses it live: a confirmation's or a budget's wait
 * holds no run, and its own reply or resume continues it. None: a wait for answers, which pauses.
 */
function waitKept(d: Deps, at: ThreadRef): string | undefined {
  const record = recordOf(d, at);
  const p = d.config.mentions.prefix;
  if (record?.on === "confirm") return `The task did not pause. ${confirmRefusal(p)}`;
  if (record?.on === "push") return `The task did not pause. ${pushWaitRefusal(p)}`;
  return waitsOnBudget(record) ? `The task did not pause. ${budgetWaitRefusal(p, record)}` : undefined;
}

/** A pause queued for the step's end, taken now: the lead asked, or a task left waiting for answers paused. */
export async function takeQueuedPause(d: Deps, run: ActiveRun): Promise<void> {
  if (run.pause?.step !== true) return;
  const current = d.store.get(run.run_id);
  if (!current) {
    // the step ended the run: a task now waiting for answers pauses; one delivered or ended does not, and says so once;
    // one waiting on a confirmation or its budget keeps that wait, and says so once
    const by = run.pause.by;
    delete run.pause;
    const state = recordOf(d, run)?.state;
    const kept = state === "waiting" ? waitKept(d, run) : undefined;
    if (kept !== undefined) await sayNotPaused(d, run, kept, by, "waiting");
    else if (state === "waiting") await pauseTask(d, run, "waiting", by);
    else if (state !== undefined && NOT_PAUSED.includes(state)) await sayNotPaused(d, run, notPausedText(state), by, state);
    else d.log({ level: "info", msg: "the run ended at its step: the pause asked during it has nothing to pause", ...ledgerKeys(run) });
    return;
  }
  // (called at the step's end, from inside it) a lead between steps is asked; else it waits for the next step's end
  if (current.pause?.step !== true) return;
  await askPause(d, current, current.pause.by, true);
}

/** The thread told once that the pause did not apply: the person who asked is mentioned, else it says an admin. */
async function sayNotPaused(d: Deps, run: ActiveRun, text: string, by: string, state: TaskState): Promise<void> {
  d.log({ level: "info", msg: "the run ended at its step: the pause asked during it did not apply", ...ledgerKeys(run), state });
  const place = { source: run.source, repo: run.repo, thread: run.thread };
  if (by === "admin") await post(d, place, `An admin asked to pause this task. ${text}`, { kind: "reply" });
  else await post(d, place, text, { kind: "reply", mention: by });
}

/** A goal for a handoff the core writes: the last stored handoff's, else the thread's title. */
export function noneHandoff(d: Deps, at: ThreadRef & { title?: string }): Handoff {
  const goal = readHandoff(d, at)?.fields.goal ?? at.title ?? at.thread;
  return { goal, done: [], next: [NONE_NEXT] };
}

/**
 * The 10 minutes passed with no handoff (or the lead ended its turn without one): the session interrupted, a handoff of
 * reason `none` stored, the run ended paused. True when it acted.
 */
export async function pauseWithoutHandoff(d: Deps, active: ActiveRun): Promise<boolean> {
  const rotation = rotationOf(active);
  if (!askedEnd(rotation?.ask) || rotation === null || rotation.stored !== undefined) return false;
  await safeInterrupt(d, active);
  storeHandoff(d, active, { session: rotation.n, at: isoOf(d), run: active.run_id, reason: "none", fields: noneHandoff(d, active) }, secrets(d));
  rotation.stored = rotation.n;
  const record = recordOf(d, active);
  if (record) record.handoff = rotation.n;
  d.state.save();
  d.log({ level: "info", msg: `the lead did not hand off for the ${rotation.ask}: abox stored a handoff of its own`, ...ledgerKeys(active) });
  await endAsked(d, active, rotation.ask);
  return true;
}

/**
 * The asks that end the run once the lead hands off: a pause's, a budget's, the lead's questions and a confirmation's.
 */
export function askedEnd(ask: string | undefined): ask is "pause" | "budget" | "answers" | "confirm" {
  return ask === "pause" || ask === "budget" || ask === "answers" || ask === "confirm";
}

/**
 * A run whose lead handed off for a pause ends paused; for a budget, waiting on it; for its questions, waiting on
 * answers; for a change to a decision, waiting on its confirmation. A change asked meanwhile holds the task after.
 */
export async function endAsked(d: Deps, active: ActiveRun, ask: "pause" | "budget" | "answers" | "confirm"): Promise<void> {
  const questions = rotationOf(active)?.questions ?? [];
  if (ask === "confirm") return await confirmWaitRun(d, active);
  if (ask === "budget") await budgetWaitRun(d, active);
  else if (ask === "answers" && questions.length > 0) await answersWaitRun(d, active, questions);
  else await pauseRun(d, active, "person");
  await holdPending(d, active);
}

/**
 * Each tick: a pause asked over 10 minutes ago with no handoff stored ends now, or at once when a budget's hit has
 * spent its grace (`graceSpent`). True when it acted.
 */
export async function pauseOverdue(d: Deps, active: ActiveRun): Promise<boolean> {
  const rotation = rotationOf(active);
  if (!askedEnd(rotation?.ask) || rotation?.asked_at === undefined || rotation.stored !== undefined || d.steps.has(active.run_id)) return false;
  const asked = Date.parse(rotation.asked_at);
  if (Number.isFinite(asked) && d.now() - asked < PAUSE_BOUND_MS && !graceSpent(d, active)) return false;
  if (graceSpent(d, active)) d.log({ level: "info", msg: "the run spent past its budget's grace: its handoff ends now", ...ledgerKeys(active), cost_usd: active.cost_usd ?? 0 });
  return await pauseWithoutHandoff(d, active);
}

/** The run ended as a stop ends, its work kept, and the task `paused` (a person's pause, or the session limit). */
export async function pauseRun(d: Deps, active: ActiveRun, reason: PausedBy["reason"]): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  const by = reason === "limit" ? "abox" : pauserOf(active.pause?.by);
  d.log({ level: "info", msg: "run paused", ...ledgerKeys(active), phase: active.phase, reason });
  await setState(d, active, "pause", "paused", { from: "working", run_id: active.run_id });
  ensure(d, active).paused = { by, at: isoOf(d), reason };
  carrySpend(d, active);
  await endKept(d, active, reason);
  await pausedReply(d, active, recordOf(d, active)?.paused, active);
}

/**
 * The run ended as a pause ends, its work kept, and the task `waiting` on its budget (the task's, or the day's), with a
 * new comment, as a person is needed: what it reached, and how to go on.
 */
export async function budgetWaitRun(d: Deps, active: ActiveRun): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  const hit = active.budget_hit ?? "run";
  d.log({ level: "info", msg: "run waits on its budget", ...ledgerKeys(active), phase: active.phase, hit });
  carrySpend(d, active, hit);
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  const record = recordOf(d, active);
  await endKept(d, active, "budget", async () => {
    if (waitsOnBudget(record)) await post(d, { source: active.source, repo: active.repo, thread: active.thread }, budgetWaitText(d, record), { kind: "budget", stale: "budget" });
  });
}

/** A task with no run paused (`queued`, `waiting`): no handoff, nothing to end. */
export async function pauseTask(d: Deps, at: ThreadRef, from: "queued" | "waiting", by: string): Promise<void> {
  await setState(d, at, "pause", "paused", { from });
  ensure(d, at).paused = { by, at: isoOf(d), reason: "person" };
  d.state.save();
  await pausedReply(d, at, recordOf(d, at)?.paused);
}
