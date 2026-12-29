import type { OpHandoffFields, OpHandoffLine, OpStoredHandoff, OpTaskDetail, OpTaskHandoffs } from "@api/types";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { Loading, LoadFailed } from "@/components/states";
import { Time } from "@/components/time";
import { Button } from "@/components/ui/button";
import { Description, DescriptionList } from "@/components/ui/list";
import { api } from "@/lib/api";
import { PUSH_WORDS } from "@/lib/outcome";
import { Link } from "@/lib/router";

/**
 * A task's handoffs, read with task.handoff: the list (number, time, reason, the first line of the goal),
 * and one handoff field by field. The words are the agent's (agentd masked them when it stored them): they are shown
 * as plain text, never as HTML or markdown.
 */

const REASONS: Record<OpHandoffLine["reason"], string> = {
  point: "handoff point",
  pause: "paused",
  budget: "budget reached",
  limit: "limit of agent sessions",
  answers: "questions asked",
  confirm: "confirmation asked",
  push: PUSH_WORDS,
  none: "interrupted",
};

/** The reason in words; an unknown one as it is. */
export const reasonWords = (reason: string): string => (Object.hasOwn(REASONS, reason) ? REASONS[reason as OpHandoffLine["reason"]] : reason);

const firstLine = (text: string): string => text.trim().split("\n")[0] ?? "";

const LISTS: ReadonlyArray<{ key: Exclude<keyof OpHandoffFields, "goal">; head: string }> = [
  { key: "done", head: "Done" },
  { key: "next", head: "Next" },
  { key: "decisions", head: "Decisions" },
  { key: "findings", head: "Findings" },
  { key: "pitfalls", head: "Pitfalls" },
  { key: "checks", head: "Checks" },
  { key: "questions", head: "Questions" },
  { key: "donts", head: "Don'ts" },
  { key: "unfinished", head: "Unfinished" },
];

export function TaskHandoffs({ task }: { task: Pick<OpTaskDetail, "key" | "handoffs"> }) {
  const count = task.handoffs ?? 0;
  const [shown, setShown] = useState<number | null>(null);
  const list = useQuery({
    queryKey: ["task-handoffs", task.key, count],
    queryFn: () => api.op<OpTaskHandoffs>("task.handoff", { task: task.key }),
    enabled: count > 0,
  });
  if (count === 0) return <p className="text-body text-muted-foreground">This task has no handoff yet.</p>;
  if (list.data === undefined) return list.isPending ? <Loading /> : <LoadFailed title="Could not read the handoffs" error={list.error} />;
  const lines = list.data.handoffs ?? [];
  return (
    <div className="space-y-4">
      <ul className="space-y-1" aria-label="Handoffs">
        {lines.map((line) => (
          <li key={line.n} className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <Button variant={shown === line.n ? "pressed" : "toggle"} size="sm" onClick={() => setShown(line.n)} aria-pressed={shown === line.n}>
              Handoff {line.n}
            </Button>
            <Time value={line.at} className="text-label text-muted-foreground" />
            <span className="text-label text-muted-foreground">{reasonWords(line.reason)}</span>
            <span className="min-w-0 text-body">{firstLine(line.goal)}</span>
          </li>
        ))}
      </ul>
      {shown !== null ? <OneHandoff taskKey={task.key} n={shown} /> : null}
    </div>
  );
}

function OneHandoff({ taskKey, n }: { taskKey: string; n: number }) {
  const query = useQuery({ queryKey: ["task-handoff", taskKey, n], queryFn: () => api.op<OpTaskHandoffs>("task.handoff", { task: taskKey, n }) });
  if (query.data === undefined) return query.isPending ? <Loading /> : <LoadFailed title={`Could not read handoff ${n}`} error={query.error} />;
  const handoff = query.data.handoff;
  if (handoff === undefined) return <p className="text-body text-muted-foreground">The box has no handoff {n} for this task.</p>;
  return <HandoffView handoff={handoff} />;
}

function HandoffView({ handoff }: { handoff: OpStoredHandoff }) {
  const fields = handoff.fields;
  return (
    <section aria-label={`Handoff ${handoff.n}`} className="space-y-4 rounded-md border border-line p-4">
      <h3 className="text-title font-medium">Handoff {handoff.n}</h3>
      <DescriptionList label={`Handoff ${handoff.n}`}>
        <Description label="Agent's session">{handoff.session}</Description>
        <Description label="Time">
          <Time value={handoff.at} />
        </Description>
        <Description label="Reason">{reasonWords(handoff.reason)}</Description>
        <Description label="Run">
          {handoff.run !== "" ? (
            <Link to={`/runs/${encodeURIComponent(handoff.run)}`} className="font-mono text-label underline">
              {handoff.run}
            </Link>
          ) : (
            "—"
          )}
        </Description>
      </DescriptionList>
      <div className="space-y-1">
        <h4 className="text-body font-medium">Goal</h4>
        <p className="text-body whitespace-pre-wrap">{fields.goal}</p>
      </div>
      {LISTS.map(({ key, head }) => {
        const items = fields[key] ?? [];
        if (items.length === 0) return null;
        return (
          <div key={key} className="space-y-1">
            <h4 className="text-body font-medium">{head}</h4>
            <ul className="list-disc space-y-1 pl-4 text-body" aria-label={head}>
              {items.map((item, index) => (
                <li key={index} className="whitespace-pre-wrap">
                  {item}
                </li>
              ))}
            </ul>
          </div>
        );
      })}
    </section>
  );
}
