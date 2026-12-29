import type { OpTaskState, OpTaskView } from "@api/types";

import { StatusBadge } from "@/components/ui/status";
import type { Tone } from "@/lib/tones";

const TONES: Record<OpTaskState, Tone> = {
  idle: "neutral",
  queued: "info",
  working: "running",
  waiting: "warn",
  paused: "paused",
  review: "info",
  blocked: "error",
  cancelled: "neutral",
  done: "ok",
};

/** The words for a task's state: idle and cancelled tasks read "stopped", as `abox tasks` shows them. */
const WORDS: Record<OpTaskState, string> = {
  idle: "stopped",
  queued: "queued",
  working: "working",
  waiting: "waiting",
  paused: "paused",
  review: "in review",
  blocked: "blocked",
  cancelled: "stopped",
  done: "done",
};

/** A task's page: its key (`SOURCE:THREAD`) url-encoded. */
export const taskPath = (key: string): string => `/tasks/${encodeURIComponent(key)}`;

/** What the task waits on, in words: answers, or its turn in the queue. Null when it waits on nothing. */
export function waitsOn(task: Pick<OpTaskView, "on" | "position">): string | null {
  if (task.on === "answers") return "It waits for answers on its thread.";
  if (task.on === "budget") return "It reached its budget. Resume it to add to the budget.";
  if (task.on === "confirm") return "A change to a decision waits for a yes or a no on its thread.";
  if (task.on === "approval") return "Its plan waits for a person's approval.";
  if (task.on === "push") return "Its change touches security-sensitive files. Approve it before abox pushes it.";
  if (task.position !== undefined) return `It is number ${task.position} in the queue.`;
  return null;
}

/** A task waiting on its budget: paused until a person resumes it, so it has the paused tone. */
const budgetWait = (task: Pick<OpTaskView, "state" | "on">): boolean => task.state === "waiting" && task.on === "budget";

/** A change held before its push names what it waits for: it goes on only when a person approves it. */
const pushWait = (task: Pick<OpTaskView, "state" | "on">): boolean => task.state === "waiting" && task.on === "push";

const stateWords = (task: Pick<OpTaskView, "state" | "on">): string =>
  budgetWait(task) ? "waiting for budget" : pushWait(task) ? "waiting for approval" : WORDS[task.state];

/** The state as a badge, and the phase beside it when the task has one. */
export function TaskState({ task }: { task: Pick<OpTaskView, "state" | "phase" | "on"> }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      <StatusBadge tone={budgetWait(task) ? "paused" : TONES[task.state]}>{stateWords(task)}</StatusBadge>
      {task.phase !== undefined ? <span className="text-label text-muted-foreground">{task.phase}</span> : null}
    </span>
  );
}
