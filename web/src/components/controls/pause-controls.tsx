import type { OpControlAnswer, OpTaskDetail } from "@api/types";
import { CirclePause, CirclePlay } from "lucide-react";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { Field, Textarea, TextInput } from "@/components/ui/fields";

import { ConfirmOp, ConfirmOpDialog } from "./confirm-op";
import { controlFailure } from "./control-answer";

/**
 * Pause and Resume, as `abox pause|resume TASK` ask them (the ops task.pause, task.resume). agentd decides: a refusal
 * shows with its reason.
 */

/** A resume adds 1 to 100 dollars to the task's budget (the op's bound). */
export const RESUME_BUDGET_MAX = 100;

/** The budget field's value as dollars, `undefined` when it is empty, or null when it is not a whole number from 1 to 100. */
export function resumeBudget(value: string): number | undefined | null {
  const text = value.trim();
  if (text === "") return undefined;
  if (!/^\d+$/.test(text)) return null;
  const dollars = Number(text);
  return dollars >= 1 && dollars <= RESUME_BUDGET_MAX ? dollars : null;
}

export function PauseButton({ task, onDone }: { task: OpTaskDetail; onDone: (answer: OpControlAnswer) => void }) {
  return (
    <ConfirmOp<OpControlAnswer>
      call={{ name: "task.pause", args: { task: task.key } }}
      label="Pause"
      icon={<CirclePause aria-hidden="true" />}
      title={`Pause the task on ${task.thread}?`}
      confirm="Pause the task"
      pending="Pausing…"
      onDone={onDone}
      failure={controlFailure}
    >
      <p>
        agentd asks the agent to write a handoff, then ends the run. A queued or waiting task pauses at once. The work stays on its branch. You can resume the
        task later.
      </p>
    </ConfirmOp>
  );
}

/**
 * Resume, with an optional new direction and the dollars to add to the task's budget. agentd takes a budget on any
 * resume (daemon/control-pause.ts): a task waiting on its budget needs it, and a paused one may have it.
 */
export function ResumeButton({ task, onDone }: { task: OpTaskDetail; onDone: (answer: OpControlAnswer) => void }) {
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const [budget, setBudget] = useState("");
  const onBudget = task.on === "budget";
  const dollars = resumeBudget(budget);
  const direction = text.trim();
  const args = { task: task.key, ...(direction !== "" ? { text: direction } : {}), ...(typeof dollars === "number" ? { budget: dollars } : {}) };
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        <CirclePlay aria-hidden="true" />
        Resume
      </Button>
      {open ? (
        <ConfirmOpDialog<OpControlAnswer>
          call={{ name: "task.resume", args }}
          title={`Resume the task on ${task.thread}?`}
          confirm="Resume"
          pending="Resuming…"
          disabled={dollars === null}
          onClose={() => setOpen(false)}
          onDone={(answer) => {
            setText("");
            setBudget("");
            onDone(answer);
          }}
          failure={controlFailure}
        >
          <p>agentd starts a new run of the task from its last handoff. The run continues the kept work.</p>
          {onBudget ? <p>The task reached its budget. Add to the budget to let it continue.</p> : null}
          <Field label="New direction (optional)" htmlFor="resume-text">
            <Textarea id="resume-text" value={text} onChange={(event) => setText(event.target.value)} placeholder="What the agent should do differently" />
          </Field>
          <Field label={onBudget ? "Add to the budget, in dollars" : "Add to the budget, in dollars (optional)"} htmlFor="resume-budget">
            <TextInput id="resume-budget" inputMode="numeric" value={budget} onChange={(event) => setBudget(event.target.value)} placeholder="1 to 100" />
          </Field>
          {dollars === null ? <p className="text-label text-destructive">Enter a whole number of dollars from 1 to 100.</p> : null}
        </ConfirmOpDialog>
      ) : null}
    </>
  );
}
