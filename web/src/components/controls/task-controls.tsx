import type { OpControlAnswer, OpTaskDetail } from "@api/types";
import { CircleStop, RotateCcw, Send } from "lucide-react";
import { useState, type FormEvent } from "react";

import { Button } from "@/components/ui/button";
import { Field, Textarea } from "@/components/ui/fields";
import { TaskPush } from "@/components/task-push";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

import { AcceptAnswersButton, ApproveButton } from "./approve-controls";
import { ConfirmOp, ConfirmOpDialog } from "./confirm-op";
import { ControlFailure, controlFailure, ControlNotice } from "./control-answer";
import { PauseButton, ResumeButton } from "./pause-controls";
import { useOp } from "./use-op";

/** The states the task table pauses (runner/src/task.ts `pause`). */
const PAUSABLE: ReadonlySet<OpTaskDetail["state"]> = new Set(["working", "queued", "waiting"]);

/**
 * The controls the task's state allows (its `verbs`, from agentd's task table). Stop: where a stop applies. Retry:
 * where a plain message retries or restarts a stopped task (blocked, cancelled). Steer: where a plain message reaches
 * the run or the queued start (working, queued). On review agentd refuses a steer, because a comment corrects the
 * change. Pause: on the states of the table's `pause` (working, queued, waiting on answers), which the thread's verbs
 * leave out; agentd refuses it on a yes or no. Resume: where `resume` is a verb (paused, waiting on its budget).
 * Approve: where `go` is a verb (a plan or a phase's gate waits for approval); on a round of questions, `go` accepts
 * the recommended answers. A change that waits for approval to push has its own panel with the button (task-push.tsx),
 * and no Pause. agentd decides: a refusal shows with its reason.
 */
export function controlsOf(task: Pick<OpTaskDetail, "state" | "on" | "verbs" | "message">): {
  stop: boolean;
  retry: boolean;
  steer: boolean;
  pause: boolean;
  resume: boolean;
  approve: boolean;
} {
  const message = task.verbs.includes("message") ? task.message : undefined;
  const resume = task.verbs.includes("resume");
  return {
    stop: task.verbs.includes("stop"),
    retry: task.verbs.includes("retry") || message === "retry" || (message === "start" && task.state === "cancelled"),
    steer: message === "steer",
    pause: task.verbs.includes("pause") || (PAUSABLE.has(task.state) && task.on !== "confirm" && task.on !== "push" && !resume),
    resume,
    approve: task.verbs.includes("go"),
  };
}

/**
 * What a stop does in the task's state (agentd's daemon/control-stop.ts): a run is interrupted, a queued start removed,
 * and a waiting, paused, review or blocked task cancelled with its kept work.
 */
export function stopWords(task: Pick<OpTaskDetail, "state" | "on">): string {
  if (task.state === "working") return "It interrupts the run and keeps the run's work on its branch.";
  if (task.state === "queued") return "It removes the start that waits in the queue.";
  if (task.state === "waiting" && (task.on ?? "answers") === "answers") return "It stops waiting for answers and cancels the task.";
  return "It cancels the task and keeps its work.";
}

export function TaskControls({ task, words = NEUTRAL_WORDS }: { task: OpTaskDetail; words?: Words }) {
  const [answer, setAnswer] = useState<OpControlAnswer | null>(null);
  const allowed = controlsOf(task);
  if (!allowed.stop && !allowed.retry && !allowed.steer && !allowed.pause && !allowed.resume && !allowed.approve) return answer !== null ? <ControlNotice answer={answer} /> : null;
  const push = task.on === "push";
  return (
    <div className="space-y-3">
      {push ? <TaskPush task={task} words={words} onDone={setAnswer} /> : null}
      {answer !== null ? <ControlNotice answer={answer} /> : null}
      {allowed.stop || allowed.retry || allowed.pause || allowed.resume || allowed.approve ? (
        <div className="flex flex-wrap gap-2">
          {allowed.approve && !push ? (
            task.on === "approval" ? <ApproveButton task={task} onDone={setAnswer} /> : <AcceptAnswersButton task={task} onDone={setAnswer} />
          ) : null}
          {allowed.stop ? (
            <ConfirmOp<OpControlAnswer>
              call={{ name: "task.stop", args: { task: task.key } }}
              label="Stop"
              icon={<CircleStop aria-hidden="true" />}
              variant="danger"
              title={`Stop the task on ${task.thread}?`}
              confirm="Stop the task"
              pending="Stopping…"
              onDone={setAnswer}
              failure={controlFailure}
            >
              <p>
                agentd stops the task, as <code>/abox stop</code> does. {stopWords(task)} You can retry the task later.
              </p>
            </ConfirmOp>
          ) : null}
          {allowed.pause ? <PauseButton task={task} onDone={setAnswer} /> : null}
          {allowed.resume ? <ResumeButton task={task} onDone={setAnswer} /> : null}
          {allowed.retry ? <RetryButton task={task} words={words} onDone={setAnswer} /> : null}
        </div>
      ) : null}
      {allowed.steer ? <SteerForm task={task} onDone={setAnswer} /> : null}
    </div>
  );
}

/** Retry, with an optional message: the new run's direction. */
function RetryButton({ task, words, onDone }: { task: OpTaskDetail; words: Words; onDone: (answer: OpControlAnswer) => void }) {
  const [open, setOpen] = useState(false);
  const [message, setMessage] = useState("");
  const text = message.trim();
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        <RotateCcw aria-hidden="true" />
        Retry
      </Button>
      {open ? (
        <ConfirmOpDialog<OpControlAnswer>
          call={{ name: "task.retry", args: text === "" ? { task: task.key } : { task: task.key, message: text } }}
          title={`Retry the task on ${task.thread}?`}
          confirm="Retry"
          pending="Asking…"
          onClose={() => setOpen(false)}
          onDone={onDone}
          failure={controlFailure}
        >
          <p>
            agentd starts a new run on this {words.thread}. The run continues the kept work, if there is any. It costs as much as any run, within the run's
            budget and the day's budget.
          </p>
          <Field label="Message (optional)" htmlFor="retry-message">
            <Textarea id="retry-message" value={message} onChange={(event) => setMessage(event.target.value)} placeholder="What the new run should do differently" />
          </Field>
        </ConfirmOpDialog>
      ) : null}
    </>
  );
}

/** Steer: a message for the run in progress or the queued start. */
function SteerForm({ task, onDone }: { task: OpTaskDetail; onDone: (answer: OpControlAnswer) => void }) {
  const [text, setText] = useState("");
  const op = useOp<OpControlAnswer>();
  const send = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (text.trim() === "") return;
    op.mutate(
      { name: "task.steer", args: { task: task.key, text: text.trim() } },
      {
        onSuccess: (answer) => {
          setText("");
          onDone(answer);
        },
      },
    );
  };
  return (
    <form onSubmit={send} className="space-y-2" aria-label="Steer the task">
      <Field label="Steer" htmlFor="steer-text">
        <Textarea id="steer-text" value={text} onChange={(event) => setText(event.target.value)} placeholder="A message for the agents on this task" />
      </Field>
      <Button type="submit" size="sm" disabled={op.isPending || text.trim() === ""}>
        <Send aria-hidden="true" />
        {op.isPending ? "Sending…" : "Send"}
      </Button>
      {op.isError ? <ControlFailure error={op.error} /> : null}
    </form>
  );
}
