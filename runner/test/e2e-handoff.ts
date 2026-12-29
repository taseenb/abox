// The e2e harness's long-run script: it keeps each session's `handoff.point` (create; the adapter is not given
// it) and the core's ask and last (the `handoff` op), and `session` reports the test's scripted `context` and `handoff`. What
// the adapter declares (health's `reminder`) is the side's `reminder` when a test sets it (e2e-harness.ts).
import type { AgentHarness, Handoff, HandoffAsk, Question, Session } from "../../contracts/agent-harness@1/types.ts";

/** What the core set on a session. */
export interface HeldHandoff {
  point?: number;
  /** The question rounds the task may still ask (`create`'s `handoff.rounds`). */
  rounds?: number;
  ask?: HandoffAsk;
  last?: boolean;
}

/** A test's script: what `session` reports for a session, given what the core set on it (none: the adapter's, null). */
export interface HandoffScript {
  reminder?: "tool" | "turn";
  /** Each session's point, ask and last, as the core set them (filled by the adapter's wrap). */
  handoffs?: Map<string, HeldHandoff>;
  context?: (session: Session, held: HeldHandoff) => Session["context"];
  handoff?: (session: Session, held: HeldHandoff) => Handoff | null;
  /** The accepted `ask_people` questions `session` reports (as given: the core checks them). */
  questions?: (session: Session, held: HeldHandoff) => Question[] | null;
}

/** Wraps `adapter`'s create, session and handoff with `side`'s script. */
export function scriptHandoffs(adapter: AgentHarness, side: HandoffScript): void {
  const create = adapter.create.bind(adapter);
  const session = adapter.session.bind(adapter);
  const handoff = adapter.handoff.bind(adapter);
  const held = (): Map<string, HeldHandoff> => (side.handoffs ??= new Map());
  // the point stays with the script: the e2e adapter has no folder for OpenCode's `abox-handoff.json`
  adapter.create = async ({ handoff: point, ...body }) => {
    const s = await create(body);
    if (point !== undefined) held().set(s.id, { point: point.point, ...(point.rounds !== undefined ? { rounds: point.rounds } : {}) });
    return s;
  };
  adapter.session = async (query) => {
    const s = await session(query);
    const set = held().get(s.id) ?? {};
    return {
      ...s,
      ...(side.context ? { context: side.context(s, set) } : {}),
      ...(side.handoff ? { handoff: side.handoff(s, set) } : {}),
      ...(side.questions ? { questions: side.questions(s, set) } : {}),
    };
  };
  adapter.handoff = async (body) => {
    const answer = await handoff(body);
    held().set(body.id, { ...held().get(body.id), ...(body.ask !== undefined ? { ask: body.ask } : {}), ...(body.last === true ? { last: true } : {}) });
    return answer;
  };
}
