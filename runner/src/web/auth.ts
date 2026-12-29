import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import type { OwnDir } from "../observe/own.js";
import { errorMessage } from "../util.js";

/**
 * Login by a one-time link: `sudo abox web` mints a grant, a file named by the SHA-256 of a random token in a
 * root-owned directory the service cannot write; the browser trades the token for an 8-hour session once.
 *
 * Grant file format, a contract with `abox web` (`cli/internal/cmds/webcmd/onbox.go` writes it):
 *   /etc/abox/web/grants/<64 lowercase hex: sha256 of the token as the user holds it>
 *   {"exp": <unix seconds, an integer: mint time + 300>, "at": "<ISO-8601 UTC mint time>", "by": "<login name>"}
 *
 * A used grant is recorded in `consumed.json`. The server never says whether a grant was expired, used or unknown, and
 * stops answering after five failures in a minute.
 *
 * A browser sends a cookie to every port of a host, so the cookie alone is no session. The login's answer also gives the
 * page a secret, once. The page never sends it: each request carries a proof made with it (`X-Abox-Proof`), which works
 * for that request alone, and once.
 */

export const GRANT_TTL_SECONDS = 300;
export const SESSION_SECONDS = 8 * 60 * 60;
export const FRESH_LOGIN_SECONDS = 10 * 60;
export const MAX_FAILURES = 5;
export const FAILURE_WINDOW_MS = 60_000;
const CONSUMED_KEEP_SECONDS = 3600;
const SESSIONS_MAX = 64;
const CONSUMED_FILE = "consumed.json";
const TOKEN_SHAPE = /^[A-Za-z0-9_-]{20,200}$/;
const HASH_SHAPE = /^[0-9a-f]{64}$/;
const GRANT_FILE_MAX_BYTES = 4096;

type LoginResult =
  | { ok: true; session: string; secret: string; maxAgeSeconds: number }
  | { ok: false; status: 401 }
  | { ok: false; status: 429; retryAfterSeconds: number }
  | { ok: false; status: 500 };

interface AuthOptions {
  grantsDir: string;
  own: OwnDir;
  now?: () => number;
  log?: (event: Record<string, unknown>) => void;
}

export const hashToken = (token: string): string => createHash("sha256").update(token).digest("hex");

export interface Session {
  expires: number;
  secret: string;
  /** The nonces of the proofs that it took. */
  used: Set<string>;
  loginAt: number;
}

/** What the server acts on in a request. The page signs the same (web/src/lib/proof.ts). */
interface Asked {
  method: string;
  /** A hand-off comes back to it. */
  host: string;
  /** The path with its query, as the request line has it. */
  target: string;
  /** `X-Abox-Page` and `X-Abox-Via`, "" without. */
  page: string;
  via: string;
  body: string;
}

const PROOF = /^([A-Za-z0-9_-]{22})\.([A-Za-z0-9_-]{43})$/;

/** `NONCE.MAC`. The body comes last: of the parts, only it can hold a line break. */
export function proofOf(secret: string, nonce: string, asked: Asked): string {
  const text = [asked.method, asked.host, asked.target, nonce, asked.page, asked.via, asked.body].join("\n");
  return `${nonce}.${createHmac("sha256", secret).update(text).digest("base64url")}`;
}

/** Whether `proof` is the session's for this request; `used` for one that was taken before. */
export function checkProof(session: Session, proof: string | string[] | undefined, asked: Asked): "ok" | "wrong" | "used" {
  const nonce = typeof proof === "string" ? PROOF.exec(proof)?.[1] : undefined;
  if (nonce === undefined || !timingSafeEqual(Buffer.from(proof as string), Buffer.from(proofOf(session.secret, nonce, asked)))) return "wrong";
  if (session.used.has(nonce)) return "used";
  session.used.add(nonce);
  return "ok";
}

function isFresh(session: Session, now: number): boolean {
  return now - session.loginAt <= FRESH_LOGIN_SECONDS * 1000;
}

export function sessionDigest(token: string): string {
  return hashToken(`abox-web-session:${token}`).slice(0, 8);
}

export class Auth {
  private readonly options: AuthOptions;
  private readonly now: () => number;
  private readonly sessions = new Map<string, Session>();
  private failures: number[] = [];
  private consumed = new Map<string, number>();

  constructor(options: AuthOptions) {
    this.options = options;
    this.now = options.now ?? Date.now;
    this.loadConsumed();
  }

  private loadConsumed(): void {
    try {
      const parsed: unknown = JSON.parse(readFileSync(this.options.own.path(CONSUMED_FILE), "utf8"));
      if (typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)) {
        for (const [hash, exp] of Object.entries(parsed)) if (HASH_SHAPE.test(hash) && typeof exp === "number") this.consumed.set(hash, exp);
      }
    } catch (error) {
      // A file that cannot be read or parsed is worth a journal line: the grants it listed (five minutes of life) could
      // be used again.
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") this.options.log?.({ level: "warn", msg: "could not read the list of used grants", error: errorMessage(error) });
    }
  }

  private expiryOf(hash: string): number | null {
    let names: string[];
    try {
      names = readdirSync(this.options.grantsDir);
    } catch {
      return null;
    }
    const wanted = Buffer.from(hash);
    let found: string | null = null;
    for (const name of names) {
      if (name.length === hash.length && timingSafeEqual(Buffer.from(name), wanted)) found = name;
    }
    if (found === null) return null;
    try {
      const file = join(this.options.grantsDir, found);
      if (statSync(file).size > GRANT_FILE_MAX_BYTES) return null;
      const parsed = JSON.parse(readFileSync(file, "utf8")) as { exp?: unknown };
      return typeof parsed.exp === "number" && Number.isFinite(parsed.exp) ? parsed.exp : null;
    } catch {
      return null;
    }
  }

  private pruneSessions(at: number): void {
    for (const [token, session] of this.sessions) if (session.expires <= at) this.sessions.delete(token);
    while (this.sessions.size >= SESSIONS_MAX) {
      const oldest = this.sessions.keys().next().value as string;
      this.sessions.delete(oldest);
    }
  }

  login(token: unknown): LoginResult {
    const at = this.now();
    this.failures = this.failures.filter((t) => at - t < FAILURE_WINDOW_MS);
    if (this.failures.length >= MAX_FAILURES) {
      const oldest = this.failures[0] as number;
      return { ok: false, status: 429, retryAfterSeconds: Math.max(1, Math.ceil((oldest + FAILURE_WINDOW_MS - at) / 1000)) };
    }
    const refuse = (): LoginResult => {
      this.failures.push(at);
      return { ok: false, status: 401 };
    };
    if (typeof token !== "string" || !TOKEN_SHAPE.test(token)) return refuse();
    const hash = hashToken(token);
    const exp = this.expiryOf(hash);
    if (exp === null || at / 1000 > exp || this.consumed.has(hash)) return refuse();

    // Record the use before the session exists: when the record cannot be written, nobody gets in.
    const next = new Map(this.consumed);
    next.set(hash, exp);
    for (const [other, exp] of next) if (exp + CONSUMED_KEEP_SECONDS < at / 1000) next.delete(other);
    try {
      this.options.own.writeAtomic(CONSUMED_FILE, JSON.stringify(Object.fromEntries(next)));
    } catch (error) {
      this.options.log?.({ level: "error", msg: "could not record a used grant; login refused", error: errorMessage(error) });
      return { ok: false, status: 500 };
    }
    this.consumed = next;

    this.pruneSessions(at);
    const session = randomBytes(32).toString("base64url");
    const secret = randomBytes(32).toString("base64url");
    this.sessions.set(session, { expires: at + SESSION_SECONDS * 1000, secret, used: new Set(), loginAt: at });
    return { ok: true, session, secret, maxAgeSeconds: SESSION_SECONDS };
  }

  validate(session: string | undefined): Session | null {
    if (!session) return null;
    const live = this.sessions.get(session);
    if (live === undefined) return null;
    if (live.expires <= this.now()) {
      this.sessions.delete(session);
      return null;
    }
    return live;
  }

  fresh(session: Session): boolean {
    return isFresh(session, this.now());
  }

  logout(session: string | undefined): void {
    if (session) this.sessions.delete(session);
  }
}
