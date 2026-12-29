/**
 * trigger@1 and repo-host@1 over HTTP/1.1 on a Unix socket, built from the contracts' operation tables (`contracts.ts`).
 * A GET's argument is its query, a POST's its JSON body; a 2xx answer's JSON object is the method's answer.
 *
 * A failure is a `HostError`: an error answer `{error, kind, retry_after?, hint?}` keeps its kind (else the status's:
 * 401 auth, 429 rate, 5xx transient, another refused) and its `error` as the whole text, as the provider redacted it.
 * No socket answer, a timeout or a non-answer are `transient`. No error's text holds an answer's body.
 *
 * A 2xx answer is checked against `ANSWER_SHAPES` (only the fields the core reads, so a valid answer is never refused):
 * a bad field is a `transient` HostError, never a crash. Every request is bounded. Each error names its provider, so the
 * core backs off per provider (daemon/backoff.ts).
 */
import { request } from "node:http";

import { isOptional } from "./contract-facts.js";

import {
  AGENT_HARNESS_OPERATIONS,
  TRIGGER_SOURCE_OPERATIONS,
  HarnessError,
  HostError,
  REPO_HOST_OPERATIONS,
  type TriggerSource,
  type HarnessClient,
  type HarnessErrorKind,
  type HostErrorKind,
  type OperationRow,
  type RepoHost,
} from "./contracts.js";

/** Any request but `items`: the bridge's 30 s wait for a restarting provider, then one host call's 60 s, and a margin. */
const REQUEST_BOUND_MS = 120_000;
/** `items`: its `wait`, then this (one pass reads each repository it names, a host call 60 s at most each). */
const LONG_POLL_MARGIN_MS = 300_000;
/** agent-harness@1's `ask`: the harness's own 120 s for the answer, and a margin. */
const ASK_BOUND_MS = 150_000;
/** The largest answer read (a change's diff is the largest an operation answers). */
const ANSWER_MAX_BYTES = 64 << 20;
/** An error answer's `error` kept, at most (the provider's text, redacted by it). */
const ERROR_MAX_CHARS = 4_000;

const KINDS: ReadonlySet<string> = new Set<HostErrorKind>(["auth", "rate", "transient", "refused"]);

interface HttpOptions {
  /** The provider's socket, or how to find it at each request: null while none is found. */
  socket: string | (() => string | null);
  boundMs?: number;
  /** agent-harness@1: the wait before the one retry of a connection that met no service (`retryable`; default 1 s). */
  retryMs?: number;
}

/** The provider each error names (`providerOf`): its extension's id, or how to find it at the failure; unset or "": none. */
type ProviderName = string | (() => string | null);

const PROVIDER = Symbol("abox.provider");

/**
 * `error` as the failure of `provider`'s client: the core backs off for it in that provider's window (daemon/backoff.ts).
 * Kept out of the error's text and its enumerable fields (what it says is the provider's own `error`).
 */
export function fromProvider<E>(error: E, provider: string): E {
  if (provider !== "" && error !== null && typeof error === "object" && !Object.isFrozen(error)) {
    Object.defineProperty(error, PROVIDER, { value: provider, enumerable: false, configurable: true });
  }
  return error;
}

/** The provider whose client built `error` (`fromProvider`), or undefined: a failure no client named (a git command's, …). */
export function providerOf(error: unknown): string | undefined {
  const named = error !== null && typeof error === "object" ? (error as { [PROVIDER]?: unknown })[PROVIDER] : undefined;
  return typeof named === "string" && named !== "" ? named : undefined;
}

type Arg = Record<string, unknown>;

type FieldKind = "string" | "boolean" | "number" | "array" | "object";
type FieldShape = FieldKind | `${FieldKind}?`;
/** The fields of a method's answer the core reads (only names of the answer's interface). */
type ShapeOf<T> = T extends (...args: never[]) => Promise<infer A> ? { readonly [F in keyof A]?: FieldShape } : never;
type Shapes<T, Table> = { readonly [K in keyof Table]: K extends keyof T ? ShapeOf<T[K]> : never };

/**
 * The fields of each answer the core reads; the rest is the provider's. runner/test/contracts-http.test.ts holds the
 * keys equal to the operation tables'.
 */
export const ANSWER_SHAPES = {
  "trigger@1": {
    health: { login: "string", marks: "object?" },
    items: { items: "array", cursor: "string" },
    ack: {},
    context: {
      title: "string",
      url: "string",
      open: "boolean",
      body: "string?",
      author: "string?",
      labels: "array?",
      comments: "array?",
      number: "number?",
      change: "string?",
      foreign: "boolean?",
      reply_to: "string?",
      thread: "string?",
      thread_short: "string?",
      shown: "string?",
    },
    reply: {},
    status: {},
    prepare: {},
    shown: { threads: "array" },
    open: { closed: "array" },
    reopen: {},
  } satisfies Shapes<TriggerSource, typeof TRIGGER_SOURCE_OPERATIONS>,
  "repo-host@1": {
    health: { login: "string", auth: "string", author: "object", unavailable: "object" },
    repos: {},
    repo: {},
    files: {},
    access: { push: "object", login: "string", kind: "string" },
    remote: { url: "string" },
    credential: { username: "string", password: "string" },
    changes: { changes: "array" },
    draft: { id: "string", url: "string", state: "string", head: "string" },
    change: { id: "string", url: "string", state: "string", head: "string" },
    diff: { diff: "string" },
    feedback: { found: "boolean", comments: "array" },
    checks: {},
    account: { account: "string" },
  } satisfies Shapes<RepoHost, typeof REPO_HOST_OPERATIONS>,
  "agent-harness@1": {
    health: { harness: "string", version: "string", instance: "string", ready: "boolean", problems: "array" },
    catalog: { providers: "array", models: "array" },
    models: { problems: "array" },
    create: { id: "string" },
    session: { id: "string" },
    tree: { sessions: "array" },
    prompt: {},
    messages: { messages: "array" },
    interrupt: { interrupted: "boolean" },
    permissions: { permissions: "array" },
    cost: { totalUSD: "number", sessions: "array" },
    handoff: {},
    ask: { text: "string", model: "string", costUSD: "number", unpriced: "boolean" },
    // server-sent events, root's alone (its Go client reads them): agentd asks `ask` (JSON only), httpHarness leaves it out
    askStream: {},
  } satisfies Shapes<HarnessClient, typeof AGENT_HARNESS_OPERATIONS>,
} as const;

type Shape = Readonly<Record<string, FieldShape>>;

/** The contract's operation in the provider's answers and errors: "trigger@1 items". */
interface Call {
  contract: string;
  method: string;
  row: OperationRow;
  shape: Shape;
}

function fits(kind: FieldKind, value: unknown): boolean {
  if (kind === "array") return Array.isArray(value);
  if (kind === "object") return value !== null && typeof value === "object" && !Array.isArray(value);
  if (kind === "number") return typeof value === "number" && Number.isFinite(value);
  return typeof value === kind;
}

/** The first field of `answer` the core reads that is not of its type (absent included), and that type; null: none. */
export function misfit(shape: Shape, answer: Arg): string | null {
  for (const [field, want] of Object.entries(shape)) {
    const optional = want.endsWith("?");
    const kind = (optional ? want.slice(0, -1) : want) as FieldKind;
    const value = answer[field];
    if (value === undefined && optional) continue;
    if (!fits(kind, value)) return `\`${field}\` is not ${kind === "array" || kind === "object" ? "an" : "a"} ${kind}`;
  }
  return null;
}

/** A GET's query: a list is its name repeated, a number or a boolean its text; an absent field is left out. */
export function queryOf(arg: Arg): string {
  const query = new URLSearchParams();
  for (const [name, value] of Object.entries(arg)) {
    for (const one of Array.isArray(value) ? value : [value]) {
      if (one === undefined || one === null) continue;
      query.append(name, typeof one === "string" ? one : typeof one === "object" ? JSON.stringify(one) : String(one));
    }
  }
  const text = query.toString();
  return text === "" ? "" : `?${text}`;
}

/** A HostError whose text is `text` alone (util.ts `errorMessage` would name the class of one with no cause). */
function hostError(kind: HostErrorKind, text: string, options: { retry_after?: number; hint?: string } = {}): HostError {
  return new HostError(kind, text, { ...options, cause: new Error(text) });
}

function kindOf(status: number): HostErrorKind {
  if (status === 401) return "auth";
  if (status === 429) return "rate";
  if (status >= 500) return "transient";
  return "refused";
}

/** What an error answer says, as a HostError; an answer that is not one says only its status. */
function answerError(call: Call, status: number, text: string): HostError | HarnessError {
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch {
    body = null;
  }
  const answer = body !== null && typeof body === "object" && !Array.isArray(body) ? (body as Arg) : null;
  if (call.contract === HARNESS) return harnessAnswerError(call, status, answer);
  const kind = typeof answer?.kind === "string" && KINDS.has(answer.kind) ? (answer.kind as HostErrorKind) : kindOf(status);
  if (typeof answer?.error !== "string" || answer.error === "") {
    return withStatus(hostError(kind, `${call.contract} ${call.row.operation}: the provider answered ${status}`), status);
  }
  const retry = answer.retry_after;
  const hint = answer.hint;
  return withStatus(hostError(kind, answer.error.length > ERROR_MAX_CHARS ? `${answer.error.slice(0, ERROR_MAX_CHARS)}…` : answer.error, {
    ...(typeof retry === "number" && Number.isFinite(retry) && retry >= 0 ? { retry_after: retry } : {}),
    ...(typeof hint === "string" && hint !== "" ? { hint } : {}),
  }), status);
}

/** The answer's HTTP status kept on the error (not enumerable: a log or a comparison of the error never shows it). */
function withStatus(error: HostError, status: number): HostError {
  Object.defineProperty(error, "status", { value: status, enumerable: false });
  return error;
}

/**
 * The provider lacks `operation`, one of `contract`'s optional operations (contract.json's `optional`, such as
 * repo-host@1's `access`): it has no route for it and answers 404, as the
 * contract's in-process fake does. A 404 to any other operation is a refusal like another.
 */
export function lacksOptional(error: unknown, contract: string, operation: string): boolean {
  return isOptional(contract, operation) && error instanceof Error && (error as Error & { status?: unknown }).status === 404;
}

function transient(call: Call, why: string): HostError | HarnessError {
  const text = `${call.contract} ${call.row.operation}: ${why}`;
  return call.contract === HARNESS ? harnessError("unavailable", text) : hostError("transient", text);
}

const HARNESS = "agent-harness@1";
const HARNESS_KINDS: ReadonlySet<string> = new Set<HarnessErrorKind>(["unavailable", "not_found", "rejected", "model_unusable", "failed"]);

/** agent-harness@1's failure: a HarnessError whose text is `text` alone. */
function harnessError(kind: HarnessErrorKind, text: string, hint?: string): HarnessError {
  return new HarnessError(kind, text, { cause: new Error(text), ...(hint === undefined ? {} : { hint }) });
}

/** An error answer of agent-harness@1: its kind (the status's when it names none: 404 not_found, 422 rejected, else unavailable). */
function harnessAnswerError(call: Call, status: number, answer: Arg | null): HarnessError {
  const kind = typeof answer?.kind === "string" && HARNESS_KINDS.has(answer.kind)
    ? (answer.kind as HarnessErrorKind)
    : status === 404 ? "not_found" : status === 422 ? "rejected" : "unavailable";
  if (typeof answer?.error !== "string" || answer.error === "") return harnessError(kind, `${call.contract} ${call.row.operation}: the provider answered ${status}`);
  const text = answer.error.length > ERROR_MAX_CHARS ? `${answer.error.slice(0, ERROR_MAX_CHARS)}…` : answer.error;
  return harnessError(kind, text, typeof answer.hint === "string" && answer.hint !== "" ? answer.hint : undefined);
}

function boundOf(call: Call, arg: Arg, options: HttpOptions): number {
  if (options.boundMs !== undefined) return options.boundMs;
  if (call.contract === HARNESS && call.method === "ask") return ASK_BOUND_MS;
  if (call.method !== "items") return REQUEST_BOUND_MS;
  const wait = Number(arg.wait ?? 0);
  return (Number.isFinite(wait) && wait > 0 ? wait * 1000 : 0) + LONG_POLL_MARGIN_MS;
}

/** One operation: its answer's JSON object, or a HostError. */
function send(call: Call, arg: Arg, options: HttpOptions): Promise<unknown> {
  const socket = typeof options.socket === "function" ? options.socket() : options.socket;
  if (socket === null || socket === "") return Promise.reject(transient(call, `no provider is found`));
  const [method, route] = call.row.route;
  const data = method === "GET" ? undefined : JSON.stringify(arg);
  const headers: Record<string, string | number> = { Host: "abox", Accept: "application/json" };
  if (data !== undefined) {
    headers["Content-Type"] = "application/json";
    headers["Content-Length"] = Buffer.byteLength(data);
  }
  const bound = boundOf(call, arg, options);
  return new Promise((resolve, reject) => {
    let settled = false;
    const done = (error: HostError | HarnessError | null, value?: unknown): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) reject(error);
      else resolve(value);
    };
    const req = request({ socketPath: socket, method, path: method === "GET" ? `${route}${queryOf(arg)}` : route, headers, agent: false }, (res) => {
      const chunks: Buffer[] = [];
      let size = 0;
      res.on("data", (chunk: Buffer) => {
        size += chunk.length;
        if (size > ANSWER_MAX_BYTES) {
          done(transient(call, `the answer is larger than ${ANSWER_MAX_BYTES} bytes`));
          req.destroy();
          return;
        }
        chunks.push(chunk);
      });
      res.on("error", () => done(transient(call, "the answer was cut short")));
      res.on("end", () => {
        const status = res.statusCode ?? 0;
        const text = Buffer.concat(chunks).toString("utf8");
        if (status < 200 || status > 299) return done(answerError(call, status, text));
        let value: unknown;
        try {
          value = JSON.parse(text);
        } catch {
          return done(transient(call, `the answer (${status}) is not JSON`));
        }
        if (value === null || typeof value !== "object" || Array.isArray(value)) return done(transient(call, `the answer (${status}) is not a JSON object`));
        const wrong = misfit(call.shape, value as Arg);
        if (wrong !== null) return done(transient(call, `the answer's ${wrong}`));
        done(null, value);
      });
    });
    // the node's own error code, never a message that could quote what the socket sent; kept for `retryable`
    req.on("error", (error: NodeJS.ErrnoException) => {
      const failed = transient(call, `the provider did not answer (${error.code ?? "no answer"})`);
      Object.defineProperty(failed, "connectCode", { value: error.code ?? "", enumerable: false });
      done(failed);
    });
    const timer = setTimeout(() => {
      done(transient(call, `no answer within ${bound / 1000} s`));
      req.destroy();
    }, bound);
    req.end(data);
  });
}

/** A connection that sent nothing: the service was not there (its socket's unit restarting, its backlog full). */
const NOT_SENT: ReadonlySet<string> = new Set(["ECONNREFUSED", "ENOENT", "EAGAIN"]);
/** A connection cut before its answer: a service on its way out (a harness ends itself when idle) took it. */
const CUT: ReadonlySet<string> = new Set(["ECONNRESET", "EPIPE"]);
const RETRY_MS = 1000;

/**
 * Whether agent-harness@1's failed request is sent once more: a connection that sent nothing, for any
 * operation; one cut before its answer only for a read (GET), so a prompt or a create is never sent twice.
 */
function retryable(call: Pick<Call, "contract" | "row">, error: unknown): boolean {
  if (call.contract !== HARNESS) return false;
  const code = error !== null && typeof error === "object" ? (error as { connectCode?: unknown }).connectCode : undefined;
  return typeof code === "string" && (NOT_SENT.has(code) || (CUT.has(code) && call.row.route[0] === "GET"));
}

/** `send`, and for agent-harness@1 once more after `retryMs` when `retryable`. */
function sendRetrying(call: Call, arg: Arg, options: HttpOptions): Promise<unknown> {
  return send(call, arg, options).catch(async (error: unknown) => {
    if (!retryable(call, error)) throw error;
    await new Promise((resolve) => setTimeout(resolve, options.retryMs ?? RETRY_MS));
    return send(call, arg, options);
  });
}

function client(
  contract: keyof typeof ANSWER_SHAPES,
  table: Readonly<Record<string, OperationRow>>,
  options: HttpOptions,
  provider: ProviderName | undefined,
): Record<string, (arg?: Arg) => Promise<unknown>> {
  const methods: Record<string, (arg?: Arg) => Promise<unknown>> = {};
  const named = (): string => (typeof provider === "function" ? provider() : provider) ?? "";
  for (const [method, row] of Object.entries(table)) {
    const call: Call = { contract, method, row, shape: (ANSWER_SHAPES[contract] as Readonly<Record<string, Shape>>)[method] ?? {} };
    methods[method] = (arg: Arg = {}) => sendRetrying(call, arg, options).catch((error: unknown) => Promise.reject(fromProvider(error, named())));
  }
  return methods;
}

/** trigger@1 over `options.socket`; `name`: its provider's id. */
export function httpTriggerSource(options: HttpOptions & { name: string | (() => string) }): TriggerSource {
  const name = options.name;
  const methods = client("trigger@1", TRIGGER_SOURCE_OPERATIONS, options, name);
  return Object.defineProperty(methods, "name", {
    enumerable: true,
    get: typeof name === "function" ? name : () => name,
  }) as unknown as TriggerSource;
}

/**
 * agent-harness@1 over `options.socket`: failures are HarnessErrors named by no provider (no back-off for a harness).
 * Its JSON operations only: `ask_stream` answers server-sent events, which root reads (agentd asks `ask` only).
 */
export function httpHarness(options: HttpOptions): HarnessClient {
  const { askStream: _stream, ...json } = AGENT_HARNESS_OPERATIONS;
  return client(HARNESS, json, options, undefined) as unknown as HarnessClient;
}

/** repo-host@1 over `options.socket`. `provider`: its extension's id, the provider its errors name (unset: none). */
export function httpRepoHost(options: HttpOptions & { provider?: ProviderName }): RepoHost {
  return client("repo-host@1", REPO_HOST_OPERATIONS, options, options.provider) as unknown as RepoHost;
}
