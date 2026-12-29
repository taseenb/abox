/**
 * GitHub's governor: the rate limit's last word (`x-ratelimit-remaining`, `x-ratelimit-reset`) and the
 * requests made since its last reset. When the requests expected before the reset at the current rate pass half of
 * what remains, the source's `items` answers `next_ms`: twice the interval it saw between its last two asks, 15 s at
 * least, until the reset at most. A 304 counts for the rate, not against the limit (GitHub does not count it: its
 * `x-ratelimit-remaining` stands). `retry-after` and the back-off are the core's.
 */
export const GOVERNOR_FLOOR_MS = 15_000;

/** A header's whole number, null when absent or not one. */
function whole(headers: Headers, name: string): number | null {
  const value = headers.get(name)?.trim() ?? "";
  return /^\d+$/.test(value) ? Number(value) : null;
}

export class Governor {
  private remaining: number | null = null;
  /** The window's reset (ms since the epoch) and when its first request was seen. */
  private resetAt: number | null = null;
  private since: number | null = null;
  /** The requests since the reset last moved: the pace. */
  private made = 0;
  private readonly now: () => number;

  constructor(now: () => number = Date.now) {
    this.now = now;
  }

  /** One answer GitHub gave (any status): its rate headers, when it has them. */
  saw(headers: Headers): void {
    // the REST API's own limit (GraphQL's and search's are others)
    const resource = headers.get("x-ratelimit-resource")?.trim();
    if (resource !== undefined && resource !== "" && resource !== "core") return;
    const now = this.now();
    const reset = whole(headers, "x-ratelimit-reset");
    const remaining = whole(headers, "x-ratelimit-remaining");
    if (reset !== null && reset * 1000 !== this.resetAt) {
      // the reset moved: the pace counts from here
      this.resetAt = reset * 1000;
      this.since = now;
      this.made = 0;
    }
    this.since ??= now;
    this.made += 1;
    if (remaining !== null) this.remaining = remaining;
  }

  /** Whether the requests expected before the reset, at the rate since the window began, pass half of what remains. */
  pressed(): boolean {
    const now = this.now();
    if (this.remaining === null || this.resetAt === null || this.since === null) return false;
    const left = this.resetAt - now;
    if (left <= 0) return false;
    // a minute of rate at least: a window's first requests are no rate yet
    const elapsed = Math.max(60_000, now - this.since);
    return (this.made / elapsed) * left > this.remaining / 2;
  }

  /** The source's floor after an ask `interval` ms after the one before (none: the first); null when not pressed. */
  nextMs(interval: number | null): number | null {
    if (interval === null || !this.pressed() || this.resetAt === null) return null;
    const until = Math.max(0, this.resetAt - this.now());
    return Math.round(Math.min(Math.max(2 * interval, GOVERNOR_FLOOR_MS), until));
  }
}

/** The window an answer counts against when its credential names none: a personal access token's single one. */
export const TOKEN_WINDOW = "token";

/**
 * One window per credential: each App installation has its own rate limit (`installation:ID`,
 * auth/app-tokens.ts `window`), a token one (`TOKEN_WINDOW`). The client says which window each answer belongs to;
 * `nextMs` is the largest that a window asked needs (the windows of the repositories `items` polled), each window's
 * rules `Governor`'s.
 */
export class Governors {
  private readonly windows = new Map<string, Governor>();
  private readonly now: () => number;

  constructor(now: () => number = Date.now) {
    this.now = now;
  }

  saw(headers: Headers, window: string = TOKEN_WINDOW): void {
    let governor = this.windows.get(window);
    if (governor === undefined) {
      governor = new Governor(this.now);
      this.windows.set(window, governor);
    }
    governor.saw(headers);
  }

  /** The largest floor the windows ask after an ask `interval` ms after the one before; null when none is pressed. */
  nextMs(interval: number | null, windows: Iterable<string>): number | null {
    let next: number | null = null;
    for (const window of new Set(windows)) {
      const asked = this.windows.get(window)?.nextMs(interval) ?? null;
      if (asked !== null && (next === null || asked > next)) next = asked;
    }
    return next;
  }
}
