import type { OpTaskDetail, OpTaskList } from "@api/types";
import { useQuery } from "@tanstack/react-query";

import { DataTable, type Column } from "@/components/data-table";
import { Loading, LoadFailed, StaleNotice, TwoModes } from "@/components/states";
import { TaskState, taskPath } from "@/components/task-state";
import { Time } from "@/components/time";
import { Badge } from "@/components/ui/badge";
import { EmptyState } from "@/components/ui/controls";
import { Page } from "@/components/ui/layout";
import { api } from "@/lib/api";
import { formatUsd } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { POLL_MS } from "@/lib/live";
import { Link } from "@/lib/router";
import { useTitle } from "@/lib/title";

/** The task list, as `abox tasks` shows it: refreshed as the Runs page refreshes. */
export const useTasks = () => useQuery({ queryKey: ["tasks"], queryFn: () => api.op<OpTaskList>("task.list"), refetchInterval: POLL_MS });

const COLUMNS: Array<Column<OpTaskDetail>> = [
  {
    id: "task",
    header: "Task",
    cell: (task) => (
      <div className="flex flex-wrap items-center gap-2">
        <Link to={taskPath(task.key)} className="font-medium hover:underline">
          {task.thread}
        </Link>
        <Badge title={`From the source ${task.source}`}>{task.source}</Badge>
      </div>
    ),
  },
  {
    id: "where",
    header: "Repository or project",
    cell: (task) => (task.project !== undefined ? <Badge title={`The project ${task.project}`}>{task.project}</Badge> : task.repo),
  },
  { id: "state", header: "State", width: "13rem", cell: (task) => <TaskState task={task} /> },
  { id: "cost", header: "Cost", align: "right", width: "6rem", cell: (task) => formatUsd(task.cost_usd) },
  { id: "since", header: "In this state since", align: "right", width: "10rem", cell: (task) => <Time value={task.since} className="whitespace-nowrap" /> },
];

export function TasksPage() {
  useTitle("Tasks");
  const query = useTasks();
  return (
    <Page icon={KIND_ICONS.tasks} title="Tasks" description="The open tasks on the box. A task is the work on one thread. It can have many runs.">
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read the tasks" error={query.error} />
        )
      ) : (
        <div className="space-y-3">
          {query.isError ? <StaleNotice error={query.error} updatedAt={query.dataUpdatedAt} /> : null}
          <DataTable
            columns={COLUMNS}
            rows={query.data.tasks}
            rowKey={(task) => task.key}
            caption="Tasks"
            empty={
              <EmptyState icon={KIND_ICONS.tasks} title="No task is open.">
                <TwoModes />
              </EmptyState>
            }
          />
        </div>
      )}
    </Page>
  );
}
