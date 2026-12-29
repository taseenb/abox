/**
 * The GitHub App's tokens: its JWT (RS256), its installation on a repository, and installation tokens narrowed to one
 * repository and one use (app-seal.ts `permissionsFor`), checked by cli/testdata/github-app-vectors.json; and the
 * reads behind repo-host@1's `repos`, `repo`, `files` and `checks`. `AppTokens` (app-tokens.ts) caches tokens per repository
 * and use until five minutes before expiry. The caller is not checked: only the core asks, and only for its own
 * repositories. The key lives in this long-running process.
 */
import { isObject } from "../../lib/text.ts";
import { AppError, type AppErrorKind, classify } from "../http/errors.ts";
import { DEFAULT_API, rest } from "../http/rest.ts";
import type { AppIdentity } from "./app-tokens.ts";
import { type AppCredential, appJwt, parseAppCredential, permissionsFor } from "./app-seal.ts";

export type AppUse = "api" | "git" | "read";

export interface Installation {
  id: number;
  account: string;
  /** The account's type: `User` or `Organization` (GitHub's word; "" when its answer named none). */
  type: string;
  permissions: Record<string, string>;
}

/** A repository as an installation token reads it: `private` null when GitHub's answer named none. */
interface AppRepo {
  full_name: string;
  default_branch: string;
  private: boolean | null;
}

/** An entry of a repository's root: GitHub's `type`, `file`, `dir`, `symlink` or `submodule` (host/reads.ts). */
export interface RootEntry {
  name: string;
  type: string;
}

export interface MintedToken {
  token: string;
  expiresAt: string;
  installation: number;
  /** What GitHub granted (null: its answer named none). */
  permissions: Record<string, string> | null;
}

interface GitHubAppOptions {
  credential: AppCredential;
  /** GitHub's API (its tests' fake): https://api.github.com by default. */
  api?: string;
  now?: () => number;
  /** A transient answer's wait before it is asked again (1 s, then 2 s, or the answer's Retry-After). */
  sleep?: (ms: number) => Promise<void>;
}

const REQUEST_TIMEOUT_MS = 30_000;
const RETRIES = 2;
const RETRYABLE = new Set([408, 429, 500, 502, 503, 504]);
const MAX_BODY = 4 << 20;
const MAX_REACH_PAGES = 5;
export const SLUG_SHAPE = /^[a-z0-9][a-z0-9-]{0,99}$/;

const OWNER = /^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$/;
const NAME = /^[A-Za-z0-9._-]+$/;

/** A GitHub repository's name, `owner/name` (the core's `box.ValidRepoSlug`): nothing else reaches an API path. */
export function validSlug(slug: string): boolean {
  const cut = slug.indexOf("/");
  if (cut < 0) return false;
  const owner = slug.slice(0, cut);
  const name = slug.slice(cut + 1);
  return owner.length <= 39 && OWNER.test(owner) && name.length <= 100 && NAME.test(name) && name !== "." && name !== ".." &&
    !name.toLowerCase().endsWith(".git");
}

/** GitHub's tokens are opaque (about 520 characters): URL-safe characters, up to 8 KiB. */
export const TOKEN_SHAPE = /^[A-Za-z0-9._-]{20,8192}$/;

function objectOf(answer: unknown): Record<string, unknown> {
  if (!isObject(answer)) throw new AppError("unavailable", "GitHub's answer does not parse");
  return answer;
}
const strings = (value: unknown): Record<string, string> =>
  isObject(value) ? Object.fromEntries(Object.entries(value).filter((entry): entry is [string, string] => typeof entry[1] === "string")) : {};
const accountOf = (value: unknown): { account: string; type: string } => ({
  account: isObject(value) && typeof value.login === "string" ? value.login : "",
  type: isObject(value) && typeof value.type === "string" ? value.type : "",
});
const repoOf = (value: unknown): AppRepo => ({
  full_name: isObject(value) && typeof value.full_name === "string" ? value.full_name : "",
  default_branch: isObject(value) && typeof value.default_branch === "string" ? value.default_branch : "",
  private: isObject(value) && typeof value.private === "boolean" ? value.private : null,
});
/** Standard base64 with its padding, as Go's `base64.StdEncoding` reads it (Node's own decoding skips what it cannot read). */
export function strictBase64(text: string): Buffer | null {
  return /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(text) ? Buffer.from(text, "base64") : null;
}
/** A map with its keys in order, as Go writes one. */
const sorted = (map: Record<string, string>): Record<string, string> =>
  Object.fromEntries(Object.entries(map).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));

function repoPath(slug: string): { path: string; name: string } {
  const [owner, name, ...rest] = slug.split("/");
  if (!owner || !name || rest.length > 0) throw new Error(`${JSON.stringify(slug)} is not a repository (owner/name)`);
  return { path: `/repos/${encodeURIComponent(owner)}/${encodeURIComponent(name)}`, name };
}

/** GitHub's REST calls for the App: as the App (its JWT) or as an installation (one of its tokens). */
export class GitHubApp {
  private readonly credential: AppCredential;
  /** GitHub's API (the client's, for the reads with an installation token). */
  readonly api: string;
  private readonly now: () => number;
  private readonly sleep: (ms: number) => Promise<void>;

  constructor(options: GitHubAppOptions) {
    this.credential = options.credential;
    this.api = (options.api ?? DEFAULT_API).replace(/\/+$/, "");
    this.now = options.now ?? Date.now;
    this.sleep = options.sleep ?? ((ms) => new Promise((resolve) => setTimeout(resolve, ms)));
  }

  get appId(): number {
    return this.credential.appId;
  }

  private async call(method: "GET" | "POST", path: string, bearer: string | null, body?: unknown, notFound?: AppErrorKind): Promise<unknown> {
    const answer = await rest(
      { url: `${this.api}${path}`, method, timeoutMs: REQUEST_TIMEOUT_MS, ...(bearer !== null ? { bearer } : {}), ...(body !== undefined ? { body } : {}) },
      { maxBytes: MAX_BODY, retry: { retries: RETRIES, statuses: RETRYABLE, delayMs: 1000, sleep: this.sleep } },
    );
    if (!answer.answered) throw new AppError("unavailable", "no answer from GitHub");
    // a move is the `moved` kind (rest never follows a redirect); an answer cut at the cap leaves GitHub's message unread
    if (answer.status < 200 || answer.status > 299) throw classify(answer.status, answer.text ?? "", notFound, answer.headers);
    if (answer.text === null) throw new AppError("unavailable", "GitHub's answer is too long");
    try {
      return JSON.parse(answer.text) as unknown;
    } catch {
      throw new AppError("unavailable", "GitHub's answer does not parse");
    }
  }

  private jwt(): string {
    return appJwt(this.credential, this.now());
  }

  /** The App itself (`GET /app`): its slug and name, its owner (a login and its type, User or Organization), its
   * permissions and events; the key must be this App's. */
  async app(): Promise<{ id: number; slug: string; name: string; owner: { account: string; type: string }; permissions: Record<string, string>; events: string[] }> {
    const doc = objectOf(await this.call("GET", "/app", this.jwt(), undefined, "key-rejected"));
    const id = typeof doc.id === "number" ? doc.id : 0;
    if (id !== this.credential.appId) throw new AppError("key-rejected", `the key belongs to App ${id}, not ${this.credential.appId}`);
    const slug = typeof doc.slug === "string" ? doc.slug : "";
    if (!SLUG_SHAPE.test(slug)) throw new AppError("unavailable", "GitHub's answer has no usable App slug");
    return {
      id,
      slug,
      name: typeof doc.name === "string" ? doc.name : "",
      owner: accountOf(doc.owner),
      permissions: strings(doc.permissions),
      events: Array.isArray(doc.events) ? doc.events.filter((e): e is string => typeof e === "string") : [],
    };
  }

  /** The installation that covers `slug`, with the permissions its owner accepted; a suspended one is refused. */
  async installation(slug: string): Promise<Installation> {
    const { path } = repoPath(slug);
    const doc = objectOf(await this.call("GET", `${path}/installation`, this.jwt(), undefined, "not-installed"));
    const id = typeof doc.id === "number" ? doc.id : 0;
    if (id <= 0) throw new AppError("unavailable", "GitHub's answer has no installation id");
    const { account, type } = accountOf(doc.account);
    if (typeof doc.suspended_at === "string" && doc.suspended_at !== "") {
      throw new AppError("suspended", `the installation on ${account} is suspended`);
    }
    return { id, account, type, permissions: strings(doc.permissions) };
  }

  /** A token of `installation` narrowed to `slug` alone; GitHub's answer must name exactly that repository. */
  async mint(installation: number, slug: string, permissions: Record<string, string>): Promise<MintedToken> {
    const { name } = repoPath(slug);
    return this.mintBody(installation, { permissions: sorted(permissions), repositories: [name] }, slug);
  }

  /** A token of `installation` for every repository it covers (`whoami`'s bot lookup). */
  async mintAll(installation: number, permissions: Record<string, string>): Promise<MintedToken> {
    return this.mintBody(installation, { permissions: sorted(permissions) }, "");
  }

  private async mintBody(installation: number, request: object, only: string): Promise<MintedToken> {
    let answer: unknown;
    try {
      answer = await this.call("POST", `/app/installations/${installation}/access_tokens`, this.jwt(), request, "not-installed");
    } catch (error) {
      // 422 "…not accessible to the parent installation": the repository left the installation, not a missing permission
      if (error instanceof AppError && error.kind === "permission-denied" && error.detail.toLowerCase().includes("repositor")) {
        throw new AppError("not-installed", error.detail, error.code);
      }
      throw error;
    }
    const doc = objectOf(answer);
    const expires = typeof doc.expires_at === "string" ? Date.parse(doc.expires_at) : Number.NaN;
    if (typeof doc.token !== "string" || !TOKEN_SHAPE.test(doc.token) || !Number.isFinite(expires)) {
      throw new AppError("unavailable", "GitHub's answer has no usable token");
    }
    if (only !== "") {
      const repos = Array.isArray(doc.repositories) ? doc.repositories : [];
      const named = isObject(repos[0]) && typeof repos[0].full_name === "string" ? repos[0].full_name : "";
      if (repos.length !== 1 || named.toLowerCase() !== only.toLowerCase()) {
        throw new AppError("not-installed", `installation ${installation} does not cover ${only}`);
      }
    }
    return {
      token: doc.token,
      expiresAt: new Date(expires).toISOString().replace(/\.\d{3}Z$/, "Z"),
      installation,
      permissions: isObject(doc.permissions) ? strings(doc.permissions) : null,
    };
  }

  async mintFor(slug: string, installation: number, permissions: Record<string, string>): Promise<MintedToken> {
    const id = installation > 0 ? installation : (await this.installation(slug)).id;
    return this.mint(id, slug, permissions);
  }

  /** The App's installations with their accounts and accepted permissions: five pages of 100 at most, `truncated` when the fifth was full. */
  async installationList(): Promise<{ installations: Installation[]; truncated: boolean }> {
    const installations: Installation[] = [];
    for (let page = 1; page <= MAX_REACH_PAGES; page += 1) {
      const answer = await this.call("GET", `/app/installations?per_page=100&page=${page}`, this.jwt());
      if (!Array.isArray(answer)) throw new AppError("unavailable", "GitHub's answer does not parse");
      for (const entry of answer) {
        if (isObject(entry) && typeof entry.id === "number" && entry.id > 0) {
          installations.push({ id: entry.id, ...accountOf(entry.account), permissions: strings(entry.permissions) });
        }
      }
      if (answer.length < 100) return { installations, truncated: false };
    }
    return { installations, truncated: true };
  }

  /** The repositories `token` covers: five pages of 100 at most, `truncated` when full; nameless ones left out. */
  async installationRepos(token: string): Promise<{ repos: AppRepo[]; truncated: boolean }> {
    const repos: AppRepo[] = [];
    for (let page = 1; page <= MAX_REACH_PAGES; page += 1) {
      const doc = objectOf(await this.call("GET", `/installation/repositories?per_page=100&page=${page}`, token));
      const listed = Array.isArray(doc.repositories) ? doc.repositories : [];
      for (const entry of listed) {
        const repo = repoOf(entry);
        if (repo.full_name !== "") repos.push(repo);
      }
      if (listed.length < 100) return { repos, truncated: false };
    }
    return { repos, truncated: true };
  }

  /** The App's bot user's id (its commits' address), asked with an installation's token. */
  async botId(token: string, slug: string): Promise<number> {
    if (!SLUG_SHAPE.test(slug)) throw new Error(`${JSON.stringify(slug)} is not an App slug`);
    const doc = objectOf(await this.call("GET", `/users/${encodeURIComponent(`${slug}[bot]`)}`, token));
    const id = typeof doc.id === "number" ? doc.id : 0;
    if (id <= 0 || typeof doc.login !== "string" || doc.login.toLowerCase() !== `${slug}[bot]`.toLowerCase()) {
      throw new AppError("unavailable", "GitHub's answer is not the App's bot user");
    }
    return id;
  }

  /**
   * A token for `repo` and `use` (`AppTokens` asks it): `installation` is the one cached for the repository, 0 for none
   * (it is looked up). A `git` token looks the installation up (its accepted permissions decide the workflows); the
   * others use the cached id, asked again when stale.
   */
  async mintUse(repo: string, use: AppUse, installation: number): Promise<MintedToken> {
    if (!validSlug(repo)) throw new AppError("bad-request", "the request names no repository (owner/name)");
    let id = installation;
    let permissions: Record<string, string> | null = null;
    if (use === "git") {
      const found = await this.installation(repo);
      id = found.id;
      permissions = found.permissions;
    }
    try {
      return await this.mintFor(repo, id, permissionsFor(use, permissions));
    } catch (error) {
      if (!(error instanceof AppError && error.kind === "not-installed" && id > 0 && use !== "git")) throw error;
      return await this.mintFor(repo, 0, permissionsFor(use, permissions));
    }
  }

  /** Who the App is: its slug, its bot and its permissions (`AppTokens.whoami`). */
  async identity(): Promise<AppIdentity> {
    const found = await this.app();
    const identity: AppIdentity = {
      app_id: found.id,
      slug: found.slug,
      name: found.name,
      bot_login: `${found.slug}[bot]`,
      bot_id: null,
      permissions: sorted(found.permissions),
      events: [...found.events],
    };
    // the bot's id (its commits' address) is asked with a token for the App's first installation; without it, none
    try {
      const [first] = (await this.installationList()).installations;
      if (first !== undefined) identity.bot_id = await this.botId((await this.mintAll(first.id, { metadata: "read" })).token, found.slug);
    } catch {
      identity.bot_id = null;
    }
    return identity;
  }
}

/** The App a sealed credential's text makes, or, when it does not read, why (`key-unread`, never quoting the key). */
export function appOf(credential: string, options: Omit<GitHubAppOptions, "credential"> = {}): GitHubApp | AppError {
  try {
    return new GitHubApp({ ...options, credential: parseAppCredential(credential) });
  } catch (error) {
    return new AppError("key-unread", error instanceof Error ? error.message : String(error));
  }
}
