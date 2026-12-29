/**
 * A rotating lead session's handoff point and its number in the task: a build's or a correction's lead only (triage,
 * delivery and the subagents keep one session each). The run keeps them as its `rotation`.
 */
import type { HandoffAsk, Question } from "../../../contracts/agent-harness@1/types.js";
import type { Session } from "../contracts.js";
import type { ActiveRun } from "../state.js";
import type { Deps } from "./deps.js";
import { repoFor } from "./context.js";
import type { runtimeFor } from "./harnesses.js";
import { recordOf } from "./threads.js";

/** The point when the repository (or the project) sets none, in tokens. */
const DEFAULT_HANDOFF_TOKENS = 300_000;
/** A model whose window the harness does not give is read as this one. */
const UNKNOWN_WINDOW = 200_000;

type Runtime = ReturnType<typeof runtimeFor>;

/** The lead's rotation, kept on the run: the session it is for, its number, its point, and how far its rotation went. */
export interface Rotation {
  session: string;
  /** The task's session number (the record's `sessions`). */
  n: number;
  /** The run's lead handed off before this session. A correction, a retry and a plan's phase go on with the task's count too, and nobody handed off. */
  handed?: true;
  point: number;
  /** The task's last allowed session (`limits.max_sessions`): its handoff ends the run. */
  last?: true;
  /** The core asked this session to hand off (a pause, a budget): set with the `handoff` op's `ask`. */
  ask?: HandoffAsk;
  /** The session's context tokens at its last read (the views' `session.tokens`). */
  tokens?: number;
  /** When the core asked (ISO): a pause's 10 minutes count from it. */
  asked_at?: string;
  /** When agentd first read the session's handoff (ISO): the subagents' 5 minutes count from it. */
  seen_at?: string;
  /** A restart resumes a rotation cut in half: the handoff's stored number, the cost settled, the subagents stopped. */
  stored?: number;
  settled?: true;
  stopped?: string[];
  /** The lead's accepted questions (`ask_people`), checked and masked when agentd first read them. */
  questions?: Question[];
  /** The session reported questions that failed the check: logged once, the session rotates as if it had none. */
  malformed?: true;
}

declare module "../state.js" {
  interface ActiveRun {
    /** The lead's rotation (`daemon/handoffpoint.ts`): a build's or a correction's lead session only. */
    rotation?: Rotation;
  }
}

/** The run's rotation for its current session, when it has a well-formed one (agentd's state is read as data). */
export function rotationOf(active: ActiveRun): Rotation | null {
  const rotation = active.rotation as unknown;
  if (rotation === null || typeof rotation !== "object") return null;
  const r = rotation as Rotation;
  if (r.session !== active.session_id || !Number.isInteger(r.n) || r.n < 1 || !Number.isInteger(r.point) || r.point < 1) return null;
  return r;
}

/** Keeps the session's context tokens on its rotation at each read, for the views. */
export function noteContext(active: ActiveRun, info: Pick<Session, "context">): void {
  const rotation = rotationOf(active);
  const tokens = info.context?.tokens;
  if (rotation && typeof tokens === "number" && Number.isFinite(tokens) && tokens >= 0) rotation.tokens = Math.round(tokens);
}

/** The tokens the task's config asks for: a project task's project's, else its repository's, else the default. */
export function handoffTokensOf(d: Deps, active: ActiveRun): number {
  const project = active.project === undefined ? undefined : d.config.projects.find((entry) => entry.name === active.project);
  return project?.handoff_tokens ?? repoFor(d, active.repo)?.handoff_tokens ?? DEFAULT_HANDOFF_TOKENS;
}

/** At most 70% of the window (60% when the reminder comes at the turn's end), an unknown window read as 200,000. */
export function capPoint(tokens: number, window: number | null | undefined, reminder: "tool" | "turn" | undefined): number {
  const known = typeof window === "number" && Number.isFinite(window) && window > 0 ? window : UNKNOWN_WINDOW;
  return Math.max(1, Math.min(tokens, Math.floor(known * (reminder === "turn" ? 0.6 : 0.7))));
}

/** The model's window from the harness's catalog; null when it gives none or cannot be asked. */
async function windowOf(runtime: Runtime, model: string): Promise<number | null> {
  const plain = model.split("#")[0] ?? model;
  const slash = plain.indexOf("/");
  if (slash <= 0) return null;
  const provider = plain.slice(0, slash);
  const id = plain.slice(slash + 1);
  try {
    const catalog = await runtime.catalog({ provider, query: id });
    const found = catalog.models.find((entry) => entry.provider === provider && entry.id === id);
    return typeof found?.context === "number" ? found.context : null;
  } catch {
    return null;
  }
}

async function reminderOf(runtime: Runtime): Promise<"tool" | "turn" | undefined> {
  try {
    const { reminder } = await runtime.health();
    return reminder === "turn" || reminder === "tool" ? reminder : undefined;
  } catch {
    return undefined;
  }
}

/** The point a new lead session is created with. */
export async function handoffPointFor(d: Deps, active: ActiveRun, runtime: Runtime, model: string): Promise<number> {
  const [window, reminder] = await Promise.all([windowOf(runtime, model), reminderOf(runtime)]);
  return capPoint(handoffTokensOf(d, active), window, reminder);
}

/**
 * The session counted in the task (its record's `sessions`) and kept on the run; the one numbered `max_sessions` (and
 * each multiple of it, after a resume) is told it is the last (the `handoff` op's `last`). Saved by the caller.
 */
export async function noteRotatingSession(d: Deps, active: ActiveRun, runtime: Runtime, session: string, point: number): Promise<void> {
  const record = recordOf(d, active);
  const n = (record?.sessions ?? 0) + 1;
  if (record) record.sessions = n;
  // every `max_sessions`th session is a last one: a resume after the limit's pause gives as many more
  const last = n % d.config.limits.max_sessions === 0;
  // the run had a lead's session already: that one handed off
  const handed = active.rotation !== undefined;
  active.rotation = { session, n, ...(handed ? { handed: true as const } : {}), point, ...(last ? { last: true as const } : {}) };
  if (!last) return;
  try {
    await runtime.handoff({ id: session, last: true });
  } catch (error) {
    d.log({ level: "warn", msg: "could not mark the task's last session", session_id: session, error: String(error) });
  }
}
