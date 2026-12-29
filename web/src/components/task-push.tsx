import type { OpControlAnswer, OpTaskDetail, OpTaskPush } from "@api/types";
import { useQuery } from "@tanstack/react-query";

import { FileNamesList } from "@/components/file-names";
import { Alert } from "@/components/ui/alert";
import { Stack } from "@/components/ui/layout";
import { runQuery } from "@/lib/live";
import { Link } from "@/lib/router";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

import { APPROVE_ICON } from "./controls/approve-controls";
import { ConfirmOp } from "./controls/confirm-op";
import { controlFailure } from "./controls/control-answer";
import { waitsOn } from "./task-state";

const CI_WARNING = "A changed CI file can run as soon as abox pushes it, with the repository's secrets.";

/** The security-sensitive files, per repository: agentd masked the names, and they show as text. */
function PushFiles({ files }: { files: OpTaskPush["files"] }) {
  return (
    <Stack gap={2}>
      {files.map((entry) => (
        <div key={entry.repo} className="space-y-1">
          <p className="text-label font-medium text-foreground">{entry.repo}</p>
          <FileNamesList label={`Security-sensitive files in ${entry.repo}`} files={{ list: entry.paths, more: entry.more ?? 0 }} />
        </div>
      ))}
    </Stack>
  );
}

/**
 * A change that waits for a person's approval before abox pushes it: first on the task's page, with its
 * security-sensitive files, a link to read the change, and the approval (the op task.go, as `abox tasks go TASK` asks
 * it).
 */
export function TaskPush({ task, words = NEUTRAL_WORDS, onDone }: { task: OpTaskDetail; words?: Words; onDone: (answer: OpControlAnswer) => void }) {
  const last = task.runs.at(-1);
  // the run that made the change has ended: one read is enough, and a run that cannot be read has no link
  const run = useQuery({ ...runQuery(last ?? ""), enabled: last !== undefined });
  // after an approved push that failed, the last run has no change of its own: the held run has it
  const held = run.data?.approves ?? undefined;
  const heldRun = useQuery({ ...runQuery(held ?? ""), enabled: held !== undefined });
  const change = [run.data, heldRun.data].find((detail) => detail?.run.diff?.stored === true);
  const files = task.push?.files ?? [];
  return (
    <Alert variant="warning" title="A change waits for approval">
      <Stack gap={3}>
        <p className="text-foreground">{waitsOn(task)}</p>
        <PushFiles files={files} />
        {task.push?.note !== undefined ? <p className="text-foreground">{task.push.note.replaceAll("`", "")}</p> : null}
        <p>{CI_WARNING}</p>
        {change !== undefined ? (
          <p>
            <Link to={`/runs/${encodeURIComponent(change.run.run_id)}`} className="text-foreground underline">
              Read the change before you approve it
            </Link>
          </p>
        ) : null}
        {task.verbs.includes("go") ? (
          // another change closes the dialog: an approval is for the one it showed
          <div>
            <ConfirmOp<OpControlAnswer>
              key={task.push?.id}
              call={{ name: "task.go", args: { task: task.key, ...(task.push ? { change: task.push.id } : {}) } }}
              label="Approve and push"
              icon={APPROVE_ICON}
              variant="default"
              title={`Approve the change on ${task.thread}?`}
              confirm="Approve and push"
              pending="Approving…"
              onDone={onDone}
              failure={controlFailure}
            >
              <Stack gap={3}>
                <p>abox pushes exactly this change. It has these security-sensitive files:</p>
                <PushFiles files={files} />
                <p>{CI_WARNING}</p>
              </Stack>
            </ConfirmOp>
          </div>
        ) : null}
        <p>To ask for a different change, write a message on the {words.thread}. Use Stop to end the task.</p>
      </Stack>
    </Alert>
  );
}
