/**
 * GitHub's failures, read in one place: GitHub's message in an answer, the one map of a failed answer
 * (`answerFailure`: the client's, the reads'), the App's kinds read more closely (`classify`), a failed call's words
 * (`detailOf`), and each failure as an event source's or a repo host's (trigger@1's `HostError`).
 */
import { HostError, isHostError } from "../../contracts/trigger@1/types.ts";
import { isObject, messageOf } from "../../lib/text.ts";
import { askedWaitMs } from "./rest.ts";
import { HINTS } from "../auth/hints.ts";

export type AppErrorKind =
  | "key-rejected"
  | "key-unread"
  | "not-installed"
  | "permission-denied"
  | "suspended"
  | "moved"
  | "rate-limited"
  | "unavailable"
  | "bad-request";

/** A failure of the App's: its kind (what `AppTokens` tells apart) and GitHub's detail. */
export class AppError extends Error {
  readonly kind: AppErrorKind;
  readonly detail: string;
  readonly code?: number;
  /** A rate limit's wait in seconds (`retryAfterOf`). */
  readonly retryAfter?: number;

  constructor(kind: AppErrorKind, detail: string, code?: number, retryAfter?: number) {
    super(detail === "" ? kind : `${kind}: ${detail}`);
    this.name = "AppError";
    this.kind = kind;
    this.detail = detail;
    if (code !== undefined) this.code = code;
    if (retryAfter !== undefined) this.retryAfter = retryAfter;
  }
}

/** A failed answer the client read: its text the call's (`GitHub GET /path failed: … (HTTP 403)`), with what GitHub said. */
export class GitHubApiError extends Error {
  readonly status: number;
  /** GitHub's `message` (`bodyMessage`). */
  readonly said: string;
  readonly headers: Headers;

  constructor(message: string, answer: { status: number; text: string; headers: Headers }) {
    super(message);
    this.name = "GitHubApiError";
    this.status = answer.status;
    this.said = bodyMessage(answer.text);
    this.headers = answer.headers;
  }
}

export class GitHubAuthError extends Error {
  /** What the admin reads and does (its token source's `rejectedHint`), when known. */
  readonly hint?: string;

  constructor(message: string, hint?: string) {
    super(message);
    this.name = "GitHubAuthError";
    if (hint !== undefined) this.hint = hint;
  }
}

/** A rejected App key's hint, and GitHub's silence's. */
export const APP_KEY_REJECTED_HINT = HINTS.appKeyRejected;
/** A 401 whose message names the JWT's `iat` or `exp`: the box's clock, not the key. */
export const CLOCK_HINT = HINTS.clock;
const CLOCK_WORDS = /\b(iat|exp)\b/;

/** A 401's hint: the clock's when GitHub's message names `iat` or `exp`, else `hint` (the credential's). */
export function authHint(said: string, hint?: string): string | undefined {
  return CLOCK_WORDS.test(said) ? CLOCK_HINT : hint;
}
export const NO_ANSWER_HINT = "Check the box's network, or see https://www.githubstatus.com for an outage.";
/** Whether a status is GitHub's silence (0: no answer): any other failed one is an answer, with GitHub's words. */
export const isSilence = (status: number): boolean => status === 0 || status === 408 || status >= 500;

/** GitHub's silence as a host's failure, its hint the words and what to check. */
export function noAnswer(message: string, cause?: unknown): HostError {
  return new HostError("transient", message, { ...(cause !== undefined ? { cause } : {}), hint: `${message.replace(/\.$/, "")}. ${NO_ANSWER_HINT}` });
}
export const APP_UNAVAILABLE_HINT = "GitHub App tokens are unavailable because GitHub does not answer. Run sudo abox doctor to see why.";

export function repoProblemText(kind: string, slug: string, appSlug: string | null): string {
  switch (kind) {
    case "not-installed":
      return appSlug
        ? `the GitHub App is not installed on ${slug}: https://github.com/apps/${appSlug}/installations/new`
        : `the GitHub App is not installed on ${slug}`;
    case "suspended":
      return `the GitHub App's installation for ${slug} is suspended`;
    case "permission-denied":
      return `the GitHub App's installation for ${slug} lacks a permission: accept the App's new permissions in the installation's settings`;
    case "moved":
      return `${slug} was renamed or transferred: update the configuration`;
    default:
      return `the GitHub App cannot serve ${slug} (${kind})`;
  }
}

/** The App's key was refused, or does not read: every GitHub call fails until it is fixed. */
export class GitHubAppKeyError extends GitHubAuthError {
  readonly kind: string;

  constructor(kind: string, message: string, said = "") {
    super(message, kind === "key-unread" ? HINTS.appKeyUnread : authHint(said, APP_KEY_REJECTED_HINT));
    this.name = "GitHubAppKeyError";
    this.kind = kind;
  }
}

/** GitHub does not answer the App: asking later can help. */
export class GitHubAppUnavailableError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "GitHubAppUnavailableError";
  }
}

/** A repository the App cannot serve; `retryAfterMs`: how long until it is asked again (its HostError's `retry_after`). */
export class GitHubAppRepoError extends Error {
  readonly kind: string;
  readonly repo: string;
  readonly retryAfterMs?: number;

  constructor(kind: string, repo: string, message: string, retryAfterMs?: number) {
    super(message);
    this.name = "GitHubAppRepoError";
    this.kind = kind;
    this.repo = repo;
    if (retryAfterMs !== undefined) this.retryAfterMs = Math.max(0, retryAfterMs);
  }
}

/** GitHub's answer as JSON (undefined: it does not parse). */
function parsed(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return undefined;
  }
}

/** GitHub's `message` in a parsed answer ("" when it names none). */
const messageIn = (doc: unknown): string => (isObject(doc) && typeof doc.message === "string" ? doc.message : "");

/** GitHub's `message`, its printable ASCII only, 200 characters at most. */
export function bodyMessage(body: string): string {
  return [...messageIn(parsed(body))].filter((c) => c >= " " && c <= "~").join("").slice(0, 200);
}

/** GitHub's words for a rate limit in its message: a 403 that says them is `rate-limited` (`classify`). */
const RATE_LIMIT_WORDS = /rate limit|abuse detection/i;

/** A 403 or 429 that is a rate limit: GitHub's words, or no request left. */
export function isRateAnswer(status: number, said: string, headers: Headers): boolean {
  return status === 429 || (status === 403 && (RATE_LIMIT_WORDS.test(said) || headers.get("x-ratelimit-remaining") === "0"));
}

/**
 * A rate limit's wait in seconds: the wait the answer asks for (rest.ts `askedWaitMs`), else until `x-ratelimit-reset`
 * (UTC epoch seconds), else 60 (a secondary limit). The answer is a rate limit already, so its reset counts even when
 * `x-ratelimit-remaining` is not 0. `askedWaitMs` needs that 0, because a 502 carries the rate headers too.
 */
export function retryAfterOf(headers: Headers, now: number = Date.now()): number {
  const asked = askedWaitMs(headers, now);
  if (asked !== null) return Math.ceil(asked / 1000);
  const reset = headers.get("x-ratelimit-reset")?.trim() ?? "";
  if (/^\d+$/.test(reset)) return Math.max(0, Math.ceil(Number(reset) - now / 1000));
  return 60;
}

/** A refusal's hint: a permission missing (named when GitHub names it), a repository not seen, else the status's own. */
function refusedHint(status: number, said: string, headers: Headers): string | undefined {
  if (/resource not accessible by (integration|personal access token)/i.test(said)) {
    const wanted = (headers.get("x-accepted-github-permissions") ?? "").replace(/[^A-Za-z0-9_=,; -]/g, "").trim().slice(0, 200);
    const which = wanted === "" ? "a permission this call needs" : `GitHub's permission ${wanted}`;
    return `The credential lacks ${which}. Grant it to the token, or accept it in the App's installation settings.`;
  }
  if (status === 404) return "The credential cannot see this repository. It has no access, or the repository does not exist.";
  return REFUSED_HINTS[status];
}

/** The hint of every other refusal: a 403 that names no permission, a 409 and a 422 each say what to check. */
const REFUSED_HINTS: Record<number, string> = {
  403: "GitHub refused the call. The credential may have no access to the repository, or a rule on GitHub forbids the change (a protected branch, for example).",
  409: "GitHub reports a conflict. The repository may be empty, or it changed during the call. Try again later.",
  422: "GitHub refused the request as not valid. A branch, a label or a pull request that it names may be missing, or may exist already.",
};

/** A 301, 307 or 308 on a repository's call: GitHub moved it. */
const MOVED_HINT = "The repository was renamed or transferred on GitHub. Update the box's configuration to its new name.";

/**
 * The one map of a failed answer (the client's, the token's and the App's reads): 401 `auth` (the clock's hint when
 * GitHub names `iat` or `exp`, else `hint`); a rate limit `rate` with `retry_after`; a 301, 307 or 308 `refused` (the
 * repository moved); any other 403, 404, 409 or 422 `refused` with its hint; anything else (5xx, no answer) `transient`.
 */
function answerFailure(
  message: string,
  answer: { status: number; said: string; headers: Headers },
  options: { hint?: string; cause?: unknown } = {},
): HostError {
  const { status, said, headers } = answer;
  const cause = options.cause === undefined ? {} : { cause: options.cause };
  if (status === 401) {
    const hint = authHint(said, options.hint);
    return new HostError("auth", message, { ...cause, ...(hint !== undefined ? { hint } : {}) });
  }
  if (isRateAnswer(status, said, headers)) return new HostError("rate", message, { ...cause, retry_after: retryAfterOf(headers) });
  // a token's call never follows a redirect: a repository renamed or transferred (the App's `moved`)
  if (status === 301 || status === 307 || status === 308) return new HostError("refused", message, { ...cause, hint: MOVED_HINT });
  if (status === 403 || status === 404 || status === 409 || status === 422) {
    const hint = refusedHint(status, said, headers);
    return new HostError("refused", message, { ...cause, ...(hint !== undefined ? { hint } : {}) });
  }
  return new HostError("transient", message, cause);
}

/**
 * A non-2xx answer to the App's call as the App's kind (`notFound`: what a 404 is for that call). The one map
 * (`answerFailure`) decides `auth`, `rate`, `refused` and `transient`; the App's kinds are read from the answer within
 * them: a 403 that names a suspension `suspended`, a 301, 307 or 308 `moved`, an unknown App (GitHub's "Integration not found") the key's.
 */
export function classify(code: number, body: string, notFound?: AppErrorKind, headers: Headers = new Headers()): AppError {
  const message = bodyMessage(body);
  if (/^integration not found$/i.test(message)) return new AppError("key-rejected", message, code);
  if (code === 301 || code === 307 || code === 308) return new AppError("moved", message, code);
  const failure = answerFailure(message, { status: code, said: message, headers });
  switch (failure.kind) {
    case "auth":
      return new AppError("key-rejected", message, code);
    case "rate":
      return new AppError("rate-limited", message, code, failure.retry_after);
    case "refused":
      if (code === 403 && /suspended/i.test(message)) return new AppError("suspended", message, code);
      if (code === 403 || code === 422) return new AppError("permission-denied", message, code);
      if (code === 404 && notFound !== undefined) return new AppError(notFound, message, code);
      // a 404 the call does not expect, a 409: GitHub's trouble, not the App's
      break;
    default:
      break;
  }
  return new AppError("unavailable", message === "" ? `GitHub answered ${code}` : `GitHub answered ${code}: ${message}`, code);
}

/** A failed answer's words: GitHub's `message` (and each error's), then its status, as `Not Found (HTTP 404)`. */
export function detailOf(status: number, text: string): string {
  const doc = parsed(text);
  let said = messageIn(doc);
  if (doc === undefined) {
    said = text.trim().slice(0, 300);
  } else if (isObject(doc) && Array.isArray(doc.errors)) {
    const each = doc.errors
      .map((e: { message?: unknown; code?: unknown }) => (typeof e?.message === "string" ? e.message : typeof e?.code === "string" ? e.code : ""))
      .filter(Boolean);
    if (each.length > 0) said = said ? `${said}: ${each.join("; ")}` : each.join("; ");
  }
  return `${said || "no message"} (HTTP ${status})`;
}

/** A GraphQL answer's errors, their messages joined ("" when it names none). */
function errorsOf(text: string): string {
  const doc = parsed(text);
  return isObject(doc) && Array.isArray(doc.errors)
    ? doc.errors.map((e: { message?: unknown }) => (typeof e?.message === "string" ? e.message : "error")).join("; ")
    : "";
}

/**
 * GraphQL's errors (GitHub answers them with a 200) as a host's failure: `refused` when every error's `type` is
 * `NOT_FOUND` or `FORBIDDEN` (no such thread, or not the credential's), `rate` when GitHub says `RATE_LIMITED`, else
 * `transient`. `unexpected`: the words when GitHub named no error.
 */
export function graphqlFailure(text: string, unexpected: string): HostError {
  const doc = parsed(text);
  const errors: unknown[] = isObject(doc) && Array.isArray(doc.errors) ? doc.errors : [];
  const types = errors.map((e) => (isObject(e) && typeof e.type === "string" ? e.type : ""));
  const said = errorsOf(text);
  const message = `GitHub POST /graphql failed: ${said || unexpected}`;
  if (types.includes("RATE_LIMITED")) return new HostError("rate", message, { retry_after: 60 });
  if (types.length === 0 || !types.every((type) => type === "NOT_FOUND" || type === "FORBIDDEN")) return new HostError("transient", message);
  const hint = types.includes("FORBIDDEN") ? refusedHint(403, said, new Headers()) : undefined;
  return new HostError("refused", message, hint !== undefined ? { hint } : {});
}

/**
 * A failed answer the client kept is the one map's (`answerFailure`), GitHub's own words deciding a rate limit. A
 * rejected token or App key (HTTP 401) is `auth`, its hint the token source's (the hint table's) or the clock's;
 * a repository the App cannot serve `refused`, `retry_after` the App's wait (`REPO_RETRY_MS`); anything else
 * `transient`, the App's unavailability with its hint (`abox doctor`).
 */
export function hostErrorOf(error: unknown): HostError {
  if (isHostError(error)) return error;
  // the same text: the cause's message (util's errorMessage would name the class first)
  const message = messageOf(error);
  if (error instanceof GitHubApiError) return answerFailure(message, error, { cause: error });
  if (error instanceof GitHubAuthError) {
    return new HostError("auth", message, { cause: error, ...(error.hint !== undefined ? { hint: error.hint } : {}) });
  }
  if (error instanceof GitHubAppRepoError) {
    // asked again once the App's wait is over (the core leaves the repository alone until then)
    return new HostError("refused", message, { cause: error, ...(error.retryAfterMs !== undefined ? { retry_after: error.retryAfterMs / 1000 } : {}) });
  }
  if (error instanceof GitHubAppUnavailableError) return new HostError("transient", message, { cause: error, hint: APP_UNAVAILABLE_HINT });
  return new HostError("transient", message, { cause: error });
}

/** A failed read through the client (either mode's) as a repo host's failure: the one map (`answerFailure`). */
export function readFailure(endpoint: string, answer: { status: number; detail: string; text: string; headers: Headers }): HostError {
  return answerFailure(`GitHub GET /${endpoint} failed: ${answer.detail}`, { status: answer.status, said: bodyMessage(answer.text), headers: answer.headers });
}

/** The failure that says nothing about the App (GitHub's silence, its rate limit), as a host's; null for any other. */
export function hostAway(error: AppError): HostError | null {
  if (error.kind === "rate-limited") {
    return new HostError("rate", "GitHub rate-limited the App; try again later", { cause: error, retry_after: error.retryAfter ?? 60 });
  }
  return error.kind === "unavailable" && isSilence(error.code ?? 0) ? noAnswer(error.detail || "no answer from GitHub", error) : null;
}

/** The App's kinds that are one repository's problem: `AppTokens` caches them, `appFailure` refuses them. */
export const REPO_KINDS: readonly string[] = ["not-installed", "suspended", "permission-denied", "moved"];

/**
 * The App's failure as the error its caller throws (the one place its kinds become errors): the key
 * `GitHubAppKeyError` (`auth`, the clock's hint when GitHub names `iat` or `exp`), a rate limit `rate`, GitHub's silence
 * `GitHubAppUnavailableError`, any other kind an `Error` in the App's words. A repository's problem is its caller's.
 */
export function appError(error: AppError): Error {
  const detail = error.detail.slice(0, 200);
  switch (error.kind) {
    case "key-rejected":
      return new GitHubAppKeyError(error.kind, `GitHub rejected the App key (HTTP 401): ${detail}`, detail);
    case "key-unread":
      return new GitHubAppKeyError(error.kind, `the box cannot read its App key: ${detail}`);
    case "rate-limited":
      return new HostError("rate", `GitHub App: rate limit: ${detail}`, { retry_after: error.retryAfter ?? 60 });
    case "unavailable":
      return new GitHubAppUnavailableError(`GitHub App: unavailable${detail ? `: ${detail}` : ""}`);
    default:
      return new Error(`GitHub App: ${error.kind}${detail ? `: ${detail}` : ""}`);
  }
}

/**
 * An App's failure as a repo host's read's: a repository it cannot serve `refused` (`appSlug`: the App's, for the
 * install link), the key and a rate limit as `appError` maps them; anything else `transient`, without the tokens' hint.
 */
export function appFailure(error: unknown, slug: string | null, appSlug: string | null): HostError {
  if (isHostError(error)) return error;
  if (!(error instanceof AppError)) return new HostError("transient", messageOf(error), { cause: error });
  if (REPO_KINDS.includes(error.kind)) {
    return new HostError("refused", slug === null ? `GitHub App: ${error.message}` : repoProblemText(error.kind, slug, appSlug), { cause: error });
  }
  if (error.kind === "key-rejected" || error.kind === "key-unread" || error.kind === "rate-limited") return hostErrorOf(appError(error));
  return new HostError("transient", `GitHub App: ${error.message}`, { cause: error });
}

/** `fn`, its failure a HostError. */
export async function asHost<T>(fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (error) {
    throw hostErrorOf(error);
  }
}

/** GitHub's thread and change ids, `owner/name#N`: the repository and the number, or a refused HostError. */
export function splitRef(ref: string, what: string): { slug: string; number: number } {
  const match = /^([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)#([1-9][0-9]*)$/.exec(ref);
  const number = Number(match?.[2]);
  if (!match?.[1] || !Number.isSafeInteger(number)) {
    throw new HostError("refused", `${what} ${JSON.stringify(ref.slice(0, 200))} is not GitHub's (owner/name#N)`);
  }
  return { slug: match[1], number };
}
