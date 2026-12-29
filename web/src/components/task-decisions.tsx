import type { OpDecision, OpTaskDecisions, OpTaskDetail } from "@api/types";
import { useQuery } from "@tanstack/react-query";

import { Loading, LoadFailed } from "@/components/states";
import { Time } from "@/components/time";
import { api } from "@/lib/api";

/**
 * A task's decision log (read with task.decisions) and its open round, the explorer's question on its thread, and the
 * messages read as talk between people. The words are the people's and the models' (agentd masked them when it stored
 * them): they are shown as plain text, never as HTML or markdown, and never styled from their text.
 */

/** The newest entries the list shows; a line counts the rest. */
export const DECISIONS_SHOWN = 20;

/** One entry as `abox tasks TASK` prints it: "3. Database: Postgres (yes, alice)", an open one "open". */
export function decisionLine(entry: OpDecision, asked?: string): string {
  let line = `${entry.n}. ${entry.topic}: `;
  if (entry.answer === undefined) line += "open";
  else {
    const who = [entry.how, entry.person].filter((word): word is string => word !== undefined && word !== "");
    line += who.length > 0 ? `${entry.answer} (${who.join(", ")})` : entry.answer;
  }
  if (asked !== undefined) line += ` · change asked: ${asked} (waiting for yes or no)`;
  return line;
}

/** "4", "4 and 5", "4, 5 and 6". */
export const numbersWords = (ns: readonly number[]): string =>
  ns.length <= 1 ? ns.map(String).join("") : `${ns.slice(0, -1).join(", ")} and ${ns[ns.length - 1]}`;

/** What the explorer does on the task's thread: null when nothing. */
export function exploreWords(explore: OpTaskDetail["explore"]): string | null {
  if (explore === undefined) return null;
  if (explore.capped === true) return "question waiting for the day's budget";
  return explore.state === "running" ? "answering" : "question queued";
}

/** The state's extra line: a done task abox still follows, and the explorer's state. Null when neither. */
export function followLine(task: Pick<OpTaskDetail, "state" | "followed" | "explore">): string | null {
  const words = [task.followed === true ? `${task.state} · followed until closed` : null, exploreWords(task.explore)].filter((word) => word !== null);
  return words.length > 0 ? words.join(" · ") : null;
}

export function TaskDecisions({ task }: { task: Pick<OpTaskDetail, "key" | "decisions"> }) {
  const count = task.decisions ?? 0;
  const query = useQuery({
    queryKey: ["task-decisions", task.key, count],
    queryFn: () => api.op<OpTaskDecisions>("task.decisions", { task: task.key }),
    enabled: count > 0,
  });
  if (count === 0) return null;
  if (query.data === undefined) return query.isPending ? <Loading /> : <LoadFailed title="Could not read the decisions" error={query.error} />;
  const all = query.data.decisions;
  const shown = all.slice(-DECISIONS_SHOWN);
  const asked = new Map((query.data.confirm ?? []).map((change) => [change.n, change.now]));
  const round = query.data.round;
  return (
    <div className="space-y-2">
      {all.length > shown.length ? <p className="text-label text-muted-foreground">{all.length - shown.length} earlier not shown.</p> : null}
      <ul className="space-y-1" aria-label="Decisions">
        {shown.map((entry) => (
          <li key={entry.n} className="text-body">
            {decisionLine(entry, asked.get(entry.n))}
          </li>
        ))}
      </ul>
      {round !== undefined && round.open.length > 0 ? (
        <p className="text-label text-muted-foreground">
          Round {round.n}: waiting for answers to {numbersWords(round.open)}.
        </p>
      ) : null}
    </div>
  );
}

/** The messages read as talk between people: each one's person and time, the newest first. */
export function TaskChatter({ chatter }: { chatter: NonNullable<OpTaskDetail["chatter"]> }) {
  return (
    <ul className="space-y-1" aria-label="Talk between people">
      {[...chatter].reverse().map((entry, i) => (
        <li key={`${entry.at}:${i}`} className="flex flex-wrap items-center gap-x-3 text-body">
          <span>{entry.by}</span>
          <Time value={entry.at} className="text-label text-muted-foreground" />
        </li>
      ))}
    </ul>
  );
}
