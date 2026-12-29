// run-state@1's types (README.md has each operation). The core provides this contract (agentd) and an extension's
// service consumes it. The box's Node runs this file with type stripping: no enum, no namespace, no parameter
// property, `import type` for a type.

/** A run's phase: an agent turn (triaging, planning, building, correcting), its delivery, or waiting to start. */
export type RunPhase = "triaging" | "planning" | "building" | "delivering" | "correcting" | "waiting";

/** A task's state (trigger@1's): a thread's work as the core holds it, across its runs. */
export type TaskState = "idle" | "queued" | "working" | "waiting" | "paused" | "review" | "blocked" | "cancelled" | "done";

/** What the stalled-run check did: interrupted the silent turn, nudged it, or blocked the run. */
export type StallAction = "interrupted" | "nudged" | "blocked";

/** A run in flight: ids, its phase and its times; never its cost, its prompts or the agents' words. */
export interface RunInFlight {
  run_id: string;
  /** The event source's id, and its thread (opaque: the source's own form). */
  source: string;
  thread: string;
  repo: string;
  /** The project's name, for a project's run. */
  project?: string;
  /** The id of the harness the run uses. */
  harness?: string;
  phase: RunPhase;
  started_at: string;
  /** When its agents last did something (a message, a tool call or result); absent before the first. */
  last_activity_at?: string;
  /** Set while the stalled-run check acts on its turn: since when, and when it was nudged. */
  stalled?: { at: string; nudged_at?: string };
}

/**
 * A planned task's plan: where it is (`stage`: being written, waiting for approval, its phases running, all
 * done), the phase in progress (1 up), the number of phases, the steps ticked and all its steps, and `gates: "phase"`
 * when it waits for approval after each phase. Numbers only: never a title or a text.
 */
export interface PlanSummary {
  stage: "planning" | "approval" | "phases" | "done";
  phase?: number;
  phases: number;
  done: number;
  total: number;
  gates?: "phase";
}

/**
 * A task: a thread's work, not `idle` or `done`, its state and since when; never its cost or a text. `on`: what a
 * `waiting` task waits on (`answers` to its questions; `budget`: a person raises its budget; `confirm`: a person
 * confirms a change to a decision; `approval`: a person approves its plan; `push`: a person approves the push of its
 * security-sensitive change); `phase`: a `working` task's run's (a task whose run waits for a slot is `queued`); `plan`:
 * a planned task's plan.
 */
export interface Task {
  source: string;
  thread: string;
  repo: string;
  project?: string;
  state: TaskState;
  on?: "answers" | "budget" | "confirm" | "approval" | "push";
  phase?: Exclude<RunPhase, "waiting">;
  run_id?: string;
  plan?: PlanSummary;
  since: string;
}

/** A moment: a run started, entered a phase, the stalled-run check acted, it ended; or a task changed its state. */
export type MomentKind = "started" | "phase" | "stalled" | "ended" | "task";

export interface Moment {
  /** Rises by one per moment from 1 at the provider's start (`epoch`). */
  seq: number;
  at: string;
  kind: MomentKind;
  /** Every kind's run; a `task` moment's when a run holds the task, else absent. */
  run_id?: string;
  source: string;
  thread: string;
  repo: string;
  /** started and phase: the phase entered. */
  phase?: RunPhase;
  /** stalled: what the check did. */
  action?: StallAction;
  /** ended: `delivered`, `needs-info`, `answered`, ... (the run's verdict), `blocked` or `released`. */
  outcome?: string;
  /** ended blocked: the cause's class (`stalled`, `timeout`, `tests`, `budget-run`, ...), never the reason's text. */
  class?: string;
  /** task: the state entered, and the state it left. */
  state?: TaskState;
  from?: TaskState;
}

/** GET /health. `epoch` changes when the provider restarts: a consumer reads `runs` again and its cursor goes to 0. */
export interface HealthAnswer {
  status: "ok";
  epoch: string;
}

/** GET /runs: every run in flight, oldest first. */
export interface RunsAnswer {
  epoch: string;
  runs: RunInFlight[];
}

/** GET /tasks: every task not `idle` or `done`, the oldest state first. */
export interface TasksAnswer {
  epoch: string;
  tasks: Task[];
}

/**
 * GET /events?after=SEQ (no `after`: 0): the moments with a `seq` above it, oldest first, at most EVENTS_MAX; `next`
 * is the `after` of the next question (the last `seq` given, else `after`). An `after` past the newest moment is a
 * cursor of another epoch, read as 0. `gap` is true when moments after `after` were dropped from the provider's ring.
 */
export interface EventsAnswer {
  epoch: string;
  events: Moment[];
  next: number;
  gap: boolean;
}

/** The most moments one answer holds. */
export const EVENTS_MAX = 200;

/** The moments the provider keeps: the newest, a ring. */
export const EVENTS_KEPT = 1000;

/** The contract's operations, by the route each serves. */
export const RUN_STATE_ROUTES = {
  health: ["GET", "/health"],
  runs: ["GET", "/runs"],
  tasks: ["GET", "/tasks"],
  events: ["GET", "/events"],
} as const;
