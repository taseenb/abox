// agent-harness@1 on the Claude Agent SDK: a session is the service's own record, bound to the SDK's session id at its
// first turn's `system`/`init`; each turn is one `query()` with `resume` (its AbortController kept for `interrupt`).
// Messages are persisted under the state folder (a restart keeps them); a subagent's (`parent_tool_use_id`) become a
// child session. Cost is the latest result's `total_cost_usd` on an API key, unpriced on a sign-in. Approval prompts
// never reach anyone: the managed policy's dontAsk and canUseTool deny, so `permissions` is always empty. abox's
// handoff (reminder.ts): the context from the lead's usage, the reminder after its tool calls, its handoff call checked.
import { randomUUID } from "node:crypto";
import { mkdirSync, readdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  type AgentHarness,
  type Catalog,
  type CatalogRequest,
  type HandoffAsk,
  type HarnessHealth,
  HarnessError,
  type Message,
  type MessagePage,
  type Role,
  type RunCost,
  type Session,
  type SessionCost,
  type Tokens,
  type ToolCall,
} from "../contracts/agent-harness@1/types.ts";
import { activityOf } from "../contracts/agent-harness@1/activity.ts";
import { type AskOptions, askWith } from "./ask.ts";
import { catalog, check, modelOf } from "./catalog.ts";
import { ASKS, contextTokens, handoffHooks, type Rotation, setAsk, windowOf } from "./reminder.ts";
import { ROLES } from "./roles.ts";
import type { ContentBlock, ModelUsage, Query, QueryFn, SDKMessage } from "./sdk.ts";
import { subRef, type TurnDeps, turnOptions } from "./turn.ts";

/** What a session is told when the service restarted under its turn and the core gave no text. */
const WAKE_TEXT =
  "The server restarted while you were working. Continue from where you left off without repeating completed work.";
const PAGE = 200;

interface Record_ extends Session {
  sdk: string | null;
  messages: Message[];
  /** Steers that came while a turn ran: the next turn's text. */
  pending: string[];
  /** A Task call's id → the child session it started (a subagent). */
  subagents: Record<string, string>;
  /** The running turn's result so far (`result` message), null before it. */
  result: string | null;
  /** `create`'s `subagents`: the model of the builders it starts (a run's override; never the reviewer's). */
  sub?: string;
  /** The core's handoff settings: `create`'s point and rounds, the `handoff` op's ask and last, the last reminder's context. */
  rotation: Rotation;
}

export interface ClaudeHarnessOptions extends AskOptions, TurnDeps {
  query: QueryFn;
  /** The claude binary's version (the pin). */
  version: string;
  stateDir: string;
  now?: () => number;
}

const zeroTokens = (): Tokens => ({ input: 0, output: 0, reasoning: 0, cache_read: 0, cache_write: 0 });

function usageTokens(usage: Record<string, ModelUsage>): Tokens {
  const t = zeroTokens();
  for (const u of Object.values(usage ?? {})) {
    t.input += u.inputTokens ?? 0;
    t.output += u.outputTokens ?? 0;
    t.reasoning += u.thinkingTokens ?? 0;
    t.cache_read += u.cacheReadInputTokens ?? 0;
    t.cache_write += u.cacheCreationInputTokens ?? 0;
  }
  return t;
}

const text = (blocks: ContentBlock[] | string): string =>
  typeof blocks === "string" ? blocks : blocks.filter((b) => b.type === "text" && typeof b.text === "string").map((b) => b.text).join("\n");

/** The SDK's subagent tool: `Task`, `Agent` in newer Claude Code (session.ts allows both). */
const SDK_SUBAGENT_TOOLS = new Set(["Task", "Agent"]);

/**
 * A tool call in the contract's words: the SDK's subagent call is `subagent` with its role in `input.agent`, as the core
 * reads a subagent call (runner/src/run/reviews.ts counts a reviewer's rounds by them, trail.ts shows them); the SDK's
 * `subagent_type` stays (owner() reads it).
 */
export function contractCall(name: string, input: unknown): { name: string; input: unknown } {
  if (!SDK_SUBAGENT_TOOLS.has(name) || typeof input !== "object" || input === null || Array.isArray(input)) return { name, input };
  const fields = input as Record<string, unknown>;
  return { name: "subagent", input: typeof fields.subagent_type === "string" ? { ...fields, agent: fields.subagent_type } : fields };
}

function outputText(content: unknown): string {
  if (typeof content === "string") return content;
  if (Array.isArray(content)) return text(content as ContentBlock[]);
  return "";
}

export class ClaudeHarness implements AgentHarness {
  readonly instance = randomUUID();
  readonly ask: AgentHarness["ask"]; // one question, no tool, no session kept, one at a time (ask.ts)
  readonly askStream: NonNullable<AgentHarness["askStream"]>; // the same, its text as the model writes it (revision 2)
  private readonly o: ClaudeHarnessOptions;
  private readonly sessions = new Map<string, Record_>();
  private readonly running = new Map<string, { abort: AbortController; q: Query | null; interrupted: boolean }>();
  private readonly now: () => number;

  constructor(options: ClaudeHarnessOptions) {
    this.o = options;
    this.now = options.now ?? Date.now;
    ({ ask: this.ask, askStream: this.askStream } = askWith(options));
    this.load();
  }

  /** Whether a turn runs (the idle exit's `busy`: contracts' idle.ts); a turn cut by a stop is continued by `wake`. */
  busy(): boolean {
    return this.running.size > 0;
  }

  // the sessions kept: a turn the restart cut ends here (its `idle` says so); `prompt {wake}` continues it
  private load(): void {
    const dir = join(this.o.stateDir, "sessions");
    let names: string[] = [];
    try {
      names = readdirSync(dir).filter((n) => n.endsWith(".json"));
    } catch {
      return;
    }
    for (const name of names) {
      try {
        const s = JSON.parse(readFileSync(join(dir, name), "utf8")) as Record_;
        if (s.state === "busy") {
          s.state = "idle";
          s.outcome = "interrupted";
          s.error = "the harness restarted during the turn";
          s.idle = this.now();
          s.turns += 1;
        }
        s.pending = [];
        this.sessions.set(s.id, s);
      } catch {
        this.o.log?.({ level: "warn", msg: "a kept session is not readable", file: name });
      }
    }
  }

  private save(s: Record_): void {
    const dir = join(this.o.stateDir, "sessions");
    mkdirSync(dir, { recursive: true, mode: 0o700 });
    const file = join(dir, `${s.id}.json`);
    writeFileSync(`${file}.new`, JSON.stringify(s), { mode: 0o600 });
    renameSync(`${file}.new`, file);
  }

  private get(id: unknown): Record_ {
    const s = typeof id === "string" ? this.sessions.get(id) : undefined;
    if (s === undefined) throw new HarnessError("not_found", `no session ${String(id)}`);
    return s;
  }

  private view(s: Record_): Session {
    const { sdk: _sdk, messages: _m, pending: _p, subagents: _a, result: _r, sub: _s, rotation: _h, ...session } = s;
    return { ...session, context: session.context ?? null, handoff: session.handoff ?? null, questions: session.questions ?? null, tokens: { ...s.tokens } };
  }

  async health(): Promise<HarnessHealth> {
    const problems: string[] = [];
    if (this.o.policy() === null) problems.push("the managed policy cannot be read, so no turn runs. Run sudo abox doctor");
    return { status: problems.length === 0 ? "ok" : "degraded", harness: "claude-code", version: this.o.version, instance: this.instance,
      // a steer on a busy session waits for its turn's end (prompt's queue); the handoff reminder comes after a tool call
      ready: problems.length === 0, problems, steer: "turn", reminder: "tool" } as HarnessHealth;
  }

  async catalog(query?: CatalogRequest): Promise<Catalog> {
    return catalog(query ?? {});
  }

  /** On a sign-in (no API key) no run is billed by its estimate: every reference asked is unpriced. */
  async models(body: { roles: Record<string, string> }): Promise<{ problems: ReturnType<typeof check>; unpriced?: string[] }> {
    const roles = body?.roles ?? {};
    const refs = [...new Set(Object.values(roles).filter((r) => typeof r === "string" && r !== ""))];
    return { problems: check(roles), ...(this.o.env.ANTHROPIC_API_KEY ? {} : { unpriced: refs }) };
  }

  private newSession(fields: { role: Role; directory: string; title: string | null; parent: string | null; model: string | null }): Record_ {
    const at = this.now();
    const ref = fields.model === null ? null : modelOf(fields.model);
    const s: Record_ = {
      id: randomUUID(), parent: fields.parent, role: fields.role, directory: fields.directory, title: fields.title, state: "idle",
      turns: 0, error: null, agent: fields.role, model: ref !== null && "model" in ref ? fields.model : null, variant: null, cost: 0,
      tokens: zeroTokens(), outcome: null, created: at, updated: at, busy: null, idle: null, context: null, handoff: null, questions: null, sdk: null, messages: [], pending: [],
      subagents: {}, result: null, rotation: {},
    };
    this.sessions.set(s.id, s);
    this.save(s);
    return s;
  }

  async create(body: { role: Role; directory: string; title: string; parent?: string; model: string; subagents?: string; handoff?: { point: number; rounds?: number } }): Promise<Session> {
    if (!(ROLES as readonly string[]).includes(body?.role)) throw new HarnessError("rejected", `role must be one of ${ROLES.join(", ")}`);
    const point = body.handoff?.point;
    if (body.handoff !== undefined && !(typeof point === "number" && Number.isFinite(point) && point > 0)) {
      throw new HarnessError("rejected", `handoff.point is ${JSON.stringify(point)}, want a number of tokens above 0`);
    }
    const rounds = body.handoff?.rounds;
    if (rounds !== undefined && !(Number.isSafeInteger(rounds) && rounds >= 0)) {
      throw new HarnessError("rejected", `handoff.rounds is ${JSON.stringify(rounds)}, want a whole number, 0 or more`);
    }
    if (typeof body.directory !== "string" || body.directory === "") throw new HarnessError("rejected", "a session needs its directory");
    const got = modelOf(body.model);
    if ("detail" in got) throw new HarnessError("model_unusable", `model ${body.model}: ${got.detail}`);
    if (body.parent !== undefined && body.parent !== null) this.get(body.parent);
    const sub = typeof body.subagents === "string" && body.subagents !== "" ? modelOf(body.subagents) : null;
    if (sub !== null && "detail" in sub) throw new HarnessError("model_unusable", `model ${body.subagents}: ${sub.detail}`);
    const s = this.newSession({ role: body.role, directory: body.directory, title: body.title ?? null, parent: body.parent ?? null, model: body.model });
    if (sub !== null) s.sub = body.subagents;
    if (point !== undefined) s.rotation.point = point;
    if (rounds !== undefined) s.rotation.rounds = rounds;
    if (sub !== null || point !== undefined) this.save(s);
    return this.view(s);
  }

  async session(query: { id: string }): Promise<Session> {
    return this.view(this.get(query?.id));
  }

  async tree(query: { id: string }): Promise<{ sessions: Session[] }> {
    const root = this.get(query?.id);
    return { sessions: this.descendants(root).map((s) => this.view(s)) };
  }

  private descendants(root: Record_): Record_[] {
    const out = [root];
    for (let i = 0; i < out.length; i++) {
      for (const s of this.sessions.values()) if (s.parent === out[i]!.id && !out.includes(s)) out.push(s);
    }
    return out;
  }

  async prompt(body: { id: string; text: string; first: boolean; wake?: boolean }): Promise<Record<string, never>> {
    const s = this.get(body?.id);
    const said = typeof body.text === "string" && body.text !== "" ? body.text : body.wake ? WAKE_TEXT : "";
    if (said === "") throw new HarnessError("rejected", "a prompt needs its text");
    if (s.model === null) throw new HarnessError("model_unusable", `session ${s.id} has no model Claude can run`);
    if (s.state === "busy") {
      s.pending.push(said);
      this.save(s);
      return {};
    }
    if (this.o.policy() === null) throw new HarnessError("unavailable", "the managed policy cannot be read, so no turn runs. Run sudo abox doctor");
    this.start(s, said);
    return {};
  }

  private addMessage(s: Record_, m: Omit<Message, "session">): Message {
    const message = { ...m, session: s.id } as Message;
    s.messages.push(message);
    s.updated = this.now();
    return message;
  }

  private start(s: Record_, said: string): void {
    const at = this.now();
    s.state = "busy";
    s.busy = at;
    s.error = null;
    this.addMessage(s, { id: randomUUID(), kind: "user", role: "user", text: said, tools: [], time: { created: at, completed: at }, model: null,
      agent: s.agent, finish: null, tokens: null, cost: null, error: null });
    this.save(s);
    const abort = new AbortController();
    const run = { abort, q: null as Query | null, interrupted: false };
    this.running.set(s.id, run);
    void this.turn(s, said, run).finally(() => {
      this.running.delete(s.id);
      if (s.pending.length > 0 && !run.interrupted) {
        const next = s.pending.splice(0).join("\n\n");
        this.start(s, next);
      }
    });
  }

  private async turn(s: Record_, said: string, run: { abort: AbortController; q: Query | null; interrupted: boolean }): Promise<void> {
    let outcome = "succeeded";
    let error: string | null = null;
    try {
      const q = this.o.query({ prompt: said, options: turnOptions(this.o, s, run.abort, handoffHooks(s, () => this.save(s))) });
      run.q = q;
      for await (const message of q) this.take(s, message);
    } catch (e) {
      if (run.interrupted) {
        outcome = "interrupted";
      } else {
        outcome = "failed";
        error = e instanceof Error ? e.message : String(e);
      }
    }
    if (run.interrupted) outcome = "interrupted";
    if (error === null && s.result === "failed") outcome = "failed";
    const at = this.now();
    s.state = "idle";
    s.idle = at;
    s.turns += 1;
    s.outcome = outcome;
    s.error = error ?? (outcome === "failed" ? s.error : null);
    s.result = null;
    for (const id of Object.values(s.subagents)) {
      const child = this.sessions.get(id);
      if (child !== undefined && child.state === "busy") this.endChild(child, outcome === "succeeded" ? "succeeded" : outcome);
    }
    this.addMessage(s, { id: randomUUID(), kind: "idle", role: "assistant", text: "", tools: [], time: { created: at, completed: at }, model: null,
      agent: s.agent, finish: null, tokens: null, cost: s.cost,
      error: s.error === null ? null : { type: outcome === "interrupted" ? "interrupted" : "error", message: s.error, status: null }, outcome });
    this.save(s);
  }

  private endChild(child: Record_, outcome: string): void {
    const at = this.now();
    child.state = "idle";
    child.idle = at;
    child.turns += 1;
    child.outcome = outcome;
    child.updated = at;
    this.save(child);
  }

  /** The session a message belongs to: the root's own, or the subagent's its Task call started. */
  private owner(s: Record_, parentToolUse: string | null): Record_ {
    if (parentToolUse === null) return s;
    const known = s.subagents[parentToolUse];
    if (known !== undefined) return this.sessions.get(known)!;
    const call = s.messages.flatMap((m) => m.tools).find((t) => t.id === parentToolUse);
    const kind = String((call?.input as { subagent_type?: unknown } | undefined)?.subagent_type ?? "builder");
    const role: Role = kind === "reviewer" ? "reviewer" : "builder";
    const child = this.newSession({ role, directory: s.directory, title: call?.title ?? null, parent: s.id, model: subRef(this.o, s, role) });
    child.state = "busy";
    child.busy = this.now();
    s.subagents[parentToolUse] = child.id;
    if (call !== undefined) call.child = child.id;
    return child;
  }

  private take(s: Record_, m: SDKMessage): void {
    if (m.type === "system" && "subtype" in m && m.subtype === "init" && typeof m.session_id === "string") {
      s.sdk = m.session_id;
      this.save(s);
      return;
    }
    if (m.type === "assistant" && "message" in m) {
      const owner = this.owner(s, m.parent_tool_use_id);
      const content = Array.isArray(m.message.content) ? m.message.content : [];
      const tools: ToolCall[] = content.filter((b) => b.type === "tool_use").map((b) => ({
        id: b.id ?? null, ...contractCall(String(b.name ?? ""), b.input ?? null), status: "running",
        title: String((b.input as { description?: unknown } | undefined)?.description ?? b.name ?? ""), output: [],
        error: null, child: null, time: { created: this.now(), ran: this.now(), completed: null },
      }));
      const u = m.message.usage ?? {};
      const at = this.now();
      // the lead's context: its own (main-thread) message's, never a subagent's
      if (m.parent_tool_use_id === null && m.message.usage !== undefined) {
        s.context = { tokens: contextTokens(u), window: s.context?.window ?? windowOf(s.model) };
        // the session's base: its first read's context
        s.rotation.base ??= s.context.tokens;
      }
      this.addMessage(owner, { id: m.message.id ?? m.uuid ?? randomUUID(), kind: "assistant", role: "assistant", text: text(content), tools,
        time: { created: at, completed: at }, model: m.message.model ? `anthropic/${m.message.model}` : null, agent: owner.agent,
        finish: m.message.stop_reason ?? null,
        tokens: { input: u.input_tokens ?? 0, output: u.output_tokens ?? 0, reasoning: 0, cache_read: u.cache_read_input_tokens ?? 0,
          cache_write: u.cache_creation_input_tokens ?? 0 },
        cost: null, error: m.error ? { type: m.error, message: m.error, status: null } : null });
      this.save(owner);
      return;
    }
    if (m.type === "user" && "message" in m && Array.isArray(m.message.content)) {
      const owner = this.owner(s, m.parent_tool_use_id);
      for (const block of m.message.content) {
        if (block.type !== "tool_result" || typeof block.tool_use_id !== "string") continue;
        for (const holder of [owner, s]) {
          const call = holder.messages.flatMap((x) => x.tools).find((t) => t.id === block.tool_use_id);
          if (call === undefined) continue;
          call.status = block.is_error ? "error" : "completed";
          call.time.completed = this.now();
          holder.updated = call.time.completed;
          const out = outputText(block.content);
          call.output = [{ type: "text", text: out, name: null, uri: null, mime: null }];
          if (block.is_error) call.error = { type: "tool", message: out, status: null };
        }
        const childID = s.subagents[block.tool_use_id];
        const child = childID === undefined ? undefined : this.sessions.get(childID);
        if (child !== undefined && child.state === "busy") this.endChild(child, block.is_error ? "failed" : "succeeded");
      }
      this.save(owner);
      return;
    }
    if (m.type === "result" && "total_cost_usd" in m) {
      if (typeof m.session_id === "string") s.sdk = m.session_id;
      s.cost = Number(m.total_cost_usd) || 0;
      s.tokens = usageTokens(m.modelUsage);
      if (s.context !== null) s.context = { tokens: s.context.tokens, window: windowOf(s.model, m.modelUsage) ?? s.context.window };
      const failed = m.is_error || m.subtype !== "success";
      s.error = failed ? (m.errors ?? []).join("; ") || m.subtype : null;
      s.result = failed ? "failed" : "succeeded";
      this.save(s);
    }
  }

  async messages(query: { id: string; from?: string; context?: boolean }): Promise<MessagePage> {
    const s = this.get(query?.id);
    const all = s.messages;
    if (query.context) return { messages: all, next: null };
    const from = Number(query.from ?? "0");
    const start = Number.isSafeInteger(from) && from >= 0 ? from : 0;
    const page = all.slice(start, start + PAGE);
    return { messages: page, next: start + PAGE < all.length ? String(start + PAGE) : null };
  }

  /** The core's ask (the reminder comes after the lead's next tool call, below the point too) and `last`. */
  async handoff(body: { id: string; ask?: HandoffAsk; last?: boolean }): Promise<Record<string, never>> {
    const s = this.get(body?.id);
    if (body.ask !== undefined && !ASKS.includes(body.ask)) throw new HarnessError("rejected", `ask is ${JSON.stringify(body.ask)}, want one of ${ASKS.join(", ")}`);
    setAsk(s.rotation, body.ask, body.last === true);
    this.save(s);
    return {};
  }

  async interrupt(body: { id: string }): Promise<{ interrupted: boolean }> {
    const s = this.get(body?.id);
    const run = this.running.get(s.id);
    if (run === undefined) return { interrupted: false };
    run.interrupted = true;
    s.pending = [];
    try {
      await run.q?.interrupt?.();
    } catch {
    }
    run.abort.abort();
    return { interrupted: true };
  }

  async permissions(body: { id: string; reject?: string }): Promise<{ permissions: never[] }> {
    this.get(body?.id);
    return { permissions: [] };
  }

  /** On an API key the result's estimate is the cost; on a sign-in the sessions are unpriced at $0 (the caps skip them). */
  async cost(query: { root: string }): Promise<RunCost> {
    const root = this.get(query?.root);
    const unpriced = !this.o.env.ANTHROPIC_API_KEY;
    const sessions: SessionCost[] = this.descendants(root).map((s) => ({
      id: s.id, agent: s.agent, parent: s.parent, model: s.model, costUSD: unpriced ? 0 : s.cost,
      tokens: { input: s.tokens.input, output: s.tokens.output, reasoning: s.tokens.reasoning, cacheRead: s.tokens.cache_read, cacheWrite: s.tokens.cache_write },
      unpriced, state: s.state === "busy" ? "active" : "idle",
      ...(s.busy !== null ? { startedAt: new Date(s.created).toISOString() } : {}),
    }));
    // each session's last message or tool result, a call still running counting up to the bound
    const now = this.now();
    const activity = Object.fromEntries(this.descendants(root).map((s) => [s.id, activityOf(s.updated,
      s.messages.flatMap((m) => m.tools).filter((t) => t.status === "running").map((t) => t.time.ran ?? t.time.created), now)]));
    return { totalUSD: sessions.reduce((sum, s) => sum + s.costUSD, 0), sessions, unpriced, activity };
  }
}
