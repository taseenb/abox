import type { OpTaskDetail } from "@api/types";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";

import { TaskControls } from "@/components/controls/task-controls";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { followLine, TaskChatter, TaskDecisions } from "@/components/task-decisions";
import { TaskHandoffs } from "@/components/task-handoffs";
import { TaskLongRun } from "@/components/task-long-run";
import { TaskPlan } from "@/components/task-plan";
import { TaskState, waitsOn } from "@/components/task-state";
import { Time } from "@/components/time";
import { Alert } from "@/components/ui/alert";
import { Code } from "@/components/ui/code";
import { Grid, PageHeader, Section, Stack } from "@/components/ui/layout";
import { Description, DescriptionList } from "@/components/ui/list";
import { api, ApiFailure } from "@/lib/api";
import { formatUsd } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { POLL_MS } from "@/lib/live";
import { Link, useParams } from "@/lib/router";
import { useTitle } from "@/lib/title";
import { useWords } from "@/lib/words";

/** One task, as `abox tasks TASK` shows it: refreshed as the Runs page refreshes. */
export function TaskDetailPage() {
  const { key = "" } = useParams();
  const query = useQuery({ queryKey: ["task", key], queryFn: () => api.op<OpTaskDetail>("task.show", { task: key }), refetchInterval: POLL_MS });
  useTitle(query.data !== undefined ? query.data.thread : "Task");
  const words = useWords(query.data?.source);

  if (query.data === undefined) {
    if (query.isPending) return <Loading />;
    const missing = query.error instanceof ApiFailure && query.error.outcome === "refused";
    return (
      <Stack gap={4}>
        <BackLink />
        {missing ? (
          <Alert title="There is no such task">
            The box has no task called <Code>{key}</Code>. Its record may be gone, or the link may be mistyped.
          </Alert>
        ) : (
          <LoadFailed title="Could not read this task" error={query.error} />
        )}
      </Stack>
    );
  }

  const task = query.data;
  const waits = waitsOn(task);
  const follow = followLine(task);
  return (
    <Stack gap={6}>
      <Stack gap={3}>
        <BackLink />
        <PageHeader
          icon={KIND_ICONS.tasks}
          title={task.thread}
          description={`A task on ${task.project !== undefined ? `the project ${task.project}` : task.repo}, from the source ${task.source}.`}
          actions={<TaskState task={task} />}
        />
        <TaskLongRun task={task} />
        <TaskControls key={task.key} task={task} words={words} />
      </Stack>

      {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}

      <Grid cols={2} gap={6}>
        <Section icon={KIND_ICONS.run} title="Summary">
          <DescriptionList label="Summary">
            <Description label="State">
              <span className="space-y-1">
                <TaskState task={task} />
                {waits !== null ? <span className="block text-label text-muted-foreground">{waits}</span> : null}
                {follow !== null ? <span className="block text-label text-muted-foreground">{follow}</span> : null}
              </span>
            </Description>
            <Description label="Phase">{task.phase ?? "—"}</Description>
            <Description label="In this state since">
              <Time value={task.since} />
            </Description>
            <Description label="Cost">{formatUsd(task.cost_usd)}</Description>
            <Description label="Queued steers">{task.steers}</Description>
            <Description label="Key">
              <Code>{task.key}</Code>
            </Description>
          </DescriptionList>
        </Section>

        <Section icon={KIND_ICONS.repository} title="Kept work" description="A stopped run's work stays on its branch. A retry continues it.">
          {task.kept === undefined || task.kept.length === 0 ? (
            <p className="text-body text-muted-foreground">No work is kept for this task.</p>
          ) : (
            <ul className="space-y-1" aria-label="Kept work">
              {task.kept.map((kept) => (
                <li key={`${kept.repo}:${kept.branch}`} className="flex flex-wrap items-center gap-2">
                  <Code>{kept.branch}</Code>
                  <span className="text-label text-muted-foreground">in {kept.repo}</span>
                </li>
              ))}
            </ul>
          )}
        </Section>
      </Grid>

      {task.plan !== undefined ? (
        <Section icon={KIND_ICONS.file} title="Plan" description="The task's plan: its phases and the items ticked in each.">
          <TaskPlan plan={task.plan} />
        </Section>
      ) : null}

      <Section icon={KIND_ICONS.runs} title="Runs" description="The task's last runs, up to 20. The newest is last.">
        {task.runs.length === 0 ? (
          <p className="text-body text-muted-foreground">This task has no run yet.</p>
        ) : (
          <ul className="space-y-1" aria-label="Runs">
            {task.runs.map((runId) => (
              <li key={runId}>
                <Link to={`/runs/${encodeURIComponent(runId)}`} className="font-mono text-label underline">
                  {runId}
                </Link>
              </li>
            ))}
          </ul>
        )}
      </Section>

      <Section icon={KIND_ICONS.file} title="Handoffs" description="Each agent's session hands its work to the next one in a handoff. The oldest is first.">
        <TaskHandoffs task={task} />
      </Section>

      {(task.decisions ?? 0) > 0 ? (
        <Section icon={KIND_ICONS.ask} title="Decisions" description="The questions asked on the thread and their answers. The oldest is first.">
          <TaskDecisions task={task} />
        </Section>
      ) : null}

      {task.chatter !== undefined && task.chatter.length > 0 ? (
        <Section icon={KIND_ICONS.person} title="Read, no action: talk between people" description="Messages abox read and did not act on. The newest is first.">
          <TaskChatter chatter={task.chatter} />
        </Section>
      ) : null}
    </Stack>
  );
}

function BackLink() {
  return (
    <Link to="/tasks" className="inline-flex items-center gap-1 text-meta text-muted-foreground hover:text-foreground">
      <ArrowLeft aria-hidden="true" className="size-4" /> All tasks
    </Link>
  );
}
