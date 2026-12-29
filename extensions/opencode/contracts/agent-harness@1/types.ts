// agent-harness@1's types (README.md has each operation). No harness's own type crosses it (no SDK type). The box's
// Node runs this file with type stripping: no enum, no namespace, no parameter property, `import type` for a type.
import type { OperationTable } from "../lib/serve.ts";
import type { Handoff, Question } from "./handoff.ts";

export { HostError, isHostError } from "../lib/host-error.ts";
export type { HostErrorBody, HostErrorKind } from "../lib/host-error.ts";
export type { Handoff, Question } from "./handoff.ts";

/** The core's session roles: `create` takes each of them. */
export const ROLES = ["triage", "lead", "builder", "reviewer", "explorer"] as const;
export type Role = (typeof ROLES)[number];
export type SessionState = "idle" | "busy" | "error";

export interface Tokens {
  input: number;
  output: number;
  reasoning: number;
  cache_read: number;
  cache_write: number;
}

export interface Session {
  id: string;
  /** null for a root session. */
  parent: string | null;
  role: Role;
  directory: string;
  title: string | null;
  state: SessionState;
  /**
   * The completed-turn mark: it grows when a turn ends (OpenCode: the last idle time), the baseline the core's completion
   * check compares (a turn ended since the prompt: `turns` above the baseline, an `outcome`, not busy).
   */
  turns: number;
  /** A session-level error the harness reports, else null (a turn's error is its `idle` message's). */
  error: string | null;
  agent: string | null;
  /** `provider/model`, else null; `variant` its variant, else null. */
  model: string | null;
  variant: string | null;
  /** USD so far, as the harness reports it (0 when it has none). */
  cost: number;
  tokens: Tokens;
  /** How its last turn ended (`succeeded`, `failed`, `interrupted`), null before its first. */
  outcome: string | null;
  /** Times in ms since the epoch: `busy` when its last turn started, `idle` when its last turn ended (null: never). */
  created: number;
  updated: number;
  busy: number | null;
  idle: number | null;
  /**
   * The lead's context now: the last main-thread assistant message's input plus cache tokens (`tokens`), the model's
   * window (`window`, null when unknown); null when the harness has none yet.
   */
  context: { tokens: number; window: number | null } | null;
  /** The accepted `handoff` call's fields (abox's MCP tool, handoff.ts), else null. */
  handoff: Handoff | null;
  /** The accepted `ask_people` call's questions (abox's MCP tool, handoff.ts `checkQuestions`), else null. */
  questions: Question[] | null;
}

/**
 * Why the core asks a lead to hand off now: a pause, the budget, the session limit, the lead asked the people
 * (`answers`), a contradiction holds the task (`confirm`).
 */
export type HandoffAsk = "pause" | "budget" | "limit" | "answers" | "confirm";

/** An error as the harness reports it: `type (HTTP status): message`. */
export interface ErrorInfo {
  type: string | null;
  message: string | null;
  status: number | null;
}

/** A tool's output part: `text` (its `text`), `file` (`name`, `uri`, `mime`), or another kind (its `type`). */
export interface ContentPart {
  type: string | null;
  text: string | null;
  name: string | null;
  uri: string | null;
  mime: string | null;
}

export interface ToolCall {
  id: string | null;
  name: string;
  /** The harness's word for its state (`pending`, `running`, `completed`, `error`). */
  status: string;
  title: string;
  /** Its input as the harness holds it: a JSON value (an object of arguments, or text while it streams). */
  input: unknown;
  output: ContentPart[];
  error: ErrorInfo | null;
  /** The session it started (a subagent call), else null. */
  child: string | null;
  /** ms since the epoch, null when unknown. */
  time: { created: number | null; ran: number | null; completed: number | null };
}

/**
 * `user`, `assistant`, `synthetic` (a block a plugin or the harness added: `source` `memory` for the memory's), `idle`
 * (a turn ended: `outcome`, `error`), `shell` (`command`, `output`, `status`), `other` (any other kind: not recorded).
 */
export type MessageKind = "user" | "assistant" | "synthetic" | "idle" | "shell" | "other";

export interface Message {
  id: string;
  session: string;
  kind: MessageKind;
  role: "user" | "assistant";
  /** The text: a user's or synthetic block's text, an assistant's text parts joined with a line break (untrimmed). */
  text: string;
  tools: ToolCall[];
  /** ms since the epoch, null when unknown; `completed` null while an assistant's message or a shell runs. */
  time: { created: number | null; completed: number | null };
  /** An assistant's `provider/model` (provider `unknown` when the harness names none), else null. */
  model: string | null;
  agent: string | null;
  finish: string | null;
  /** An assistant's tokens, null when the harness reported none. */
  tokens: Tokens | null;
  /** An assistant's USD, null when the harness reported none. */
  cost: number | null;
  error: ErrorInfo | null;
  source?: "memory" | "other";
  outcome?: string | null;
  status?: string | null;
  command?: string;
  output?: string;
}

export interface MessagePage {
  messages: Message[];
  /** null at the end. */
  next: string | null;
}

/** One session's row of a run's cost: runner/src/budgets.ts `SessionCost`. */
export interface SessionCost {
  id: string;
  agent: string | null;
  parent: string | null;
  model: string | null;
  variant?: string;
  startedAt?: string;
  endedAt?: string;
  costUSD: number;
  tokens: { input: number; output: number; reasoning?: number; cacheRead?: number; cacheWrite?: number };
  unpriced: boolean;
  state?: "active" | "idle" | "done";
}

/** A run's cost, the root and every descendant: runner/src/budgets.ts `RunCost`. */
export interface RunCost {
  totalUSD: number;
  sessions: SessionCost[];
  unpriced: boolean;
  signature?: string;
  updated?: Record<string, number>;
  /**
   * Each session of the tree and when (ms) its agent last acted: a new message, a tool call or a tool result; a call
   * still running counts as now, up to the harness's bound on a call past its start. Optional: without it the core
   * reads `updated`.
   */
  activity?: Record<string, number>;
}

export interface Permission {
  id: string;
  session: string;
  action: string;
  resource: string;
}

/**
 * A provider's key: `env` the variables its key is read from (empty: it signs in another way), `sealed` the box holds
 * its key (the request's `sealed`), `extra` what it needs beyond one key (the form's fields), when it does.
 */
export interface CatalogKey {
  env: string[];
  sealed: boolean;
  extra?: string;
}

export interface CatalogProvider {
  id: string;
  name: string;
  key: CatalogKey;
  /** A provider the harness's own configuration adds (the admin's), not its built-in list. */
  custom: boolean;
  /** The API it speaks, when the harness knows it (`openai`: OpenAI-compatible at `base_url`; another API's name). */
  api?: string;
  base_url?: string;
}

export interface CatalogModel {
  provider: string;
  id: string;
  name: string;
  /** USD per million tokens; absent: unpriced. */
  price?: { input: number; output: number };
  context?: number;
  output?: number;
  /** false: the model reports no tool use. */
  tools?: boolean;
  /** `#variant`s (OpenCode's variants, Claude Code's effort levels); absent: the harness does not say (checked when a session starts). */
  variants?: string[];
  default_variant?: string;
  /** Other names the harness accepts for the model (Claude Code's `opus`), shown and searched; the reference stays `provider/id`. */
  aliases?: string[];
}

/** `catalog`'s answer: the providers, a page of models, `next` the cursor of the following page (null: the last). */
export interface Catalog {
  providers: CatalogProvider[];
  models: CatalogModel[];
  next: string | null;
}

/**
 * `catalog`'s request: `query` (a case-insensitive part of `provider/id` or the name), `provider` (one provider only),
 * `limit` (models per page; 0 or none: all), `cursor` (a `next`), `online` (the harness's current list, when it has
 * one, not its offline one), `sealed` (the provider ids whose key the box holds).
 */
export interface CatalogRequest {
  query?: string;
  provider?: string;
  limit?: number;
  cursor?: string;
  online?: boolean;
  sealed?: string[];
}

/** `health`: which harness, its version, its instance (changes on a restart: the core's recovery keys on it). */
export interface HarnessHealth {
  status: "ok";
  harness: string;
  version: string;
  instance: string;
  ready: boolean;
  problems: string[];
  /**
   * When a steer (a `prompt` with `first: false` on a busy session) reaches the model: "now", at its next step in the
   * current turn; "turn", after the turn ends.
   */
  steer: "now" | "turn";
  /**
   * Where abox's handoff reminder reaches the lead: "tool", added to the result of the lead's next tool call; "turn",
   * only when the turn ends (the core sends it as a steer).
   */
  reminder: "tool" | "turn";
}

/** `models`' answer: each role whose model cannot be used, and why. */
export interface ModelProblem {
  role: string;
  ref: string;
  detail: string;
  /** "variant": the model is usable but does not offer the `#variant` asked (no key fixes it). */
  cause?: "variant";
}

/**
 * `ask`'s request: a question, the context it is answered from, the model to answer with (`provider/model` or
 * `provider/model#variant`). Root asks about abox (the context: what root gathered, skills, the box's state); agentd
 * asks with `purpose: "interpret"` (what people's new messages mean for a task, answered in JSON). `purpose` picks the
 * instructions (ask.ts `askInstructions`; absent: abox's). Bounds: ask.ts.
 */
export interface AskRequest {
  question: string;
  context: string;
  model: string;
  purpose?: "interpret";
}

/** `ask`'s answer: its text (Markdown, at most 64 KiB), the model that answered, its cost (0 when `unpriced`). */
export interface AskAnswer {
  text: string;
  model: string;
  costUSD: number;
  unpriced: boolean;
}

/** How `ask` is called: `signal` aborts when its request closes (root's caller went): the harness ends the model's turn. */
export interface AskCall {
  signal?: AbortSignal;
}

/** How `askStream` is called: `ask`'s call, and `delta`, given each piece of the answer's text as the model writes it. */
export interface AskStreamCall extends AskCall {
  delta(text: string): void;
}

/** `ask_stream`'s last event, when the model answered: the model that answered, its cost (0 when `unpriced`). */
export interface AskStreamEnd {
  model: string;
  costUSD: number;
  unpriced: boolean;
}

export interface AgentHarness {
  health(): Promise<HarnessHealth>;
  catalog(query?: CatalogRequest): Promise<Catalog>;
  /**
   * Checks a model reference (`provider/model#variant`) per role. `unpriced`: the references asked whose runs the
   * harness cannot give a precise cost for (none: all priced).
   */
  models(body: { roles: Record<string, string> }): Promise<{ problems: ModelProblem[]; unpriced?: string[] }>;
  /**
   * Creates a session, ready for its first prompt (the harness waits for its own plugins). `subagents`: the model every
   * session this one starts uses (a run's override), whatever the harness's own configuration says. `handoff.point`:
   * the context (tokens) at which the harness reminds the lead to hand off (absent: the session never rotates).
   * `handoff.rounds`: the question rounds the task has left (absent or 0: `ask_people` is refused).
   */
  create(body: { role: Role; directory: string; title: string; parent?: string; model: string; subagents?: string; handoff?: { point: number; rounds?: number } }): Promise<Session>;
  session(query: { id: string }): Promise<Session>;
  tree(query: { id: string }): Promise<{ sessions: Session[] }>;
  /**
   * Accepted: the turn runs (poll `session`). `first`: the session's first prompt; else a steer. `wake`: the harness
   * restarted under the session's turn: continue it (the harness's own resume when it has one).
   */
  prompt(body: { id: string; text: string; first: boolean; wake?: boolean }): Promise<Record<string, never>>;
  /**
   * A page of the session's messages, oldest first, from the cursor `from` (none: the first page); an empty page ends
   * them. `context`: only what the session's context window holds now (after a compaction), in one page.
   */
  messages(query: { id: string; from?: string; context?: boolean }): Promise<MessagePage>;
  interrupt(body: { id: string }): Promise<{ interrupted: boolean }>;
  /** The session's pending permissions; with `reject`, rejects each with that message and answers what is left. */
  permissions(body: { id: string; reject?: string }): Promise<{ permissions: Permission[] }>;
  cost(query: { root: string }): Promise<RunCost>;
  /**
   * The core asks the lead to hand off now (`ask`: why), or marks the task's last allowed session (`last`). The
   * harness keeps both on the session. An unknown session is `not_found`.
   */
  handoff(body: { id: string; ask?: HandoffAsk; last?: boolean }): Promise<Record<string, never>>;
  /**
   * One question answered by one model turn with no tool, no settings, no hook and no MCP server, in an empty private
   * folder; no session is kept. One at a time: another ask while one runs is `unavailable`. The model's failure (an
   * error, no answer past 120 s) is `failed`; its provider refusing the box's sign-in or key is `rejected`.
   * `call.signal`: its request closed; the turn ends at once and the next question may come.
   */
  ask(body: AskRequest, call?: AskCall): Promise<AskAnswer>;
  /**
   * `ask` with its answer's text given as it comes (`call.delta`), then its model and cost (revision 2). Optional: a
   * provider built for revision 1 has none and answers its route 404, and the core asks `ask` (ask.ts `serveAskStream`
   * writes the events).
   */
  askStream?(body: AskRequest, call: AskStreamCall): Promise<AskStreamEnd>;
}

export const AGENT_HARNESS_OPERATIONS = {
  health: { operation: "health", route: ["GET", "/health"] },
  catalog: { operation: "catalog", route: ["GET", "/catalog"] },
  models: { operation: "models", route: ["POST", "/models"] },
  create: { operation: "create", route: ["POST", "/sessions"] },
  session: { operation: "session", route: ["GET", "/session"] },
  tree: { operation: "tree", route: ["GET", "/session/tree"] },
  prompt: { operation: "prompt", route: ["POST", "/session/prompt"] },
  messages: { operation: "messages", route: ["GET", "/session/messages"] },
  interrupt: { operation: "interrupt", route: ["POST", "/session/interrupt"] },
  permissions: { operation: "permissions", route: ["POST", "/session/permissions"] },
  cost: { operation: "cost", route: ["GET", "/cost"] },
  handoff: { operation: "handoff", route: ["POST", "/session/handoff"] },
  ask: { operation: "ask", route: ["POST", "/ask"] },
  askStream: { operation: "ask_stream", route: ["POST", "/ask/stream"] },
} as const satisfies OperationTable<AgentHarness>;

/**
 * Why an operation failed: `unavailable` (the harness is not serving now; ask again), `not_found` (no such session),
 * `rejected` (this request will not work again), `model_unusable` (the model asked cannot be used: the core's
 * ModelUnusableError), `failed` (`ask`: the harness asked and the model failed: a provider's error, a rate limit, an
 * overload, no answer in time). Over HTTP: 503, 404, 409/422, 422, 502.
 */
export type HarnessErrorKind = "unavailable" | "not_found" | "rejected" | "model_unusable" | "failed";

export interface HarnessErrorBody {
  error: string;
  kind?: HarnessErrorKind;
  hint?: string;
}

export const HARNESS_ERROR_STATUS: Readonly<Record<HarnessErrorKind, number>> = {
  unavailable: 503,
  not_found: 404,
  rejected: 422,
  model_unusable: 422,
  failed: 502,
};

// one brand for every copy of this file (each extension carries its kit, extensions/ID/contracts/, so a
// test or a host that loads two copies in one process still knows the other's HarnessError): instanceof reads it
const HARNESS_ERROR: unique symbol = Symbol.for("abox.contracts.HarnessError");

export class HarnessError extends Error {
  readonly kind: HarnessErrorKind;
  readonly hint?: string;

  constructor(kind: HarnessErrorKind, message: string, options: { hint?: string; cause?: unknown } = {}) {
    super(message, options.cause === undefined ? undefined : { cause: options.cause });
    this.name = "HarnessError";
    this.kind = kind;
    if (options.hint !== undefined) this.hint = options.hint;
  }

  get [HARNESS_ERROR](): true {
    return true;
  }

  static override [Symbol.hasInstance](value: unknown): boolean {
    return typeof value === "object" && value !== null && (value as { [HARNESS_ERROR]?: unknown })[HARNESS_ERROR] === true;
  }
}

export function isHarnessError(error: unknown): error is HarnessError {
  return error instanceof HarnessError;
}
