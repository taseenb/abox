/**
 * The trigger model's signal and thread, and their event source's marks and words.
 * Imports no daemon module at run time: every daemon module may import it without a cycle.
 */
import type { TriggerSource, HostHealth, SourceHealth, ThreadContext, ThreadMarks, TaskState, Signal } from "../contracts.js";
import { isHarnessError, isHostError } from "../contracts.js";
import { parseCommand, type CommandOptions, type Verb } from "../grammar.js";
import type { ResolvedThread } from "../route.js";
import { adoptedState } from "../task.js";
import type { ThreadView } from "../run/prompts.js";
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import { NEUTRAL_WORDS, type Words } from "../words.js";
import type { Deps } from "./deps.js";
import type { ThreadRef } from "./threads.js";

/** A stored or queued message is bounded: it is prompt input, not an archive. */
export const MAX_TRIGGER_MESSAGE = 4_000;

/** The most threads one `open` names: a GET's query holds them (a server refuses a request line past 16 KiB). */
export const OPEN_CHUNK = 100;

/**
 * A signal's message as the core keeps it, whatever its source: its id in its channel (the ledger's `trigger.ref`), its
 * place in a change (`location`: an inline review comment's), who said it and when, and its repository.
 */
interface SaidMessage {
  ref?: string;
  location?: { path: string; line?: number };
  person: Signal["person"];
  repo: string;
  at: string;
}

export interface Incoming {
  item: Omit<Signal, "source"> & { source: string };
  comment: SaidMessage;
  /** The text after the verb (grammar.ts). */
  message: string;
  /** The command's verb (grammar.ts), null for none: the control API's (control.ts). */
  reserved: Verb | null;
  /**
   * `go`'s options (`budget=N`, `gates=phase`) when its line has any: those well-formed, and a malformed one's refusal
   * (its value never echoed). Read only on a plan waiting for approval (`daemon/plan.ts`).
   */
  go?: Pick<CommandOptions, "budget" | "gates"> & { refused?: string };
  fromQueue?: boolean;
  /** The interpreter's answers to the round's questions, mapped from the people's words (`intents.ts`). */
  answers?: Array<{ n: number; text: string }>;
}

/** A signal the core can take (one with a repository), else null. */
export function incomingOf(item: Incoming["item"], options: { fromQueue?: boolean } = {}): Incoming | null {
  if (!item.repo) return null;
  const fromQueue = options.fromQueue === true;
  const command = parseCommand(item.text);
  return {
    item,
    comment: {
      ...(item.ref !== undefined && item.ref !== "" ? { ref: item.ref } : {}),
      ...(item.location ? { location: item.location } : {}),
      person: item.person,
      repo: item.repo,
      at: item.at,
    },
    message: command.message,
    reserved: command.verb,
    ...(command.verb === "go" ? goOf(command) : {}),
    ...(fromQueue ? { fromQueue: true } : {}),
  };
}

/** `go`'s options on an `Incoming`, when its line has any (a bare `go` has none). */
function goOf(command: ReturnType<typeof parseCommand>): Pick<Incoming, "go"> {
  const { budget, gates } = command.options;
  const refused = command.refused?.budget ?? command.refused?.gates;
  if (budget === undefined && gates === undefined && refused === undefined) return {};
  return { go: { ...(budget !== undefined ? { budget } : {}), ...(gates !== undefined ? { gates } : {}), ...(refused !== undefined ? { refused } : {}) } };
}

/**
 * Whether a comment was written before `since`, when abox asked: its person had not read what it would approve. One
 * whose time cannot be read counts as before.
 */
export function saidBefore(incoming: Incoming, since: string): boolean {
  return !(Date.parse(incoming.item.at ?? "") >= Date.parse(since));
}

/** A ref as the ledger's numeric fields name a comment (the steer's, the correction's): 0 for none or another form. */
export function refNumber(ref: string | undefined): number {
  return ref !== undefined && /^[1-9][0-9]{0,15}$/.test(ref) && Number.isSafeInteger(Number(ref)) ? Number(ref) : 0;
}

/** The item's thread for routing. `own`: the core's state; `runHere`: a run is in flight on it. */
export function threadOf(
  item: Pick<Incoming["item"], "source" | "repo" | "thread" | "thread_short" | "reply_to">,
  context: ThreadContext,
  own: TaskState = "idle",
  runHere = false,
): ResolvedThread {
  const subject = context.foreign ? "foreign-change" : context.change ? "own-change" : "thread";
  return {
    source: item.source,
    repo: item.repo ?? "",
    thread: context.thread ?? item.thread,
    thread_short: context.thread_short ?? item.thread_short,
    ...(context.number !== undefined ? { number: context.number } : {}),
    title: context.title,
    url: context.url,
    subject,
    open: context.open,
    state: subject === "foreign-change" ? "idle" : adoptedState(own, context.shown, runHere),
    change: context.change ?? null,
    replyTo: context.reply_to ?? item.reply_to,
  };
}

/** The thread's context for the prompts (its source's, with the comments); `number` the thread's when it has one. */
export async function threadContext(d: Deps, at: ThreadRef & { number?: number }): Promise<ThreadView> {
  const context = await eventsOf(d, at.source).context({ thread: at.thread });
  return { ...context, number: context.number ?? at.number ?? 0 };
}

/** A session or a thread that is gone: by the error's kind, as a transient failure can name thread 404. */
export function isNotFound(error: unknown): boolean {
  if (isHarnessError(error)) return error.kind === "not_found";
  return isHostError(error) && error.kind === "refused" && /not found|has no issue/i.test(errorMessage(error));
}

/** The source named `name`; one not bound (a thread of a source since removed) throws, and its callers log it. */
export function eventsOf(d: { readonly sources: () => ReadonlyMap<string, TriggerSource> }, name: string): TriggerSource {
  const bound = d.sources();
  const source = bound.get(name);
  if (source) return source;
  const names = [...bound.keys()];
  throw new Error(`no event source is named ${JSON.stringify(name)} (agentd's: ${names.length > 0 ? names.join(", ") : "none"})`);
}

/** The source's `marks` (undefined: none, the reply names no mark). */
export function marksOf(d: { readonly health: { sources: Readonly<Record<string, SourceHealth>> } }, name: string): ThreadMarks | undefined {
  return d.health.sources[name]?.marks;
}

/** The source's and the repo host's words for a thread and a change; none falls back to `thread`, `change`. */
export function wordsOf(
  d: { readonly health: { sources: Readonly<Record<string, SourceHealth>>; host: HostHealth | null } },
  source: string | undefined,
): Words {
  const thread = source === undefined ? undefined : d.health.sources[source]?.words;
  const change = d.health.host?.words;
  return {
    thread: thread?.thread ?? NEUTRAL_WORDS.thread,
    threads: thread?.threads ?? NEUTRAL_WORDS.threads,
    change: change?.change ?? NEUTRAL_WORDS.change,
    changes: change?.changes ?? NEUTRAL_WORDS.changes,
    short: change?.short ?? change?.change ?? NEUTRAL_WORDS.short,
  };
}

export function ledgerKeys(run: Pick<ActiveRun, "run_id" | "source" | "thread" | "repo">): { run_id: string; source: string; thread: string; repo: string } {
  return { run_id: run.run_id, source: run.source, thread: run.thread, repo: run.repo };
}
