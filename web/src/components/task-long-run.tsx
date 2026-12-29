import type { OpTaskView } from "@api/types";

import { Time } from "@/components/time";
import { formatUsd } from "@/lib/format";

/**
 * A count of tokens as `abox tasks TASK` prints it: "182k" from 182,000 (rounded), the count itself under a thousand.
 */
export const formatTokens = (n: number): string => (n < 1000 ? String(n) : `${Math.floor((n + 500) / 1000)}k`);

/** The lead's session: "Agent's session 3 · 182k of 300k" (its context's tokens of its handoff point). */
export const sessionLine = (session: NonNullable<OpTaskView["session"]>): string =>
  `Agent's session ${session.n} · ${formatTokens(session.tokens)} of ${formatTokens(session.point)}`;

/** The task's budget: "$2.04 of $12.00". */
export const budgetLine = (budget: NonNullable<OpTaskView["budget"]>): string => `${formatUsd(budget.spent_usd)} of ${formatUsd(budget.limit_usd)}`;

/** Who paused the task, or the session limit that paused it. */
export const pausedLine = (paused: NonNullable<OpTaskView["paused"]>): string =>
  paused.reason === "limit" ? "Paused at the limit of agent sessions." : `Paused by ${paused.by}.`;

/** The header's line for a long run: the session, the budget, and who paused the task and when. Nothing when it has none. */
export function TaskLongRun({ task }: { task: Pick<OpTaskView, "session" | "budget" | "paused"> }) {
  if (task.session === undefined && task.budget === undefined && task.paused === undefined) return null;
  return (
    <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-meta text-muted-foreground" aria-label="Long run">
      {task.session !== undefined ? <span>{sessionLine(task.session)}</span> : null}
      {task.budget !== undefined ? <span>Budget {budgetLine(task.budget)}</span> : null}
      {task.paused !== undefined ? (
        <span>
          {pausedLine(task.paused)} <Time value={task.paused.at} />
        </span>
      ) : null}
    </p>
  );
}
