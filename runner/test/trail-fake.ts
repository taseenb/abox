import { fakeAgentHarness, type FakeAgentHarness } from "../../contracts/agent-harness@1/fake.ts";
import type { AgentRuntime, Message } from "../src/contracts.js";
import { neutralSession } from "./harness-fixtures.js";
import { trailSessions, trailTranscript, type TrailAgent } from "./transcripts.js";

/** A `messages` read the trail made: the session and the cursor it started from (none: the first page). */
export interface MessageCall {
  id: string;
  from?: string;
}

/** A session's messages, held by the contract's fake: a test reads, replaces or changes them in place between ticks. */
export interface SessionMessages {
  get(id: string): Message[];
  set(id: string, list: Message[]): void;
}

export interface FakeTrailHarness {
  harness: FakeAgentHarness;
  runtime: Pick<AgentRuntime, "messages">;
  messages: SessionMessages;
  /** The `messages` reads, in order. */
  readonly calls: MessageCall[];
  /** The next read fails with this, once. */
  failNext: Error | null;
}

/**
 * The contract's fake harness (contracts/agent-harness@1/fake.ts) holding `initial`'s sessions and their messages, read
 * a page at a time (`pageSize`, default the fake's). A session not held is the harness's `not_found`.
 */
export function fakeTrail(initial: Record<string, Message[]>, options: { pageSize?: number } = {}): FakeTrailHarness {
  const harness = fakeAgentHarness({ ...(options.pageSize === undefined ? {} : { pageSize: options.pageSize }) });
  const messages: SessionMessages = {
    get: (id) => harness.heldMessages.filter((m) => m.session === id),
    set(id, list) {
      if (!harness.heldSessions.has(id)) harness.heldSessions.set(id, neutralSession({ id }));
      const held = harness.heldMessages;
      for (let i = held.length - 1; i >= 0; i -= 1) if (held[i]?.session === id) held.splice(i, 1);
      for (const message of list) message.session = id;
      held.push(...list);
    },
  };
  for (const [id, list] of Object.entries(initial)) messages.set(id, structuredClone(list));
  const state: FakeTrailHarness = {
    harness,
    runtime: {
      messages: async (query) => {
        if (state.failNext) {
          const error = state.failNext;
          state.failNext = null;
          harness.calls.push({ op: "messages", arg: { ...query } });
          throw error;
        }
        return harness.messages(query);
      },
    },
    messages,
    get calls() {
      return harness.calls.filter((call) => call.op === "messages").map((call) => call.arg as unknown as MessageCall);
    },
    failNext: null,
  };
  return state;
}

/** The four sessions of the recorded run, held by the fake. */
export const fixtureServer = (): FakeTrailHarness =>
  fakeTrail(Object.fromEntries(trailSessions().map((s) => [s.id, trailTranscript(s.agent as TrailAgent)])));
