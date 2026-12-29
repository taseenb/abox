/**
 * A task's plan, kept on its record as `plan`, and forgotten with it. Validated on load: a malformed field is dropped;
 * a plan with no valid stage or folder goes whole.
 */
import { MAX_PLAN_BOXES, MAX_PLAN_ESTIMATE, MAX_PLAN_PHASES, MAX_PLAN_TITLE, PHASE_FILE } from "./run/planfiles.js";

export type PlanStage = "planning" | "approval" | "phases" | "done";
const PLAN_STAGES: readonly PlanStage[] = ["planning", "approval", "phases", "done"];

/** Whether the task's run writes a plan (a first one, or a revision), and so ends at the lead: never a phase's build. */
export const writesPlan = (plan: { stage: PlanStage } | undefined): boolean => plan?.stage === "planning" || plan?.stage === "approval";

/** A folder's length, a reason's (characters), and the most extra runs a phase is given. */
const MAX_PLAN_DIR = 200;
export const MAX_PLAN_INVALID = 500;
const MAX_PLAN_AGAIN = 5;
const MAX_PLAN_URL = 500;

export interface PlanPhaseState {
  file: string;
  /** Masked (`postable`) before it is stored, cut at 80 characters. */
  title: string;
  done: number;
  total: number;
}

export interface TaskPlan {
  stage: PlanStage;
  /** The plan's folder in the repository (`run/planfiles.ts` `planDir`). */
  dir: string;
  /** The plan's draft change, and its link (a project member's draft names it). */
  change?: string;
  url?: string;
  /** The phase running or next (from 1). */
  phase?: number;
  phases?: PlanPhaseState[];
  gates?: "phase";
  /** Who approved it (a source's person id, or `admin`), when, and the budget set (USD; 0: no limit). */
  approved?: { by: string; at: string; budget: number };
  /** The current phase's extra runs. */
  again?: number;
  /** Why the plan read from the pushed commit is not valid (masked before it is stored). */
  invalid?: string;
  /** The README's `Budget: $N` (USD): an approval's budget when its `go` names none. */
  estimate?: number;
  /** The last phase dropped the folder (`keep_plan: false`): its counts are stale, the folder gone. */
  dropped?: true;
  /**
   * The task is blocked with the plan's own block (`planBlocked`: the planner wrote no file); any other state forgets
   * it (`setState`).
   */
  unwritten?: true;
  /**
   * The phase waits for budget before its session (a retry: `retryWaits`; the next phase: `continuePhases`): its resume
   * opens the phase from its prompt. Kept while the task waits, is queued or is paused (`setState`).
   */
  retried?: true;
}

/** Whether the task's runs spend its approved plan's budget: approved, and its last phase not delivered. */
export const spendsPlanBudget = (plan: TaskPlan | undefined): plan is TaskPlan => plan?.approved !== undefined && plan.stage !== "done";

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";
const isIsoTime = (value: unknown): value is string => typeof value === "string" && Number.isFinite(Date.parse(value));
const isWhole = (value: unknown, min: number, max: number): value is number =>
  typeof value === "number" && Number.isSafeInteger(value) && value >= min && value <= max;

/** A relative path inside the repository: no leading `/` or `-`, no empty, `.` or `..` part, no control character. */
export function isPlanDir(value: unknown): value is string {
  if (!isText(value) || value.length > MAX_PLAN_DIR || value.startsWith("/") || value.startsWith("-")) return false;
  if (/[\u0000-\u001f\u007f\\]/.test(value)) return false;
  return value.split("/").every((part) => part !== "" && part !== "." && part !== ".." && part !== ".git");
}

function validPhase(value: unknown): PlanPhaseState | null {
  if (!isObject(value) || typeof value.file !== "string" || !PHASE_FILE.test(value.file) || typeof value.title !== "string") return null;
  if (value.title.length > MAX_PLAN_TITLE * 2 || !isWhole(value.total, 1, MAX_PLAN_BOXES) || !isWhole(value.done, 0, value.total)) return null;
  return { file: value.file, title: value.title, done: value.done, total: value.total };
}

/** The phases, all well-formed (1 to 12) or none. */
function validPhases(value: unknown): PlanPhaseState[] | undefined {
  if (!Array.isArray(value) || value.length === 0 || value.length > MAX_PLAN_PHASES) return undefined;
  const phases = value.map(validPhase);
  return phases.every((phase): phase is PlanPhaseState => phase !== null) ? phases : undefined;
}

function validApproved(value: unknown): TaskPlan["approved"] {
  if (!isObject(value) || !isText(value.by) || !isIsoTime(value.at)) return undefined;
  if (typeof value.budget !== "number" || !Number.isFinite(value.budget) || value.budget < 0) return undefined;
  return { by: value.by, at: value.at, budget: value.budget };
}

/** The record's `plan` at a load. */
export function validPlan(value: unknown): TaskPlan | undefined {
  if (!isObject(value) || !PLAN_STAGES.includes(value.stage as PlanStage) || !isPlanDir(value.dir)) return undefined;
  const phases = validPhases(value.phases);
  const phase = isWhole(value.phase, 1, phases?.length ?? MAX_PLAN_PHASES) ? value.phase : undefined;
  const approved = validApproved(value.approved);
  return {
    stage: value.stage as PlanStage, dir: value.dir,
    ...(isText(value.change) ? { change: value.change } : {}),
    ...(isText(value.url) && value.url.length <= MAX_PLAN_URL && /^https?:\/\/\S+$/.test(value.url) ? { url: value.url } : {}),
    ...(phase !== undefined ? { phase } : {}),
    ...(phases ? { phases } : {}),
    ...(value.gates === "phase" ? { gates: "phase" as const } : {}),
    ...(approved ? { approved } : {}),
    ...(isWhole(value.again, 1, MAX_PLAN_AGAIN) ? { again: value.again } : {}),
    ...(isText(value.invalid) ? { invalid: value.invalid.slice(0, MAX_PLAN_INVALID) } : {}),
    ...(isWhole(value.estimate, 1, MAX_PLAN_ESTIMATE) ? { estimate: value.estimate } : {}),
    ...(value.dropped === true ? { dropped: true as const } : {}),
    ...(value.unwritten === true ? { unwritten: true as const } : {}),
    ...(value.retried === true ? { retried: true as const } : {}),
  };
}
