/**
 * A task's state machine, as data: for each state, the events it takes and the state each leads to,
 * the word a person reads for it (`/abox status`, a reply), and the verbs a person can use now (the views and
 * `daemon/stale.ts` read them). Pure: no I/O. `setState` (`daemon/threads.ts`) asks `decide`; a change not in the
 * table is logged and still made, so a bug never stops a run.
 */
import type { TaskState } from "./contracts.js";

export type { TaskState };

/**
 * What a `waiting` task waits on: the answers to its questions, a person raising its budget, a person
 * confirming a change to a decision (`confirm`), a person approving its plan (`approval`), or a person
 * approving the push of a change with security-sensitive files (`push`).
 */
export type WaitOn = "answers" | "budget" | "confirm" | "approval" | "push";

export type TaskEvent =
  | "claim"
  | "queue"
  | "start"
  | "phase"
  | "wait"
  | "answer"
  | "deliver"
  | "correct"
  | "merged"
  | "closed"
  | "done"
  | "block"
  | "release"
  | "stop"
  | "retry"
  | "recover"
  | "pause"
  | "resume"
  | "go"
  | "hold"
  | "confirm"
  // A plan's start, as a claim's; a revision run of a plan waiting for approval
  | "plan"
  | "revision";

/** A verb a person can use on the task now; `message` is a plain `/abox TEXT`, its meaning in `message`. */
export type TaskVerb = "stop" | "status" | "retry" | "message" | "pause" | "resume" | "go";

/**
 * What a plain message does in a state (`steer`: a message for the run, or for the queued start; `confirm`: a yes or
 * a no to a change to a decision; `revise-plan`: a change to a plan waiting for approval; `change`:
 * a change to the work that waits for its push).
 */
export type MessageMeaning = "start" | "steer" | "answer" | "correct" | "retry" | "confirm" | "revise-plan" | "change";

/** An event's next state: one state, any of several (the caller names which), or the state the task left (`back`). */
type Target = TaskState | readonly TaskState[] | "back";

interface StateRow {
  /** The state's word to a person (`/abox status`, a reply). */
  words: string;
  /** The verbs a person can use now. */
  verbs: readonly TaskVerb[];
  /** What a plain message does, when `verbs` has `message`. */
  message?: MessageMeaning;
  on: Partial<Record<TaskEvent, Target>>;
}

const START: StateRow["on"] = { claim: "working", queue: "queued", plan: ["working", "queued"] };

/**
 * The transition table. `pause` enters `paused` from `working`, `queued` and `waiting`; `resume` leaves it.
 * `done`: a run's end; from any other state, its thread's close (`pruneClosedThreads` says the state it leaves,
 * so the source takes that state's mark off the closed thread). `merged`, `closed`: the task's change ended, in review or
 * while the task waits or is paused.
 */
export const TASK_TABLE: Readonly<Record<TaskState, StateRow>> = {
  // an idle task with a record is one taken back before it ran (unqueued, released): it reads stopped
  idle: { words: "stopped", verbs: ["message"], message: "start", on: { ...START, done: "done" } },
  queued: {
    words: "queued",
    verbs: ["message", "stop"],
    message: "steer",
    // `release`: a queued start taken back (its entry dropped); `stop`: a person's unqueue
    on: { start: "working", resume: "working", stop: "back", release: "back", queue: "queued", pause: "paused", hold: "waiting", done: "done" },
  },
  working: {
    words: "working",
    verbs: ["message", "stop", "status"],
    message: "steer",
    on: {
      phase: "working",
      wait: "waiting",
      deliver: "review",
      done: "done",
      block: "blocked",
      release: "back",
      stop: "cancelled",
      recover: "blocked",
      queue: "queued",
      pause: "paused",
    },
  },
  // A task waiting on its budget (`on: budget`) takes `resume`, `stop` and `status`; one waiting
  // on a confirmation (`on: confirm`) a yes or a no, and `stop` (`verbsOf`). `go`: the recommended answers taken;
  // on a plan (`on: approval`) its approval, and `revision`: a person's message revises the plan
  waiting: {
    words: "waiting for answers",
    verbs: ["message", "go", "stop"],
    message: "answer",
    // `confirm`: a yes or a no taken back to the state the hold left (`hold`: a task with no run holds at once)
    on: {
      answer: "working",
      go: ["working", "queued"],
      revision: "working",
      resume: ["working", "queued"],
      stop: "cancelled",
      queue: "queued",
      pause: "paused",
      confirm: "back",
      hold: "waiting",
      merged: "done",
      closed: "blocked",
      done: "done",
    },
  },
  // `resume`: a new run of the task from its kept work (a busy slot queues it); `stop`: cancelled, the work kept
  paused: { words: "paused", verbs: ["resume", "stop", "status"], on: { resume: ["working", "queued"], stop: "cancelled", queue: "queued", hold: "waiting", merged: "done", closed: "blocked", done: "done" } },
  review: {
    words: "review",
    verbs: ["message"],
    message: "correct",
    // `release`: the change is gone, the task leaves review (a claim starts afresh)
    on: { correct: "working", merged: "done", closed: "blocked", stop: "cancelled", release: "idle", queue: "queued", hold: "waiting", done: "done" },
  },
  // `retry` to `waiting`: a plan that waited for approval waits for it again, with no run
  blocked: { words: "blocked", verbs: ["message"], message: "retry", on: { retry: ["working", "queued", "waiting"], stop: "cancelled", queue: "queued", hold: "waiting", done: "done" } },
  cancelled: { words: "stopped", verbs: ["message"], message: "start", on: { ...START, retry: ["working", "queued", "waiting"], done: "done" } },
  done: { words: "done", verbs: [], on: START },
};

type Decision = { to: TaskState } | { refused: string };

/** The state `event` leads `state` to (the first of several; `back`: the state it left), or why it is refused. */
export function decide(state: TaskState, event: TaskEvent, back?: TaskState): Decision {
  const target = TASK_TABLE[state].on[event];
  if (target === undefined) return { refused: `a ${state} task takes no ${event}` };
  if (target === "back") return back === undefined ? { refused: `a ${event} of a ${state} task needs the state it left` } : { to: back };
  return { to: typeof target === "string" ? target : (target[0] as TaskState) };
}

/** Whether the table has this change: `event` takes `from` to `to` (`back`: any state it left). */
export function allows(from: TaskState, event: TaskEvent, to: TaskState): boolean {
  const target = TASK_TABLE[from].on[event];
  if (target === undefined) return false;
  if (target === "back") return true;
  return typeof target === "string" ? target === to : target.includes(to);
}

/** The event a claim's or a correction's start takes from the task's state: a queued one starts, a blocked or cancelled one retries. */
export function startEvent(state: TaskState, intent: "claim" | "correct"): TaskEvent {
  if (state === "queued") return "start";
  if (state === "paused") return "resume";
  if (state === "blocked" || state === "cancelled") return "retry";
  return intent;
}

/** The state a channel shows for the task's (a queued task shows working; idle, cancelled and done show none). */
export function shownAs(state: TaskState): TaskState {
  if (state === "queued") return "working";
  return state === "cancelled" || state === "done" ? "idle" : state;
}

/** The verbs of a task waiting on its budget: no message, a resume. */
const BUDGET_VERBS: readonly TaskVerb[] = ["resume", "stop", "status"];
/** The verbs of a task waiting on a confirmation: a yes or a no, a stop. */
const CONFIRM_VERBS: readonly TaskVerb[] = ["message", "stop"];
const WAIT_WORDS: Record<WaitOn, string> = {
  answers: "waiting for answers",
  budget: "waiting for budget",
  confirm: "waiting for a yes or a no",
  approval: "waiting for approval",
  push: "waiting for approval to push",
};

/** A state's words for a person: a `waiting` task says what it waits on. */
export function stateWords(state: TaskState, on?: WaitOn): string {
  return state === "waiting" && on !== undefined ? WAIT_WORDS[on] : TASK_TABLE[state].words;
}

/** The verbs of a plan waiting for approval: a message revises it, `go` approves it. */
const APPROVAL_VERBS: readonly TaskVerb[] = ["message", "go", "stop", "pause"];

/** The verbs of a change waiting for its push: `go` pushes it, a message changes it. */
const PUSH_VERBS: readonly TaskVerb[] = ["message", "go", "stop"];

/** The verbs a person can use on a task in this state (a `waiting` one's `on`), and what a plain message does. */
export function verbsOf(state: TaskState, on?: WaitOn): { verbs: readonly TaskVerb[]; message?: MessageMeaning } {
  if (state === "waiting" && on === "budget") return { verbs: BUDGET_VERBS };
  if (state === "waiting" && on === "confirm") return { verbs: CONFIRM_VERBS, message: "confirm" };
  if (state === "waiting" && on === "approval") return { verbs: APPROVAL_VERBS, message: "revise-plan" };
  if (state === "waiting" && on === "push") return { verbs: PUSH_VERBS, message: "change" };
  const row = TASK_TABLE[state];
  return { verbs: row.verbs, ...(row.message !== undefined ? { message: row.message } : {}) };
}

/**
 * The state a channel shows taken as the core's when an admin changed it by hand (`adopt`), unless a run is in flight
 * on the thread. A shown state agrees with the core's when it is the one the channel shows for it (`shownAs`).
 */
export function adoptedState(own: TaskState, shown: TaskState | undefined, runHere: boolean): TaskState {
  if (runHere || shown === undefined || shown === own || shown === shownAs(own)) return own;
  return shown;
}
