/**
 * agent-harness@1 over OpenCode: opencode.ts' calls mapped onto the contract's neutral types, one method per operation;
 * agentd never sees the client. A session's `turns` is its last idle time (the completion check's baseline),
 * `instance` the server's PID. `ask` is ask.ts'.
 */
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { ModelInfo, SessionInfo, SessionMessageInfo } from "./client.ts";

import type {
  AgentHarness,
  Catalog,
  ContentPart,
  ErrorInfo,
  HarnessHealth,
  Message,
  MessageKind,
  ModelProblem,
  Permission,
  Session,
  Tokens,
  ToolCall,
} from "../contracts/agent-harness@1/types.ts";
import type { CatalogRequest } from "../contracts/agent-harness@1/types.ts";
import { HarnessError } from "../contracts/agent-harness@1/types.ts";
import { answerCatalog } from "../contracts/agent-harness@1/catalog.ts";
import { askWith } from "./ask.ts";
import type { AskServer } from "./askserver.ts";
import { condense } from "./catalog.ts";
import { recordRunModel, unpricedRefs } from "./runmodels.ts";
import { ASKS, askedEntry, markAsked, readSession, setHandoff } from "./handoff.ts";
import type { EventSource } from "./events.ts";
import * as oc from "./opencode.ts";
import type { OpenCodeClient } from "./opencode.ts";
import { HEADLESS_REJECTION, ROLES as ROLE_LIST, parseModelRef, type ModelRef, type RoleModels } from "./refs.ts";

type Obj = Record<string, unknown>;

const obj = (value: unknown): Obj => (value && typeof value === "object" && !Array.isArray(value) ? (value as Obj) : {});
const arr = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const str = (value: unknown): string | null => (typeof value === "string" ? value : null);
const num = (value: unknown): number | null => (typeof value === "number" && Number.isFinite(value) ? value : null);

/** The description OpenCode's Hindsight plugin gives its memory block. */
const MEMORY_DESCRIPTION = "Hindsight memory";
/** The newest messages a `session` answer reads for the context and the handoff (the handoff call is a turn's last). */
const SESSION_READ = 20;
const ROLES: ReadonlySet<string> = new Set(ROLE_LIST);

/** `time.busy` stays set after a session goes idle: it is busy only while `busy` is newer than `idle`. */
const isBusy = (info: SessionInfo): boolean => oc.isBusy(info);

function sessionOf(info: SessionInfo): Session {
  const raw = info as unknown as Obj;
  const tokens = obj(raw.tokens);
  const cache = obj(tokens.cache);
  const model = info.model;
  const raw0 = (value: unknown): number => (typeof value === "number" ? value : 0);
  return {
    id: info.id,
    parent: info.parentID ?? null,
    role: (ROLES.has(String(info.agent)) ? info.agent : "lead") as Session["role"],
    directory: str(obj(raw.location).directory) ?? str(raw.directory) ?? "",
    title: info.title ?? null,
    state: isBusy(info) ? "busy" : "idle",
    turns: info.time?.idle ?? 0,
    error: null,
    agent: info.agent ?? null,
    model: model ? `${model.providerID}/${model.id}` : null,
    variant: model?.variant ?? null,
    cost: raw0(raw.cost),
    tokens: {
      input: raw0(tokens.input),
      output: raw0(tokens.output),
      reasoning: raw0(tokens.reasoning),
      cache_read: raw0(cache.read),
      cache_write: raw0(cache.write),
    },
    outcome: info.outcome ?? null,
    created: info.time?.created ?? 0,
    updated: info.time?.updated ?? 0,
    busy: info.time?.busy ?? null,
    idle: info.time?.idle ?? null,
    context: null,
    handoff: null,
    questions: null,
  };
}

function errorOf(value: unknown): ErrorInfo | null {
  if (value === undefined || value === null || typeof value !== "object" || Array.isArray(value)) return null;
  const error = value as Obj;
  return { type: str(error.type), message: str(error.message), status: num(error.status) };
}

function partOf(value: unknown): ContentPart {
  const part = obj(value);
  return { type: str(part.type), text: str(part.text), name: str(part.name), uri: str(part.uri), mime: str(part.mime) };
}

function toolOf(part: Obj): ToolCall {
  const state = obj(part.state);
  const time = obj(part.time);
  return {
    id: str(part.id),
    name: str(part.name) ?? "unknown",
    status: str(state.status) ?? "unknown",
    title: str(state.title) ?? "",
    input: state.input,
    output: arr(state.content).map(partOf),
    error: state.status === "error" ? errorOf(state.error) : null,
    child: str(obj(state.metadata).sessionID),
    time: { created: num(time.created), ran: num(time.ran), completed: num(time.completed) },
  };
}

const KINDS: Record<string, MessageKind> = { user: "user", assistant: "assistant", synthetic: "synthetic", system: "synthetic", idle: "idle", shell: "shell" };

export function messageOf(value: SessionMessageInfo, session: string): Message {
  const message = value as unknown as Obj;
  const type = str(message.type) ?? "";
  const kind = KINDS[type] ?? "other";
  const time = obj(message.time);
  const base: Message = {
    id: str(message.id) ?? "",
    session,
    kind,
    role: kind === "assistant" ? "assistant" : "user",
    text: "",
    tools: [],
    time: { created: num(time.created), completed: num(time.completed) },
    model: null,
    agent: str(message.agent),
    finish: null,
    tokens: null,
    cost: null,
    error: null,
  };
  if (kind === "user") return { ...base, text: str(message.text) ?? "" };
  if (kind === "synthetic") {
    return { ...base, text: str(message.text) ?? "", source: type === "synthetic" && message.description === MEMORY_DESCRIPTION ? "memory" : "other" };
  }
  if (kind === "idle") return { ...base, outcome: str(message.outcome), error: errorOf(message.error) };
  if (kind === "shell") {
    return { ...base, status: str(message.status), command: str(message.command) ?? "", output: str(obj(message.output).output) ?? "" };
  }
  if (kind !== "assistant") return base;
  const content = arr(message.content).map(obj);
  const model = obj(message.model);
  const usage = message.tokens === undefined ? null : obj(message.tokens);
  const cache = obj(usage?.cache);
  const tokens: Tokens | null =
    usage === null
      ? null
      : {
          input: num(usage.input) ?? 0,
          output: num(usage.output) ?? 0,
          reasoning: num(usage.reasoning) ?? 0,
          cache_read: num(cache.read) ?? 0,
          cache_write: num(cache.write) ?? 0,
        };
  return {
    ...base,
    text: content.filter((part) => part.type === "text").map((part) => str(part.text) ?? "").join("\n"),
    tools: content.filter((part) => part.type === "tool").map(toolOf),
    model: str(model.id) === null ? null : `${str(model.providerID) ?? "unknown"}/${str(model.id)}`,
    finish: str(message.finish),
    tokens,
    cost: num(message.cost),
    error: errorOf(message.error),
  };
}

/** Each `{role: ref}` the server's model list cannot run, as the contract's problems. */
function listedProblems(listed: { data: ModelInfo[] }, roles: Record<string, string>): ModelProblem[] {
  const problems: ModelProblem[] = [];
  for (const [role, ref] of Object.entries(roles)) {
    let wanted;
    try {
      wanted = parseModelRef(ref);
    } catch (error) {
      problems.push({ role, ref, detail: error instanceof Error ? error.message : String(error) });
      continue;
    }
    const problem = oc.listedProblem(listed, wanted);
    if (problem) problems.push({ role, ref, ...problem });
  }
  return problems;
}

/** A failed OpenCode call, as the contract's error: a model OpenCode cannot use is `model_unusable`. */
function harnessError(error: unknown): unknown {
  if (error instanceof oc.ModelUnusableError) return new HarnessError("model_unusable", error.message, { cause: error });
  return error;
}

interface InprocOptions {
  log: (event: Record<string, unknown>) => void;
  pluginWaitMs?: number;
  /** Where a run's override for its lead's subagents is recorded (runmodels.ts); none: `subagents` is refused. */
  runModels?: string | null;
  /** Where the lead sessions' handoff settings are kept for abox's plugin (handoff.ts); none: `create`'s handoff is refused. */
  handoffs?: string | null;
  /** Where the ask's private folder is (server.ts askRoot; none: the system's temporary folder). */
  askDir?: string;
  /** An ask's bound (default 120 s) and how often it reads its session (default 500 ms): ask.ts. */
  askTimeoutMs?: number;
  askPollMs?: number;
  /** The ask's own server (askserver.ts): each ask goes to it, never to `client`'s. None: `client` answers (tests). */
  askServer?: AskServer;
  /** The ask server's events (events.ts `eventFeed`): askStream sends its text as they come. */
  askEvents?: EventSource;
}

/** The harness, and whether a session it prompted is at work (the idle exit's `busy`: contracts' idle.ts). */
type OpenCodeHarness = AgentHarness & { busy(): Promise<boolean> };

/** The prompted sessions the idle check reads at most: the oldest go first (agentd polls a run at work anyway). */
const PROMPTED_MAX = 256;

export function inprocOpenCode(client: OpenCodeClient, options: InprocOptions): OpenCodeHarness {
  const pluginWaitMs = options.pluginWaitMs ?? oc.PLUGIN_WAIT_MS;
  // The sessions prompted since the service started: one at work, or one under it (a builder, a reviewer), keeps the
  // service up; one found idle (or gone) is dropped at the check.
  const prompted = new Set<string>();
  const markPrompted = (id: string): void => {
    prompted.delete(id);
    prompted.add(id);
    while (prompted.size > PROMPTED_MAX) prompted.delete(prompted.values().next().value as string);
  };
  /** A session and the sessions under it, to the tree's depth. */
  const sessionsUnder = async (root: SessionInfo): Promise<SessionInfo[]> => {
    const sessions = [root];
    const walk = async (parentID: string, depth: number): Promise<void> => {
      if (depth >= 8) return;
      const listed = await client.session.list({ parentID, order: "asc" });
      for (const child of listed.data) {
        sessions.push(child);
        await walk(child.id, depth + 1);
      }
    };
    await walk(root.id, 0);
    return sessions;
  };
  // The last read of each session: a run's cost answers its root's row from it, as agentd measured the session it had
  // just read (no read of its own: a read is the turn's poll). Bounded: the oldest go first.
  const lastRead = new Map<string, SessionInfo>();
  const remember = (info: SessionInfo): SessionInfo => {
    lastRead.delete(info.id);
    lastRead.set(info.id, info);
    while (lastRead.size > 256) lastRead.delete(lastRead.keys().next().value as string);
    return info;
  };

  const configured = async (roles: Record<string, string>): Promise<ModelProblem[]> => {
    const ref = roles.default as string;
    let expected: ModelRef;
    const models = {} as RoleModels;
    let small: ModelRef | null;
    try {
      expected = parseModelRef(ref);
      for (const role of ROLE_LIST) models[role] = roles[role] === undefined ? expected : parseModelRef(roles[role]);
      small = roles.small ? parseModelRef(roles.small) : null;
    } catch (error) {
      return [{ role: "default", ref, detail: error instanceof Error ? error.message : String(error) }];
    }
    try {
      await oc.checkServer(client, expected, models, small);
      return [];
    } catch (error) {
      if (!(error instanceof oc.ModelUnusableError)) throw error;
      return [{ role: "default", ref, detail: error.message, ...(error.reason ? { cause: error.reason } : {}) }];
    }
  };

  const { ask, askStream } = askWith(client, { dir: options.askDir ?? join(tmpdir(), "abox-opencode-ask"), pluginWaitMs, log: options.log,
    ...(options.askTimeoutMs === undefined ? {} : { timeoutMs: options.askTimeoutMs }),
    ...(options.askPollMs === undefined ? {} : { pollMs: options.askPollMs }),
    ...(options.askServer === undefined ? {} : { server: options.askServer }),
    ...(options.askEvents === undefined ? {} : { events: options.askEvents }) });

  // the model's window: the catalog's `context` for the session's model, else null
  const windows = new Map<string, number | null>();
  const windowOf = async (model: string | null): Promise<number | null> => {
    if (model === null) return null;
    if (windows.has(model)) return windows.get(model)!;
    try {
      const listed = await client.model.list({});
      const window = condense(null, null, listed).models.find((m) => `${m.provider}/${m.id}` === model)?.context ?? null;
      windows.set(model, window);
      return window;
    } catch {
      return null;
    }
  };

  return {
    ask,
    askStream,
    async health(): Promise<HarnessHealth> {
      const info = await client.server.info();
      // a server of another version answers, not ready: agentd stops on it as it did on the version check
      const ready = oc.isCompatibleVersion(info.version);
      // a steer is delivered as `steer` (opencode.ts' prompt): the model reads it at its next step
      return { status: "ok", harness: "opencode", version: info.version, instance: String(info.pid), ready,
        problems: ready ? [] : [`OpenCode server ${info.version} is not compatible; abox requires 2.4.0 or a compatible 2.4.x`], steer: "now",
        // abox's handoff reminder: abox's plugin adds it to the lead's tool result (handoff.ts)
        reminder: "tool" };
    },
    // The running server's lists, condensed (catalog.ts) and paged (the contract's answerCatalog).
    async catalog(query?: CatalogRequest): Promise<Catalog> {
      const [integrations, providers, listed] = await Promise.all([
        client.integration.list({}).catch(() => null), client.provider.list({}).catch(() => null), client.model.list({})]);
      const enabled = { data: arr(obj(listed).data).filter((m) => obj(m).enabled !== false) };
      const lists = condense(integrations, providers, enabled);
      return answerCatalog(lists.providers, lists.models, query ?? {});
    },
    // `default` among the roles: the whole configuration checked (default model configured, each role's and the small
    // model enabled with their variants), the first failure the one problem, and the abox slot's own (role `abox`);
    // else each role's model alone.
    async models(body) {
      const roles = body.roles ?? {};
      const refs = Object.values(roles).filter((r) => typeof r === "string" && r !== "");
      const priced = (unpriced: string[]) => (unpriced.length > 0 ? { unpriced } : {});
      if (roles.default !== undefined) {
        const problems = await configured(roles);
        // the server's default model answers for itself; the model list only when another model is asked
        const def = (await client.model.default({})).data;
        const own = def ? `${def.providerID}/${def.id}` : "";
        const lists = refs.every((r) => r.split("#")[0] === own) ? { data: def ? [def] : [] } : await client.model.list({});
        if (typeof roles.abox === "string" && roles.abox !== "") problems.push(...listedProblems(lists, { abox: roles.abox }));
        return { problems, ...priced(unpricedRefs(lists, refs)) };
      }
      const listed = await client.model.list({});
      return { problems: listedProblems(listed, roles), ...priced(unpricedRefs(listed, refs)) };
    },
    // A session is ready for its first prompt once its location's plugins settled (each run's worktree is a location of
    // its own); past the bound the run goes on, said once.
    async create(body) {
      if (!ROLES.has(String(body.role))) throw new HarnessError("rejected", `role must be one of ${ROLE_LIST.join(", ")}`);
      let model;
      try {
        model = parseModelRef(body.model);
        if (body.subagents !== undefined) parseModelRef(body.subagents);
      } catch (error) {
        throw new HarnessError("model_unusable", error instanceof Error ? error.message : String(error));
      }
      if (body.subagents !== undefined && !options.runModels) throw new HarnessError("rejected", "this server has no place for a run's subagent model");
      const point = body.handoff?.point;
      if (body.handoff !== undefined && !(Number.isSafeInteger(point) && (point as number) > 0)) throw new HarnessError("rejected", "handoff.point must be a positive whole number of tokens");
      const rounds = body.handoff?.rounds;
      if (rounds !== undefined && !(Number.isSafeInteger(rounds) && rounds >= 0)) throw new HarnessError("rejected", "handoff.rounds must be a whole number, 0 or more");
      if (body.handoff !== undefined && !options.handoffs) throw new HarnessError("rejected", "this server has no place for a session's handoff point");
      let info: SessionInfo;
      try {
        info = await oc.createSession(client, { agent: body.role, directory: body.directory, title: body.title, model,
          ...(body.parent === undefined ? {} : { parentID: body.parent }) });
      } catch (error) {
        throw harnessError(error);
      }
      if (!(await oc.awaitPlugins(client, body.directory, pluginWaitMs))) {
        options.log({ level: "warn", msg: `no plugin settled at the session's location within ${pluginWaitMs / 1000} s: its first prompt goes on`,
          session_id: info.id, directory: body.directory });
      }
      if (body.subagents !== undefined && options.runModels) recordRunModel(options.runModels, info.id, body.subagents);
      if (point !== undefined && options.handoffs) setHandoff(options.handoffs, info.id, () => ({ point, ...(rounds !== undefined ? { rounds } : {}) }));
      return sessionOf(remember(info));
    },
    // the session with its context (the newest assistant message's input and cache tokens; the window: the catalog's)
    // and the handoff and the questions its lead's calls left (handoff.ts)
    async session(query) {
      const session = sessionOf(remember(await oc.getSession(client, query.id)));
      let newest;
      try {
        newest = await client.message.list({ sessionID: query.id, order: "desc", limit: SESSION_READ });
      } catch {
        // a failed read of the messages leaves the session as it is (no context, no handoff), as the activity's does:
        // the next read tries again
        return session;
      }
      const read = readSession(newest.data);
      if (read.tokens !== null) session.context = { tokens: read.tokens, window: await windowOf(session.model) };
      session.handoff = read.handoff;
      session.questions = read.questions;
      if (read.questions !== null && options.handoffs) markAsked(options.handoffs, query.id);
      return session;
    },
    async tree(query) {
      return { sessions: (await sessionsUnder(remember(await oc.getSession(client, query.id)))).map(sessionOf) };
    },
    // Each prompted session, read with those under it; no read is remembered (a run's cost answers agentd's own read).
    async busy() {
      for (const id of [...prompted]) {
        let sessions: SessionInfo[];
        try {
          sessions = await sessionsUnder(await oc.getSession(client, id));
        } catch {
          // the server answers, so the session is gone; else this throws, and the check takes the harness as busy
          await client.server.info();
          prompted.delete(id);
          if (options.handoffs) setHandoff(options.handoffs, id, () => null);
          continue;
        }
        if (sessions.some(isBusy)) return true;
        prompted.delete(id);
      }
      return false;
    },
    // First prompts and steers both go as `steer` (opencode.ts says why); a wake is OpenCode's synthetic resume.
    async prompt(body) {
      markPrompted(body.id);
      if (body.wake === true) await oc.wakeSession(client, body.id, body.text);
      else if (body.first) await oc.firstPrompt(client, body.id, body.text);
      else await oc.steer(client, body.id, body.text);
      return {};
    },
    async messages(query) {
      if (query.context === true) {
        return { messages: (await oc.context(client, query.id)).map((m) => messageOf(m, query.id)), next: null };
      }
      const listed = await oc.messagePage(client, query.id, query.from);
      return { messages: listed.messages.map((m) => messageOf(m, query.id)), next: listed.next };
    },
    // the core's ask and last, kept for abox's plugin: a new ask reminds at once
    async handoff(body) {
      if (body.ask !== undefined && !ASKS.includes(body.ask)) throw new HarnessError("rejected", `ask must be one of ${ASKS.join(", ")}`);
      await oc.getSession(client, body.id);
      if (options.handoffs) setHandoff(options.handoffs, body.id, (entry) => askedEntry(entry, body.ask, body.last === true));
      return {};
    },
    async interrupt(body) {
      return { interrupted: await oc.interrupt(client, body.id) };
    },
    async permissions(body): Promise<{ permissions: Permission[] }> {
      const asList = (requests: Awaited<ReturnType<typeof oc.pendingPermissions>>): Permission[] =>
        requests.map((request) => ({ id: request.id, session: request.sessionID, action: request.action, resource: request.resources.join(",") }));
      if (body.reject === undefined) return { permissions: asList(await oc.pendingPermissions(client, body.id)) };
      await oc.rejectPendingPermissions(client, body.id, body.reject || HEADLESS_REJECTION);
      return { permissions: [] };
    },
    async cost(query) {
      const root = lastRead.get(query.root) ?? remember(await oc.getSession(client, query.root));
      return oc.runCost(client, root);
    },
  };
}
