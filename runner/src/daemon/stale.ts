/**
 * A reply the thread's newer state makes wrong, read from memory only right before `post` posts it: the record, and the
 * commands still held for the thread (the pass's later items, the inbox's commands, the queue).
 */
import type { Verb } from "../grammar.js";
import { TASK_TABLE, verbsOf, type TaskState } from "../task.js";
import type { ControlVerb } from "./control.js";
import type { Deps } from "./deps.js";
import { recordOf, threadKey, type ThreadRef } from "./threads.js";

/**
 * The rules: `hint`, `suggest` (a `Did you mean …?`: its verbs, and `from`, the state the interpreter read), `budget`
 * (a budget's wait), `round` ("which question"), `confirm` (a yes or no asked again), `refusal` (a verb the state
 * refuses), `closed` (the reply on a closed change naming the retry, wrong once a command for the thread is held),
 * `push` (the question before a push, wrong once a command is held or the task left the wait), `kept` (a steer kept on
 * a paused or budget-waiting task, wrong once a resume is held). Every other comment is never stale.
 */
export type StaleRule = "hint" | "budget" | "round" | "confirm" | "refusal" | "closed" | "kept" | "push" | { suggest: readonly string[]; from: TaskState };

/** What a source's command asks: the grammar's verb, else a plain message's meaning in the task's state. */
export function verbOf(reserved: Verb | null, state: TaskState): ControlVerb | "help" {
  if (reserved !== null) return reserved;
  switch (verbsOf(state).message) {
    case "answer":
      return "answer";
    case "retry":
      return "retry";
    case "steer":
    case "correct":
      // a message for the run or the queued start; on review, a correction
      return "steer";
    default:
      // `start`, and `done` (which offers none: a new task); `paused` takes none (`carry` answers it)
      return "start";
  }
}

/** A held command's reserved verb (`null`: a plain `/abox TEXT`, or a queued start). */
type Held = Verb | null;

/** The commands still held for `at`: the pass's later items (`sourcePass`), the inbox's commands, the queue's entry. */
function held(d: Deps, at: ThreadRef): readonly Held[] {
  const later = d.discovery.held?.get(threadKey(at)) ?? [];
  const inbox = (recordOf(d, at)?.inbox ?? []).filter((message) => message.command === true).map((): Held => null);
  const queued = d.state.data.mentions.pending.filter((entry) => entry.source === at.source && entry.thread === at.thread).map((): Held => null);
  return [...later, ...inbox, ...queued];
}

/**
 * Whether the task's state takes a verb now: a plain command as a message, `plan` as a start, `help` and `status`
 * always, `go` as its wait lists it (approval or answers), another as its verbs list it or its row moves on it.
 */
function takes(state: TaskState, on: Parameters<typeof verbsOf>[1], verb: Held): boolean {
  if (verb === "help" || verb === "status") return true;
  if (verb === "plan") return TASK_TABLE[state].on.plan !== undefined;
  const verbs = verbsOf(state, on).verbs as readonly string[];
  if (verbs.includes(verb ?? "message")) return true;
  return verb !== null && verb !== "go" && on === undefined && verb in TASK_TABLE[state].on;
}

/** The rule's name when the reply is stale, else null. */
export function staleWhy(d: Deps, at: ThreadRef, rule: StaleRule): string | null {
  const record = recordOf(d, at);
  const state: TaskState = record?.state ?? "idle";
  const commands = held(d, at);
  const as: ControlVerb[] = commands.map((verb) => verbOf(verb, state)).filter((verb): verb is ControlVerb => verb !== "help");
  switch (rule) {
    case "hint":
      return record !== undefined || commands.length > 0 ? "hint" : null;
    case "closed":
      return commands.length > 0 ? "closed" : null;
    case "kept":
      return as.includes("resume") ? "kept" : null;
    case "budget":
      return as.includes("resume") || state !== "waiting" || record?.on !== "budget" ? "budget" : null;
    case "push":
      // only the wait's own end or a stop drops it: a status or a message still needs the question
      return as.includes("stop") || state !== "waiting" || record?.on !== "push" ? "push" : null;
    case "round":
      return (record?.round?.open.length ?? 0) === 0 ? "round" : null;
    case "confirm":
      return state !== "waiting" || record?.on !== "confirm" || record.confirm === undefined ? "confirm" : null;
    case "refusal":
      // later: the pass's items after the refused one (a queued start or an inbox command came before it)
      return (d.discovery.held?.get(threadKey(at)) ?? []).some((verb) => takes(state, record?.on, verb)) ? "refusal" : null;
    default: {
      // the verb said meanwhile, or the task moved on to a state that takes none of them (`go`: not waiting for
      // approval or answers); a suggestion in the state it was read in stands (a go beside a change on a working run)
      const verbs = rule.suggest;
      if (verbs.some((verb) => (as as readonly string[]).includes(verb))) return "suggest";
      return state === rule.from || verbs.some((verb) => takes(state, record?.on, verb as Held)) ? null : "suggest";
    }
  }
}
