/** What a task can be, as the triager says it. Only the drawings read it: it decides nothing. */
const TASK_TYPES = ["bug", "feature", "refactor", "docs", "chore"] as const;
export type TaskType = (typeof TASK_TYPES)[number];

/** A word of the list, or null for anything else a model may have written. */
export const taskTypeOf = (value: unknown): TaskType | null => TASK_TYPES.find((type) => type === value) ?? null;
