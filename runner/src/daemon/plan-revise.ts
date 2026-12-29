/**
 * A plan waiting for approval is revised by a listed person's words: a plain `PREFIX TEXT`, or a batch the interpreter
 * read as a steer, a correction or an answer (on the issue, on the draft, inline on its diff). The revision run is a
 * planning session on the draft's branch, found as a correction finds it (`startCorrection`, its `resume` hook): the
 * plan prompt with the people's words in the steer's frame as its `{{DIRECTION}}`. Its delivery (`plan-deliver.ts`)
 * pushes an additive commit, reads the plan again and waits for approval again, with one reply on the issue. The words
 * are data: nothing in them is run or read as a verb. At a gate with the approved budget used up no session starts: the
 * task waits for budget, the words kept as a steer, and the resume that adds some opens the planning session, which
 * reads them.
 */
import type { RepoConfig } from "../config.js";
import { renderSteerPrompt } from "../feedback.js";
import type { ResolvedThread } from "../route.js";
import type { TaskState } from "../task.js";
import { planBudgetSpent } from "./budgetwait.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import { triggerFor } from "./control-start.js";
import { feedbackFor, findAgentPull, startCorrection, type AgentChange } from "./correction.js";
import type { Deps } from "./deps.js";
import { type Incoming, wordsOf } from "./items.js";
import { settle } from "./mentions.js";
import { budgetWaits, CHANGE_KEPT, noDraftText, openRevision, retriedChange, REVISING } from "./plan-retry.js";
import { harnessOfWork, triggerHarness } from "./runharness.js";
import { keepSteer, steerOf } from "./steerqueue.js";
import { recordOf, type ThreadRef } from "./threads.js";

/** Whether a message in `state` revises the task's plan: the task waits for its plan's approval. */
export function approving(d: Deps, at: ThreadRef, state: TaskState): boolean {
  return state === "waiting" && recordOf(d, at)?.plan?.stage === "approval";
}

/** A revision of the plan waiting for approval: the people's words, a planning run on the draft's branch. */
export async function revisePlan(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  let pull: AgentChange | null;
  try {
    pull = retriedChange(d, thread, await findAgentPull(d, repo, thread));
  } catch (error) {
    if (d.backoff.noteHostFailure("change lookup", error)) return AGAIN;
    throw error;
  }
  if (pull === null) return refuseOn(d, incoming, thread, noDraftText(d, thread));
  const w = wordsOf(d, thread.source);
  const feedback = feedbackFor(incoming, thread, [], w);
  const record = recordOf(d, thread);
  if (planBudgetSpent(record)) {
    keepSteer(d, thread, { ...steerOf(incoming), text: feedback.body });
    // the stage of a revision: the resume's session is a planning one, on the draft (`resumeOn`), never the phase
    record.plan.stage = "planning";
    // a confirmed change is the steer now: one save holds both (`reviseConfirmed`)
    delete record.confirm;
    const waits = await budgetWaits(d, thread, "hold", CHANGE_KEPT, incoming.comment.person.id);
    return done(await settle(d, incoming), waits ?? "");
  }
  const chosen = await harnessOfWork(d, repo, thread, incoming.message);
  if (chosen.kind === "refused") return refuseOn(d, incoming, thread, chosen.text);
  const trigger = { ...triggerFor(incoming, thread), ...triggerHarness(d, chosen) };
  const direction = renderSteerPrompt([feedback], w);
  const started = await startCorrection(d, repo, pull, thread, [], trigger, (active) => openRevision(d, active, repo, direction));
  if (started === "retry") return AGAIN;
  return done(await settle(d, incoming), REVISING);
}
