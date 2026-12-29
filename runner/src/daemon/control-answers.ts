/**
 * The replies to a question round, on a task `waiting` on `answers`. A person's `/abox TEXT` is read by the round's
 * parser (`run/round.ts`) and each answer it places joins the log. Only an exact form is placed by code; anything else
 * goes to the interpreter first (its split: a question to the explorer, a steer kept, chatter recorded), and what it
 * reads as answers comes back here (`incoming.answers`). A reply that places nothing, or only some answers, always gets
 * a reply that says what is still open (stale `round`). `/abox go` takes every open recommendation (`how: go`), and so
 * does the box's `go` (`answersFromBox`).
 *
 * When no question is open the round closes: a lead's resumes the task (`resumeOn`: from the kept branch, the answers
 * above the handoff), a triage's re-triages it. Answering is a content step, never a verb: it cannot start, raise a
 * budget or stop anything else. A busy slot queues the resume; the round's `owed` keeps it until the resume begins.
 * With an approved plan's budget used up the task waits for budget, and the resume that adds some brings the answers.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import { QUEUE_REASONS } from "../route.js";
import { renderAnswers, type AnswerHow, type DecisionEntry } from "../run/decisions-prompt.js";
import { notedText, parseReply, unplacedText, waitingText } from "../run/round.js";
import type { RunTrigger } from "../state.js";
import { accountOf, MAX_INBOX_TEXT } from "../state-inbox.js";
import type { TaskRound } from "../state-threads.js";
import type { TaskState } from "../task.js";
import { withoutOptions } from "../grammar.js";
import { truncate } from "../util.js";
import { admission } from "./admission.js";
import { planBudgetSpent, waitsOnBudget } from "./budgetwait.js";
import { enabledRepo, hostUnread, secrets } from "./context.js";
import { ownState, resumeOn, type VerbOutcome } from "./control-pause.js";
import { queueFromMention, triggerFor } from "./control-start.js";
import { AGAIN, done, refuseOn, type Step } from "./control-step.js";
import { answer, openOf, readDecisions } from "./decisions.js";
import type { Deps } from "./deps.js";
import { MAX_TRIGGER_MESSAGE, saidBefore, threadContext, type Incoming } from "./items.js";
import { settle } from "./mentions.js";
import { budgetWaits } from "./plan-retry.js";
import { aimOf, post } from "./post.js";
import { recordOf, type ThreadRef } from "./threads.js";
import { startTriage, type ThreadStart } from "./triage.js";

/** `go` where nothing waits for answers. */
export function goRefusal(prefix: string): string {
  return `Nothing here waits for answers. \`${prefix} go\` accepts the recommended answers to abox's questions.`;
}

/** The round a task in `state` waits on: one with questions open, or a lead's closed whose resume is owed. */
export function waitingRound(d: Deps, at: ThreadRef, state: TaskState): TaskRound | undefined {
  if (state !== "waiting") return undefined;
  const record = recordOf(d, at);
  const round = record?.round;
  if (round === undefined || waitsOnBudget(record) || record?.on === "confirm" || record?.push !== undefined) return undefined;
  return round.open.length > 0 || round.owed === true ? round : undefined;
}

/**
 * A reply (`answer`) or `go` on a task waiting on a round. Null: no round waits; `retriage`: a triage's round closed
 * (the caller re-triages).
 */
export async function answersFromMention(
  d: Deps,
  repo: RepoConfig,
  incoming: Incoming,
  thread: ResolvedThread,
  verb: "answer" | "go",
  state: TaskState,
): Promise<Step | "retriage" | null> {
  const round = waitingRound(d, thread, state);
  if (round === undefined) return null;
  if (round.open.length > 0) {
    if (verb === "go" && saidBefore(incoming, round.at)) {
      return refuseOn(d, incoming, thread, `The questions are newer than this comment. Read them, then comment \`${d.config.mentions.prefix} go\` to accept the recommendations.`);
    }
    const placed = verb === "go"
      ? recommended(openFor(d, thread, round))
      : incoming.answers !== undefined
        ? incoming.answers.filter((one) => round.open.includes(one.n)).map((one) => ({ ...one, how: "reply" as const }))
        : codeAnswers(d, thread, round, incoming.message);
    if (placed.length === 0) return await unplaced(d, incoming, thread);
    // a partial answer says what is still open, every time (it answers abox's own question): posted first, so a retry
    // finds the answers still to place
    const still = round.open.filter((n) => !placed.some((one) => one.n === n));
    if (still.length > 0) {
      const text = notedText(d.config.mentions.prefix, [...new Set(placed.map((one) => one.n))].sort((a, b) => a - b), still);
      if ((await post(d, thread, text, { kind: "questions", ...aimOf(thread), stale: "round" })) === null) return AGAIN;
    }
    const left = await place(d, thread, round, placed, incoming.comment.person.id);
    if (left !== undefined) return done(await settle(d, incoming), noted(left));
  }
  const waits = await answeredWaits(d, thread, incoming.comment.person.id);
  if (waits !== null) return done(await settle(d, incoming), waits);
  if (round.by === "triage") return "retriage";
  return await resumeAnswered(d, repo, incoming, thread, state);
}

/**
 * A round answered with the plan's budget used up: the answers stay owed to the resume that adds budget; null: it goes
 * on.
 */
async function answeredWaits(d: Deps, at: ThreadRef, by: string | undefined): Promise<string | null> {
  const record = recordOf(d, at);
  if (!planBudgetSpent(record)) return null;
  if (record.round !== undefined) record.round.owed = true;
  return await budgetWaits(d, at, "hold", "The answers are kept for that session.", by);
}

type Placed = { n: number; text: string; how: Exclude<AnswerHow, "revised"> };

const openFor = (d: Deps, at: ThreadRef, round: TaskRound): DecisionEntry[] => openOf(d, at).filter((entry) => round.open.includes(entry.n));

/** `go`'s answers: every open question's recommendation, where it has one. */
const recommended = (open: readonly DecisionEntry[]): Placed[] =>
  open.filter((entry) => entry.recommended !== "").map((entry) => ({ n: entry.n, text: entry.recommended, how: "go" as const }));

const noted = (left: TaskRound): string => `abox noted the answers. ${waitingText(left.open)}`;

/**
 * The answers placed on the log (`person`'s). Questions left: the round (the caller says which). Else it closed:
 * undefined, a lead's resume owed (`owed`, until it begins), a triage's re-triage the caller's.
 */
async function place(d: Deps, at: ThreadRef, round: TaskRound, placed: readonly Placed[], person: string): Promise<TaskRound | undefined> {
  const values = secrets(d);
  for (const one of placed) answer(d, at, one.n, one.text, one.how, person, values);
  const left = recordOf(d, at)?.round;
  if (left !== undefined && left.open.length > 0) {
    return left;
  }
  if (round.by === "triage") return undefined;
  if (left !== undefined) left.owed = true;
  d.state.save();
  return undefined;
}

/**
 * The box's `go` (`abox go`, the web) on a task waiting on a round, as a source's `go`: every open recommendation taken
 * (`how: go`, by `admin`), then a lead's task resumes with the answers and a triage's re-triages. The slot is checked
 * first: a busy one is `queued` (asked again, nothing taken yet). Null: the source or the host waits (asked again). The
 * caller checked that a round waits.
 */
export async function answersFromBox(d: Deps, at: ThreadRef & { repo: string }, via: "cli" | "web"): Promise<VerbOutcome | null> {
  const refused = (why: string): VerbOutcome => ({ answer: "refused", why });
  const state = ownState(d, at);
  const round = waitingRound(d, at, state);
  if (round === undefined) return refused("Nothing here waits for answers.");
  const repo = enabledRepo(d, at.repo);
  if (!repo) return refused(`${at.repo} is not enabled on this box, so the task cannot go on.`);
  const wait = planBudgetSpent(recordOf(d, at)) ? null : admission(d, at.repo, at);
  if (wait) return { answer: "queued", why: QUEUE_REASONS[wait] };
  if (d.backoff.sourceWaits(at.source)) return null;
  let start: ThreadStart;
  try {
    const detail = await threadContext(d, at);
    start = { ...at, thread_short: detail.thread_short ?? "", ...(detail.number ? { number: detail.number } : {}), title: detail.title, url: detail.url };
  } catch (error) {
    if (d.backoff.noteHostFailure("go", error)) return null;
    return refused(hostUnread(d, error));
  }
  if (round.open.length > 0) {
    const left = await place(d, at, round, recommended(openFor(d, at, round)), "admin");
    if (left !== undefined) return { answer: "accepted", why: noted(left) };
  }
  const waits = await answeredWaits(d, at, undefined);
  if (waits !== null) return { answer: "accepted", why: waits };
  const trigger: RunTrigger = { kind: "admin", via, item: "", author: "", message: "" };
  if (round.by === "triage") {
    // as a source's: the bound is the task's question rounds
    const previous = Math.max(1, recordOf(d, at)?.rounds ?? 1);
    const started = await startTriage(d, repo, start, { reTriage: true, rounds: previous + 1, trigger });
    if (started === "retry") return null;
    return started === "started" ? { answer: "accepted", why: "abox took the recommended answers and is reading them." } : refused("The task could not go on. The block's comment says why.");
  }
  const n = recordOf(d, at)?.round?.n ?? 0;
  const out = await resumeOn(d, repo, start, state, { trigger, answers: renderAnswers(readDecisions(d, at), n) });
  if (out === "retry") return null;
  if (out.answer === "refused") return out;
  d.state.save();
  return { answer: "accepted", why: "abox took the recommended answers and goes on with the task." };
}

/**
 * A reply code does not place (an `/abox TEXT`; a plain batch goes from the inbox itself) kept in the inbox for the
 * interpreter, marked `round` on a round (`inbox.ts` sends it at once; its read comes back through the split,
 * `intents.ts`). True when kept.
 */
export async function toInterpreter(d: Deps, incoming: Incoming, thread: ResolvedThread, round: boolean): Promise<Step | null> {
  const record = recordOf(d, thread);
  if (record === undefined) return null;
  const item = incoming.item;
  record.inbox = [...(record.inbox ?? []), {
    by: item.person.id, ...accountOf(item), at: item.at, text: truncate(incoming.message, MAX_INBOX_TEXT), item: item.id,
    ...(item.ref !== undefined && item.ref !== "" ? { ref: item.ref } : {}), ...(item.location !== undefined ? { location: item.location } : {}),
    reply_to: item.reply_to, got: new Date(d.now()).toISOString(), ...(round ? { round: true as const } : {}),
    ...(item.kind === "command" ? { command: true as const } : {}),
  }];
  d.state.save();
  return done(await settle(d, incoming), "The reply goes to the interpreter.");
}

/**
 * A reply that answers no open question. Not read yet: to the interpreter first, whatever the number open. Read, and
 * mapping nothing: "abox could not match this…" with what is still open, every time (never dropped unseen).
 */
async function unplaced(d: Deps, incoming: Incoming, thread: ResolvedThread): Promise<Step> {
  if (incoming.answers === undefined) {
    const kept = await toInterpreter(d, incoming, thread, true);
    if (kept !== null) return kept;
  }
  const open = recordOf(d, thread)?.round?.open ?? [];
  if (open.length > 0 && (await post(d, thread, unplacedText(d.config.mentions.prefix, open), { kind: "questions", ...aimOf(thread), stale: "round" })) === null) return AGAIN;
  return done(await settle(d, incoming), "The reply answered no open question.");
}

/** The answers code places on the round's open questions, the reply as it is; none when it is no exact form. */
export function codeAnswers(d: Deps, at: ThreadRef, round: TaskRound, text: string): Placed[] {
  const parsed = parseReply(text, openFor(d, at, round));
  return parsed.exact ? parsed.answers : [];
}

/** Whether code takes the reply as it is (the inbox's fast path): a resume owed, or an exact form. */
export function placedByCode(d: Deps, at: ThreadRef, round: TaskRound, text: string): boolean {
  return round.open.length === 0 || codeAnswers(d, at, round, text).length > 0;
}

/** A lead's closed round: the task resumes with the round's answers above the handoff (a busy slot queues it). */
async function resumeAnswered(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, state: TaskState): Promise<Step> {
  const wait = admission(d, thread.repo, thread);
  if (wait !== null) {
    if (incoming.fromQueue) return { result: "done", answer: "queued", why: "", held: true };
    return queueFromMention(d, incoming, thread, { position: d.state.data.mentions.pending.length + 1, reason: wait });
  }
  const n = recordOf(d, thread)?.round?.n ?? 0;
  const answers = renderAnswers(readDecisions(d, thread), n);
  const trigger = { ...triggerFor(incoming, thread), message: truncate(withoutOptions(incoming.message), MAX_TRIGGER_MESSAGE) };
  const out = await resumeOn(d, repo, thread, state, { person: incoming.comment.person.id, trigger, answers });
  if (out === "retry") return AGAIN;
  if (out.answer === "refused") return refuseOn(d, incoming, thread, out.why);
  d.state.save();
  return done(await settle(d, incoming), "abox has the answers and goes on with the task.");
}
