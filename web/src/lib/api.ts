import type {
  DiffView,
  HealthView,
  LiveView,
  MetaView,
  OpAnswer,
  OpPlan,
  OpPoll,
  OverviewView,
  RunDetail,
  RunsPage,
  RunsQuery,
  SearchPage,
  SearchQuery,
  SessionView,
  StatsBy,
  StatsView,
  TrailPage,
  TrailQuery,
} from "@api/types";

import { forgetSecret, keepSecret, provenFetch } from "./proof";
import { readEvents, type SseEvent } from "./sse";

/** Types are imported type-only from `runner/src/observe/types.ts`: nothing of the server is bundled. Same origin,
 * HttpOnly session cookie, never cached; each request but the login carries its proof (./proof.ts). */

export type FailureKind = "unauthorized" | "rate-limited" | "unreachable" | "fresh-login" | "http";

export class ApiFailure extends Error {
  constructor(
    readonly kind: FailureKind,
    message: string,
    readonly status?: number,
    readonly retryAfter?: number,
    readonly stale?: { plan: OpPlan; digest: string },
    /** An operation's outcome, as the box said it: "refused", "failed", "bad-request", "conflict", "cancelled"... */
    readonly outcome?: string,
    /** The next step in the web UI's words, when the box gives one with its refusal. */
    readonly hint?: string,
    /** An apply that failed only in these extensions: the core applied the configuration. */
    readonly extensionsFailed?: string[],
    /** The full ids a run's short id names (a 409): the run page lists them. */
    readonly matches?: string[],
  ) {
    super(message);
    this.name = "ApiFailure";
  }
}

const unauthorizedListeners = new Set<() => void>();
export function onUnauthorized(listener: () => void): () => void {
  unauthorizedListeners.add(listener);
  return () => unauthorizedListeners.delete(listener);
}

function notifyUnauthorized(): void {
  for (const listener of [...unauthorizedListeners]) listener();
}

export function sessionEnded(): void {
  forgetSecret();
  notifyUnauthorized();
}

type Params = Record<string, string | number | undefined | null>;

function withQuery(path: string, params?: Params): string {
  if (params === undefined) return path;
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== null && value !== "") query.set(key, String(value));
  }
  const text = query.toString();
  return text === "" ? path : `${path}?${text}`;
}

const errorOf = (data: unknown): string | null =>
  typeof (data as { error?: unknown } | undefined)?.error === "string" ? (data as { error: string }).error : null;

function opFailure(status: number, data: unknown): ApiFailure {
  const error = errorOf(data);
  if (status === 403 && error === "fresh_login") {
    const detail = (data as { detail?: unknown }).detail;
    return new ApiFailure("fresh-login", typeof detail === "string" && detail !== "" ? detail : "this needs a fresh login link", 403);
  }
  const { plan, digest, kind, hint, extensions_failed, matches } = (data ?? {}) as { plan?: unknown; digest?: unknown; kind?: unknown; hint?: unknown; extensions_failed?: unknown; matches?: unknown };
  const outcome = typeof kind === "string" && kind !== "" ? kind : undefined;
  const next = typeof hint === "string" && hint !== "" ? hint : undefined;
  const failedIds = Array.isArray(extensions_failed) && extensions_failed.length > 0 && extensions_failed.every((x) => typeof x === "string") ? (extensions_failed as string[]) : undefined;
  if (status === 409 && typeof plan === "object" && plan !== null && typeof digest === "string") {
    return new ApiFailure("http", error ?? "the configuration changed after the plan was made", status, undefined, { plan: plan as OpPlan, digest }, outcome, next);
  }
  const runs = status === 409 && Array.isArray(matches) && matches.every((x) => typeof x === "string") ? (matches as string[]) : undefined;
  return new ApiFailure("http", error ?? `request failed (${status})`, status, undefined, undefined, outcome, next, failedIds, runs);
}

/** What a cancelled stream's caller gets. */
const cancelledFailure = (): ApiFailure => new ApiFailure("http", "cancelled", 409, undefined, undefined, "cancelled");

async function request<T>(
  method: "GET" | "POST",
  path: string,
  options: { body?: unknown; login?: boolean; session?: boolean; headers?: Record<string, string> } = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json", ...options.headers };
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  let response: Response;
  try {
    // a login that is refused must leave the session that the tab has
    response = await (options.login === true ? fetch : provenFetch)(path, {
      method,
      headers,
      ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
    });
  } catch {
    throw new ApiFailure("unreachable", "the web service did not answer");
  }
  const data = await jsonOf(response);
  if (response.ok) {
    if (data === undefined) throw new ApiFailure("http", "the response was not JSON", response.status);
    return data as T;
  }
  throw responseFailure(response, data, options.session !== false);
}

/** A response's body as JSON, or undefined when it is empty or not JSON. */
async function jsonOf(response: Response): Promise<unknown> {
  const text = await response.text();
  try {
    return text === "" ? undefined : JSON.parse(text);
  } catch {
    return undefined;
  }
}

/** A refused request: a 401 tells the session gate, unless `session` is false. */
function responseFailure(response: Response, data: unknown, session: boolean): ApiFailure {
  const message = errorOf(data);
  if (response.status === 401) {
    if (session) notifyUnauthorized();
    return new ApiFailure("unauthorized", message ?? "login required", 401);
  }
  if (response.status === 429) {
    const retry = Number(response.headers.get("Retry-After"));
    return new ApiFailure("rate-limited", message ?? "too many attempts", 429, Number.isFinite(retry) && retry > 0 ? retry : 60);
  }
  if (message === null && response.status >= 500) return new ApiFailure("unreachable", "the web service did not answer", response.status);
  return opFailure(response.status, data);
}

const get = <T>(path: string, params?: Params) => request<T>("GET", withQuery(path, params));
const runPath = (id: string) => `/api/runs/${encodeURIComponent(id)}`;

export const OP_POLL_MS = 1_000;
export const OP_POLL_LIMIT = 60;
const OP_POLL_MARGIN_S = 15;

export const pollLimit = (timeoutS: number | undefined): number => Math.max(OP_POLL_LIMIT, Math.ceil((timeoutS ?? 0) + OP_POLL_MARGIN_S));

const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/** The server's in-flight cap (429) refuses an operation before it starts: it is asked again, for up to five seconds. */
export const OP_BUSY_TRIES = 10;
const OP_BUSY_MS = 500;

async function sendOp(name: string, args: object, page?: string, busyMs = OP_BUSY_MS, via?: "ask"): Promise<OpAnswer> {
  const path = `/api/ops/${encodeURIComponent(name)}`;
  for (let busy = 0; ; ) {
    try {
      // an extension page's request names the page (the server holds it to that page's operations)
      const headers: Record<string, string> = page === undefined ? {} : { "X-Abox-Page": page };
      // an answer's proposal's plan or apply: its audit line says via "ask" (the server takes it for such an operation only)
      if (via !== undefined) headers["X-Abox-Via"] = via;
      return await request<OpAnswer>("POST", path, { body: args, headers });
    } catch (error) {
      if (error instanceof ApiFailure && error.status === 429 && busy + 1 < OP_BUSY_TRIES) {
        busy += 1;
        await wait(busyMs);
        continue;
      }
      throw error;
    }
  }
}

interface OpOptions {
  pollMs?: number;
  page?: string;
  /** "ask": an answer's proposal's plan or apply (the Ask page's Review), so its audit line says so. */
  via?: "ask";
}

/** A run still going after two seconds answers 202, then its answer is asked for every second. */
async function op<T = unknown>(name: string, args: object = {}, options: OpOptions = {}): Promise<T> {
  const answer = await sendOp(name, args, options.page, options.pollMs, options.via);
  const { id } = answer;
  if ((answer as OpPoll).state !== "running" || id === undefined) return (answer.result ?? null) as T;
  await wait(options.pollMs ?? OP_POLL_MS);
  return awaitOp<T>(id, (answer as OpPoll).timeout_s, options);
}

/** Polls `id` until it ends. */
async function awaitOp<T = unknown>(id: string, timeoutS?: number, options: { pollMs?: number } = {}): Promise<T> {
  const limit = pollLimit(timeoutS);
  for (let polls = 0; ; polls += 1) {
    const poll = await get<OpPoll>(`/api/ops/${encodeURIComponent(id)}`);
    if (poll.state === "done") {
      const status = poll.status ?? 502;
      if (status !== 200) throw opFailure(status, poll.answer);
      return ((poll.answer ?? {}).result ?? null) as T;
    }
    if (polls + 1 >= limit) throw new ApiFailure("http", "the box did not answer in time. The operation may still finish, so check again in a minute");
    await wait(options.pollMs ?? OP_POLL_MS);
  }
}

interface StreamOptions {
  /** Aborted while it runs: the response is let go (the box cancels the operation) and the call fails `cancelled`. */
  signal?: AbortSignal;
  /** Each event but the last (`end`, `error`), in order: its name and its data. */
  onEvent: (name: string, data: unknown) => void;
}

/** The last event's `{kind, detail, hint}` as a failure: an ended session is unauthorized, the rest an operation's outcome. */
function streamFailure(data: unknown): ApiFailure {
  const { kind, detail, hint } = (data ?? {}) as { kind?: unknown; detail?: unknown; hint?: unknown };
  const words = typeof detail === "string" && detail !== "" ? detail : "the operation failed";
  if (kind === "session") {
    sessionEnded();
    return new ApiFailure("unauthorized", words, 401);
  }
  const outcome = typeof kind === "string" && kind !== "" ? kind : undefined;
  return new ApiFailure("http", words, undefined, undefined, undefined, outcome, typeof hint === "string" && hint !== "" ? hint : undefined);
}

/**
 * A body stream (`POST /api/stream/<op>`, abox.ask_stream): its arguments the request's JSON body;
 * its events read as they come (fetch's body reader: nothing reconnects, so nothing asks again). It ends at the `end`
 * event; an `error` event fails in the operation's words, outcome and next step; a refused request fails as `api.op`'s.
 */
async function stream(name: string, args: object, options: StreamOptions): Promise<void> {
  const { signal } = options;
  const path = `/api/stream/${encodeURIComponent(name)}`;
  if (signal?.aborted) throw cancelledFailure();
  let response: Response;
  try {
    response = await provenFetch(path, {
      method: "POST",
      headers: { Accept: "text/event-stream", "Content-Type": "application/json" },
      body: JSON.stringify(args),
      ...(signal !== undefined ? { signal } : {}),
    });
  } catch {
    if (signal?.aborted) throw cancelledFailure();
    throw new ApiFailure("unreachable", "the web service did not answer");
  }
  if (!response.ok) throw responseFailure(response, await jsonOf(response), true);
  let last: SseEvent | null;
  try {
    last = await readEvents(response.body, options.onEvent);
  } catch {
    last = null;
  }
  if (signal?.aborted) throw cancelledFailure();
  if (last === null) throw new ApiFailure("unreachable", "the box's answer ended early");
  if (last.name === "end") return;
  throw streamFailure(last.data);
}

export const api = {
  session: () => request<SessionView>("GET", "/api/session"),
  login: async (grant: string) => {
    keepSecret((await request<{ ok: true; secret: string }>("POST", "/api/login", { body: { grant }, login: true, session: false })).secret);
  },
  logout: async () => {
    try {
      return await request<{ ok: true }>("POST", "/api/logout", { body: {}, session: false });
    } finally {
      forgetSecret();
    }
  },
  op,
  awaitOp,
  stream,
  health: () => get<HealthView>("/api/health"),
  overview: (days?: number) => get<OverviewView>("/api/overview", { days }),
  runs: (query: RunsQuery) => get<RunsPage>("/api/runs", { ...query }),
  run: (id: string) => get<RunDetail>(runPath(id)),
  trail: (id: string, query: TrailQuery) => get<TrailPage>(`${runPath(id)}/trail`, { ...query }),
  diff: (id: string) => get<DiffView>(`${runPath(id)}/diff`),
  stats: (query: { by?: StatsBy; from?: string; to?: string; repo?: string }) => get<StatsView>("/api/stats", { ...query }),
  search: (query: SearchQuery) => get<SearchPage>("/api/search", { ...query }),
  live: (params: { run?: string; after?: number } = {}) => get<LiveView>("/api/live", params),
  meta: () => get<MetaView>("/api/meta"),
};
