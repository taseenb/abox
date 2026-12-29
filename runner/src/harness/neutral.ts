/** The core's reading of agent-harness@1's neutral types; no harness's own type (an adapter maps onto these). */
import type { SessionCost } from "../budgets.js";
import type { ErrorInfo, HarnessClient, Message, Session } from "../contracts.js";

/** Every call to the harness is short (a prompt only queues its message): one bound for all. */
export const HARNESS_CALL_MS = 60_000;

export function boundText(ms: number): string {
  return ms >= 1000 && ms % 1000 === 0 ? `${ms / 1000} s` : `${ms} ms`;
}

/** What a run's session is told when the harness restarted under its turn (`prompt {wake: true}`), once. */
export const WAKE_TEXT =
  "The server restarted while you were working. Continue from where you left off without repeating completed work.";

/** What a stalled run's agent is told in the new turn after its silent one was interrupted (`prompt {wake: true}`), once. */
export const STALL_NUDGE =
  "abox interrupted your turn: it showed no activity for too long. Continue from where you left off without repeating completed work, and end with your final summary.";

/** The rejection a pending permission gets: a reject with no message permanently wedges a harness session. */
export const HEADLESS_REJECTION = "abox runs headless";

/** A turn ended since `baseline` (its `turns` then): an outcome, a newer mark, not busy (a woken session keeps both). */
export function isComplete(session: Session, baseline: number): boolean {
  return session.outcome !== null && session.turns > baseline && session.state !== "busy";
}

export function finalText(messages: readonly Message[]): string {
  return messages.filter((message) => message.kind === "assistant").at(-1)?.text.trim() ?? "";
}

function describeError(error: { type: string; message: string; status?: unknown }): string {
  const status = typeof error.status === "number" ? ` (HTTP ${error.status})` : "";
  return `${error.type}${status}${error.message ? `: ${error.message}` : ""}`;
}

/** `type (HTTP status): message`, null when the error names neither a type nor a message. */
export function errorText(error: ErrorInfo | null): string | null {
  if (error === null || (error.type === null && error.message === null)) return null;
  return describeError({ type: error.type ?? "error", message: error.message ?? "", status: error.status });
}

export function lastIdleError(messages: readonly Message[]): string | null {
  const idle = messages.filter((message) => message.kind === "idle").at(-1);
  return idle?.error ? describeError({ type: String(idle.error.type), message: idle.error.message ?? "", status: idle.error.status }) : null;
}

export function sessionUsage(session: Session): { costUSD: number; input: number; output: number } {
  return { costUSD: session.cost, input: session.tokens.input, output: session.tokens.output };
}

function isoOf(ms: unknown): string | undefined {
  return typeof ms === "number" && Number.isFinite(ms) && ms > 0 ? new Date(ms).toISOString() : undefined;
}

const count = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);

/** A session's row of its run's cost (budgets.ts `SessionCost`). */
export function sessionCost(session: Session): SessionCost {
  const costUSD = Number.isFinite(session.cost) && session.cost > 0 ? session.cost : 0;
  const tokens = session.tokens;
  const used = tokens.input + tokens.output + tokens.reasoning + tokens.cache_read + tokens.cache_write;
  const busy = session.state === "busy";
  const startedAt = isoOf(session.created);
  const endedAt = busy ? undefined : isoOf(session.idle);
  return {
    id: session.id,
    agent: session.agent,
    parent: session.parent,
    model: session.model,
    ...(session.variant ? { variant: session.variant } : {}),
    ...(startedAt ? { startedAt } : {}),
    ...(endedAt ? { endedAt } : {}),
    costUSD,
    tokens: {
      input: count(tokens.input),
      output: count(tokens.output),
      reasoning: count(tokens.reasoning),
      cacheRead: count(tokens.cache_read),
      cacheWrite: count(tokens.cache_write),
    },
    unpriced: costUSD === 0 && used > 0,
    state: busy ? "active" : session.outcome ? "done" : "idle",
  };
}

const MESSAGE_PAGES_MAX = 50;

/** One page of a session's messages and the cursor that fetched it (none: the first page). */
export interface ReadPage {
  from?: string;
  messages: Message[];
}

/** A session's messages from page `from` on, until an empty page or the end. */
export async function readPages(harness: Pick<HarnessClient, "messages">, id: string, from?: string): Promise<ReadPage[]> {
  const pages: ReadPage[] = [];
  let cursor = from;
  for (let page = 0; page < MESSAGE_PAGES_MAX; page += 1) {
    const listed = await harness.messages(cursor === undefined ? { id } : { id, from: cursor });
    if (listed.messages.length === 0) break;
    pages.push({ ...(cursor === undefined ? {} : { from: cursor }), messages: listed.messages });
    if (!listed.next) break;
    cursor = listed.next;
  }
  return pages;
}

export async function contextOf(harness: Pick<HarnessClient, "messages">, id: string): Promise<Message[]> {
  return (await harness.messages({ id, context: true })).messages;
}
