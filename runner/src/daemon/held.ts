/**
 * The credentials a host hands agentd: every password the repo host's `credential` answers (git's, one per network
 * operation; agentd holds no code-host credential of its own). Each is kept out of agentd's log, status
 * and ledger lines (`sink`, the list they redact) and out of what it posts or delivers (`current`, context.ts
 * `credentials`) until it expires and an hour more; one that does not expire (a personal access token) for as long as
 * agentd runs.
 */
import type { Credential, RepoHost } from "../contracts.js";

/** How long a held credential stays redacted after it expires. */
export const HELD_AFTER_EXPIRY_MS = 60 * 60_000;

export class HeldSecrets {
  private readonly sink: string[];
  private readonly now: () => number;
  /** Each held value, and until when (ms since the epoch; Infinity: as long as agentd runs). */
  private readonly until = new Map<string, number>();

  constructor(sink: string[], now: () => number = Date.now) {
    this.sink = sink;
    this.now = now;
  }

  /** `expiresAt`: ms since the epoch, or null when it does not expire. */
  hold(secret: string, expiresAt: number | null): void {
    if (secret === "") return;
    if (!this.until.has(secret)) this.sink.push(secret);
    const until = expiresAt === null || !Number.isFinite(expiresAt) ? Number.POSITIVE_INFINITY : expiresAt + HELD_AFTER_EXPIRY_MS;
    this.until.set(secret, Math.max(this.until.get(secret) ?? 0, until));
    this.prune();
  }

  /** What is held now (an expired one leaves `sink` too). */
  current(): string[] {
    this.prune();
    return [...this.until.keys()];
  }

  private prune(): void {
    const now = this.now();
    for (const [secret, until] of this.until) {
      if (until >= now) continue;
      this.until.delete(secret);
      const index = this.sink.indexOf(secret);
      if (index >= 0) this.sink.splice(index, 1);
    }
  }
}

/** A credential's `expires_at` as ms since the epoch; null when it has none (or none that parses: held for good). */
export function expiryOf(credential: Pick<Credential, "expires_at">): number | null {
  const at = typeof credential.expires_at === "string" ? Date.parse(credential.expires_at) : Number.NaN;
  return Number.isFinite(at) ? at : null;
}

/** What git asks of the repo host, each `credential` answer's password held before git sees it. */
export function holding(host: Pick<RepoHost, "remote" | "credential">, held: HeldSecrets): Pick<RepoHost, "remote" | "credential"> {
  return {
    remote: (query) => host.remote(query),
    credential: async (body) => {
      const answer = await host.credential(body);
      if (typeof answer?.password === "string") held.hold(answer.password, expiryOf(answer));
      return answer;
    },
  };
}
