/**
 * The HTTP serving of the two contracts: trigger@1 and repo-host@1 over HTTP/1.1, each on its own Unix socket. The
 * routes are the contracts' operation tables, as their fake.ts route them. A failure answers
 * `{error, kind, retry_after?, hint?}` with its kind's status: auth 401, rate 429, transient 503, refused 403 (422 a
 * query or body it cannot take, 404 a route outside the contract). One JSON log line per request but a healthy
 * `health`, every token redacted.
 */
import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";

import { HostError, TRIGGER_SOURCE_OPERATIONS, type HostErrorBody, type HostErrorKind } from "../../contracts/trigger@1/types.ts";
import { listen, type Listening } from "../../contracts/lib/listen.ts";
import { jsonObject, readBody, send } from "../../contracts/lib/serve.ts";
import { REPO_HOST_OPERATIONS } from "../../contracts/repo-host@1/types.ts";
import type { Log, LogEvent } from "../../lib/log.ts";
import { Redactor } from "../../lib/redact.ts";
import { DEFAULT_PREFIX, errorMessage, isValidPrefix } from "../../lib/text.ts";
import { GitHub } from "../api/client.ts";
import { Governors } from "../http/governor.ts";
import type { Fetch, TokenSource } from "../api/types.ts";
import { AppTokens, botAuthor } from "../auth/app-tokens.ts";
import { holding } from "../auth/credentials.ts";
import { hostErrorOf, noAnswer } from "../http/errors.ts";
import { GitHubHost } from "../host/host.ts";
import { GitHubSource } from "../events/source.ts";

/** A kind's status (trigger@1's README, "Errors"). */
const STATUS: Readonly<Record<HostErrorKind, number>> = { auth: 401, rate: 429, transient: 503, refused: 403 };

const MAX_BODY = 8 << 20;

/** The largest request line and headers: `access`' 50 paths of 1024 characters pass (Node's own bound is 16 KiB). */
const MAX_HEAD = 64 << 10;

/** How long `health` waits for GitHub: less than its callers wait (the apply, the doctor: 5 s), so they read why. */
const HEALTH_MS = 3_000;

type FieldType = "list" | "number" | "boolean";

/** The fields of a GET's query that are not one string, by contract and operation. */
const QUERY_FIELDS: Readonly<Record<string, Readonly<Record<string, FieldType>>>> = {
  "trigger@1 items": { retry: "list", repos: "list", follow: "list", follow_only: "boolean", wait: "number", limit: "number" },
  "trigger@1 context": { comments: "boolean" },
  "trigger@1 open": { threads: "list" },
  "repo-host@1 files": { names: "list" },
  "repo-host@1 access": { paths: "list" },
  "repo-host@1 checks": { repos: "list", managed: "list" },
};

/** A request the contract cannot take: `refused`, with its own status (404 a route, 422 a query or a body). */
class Refusal extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "Refusal";
    this.status = status;
  }
}

export interface ServeOptions {
  events: string;
  repoHost: string;
  tokens: TokenSource;
  /** Where each request's line goes (`jsonLog`: the journal, redacted); none by default. */
  log?: Log;
  /** What the answers' errors never hold; it holds each token the source hands out. A new one by default. */
  redactor?: Redactor;
  /** GitHub's API (https://api.github.com by default; the shell suites' fake: `apiOf`). */
  api?: string;
  /** How its API calls reach GitHub (Node's `fetch` by default; the tests' fake). */
  fetch?: Fetch;
}

export interface Serving {
  events: string;
  repoHost: string;
  close(): Promise<void>;
}

interface Contract {
  name: "trigger@1" | "repo-host@1";
  routes: Map<string, string>;
  /** `signal` aborts when the request's caller gives up: its connection closes before the answer (no contract carries a deadline). */
  call(method: string, arg: Record<string, unknown>, signal: AbortSignal): Promise<unknown>;
}

function routesOf(table: Readonly<Record<string, { route: readonly [string, string] }>>): Map<string, string> {
  return new Map(Object.entries(table).map(([method, row]) => [`${row.route[0]} ${row.route[1]}`, method]));
}

/** A GET's query by its operation's fields: a list is its name repeated, a number or a boolean its one text. */
function decodeQuery(params: URLSearchParams, fields: Readonly<Record<string, FieldType>>): Record<string, unknown> {
  const arg: Record<string, unknown> = {};
  for (const name of new Set(params.keys())) {
    const values = params.getAll(name);
    const type = fields[name];
    if (type === "list") {
      arg[name] = values;
      continue;
    }
    if (values.length !== 1) throw new Refusal(422, `${name} is given ${values.length} times: it takes one value`);
    const value = values[0] as string;
    if (type === "number") {
      const n = Number(value);
      if (value.trim() === "" || !Number.isFinite(n)) throw new Refusal(422, `${name} must be a number, got ${JSON.stringify(value.slice(0, 40))}`);
      arg[name] = n;
    } else if (type === "boolean") {
      if (value !== "true" && value !== "false") throw new Refusal(422, `${name} must be true or false, got ${JSON.stringify(value.slice(0, 40))}`);
      arg[name] = value === "true";
    } else {
      arg[name] = value;
    }
  }
  return arg;
}

async function readJson(req: IncomingMessage): Promise<Record<string, unknown>> {
  const text = await readBody(req, MAX_BODY);
  if (text === null) throw new Refusal(422, "the body is larger than any operation takes");
  const value = jsonObject(text);
  if (value === null) throw new Refusal(422, "the body is not a JSON object");
  return value;
}

/**
 * `health`'s answer within `HEALTH_MS`. The question to GitHub goes on after it, and the next `health` takes its answer.
 * A failure of GitHub's always has a hint: agentd then waits for the host, and does not end at once.
 */
async function healthSoon(asked: Promise<unknown>): Promise<unknown> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(() => reject(new HostError("transient", `no answer from GitHub in ${HEALTH_MS / 1000} s`)), HEALTH_MS);
  });
  try {
    return await Promise.race([asked, late]);
  } catch (error) {
    const failure = hostErrorOf(error);
    throw failure.kind === "transient" ? noAnswer(failure.message, error) : failure;
  } finally {
    clearTimeout(timer);
  }
}

function closeServer(server: Server): Promise<void> {
  return new Promise((resolve) => {
    if (!server.listening) return resolve();
    server.closeAllConnections();
    server.close(() => resolve());
  });
}

export async function serve(options: ServeOptions): Promise<Serving> {
  const log: Log = options.log ?? (() => {});
  const redactor = options.redactor ?? new Redactor();
  const tokens = options.tokens;
  // the rate limit's last word, one per window (an App installation's, a token's), read by the source's `items`
  const governor = new Governors();
  const gh = new GitHub({
    governor,
    tokens: holding(tokens, redactor),
    ...(options.api !== undefined ? { api: options.api } : {}),
    ...(options.fetch !== undefined ? { fetch: options.fetch } : {}),
  });
  // who it acts as, asked at the first health; concurrent first asks share the one call
  const ask = tokens instanceof AppTokens
    ? async () => {
        const identity = await tokens.whoami();
        return { login: identity.bot_login, author: botAuthor(identity) };
      }
    : async () => ({ login: await gh.login(), author: null });
  let identifying: ReturnType<typeof ask> | null = null;
  const identify = (): ReturnType<typeof ask> => {
    identifying ??= ask().finally(() => {
      identifying = null;
    });
    return identifying;
  };
  let source: GitHubSource | null = null;
  const host = new GitHubHost({
    gh,
    tokens,
    governor,
    identify,
    unavailable: () => source?.unavailable() ?? {},
    ...(options.api !== undefined ? { api: options.api } : {}),
    ...(options.fetch !== undefined ? { fetch: options.fetch } : {}),
  });
  // the event source acts as the host's login; composed once that is known (a failure is asked again next time)
  let composing: Promise<GitHubSource> | null = null;
  const eventSource = (): Promise<GitHubSource> => {
    if (composing === null) {
      const attempt = host.health().then((health) => (source = new GitHubSource({ gh, governor, prefix: () => DEFAULT_PREFIX, botLogin: health.login, log })));
      composing = attempt;
      attempt.catch(() => {
        if (composing === attempt) composing = null;
      });
    }
    return composing;
  };

  const contracts: Contract[] = [
    {
      name: "trigger@1",
      routes: routesOf(TRIGGER_SOURCE_OPERATIONS),
      call: async (method, arg) => {
        if (method === "items" && arg.prefix !== undefined && !isValidPrefix(String(arg.prefix))) {
          throw new Refusal(422, `prefix must be a slash word such as ${DEFAULT_PREFIX}, got ${JSON.stringify(String(arg.prefix).slice(0, 40))}`);
        }
        const source = (await eventSource()) as unknown as Record<string, (arg: unknown) => Promise<unknown>>;
        return source[method]?.call(source, arg);
      },
    },
    {
      name: "repo-host@1",
      routes: routesOf(REPO_HOST_OPERATIONS),
      call: async (method, arg, signal) => {
        const served = host as unknown as Record<string, (arg: unknown, signal: AbortSignal) => Promise<unknown>>;
        return served[method]?.call(host, arg, signal);
      },
    },
  ];

  const handle = async (contract: Contract, req: IncomingMessage, res: ServerResponse): Promise<void> => {
    const started = Date.now();
    const url = new URL(req.url ?? "/", "http://github");
    const method = contract.routes.get(`${req.method} ${url.pathname}`);
    let status = 200;
    let answer: unknown;
    let arg: Record<string, unknown> = {};
    let failure: HostErrorBody | null = null;
    const gone = new AbortController();
    res.on("close", () => {
      if (!res.writableFinished) gone.abort(new Error("the caller gave up before the answer"));
    });
    try {
      if (method === undefined) throw new Refusal(404, `${req.method} ${url.pathname} is not an operation of ${contract.name}`);
      arg = req.method === "GET" ? decodeQuery(url.searchParams, QUERY_FIELDS[`${contract.name} ${method}`] ?? {}) : await readJson(req);
      const asked = contract.call(method, arg, gone.signal);
      answer = await (method === "health" ? healthSoon(asked) : asked);
    } catch (error) {
      if (error instanceof Refusal) {
        status = error.status;
        failure = { error: redactor.redact(error.message), kind: "refused" };
      } else {
        const host = hostErrorOf(error);
        status = STATUS[host.kind];
        failure = {
          error: redactor.redact(host.message),
          kind: host.kind,
          ...(host.retry_after !== undefined ? { retry_after: host.retry_after } : {}),
          ...(host.hint !== undefined ? { hint: redactor.redact(host.hint) } : {}),
        };
      }
    }
    // a body it did not read (a GET's, a refused route's) is drained, so the connection stays usable
    if (!req.readableEnded) req.resume();
    send(res, status, failure ?? answer);
    if (failure === null && method === "health") return;
    const event: LogEvent = {
      level: failure === null ? "info" : status >= 500 || status === 401 ? "warn" : "info",
      msg: failure === null ? "served" : "failed",
      contract: contract.name,
      op: method ?? `${req.method} ${url.pathname}`,
      status,
      ms: Date.now() - started,
    };
    // the credential's line names its repository and use ("a token for acme/web, fetch, to agentd"), never the token
    if (method === "credential") Object.assign(event, { repo: String(arg.slug ?? ""), use: String(arg.use ?? "") });
    if (method === "items" && failure === null) {
      Object.assign(event, { items: Array.isArray((answer as { items?: unknown })?.items) ? (answer as { items: unknown[] }).items.length : 0 });
    }
    if (failure !== null) Object.assign(event, { kind: failure.kind, error: failure.error });
    log(event);
  };

  const listening: Array<{ server: Server; at: Listening }> = [];
  const close = async (): Promise<void> => {
    await Promise.all(listening.map(({ server }) => closeServer(server)));
    for (const { at } of listening.splice(0)) at.release();
  };
  try {
    for (const [contract, name, path] of [[contracts[0], "trigger-1", options.events], [contracts[1], "repo-host-1", options.repoHost]] as const) {
      const server = createServer({ maxHeaderSize: MAX_HEAD }, (req, res) => {
        handle(contract as Contract, req, res).catch((error: unknown) => {
          if (!res.headersSent) send(res, 503, { error: redactor.redact(errorMessage(error)), kind: "transient" });
        });
      });
      listening.push({ server, at: await listen(server, name, path) });
    }
  } catch (error) {
    await close();
    throw error;
  }
  const [events, repoHost] = listening.map(({ at }) => at.at) as [string, string];
  return { events, repoHost, close };
}
