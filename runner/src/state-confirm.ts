/**
 * A change to a task's decision log that waits for a person's yes or no (`daemon/confirm.ts`): the decisions it changes
 * and their new answers (masked and cut), who asked and when, the state the task left (`from`; `working`: a run held),
 * the batch (cut as a steer), and whether the "reply yes or no" reply was posted, the hold taken, or the answer given
 * (a resume that waits for a slot). Validated on load: a malformed one is dropped.
 */
import type { TaskState } from "./contracts.js";
import { MAX_INBOX_TEXT } from "./state-inbox.js";

/** The changes one confirmation holds, and a new answer's length. */
export const MAX_CONFIRM_CHANGES = 10;
export const MAX_CONFIRM_NOW = 2_000;

/** The states a hold leaves: a run's (`working`), a queued start's, and the engaged states with no run. */
const CONFIRM_FROM: readonly TaskState[] = ["working", "queued", "waiting", "paused", "review", "blocked"];

export interface PendingConfirm {
  changes: Array<{ n: number; now: string }>;
  by: string;
  at: string;
  from: TaskState;
  text: string;
  /** The task holds (its run ended kept, or it had none). */
  held?: true;
  /** The answer, given while the resume waits for a slot. */
  decided?: "yes" | "no";
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const isText = (value: unknown): value is string => typeof value === "string" && value !== "";

export function validConfirm(value: unknown): PendingConfirm | undefined {
  if (!isObject(value) || !Array.isArray(value.changes) || !isText(value.by) || !isText(value.at) || !Number.isFinite(Date.parse(value.at))) return undefined;
  if (!CONFIRM_FROM.includes(value.from as TaskState) || typeof value.text !== "string" || value.text.length > MAX_INBOX_TEXT) return undefined;
  const changes = value.changes.filter((entry): entry is { n: number; now: string } =>
    isObject(entry) && typeof entry.n === "number" && Number.isSafeInteger(entry.n) && entry.n > 0 && isText(entry.now) && entry.now.length <= MAX_CONFIRM_NOW);
  if (changes.length === 0 || changes.length !== value.changes.length || changes.length > MAX_CONFIRM_CHANGES) return undefined;
  return {
    changes: changes.map((entry) => ({ n: entry.n, now: entry.now })),
    by: value.by, at: value.at, from: value.from as TaskState, text: value.text,
    ...(value.held === true ? { held: true as const } : {}),
    ...(value.decided === "yes" || value.decided === "no" ? { decided: value.decided } : {}),
  };
}
