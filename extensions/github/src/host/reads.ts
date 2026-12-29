/**
 * repo-host@1's reads for the chassis (`repos`, `repo`, `files`, `checks`): one implementation over a mode's part.
 * Both modes read a repository and its root through the client's GET (`repoRead`, `rootRead`), so a failed answer is
 * the one map's (http/errors.ts `readFailure`): `tokenMode` with the token, `appMode` with an installation token minted
 * for the read (held by the redactor, never cached), which leaves agentd's tokens and the App's refusals as they were.
 * The doctor's rows are checks.ts'.
 */
import { HostError } from "../../contracts/trigger@1/types.ts";
import { FILE_TEXT_MAX, type HostCheck, type RepoFiles, type RepoList, type RepoState, type RepoSummary, type RootEntryType } from "../../contracts/repo-host@1/types.ts";
import { isObject, messageOf } from "../../lib/text.ts";
import { GitHubApp, strictBase64, validSlug, type RootEntry } from "../auth/app.ts";
import { level, permissionsFor } from "../auth/app-seal.ts";
import { type AppTokens, installationWindow } from "../auth/app-tokens.ts";
import { APP_KEY_REJECTED_HINT, AppError, appFailure, readFailure } from "../http/errors.ts";
import { GitHub } from "../api/client.ts";
import { accountOf } from "../events/mention.ts";
import type { ApiAnswer, GitHubOptions } from "../api/types.ts";

/** The client's governor: the App's reads count against their installation's window too. */
export type RateGovernor = GitHubOptions["governor"];

/** A repository a mode lists, and whether its credential can push to it. */
interface Listed {
  slug: string;
  branch: string;
  private: boolean;
  canPush: boolean;
}

/** What one mode reads its own way: the listing, one repository, the root and a reader of its files. */
interface ReadMode {
  listed(): Promise<{ repos: Listed[]; truncated: boolean; notes: string[] }>;
  repo(slug: string): Promise<RepoState>;
  root(slug: string): Promise<{ empty: boolean; entries: RootEntry[]; file(name: string): Promise<Buffer | null> }>;
  /** A client for a read about no repository. */
  any(): Promise<ApiReads>;
}

/** A mode's doctor rows (checks.ts). */
export type Checks = (repos: string[], managed: string[], budget: Budget) => Promise<HostCheck[]>;

/** The reads (the host's `repos`, `repo`, `files` and `checks`, their arguments checked) over one mode. */
export class Reads {
  private readonly mode: ReadMode;
  private readonly rows: Checks;

  constructor(mode: ReadMode, checks: Checks) {
    this.mode = mode;
    this.rows = checks;
  }

  async repos(): Promise<RepoList> {
    const { repos, truncated, notes } = await this.mode.listed();
    const found = new Map<string, RepoSummary>();
    for (const repo of repos) candidate(found, repo.slug, repo.branch, repo.private, repo.canPush);
    return listing(found, truncated, notes);
  }

  repo(slug: string): Promise<RepoState> {
    return this.mode.repo(slug);
  }

  /** The repository's root (empty: no commit yet) and the texts of the root files asked. */
  async files(slug: string, names: string[]): Promise<RepoFiles> {
    const read = await this.mode.root(slug);
    const root = rootOf(read.entries);
    const files: RepoFiles["files"] = [];
    for (const name of wanted(names, root)) {
      const text = textOf(await read.file(name));
      if (text !== null) files.push({ name, text });
    }
    return { empty: read.empty, root, files };
  }

  /** The number of the person's account that `login` names now. */
  async account(login: string): Promise<{ account: string }> {
    // also what keeps the login one part of the path
    if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$/.test(login)) throw new HostError("refused", `${JSON.stringify(login)} is not a GitHub login`);
    const answer = await (await this.mode.any()).apiAnswer(null, `users/${login}`);
    if (answer.status === 404) throw new HostError("refused", `GitHub has no account ${login}`);
    if (!answer.ok) throw readFailure(`users/${login}`, answer);
    const user = objectOf(answer) as { login?: string; id?: number; type?: string };
    const { account } = accountOf(user);
    if (account === undefined || !sameName(text(user.login), login)) throw new HostError("refused", `${login} is not a person's account on GitHub`);
    return { account };
  }

  checks(repos: string[], managed: string[], budget: Budget): Promise<HostCheck[]> {
    return this.rows(repos, managed, budget);
  }
}

/** The call the token's reads make (api/client.ts `GitHub.apiAnswer`): a GET whose failure they read. */
export interface ApiReads {
  apiAnswer(repo: string | null, path: string, timeoutMs?: number): Promise<ApiAnswer>;
}

/** How long `checks` may take in all: the core's own bound is 120 s. */
export const CHECKS_BUDGET_MS = 100_000;

/** The most root files one `files` asks for (the wizard asks three). */
export const MAX_FILE_NAMES = 32;

/** `checks`' bound: no GitHub call starts past its deadline. */
export class Budget {
  readonly ms: number;
  private readonly deadline: number;
  private readonly now: () => number;

  constructor(ms: number, now: () => number = Date.now) {
    this.ms = ms;
    this.now = now;
    this.deadline = now() + ms;
  }

  /** The failure `checks` answers once its time is out. */
  late(): HostError {
    return new HostError("transient", `the github extension's checks did not finish within ${Math.round(this.ms / 1000)} seconds`);
  }

  /** The time left until the deadline (none or less past it); it never throws. */
  remaining(): number {
    return this.deadline - this.now();
  }

  /** The time left for the next call (60 s at most), or `late` when there is none. */
  left(): number {
    const ms = this.deadline - this.now();
    if (ms <= 0) throw this.late();
    return Math.min(ms, 60_000);
  }
}

export const byteOrder = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);
export const sameName = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();
export const ok = (name: string, text: string): HostCheck => ({ name, level: "ok", text });
export const warn = (name: string, text: string): HostCheck => ({ name, level: "warn", text });
export const fail = (name: string, text: string): HostCheck => ({ name, level: "fail", text });

function parsed(answer: ApiAnswer): unknown {
  try {
    return JSON.parse(answer.text) as unknown;
  } catch {
    return null;
  }
}

export const objects = (answer: ApiAnswer): Record<string, unknown>[] => {
  const doc = parsed(answer);
  return Array.isArray(doc) ? doc.filter(isObject) : [];
};

export const objectOf = (answer: ApiAnswer): Record<string, unknown> => {
  const doc = parsed(answer);
  return isObject(doc) ? doc : {};
};

export const text = (value: unknown): string => (typeof value === "string" ? value : "");

export const canPush = (repo: Record<string, unknown>): boolean => isObject(repo.permissions) && repo.permissions.push === true;

/** A repository the wizard may list, the first of each name, case aside. */
function candidate(found: Map<string, RepoSummary>, slug: string, branch: string, isPrivate: boolean, canPush: boolean): void {
  if (!validSlug(slug) || branch === "" || /[ \t\n]/.test(branch)) return;
  const key = slug.toLowerCase();
  if (!found.has(key)) found.set(key, { slug, default_branch: branch, can_push: canPush, private: isPrivate });
}

/** `repos`' answer: sorted by name, case aside. */
function listing(found: Map<string, RepoSummary>, truncated: boolean, notes: string[]): RepoList {
  const repos = [...found.entries()].sort(([a], [b]) => byteOrder(a, b)).map(([, repo]) => repo);
  return { repos, truncated, ...(notes.length > 0 ? { notes } : {}) };
}

const ROOT_TYPES: readonly string[] = ["file", "dir", "symlink", "submodule"];

/** The root's entries a reader can take: a name of one line, no slash, and one of GitHub's four types. */
function rootOf(entries: RootEntry[]): RepoFiles["root"] {
  return entries
    .filter((e) => e.name !== "" && !/[\n\r/\0]/.test(e.name) && ROOT_TYPES.includes(e.type))
    .map((e) => ({ name: e.name, type: e.type as RootEntryType }));
}

/** The names asked that are root files, each once, in the order asked. A name with a path character is none. */
function wanted(names: string[], root: RepoFiles["root"]): string[] {
  const files = new Set(root.filter((e) => e.type === "file").map((e) => e.name));
  return [...new Set(names)].filter((name) => files.has(name) && !/[/?#%\\]/.test(name) && name !== "." && name !== "..");
}

const utf8 = new TextDecoder("utf-8", { fatal: true });

/** A file's bytes as text: at most FILE_TEXT_MAX bytes of UTF-8, else none. */
function textOf(data: Buffer | null): string | null {
  if (data === null || data.length > FILE_TEXT_MAX) return null;
  try {
    return utf8.decode(data);
  } catch {
    return null;
  }
}

export function listOf(value: unknown): string[] {
  if (Array.isArray(value)) return value.filter((v): v is string => typeof v === "string");
  return typeof value === "string" ? [value] : [];
}

export function firstTen(list: string[]): string {
  const shown = list.slice(0, 10).join(", ");
  return list.length > 10 ? `${shown}, and ${list.length - 10} more` : shown;
}

/** The token's listing: five pages of a hundred at most. */
export const PAGES = 5;
export const userRepos = (page: number): string => `user/repos?per_page=100&page=${page}&sort=full_name`;

const notFound = (slug: string): HostError => new HostError("refused", `GitHub has no repository ${slug} the token can see`);

/** An empty repository's contents: GitHub's 409 (its git endpoints), or its message. */
function emptyAnswer(answer: ApiAnswer): boolean {
  if (answer.status === 409) return true;
  const message = objectOf(answer).message;
  return typeof message === "string" && message.toLowerCase().includes("repository is empty");
}

/** The repository (GitHub's 404: it does not exist): its default branch and visibility; `push`: whether the credential can push. */
async function repoRead(gh: ApiReads, slug: string, push: (doc: Record<string, unknown>) => boolean): Promise<RepoState> {
  const answer = await gh.apiAnswer(slug, `repos/${slug}`);
  if (!answer.ok) {
    if (answer.status === 404) return { slug, exists: false, default_branch: null, can_push: false };
    throw readFailure(`repos/${slug}`, answer);
  }
  const doc = objectOf(answer);
  const branch = text(doc.default_branch);
  return {
    slug,
    exists: true,
    default_branch: branch === "" ? null : branch,
    can_push: push(doc),
    ...(typeof doc.private === "boolean" ? { private: doc.private } : {}),
  };
}

/**
 * The root (empty: no commit yet); a file's content decoded, one GitHub does not give none. GitHub answers 404 on an empty
 * repository's contents, so a 404 asks the repository itself: its failure is the answer.
 */
async function rootRead(gh: ApiReads, slug: string): ReturnType<ReadMode["root"]> {
  const contents = await gh.apiAnswer(slug, `repos/${slug}/contents/`);
  let empty = !contents.ok && emptyAnswer(contents);
  if (!contents.ok && !empty && contents.status !== 404) throw readFailure(`repos/${slug}/contents/`, contents);
  if (contents.status === 404) {
    const repo = await gh.apiAnswer(slug, `repos/${slug}`);
    if (!repo.ok) throw repo.status === 404 ? notFound(slug) : readFailure(`repos/${slug}`, repo);
    empty = true;
  }
  return {
    empty,
    entries: empty ? [] : objects(contents).map((entry) => ({ type: text(entry.type), name: text(entry.name) })),
    async file(name: string) {
      const answer = await gh.apiAnswer(slug, `repos/${slug}/contents/${name}`);
      return answer.ok ? strictBase64(text(objectOf(answer).content).replaceAll("\n", "")) : null;
    },
  };
}

/** A token's mode: the client's GETs (`gh`: its token in each request's header only); "can push" is the repository's `permissions.push`. */
export function tokenMode(gh: ApiReads): ReadMode {
  return {
    /** Every repository the token can push to. */
    async listed() {
      const repos: Listed[] = [];
      for (let page = 1; page <= PAGES; page += 1) {
        const answer = await gh.apiAnswer(null, userRepos(page));
        if (!answer.ok) throw readFailure(userRepos(page), answer);
        const listed = objects(answer);
        for (const repo of listed) {
          if (canPush(repo)) repos.push({ slug: text(repo.full_name), branch: text(repo.default_branch), private: repo.private === true, canPush: true });
        }
        if (listed.length < 100) return { repos, truncated: false, notes: [] };
      }
      return { repos, truncated: true, notes: [] };
    },
    repo: (slug) => repoRead(gh, slug, canPush),
    root: (slug) => rootRead(gh, slug),
    any: async () => gh,
  };
}

/** The App's client (`tokens.app`), or the failure each read answers without one. */
export function appClient(tokens: AppTokens): GitHubApp {
  const app = tokens.app;
  if (app instanceof GitHubApp) return app;
  if (app instanceof AppError) throw appFailure(app, null, tokens.slug);
  throw new HostError("transient", "the github extension's App tokens come from a test's fake App: it has no App client for the repository reads");
}

/** A token minted for one read, held by the redactor until it expires. */
export function heldToken(tokens: AppTokens, minted: { token: string; expiresAt: string }): string {
  tokens.held(minted.token, Date.parse(minted.expiresAt));
  return minted.token;
}

/**
 * The client's GETs with an installation token minted for one read (a 401: the App key's hint). Its answers count in
 * `installation`'s window of `governor`, as the source's do.
 */
export function installationReads(app: GitHubApp, token: string, installation: number, governor?: RateGovernor): ApiReads {
  const window = installationWindow(installation);
  return new GitHub({
    api: app.api,
    tokens: { token: async () => token, rejectedHint: APP_KEY_REJECTED_HINT, window: () => window },
    ...(governor !== undefined ? { governor } : {}),
  });
}

/** The App's mode: each read mints its own token and reads through the client; "can push" is the installation's `contents: write`. */
export function appMode(tokens: AppTokens, governor?: RateGovernor): ReadMode {
  const failure = (error: unknown, slug: string | null): HostError => appFailure(error, slug, tokens.slug);
  return {
    /** The repositories of every installation. One it cannot list is a note. */
    async listed() {
      const app = appClient(tokens);
      let list: Awaited<ReturnType<GitHubApp["installationList"]>>;
      try {
        list = await app.installationList();
      } catch (error) {
        throw failure(error, null);
      }
      const repos: Listed[] = [];
      const notes: string[] = [];
      let truncated = list.truncated;
      for (const installation of list.installations) {
        let listed: Awaited<ReturnType<GitHubApp["installationRepos"]>>;
        try {
          listed = await app.installationRepos(heldToken(tokens, await app.mintAll(installation.id, { metadata: "read" })));
        } catch (error) {
          const who = installation.account === "" ? "unknown account" : installation.account;
          notes.push(`installation ${installation.id} (${who}): could not list its repositories: ${messageOf(error)}`.split(/\s+/).filter(Boolean).join(" "));
          continue;
        }
        truncated ||= listed.truncated;
        const push = level(installation.permissions.contents) >= level("write");
        for (const repo of listed.repos) repos.push({ slug: repo.full_name, branch: repo.default_branch, private: repo.private === true, canPush: push });
      }
      return { repos, truncated, notes };
    },

    /** The installation covering it, a read token of its own, then the token's read through the client. */
    async repo(slug) {
      const app = appClient(tokens);
      let installation: Awaited<ReturnType<GitHubApp["installation"]>>;
      let token: string;
      try {
        installation = await app.installation(slug);
        token = heldToken(tokens, await app.mint(installation.id, slug, permissionsFor("read", installation.permissions)));
      } catch (error) {
        throw failure(error, slug);
      }
      const push = level(installation.permissions.contents) >= level("write");
      const state = await repoRead(installationReads(app, token, installation.id, governor), slug, () => push);
      if (state.exists) tokens.served(slug);
      return state;
    },

    /** A contents-read token, then the root through the client. */
    async root(slug) {
      const app = appClient(tokens);
      let minted: Awaited<ReturnType<GitHubApp["mintFor"]>>;
      try {
        minted = await app.mintFor(slug, 0, { contents: "read", metadata: "read" });
      } catch (error) {
        throw failure(error, slug);
      }
      const root = await rootRead(installationReads(app, heldToken(tokens, minted), minted.installation, governor), slug);
      tokens.served(slug);
      return root;
    },

    /** Any installation's token reads what is public. */
    async any() {
      const app = appClient(tokens);
      try {
        const [first] = (await app.installationList()).installations;
        if (first === undefined) throw new HostError("refused", "the GitHub App is not installed on any account. Install it first");
        return installationReads(app, heldToken(tokens, await app.mintAll(first.id, { metadata: "read" })), first.id, governor);
      } catch (error) {
        throw error instanceof HostError ? error : failure(error, null);
      }
    },
  };
}
