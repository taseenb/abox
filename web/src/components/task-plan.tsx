import type { OpTaskPlan } from "@api/types";

import { Time } from "@/components/time";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/list";
import { formatUsd } from "@/lib/format";
import { webHost } from "@/lib/web-host";

const STAGES: Record<OpTaskPlan["stage"], string> = {
  planning: "Being written",
  approval: "Waiting for approval",
  phases: "In its phases",
  done: "Done",
};

/**
 * A planned task's plan, as `abox tasks TASK` prints it: its stage, folder and draft, each phase with its items
 * ticked, the gates, and the approval (or the estimate while it waits for its first). Titles are masked by agentd.
 */
export function TaskPlan({ plan }: { plan: OpTaskPlan }) {
  const current = plan.approved !== undefined && plan.stage !== "done" ? plan.phase : undefined;
  return (
    <div className="space-y-3">
      <DescriptionList label="Plan">
        <Description label="Stage">{STAGES[plan.stage]}</Description>
        <Description label="Folder">
          <Code>{plan.dir}</Code>
          {plan.url !== undefined && webHost(plan.url) !== null ? (
            <a href={plan.url} target="_blank" rel="noreferrer noopener" className="ml-2 text-label underline">
              the draft
            </a>
          ) : null}
        </Description>
        <Description label="Gates">{plan.gates === "phase" ? "After each phase" : "None"}</Description>
        {plan.approved !== undefined ? (
          <Description label="Approved">
            by {plan.approved.by}, budget {formatUsd(plan.approved.budget)}, <Time value={plan.approved.at} />
          </Description>
        ) : plan.estimate !== undefined ? (
          <Description label="Estimate">{formatUsd(plan.estimate)}</Description>
        ) : null}
        {plan.invalid !== undefined ? <Description label="Not valid">{plan.invalid}</Description> : null}
      </DescriptionList>
      {plan.phases.length > 0 ? (
        <ol className="space-y-1" aria-label="Phases">
          {plan.phases.map((phase, index) => (
            <li key={`${index}:${phase.title}`} className="flex flex-wrap items-center gap-2">
              <span className="text-body">
                {index + 1}. {phase.title}
              </span>
              <span className="text-label text-muted-foreground">
                {phase.done} of {phase.total} items{current === index + 1 ? " · next or running" : ""}
              </span>
            </li>
          ))}
        </ol>
      ) : null}
    </div>
  );
}
