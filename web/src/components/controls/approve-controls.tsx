import type { OpControlAnswer, OpTaskDetail } from "@api/types";
import { CircleCheck } from "lucide-react";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { Field, TextInput } from "@/components/ui/fields";

import { ConfirmOpDialog } from "./confirm-op";
import { controlFailure } from "./control-answer";

/**
 * Approve, as `abox tasks go TASK` asks it (the op task.go): on a task whose plan, or a phase's gate, waits for
 * approval (its verbs hold `go`). An optional budget and gates between the phases. agentd decides: a refusal shows with
 * its reason.
 */

/** The icon of every approval. */
export const APPROVE_ICON = <CircleCheck aria-hidden="true" />;

/** An approval's budget is 1 to 500 dollars (the op's bound). */
export const APPROVE_BUDGET_MAX = 500;

/** The budget field's value as dollars, `undefined` when it is empty, or null when it is not a whole number from 1 to 500. */
export function approveBudget(value: string): number | undefined | null {
  const text = value.trim();
  if (text === "") return undefined;
  if (!/^\d+$/.test(text)) return null;
  const dollars = Number(text);
  return dollars >= 1 && dollars <= APPROVE_BUDGET_MAX ? dollars : null;
}

/**
 * `go` on a task waiting on a round of questions: it accepts the recommended answers, as `/abox go` does on the thread,
 * and the task goes on.
 */
export function AcceptAnswersButton({ task, onDone }: { task: OpTaskDetail; onDone: (answer: OpControlAnswer) => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        {APPROVE_ICON}
        Accept the recommended answers
      </Button>
      {open ? (
        <ConfirmOpDialog<OpControlAnswer>
          call={{ name: "task.go", args: { task: task.key } }}
          title={`Accept the recommended answers on ${task.thread}?`}
          confirm="Accept"
          pending="Accepting…"
          onClose={() => setOpen(false)}
          onDone={onDone}
          failure={controlFailure}
        >
          <p>agentd accepts the recommended answers to abox's open questions, and the task goes on.</p>
        </ConfirmOpDialog>
      ) : null}
    </>
  );
}

export function ApproveButton({ task, onDone }: { task: OpTaskDetail; onDone: (answer: OpControlAnswer) => void }) {
  const [open, setOpen] = useState(false);
  const [budget, setBudget] = useState("");
  const [gates, setGates] = useState(false);
  const dollars = approveBudget(budget);
  const atGate = task.plan?.approved !== undefined;
  const estimate = task.plan?.estimate;
  const args = { task: task.key, ...(typeof dollars === "number" ? { budget: dollars } : {}), ...(gates ? { gates: "phase" } : {}) };
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        {APPROVE_ICON}
        Approve
      </Button>
      {open ? (
        <ConfirmOpDialog<OpControlAnswer>
          call={{ name: "task.go", args }}
          title={atGate ? `Start the next phase on ${task.thread}?` : `Approve the plan on ${task.thread}?`}
          confirm="Approve"
          pending="Approving…"
          disabled={dollars === null}
          onClose={() => setOpen(false)}
          onDone={(answer) => {
            setBudget("");
            setGates(false);
            onDone(answer);
          }}
          failure={controlFailure}
        >
          <p>
            {atGate
              ? "agentd starts the plan's next phase in a new run on its draft."
              : "agentd starts the plan's first phase in a new run on its draft. Each phase runs in its own run."}
          </p>
          <Field label="Budget for the task, in dollars (optional)" htmlFor="approve-budget">
            <TextInput
              id="approve-budget"
              inputMode="numeric"
              value={budget}
              onChange={(event) => setBudget(event.target.value)}
              placeholder={estimate !== undefined ? `the plan's estimate: ${estimate}` : "1 to 500"}
            />
          </Field>
          {dollars === null ? <p className="text-label text-destructive">Enter a whole number of dollars from 1 to 500.</p> : null}
          <label className="flex items-center gap-2 text-body" htmlFor="approve-gates">
            <input id="approve-gates" type="checkbox" checked={gates} onChange={(event) => setGates(event.target.checked)} />
            Gates between phases: wait for approval after each phase
          </label>
        </ConfirmOpDialog>
      ) : null}
    </>
  );
}
