// abox's handoff on Claude: the lead's context from its usage, the reminder after the lead's tool
// call (a PostToolUse callback's additionalContext, read by the model in the same turn) and the check of its handoff
// call (a PreToolUse callback for mcp__abox__handoff, before the call reaches abox's MCP server). A subagent's call
// (the hook input's agent_id) gets no reminder, and its handoff is refused. After its accepted handoff the lead's every
// tool call is refused. The point counts only MIN_SESSION_TOKENS past the session's first read.
// And the check of the lead's mcp__abox__ask_people call: the lead only, once a session, only with
// rounds left, never while the core asked a handoff; the accepted questions are kept on the session and the
// session counts as asked (`answers`).
// harness.ts keeps the session; turn.ts places the callbacks.
import { checkHandoff, checkQuestions, MIN_SESSION_TOKENS } from "../contracts/agent-harness@1/handoff.ts";
import type { Handoff, HandoffAsk, Question, Session } from "../contracts/agent-harness@1/types.ts";
import { MODELS, modelOf } from "./catalog.ts";
import { ASK_PEOPLE_TOOL, HANDOFF_TOOL } from "./roles.ts";
import type { HookCallback, ModelUsage, PostHookCallback } from "./sdk.ts";

/** An ignored reminder comes again once the context has grown by this many tokens. */
const REPEAT_TOKENS = 30_000;

/** The refusal of the lead's tool calls after its accepted handoff. */
export const HANDED_OFF = "You handed off. End your turn now.";

/** The asks the core may make (the `handoff` op). */
export const ASKS: readonly HandoffAsk[] = ["pause", "budget", "limit", "answers", "confirm"];

/**
 * What the core set on a session: `create`'s point (tokens; none: the session never rotates) and rounds (the question
 * rounds the task has left; none or 0: `ask_people` is refused), the `handoff` op's `ask` and `last`; the context at
 * the last reminder (`reminded_at`) and at the session's first read (`base`).
 */
export interface Rotation {
  point?: number;
  rounds?: number;
  ask?: HandoffAsk;
  last?: boolean;
  reminded_at?: number;
  base?: number;
}

/** The part of a session the callbacks read and change. */
interface Watched {
  rotation: Rotation;
  context: Session["context"];
  handoff: Handoff | null;
  questions: Question[] | null;
}

/** The hooks' callbacks of one session's turn: `pre` for the handoff and ask_people calls, `post` after every tool call. */
export interface HandoffHooks {
  pre: HookCallback;
  post: PostHookCallback;
}

const ASKED: Readonly<Record<HandoffAsk, string>> = {
  pause: "A person paused this task.",
  budget: "This task reached its budget.",
  limit: "This is the task's last session.",
  answers: "You asked the people. Call `handoff` with your work so far, then end your turn.",
  confirm: "A person changed a decision. Settle your work and call `handoff`; abox continues after the change is confirmed.",
};

/** The asks whose words already say what to do (no "Hand off now:"). */
const SAYS_HOW: readonly HandoffAsk[] = ["answers", "confirm"];

const k = (tokens: number): string => `${Math.round(tokens / 1000)}k`;

const tokensOf = (w: Watched): number => w.context?.tokens ?? 0;

/** The context of a main-thread assistant message's usage: its input plus the cache it read and wrote. */
export function contextTokens(usage: Record<string, number>): number {
  return (usage.input_tokens ?? 0) + (usage.cache_read_input_tokens ?? 0) + (usage.cache_creation_input_tokens ?? 0);
}

/** The model's window: the catalog's `context`, else the result's `contextWindow` for the model, else null. */
export function windowOf(ref: string | null, usage?: Record<string, ModelUsage>): number | null {
  const got = ref === null ? null : modelOf(ref);
  const model = got !== null && "model" in got ? got.model : null;
  const listed = MODELS.find((m) => m.id === model)?.context;
  if (typeof listed === "number" && listed > 0) return listed;
  const rows = Object.entries(usage ?? {}).filter(([, u]) => typeof u?.contextWindow === "number" && u.contextWindow > 0);
  const row = rows.find(([name]) => model !== null && name.startsWith(model)) ?? rows[0];
  return row === undefined ? null : row[1].contextWindow!;
}

/** The context the reminder waits for: the point, and at least MIN_SESSION_TOKENS past the session's first read. */
const pointOf = (w: Watched): number => Math.max(w.rotation.point ?? 0, (w.rotation.base ?? 0) + MIN_SESSION_TOKENS);

/** Whether the core's settings make the lead hand off now: past the point, or asked. */
function due(w: Watched): boolean {
  const { point, ask } = w.rotation;
  return ask !== undefined || (point !== undefined && tokensOf(w) >= pointOf(w));
}

/** abox's reminder: why (the ask, or the context past the point), then the three steps. */
function reminderText(w: Watched): string {
  const { point, ask, last } = w.rotation;
  const why = ask !== undefined ? ASKED[ask] : `The context is at ${k(tokensOf(w))} tokens (the handoff point is ${k(point ?? 0)}).`;
  const lastly = last === true && ask !== "limit" ? ` ${ASKED.limit}` : "";
  return [
    `[abox] ${why}${lastly}${ask !== undefined && SAYS_HOW.includes(ask) ? "" : " Hand off now:"}`,
    "1. Settle the task: wait for running subagents, and stop any that has run more than 5 minutes. " +
      "Finish the file you are in the middle of. Unfinished work is fine: list it.",
    "2. Call the handoff tool with the fields.",
    "3. When it answers Accepted, end your turn.",
  ].join("\n");
}

const deny = (reason: string) => ({ hookSpecificOutput: { hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: reason } });

/**
 * The refusal of ask_people while the core asked the session to hand off (a pause, a budget, a
 * confirmation) or marked it the task's last (`last`, in the limit's words): agentd would drop the questions, so they
 * go in the handoff. "Hand off now." only when the session is due (`now`); below its point the last
 * session keeps working. Null for neither.
 */
function askRefused(ask: HandoffAsk | undefined, last: boolean | undefined, now: boolean): string | null {
  const core = ask !== undefined && ask !== "answers" ? ask : last === true ? "limit" : undefined;
  if (core === undefined) return null;
  const how = SAYS_HOW.includes(core) ? " Put" : now ? " Hand off now. Put" : " Keep working, and when you hand off, put";
  return `${ASKED[core]}${how} your questions in the handoff's \`questions\`.`;
}

/**
 * The lead's ask_people call, checked before it runs: kept on the session, which counts as asked, or refused.
 * The core's own ask stays: refused while it is one, and an accepted call sets `answers` only where it was none.
 */
function askPeople(w: Watched, agent: string | undefined, input: unknown, save: () => void) {
  if (agent !== undefined) return deny("Only the lead can ask the people. Report the question to the lead.");
  const refused = askRefused(w.rotation.ask, w.rotation.last, due(w));
  if (refused !== null) return deny(refused);
  if (w.questions !== null) return deny("You asked already. Call `handoff` now.");
  if (!((w.rotation.rounds ?? 0) > 0)) {
    return deny("This task has no question rounds left. Decide yourself, and record the decision in your handoff.");
  }
  const checked = checkQuestions(input);
  if ("problem" in checked) return deny(checked.problem);
  w.questions = checked.questions;
  setAsk(w.rotation, "answers", false);
  save();
  return {};
}

/** The callbacks of session w's turn; `save` keeps the session after a change. */
export function handoffHooks(w: Watched, save: () => void): HandoffHooks {
  return {
    // every tool call of the lead after its accepted handoff is refused; the lead's handoff call, checked before
    // it runs: kept on the session when it is good, refused with the reason; the same for its ask_people call
    pre: async (input) => {
      if (input.agent_id === undefined && w.handoff !== null) return deny(HANDED_OFF);
      if (input.tool_name === ASK_PEOPLE_TOOL) return askPeople(w, input.agent_id, input.tool_input, save);
      if (input.tool_name !== HANDOFF_TOOL) return {};
      if (input.agent_id !== undefined) return deny("Only the lead can hand off. Report back to it instead.");
      const { point, ask } = w.rotation;
      if (ask === undefined && point === undefined) return deny("This session does not hand off. Keep working.");
      if (!due(w)) return deny(`Not yet: the context is at ${k(tokensOf(w))} of ${k(pointOf(w))}. Keep working. A reminder will say when.`);
      const checked = checkHandoff(input.tool_input);
      if ("problem" in checked) return deny(checked.problem);
      w.handoff = checked.handoff;
      save();
      return {};
    },
    // after the lead's other tool calls (ask_people's answer says what comes next): the reminder when due and none came
    // in the last REPEAT_TOKENS
    post: async (input) => {
      if (input.agent_id !== undefined || input.tool_name === HANDOFF_TOOL || input.tool_name === ASK_PEOPLE_TOOL || w.handoff !== null || !due(w)) return {};
      const at = w.rotation.reminded_at;
      if (at !== undefined && tokensOf(w) < at + REPEAT_TOKENS) return {};
      w.rotation.reminded_at = tokensOf(w);
      save();
      return { hookSpecificOutput: { hookEventName: "PostToolUse", additionalContext: reminderText(w) } };
    },
  };
}

/** The `handoff` op's change: a new ask reminds at once (the earlier reminder's repeat is reset); `last` stays set. */
export function setAsk(r: Rotation, ask: HandoffAsk | undefined, last: boolean): void {
  if (ask !== undefined && ask !== r.ask) {
    r.ask = ask;
    delete r.reminded_at;
  }
  if (last) r.last = true;
}
