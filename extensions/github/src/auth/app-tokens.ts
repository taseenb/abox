// The GitHub App's tokens for agentd, asked of the App (app.ts `GitHubApp`, in this process, which holds the App's
// private key): agentd holds only tokens narrowed to one repository and one use.
import { GitHubApp, type MintedToken, TOKEN_SHAPE } from "./app.ts";
import { APP_KEY_REJECTED_HINT, AppError, GitHubAppRepoError, REPO_KINDS, appError, repoProblemText } from "../http/errors.ts";
import type { TokenSource, TokenUse } from "../api/types.ts";

export const TOKEN_RENEW_MS = 5 * 60_000;
export const REPO_RETRY_MS = 10 * 60_000;

export interface AppIdentity {
  app_id: number;
  slug: string;
  name: string;
  bot_login: string;
  bot_id: number | null;
  permissions: Record<string, string>;
  events: string[];
}

/** What the cache asks of the App: `GitHubApp`, or a test's fake with these two methods (a failure thrown as an `AppError`). */
export type AppMinter = Pick<GitHubApp, "mintUse" | "identity">;

interface Cached {
  value: string;
  expiresAt: number;
}

interface Problem {
  kind: string;
  detail: string;
  until: number;
}

interface AppTokensOptions {
  /** The App (a `GitHubApp` is also the reads' client, host/reads.ts), or why its credential does not read: every ask fails with it. */
  app: AppMinter | AppError;
  now?: () => number;
  onToken?: (token: string, expiresAt: number) => void;
  log?: (event: Record<string, unknown>) => void;
  repoRetryMs?: number;
}

interface Grant {
  token: string;
  expiresAt: number;
}

/** Per repository and use, cached, one request in flight per pair; renewed when under five minutes are left. */
export class AppTokens implements TokenSource {
  readonly rejectedHint = APP_KEY_REJECTED_HINT;
  private readonly now: () => number;
  private readonly cache = new Map<string, Cached>();
  private readonly inflight = new Map<string, Promise<Grant>>();
  private readonly installations = new Map<string, number>();
  private readonly problems = new Map<string, Problem>();
  private appSlug: string | null = null;
  private readonly options: AppTokensOptions;

  constructor(options: AppTokensOptions) {
    this.options = options;
    this.now = options.now ?? Date.now;
  }

  /** The App's REST client for the reads, or why there is none (`AppTokensOptions.app`); a test's fake: none. */
  get app(): GitHubApp | AppError | undefined {
    const app = this.options.app;
    return app instanceof GitHubApp || app instanceof AppError ? app : undefined;
  }

  /** The App to ask, or its credential's failure thrown. */
  private minter(): AppMinter {
    const app = this.options.app;
    if (app instanceof AppError) throw app;
    return app;
  }

  /** The App's slug once `whoami` said it (its install links); null before. */
  get slug(): string | null {
    return this.appSlug;
  }

  /** A token the reads minted themselves, held as the cache's are (the redactor, until an hour past its expiry). */
  held(token: string, expiresAt: number): void {
    this.options.onToken?.(token, expiresAt);
  }

  async token(repo: string | null, use: TokenUse): Promise<string> {
    return (await this.grant(repo, use)).token;
  }

  /** `token`, with its expiry: the cached one while more than five minutes are left, else one minted. */
  async grant(repo: string | null, use: TokenUse): Promise<Grant> {
    if (repo === null) throw new Error("a GitHub App token is for one repository; this call names none");
    const problem = this.problems.get(repo);
    if (problem && problem.until > this.now()) {
      throw new GitHubAppRepoError(problem.kind, repo, repoProblemText(problem.kind, repo, this.appSlug), problem.until - this.now());
    }
    const key = `${repo}\n${use}`;
    const cached = this.cache.get(key);
    if (cached && cached.expiresAt - this.now() > TOKEN_RENEW_MS) return { token: cached.value, expiresAt: cached.expiresAt };
    const pending = this.inflight.get(key);
    if (pending) return pending;
    const request = this.mint(repo, use, key).finally(() => this.inflight.delete(key));
    this.inflight.set(key, request);
    return request;
  }

  /** A 401 token is dropped if it is still the cached one; a new token is never dropped for the old one's refusal. */
  renew(repo: string | null, use: TokenUse, token: string): boolean {
    if (repo === null) return false;
    const key = `${repo}\n${use}`;
    if (this.cache.get(key)?.value === token) this.cache.delete(key);
    return true;
  }

  /** Drops the cached token, so that the next ask mints one with the permissions accepted since. */
  forget(repo: string, use: TokenUse): void {
    this.cache.delete(`${repo}\n${use}`);
  }

  /**
   * Any success for `repo` (a mint, a read through the App: host/reads.ts, host/checks.ts): its cached problem is
   * gone, so the next ask goes to GitHub at once; the line that says so is logged once.
   */
  served(repo: string): void {
    if (this.problems.delete(repo)) {
      this.options.log?.({ level: "info", msg: "the GitHub App serves this repository again", repo });
    }
  }

  /** The installation's rate limit window, once a mint said which serves `repo`; null before. */
  window(repo: string | null): string | null {
    const installation = repo === null ? undefined : this.installations.get(repo);
    return installation === undefined ? null : installationWindow(installation);
  }

  unavailable(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const [repo, problem] of this.problems) out[repo] = problem.kind;
    return out;
  }

  async whoami(): Promise<AppIdentity> {
    let id: AppIdentity;
    try {
      id = await this.minter().identity();
    } catch (error) {
      throw this.failure(error, null);
    }
    if (typeof id.slug !== "string" || !/^[a-z0-9][a-z0-9-]*$/.test(id.slug) || typeof id.bot_login !== "string") {
      throw new Error("the GitHub App's identity is not one");
    }
    this.appSlug = id.slug;
    return id;
  }

  private async mint(repo: string, use: TokenUse, key: string): Promise<Grant> {
    let answer: MintedToken;
    try {
      answer = await this.minter().mintUse(repo, use, this.installations.get(repo) ?? 0);
    } catch (error) {
      if (error instanceof AppError && error.kind === "not-installed") this.installations.delete(repo);
      throw this.failure(error, repo);
    }
    const token = answer.token;
    const expiresAt = Date.parse(answer.expiresAt);
    if (!TOKEN_SHAPE.test(token) || !Number.isFinite(expiresAt)) {
      throw new Error("the GitHub App's answer has no usable token");
    }
    if (answer.installation > 0) this.installations.set(repo, answer.installation);
    this.options.onToken?.(token, expiresAt);
    this.served(repo);
    this.cache.set(key, { value: token, expiresAt });
    return { token, expiresAt };
  }

  /**
   * The App's failure as agentd's error (http/errors.ts `appError`); a repository's problem is cached for
   * `REPO_RETRY_MS`. One not an `AppError` (a bug, a thrown non-error) is passed on.
   */
  private failure(error: unknown, repo: string | null): Error {
    if (!(error instanceof AppError)) return error instanceof Error ? error : new Error(String(error));
    const kind = error.kind;
    if (repo === null || !REPO_KINDS.includes(kind)) return appError(error);
    const detail = error.detail.slice(0, 200);
    const before = this.problems.get(repo);
    const retryMs = this.options.repoRetryMs ?? REPO_RETRY_MS;
    this.problems.set(repo, { kind, detail, until: this.now() + retryMs });
    if (before?.kind !== kind) {
      this.options.log?.({ level: "warn", msg: repoProblemText(kind, repo, this.appSlug), repo, kind, detail });
    }
    return new GitHubAppRepoError(kind, repo, repoProblemText(kind, repo, this.appSlug), retryMs);
  }
}

/** An App installation's rate limit window (http/governor.ts `Governors`). */
export function installationWindow(installation: number): string {
  return `installation:${installation}`;
}

export function botAuthor(identity: AppIdentity): { name: string; email: string } | null {
  if (identity.bot_id === null || !Number.isSafeInteger(identity.bot_id) || identity.bot_id <= 0) return null;
  return { name: identity.bot_login, email: `${identity.bot_id}+${identity.bot_login}@users.noreply.github.com` };
}
