// What the extension's log and error answers never hold: the credentials it was given and tokens it minted (each exact
// value of 8+ characters), and anything shaped like a GitHub token, a JWT or a private key.

const REDACTED = "[REDACTED]";

/** An hour past its expiry a minted token is no use: it is let go (the shapes still catch one). */
const KEEP_AFTER_EXPIRY_MS = 60 * 60_000;

const SHAPES: readonly RegExp[] = [
  // a personal access token (classic, fine-grained), an OAuth, user, refresh or installation token (ghs_ APPID_JWT too)
  /\bgh[pousr]_[A-Za-z0-9_.-]{16,}/g,
  /\bgithub_pat_[A-Za-z0-9_]{22,}/g,
  // a JSON web token (the App's, signed with its key)
  /\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}/g,
  // a PEM private key, its whole block (to the text's end when cut)
  /-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)/g,
];

export class Redactor {
  private readonly now: () => number;
  /** Each value held, and when it may go (Infinity: for as long as the service runs). */
  private readonly held = new Map<string, number>();

  constructor(now: () => number = Date.now) {
    this.now = now;
  }

  /** `value` stays out of what is written until an hour past `expiresAt` (ms since the epoch), or for good. */
  hold(value: string | null | undefined, expiresAt?: number): void {
    const now = this.now();
    for (const [held, until] of this.held) if (until < now) this.held.delete(held);
    if (!value || value.length < 8) return;
    const until = expiresAt === undefined ? Number.POSITIVE_INFINITY : expiresAt + KEEP_AFTER_EXPIRY_MS;
    this.held.set(value, Math.max(until, this.held.get(value) ?? until));
  }

  redact(text: string): string {
    let out = text;
    // the longest first: a value that holds another is masked whole
    for (const value of [...this.held.keys()].sort((a, b) => b.length - a.length)) out = out.split(value).join(REDACTED);
    for (const shape of SHAPES) out = out.replace(shape, REDACTED);
    return out;
  }
}
