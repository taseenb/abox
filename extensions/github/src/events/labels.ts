/**
 * The thread states as an issue's `agent:*` labels. The core's state is the truth; the labels its projection
 * (`statusCalls`), and a label an admin sets by hand is the state the issue shows (`shownOf`).
 */
import type { ThreadMarks, TaskState } from "../../contracts/trigger@1/types.ts";

interface LabelSpec {
  name: string;
  color: string;
  description: string;
}

/**
 * The five marks (trigger@1's `ThreadMarks`). An issue waiting on a person (triage's questions) is `agent:waiting`, a
 * draft PR is `agent:review`; `agent:paused` a paused task.
 */
const LABELS = {
  working: { name: "agent:working", color: "fbca04", description: "An abox run is active" },
  waiting: {
    name: "agent:waiting",
    color: "d93f0b",
    description: "Waiting for a person: answers, approval or a decision",
  },
  paused: { name: "agent:paused", color: "bfbfbf", description: "Paused; resume with /abox resume" },
  review: { name: "agent:review", color: "1d76db", description: "Draft PR open; waiting for a human" },
  blocked: { name: "agent:blocked", color: "b60205", description: "Error or limit reached; needs a human" },
} satisfies Record<keyof ThreadMarks, LabelSpec>;

/** The labels `prepare` makes when missing: the five. */
export const ALL_LABELS: LabelSpec[] = [
  LABELS.working,
  LABELS.waiting,
  LABELS.paused,
  LABELS.review,
  LABELS.blocked,
];

/** A task state's label (trigger@1's table: `queued` shows working); the others (idle, cancelled, done) have none. */
export const STATUS_LABEL: Partial<Record<TaskState, string>> = {
  working: LABELS.working.name,
  queued: LABELS.working.name,
  waiting: LABELS.waiting.name,
  paused: LABELS.paused.name,
  review: LABELS.review.name,
  blocked: LABELS.blocked.name,
};

/** The marks a reply names (trigger@1 `health`'s `marks`): the five labels. */
export const MARKS: ThreadMarks = {
  working: LABELS.working.name,
  waiting: LABELS.waiting.name,
  paused: LABELS.paused.name,
  review: LABELS.review.name,
  blocked: LABELS.blocked.name,
};

/** The label that wins when an issue has several (routing's priority). */
const SHOWN_PRIORITY: Array<[string, TaskState]> = [
  [LABELS.working.name, "working"],
  // a failed correction leaves `agent:review` beside `agent:blocked`; the block is what a mention must clear
  [LABELS.blocked.name, "blocked"],
  [LABELS.waiting.name, "waiting"],
  [LABELS.paused.name, "paused"],
  [LABELS.review.name, "review"],
];

/** The state an issue's labels show: the `agent:*` label of the highest priority, `idle` for none. */
export function shownOf(labels: readonly string[]): TaskState {
  for (const [name, state] of SHOWN_PRIORITY) {
    if (labels.includes(name)) return state;
  }
  return "idle";
}

type LabelCall = ["add" | "remove", string];

/**
 * A status's label writes, each one made for that step, in its order (`issue edit N --add-label`
 * or `--remove-label`, one label each, none read first):
 * - `undo` (a start taken back): `working` goes first, then a re-triage's `waiting` (`agent:waiting`) comes back
 *   (a retry's block and a correction's review were never taken away);
 * - into `working` from `blocked` (a retry's run admitted): the block goes, `working` shows since its start;
 * - from `review` to `done` or `blocked` (the change merged or closed): `working` and `review` go, then a closed change's
 *   `blocked` shows;
 * - from `waiting` or `paused` to `blocked` (the change closed): as any other, and `review` goes too;
 * - any other: the new state's label shows, then the left one's goes (none for a state without a label, or no `from`).
 *   A task that ends (`cancelled`, `done`) loses the mark of the state it left, and `review`: a correction keeps that one
 *   while it works, waits or is paused, and an ended task that showed it would be read as in review again.
 */
export function statusCalls(body: { state: TaskState; from?: TaskState; undo?: boolean }): LabelCall[] {
  const to = STATUS_LABEL[body.state];
  const left = body.from === undefined ? undefined : STATUS_LABEL[body.from];
  if (body.undo) {
    return [...(left ? [["remove", left] as LabelCall] : []), ...(body.state === "waiting" && to ? [["add", to] as LabelCall] : [])];
  }
  if (body.state === "working" && body.from === "blocked") return [["remove", LABELS.blocked.name]];
  if (body.from === "review" && (body.state === "done" || body.state === "blocked")) {
    return [["remove", LABELS.working.name], ["remove", LABELS.review.name], ...(to ? [["add", to] as LabelCall] : [])];
  }
  const closed = body.state === "blocked" && (body.from === "waiting" || body.from === "paused");
  const ended = left !== undefined && left !== LABELS.review.name && (body.state === "cancelled" || body.state === "done" || closed);
  return [
    ...(to ? [["add", to] as LabelCall] : []),
    ...(left && left !== to ? [["remove", left] as LabelCall] : []),
    ...(ended ? [["remove", LABELS.review.name] as LabelCall] : []),
  ];
}
