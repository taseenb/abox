// trigger@1's types (README.md has each operation); HostError is contracts/lib/host-error.ts', re-exported. The box's
// Node runs this file with type stripping: no enum, no namespace, no parameter property, `import type` for a type.

import type { OperationTable } from "../lib/serve.ts";

export { HostError, isHostError } from "../lib/host-error.ts";
export type { HostErrorBody, HostErrorKind } from "../lib/host-error.ts";
export type { OperationRow, OperationTable } from "../lib/serve.ts";

/**
 * A task's state: the core's own; the source shows it in its channel (GitHub: the `agent:*` labels). `waiting` waits
 * on a person (answers, a yes or a no, a budget, a plan's approval); `paused`, by a person or the session limit.
 */
export type TaskState = "idle" | "queued" | "working" | "waiting" | "paused" | "review" | "blocked" | "cancelled" | "done";

/**
 * What a signal is: `command`, a message to the box (its text what follows the prefix, which the source took off);
 * `message`, a plain message on a thread the core follows (`ItemsQuery.follow`); `opened`, a new thread with no command.
 */
export type SignalKind = "command" | "message" | "opened";

/**
 * One message from a source, its channel's syntax taken off. The source knows no verb and no trust: the core reads the
 * text (its grammar) and admits the person (its people list).
 */
export interface Signal {
  /** Unique per signal; delivery is at least once, so the core drops an id it has seen. */
  id: string;
  source: string;
  /** Opaque to the core (GitHub: owner/name#N). */
  thread: string;
  /** Branch-safe, unique within its repository (GitHub: issue-N). */
  thread_short: string;
  kind: SignalKind;
  text: string;
  /**
   * Who said it: `id` the handle that the people list names (GitHub: the login), `account` the source's own id of the
   * account. A new handle never changes the account, and no other account gets it. Opaque to the core,
   * 1 to 64 of A-Z, a-z, 0-9, `.`, `_` and `-`. Absent: a bot, or a person that the source can't tell.
   */
  person: { id: string; name: string; account?: string };
  /** Opaque: given back with each reply to the signal. */
  reply_to: string;
  at: string;
  /** A slug of the repo host's: the signal's target. */
  repo?: string;
  /** A project's name: the signal's target. */
  project?: string;
  /** The source's own place the signal was said in, which the config's bindings link to a target. */
  channel?: string;
  /**
   * The message was edited after it was written: an id the core saw already is not read again, and the
   * core says so on a thread it follows.
   */
  edited?: true;
  /** A message's place in a change (an inline review comment's): its file, and its line while the diff still has it. */
  location?: { path: string; line?: number };
  /** The message's id in its channel, when it has one (GitHub: the comment's id; the ledger's `trigger.ref`). */
  ref?: string;
  /**
   * The thread is closed (GitHub: the issue or the pull request is closed or merged): the core answers no
   * stranger there, nor sends any other refusal; it settles the signal with no reply. Absent: open, or not known.
   */
  closed?: true;
}

export interface Health {
  status: "ok";
}

/**
 * The texts a source's channel shows the five marks as (GitHub: its `agent:*` labels); a reply names them. A state
 * shows one (README.md's table): `working` and `queued` show `working`, `waiting` `waiting`, `paused` `paused`, `review`
 * `review`, `blocked` `blocked`; `idle`, `cancelled` and `done` none.
 */
export interface ThreadMarks {
  working: string;
  waiting: string;
  paused: string;
  review: string;
  blocked: string;
}

/** What a source calls a thread, in its own words (GitHub: `issue`, `issues`). */
export interface ThreadWords {
  thread: string;
  threads: string;
}

/** `health`: absent marks: none shown; words are 1-32 printable characters, no Markdown metacharacter (else dropped). */
export interface SourceHealth extends Health {
  login: string;
  /** The source answers `items` as soon as a signal comes (its `wait`): the core keeps one ask open. */
  push?: true;
  marks?: ThreadMarks;
  words?: ThreadWords;
}

export interface Ok {
  ok: true;
}

/** A reply or a comment posted: its id, and its link when it has one. */
export interface Posted {
  id: string;
  url?: string;
}

export interface ItemsQuery {
  /** The last answer's cursor: it acknowledges every item before it. */
  after?: string;
  /** Ids before `after` the core did not settle (a failed reply, a rate limit): the source gives them again. */
  retry?: string[];
  /** Seconds to wait for an item when there is none (0-25, 0 by default). */
  wait?: number;
  /** 0: only acknowledge `after` and `retry`, answer nothing (the core does so at the end of its pass). */
  limit?: number;
  /** The core's repositories, in its order: the source reads those (a source without repositories ignores it). */
  repos?: string[];
  /** The admin's mention prefix (GitHub: `/abox`): the source's channel syntax starts with it. */
  prefix?: string;
  /** The threads whose plain messages the core wants (signals of kind `message`), 200 at most an ask. */
  follow?: string[];
  /**
   * Only the plain messages on `follow`'s threads, from the same `after` as the ask before it: the core
   * asks so for its engaged threads past the first 200; the source reads no command or new thread again (from what its
   * last read held, when it can) and answers its cursor unchanged.
   */
  follow_only?: boolean;
  /**
   * With no `after` only: the time (ISO 8601) a new start reads from in place of now (the core's skip
   * time); a later one than now is now.
   */
  since?: string;
}

export interface ItemsPage {
  items: Signal[];
  cursor: string;
  /** The source's floor before the next ask, in milliseconds (its rate governor). */
  next_ms?: number;
}

export interface ContextComment {
  author: string;
  at: string;
  body: string;
}

/** What the prompts are made from (GitHub: the fields of `ISSUE_JSON`). */
export interface ThreadContext {
  title: string;
  body: string;
  url: string;
  author: string;
  labels: string[];
  comments: ContextComment[];
  /** True when the thread holds more text than the source keeps: its oldest comments are left out. */
  comments_cut?: boolean;
  /** False for a closed thread: nothing new starts on it. */
  open: boolean;
  /** The thread's number, when its channel numbers them (GitHub's issue number). */
  number?: number;
  /** The thread asked is the conversation of this agent's change: the context is its request's (`number` its). */
  change?: string;
  /**
   * The thread asked is a change the agent did not open as this source's: nothing runs on it, unless it names its
   * `change` and a thread of another source recorded that change (the item is then that thread's).
   */
  foreign?: boolean;
  /** The change asked is from a fork (GitHub: another repository's head): never served as another thread's. */
  fork?: boolean;
  /** The change's head branch (GitHub: a pull request's head ref); a recorded change serves it only on the branch it recorded. */
  head?: string;
  /**
   * Where a reply to an item on the thread asked goes (given back as `reply`'s `reply_to`; GitHub: `pull:N` on a pull
   * request's conversation, `issue:N` on an issue's). Absent: the item's own `reply_to`.
   */
  reply_to?: string;
  /**
   * The thread the asked one belongs to, its canonical id (GitHub: the issue an agent's pull request is for); the
   * core keys its state by it. Absent: the thread asked.
   */
  thread?: string;
  thread_short?: string;
  /**
   * The state the thread's channel shows (GitHub: its `agent:*` labels; `idle` for none). An admin may change it by
   * hand: the core takes a shown state that differs from its own as the admin's. Absent: the channel shows none.
   */
  shown?: TaskState;
}

export interface TriggerSource {
  /** The source's name, its signals' `source` (the provider's id: "github"); the core keys its threads by it. */
  readonly name: string;
  health(): Promise<SourceHealth>;
  items(query: ItemsQuery): Promise<ItemsPage>;
  /** Shows the item was taken (GitHub: the eyes reaction); an id never given is a no-op. */
  ack(body: { id: string }): Promise<Ok>;
  /** `comments` false: the comments may be left out (cheaper; GitHub reads the issue in one REST call). */
  context(query: { thread: string; comments?: boolean }): Promise<ThreadContext>;
  /**
   * `text` is CommonMark, posted as given (the core made what a model wrote in it safe). `reply_to`: an item's (or its
   * thread's `context`'s); absent: on the thread itself. `once`: a text the reply holds; when an earlier reply on
   * `reply_to` holds it, this one is not posted again (its answer is that one). `mention`: a person's `id` the source
   * writes as a mention (GitHub: `@login `) at the start of the text. A reply is never edited: each is posted anew.
   */
  reply(body: { thread: string; text: string; reply_to?: string; run_id?: string; once?: string; mention?: string }): Promise<Posted>;
  /**
   * The thread's new state, which the core owns, for the source to show. `from`: the state it takes the thread out of
   * (its channel stops showing it); absent: none (a run takes the thread and what it showed stays shown: a retry's block
   * until its run is admitted, a change in review while it is corrected). `undo`: it takes back a start that did not
   * begin (the source reverses what the start showed).
   */
  status(body: { thread: string; state: TaskState; run_id?: string; from?: TaskState; undo?: boolean }): Promise<Ok>;
  /** Before the core reads a repository's items: its channel is ready (GitHub: its labels exist, made when missing). */
  prepare(body: { repo: string }): Promise<Ok>;
  /**
   * The open threads of a repository whose channel shows `state` (GitHub: the open issues with its label). The core
   * asks at its start for `working`: one with no run in flight is a mark a run left (a crash), which it takes back.
   */
  shown(query: { repo: string; state: TaskState }): Promise<{ threads: string[] }>;
  /**
   * Which of the threads asked are closed (GitHub: their issues' states, one read per repository and 100 threads); a
   * thread the source does not know is not closed. `context`'s `open` too, one thread at a time, with more read.
   */
  open(query: { threads: string[] }): Promise<{ closed: string[] }>;
  /**
   * (Optional) Reopens a closed thread (an issue's state set open; a change's thread is refused): a listed person's
   * command on a closed issue asks it, then the core goes on as on an idle thread. A source without it (a chat's)
   * answers 404: the core says to reopen the thread by hand.
   */
  reopen?(body: { thread: string }): Promise<Ok>;
}

export const TRIGGER_SOURCE_OPERATIONS = {
  health: { operation: "health", route: ["GET", "/health"] },
  items: { operation: "items", route: ["GET", "/items"] },
  ack: { operation: "ack", route: ["POST", "/items/ack"] },
  context: { operation: "context", route: ["GET", "/threads/context"] },
  reply: { operation: "reply", route: ["POST", "/threads/replies"] },
  status: { operation: "status", route: ["POST", "/threads/status"] },
  prepare: { operation: "prepare", route: ["POST", "/threads/prepare"] },
  shown: { operation: "shown", route: ["GET", "/threads/shown"] },
  open: { operation: "open", route: ["GET", "/threads/open"] },
  reopen: { operation: "reopen", route: ["POST", "/threads/reopen"] },
} as const satisfies OperationTable<TriggerSource>;
