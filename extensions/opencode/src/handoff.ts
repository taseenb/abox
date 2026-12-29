// abox's handoff on OpenCode. The extension keeps what the core set on each lead session (`create`'s
// point, the `handoff` op's ask and last) in `abox-handoff.json` beside OpenCode's database, as runmodels.ts keeps
// its file: abox's plugin (config/abox-repo-env.js) reads it at each tool call, so a change needs no restart. The
// plugin adds the reminder after the lead's tool call and checks its handoff call. The session's answer reads the
// context and the accepted handoff from the session's newest messages. The agents can rewrite the file (they share
// the account with the service and OpenCode), as they can already prompt any session through OpenCode's API: it widens
// nothing (docs/security.md, the agents' account). And `create`'s question rounds,
// which the plugin reads to refuse a lead's `ask_people` call with none left, and the accepted questions read back from
// the session's messages; a session that asked counts as asked (`answers`) in the file too, set by the service alone.
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { checkHandoff, checkQuestions } from "../contracts/agent-harness@1/handoff.ts";
import type { Handoff, HandoffAsk, Question } from "../contracts/agent-harness@1/types.ts";

const HANDOFFS = "abox-handoff.json";
/** abox's MCP server's tool as OpenCode names it to the model (`<server>_<tool>`). */
const HANDOFF_TOOL = "abox_handoff";
/** And its questions to the people. */
const ASK_PEOPLE_TOOL = "abox_ask_people";
/** The asks the core may make (the `handoff` op). */
export const ASKS: readonly HandoffAsk[] = ["pause", "budget", "limit", "answers", "confirm"];
const KEPT = 256;

/**
 * One lead session's settings: the point (tokens; none: it never rotates), the question rounds left (none or 0:
 * `ask_people` is refused), the core's ask, the last session.
 */
interface HandoffEntry {
  point?: number;
  rounds?: number;
  ask?: HandoffAsk;
  last?: boolean;
}

/** The file beside the service's OPENCODE_DB (the plugin finds it the same way); null without one. */
export function handoffsFile(env: Record<string, string | undefined> = process.env): string | null {
  const db = env.OPENCODE_DB;
  return db ? join(dirname(db), HANDOFFS) : null;
}

const isEntry = (v: unknown): v is HandoffEntry => v !== null && typeof v === "object" && !Array.isArray(v);

export function readHandoffs(file: string): Record<string, HandoffEntry> {
  try {
    const parsed = JSON.parse(readFileSync(file, "utf8")) as unknown;
    if (!isEntry(parsed)) return {};
    return Object.fromEntries(Object.entries(parsed).filter(([, v]) => isEntry(v))) as Record<string, HandoffEntry>;
  } catch {
    return {};
  }
}

/** Changes `session`'s entry (null: removes it; the newest last), atomically. */
export function setHandoff(file: string, session: string, change: (entry: HandoffEntry | undefined) => HandoffEntry | null): void {
  const all = readHandoffs(file);
  const next = change(all[session]);
  const entries = Object.entries(all).filter(([id]) => id !== session);
  if (next !== null) entries.push([session, next]);
  mkdirSync(dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, JSON.stringify(Object.fromEntries(entries.slice(-KEPT))), { mode: 0o600 });
  renameSync(tmp, file);
}

/** The `handoff` op's change: the ask replaces the earlier one; `last` stays set once set. */
export function askedEntry(entry: HandoffEntry | undefined, ask: HandoffAsk | undefined, last: boolean): HandoffEntry {
  return { ...(entry ?? {}), ...(ask === undefined ? {} : { ask }), ...(last || entry?.last === true ? { last: true } : {}) };
}

/** A session whose lead asked the people counts as asked (`answers`), unless the core asked already. */
export function markAsked(file: string, session: string): void {
  const entry = readHandoffs(file)[session];
  if (entry !== undefined && entry.ask === undefined) setHandoff(file, session, (e) => askedEntry(e, "answers", false));
}

type Obj = Record<string, unknown>;
const obj = (value: unknown): Obj => (value && typeof value === "object" && !Array.isArray(value) ? (value as Obj) : {});
const n = (value: unknown): number => (typeof value === "number" && Number.isFinite(value) ? value : 0);

/** The context of an assistant message's tokens: its input plus the cache it read and wrote. */
function contextTokens(tokens: unknown): number {
  const t = obj(tokens);
  return n(t.input) + n(obj(t.cache).read) + n(obj(t.cache).write);
}

/**
 * From a session's messages, newest first: the context (the newest assistant message with tokens), the accepted
 * handoff (the newest completed handoff call's input, checked again: agentd reads it as untrusted text) and the
 * accepted questions (the newest completed ask_people call whose input checks).
 */
export function readSession(newestFirst: readonly unknown[]): { tokens: number | null; handoff: Handoff | null; questions: Question[] | null } {
  let tokens: number | null = null;
  let handoff: Handoff | null = null;
  let questions: Question[] | null = null;
  let seenCall = false;
  for (const raw of newestFirst) {
    const message = obj(raw);
    if (message.type !== "assistant") continue;
    if (tokens === null && message.tokens !== undefined) tokens = contextTokens(message.tokens);
    for (const part of Array.isArray(message.content) ? [...message.content].reverse().map(obj) : []) {
      if (part.type !== "tool" || obj(part.state).status !== "completed") continue;
      const input = obj(part.state).input;
      if (!seenCall && part.name === HANDOFF_TOOL) {
        seenCall = true;
        const checked = checkHandoff(input);
        if ("handoff" in checked) handoff = checked.handoff;
      } else if (questions === null && part.name === ASK_PEOPLE_TOOL) {
        const checked = checkQuestions(input);
        if ("questions" in checked) questions = checked.questions;
      }
    }
    if (tokens !== null && seenCall && questions !== null) break;
  }
  return { tokens, handoff, questions };
}
