/**
 * The answers wait. A lead's accepted questions (`ask_people`, the session's `questions`) are read as untrusted
 * (`checkQuestions` again), masked and kept on the run's rotation, which counts as asked (`answers`). At its idle
 * `rotate.ts` stores the handoff (reason `answers`) and ends the run here, as a pause ends it: the questions join the
 * decision log as a round, the task is `waiting` on `answers`, its work kept and its slot freed, and the round is
 * posted as a new comment. The replies are `control-answers.ts`'s.
 */
import { checkQuestions } from "../../../contracts/agent-harness@1/handoff.js";
import type { Question } from "../../../contracts/agent-harness@1/types.js";
import type { Session } from "../contracts.js";
import { renderRound, roundFooter } from "../run/round.js";
import type { ActiveRun } from "../state.js";
import { redact } from "../util.js";
import { carrySpend } from "./budgetwait.js";
import { secrets } from "./context.js";
import { openRound, roundsLeft } from "./decisions.js";
import type { Deps } from "./deps.js";
import { endKept } from "./endkept.js";
import { rotationOf } from "./handoffpoint.js";
import { ledgerKeys } from "./items.js";
import { renderContext } from "./links.js";
import { post } from "./post.js";
import { noteActive, setState } from "./threads.js";

/**
 * At each read of a rotating lead: its questions, checked (untrusted) and masked, kept on the rotation the first time,
 * the session counted as asked. A pause or a budget asked already, or the task's last session, wins (the questions are
 * dropped, logged); malformed questions are logged once and the session goes on as if it asked none.
 */
export function noteQuestions(d: Deps, active: ActiveRun, info: Pick<Session, "questions">): void {
  const rotation = rotationOf(active);
  const asked = info.questions;
  if (rotation === null || asked === null || asked === undefined || rotation.questions !== undefined || rotation.malformed === true) return;
  const checked = checkQuestions(asked);
  if (!("questions" in checked)) {
    rotation.malformed = true;
    d.state.save();
    d.log({ level: "warn", msg: "the lead's questions are malformed: the session goes on as if it asked none", ...ledgerKeys(active), problem: checked.problem });
    return;
  }
  // a pause or a budget asked already wins, as does the task's last session; a task with no round left asks none (the
  // harness refuses each first)
  const over = rotation.ask !== undefined && rotation.ask !== "answers" ? `a ${rotation.ask} was asked`
    : rotation.last === true ? "it is the task's last session"
    : roundsLeft(d, active) === 0 ? "the task asked its rounds" : null;
  if (over !== null) {
    rotation.malformed = true;
    d.state.save();
    d.log({ level: "info", msg: `the lead asked the people, but ${over}: the questions are dropped`, ...ledgerKeys(active) });
    return;
  }
  const values = secrets(d);
  const mask = (text: string): string => redact(text, values);
  rotation.questions = checked.questions.map((question) => ({
    topic: mask(question.topic),
    question: mask(question.question),
    recommended: mask(question.recommended),
    ...(question.options !== undefined ? { options: question.options.map(mask) } : {}),
  }));
  rotation.ask = "answers";
  rotation.asked_at ??= new Date(d.now()).toISOString();
  d.state.save();
  d.log({ level: "info", msg: "the lead asked the people: the run waits for answers once it hands off", ...ledgerKeys(active), questions: checked.questions.length });
}

/**
 * The run ended as a pause ends, its work kept, and the task `waiting` on `answers`: the questions a new round of the
 * log, posted as a new comment, the thread's polling clock restarted. The budget carries, as a pause's does.
 */
export async function answersWaitRun(d: Deps, active: ActiveRun, questions: readonly Question[]): Promise<void> {
  if (!d.store.get(active.run_id)) return;
  const ctx = await renderContext(d, active);
  const opened = openRound(d, active, "lead", questions, secrets(d), ctx);
  d.log({ level: "info", msg: "run waits for answers", ...ledgerKeys(active), phase: active.phase, round: opened?.round.n ?? 0 });
  carrySpend(d, active);
  await setState(d, active, "wait", "waiting", { from: "working", run_id: active.run_id });
  await endKept(d, active, "answers", async () => {
    if (opened) await post(d, { source: active.source, repo: active.repo, thread: active.thread }, renderRound(opened.entries, ctx), roundFooter(opened.round.n, d.config.limits.max_question_rounds));
    noteActive(d, active);
    d.state.save();
  });
}
