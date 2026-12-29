/**
 * An interpreted batch split by its messages' intents (`intents.ts` routes what acts). A message that suggests `stop`,
 * `pause` or `go` gets the suggestion's reply every time, but for a `go` on a `revise` or an `answer`: those have their
 * own reply (`ownReply`). A suggested `stop` or `pause` is the message's only answer, whatever its intent (halting
 * never starts work), and so is a `go` on chatter: recorded like chatter. A `go` beside a change still acts as its
 * intent (a suggestion never swallows a change), and beside a question it goes to the explorer.
 *
 * The `question` messages go to the explorer; the `chatter` ones are recorded (no 👀), or, when they name abox, get one
 * question back an hour. The rest act together with the strongest of their intents, carrying only their own text. On
 * `blocked` a suggested `retry` acts (the task retries with it), and chatter is recorded with nothing posted.
 */
import type { ResolvedThread } from "../route.js";
import type { InboxMessage } from "../state-inbox.js";
import { MAX_CHATTER, type InterpretFields } from "../state-interpret.js";
import type { Deps } from "./deps.js";
import { budgetResume, planBudgetSpent, waitsOnBudget } from "./budgetwait.js";
import { waitingRound } from "./control-answers.js";
import { askExplorer } from "./explore.js";
import { namesAbox, type Intent, type Interpreted, type MessageRead, type Suggest } from "./interpret-read.js";
import { approving } from "./plan-revise.js";
import { aimOf, post, STALE, type Place } from "./post.js";
import type { StaleRule } from "./stale.js";
import { noteActive, recordOf } from "./threads.js";

const HOUR_MS = 3_600_000;

type Throttle = keyof Pick<InterpretFields, "suggested" | "named" | "closedHint" | "keptHint">;

/**
 * One of the interpreter's replies, at most once a thread an hour (the record's time for it). True when posted, or
 * dropped as stale (that posted nothing, so the hour is not stamped).
 */
export async function throttled(d: Deps, thread: ResolvedThread, field: Throttle, place: Place, text: string, stale?: StaleRule): Promise<boolean> {
  const record = recordOf(d, thread);
  if (record === undefined) return false;
  const last = Date.parse(record[field] ?? "");
  if (Number.isFinite(last) && d.now() - last < HOUR_MS) return false;
  const posted = await post(d, place, text, { kind: "reply", ...aimOf(place), ...(stale !== undefined ? { stale } : {}) });
  if (posted === null) return false;
  if (posted === STALE) return true;
  record[field] = new Date(d.now()).toISOString();
  noteActive(d, thread);
  d.state.save();
  return true;
}

/**
 * A task shown waiting that waits on nothing abox knows (an admin's `agent:waiting`, `adopt`): no round, no
 * confirmation, no budget and no plan to approve. No session would read a steer kept there, so a message starts a
 * triage, the state's own meaning.
 */
export function waitsOnNothing(d: Deps, thread: ResolvedThread): boolean {
  if (thread.state !== "waiting" || waitingRound(d, thread, thread.state) !== undefined || approving(d, thread, thread.state)) return false;
  const record = recordOf(d, thread);
  return record?.on !== "confirm" && record?.push === undefined && !waitsOnBudget(record);
}

/**
 * A steer kept on a paused task, or on one waiting on its budget, where nothing goes on until a person resumes it: how
 * to go on, once a thread an hour, stale once a resume is held. Elsewhere (queued, working) nothing: the next session
 * takes it.
 */
export async function keptHint(d: Deps, thread: ResolvedThread, place: Place): Promise<void> {
  const prefix = d.config.mentions.prefix;
  const record = recordOf(d, thread);
  const waits = thread.state === "waiting" && record?.on === "budget" && waitsOnBudget(record) ? record : undefined;
  const how = thread.state === "paused"
    ? `The task is paused: ${planBudgetSpent(record) ? budgetResume(prefix, record) : `\`${prefix} resume\``} continues it.`
    : waits !== undefined ? `The task waits on its budget: ${budgetResume(prefix, waits)} continues it.` : null;
  if (how !== null) await throttled(d, thread, "keptHint", place, `${KEPT} ${how}`, "kept");
}

/** The words a kept message's reply starts with. */
export const KEPT = "Kept for the agent's next session.";

/** The intents, strongest first: the acting ones (`revise`, `answer`, `correct`, `steer`), then the others. */
const ORDER: readonly Intent[] = ["revise", "answer", "correct", "steer", "question", "chatter"];
/** The verbs whose suggestion gets its reply every time (but a `go` with its own reply, `ownReply`). */
const VERBS: readonly Suggest[] = ["stop", "pause", "go"];

/**
 * A suggested `go` on a `revise` or an `answer`: their own reply says what happens (the confirmation; the round's
 * "Noted the answer … `/abox go` takes …"), so the suggestion's is not posted beside it; the message acts as its
 * intent.
 */
const ownReply = (entry: Pick<MessageRead, "intent" | "suggest">): boolean => entry.suggest === "go" && (entry.intent === "revise" || entry.intent === "answer");

/** True when the message's suggestion is its only answer: a `stop` or a `pause`, or a `go` on chatter. */
export function verbOnly(entry: Pick<MessageRead, "intent" | "suggest">): boolean {
  return entry.suggest === "stop" || entry.suggest === "pause" || (entry.suggest === "go" && entry.intent === "chatter");
}

/** The batch's intent for the ledger and the log: the strongest of its messages'. */
export function mainIntent(read: Interpreted): Intent {
  return ORDER.find((intent) => read.messages.some((entry) => entry.intent === intent)) ?? "steer";
}

/** The messages that act, with their strongest intent (none: nothing acts). */
interface Acting {
  batch: InboxMessage[];
  intent?: Intent;
}

/**
 * The batch's split, nothing posted: the suggested verbs (a `go` with its own reply is left out: it stays in the rest),
 * the messages one answers alone, the rest, the acting ones.
 */
function split(thread: ResolvedThread, read: Interpreted) {
  // on `blocked` a suggested retry is the message's meaning: it acts, whatever its intent
  const blocked = thread.state === "blocked";
  const retries = (entry: MessageRead): boolean => blocked && entry.suggest === "retry";
  const verbs = read.messages.filter((entry) => entry.suggest !== undefined && VERBS.includes(entry.suggest) && !ownReply(entry));
  const alone = verbs.filter(verbOnly);
  const rest = read.messages.filter((entry) => !alone.includes(entry));
  const acting = rest.filter((entry) => (entry.intent !== "question" && entry.intent !== "chatter") || retries(entry));
  return { blocked, retries, verbs, alone, rest, acting };
}

/** The acting entries as the batch's messages, with their strongest intent. */
function asActing(batch: readonly InboxMessage[], acting: readonly MessageRead[]): Acting {
  const intent = ORDER.find((one) => acting.some((entry) => entry.intent === one));
  return { batch: acting.map((entry) => batch[entry.i]!), ...(intent !== undefined ? { intent } : {}) };
}

/** The batch's messages that act, as `routeSplit` gives them, with nothing posted or recorded. */
export function actingOf(thread: ResolvedThread, batch: readonly InboxMessage[], read: Interpreted): Acting {
  return asActing(batch, split(thread, read).acting);
}

/** Talk between people, or a suggested verb, recorded (who, when, the item; no text), the newest `MAX_CHATTER`. */
export function recordChatter(d: Deps, thread: ResolvedThread, batch: readonly Pick<InboxMessage, "by" | "at" | "item">[], reason: string): void {
  const record = recordOf(d, thread);
  if (record === undefined || batch.length === 0) return;
  record.chatter = [...(record.chatter ?? []), ...batch.map((message) => ({ by: message.by, at: message.at, item: message.item }))].slice(-MAX_CHATTER);
  d.state.save();
  d.log({ level: "info", msg: "no action", reason, thread: thread.thread, messages: batch.length });
}

/**
 * The batch's messages that do not act, carried out (the suggestions' replies, the questions, the chatter); the ones
 * that act given back. Another suggestion (`resume`, `retry`, `status`) posts "Did you mean …?" once a thread an hour,
 * and its message still acts as its intent says.
 */
export async function routeSplit(d: Deps, thread: ResolvedThread, batch: readonly InboxMessage[], read: Interpreted, place: Place, repo: string): Promise<Acting> {
  const prefix = d.config.mentions.prefix;
  const at = (i: number): InboxMessage => batch[i]!;
  const { blocked, retries, verbs, alone, rest, acting } = split(thread, read);
  let answered = verbs.length > 0;
  if (verbs.length > 0) {
    // the reply, every time (never silence); a halt or a lone go starts nothing, never the verb
    const said = [...new Set(verbs.map((entry) => entry.suggest!))].map((verb) => `\`${prefix} ${verb}\``).join(" or ");
    // stamped only when posted: a reply dropped as stale leaves the hour free
    if (typeof (await post(d, place, `Did you mean ${said}?`, { kind: "reply", ...aimOf(place), stale: { suggest: verbs.map((entry) => entry.suggest!), from: thread.state } })) === "string") {
      const record = recordOf(d, thread);
      if (record !== undefined) record.suggested = new Date(d.now()).toISOString();
      noteActive(d, thread);
    }
    recordChatter(d, thread, alone.map((entry) => at(entry.i)), "suggested a verb");
  }
  const others = rest.filter((entry) => entry.suggest !== undefined && !VERBS.includes(entry.suggest) && !retries(entry));
  const other = others[0]?.suggest;
  if (other !== undefined) {
    const said = await throttled(d, thread, "suggested", place, `Did you mean \`${prefix} ${other}\`?`, { suggest: [other], from: thread.state });
    answered = said || answered;
    // the hour's "Did you mean" stands: a chatter one is recorded, never dropped unseen
    if (!said) recordChatter(d, thread, others.filter((entry) => entry.intent === "chatter").map((entry) => at(entry.i)), "suggested a verb");
  }
  const questions = rest.filter((entry) => entry.intent === "question" && !retries(entry)).map((entry) => at(entry.i));
  if (questions.length > 0) {
    // to the explorer; the run, if any, goes on untouched (each message gets its 👀 there)
    await askExplorer(d, { source: thread.source, thread: thread.thread, repo }, questions.map((message) => ({
      by: message.by, at: message.at, text: message.text, item: message.item, reply_to: message.reply_to,
      ...(message.ref !== undefined ? { ref: message.ref } : {}), ...(message.location !== undefined ? { location: message.location } : {}),
    })));
  }
  // chatter with a suggestion is answered by it; the rest recorded, or, naming abox with nothing else answered, a
  // question back (never on `blocked`: small talk there posts nothing)
  const chatter = rest.filter((entry) => entry.intent === "chatter" && entry.suggest === undefined).map((entry) => at(entry.i));
  // chatter the question back does not answer (another reply did, or the hour's stands) is recorded
  const asked = chatter.length > 0 && !blocked && namesAbox(prefix, chatter) && !answered && questions.length === 0 && acting.length === 0
    && (await throttled(d, thread, "named", place, "What should abox do? Ask a question, or say what to change."));
  if (!asked) recordChatter(d, thread, chatter, "talk between people");
  return asActing(batch, acting);
}
