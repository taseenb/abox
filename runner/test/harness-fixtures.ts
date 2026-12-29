// Neutral agent-harness@1 values for the unit tests (contracts/agent-harness@1/types.ts): a session and messages with
// every field set, the given ones over the defaults.
import type { Message, Session, ToolCall } from "../src/contracts.js";

export function neutralSession(given: Partial<Session> & { id: string }): Session {
  return {
    parent: null,
    role: "lead",
    directory: "/w",
    title: null,
    state: "idle",
    turns: given.idle ?? 0,
    error: null,
    agent: null,
    model: null,
    variant: null,
    cost: 0,
    tokens: { input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 },
    outcome: null,
    created: 0,
    updated: 0,
    busy: null,
    idle: null,
    context: null,
    handoff: null,
    questions: null,
    ...given,
  };
}

export function neutralMessage(given: Partial<Message> & { id: string; kind: Message["kind"] }): Message {
  return {
    session: "ses_1",
    role: given.kind === "assistant" ? "assistant" : "user",
    text: "",
    tools: [],
    time: { created: null, completed: null },
    model: null,
    agent: null,
    finish: null,
    tokens: null,
    cost: null,
    error: null,
    ...given,
  };
}

export function neutralTool(given: Partial<ToolCall> & { name: string }): ToolCall {
  return {
    id: null,
    status: "completed",
    title: "",
    input: {},
    output: [],
    error: null,
    child: null,
    time: { created: null, ran: null, completed: null },
    ...given,
  };
}

/** A session from OpenCode-shaped times: busy while `busy` is newer than `idle`, its turns mark the idle time. */
export function sessionAt(
  id: string,
  time: { created: number; updated: number; busy?: number; idle?: number },
  given: Partial<Session> = {},
): Session {
  const busy = typeof time.busy === "number" && (typeof time.idle !== "number" || time.idle < time.busy);
  return neutralSession({
    id,
    created: time.created,
    updated: time.updated,
    busy: time.busy ?? null,
    idle: time.idle ?? null,
    turns: time.idle ?? 0,
    state: busy ? "busy" : "idle",
    ...given,
  });
}
