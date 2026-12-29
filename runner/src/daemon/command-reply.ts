/**
 * The one-line replies to the commands that change a task's course (`stop`, `pause`, `resume`, `go`, `retry`), footer
 * `reply`: the person's mention first when a person asked (the line does not name them again), "an admin" in the line
 * when the CLI or the web did. A stop's reply ends the task: the messages it did not use are said above its footer.
 */
import { formatUSD } from "../budgets.js";
import type { ActiveRun } from "../state.js";
import { changesOf } from "../state-changes.js";
import type { PausedBy } from "../state-threads.js";
import { budgetResume, planBudgetSpent } from "./budgetwait.js";
import { cancelledStatus, keptOf, mentioned, pausedStatus } from "./cancelwords.js";
import type { Deps } from "./deps.js";
import { planFirstOf } from "./plan-config.js";
import { post } from "./post.js";
import { unusedNote } from "./steerrecord.js";
import { recordOf, type ThreadRef } from "./threads.js";

/** A command's reply on its thread; `run`: the run it started or ended (its id in the footer). */
export async function commandReply(d: Deps, at: ThreadRef & { repo?: string }, text: string, by: string | undefined, run?: ActiveRun): Promise<void> {
  const repo = recordOf(d, at)?.repo ?? at.repo;
  await post(d, { source: at.source, thread: at.thread, ...(repo !== undefined ? { repo } : {}) }, text, {
    kind: "reply",
    ...(run !== undefined ? { run } : {}),
    ...(mentioned(by) ? { mention: by } : {}),
  });
}

/**
 * `stop`: who stopped it, what it kept, the verbs; then the messages it did not use. `note`: what was stopped in the
 * state's words, said in place of who stopped it (a wait for answers: the person's mention comes first).
 */
export async function stoppedReply(d: Deps, at: ThreadRef, run?: ActiveRun, note?: string): Promise<void> {
  const record = recordOf(d, at);
  const prefix = d.config.mentions.prefix;
  const kept = keptOf(record).length > 0;
  // with abox's change open a plain message corrects it; with `plan_first` and the plan not done, only a retry goes on
  // with it (`plan-open.ts`)
  const open = record !== undefined && changesOf(record).some((entry) => entry.change !== undefined && entry.ended === undefined && entry.change !== record.completed?.change);
  const planned = open && record.plan !== undefined && record.plan.stage !== "done" && planFirstOf(d, record.repo, record);
  const plain = planned ? "" : `, \`${prefix}\` ${open ? "starts a correction of it" : "starts over"}`;
  const verbs = `\`${prefix} retry\` ${kept ? "continues it" : "runs it again"}${plain}.`;
  const said = note === undefined ? cancelledStatus(record) : `${note}${kept ? " The work is kept for a retry." : ""}`;
  const text = [`${said} ${verbs}`, unusedNote(record)].filter((part) => part !== undefined).join("\n\n");
  await commandReply(d, at, text, record?.stopped_by, run);
}

/** `pause` (or the session limit): who paused it and why, and the verbs. */
export async function pausedReply(d: Deps, at: ThreadRef, paused: PausedBy | undefined, run?: ActiveRun): Promise<void> {
  const prefix = d.config.mentions.prefix;
  const note = pausedStatus(paused, prefix, d.config.limits.max_sessions);
  const text = paused?.reason === "limit" ? note : `${note} \`${prefix} resume\` continues it, \`${prefix} stop\` ends it.`;
  // with its plan's budget used up, only a resume that adds to it goes on; at a plan's wait for approval a plain one
  // does: it starts nothing
  const record = recordOf(d, at);
  const said = planBudgetSpent(record) && record.plan.stage !== "approval" ? text.replace(`\`${prefix} resume\``, budgetResume(prefix, record)) : text;
  await commandReply(d, at, said, paused?.reason === "limit" ? undefined : paused?.by, run);
}

/** `resume`: `Resumed.`, with the budget when the resume set one; its run in the footer. */
export async function resumedReply(d: Deps, at: ThreadRef, by: string, raised: boolean): Promise<void> {
  const limit = raised ? recordOf(d, at)?.budget?.limit_usd : undefined;
  // a limit of 0 is no limit: the resume's budget added nothing to it
  const budget = limit === undefined ? "." : limit > 0 ? `, budget ${formatUSD(limit)}.` : ". The task has no budget limit, so nothing was added.";
  const text = `Resumed${by === "admin" ? " by an admin" : ""}${budget}`;
  await commandReply(d, at, text, by, d.store.forThread(at.source, at.thread) ?? undefined);
}

/** `retry`: `Trying again.`; its run in the footer. */
export async function retriedReply(d: Deps, at: ThreadRef, by: string | undefined): Promise<void> {
  const text = by === undefined ? "Trying again, as an admin asked." : "Trying again.";
  await commandReply(d, at, text, by, d.store.forThread(at.source, at.thread) ?? undefined);
}
