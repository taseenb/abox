// A fake OpenCode server on this machine: sessions, messages, permissions, the cost. The extension's tests read the
// OpenCode API from it, and the core's e2e rig (runner/test/e2e-harness.ts) runs agentd on it.
import { mkdirSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

export const PASSWORD = "test-server-password";

export const VERDICT = JSON.stringify({
  actionable: true,
  confidence: 0.9,
  summary: "Create feature.txt",
  reason: "",
  questions: [],
  plan: ["Create feature.txt with the requested content"],
  risk: "low",
});

export const NEEDS_INFO = JSON.stringify({
  actionable: false,
  confidence: 0.95,
  summary: "This needs more detail",
  reason: "There are no acceptance criteria",
  questions: [{ topic: "Content", question: "What should the new file contain?", recommended: "The word implemented" }],
  plan: [],
  risk: "low",
});

/** The explorer's answer when a test gives none. */
export const EXPLORE_ANSWER = "feature.txt holds the word implemented; nothing needs to change.";

export interface FakeLeadTurn {
  file?: string | null;
  content?: string;
  /** More files the turn writes (path: content), after `file`. */
  files?: Record<string, string>;
  finalText?: string;
  polls?: number;
  /** Busy until interrupted, and nothing moves: no message, no `time.updated` (a stalled turn). */
  silent?: boolean;
}

/** A session's `cost` is its own: child sessions are separate rows. */
export interface FakeCost {
  base?: number;
  perPoll?: Record<string, number>;
  children?: Array<{ agent: string; base?: number; perPoll?: number }>;
  unpriced?: boolean;
  tokensPerPoll?: Record<string, number>;
}

export interface FakeServer {
  url: string;
  close: () => Promise<void>;
  sessions: Map<string, Record<string, any>>;
  prompts: Array<Record<string, any>>;
  steerAttempts: Array<Record<string, any>>;
  permissionReplies: Array<Record<string, any>>;
  synthetics: Array<Record<string, any>>;
  model: { providerID: string; id: string };
  permissionsServed: number;
  failNextCreate: boolean;
}

/** `steer` items reach the model together in the next step; each `queue` item waits for the step before it. */
export function inboxSteps(items: Array<{ type: string; delivery: "steer" | "queue" }>): string[][] {
  const together = items.filter((item) => item.delivery === "steer").map((item) => item.type);
  const later = items.filter((item) => item.delivery === "queue").map((item) => [item.type]);
  return [...(together.length > 0 ? [together] : []), ...later];
}

export async function startFakeServer(
  model: { providerID: string; id: string },
  options: {
    permission?: boolean;
    verdict?: string;
    verdicts?: string[];
    verdictFor?: (title: string) => string | undefined;
    leadFile?: string | null;
    leadContent?: string;
    pid?: number;
    sessions?: Map<string, Record<string, any>>;
    leadPolls?: number;
    failSteers?: number;
    leadTurns?: FakeLeadTurn[];
    extraModels?: Array<{ providerID: string; id: string }>;
    variants?: string[];
    requested?: string[];
    cost?: FakeCost;
    reviews?: string[];
    reviewsAfterSteer?: string[];
    reviewLagReads?: number;
    reviewsShrinkAfter?: number;
    reviewsByLead?: string[][];
    interruptKeepsIdle?: boolean;
    /** The turn a synthetic (wake) block starts is silent too (`FakeLeadTurn.silent`). */
    silentWake?: boolean;
    /** Every lead opens this many builder sessions at once, as OpenCode runs one message's `subagent` calls. */
    team?: number;
    fail?: { type: string; message: string; status?: number; agent?: "triage" | "lead"; fromLead?: number };
    messageFailure?: boolean;
    /** The explorer's answers, one a session in order (the last repeats), and the polls its turn takes. */
    explore?: string[];
    explorePolls?: number;
    /** Awaited before a session is made: a test holds agentd inside a tick (the claim's) until it says go. */
    beforeCreate?: () => Promise<void>;
    /** The loopback port it listens on (0: any free one). */
    port?: number;
    /**
     * `/api/event`: `server.connected`, then on each turn's start a `session.text.delta` of its final text's first words
     * (OpenCode keeps a text part only at its end: the messages hold it whole once the session is idle).
     */
    events?: boolean;
  } = {},
): Promise<FakeServer> {
  const sessions = options.sessions ?? new Map<string, Record<string, any>>();
  let leadSessions = 0;
  let exploreSessions = 0;
  const exploreText = (): string => {
    const answers = options.explore ?? [EXPLORE_ANSWER];
    return answers[Math.min(exploreSessions++, answers.length - 1)] as string;
  };
  const prompts: Array<Record<string, any>> = [];
  const steerAttempts: Array<Record<string, any>> = [];
  const permissionReplies: Array<Record<string, any>> = [];
  const synthetics: Array<Record<string, any>> = [];
  let pendingPermission: Record<string, any> | null = null;
  let nextID = 1;
  let permissionsServed = 0;
  let failSteers = options.failSteers ?? 0;
  let leadTurnIndex = 0;
  let triageTurns = 0;
  let failNextCreate = false;
  const expectedAuth = `Basic ${Buffer.from(`opencode:${PASSWORD}`).toString("base64")}`;
  /** The open `/api/event` streams. */
  const watchers = new Set<ServerResponse>();
  const publish = (type: string, data: Record<string, unknown>): void => {
    for (const res of watchers) res.write(`data: ${JSON.stringify({ id: `evt_${nextID++}`, created: Date.now(), type, data })}\n\n`);
  };

  /** Stamped after the session's last busy mark and last idle, as OpenCode does. */
  const idleNow = (session: Record<string, any>): number =>
    Math.max(Date.now(), (session.time.busy ?? 0) + 1, (session.time.idle ?? 0) + 1);
  const settleTeam = (lead: Record<string, any>, outcome: string): void => {
    for (const child of sessions.values()) {
      if (child.parentID !== lead.id || !child.teamBuilder || !child.turn) continue;
      child.turn = null;
      child.outcome = outcome;
      child.time.idle = Date.now();
    }
  };
  const json = (res: ServerResponse, status: number, body: unknown): void => {
    res.writeHead(status, { "content-type": "application/json" });
    res.end(JSON.stringify(body));
  };
  /** What `message.list` shows, in the shapes captured from a real server (fixtures/README.md). */
  const fakeMessages = (session: Record<string, any>): Array<Record<string, any>> => {
    const out: Array<Record<string, any>> = [];
    let at = session.time.created as number;
    const next = (): number => (at += 10);
    const id = (kind: string, n = 0): string => `msg_${session.id}_${kind}${n}`;
    const sent = prompts.filter((prompt) => prompt.sessionID === session.id);
    const children = [...sessions.values()].filter((entry) => entry.parentID === session.id);
    if (sent.length > 0) {
      out.push({ id: id("syn"), type: "synthetic", time: { created: next() }, text: "<hindsight_knowledge>fake memory block</hindsight_knowledge>", description: "Hindsight memory" });
    }
    sent.forEach((prompt, i) => out.push({ id: id("user", i), type: "user", time: { created: next() }, text: String(prompt.text) }));
    // a silent turn (`FakeLeadTurn.silent`): nothing moves, so no reply in flight either
    if ((sent.length > 0 || session.parentID) && !session.turn?.silent) {
      const inFlight = Boolean(session.turn);
      const created = next();
      const done = inFlight ? undefined : next();
      const tool = (name: string, callID: string, input: Record<string, unknown>, output: string, metadata?: Record<string, unknown>): Record<string, any> => ({
        type: "tool",
        id: callID,
        name,
        executed: false,
        state: inFlight
          ? { status: "running", input, metadata: {} }
          : { status: "completed", input, content: [{ type: "text", text: output }], metadata: { truncated: false, ...(metadata ?? {}) } },
        time: inFlight ? { created, ran: created } : { created, ran: created + 1, completed: done },
      });
      const content: Array<Record<string, any>> = [
        // An agent can print the values the daemon holds; none may reach the trail.
        tool("shell", `${session.id}_c1`, { command: "git status --short && echo GH_TOKEN=test-gh-token" }, `clean\ntoken test-gh-token password ${PASSWORD} key sk-test-model-key-1234567890`),
        tool("edit", `${session.id}_c2`, { filePath: "feature.txt", oldString: "", newString: "implemented\n" }, "ok"),
        ...children.map((child, i) =>
          tool("subagent", `${session.id}_s${i}`, { agent: child.agent, description: `${child.agent} ${i}`, prompt: "..." }, `<subagent sessionID="${child.id}" state="completed">done</subagent>`, { sessionID: child.id }),
        ),
      ];
      if (!inFlight) content.push({ type: "text", text: String(session.finalText ?? "") });
      out.push({
        id: id("asst"),
        type: "assistant",
        agent: session.agent,
        model: { id: session.model.id, providerID: session.model.providerID, variant: "default" },
        time: inFlight ? { created } : { created, streamed: created + 1, completed: done },
        ...(inFlight ? {} : { finish: "stop", cost: session.cost, tokens: session.tokens }),
        content,
      });
    }
    if (!session.turn && session.outcome) {
      out.push({
        id: id("idle"),
        type: "idle",
        time: { created: next() },
        outcome: session.outcome,
        ...(session.failure
          ? { error: { type: session.failure.type, message: session.failure.message, ...(session.failure.status === undefined ? {} : { status: session.failure.status }) } }
          : {}),
      });
    }
    return out;
  };
  const enabledModels = [model, ...(options.extraModels ?? [])];
  const modelInfo = (ref: { providerID: string; id: string }): Record<string, unknown> => ({
    ...ref,
    modelID: ref.id,
    name: "Fake model",
    capabilities: {},
    variants: (options.variants ?? []).map((id) => ({ id })),
    time: { released: 0 },
    cost: [],
    status: "active",
    enabled: true,
    limit: { context: 100000, output: 10000 },
  });

  const server = createServer(async (req: IncomingMessage, res: ServerResponse) => {
    if (req.headers.authorization !== expectedAuth) {
      json(res, 401, { _tag: "UnauthorizedError" });
      return;
    }
    const url = new URL(req.url ?? "/", "http://127.0.0.1");
    const path = url.pathname;
    if (path === "/api/event" && req.method === "GET" && options.events) {
      options.requested?.push(path);
      res.writeHead(200, { "content-type": "text/event-stream" });
      watchers.add(res);
      res.once("close", () => watchers.delete(res));
      res.write(`data: ${JSON.stringify({ id: `evt_${nextID++}`, created: Date.now(), type: "server.connected", data: {} })}\n\n`);
      return;
    }
    const bodyText = await new Promise<string>((resolve) => {
      const chunks: Buffer[] = [];
      req.on("data", (chunk: Buffer) => chunks.push(chunk));
      req.on("end", () => resolve(Buffer.concat(chunks).toString("utf8")));
    });
    const body = bodyText ? (JSON.parse(bodyText) as Record<string, any>) : {};
    options.requested?.push(path);

    if (path === "/api/info") {
      json(res, 200, {
        version: "2.4.1",
        pid: options.pid ?? process.pid,
        urls: ["http://127.0.0.1"],
        paths: { tmp: tmpdir() },
      });
      return;
    }
    if (path === "/api/plugin") {
      json(res, 200, { location: { directory: tmpdir() }, data: [{ id: "fake", source: { type: "builtin" } }] });
      return;
    }
    if (path === "/api/model/default") {
      json(res, 200, { location: { directory: tmpdir() }, data: modelInfo(model) });
      return;
    }
    if (path === "/api/model" && req.method === "GET") {
      json(res, 200, { location: { directory: tmpdir() }, data: enabledModels.map(modelInfo) });
      return;
    }
    if (path === "/api/session" && req.method === "POST") {
      await options.beforeCreate?.();
      if (failNextCreate) {
        failNextCreate = false;
        json(res, 500, { message: "session create failed for test" });
        return;
      }
      if (
        !body.model ||
        !enabledModels.some((entry) => entry.providerID === body.model.providerID && entry.id === body.model.id)
      ) {
        json(res, 400, { message: "explicit model missing or not enabled" });
        return;
      }
      const triageText =
        body.agent === "triage"
          ? (options.verdictFor?.(String(body.title ?? ""))) ??
            (options.verdicts && options.verdicts.length > 0
            ? options.verdicts[Math.min(triageTurns, options.verdicts.length - 1)]
            : (options.verdict ?? VERDICT))
          : null;
      if (body.agent === "triage") triageTurns += 1;
      const id = `ses_${nextID++}`;
      const session = {
        id,
        // agentd's sessions are roots; agent-harness@1's check asks for a child too (harness-inproc.test.ts)
        ...(typeof body.parentID === "string" ? { parentID: body.parentID } : {}),
        projectID: "proj",
        agent: body.agent,
        model: body.model,
        cost: options.cost?.unpriced ? 0 : (options.cost?.base ?? 0.001),
        tokens: { input: 10, output: 5, reasoning: 0, cache: { read: 0, write: 0 } },
        time: { created: Date.now(), updated: Date.now() },
        title: body.title,
        location: body.location,
        directory: body.location?.directory,
        finalText: triageText ?? (body.agent === "explorer" ? exploreText() : "Implemented feature.txt and ran the tests."),
        turn: null as null | { polls: number; text: string },
        leadIndex: body.agent === "lead" ? leadSessions++ : undefined,
      };
      sessions.set(id, session);
      json(res, 200, { data: session });
      return;
    }

    if (path === "/api/session" && req.method === "GET") {
      const parentID = url.searchParams.get("parentID");
      const data = [...sessions.values()].filter((entry) => parentID !== null && entry.parentID === parentID);
      json(res, 200, { data, cursor: { next: null } });
      return;
    }

    const sessionMatch = /^\/api\/session\/([^/]+)(?:\/(.*))?$/.exec(path);
    if (sessionMatch) {
      const session = sessions.get(sessionMatch[1] ?? "");
      if (!session) {
        json(res, 404, { message: "no such session" });
        return;
      }
      const action = sessionMatch[2] ?? "";
      if (action === "" && req.method === "GET") {
        if (session.turn) {
          session.turn.polls += 1;
          session.tokens.output += options.cost?.tokensPerPoll?.[session.agent] ?? 0;
          if (!options.cost?.unpriced) {
            const grow = (entry: Record<string, any>, amount: number): void => {
              entry.cost += amount;
            };
            grow(session, options.cost?.perPoll?.[session.agent] ?? 0);
            for (const child of sessions.values()) {
              if (child.parentID === session.id) grow(child, child.perPoll ?? 0);
            }
          }
          const limit = session.turn.silent
            ? Number.POSITIVE_INFINITY
            : session.turn.pollsLimit ?? (session.agent === "lead" ? (options.leadPolls ?? 2) : session.agent === "explorer" ? (options.explorePolls ?? 2) : 2);
          if (session.turn.polls < limit) {
            if (!session.turn.silent) {
              session.time.busy = Date.now();
              session.time.updated = Date.now();
            }
            delete session.outcome;
            json(res, 200, { data: session });
            return;
          }
          // `fromLead`: the first N lead sessions (a build) succeed, later ones (a correction) fail.
          const failure =
            options.fail && (options.fail.agent ?? "lead") === session.agent && (session.leadIndex ?? 0) >= (options.fail.fromLead ?? 0)
              ? options.fail
              : null;
          session.outcome = failure ? "failed" : "succeeded";
          if (failure) session.failure = failure;
          settleTeam(session, "succeeded");
          session.time.idle = idleNow(session);
          if (Array.isArray(session.turn.steers) && session.turn.steers.length > 0) {
            session.finalText += `\n\nApplied feedback: ${session.turn.steers.join(" | ")}`;
          }
          session.turn = null;
        }
        json(res, 200, { data: session });
        return;
      }
      if (action === "prompt" && req.method === "POST") {
        if (body.delivery !== "queue" && body.delivery !== "steer") {
          json(res, 400, { message: "delivery must be explicit" });
          return;
        }
        const first = (session.promptCount ?? 0) === 0;
        session.promptCount = (session.promptCount ?? 0) + 1;
        const steering = body.delivery === "steer" && !first;
        // OpenCode's order: the Hindsight plugin's `prompt` hook adds a synthetic block (default `steer`) first.
        session.steps = [
          ...(session.steps ?? []),
          ...inboxSteps([
            { type: "synthetic", delivery: "steer" },
            { type: "user", delivery: body.delivery },
          ]),
        ];
        if (steering) {
          steerAttempts.push({
            sessionID: session.id,
            agent: session.agent,
            text: body.text,
            delivery: body.delivery,
            failed: false,
          });
          if (failSteers > 0) {
            failSteers -= 1;
            const attempt = steerAttempts.at(-1);
            if (attempt) attempt.failed = true;
            json(res, 500, { message: "steer rejected for test" });
            return;
          }
        }
        prompts.push({
          sessionID: session.id,
          agent: session.agent,
          text: body.text,
          delivery: body.delivery,
          kind: steering ? "steer" : "start",
        });
        if (steering && options.reviewsAfterSteer) {
          session.steered = true;
          for (const child of sessions.values()) {
            if (child.parentID === session.id) child.time.idle = idleNow(child);
          }
        }
        if (steering && session.turn) {
          if (!Array.isArray(session.turn.steers)) session.turn.steers = [];
          session.turn.steers.push(body.text);
        } else {
          session.turn = { polls: 0, text: body.text, steers: [] };
          session.time.busy = Date.now();
          // the model's first words as it writes them: up to the final text's first space, the space too
          const words = String(session.finalText ?? "");
          const first = words.indexOf(" ") + 1;
          if (first > 0) {
            publish("session.text.delta", { sessionID: session.id, assistantMessageID: `msg_${session.id}_asst`, ordinal: 1,
              delta: words.slice(0, first) });
          }
        }
        if (!steering && session.agent === "lead" && !session.childrenCreated) {
          session.childrenCreated = true;
          for (const spec of options.cost?.children ?? []) {
            const childID = `ses_${nextID++}`;
            sessions.set(childID, {
              id: childID,
              parentID: session.id,
              projectID: "proj",
              agent: spec.agent,
              model: session.model,
              cost: options.cost?.unpriced ? 0 : (spec.base ?? 0.001),
              perPoll: spec.perPoll ?? 0,
              tokens: { input: 10, output: 5, reasoning: 0, cache: { read: 0, write: 0 } },
              time: { created: Date.now(), updated: Date.now() },
              title: `${spec.agent} of ${session.id}`,
              location: session.location,
              directory: session.directory,
              finalText: "",
              turn: null,
            });
          }
          for (let k = 0; k < (options.team ?? 0); k += 1) {
            const childID = `ses_${nextID++}`;
            sessions.set(childID, {
              id: childID,
              parentID: session.id,
              projectID: "proj",
              agent: "builder",
              teamBuilder: true,
              model: session.model,
              cost: options.cost?.unpriced ? 0 : 0.001,
              perPoll: options.cost?.perPoll?.builder ?? 0,
              tokens: { input: 10, output: 5, reasoning: 0, cache: { read: 0, write: 0 } },
              time: { created: Date.now(), updated: Date.now(), busy: Date.now() },
              title: `builder ${k + 1} of ${session.id}`,
              location: session.location,
              directory: session.directory,
              finalText: `Part ${k + 1} done.`,
              turn: { polls: 0, text: `part ${k + 1}` },
            });
          }
        }
        if (!steering && session.agent === "lead") {
          let file: string | null;
          let content = options.leadContent ?? "implemented\n";
          let more: Record<string, string> = {};
          if (options.leadTurns) {
            const turn = options.leadTurns[leadTurnIndex] ?? {};
            more = turn.files ?? {};
            leadTurnIndex += 1;
            file = turn.file === undefined ? null : turn.file;
            content = turn.content ?? "implemented\n";
            if (turn.finalText !== undefined) session.finalText = turn.finalText;
            if (turn.polls !== undefined && session.turn) session.turn.pollsLimit = turn.polls;
            if (turn.silent && session.turn) session.turn.silent = true;
          } else {
            file = options.leadFile === undefined ? "feature.txt" : options.leadFile;
          }
          for (const [path, text] of [...(file !== null ? [[file, content] as const] : []), ...Object.entries(more)]) {
            const target = join(session.directory, path);
            mkdirSync(dirname(target), { recursive: true });
            writeFileSync(target, text);
          }
        }
        json(res, 200, {
          data: {
            id: `msg_${prompts.length}`,
            sessionID: session.id,
            time: { created: Date.now() },
            type: "user",
            payload: { text: body.text },
            delivery: body.delivery,
          },
        });
        return;
      }
      if (action === "context" && req.method === "GET") {
        session.contextReads = (session.contextReads ?? 0) + 1;
        const subagentCall = (agent: string, reply: string, n: number): Record<string, unknown> => ({
          type: "tool",
          id: `call_${agent}_${n}`,
          name: "subagent",
          executed: false,
          state: {
            status: "completed",
            input: { agent, description: `${agent} ${n}`, prompt: "..." },
            content: [{ type: "text", text: `<subagent sessionID="ses_fake${n}" state="completed">\n${reply}\n</subagent>` }],
            metadata: { sessionID: `ses_fake${n}`, status: "completed", truncated: false },
          },
          time: { created: 1, ran: 2, completed: 3 },
        });
        const replies = [
          ...(options.reviewsByLead ? (options.reviewsByLead[session.leadIndex ?? -1] ?? []) : (options.reviews ?? [])),
          ...(session.steered ? (options.reviewsAfterSteer ?? []) : []),
        ];
        const shown =
          options.reviewsShrinkAfter !== undefined && session.contextReads > options.reviewsShrinkAfter ? replies.slice(-1) : replies;
        const team = [...sessions.values()].filter((child) => child.parentID === session.id && child.teamBuilder);
        const teamCalls = team.map((child, k) => {
          const call = subagentCall("builder", String(child.finalText), 200 + k) as { state: Record<string, any> };
          call.state.metadata = { sessionID: child.id, status: "completed", truncated: false };
          return call;
        });
        const calls =
          session.agent === "lead" && (options.reviews || options.reviewsByLead)
            ? shown.flatMap((reply, i) => {
                const reviewer = subagentCall("reviewer", reply, i) as { state: Record<string, unknown> };
                if (options.reviewLagReads && session.contextReads <= options.reviewLagReads && i === shown.length - 1) {
                  reviewer.state = { status: "running", input: (reviewer.state as { input: unknown }).input, metadata: {} };
                }
                return [...(i === 0 && teamCalls.length > 0 ? teamCalls : [subagentCall("builder", "Done.", i)]), reviewer];
              })
            : teamCalls;
        json(res, 200, {
          data: [
            {
              id: "msg_assistant",
              type: "assistant",
              agent: session.agent,
              model: session.model,
              time: { created: Date.now(), completed: Date.now() },
              content: [...calls, { type: "text", text: session.finalText }],
            },
            ...(session.failure
              ? [
                  {
                    id: "msg_idle",
                    type: "idle",
                    time: { created: Date.now() },
                    outcome: "failed",
                    error: {
                      type: session.failure.type,
                      message: session.failure.message,
                      ...(session.failure.status === undefined ? {} : { status: session.failure.status }),
                    },
                  },
                ]
              : []),
          ],
        });
        return;
      }
      if (action === "message" && req.method === "GET") {
        if (options.messageFailure) {
          json(res, 500, { message: "message list failed for test" });
          return;
        }
        const limit = url.searchParams.get("limit");
        const order = url.searchParams.get("order");
        const cursor = url.searchParams.get("cursor");
        if (limit !== null && !(Number(limit) >= 1 && Number(limit) <= 200)) {
          json(res, 400, { _tag: "InvalidRequestError", message: "limit must be 1 to 200" });
          return;
        }
        if (cursor !== null && order !== null) {
          json(res, 400, { _tag: "InvalidCursorError", message: "Cursor cannot be combined with order" });
          return;
        }
        if (cursor === null && order !== "asc" && order !== "desc") {
          json(res, 400, { _tag: "InvalidRequestError", message: "this fake serves an order only when asked for one" });
          return;
        }
        const all = fakeMessages(session);
        if (order === "desc") {
          // the newest first, one page (the extension's session read: the context and the handoff)
          json(res, 200, { data: [...all].reverse().slice(0, Number(limit ?? 50)), cursor: { previous: null, next: null } });
          return;
        }
        const start = cursor === null ? 0 : Number(Buffer.from(cursor, "base64url").toString("utf8"));
        const page = all.slice(start, start + Math.min(Number(limit ?? 50), 3));
        json(res, 200, {
          data: page,
          cursor: page.length === 0 ? { previous: null, next: null } : { previous: null, next: Buffer.from(String(start + page.length)).toString("base64url") },
        });
        return;
      }
      if (action === "permission" && req.method === "GET") {
        if (options.permission && !pendingPermission && permissionsServed === 0 && session.turn) {
          permissionsServed += 1;
          pendingPermission = {
            id: "perm_1",
            sessionID: session.id,
            action: "edit",
            resources: ["feature.txt"],
          };
        }
        json(res, 200, { data: pendingPermission ? [pendingPermission] : [] });
        return;
      }
      const permissionReply = /^permission\/([^/]+)\/reply$/.exec(action);
      if (permissionReply && req.method === "POST") {
        permissionReplies.push({
          sessionID: session.id,
          requestID: permissionReply[1],
          decision: body.decision,
          message: body.message,
        });
        pendingPermission = null;
        json(res, 204, {});
        return;
      }
      if (action === "interrupt" && req.method === "POST") {
        settleTeam(session, "interrupted");
        session.outcome = "interrupted";
        if (!options.interruptKeepsIdle) session.time.idle = idleNow(session);
        session.turn = null;
        json(res, 200, { interrupted: true });
        return;
      }
      if (action === "synthetic" && req.method === "POST") {
        synthetics.push({
          sessionID: session.id,
          text: body.text,
          description: body.description,
          resume: body.resume,
        });
        session.turn = { polls: 0, text: body.text, ...(options.silentWake ? { silent: true } : {}) };
        session.time.busy = Date.now();
        json(res, 200, {
          data: {
            id: `syn_${Date.now()}`,
            sessionID: session.id,
            time: { created: Date.now() },
            type: "synthetic",
            payload: { text: body.text },
            delivery: "steer",
          },
        });
        return;
      }
    }
    json(res, 404, { message: `unhandled ${req.method} ${path}` });
  });

  await new Promise<void>((resolve) => server.listen(options.port ?? 0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("fake server did not bind");
  return {
    url: `http://127.0.0.1:${address.port}`,
    close: () =>
      new Promise<void>((resolve) => {
        if (!server.listening) {
          resolve();
          return;
        }
        server.close(() => resolve());
        server.closeAllConnections();
      }),
    sessions,
    prompts,
    steerAttempts,
    permissionReplies,
    synthetics,
    model,
    get permissionsServed() {
      return permissionsServed;
    },
    get failNextCreate() {
      return failNextCreate;
    },
    set failNextCreate(value: boolean) {
      failNextCreate = value;
    },
  };
}
