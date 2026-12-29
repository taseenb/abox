/**
 * The providers' cooldowns, one window per provider id: a HostError of kind `auth` or `rate` stops what reads that
 * provider for a while (other kinds are the caller's); each deferred step is logged once per cooldown. A rejected
 * credential's status text is the error's `hint`, as the host says it.
 *
 * Whose window: the provider whose client built the HostError (`providerOf`); git's own is the repo host's. The repo
 * host's window stops everything; another source's stops only that source's pass, its runs' starts and deliveries and
 * admin retries (`sourceWaits`). A provider serving both contracts under one id is the repo host's.
 */
import { type HostError, isHostError } from "../contracts.js";
import { providerOf } from "../contracts-http.js";
import { errorMessage } from "../util.js";
import type { StatusDoc } from "../status-types.js";
import type { Deps } from "./deps.js";

/** Shown while a host rejects its credential and its error says nothing the admin can do (no `hint`). */
export const CREDENTIAL_REJECTED = "a host rejected its credential: sudo abox doctor";

/** A repo host that is away (its silence with a hint, its rate limit), which says nothing of the box's credential. */
export const hostIsAway = (error: unknown): error is HostError =>
  isHostError(error) && (error.kind === "rate" || (error.kind === "transient" && error.hint !== undefined));

/** status.json's words for a failure at the start: a host's hint (what the admin does), else `message`. */
export function failureStatus(error: unknown, message: string): Pick<StatusDoc, "error" | "host_away"> {
  return { error: (isHostError(error) ? error.hint : undefined) ?? message, ...(hostIsAway(error) ? { host_away: true as const } : {}) };
}

interface Window {
  until: number;
  attempts: number;
  scope: string | null;
  /** Set while the provider rejects its credential (HTTP 401): the cooldown is then an auth back-off, not a rate limit. */
  authError: string | null;
}

const NO_WINDOW: Readonly<Window> = { until: 0, attempts: 0, scope: null, authError: null };

export class Backoff {
  private readonly deps: () => Deps;

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  private readonly windows = new Map<string, Window>();

  private readonly deferred = new Map<string, number>();

  /** The repo host's provider id ("" while none is bound): the window of every failure no other provider's client built. */
  hostProvider(): string {
    return this.d.bound().host ?? "";
  }

  private window(provider: string): Window {
    let window = this.windows.get(provider);
    if (!window) {
      window = { until: 0, attempts: 0, scope: null, authError: null };
      this.windows.set(provider, window);
    }
    return window;
  }

  private isHost(provider: string): boolean {
    return provider === this.hostProvider();
  }

  /** `provider`'s window as it stands (none yet: no cooldown, no attempt, no rejected credential). */
  of(provider: string): Readonly<Window> {
    return this.windows.get(provider) ?? NO_WINDOW;
  }

  /** `provider`'s window is active; with no argument, the repo host's. */
  rateLimitActive(provider: string = this.hostProvider()): boolean {
    return (this.windows.get(provider)?.until ?? 0) > this.d.now();
  }

  /** A source's pass, and its runs' gates, wait while its own window or the repo host's is active. */
  sourceWaits(source: string): boolean {
    return this.rateLimitActive(source) || this.rateLimitActive();
  }

  /** Until when `source`'s work waits: the later of its window and the repo host's. */
  waitsUntil(source: string): number {
    return Math.max(this.of(source).until, this.of(this.hostProvider()).until);
  }

  /** `provider`'s state for status.json: `error` while its credential is refused, `rate-limited` in a back-off, else `ok`. */
  stateOf(provider: string): "ok" | "error" | "rate-limited" {
    const window = this.windows.get(provider);
    if (window?.authError != null) return "error";
    return this.rateLimitActive(provider) ? "rate-limited" : "ok";
  }

  /** While `provider` rejects its credential: what the admin does (the error's `hint`, else `CREDENTIAL_REJECTED`). */
  hintOf(provider: string): string | null {
    return this.windows.get(provider)?.authError ?? null;
  }

  /**
   * True when the failure backs off (`auth`, `rate`); `scope` is status.json's `rate_limit_scope`. The error's kind alone
   * decides, never its text: a tool's, a harness's or a repository's words must not stop the box.
   */
  noteHostFailure(scope: string, error: unknown): boolean {
    if (!isHostError(error) || (error.kind !== "auth" && error.kind !== "rate")) return false;
    const provider = providerOf(error) ?? this.hostProvider();
    const window = this.window(provider);
    if (error.kind === "auth") return this.noteAuthFailure(provider, window, error, scope);
    // "Slow down" proves the provider accepted the credential: it ends a rejected-credential state.
    if (window.authError !== null) {
      this.clearAuthError(provider, window);
      window.until = 0;
    }
    return this.noteRateLimit(provider, window, error, scope);
  }

  /** The provider answered 401: back off what reads it, log once per change. A run in flight is never blocked. */
  private noteAuthFailure(provider: string, window: Window, error: HostError, scope: string): boolean {
    window.until = this.d.now() + this.d.tuning.authBackoffMs;
    window.scope = scope;
    if (window.authError === null) {
      window.authError = error.hint ?? CREDENTIAL_REJECTED;
      this.d.log({
        level: "error",
        msg: this.isHost(provider)
          ? "the repo host rejected its credential; its work pauses until it is rotated"
          : "an event source rejected its credential; its pass pauses until it is rotated",
        provider,
        scope,
        retry_after_ms: this.d.tuning.authBackoffMs,
        error: errorMessage(error.cause ?? error),
      });
    }
    return true;
  }

  /** The back-off `source`'s work waits on: the repo host's while active, else the source's own. */
  backoffName(source: string): string {
    const provider = this.rateLimitActive() ? this.hostProvider() : source;
    const auth = this.of(provider).authError !== null;
    if (this.isHost(provider)) return auth ? "the rejected-token back-off" : "the repo host's rate-limit backoff";
    return auth ? `source ${provider}'s rejected-token back-off` : `source ${provider}'s rate-limit backoff`;
  }

  /** A step of `source`'s work deferred by its back-off (`backoffName`): said once per step, source and window. */
  deferLog(what: string, source: string, fields: Record<string, unknown>): void {
    const until = this.waitsUntil(source);
    if (!this.firstFor(`${what}:${source}`, until)) return;
    this.d.log({
      level: "info",
      msg: `${what} deferred by ${this.backoffName(source)}`,
      until: new Date(until).toISOString(),
      ...fields,
    });
  }

  /** Discovery skipped while the repo host rate limits (a rejected credential says so itself): said once per window. */
  discoveryDeferred(): void {
    const host = this.of(this.hostProvider());
    if (host.authError !== null || !this.firstFor("discovery", host.until)) return;
    this.d.log({
      level: "info",
      msg: "the repo host rate limited; skipping discovery until the backoff expires",
      until: new Date(host.until).toISOString(),
      attempt: host.attempts,
      scope: host.scope,
    });
  }

  /** True the first time `key` is met in the window ending at `until`. */
  private firstFor(key: string, until: number): boolean {
    if (this.deferred.get(key) === until) return false;
    this.deferred.set(key, until);
    return true;
  }

  /** A source's pass skipped while its own window is active (the repo host's says so itself): said once per window. */
  sourceDeferred(source: string): void {
    const until = this.of(source).until;
    if (!this.firstFor(`source ${source}`, until)) return;
    this.d.log({ level: "info", msg: "an event source's pass waits for its back-off", provider: source, until: new Date(until).toISOString() });
  }

  /** Discovery went through: a back-off that expired ends, each provider's. */
  hostAnswered(): void {
    for (const [provider, window] of this.windows) {
      if (this.rateLimitActive(provider)) continue;
      window.until = 0;
      window.attempts = 0;
      window.scope = null;
      this.clearAuthError(provider, window);
    }
  }

  private clearAuthError(provider: string, window: Window): void {
    if (window.authError === null) return;
    window.authError = null;
    this.d.log(
      this.isHost(provider)
        ? { level: "info", msg: "the repo host accepted its credential again; its work resumes", provider }
        : { level: "info", msg: "an event source accepted its credential again; its pass resumes", provider },
    );
  }

  /** The error's `retry_after`, else doubling per consecutive hit; capped. An active run is never blocked by it. */
  private noteRateLimit(provider: string, window: Window, error: HostError, scope: string): boolean {
    // One cooldown per failure window: several calls can fail in one pass.
    if (this.rateLimitActive(provider)) {
      window.scope = scope;
      return true;
    }
    window.attempts += 1;
    const factor = 2 ** Math.min(window.attempts - 1, 20);
    const delay = Math.min(this.d.tuning.rateLimitMaxMs, error.retry_after !== undefined ? error.retry_after * 1000 : this.d.tuning.rateLimitBaseMs * factor);
    window.until = this.d.now() + delay;
    window.scope = scope;
    this.d.log({
      level: "warn",
      msg: this.isHost(provider) ? "the repo host rate limited; backing off discovery" : "an event source rate limited; backing off its pass",
      provider,
      scope,
      attempt: window.attempts,
      retry_after_ms: delay,
      until: new Date(window.until).toISOString(),
      error: errorMessage(error.cause ?? error),
    });
    return true;
  }
}
