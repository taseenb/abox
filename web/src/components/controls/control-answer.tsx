import type { OpControlAnswer } from "@api/types";
import type { ReactNode } from "react";

import { Alert } from "@/components/ui/alert";
import { ApiFailure } from "@/lib/api";

import { OpFailure, sentence } from "./op-failure";

/** The answer's title, in the CLI's words (`abox stop|retry|steer`): a steer says when it applies. */
export function answerTitle(answer: OpControlAnswer): string {
  const word = answer.answer === "queued" ? "Queued" : "Accepted";
  if (answer.applied === "now") return `${word} (applied now)`;
  if (answer.applied === "after-step") return `${word} (for after this step)`;
  return word;
}

/** agentd's answer to a stop, a retry or a steer: accepted or queued, and why. */
export function ControlNotice({ answer }: { answer: OpControlAnswer }) {
  return <Alert title={answerTitle(answer)}>{answer.why}</Alert>;
}

/** `ControlFailure` as a confirmation's `failure`. */
export const controlFailure = (error: unknown): ReactNode => <ControlFailure error={error} />;

/** A control's failure: agentd's refusal as an alert with its reason, any other failure as the box's. */
export function ControlFailure({ error }: { error: unknown }) {
  if (error instanceof ApiFailure && error.outcome === "refused") {
    return (
      <Alert variant="danger" title="Refused">
        {sentence(error.message)}
      </Alert>
    );
  }
  return <OpFailure error={error} />;
}
