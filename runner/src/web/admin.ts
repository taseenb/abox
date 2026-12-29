/**
 * The web server's writes go through the admin helper: one connection to `ABOX_ADMIN_SOCKET` (only the web server's
 * account may open it) per operation, one line each way; the only module that opens a socket. Arguments are never
 * logged. Past two seconds an operation answers `202 {id}` and the UI polls; a `cache_s` read is served from its last
 * good answer, to any session.
 */
import { randomBytes } from "node:crypto";
import { connect } from "node:net";

import { errorMessage } from "../util.js";
import { sessionDigest, type Session } from "./auth.js";
import type { OpSpec } from "./ops.js";

export const ANSWER_MAX_BYTES = 1024 * 1024;
const ANSWER_WAIT_MS = 2_000;
export const MAX_IN_FLIGHT = 4;
export const MAX_FINISHED = 64;
/** Streams open at once, counted apart from the operations: abox-admin.socket's MaxConnections holds both. */
export const MAX_STREAMS = 4;
export const MAX_STREAMS_PER_SESSION = 2;
/**
 * The longest line of a stream: an ask's answer event holds the whole answer (64 KiB of text, JSON-escaped) and its
 * proposals (a skill's files in base64), as the CLI's own reader (askcmd's eventLineMax) allows.
 */
export const STREAM_LINE_MAX_BYTES = 1024 * 1024;
/** No line for this long (three beats): the helper is taken for dead. */
const STREAM_QUIET_MS = 45_000;
const KEEP_MS = 10 * 60_000;
const ANSWER_MARGIN_MS = 5_000;

export const OP_ID = /^[0-9a-f]{16}$/;

type ErrorKind = "bad-request" | "refused" | "fresh-login" | "conflict" | "failed" | "bad-cursor" | "cancelled";
const KINDS: ReadonlySet<string> = new Set<ErrorKind>(["bad-request", "refused", "fresh-login", "conflict", "failed", "bad-cursor", "cancelled"]);

export interface HelperRequest {
  v: 1;
  id: string;
  op: string;
  args: unknown;
  /** ask: an answer's proposal's plan or apply (the web's Review, X-Abox-Via: ask); absent otherwise. */
  actor: { session: string; login_at: string; ask?: true };
}

/** A planned change's `conflict` (its plan is stale) also carries the current plan and digest. */
interface HelperError {
  kind: ErrorKind;
  detail: string;
  /** The next step in the web UI's words, when the box gives one (the page reads it, never the detail's words). */
  hint?: string;
  plan?: unknown;
  digest?: string;
  /** An apply that failed only in these extensions: the core applied the configuration. */
  extensions_failed?: string[];
}

export type HelperAnswer = { id: string; ok: true; result?: unknown } | { id: string; ok: false; error: HelperError };

interface OpReply {
  status: number;
  body: unknown;
}

const failed = (id: string, detail: string): HelperAnswer => ({ id, ok: false, error: { kind: "failed", detail } });

export function parseAnswer(line: string, id: string): HelperAnswer {
  let raw: unknown;
  try {
    raw = JSON.parse(line);
  } catch {
    return failed(id, "the admin helper's answer is not JSON");
  }
  if (typeof raw !== "object" || raw === null || Array.isArray(raw)) return failed(id, "the admin helper's answer is not an object");
  const a = raw as Record<string, unknown>;
  // a refusal before the request was read (the caller, a long line) carries no id
  if (a.id !== id && !(a.ok === false && (a.id === "" || a.id === undefined))) return failed(id, "the admin helper answered another request");
  if (a.ok === true) return { id, ok: true, ...(a.result !== undefined ? { result: a.result } : {}) };
  const error = a.error as Record<string, unknown> | undefined;
  if (a.ok === false && typeof error === "object" && error !== null && typeof error.kind === "string" && KINDS.has(error.kind)) {
    const out: HelperError = { kind: error.kind as ErrorKind, detail: typeof error.detail === "string" ? error.detail : "" };
    if (typeof error.hint === "string" && error.hint !== "") out.hint = error.hint;
    const ids = error.extensions_failed;
    if (Array.isArray(ids) && ids.length > 0 && ids.every((x) => typeof x === "string")) out.extensions_failed = ids as string[];
    if (out.kind === "conflict" && typeof error.plan === "object" && error.plan !== null && typeof error.digest === "string") {
      out.plan = error.plan;
      out.digest = error.digest;
    }
    return { id, ok: false, error: out };
  }
  return failed(id, "the admin helper's answer is not one");
}

/** The side is never half-closed (a stream's helper takes the end of its input for its peer gone). */
function dial(socketPath: string, request: HelperRequest): ReturnType<typeof connect> {
  const socket = connect(socketPath);
  socket.on("connect", () => socket.write(`${JSON.stringify(request)}\n`));
  return socket;
}

const unreachable = (id: string, error: NodeJS.ErrnoException): HelperAnswer => failed(id, `the admin helper cannot be reached (${error.code ?? errorMessage(error)})`);

export function askHelper(socketPath: string, request: HelperRequest, timeoutMs: number, maxBytes = ANSWER_MAX_BYTES): Promise<HelperAnswer> {
  return new Promise((resolve) => {
    let settled = false;
    const chunks: Buffer[] = [];
    let size = 0;
    const socket = dial(socketPath, request);
    const finish = (answer: HelperAnswer): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      socket.destroy();
      resolve(answer);
    };
    const timer = setTimeout(() => finish(failed(request.id, "the admin helper did not answer in time")), timeoutMs);
    socket.on("data", (chunk: Buffer) => {
      const at = chunk.indexOf(0x0a);
      const end = at >= 0 ? size + at : -1;
      chunks.push(chunk);
      size += chunk.length;
      if (end >= 0 && end <= maxBytes) finish(parseAnswer(Buffer.concat(chunks, size).subarray(0, end).toString("utf8"), request.id));
      else if (end > maxBytes || size > maxBytes) finish(failed(request.id, "the admin helper's answer is too long"));
    });
    socket.on("end", () => finish(failed(request.id, "the admin helper ended without an answer")));
    socket.on("error", (error: NodeJS.ErrnoException) => finish(unreachable(request.id, error)));
  });
}

interface StreamHandlers {
  onEvent: (event: unknown) => void | Promise<void>;
  onBeat?: () => void | Promise<void>;
  signal?: AbortSignal;
  maxLineBytes?: number;
  timeoutMs?: number;
  quietMs?: number;
}

/** Never rejects: every failure is a `failed` answer. */
export function streamHelper(socketPath: string, request: HelperRequest, handlers: StreamHandlers): Promise<HelperAnswer> {
  const { signal } = handlers;
  const maxBytes = handlers.maxLineBytes ?? STREAM_LINE_MAX_BYTES;
  const closed = (): HelperAnswer => failed(request.id, "the stream was closed");
  if (signal?.aborted) return Promise.resolve(closed());
  return new Promise((resolve) => {
    let settled = false;
    const partial: Buffer[] = [];
    let size = 0;
    const lines: string[] = [];
    let held = false;
    let ended = false;
    const socket = dial(socketPath, request);
    const onAbort = (): void => finish(closed());
    const finish = (answer: HelperAnswer): void => {
      if (settled) return;
      settled = true;
      clearTimeout(life);
      clearTimeout(quiet);
      signal?.removeEventListener("abort", onAbort);
      socket.destroy();
      resolve(answer);
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    const life = handlers.timeoutMs === undefined ? undefined : setTimeout(() => finish(failed(request.id, "the stream outlived its operation")), handlers.timeoutMs);
    let quiet: NodeJS.Timeout | undefined;
    const heard = (): void => {
      clearTimeout(quiet);
      quiet = setTimeout(() => finish(failed(request.id, "the admin helper went silent")), handlers.quietMs ?? STREAM_QUIET_MS);
    };
    heard();
    const take = (line: string): void | Promise<void> => {
      let raw: unknown;
      try {
        raw = JSON.parse(line);
      } catch {
        return finish(failed(request.id, "the admin helper's answer is not JSON"));
      }
      if (typeof raw !== "object" || raw === null || Array.isArray(raw)) return finish(failed(request.id, "the admin helper's answer is not an object"));
      const a = raw as Record<string, unknown>;
      if (Object.hasOwn(a, "ok")) return finish(parseAnswer(line, request.id));
      if (a.id !== request.id) return finish(failed(request.id, "the admin helper answered another request"));
      if (a.beat === true) return handlers.onBeat?.();
      if (Object.hasOwn(a, "event")) return handlers.onEvent(a.event);
      return finish(failed(request.id, "the admin helper's answer is not one"));
    };
    const pump = (): void => {
      while (!held && !settled && lines.length > 0) {
        const wait = take(lines.shift() as string);
        if (wait instanceof Promise) {
          held = true;
          socket.pause();
          // the paused socket reads nothing: the helper's silence is not counted while we hold it
          clearTimeout(quiet);
          wait.then(
            () => {
              held = false;
              if (settled) return;
              heard();
              pump();
            },
            () => finish(closed()),
          );
        }
      }
      if (held || settled) return;
      if (ended) finish(failed(request.id, "the admin helper ended without an answer"));
      else socket.resume();
    };
    socket.on("data", (chunk: Buffer) => {
      heard();
      let from = 0;
      for (let at = chunk.indexOf(0x0a); at >= 0; at = chunk.indexOf(0x0a, from)) {
        const piece = chunk.subarray(from, at);
        if (size + piece.length > maxBytes) return finish(failed(request.id, "the admin helper's answer is too long"));
        partial.push(piece);
        lines.push(Buffer.concat(partial, size + piece.length).toString("utf8"));
        partial.length = 0;
        size = 0;
        from = at + 1;
      }
      const rest = chunk.subarray(from);
      if (size + rest.length > maxBytes) return finish(failed(request.id, "the admin helper's answer is too long"));
      if (rest.length > 0) {
        partial.push(rest);
        size += rest.length;
      }
      pump();
    });
    socket.on("end", () => {
      ended = true;
      pump();
    });
    socket.on("error", (error: NodeJS.ErrnoException) => finish(unreachable(request.id, error)));
  });
}

export function replyOf(answer: HelperAnswer): OpReply {
  if (answer.ok) return { status: 200, body: { id: answer.id, ok: true, result: answer.result ?? null } };
  const { kind, detail, hint, plan, digest, extensions_failed } = answer.error;
  if (kind === "fresh-login") return { status: 403, body: { id: answer.id, error: "fresh_login", detail } };
  const status = kind === "bad-request" || kind === "bad-cursor" ? 400 : kind === "refused" ? 403 : kind === "conflict" || kind === "cancelled" ? 409 : 502;
  return { status, body: { id: answer.id, error: detail || kind, kind, ...(hint !== undefined ? { hint } : {}), ...(plan !== undefined ? { plan, digest } : {}), ...(extensions_failed !== undefined ? { extensions_failed } : {}) } };
}

interface Entry {
  owner: string;
  answer: HelperAnswer | null;
  ended: number | null;
}

interface OperationsOptions {
  socketPath: string;
  log: (event: Record<string, unknown>) => void;
  now?: () => number;
  answerWaitMs?: number;
}

export class Operations {
  private readonly options: OperationsOptions;
  private readonly entries = new Map<string, Entry>();
  private readonly kept = new Map<string, { answer: HelperAnswer; at: number }>();
  private readonly now: () => number;

  constructor(options: OperationsOptions) {
    this.options = options;
    this.now = options.now ?? Date.now;
  }

  inFlight(): number {
    return [...this.entries.values()].filter((entry) => entry.answer === null).length;
  }

  private prune(): void {
    const at = this.now();
    const ended: Array<[string, number]> = [];
    for (const [id, entry] of this.entries) {
      if (entry.ended === null) continue;
      if (at - entry.ended > KEEP_MS) this.entries.delete(id);
      else ended.push([id, entry.ended]);
    }
    if (ended.length <= MAX_FINISHED) return;
    ended.sort((a, b) => a[1] - b[1]);
    for (const [id] of ended.slice(0, ended.length - MAX_FINISHED)) this.entries.delete(id);
  }

  /** `transform` replaces an answer as it arrives, before anyone reads it (a hand-off's begin); `ask` marks an answer's proposal. */
  async run(op: string, spec: OpSpec, args: unknown, token: string, session: Session, transform?: (answer: HelperAnswer) => HelperAnswer, ask = false): Promise<OpReply> {
    return this.runAs(op, spec, args, sessionDigest(token), session.loginAt, transform, ask);
  }

  async runAs(op: string, spec: OpSpec, args: unknown, owner: string, loginAt: number, transform?: (answer: HelperAnswer) => HelperAnswer, ask = false): Promise<OpReply> {
    this.prune();
    const cacheKey = spec.cache_s !== undefined && spec.cache_s > 0 && !spec.write ? `${op}\n${JSON.stringify(args ?? null)}` : null;
    if (cacheKey !== null) {
      const kept = this.kept.get(cacheKey);
      if (kept !== undefined && this.now() - kept.at < (spec.cache_s ?? 0) * 1000) return replyOf(kept.answer);
      this.kept.delete(cacheKey);
    }
    if (this.inFlight() >= MAX_IN_FLIGHT) return { status: 429, body: { error: "too many operations in flight; try again shortly" } };
    const id = randomBytes(8).toString("hex");
    const actor: HelperRequest["actor"] = { session: owner, login_at: new Date(loginAt).toISOString(), ...(ask ? { ask: true as const } : {}) };
    const request: HelperRequest = { v: 1, id, op, args, actor };
    const entry: Entry = { owner, answer: null, ended: null };
    this.entries.set(id, entry);
    this.options.log({ level: "info", msg: "operation", op, id, session: owner });
    const limit = spec.answer_max_bytes ?? ANSWER_MAX_BYTES;
    const asked = askHelper(this.options.socketPath, request, spec.timeout_s * 1000 + ANSWER_MARGIN_MS, limit).then((raw) => {
      const answer = transform === undefined ? raw : transform(raw);
      entry.answer = answer;
      entry.ended = this.now();
      this.prune();
      if (cacheKey !== null && answer.ok) this.kept.set(cacheKey, { answer, at: entry.ended });
      if (!answer.ok) this.options.log({ level: "warn", msg: "operation refused or failed", op, id, kind: answer.error.kind, detail: answer.error.detail });
      return answer;
    });
    let timer: NodeJS.Timeout | undefined;
    const waited = new Promise<null>((resolve) => {
      timer = setTimeout(() => resolve(null), this.options.answerWaitMs ?? ANSWER_WAIT_MS);
    });
    const answer = await Promise.race([asked, waited]);
    clearTimeout(timer);
    return answer ? replyOf(answer) : { status: 202, body: { id, state: "running", timeout_s: spec.timeout_s } };
  }

  async stream(op: string, spec: OpSpec, args: unknown, owner: string, loginAt: number, handlers: StreamHandlers): Promise<HelperAnswer> {
    const id = randomBytes(8).toString("hex");
    const request: HelperRequest = { v: 1, id, op, args, actor: { session: owner, login_at: new Date(loginAt).toISOString() } };
    this.options.log({ level: "info", msg: "stream", op, id, session: owner });
    const answer = await streamHelper(this.options.socketPath, request, { ...handlers, timeoutMs: spec.timeout_s * 1000 + ANSWER_MARGIN_MS });
    const end = answer.ok ? endOf(answer.result) : handlers.signal?.aborted ? "closed" : answer.error.kind;
    if (answer.ok || handlers.signal?.aborted) this.options.log({ level: "info", msg: "stream ended", op, id, end });
    else this.options.log({ level: "warn", msg: "stream ended", op, id, end, detail: answer.error.detail });
    return answer;
  }

  poll(id: string, token: string): OpReply | null {
    this.prune();
    const entry = this.entries.get(id);
    if (!entry || entry.owner !== sessionDigest(token)) return null;
    if (entry.answer === null) return { status: 200, body: { id, state: "running" } };
    const reply = replyOf(entry.answer);
    return { status: 200, body: { id, state: "done", status: reply.status, answer: reply.body } };
  }
}

export function endOf(result: unknown): string {
  const end = typeof result === "object" && result !== null ? (result as { end?: unknown }).end : undefined;
  return typeof end === "string" && /^[a-z]{1,32}$/.test(end) ? end : "done";
}
