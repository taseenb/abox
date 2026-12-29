import { readFileSync } from "node:fs";

import type { AgentHarness } from "../contracts/agent-harness@1/types.ts";
import { inprocOpenCode } from "../src/adapter.ts";
import type { OpenCodeClient } from "../src/opencode.ts";

// OpenCode's paged `message.list`: the extension's messages tests read the client and the adapter with it; the core's
// dev seeder (runner/dev/seed-state.ts) writes its trails over it.
export type Msg = Record<string, any>;

/** The recorded messages of one of the four sessions (fixtures/README.md). */
export const trailFixture = (agent: string): Msg[] =>
  (JSON.parse(readFileSync(new URL(`./fixtures/trail/${agent}.json`, import.meta.url), "utf8")) as { data: Msg[] }).data;

/** The lead while it waits for the builder: its last message is still open, with no text yet. */
export function leadInProgress(): Msg[] {
  const messages = trailFixture("lead").slice(0, 7);
  const { id, type, agent, model, time } = messages.pop() as Msg;
  return [...messages, { id, type, agent, model, time: { created: time.created }, content: [{ type: "reasoning", text: "" }, { type: "text", text: "" }] }];
}

export interface MessageCall {
  sessionID: string;
  order?: string;
  cursor?: string;
  limit?: number;
}

export interface FakeOpenCode {
  client: OpenCodeClient;
  runtime: Pick<AgentHarness, "messages">;
  messages: Map<string, Msg[]>;
  calls: MessageCall[];
  failNext: Error | null;
}

/**
 * Only the `message.list` route of the OpenCode client, with the rules measured on a real OpenCode server: the first call
 * passes `order: "asc"`, later pages only `cursor` and `limit` (1 to 200), the default order is newest first, the last
 * non-empty page still carries `cursor.next`, and the walk ends on the first empty page. A call that breaks a rule
 * throws, as the server does. `pageSize` makes every page short.
 */
export function fakeOpenCode(initial: Record<string, Msg[]>, options: { pageSize?: number } = {}): FakeOpenCode {
  const messages = new Map<string, Msg[]>(Object.entries(initial).map(([id, list]) => [id, list.map((m) => structuredClone(m))]));
  const calls: MessageCall[] = [];
  const state: FakeOpenCode = {
    client: undefined as unknown as OpenCodeClient,
    // through the in-process adapter: the trail reads OpenCode's messages as agent-harness@1's
    runtime: { messages: (query) => inprocOpenCode(state.client, { log: () => {} }).messages(query) },
    messages,
    calls,
    failNext: null,
  };

  const encode = (index: number): string => Buffer.from(JSON.stringify({ index })).toString("base64url");
  const decode = (cursor: string): number => {
    try {
      const parsed = JSON.parse(Buffer.from(cursor, "base64url").toString("utf8")) as { index?: unknown };
      if (typeof parsed.index === "number") return parsed.index;
    } catch {
    }
    throw new Error("InvalidCursorError: not a cursor");
  };

  const list = async (input: MessageCall): Promise<{ data: Msg[]; cursor: { previous: string | null; next: string | null } }> => {
    calls.push({ ...input });
    if (state.failNext) {
      const error = state.failNext;
      state.failNext = null;
      throw error;
    }
    const all = messages.get(input.sessionID);
    if (!all) throw new Error("NotFoundError: no such session");
    if (input.limit !== undefined && (!Number.isInteger(input.limit) || input.limit < 1 || input.limit > 200)) {
      throw new Error("InvalidRequestError: limit must be 1 to 200");
    }
    if (input.cursor !== undefined && input.order !== undefined) {
      throw new Error("InvalidCursorError: Cursor cannot be combined with order");
    }
    const limit = Math.min(input.limit ?? 50, options.pageSize ?? 200);
    const start = input.cursor === undefined ? 0 : decode(input.cursor);
    const ordered = input.order === "asc" || input.cursor !== undefined ? all : [...all].reverse();
    const page = ordered.slice(start, start + limit).map((m) => structuredClone(m));
    if (page.length === 0) return { data: [], cursor: { previous: null, next: null } };
    return { data: page, cursor: { previous: encode(Math.max(0, start - 1)), next: encode(start + page.length) } };
  };

  state.client = { message: { list } } as unknown as OpenCodeClient;
  return state;
}
