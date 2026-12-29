/**
 * The one HTTP layer: every call to GitHub's API goes through `rest`. It sets GitHub's headers, never follows a
 * redirect, caps the body, and answers what came back as data (it never throws). A bearer (or a basic credential) goes
 * only in the Authorization header, never in a log, an error or a file.
 */

export const DEFAULT_API = "https://api.github.com";

const API_HEADERS: Readonly<Record<string, string>> = {
  Accept: "application/vnd.github+json",
  "X-GitHub-Api-Version": "2022-11-28",
};

const USER_AGENT = "abox-github";

/** The largest body read by default; a larger one is cut (`text` null). */
const REST_MAX_BYTES = 32 * 1024 * 1024;

/** How a call reaches GitHub: Node's `fetch` by default; the tests' fake answers in process. */
export type Fetch = (url: string, init: RequestInit) => Promise<Response>;

interface RestRequest {
  url: string;
  method?: "GET" | "POST" | "PATCH" | "DELETE";
  /** The token or JWT for the Authorization header. */
  bearer?: string;
  /** Basic authentication, as git sends a credential (the access read's push check): never with `bearer`. */
  basic?: { username: string; password: string };
  /** Sent as JSON. */
  body?: unknown;
  /** Replaces the default media type. */
  accept?: string;
  /** The ETag of the answer last seen: a 304 says it still stands. */
  ifNoneMatch?: string;
  timeoutMs: number;
}

/** The longest wait inside one call. An answer that asks for longer ends the call; its caller fails it `rate`. */
export const MAX_WAIT_MS = 5_000;

/** Which failures are asked again, how often, and how long to wait between. */
export interface RetryPolicy {
  /** How many times a call is asked again at most. */
  retries: number;
  /** The statuses asked again; a timeout and an unresolved name are too. */
  statuses: ReadonlySet<number>;
  /** The first wait; each next one is twice as long. The wait an answer asks for replaces it (`MAX_WAIT_MS` at most). */
  delayMs: number;
  sleep: (ms: number) => Promise<void>;
}

interface RestOptions {
  fetch?: Fetch;
  /** The body's cap in bytes (`REST_MAX_BYTES` by default). */
  maxBytes?: number;
  retry?: RetryPolicy;
}

/** Why no answer came: the timeout, a name not resolved, anything else (`error`). */
type NoAnswer = "timed out" | "unresolved" | "other";

/** What came back: GitHub's answer (`text` null when it was cut at the cap), or no answer and why. */
type RestAnswer =
  | { answered: true; status: number; headers: Headers; text: string | null }
  | { answered: false; why: NoAnswer; error: unknown };

/** The body's text, at most `max` bytes (null: it was longer). */
async function bodyOf(res: Response, max: number): Promise<string | null> {
  if (!res.body) return "";
  const reader = res.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.length;
    if (size > max) {
      await reader.cancel();
      return null;
    }
    chunks.push(value);
  }
  return Buffer.concat(chunks).toString("utf8");
}

function whyOf(error: unknown): NoAnswer {
  if (error instanceof Error && (error.name === "TimeoutError" || error.name === "AbortError")) return "timed out";
  return /ENOTFOUND|EAI_AGAIN/.test(String((error as { cause?: unknown })?.cause ?? "")) ? "unresolved" : "other";
}

async function once(request: RestRequest, send: Fetch, max: number): Promise<RestAnswer> {
  const headers: Record<string, string> = {
    ...API_HEADERS,
    ...(request.accept !== undefined ? { Accept: request.accept } : {}),
    "User-Agent": USER_AGENT,
  };
  if (request.bearer !== undefined) headers.Authorization = `Bearer ${request.bearer}`;
  else if (request.basic !== undefined) {
    headers.Authorization = `Basic ${Buffer.from(`${request.basic.username}:${request.basic.password}`).toString("base64")}`;
  }
  if (request.body !== undefined) headers["Content-Type"] = "application/json";
  if (request.ifNoneMatch !== undefined) headers["If-None-Match"] = request.ifNoneMatch;
  try {
    const res = await send(request.url, {
      method: request.method ?? "GET",
      headers,
      ...(request.body !== undefined ? { body: JSON.stringify(request.body) } : {}),
      // a request with a key never follows a redirect: a 3xx is the answer
      redirect: "manual",
      signal: AbortSignal.timeout(request.timeoutMs),
    });
    return { answered: true, status: res.status, headers: res.headers, text: await bodyOf(res, max) };
  } catch (error) {
    return { answered: false, why: whyOf(error), error };
  }
}

/**
 * The wait an answer asks for, in ms: its `retry-after` (seconds or a date), else, when the rate limit is spent, until
 * `x-ratelimit-reset`; null when it asks for none.
 */
export function askedWaitMs(headers: Headers, now: number = Date.now()): number | null {
  const after = headers.get("retry-after")?.trim() ?? "";
  if (/^\d+$/.test(after)) return Number(after) * 1000;
  const at = after === "" ? Number.NaN : Date.parse(after);
  if (Number.isFinite(at)) return Math.max(0, at - now);
  const reset = headers.get("x-ratelimit-reset")?.trim() ?? "";
  if (headers.get("x-ratelimit-remaining")?.trim() === "0" && /^\d+$/.test(reset)) return Math.max(0, Number(reset) * 1000 - now);
  return null;
}

/**
 * One call to GitHub, asked again as `options.retry` says; what came back, as data. A wait is `MAX_WAIT_MS` at most:
 * an answer that asks for longer, and a 429 that names no wait, is answered at once, unslept.
 */
export async function rest(request: RestRequest, options: RestOptions = {}): Promise<RestAnswer> {
  const send = options.fetch ?? ((url, init) => fetch(url, init));
  const max = options.maxBytes ?? REST_MAX_BYTES;
  const retry = options.retry;
  let delay = retry?.delayMs ?? 0;
  for (let attempt = 0; ; attempt += 1) {
    const answer = await once(request, send, max);
    if (retry === undefined || attempt >= retry.retries) return answer;
    if (!answer.answered) {
      if (answer.why === "other") return answer;
      await retry.sleep(delay);
    } else if (retry.statuses.has(answer.status)) {
      const asked = askedWaitMs(answer.headers);
      if (asked !== null && asked > MAX_WAIT_MS) return answer;
      // a rate limit that names no wait lasts a minute or more
      if (asked === null && answer.status === 429) return answer;
      await retry.sleep(asked !== null && asked > 0 ? asked : Math.min(delay, MAX_WAIT_MS));
    } else {
      return answer;
    }
    delay *= 2;
  }
}
