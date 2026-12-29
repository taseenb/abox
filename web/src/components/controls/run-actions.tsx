import type { OpControlAnswer, RunRow } from "@api/types";
import { CircleStop, RotateCcw } from "lucide-react";
import { useState, type ReactNode } from "react";

import { taskPath } from "@/components/task-state";
import { Link } from "@/lib/router";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

import { ConfirmOp } from "./confirm-op";
import { controlFailure, ControlNotice } from "./control-answer";

/** The link to the run's task page, beside its actions. */
function WithTask({ run, children }: { run: RunRow; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      {children}
      <Link to={taskPath(`${run.source}:${run.thread}`)} className="text-label underline">
        Show the task
      </Link>
    </div>
  );
}

/**
 * Keyed by the run: an answer belongs to the run it was asked on. The actions ask the run's task, as the task page
 * does: agentd's answer, accepted or queued, and why (a refusal stays in the dialog as an alert with its reason).
 */
export function RunActions({ run, words = NEUTRAL_WORDS }: { run: RunRow; words?: Words }) {
  const [answered, setAnswered] = useState<OpControlAnswer | null>(null);
  const target = run.thread;
  // in flight: running, or waiting to start, which a stop ends too
  const inFlight = run.outcome === "running" || run.outcome === "waiting";
  if (answered !== null) {
    return (
      <div className="space-y-2">
        <ControlNotice answer={answered} />
        <WithTask run={run} />
      </div>
    );
  }
  if (inFlight) {
    return (
      <WithTask run={run}>
        <ConfirmOp<OpControlAnswer>
          call={{ name: "task.stop", args: { run: run.run_id } }}
          label="Stop this run"
          icon={<CircleStop aria-hidden="true" />}
          variant="danger"
          title={`Stop the run on ${target}?`}
          confirm="Stop the run"
          pending="Stopping…"
          onDone={setAnswered}
          failure={controlFailure}
        >
          <p>
            agentd interrupts the run's agents and stops the task, as <code>/abox stop</code> does. The run's work is kept. A run that is waiting to
            start ends. You can retry a stopped run from its page: the retry continues the kept work.
          </p>
        </ConfirmOp>
      </WithTask>
    );
  }
  if ((run.outcome === "blocked" || run.outcome === "cancelled") && !run.retried) {
    return (
      <WithTask run={run}>
        <ConfirmOp<OpControlAnswer>
          call={{ name: "task.retry", args: { run: run.run_id } }}
          label="Retry"
          icon={<RotateCcw aria-hidden="true" />}
          title={`Retry ${target}?`}
          confirm="Retry"
          pending="Asking…"
          onDone={setAnswered}
          failure={controlFailure}
        >
          <p>
            agentd retries it on the box with a new run on this {words.thread}. The new run is a correction when abox's {words.change} is open, and is a new
            triage otherwise. It costs as much as any run, within the run's budget and the day's budget.
          </p>
        </ConfirmOp>
      </WithTask>
    );
  }
  return <WithTask run={run} />;
}
