/**
 * An `/abox TEXT` with no verb on an engaged task, read by the interpreter on its own call (`interpret.ts`, `via:
 * "command"`), never through the inbox. Its intent is applied with the command's own `Incoming` (its thread, kind,
 * place, `reply_to`, `ref`, `location`; its one message's entry is its intent): a correction asked on a pull request
 * starts there and answers there, and a steer reaches the run with the person's own words. A `revise` holds the task
 * for a person's yes (`confirm.ts`). What the interpreter does not give (chatter, a failure, the day's cap) keeps the
 * command's state meaning (`control.ts` `verbOf`), never another verb. A question goes to the explorer. The item is
 * settled once its intent is applied (the steps settle it, with the 👀). One that suggests `stop` or `pause`, or `go` on
 * chatter, gets the suggestion's reply and nothing else (settled, recorded like chatter); a `go` beside a change or a
 * question gets the reply every time, and its intent is applied.
 */
import type { RepoConfig } from "../config.js";
import type { ResolvedThread } from "../route.js";
import type { TaskState } from "../task.js";
import { saidBeforeMerge } from "./closed.js";
import { repoFor } from "./context.js";
import { waitingRound } from "./control-answers.js";
import type { Step } from "./control-step.js";
import { controlSource } from "./control.js";
import type { Deps } from "./deps.js";
import { engaged } from "./engaged.js";
import { askExplorer } from "./explore.js";
import { holdForConfirm } from "./confirm.js";
import { keptHint, recordChatter, throttled, verbOnly, waitsOnNothing } from "./intents-split.js";
import type { Batch } from "./interpret.js";
import type { MessageRead } from "./interpret-read.js";
import type { Incoming } from "./items.js";
import { markDone, settle } from "./mentions.js";
import { approving } from "./plan-revise.js";
import { waitingPush } from "./pushwait.js";
import { aimOf, post } from "./post.js";
import { queueSteer } from "./steerqueue.js";
import { noteActive, recordOf, resolveThread } from "./threads.js";

/**
 * The states whose `/abox TEXT` the interpreter reads: every engaged one but `blocked`, whose `/abox TEXT` retries with
 * the text as guidance (its plain messages are read: one that carries a change retries it, `intents.ts`); on `done` a
 * question goes to the explorer, anything else starts a new task.
 */
const READ: readonly TaskState[] = ["queued", "working", "waiting", "paused", "review", "done"];

/**
 * True when the interpreter reads this command: no verb, a person's own (not a queued start's turn), on abox's thread
 * or change while it is open, its task engaged and not waiting on a round's answers (the round's parser reads those
 * first).
 */
export function commandInterpreted(d: Deps, incoming: Incoming, thread: ResolvedThread): boolean {
  if (incoming.reserved !== null || incoming.fromQueue === true || thread.subject === "foreign-change") return false;
  if (!READ.includes(thread.state) || waitingRound(d, thread, thread.state) !== undefined) return false;
  // a yes or a no to a change to the decisions is read by code (`confirm.ts`)
  if (thread.state === "waiting" && recordOf(d, thread)?.on === "confirm") return false;
  // one said before its change merged is refused, never read
  if (saidBeforeMerge(d, incoming, thread)) return false;
  return thread.open;
}

/** The interpreted command carried out on its task; left unsettled (given again) when the source asks for a retry. */
export async function routeCommand(d: Deps, call: Batch, read: { messages: MessageRead[]; revise?: Revise } | null): Promise<void> {
  const { incoming, repo: slug } = call.command!;
  const repo = repoFor(d, slug);
  // a repository taken out meanwhile: unsettled, its source's next pass refuses it
  if (repo === undefined || !repo.enabled) return;
  const thread = await resolveThread(d, incoming);
  const entry = read?.messages[0];
  const step = await carry(d, repo, incoming, thread, entry === undefined ? null : { ...entry, ...(read?.revise !== undefined ? { revise: read.revise } : {}) });
  await d.steer.flushSteers();
  noteActive(d, thread);
  d.log({
    level: "info", msg: "mention", repo: repo.slug, thread: thread.thread, comment: incoming.comment.ref, author: incoming.comment.person.name,
    intent: entry?.intent ?? "unread", via: "command", answer: step.answer,
  });
}

type Revise = Array<{ n: number; was: string; now: string }>;

async function carry(d: Deps, repo: RepoConfig, incoming: Incoming, thread: ResolvedThread, read: (MessageRead & { revise?: Revise }) | null): Promise<Step> {
  // the task ended meanwhile (a stop went first): settled with its 👀, nothing started (a steer to a stopped run is
  // none); a task that ended `done` stays engaged: the command goes on as it reads there
  if (!engaged(recordOf(d, thread))) {
    d.log({ level: "info", msg: "a command on an ended task was settled", thread: thread.thread });
    return { result: await settle(d, incoming), answer: "accepted", why: "The task ended." };
  }
  // the task left the states the interpreter reads meanwhile (a verb went first): the command as it reads there now
  if (!commandInterpreted(d, incoming, thread)) return await controlSource(d, repo, incoming, thread);
  const place = { source: incoming.item.source, repo: repo.slug, thread: incoming.item.thread, replyTo: incoming.item.reply_to };
  const suggested = `Did you mean \`${d.config.mentions.prefix} ${read?.suggest}\`?`;
  if (read !== null && verbOnly(read)) {
    // the suggestion's reply and nothing else (no steer, no correction, never the verb)
    await post(d, place, suggested, { kind: "reply", ...aimOf(place), stale: { suggest: [read.suggest!], from: thread.state } });
    const item = incoming.item;
    recordChatter(d, thread, [{ by: item.person.id, at: item.at, item: item.id }], "suggested a verb");
    return { result: await settle(d, incoming), answer: "accepted", why: "abox suggested a verb." };
  }
  // a go beside a change or a question: the reply every time, and the intent applied (never the verb); not beside a
  // revise held for its yes, whose question says what happens (a round's answers never come here)
  let held: Step | null = null;
  if (read?.intent === "revise" && thread.state !== "done" && read.revise !== undefined) {
    // a change to a logged decision holds the task; on `done` it starts a new task (the state's meaning)
    held = await holdForConfirm(d, repo, incoming, thread, read.revise);
  }
  if (read?.suggest === "go") {
    if (held === null) await post(d, place, suggested, { kind: "reply", ...aimOf(place), stale: { suggest: ["go"], from: thread.state } });
  } else if (read?.suggest !== undefined) await throttled(d, thread, "suggested", place, suggested, { suggest: [read.suggest], from: thread.state });
  switch (read?.intent) {
    case "question": {
      // to the explorer (its 👀 there); the run, if any, goes on untouched
      const item = incoming.item;
      await askExplorer(d, { source: thread.source, thread: thread.thread, repo: repo.slug }, [{
        by: item.person.id, at: item.at, text: incoming.message, item: item.id, reply_to: item.reply_to,
        ...(item.ref !== undefined && item.ref !== "" ? { ref: item.ref } : {}), ...(item.location !== undefined ? { location: item.location } : {}),
      }]);
      markDone(d, incoming);
      return { result: "done", answer: "accepted", why: "The question goes to the explorer." };
    }
    case "steer":
    case "correct":
    case "answer":
      // a steer (a late answer, a correction off review): kept for the next session where the state's own meaning is
      // not one (paused, waiting on its budget); else the state's: the run, the queued start, on review a correction,
      // on `done` a new task through triage, on a plan waiting for approval a revision, on a task waiting on nothing a
      // triage
      if (thread.state === "paused" || (thread.state === "waiting" && waitingPush(recordOf(d, thread), thread.state) === undefined && !approving(d, thread, thread.state) && !waitsOnNothing(d, thread))) {
        const kept = await queueSteer(d, incoming, thread);
        // how to go on, once an hour (paused, or waiting on its budget)
        if (kept.result !== "retry") await keptHint(d, thread, place);
        return kept;
      }
      return await controlSource(d, repo, incoming, thread);
    case "revise":
      return held ?? (await controlSource(d, repo, incoming, thread));
    default:
      // chatter, a failure: the command's state meaning (`verbOf`)
      return await controlSource(d, repo, incoming, thread);
  }
}
