/**
 * A not-actionable triage's questions as a round: they join the task's decision log (`openRound`, by triage, numbered
 * on from its last), the round's comment (`renderRound`) is posted on the thread, the task waits on `answers` and the
 * run ends. The replies are `control-answers.ts`'s: when the round closes (every question answered, or `go`), the task
 * is triaged again, with the log in its prompt (`DECISIONS`). The cap (`limits.max_question_rounds`, triage and the
 * lead together) is the caller's check.
 */
import type { Question } from "../../../contracts/agent-harness@1/types.js";
import type { Session } from "../contracts.js";
import { sessionUsage } from "../harness/neutral.js";
import { renderRound, roundFooter } from "../run/round.js";
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import { endRun, secrets } from "./context.js";
import { openRound } from "./decisions.js";
import type { Deps } from "./deps.js";
import { post } from "./post.js";
import { ledgerKeys } from "./items.js";
import { renderContext } from "./links.js";
import { noteActive, setState } from "./threads.js";

/** `questions`: the verdict's, checked (`checkQuestions`); `rounds`: the task's triages so far (the ledger's). */
export async function triageRound(d: Deps, active: ActiveRun, questions: readonly Question[], rounds: number, info: Session): Promise<void> {
  const values = secrets(d);
  const ctx = await renderContext(d, active);
  const opened = openRound(d, active, "triage", questions, values, ctx);
  if (opened) {
    try {
      const text = renderRound(opened.entries, ctx);
      await post(d, active, text, { ...roundFooter(opened.round.n, d.config.limits.max_question_rounds), runId: active.run_id, raise: true });
      // questions a person may answer: the thread's polling clock restarts (polling.ts)
      noteActive(d, active);
    } catch (error) {
      d.log({ level: "warn", msg: "could not comment the triage questions", repo: active.repo, thread: active.thread, error: errorMessage(error) });
    }
  }
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  const usage = sessionUsage(info);
  d.ledger.appendEvent({
    ...ledgerKeys(active),
    stage: "run_finished",
    verdict: "needs-info",
    triage_rounds: rounds,
    cost_usd: usage.costUSD,
    tokens: { input: usage.input, output: usage.output },
    ...d.costs.ledgerCost(active, info),
  });
  await endRun(d, active);
}
