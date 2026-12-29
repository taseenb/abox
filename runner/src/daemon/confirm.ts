/**
 * Contradictions. A `revise` (the interpreter's, each `n` an answered entry of the log) on an engaged task posts one
 * comment ("This changes decision 3 (Database): Postgres → SQLite. Reply yes to confirm, or no to keep Postgres."), its
 * `was` and `now` model text (masked, cut, and public-checked), keeps the change on the record (`confirm`) and holds
 * the task: a working build's or correction's lead is asked to hand off (`ask: "confirm"`, the pause's 10-minute
 * bound), triage and delivery hold at the step's end, and a task with no run holds at once (`confirmwait.ts`). The
 * reply is code, never a model: a listed person's `yes` writes each change (`how: revised`, the earlier answer kept in
 * `was`) and carries the batch (a held run resumes with it as its direction; `review` starts a correction with it; a
 * plan waiting for approval is revised with it; another state goes back with it kept as a steer); a `no` keeps the log
 * (a held run resumes with no direction; another state goes back). Anything else goes to the interpreter first (its
 * split: a question to the explorer, a steer kept, chatter recorded); what is left gets "Reply yes to confirm…" every
 * time (stale `confirm`). A stop cancels it as any waiting task. With an approved plan's budget used up neither answer
 * starts a session: the task waits for budget, a confirmed change kept as a steer.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import { postable, WITHHELD } from "../run/comments.js";
import { MAX_CONFIRM_CHANGES, MAX_CONFIRM_NOW, type PendingConfirm } from "../state-confirm.js";
import { MAX_INBOX_TEXT } from "../state-inbox.js";
import { waitOf } from "../state-threads.js";
import { withoutOptions } from "../grammar.js";
import { redact, truncate } from "../util.js";
import { admission } from "./admission.js";
import { planBudgetSpent } from "./budgetwait.js";
import { holdNow } from "./confirmwait.js";
import { secrets } from "./context.js";
import { ownState, resumeOn } from "./control-pause.js";
import { queueFromMention, triggerFor, workFromMention } from "./control-start.js";
import { toInterpreter } from "./control-answers.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import { readDecisions, revise } from "./decisions.js";
import type { Deps } from "./deps.js";
import { MAX_TRIGGER_MESSAGE, saidBefore, type Incoming } from "./items.js";
import { publicScope } from "./links.js";
import { settle } from "./mentions.js";
import { askLead, leadRotation } from "./pause.js";
import { aimOf, post } from "./post.js";
import { keepSteer, queueSteer } from "./steerqueue.js";
import { noteActive, recordOf, setState } from "./threads.js";
import { budgetWaits } from "./plan-retry.js";
import { revisePlan } from "./plan-revise.js";

/** A model's word in a public comment: at most this many characters. */
const WORD_CHARS = 200;

const YES = new Set(["yes", "y", "confirm", "ok", "👍"]);
const NO = new Set(["no", "n", "keep", "withdraw"]);

/** The polite words a yes or a no may carry ("yes please", "yes, go ahead", "no thanks"). */
const YES_POLITE = new Set(["please", "thanks", "thank", "you", "go", "ahead", "sure"]);
/** The yes words that carry polite words: an `ok` or a 👍 alone only ("ok thanks" is talk, not a yes). */
const YES_CARRIES = new Set(["yes", "y", "confirm"]);
const NO_POLITE = new Set(["please", "thanks", "thank", "you"]);
/** The most words a yes or a no with polite words around it has; more, and the model reads it. */
const MAX_POLITE_WORDS = 4;

/** One message's answer: a yes or a no alone, or with only polite words around it and no question mark. */
function answerOf(part: string): "yes" | "no" | null {
  if (YES.has(part)) return "yes";
  if (NO.has(part)) return "no";
  if (part.includes("?")) return null;
  const words = part.split(/[\s,;:.!]+/u).filter((word) => word !== "");
  if (words.length > MAX_POLITE_WORDS) return null;
  const yes = words.filter((word) => YES.has(word));
  const no = words.filter((word) => NO.has(word));
  if (yes.length === 1 && YES_CARRIES.has(yes[0]!) && no.length === 0 && words.every((word) => YES.has(word) || YES_POLITE.has(word))) return "yes";
  if (no.length === 1 && yes.length === 0 && words.every((word) => NO.has(word) || NO_POLITE.has(word))) return "no";
  return null;
}

/** A reply's answer: every message of the batch a yes, or every one a no; else null. */
export function confirmAnswer(text: string): "yes" | "no" | null {
  const parts = text.split(/\n\s*\n/u).map((part) => part.trim().toLowerCase().replace(/[\u{1F3FB}-\u{1F3FF}\uFE0F]/gu, "").replace(/[.!\s]+$/u, "")).filter((part) => part !== "");
  if (parts.length === 0) return null;
  const answers = parts.map(answerOf);
  if (answers.every((answer) => answer === "yes")) return "yes";
  if (answers.every((answer) => answer === "no")) return "no";
  return null;
}

const listOf = (numbers: readonly number[]): string =>
  numbers.length === 1 ? `decision ${numbers[0]}` : `decisions ${numbers.slice(0, -1).join(", ")} and ${numbers[numbers.length - 1]}`;

/** The question posted: one line a change, then how to answer. */
function confirmQuestion(changes: ReadonlyArray<{ n: number; topic: string; was: string; now: string }>): string {
  const lines = changes.map((change) => `This changes decision ${change.n} (${change.topic}): ${change.was} → ${change.now}.`);
  if (changes.length === 1) return `${lines[0]} Reply yes to confirm, or no to keep ${changes[0]!.was}.`;
  return [...lines, "", "Reply yes to confirm these changes, or no to keep them."].join("\n");
}

/** The reply, every time, to what the interpreter left that is neither a yes nor a no. */
export function confirmAgain(confirm: Pick<PendingConfirm, "changes">): string {
  const numbers = confirm.changes.map((change) => change.n);
  return numbers.length === 1
    ? `Reply yes to confirm the change to ${listOf(numbers)}, or no to keep it.`
    : `Reply yes to confirm the changes to ${listOf(numbers)}, or no to keep them.`;
}

/** A confirmed change's direction for the next session: the changes, then the people's own words. */
export function confirmDirection(confirm: Pick<PendingConfirm, "changes" | "text">): string {
  const changed = confirm.changes.map((change) => `decision ${change.n} to ${change.now}`).join(" and ");
  return `A person changed ${changed}: ${confirm.text}`;
}

/**
 * A `revise` on an engaged task (not `done`): the question posted, the change kept, the task held. Null when it names
 * no answered decision, or a change waits already: the caller steers with the batch.
 */
export async function holdForConfirm(
  d: Deps,
  repo: RepoConfig,
  incoming: Incoming,
  thread: ResolvedThread,
  asked: ReadonlyArray<{ n: number; was: string; now: string }>,
): Promise<Step | null> {
  const record = recordOf(d, thread);
  // on a change that waits for its push, the words ask for a change to it
  if (record === undefined || record.confirm !== undefined || record.on === "push") return null;
  const log = readDecisions(d, thread);
  const values = secrets(d);
  const changes = asked
    .flatMap((one) => {
      const entry = log.find((candidate) => candidate.n === one.n && candidate.answer !== undefined);
      return entry === undefined ? [] : [{ ...one, topic: entry.topic }];
    })
    .filter((one, at, all) => all.findIndex((other) => other.n === one.n) === at)
    .slice(0, MAX_CONFIRM_CHANGES);
  if (changes.length === 0) return null;
  // the model's words in a public comment: masked, cut, and left out when they hold what a thread must not show
  const scope = await publicScope(d, repo.slug, record.project);
  const word = (text: string): string => {
    const out = postable(redact(text, values), { scope }, "", { inline: true, prepare: (clean) => truncate(clean, WORD_CHARS) });
    return out === WITHHELD || out === "" ? "(not shown)" : out;
  };
  const shown = changes.map((change) => ({ n: change.n, topic: word(change.topic), was: word(change.was), now: word(change.now) }));
  const place = { source: incoming.item.source, repo: repo.slug, thread: incoming.item.thread, replyTo: incoming.item.reply_to };
  if ((await post(d, place, confirmQuestion(shown), { kind: "confirm", ...aimOf(place) })) === null) return AGAIN;
  const from = ownState(d, thread);
  record.confirm = {
    changes: changes.map((change) => ({ n: change.n, now: truncate(redact(change.now, values), MAX_CONFIRM_NOW) })),
    by: incoming.comment.person.id,
    at: new Date(d.now()).toISOString(),
    from,
    text: truncate(redact(withoutOptions(incoming.message), values), MAX_INBOX_TEXT),
  };
  noteActive(d, thread);
  d.state.save();
  d.log({ level: "info", msg: "a person changed a decision: abox asks to confirm it", thread: thread.thread, decisions: changes.map((change) => change.n), from });
  await hold(d, thread, from);
  return done(await settle(d, incoming), "abox asked to confirm the change.");
}

/** The hold: a run's lead asked to hand off (a step's end otherwise, `pause.ts` `takeQueuedHold`); no run: at once. */
async function hold(d: Deps, thread: ResolvedThread, from: string): Promise<void> {
  const run = d.store.forThread(thread.source, thread.thread);
  if (run === null || run === undefined) return await holdNow(d, thread, from === "working" ? "queued" : (from as PendingConfirm["from"]));
  if (run.delivery) return;
  const rotation = leadRotation(run);
  // a pause, a budget or the lead's questions asked already: the run ends that way, then the task holds (`endAsked`)
  if (rotation === null || rotation.ask !== undefined || d.steps.has(run.run_id)) return;
  await askLead(d, run, rotation, "confirm");
}

/**
 * A listed person's reply on a task `waiting` on `confirm` (a plain batch, or `PREFIX TEXT`): yes, no, or anything else.
 * A held run's resume that waits for a slot keeps the answer (`decided`): its turn resumes it. Anything else not yet
 * read (`read` false: an `/abox TEXT`) goes to the interpreter (the inbox); read, it gets `confirmAgain`.
 */
export async function confirmReply(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, read = false): Promise<Step> {
  const record = recordOf(d, thread);
  const confirm = record?.confirm;
  if (record === undefined || confirm === undefined) return done(await settle(d, incoming), "Nothing waits for a confirmation.");
  const said = confirmAnswer(incoming.message);
  // a yes or a no written before the question answers something else: the question is asked again
  const early = confirm.decided === undefined && said !== null && saidBefore(incoming, confirm.at);
  const answer = confirm.decided ?? (early ? null : said);
  if (answer === null) {
    const kept = read || early ? null : await toInterpreter(d, incoming, thread, false);
    if (kept !== null) return kept;
    if ((await post(d, thread, confirmAgain(confirm), { kind: "confirm", ...aimOf(thread), stale: "confirm" })) === null) return AGAIN;
    noteActive(d, thread);
    d.state.save();
    return done(await settle(d, incoming), "abox waits for a yes or a no.");
  }
  if (confirm.decided === undefined) {
    const values = secrets(d);
    if (answer === "yes") for (const change of confirm.changes) revise(d, thread, change.n, change.now, incoming.comment.person.id, values);
    confirm.decided = answer;
    d.state.save();
    d.log({ level: "info", msg: answer === "yes" ? "a person confirmed the change to the decisions" : "a person kept the decisions", thread: thread.thread });
  }
  if (confirm.from === "working" || confirm.from === "queued") return await resumeHeld(d, repo, incoming, thread, confirm, answer);
  // a yes on a plan waiting for approval revises it: with no free slot, the reply is tried again at the next pass
  if (answer === "yes" && confirm.from === "waiting" && record.plan?.stage === "approval" && !planBudgetSpent(record) && admission(d, thread.repo, thread) !== null) return AGAIN;
  // another state: back to it (a yes keeps the batch as a steer)
  const from = confirm.from;
  const carried: Incoming = { ...incoming, message: confirm.text };
  // a plan waiting for approval: a yes revises it with the batch, as a plain message does
  if (answer === "yes" && from === "waiting" && record.plan?.stage === "approval") return await reviseConfirmed(d, repo, carried, thread, confirm);
  if (answer === "yes" && from === "review") return await correctConfirmed(d, repo, carried, thread, confirm);
  delete record.confirm;
  if (from === "waiting") {
    record.on = waitOf(record);
    d.state.save();
  } else await setState(d, thread, "confirm", from);
  if (answer === "yes") {
    await queueSteer(d, carried, { ...thread, state: from });
    return done(await settle(d, incoming), "abox changed the decisions. The message is kept for the next session.");
  }
  return done(await settle(d, incoming), "abox kept the decisions.");
}

/**
 * The plan at its approval revised with the confirmed batch. The change stays on the record until the plan took it (its
 * stage then leaves `approval`): after a failed call the message comes again and finds its yes there.
 */
async function reviseConfirmed(d: Deps, repo: RepoConfig, carried: Incoming, thread: ResolvedThread, confirm: PendingConfirm): Promise<Step> {
  const step = await revisePlan(d, repo, carried, { ...thread, state: "waiting" });
  const record = recordOf(d, thread);
  if (record?.state !== "waiting" || record.plan?.stage !== "approval") return step;
  // nothing took it: a start that failed (it dropped the change as it began), or a refusal said on the thread
  if (step === AGAIN) Object.assign(record, { confirm, on: "confirm" });
  else {
    delete record.confirm;
    record.on = record.budget?.hit !== undefined ? "budget" : "approval";
  }
  d.state.save();
  return step;
}

/**
 * The correction of a task in review with the confirmed batch: one that did not begin puts the wait back, for the next
 * try.
 */
async function correctConfirmed(d: Deps, repo: RepoConfig, carried: Incoming, thread: ResolvedThread, confirm: PendingConfirm): Promise<Step> {
  await setState(d, thread, "confirm", "review");
  let step: Step = AGAIN;
  try {
    step = await workFromMention(d, repo, carried, thread, "correct", "review");
    return step;
  } finally {
    const record = recordOf(d, thread);
    if (step === AGAIN && record?.state === "review") {
      record.confirm = confirm;
      await setState(d, thread, "hold", "waiting");
      d.state.save();
    }
  }
}

/** A held run (or a queued start) resumes: with the batch as its direction on a yes, with none on a no. */
async function resumeHeld(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, confirm: PendingConfirm, answer: "yes" | "no"): Promise<Step> {
  const kept = recordOf(d, thread);
  if (planBudgetSpent(kept)) {
    const by = d.config.people.find((person) => person.ids.includes(confirm.by))?.name ?? confirm.by;
    if (answer === "yes") keepSteer(d, thread, { by, text: truncate(confirmDirection(confirm), MAX_TRIGGER_MESSAGE), at: confirm.at });
    delete kept.confirm;
    const note = answer === "yes" ? "The change is confirmed, and it is kept for that session." : "The decisions stay as they are.";
    const waits = await budgetWaits(d, thread, "hold", note, incoming.comment.person.id);
    return done(await settle(d, incoming), waits ?? "");
  }
  const wait = admission(d, thread.repo, thread);
  if (wait !== null) {
    if (incoming.fromQueue) return { result: "done", answer: "queued", why: "", held: true };
    return queueFromMention(d, incoming, thread, { position: d.state.data.mentions.pending.length + 1, reason: wait });
  }
  const text = answer === "yes" ? confirmDirection(confirm) : "";
  const trigger = { ...triggerFor(incoming, thread), message: truncate(withoutOptions(text), MAX_TRIGGER_MESSAGE) };
  const out = await resumeOn(d, repo, thread, "waiting", { person: confirm.by, text, trigger, held: true });
  if (out === "retry") return AGAIN;
  if (out.answer === "refused") return refuseOn(d, incoming, thread, out.why);
  const record = recordOf(d, thread);
  if (record !== undefined) delete record.confirm;
  d.state.save();
  return done(await settle(d, incoming), answer === "yes" ? "abox changed the decisions and goes on with the task." : "abox kept the decisions and goes on with the task.");
}

/** Whether a task waits on a confirmation now (its replies go to `confirmReply`, never the interpreter). */
export function confirming(d: Deps, thread: ResolvedThread): boolean {
  const record = recordOf(d, thread);
  return record?.confirm?.held === true && (thread.state === "waiting" || record.confirm.decided !== undefined);
}
