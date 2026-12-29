/** A turn's start, the same for triage, a build and a correction: the session, the run's turn fields, the prompt. */
import { modelString, type ModelRef } from "../config.js";
import type { HarnessRole, LedgerEvent, Session } from "../contracts.js";
import type { ActiveRun, RunPhase } from "../state.js";
import { setBuilders } from "./context.js";
import type { Deps } from "./deps.js";
import { harnessOfRun, runtimeFor } from "./harnesses.js";
import { handoffPointFor, noteRotatingSession } from "./handoffpoint.js";
import { roundsLeft } from "./decisions.js";
import { noteSteerOf, takeSteers, withSteers } from "./steerqueue.js";

/** A lead's phase: a build's, a correction's or a plan's; its session rotates, steers and asks the people. */
export const leadPhase = (phase: RunPhase): boolean => phase === "building" || phase === "correcting" || phase === "planning";

/** The session to create: its agent (the role), its directory, title and model. */
interface SessionOptions {
  agent: HarnessRole;
  directory: string;
  title: string;
  model: ModelRef;
}

/** The session's options, and what the turn does around its steps. */
export interface Turn extends SessionOptions {
  phase: RunPhase;
  timeoutMs: number;
  /** The build's and the correction's: the run's builders, from the config's limit. */
  builders: boolean;
  /**
   * Built after the first save (a prompt may read the workspace). A prompt that placed the queued steers itself gives
   * how many it took (`steerSection`).
   */
  prompt: () => string | { text: string; taken: number } | Promise<string | { text: string; taken: number }>;
  /** The task's queued steers go after the prompt (a build's, a correction's, a re-triage's), and leave the queue. */
  steers?: boolean;
  /** A build's or a correction's lead: created with a handoff point, counted in the task's sessions. */
  rotates?: boolean;
  /** The ledger line once the prompt is admitted. */
  ledger: (session: string) => LedgerEvent;
  /** The session exists (before its baseline). */
  created?: (session: Session) => void;
  /** After the baseline, before the first save: nothing awaits between them. */
  ready?: () => void;
  /** The prompt is admitted, before the second save. */
  queued?: () => void;
  /** After the second save, before the ledger line. */
  saved?: () => Promise<void>;
}

/** The fields a turn starts from: its session, its idle baseline and timeout, nothing sent or queued yet. */
export function resetTurn(active: ActiveRun, session: string, baseline: number, timeoutMs: number, now: number): void {
  active.session_id = session;
  active.baseline_idle = baseline;
  active.last_idle_ms = baseline;
  active.last_busy_ms = null;
  active.timeout_at = new Date(now + timeoutMs).toISOString();
  active.resume_sent = false;
  active.wake_at = null;
  delete active.turn_instance;
  active.prompt_queued = false;
  // a turn's start is activity: the stalled-run window counts from it, and a new turn has no stall
  active.last_activity_at = new Date(now).toISOString();
  delete active.stall;
  delete active.children;
}

/**
 * The harness's instance a turn starts on, asked after its session was created; undefined when it cannot be asked. Its
 * `steer` is kept (steerqueue.ts).
 */
async function turnInstance(d: Deps, active: ActiveRun, runtime: ReturnType<typeof runtimeFor>): Promise<string | undefined> {
  try {
    const health = await runtime.health();
    noteSteerOf(d, harnessOfRun(d, active), health);
    return health.instance;
  } catch {
    return undefined;
  }
}

/**
 * Creates the session and takes its baseline, saves the run's turn fields, sends the first prompt, marks it queued,
 * saves again and writes the ledger line. A failure is the caller's (its `catch`).
 */
export async function beginTurn(d: Deps, active: ActiveRun, turn: Turn): Promise<Session> {
  // a run's override (`model=`/`variant=`) reaches the builders the lead starts too, never the reviewer
  const subagents = turn.agent === "lead" ? active.trigger?.override : undefined;
  const runtime = runtimeFor(d, active);
  const point = turn.rotates === true ? await handoffPointFor(d, active, runtime, modelString(turn.model)) : undefined;
  const session = await runtime.create({
    role: turn.agent, directory: turn.directory, title: turn.title, model: modelString(turn.model), ...(subagents ? { subagents } : {}),
    // a build's or a correction's lead: the question rounds the task may still ask
    ...(point !== undefined ? { handoff: { point, rounds: roundsLeft(d, active) } } : {}),
  });
  turn.created?.(session);
  if (point !== undefined) await noteRotatingSession(d, active, runtime, session.id, point);
  else delete active.rotation;
  const instance = await turnInstance(d, active, runtime);
  const baseline = (await runtime.session({ id: session.id })).turns;
  turn.ready?.();
  active.phase = turn.phase;
  resetTurn(active, session.id, baseline, turn.timeoutMs, d.now());
  if (instance !== undefined) active.turn_instance = instance;
  if (turn.builders) setBuilders(d, active);
  d.state.save();

  const built = await turn.prompt();
  const prompt = typeof built !== "string" ? built : turn.steers === true ? withSteers(d, active, built) : { text: built, taken: 0 };
  await runtime.prompt({ id: session.id, text: prompt.text, first: true });
  takeSteers(d, active, prompt.taken, session.id);
  active.prompt_queued = true;
  turn.queued?.();
  d.state.save();
  await turn.saved?.();
  d.ledger.appendEvent(turn.ledger(session.id));
  return session;
}
