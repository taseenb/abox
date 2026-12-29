/**
 * repo-host@1 over GitHub: the remote and the token git uses (asked before each clone, fetch and push), pull requests
 * as changes; the core holds no GitHub name. The chassis's reads are reads.ts' (the doctor's rows: checks.ts).
 */
import type {
  Change,
  ChangeState,
  ChangesQuery,
  CommitAuthor,
  Credential,
  CredentialUse,
  HostCheck,
  HostHealth,
  RepoFiles,
  RepoHost,
  RepoAccess,
  RepoList,
  RepoState,
} from "../../contracts/repo-host@1/types.ts";
import { ACCESS_PATHS_MAX, ACCESS_PATH_CHARS } from "../../contracts/repo-host@1/types.ts";
import { HostError } from "../../contracts/trigger@1/types.ts";
import { DEFAULT_COMMIT_AUTHOR } from "../api/queries.ts";
import type { GitHub } from "../api/client.ts";
import type { Fetch, PullState, PullSummary, TokenSource, TokenUse } from "../api/types.ts";
import { validSlug } from "../auth/app.ts";
import { AppTokens } from "../auth/app-tokens.ts";
import { agentBranchOf, issueRepoOf } from "../events/discovery.ts";
import { asHost, splitRef } from "../http/errors.ts";
import { Access } from "./access.ts";
import { accessRows, appChecks, tokenChecks } from "./checks.ts";
import { type ApiReads, Budget, CHECKS_BUDGET_MS, MAX_FILE_NAMES, type RateGovernor, Reads, appMode, listOf, tokenMode } from "./reads.ts";

/** A token's reads through the client (`gh`: its token in each request's header only). */
export class PatReads extends Reads {
  constructor(gh: ApiReads, now: () => number = Date.now) {
    super(tokenMode(gh), tokenChecks(gh, now));
  }
}

/** The App's reads (`tokens.app`, its client), each token minted for the read alone, counted in `governor`. */
export class AppReads extends Reads {
  constructor(tokens: AppTokens, governor?: RateGovernor) {
    super(appMode(tokens, governor), appChecks(tokens, governor));
  }
}

export type HostClient = Pick<
  GitHub,
  "openPullForBranch" | "listPulls" | "createDraftPr" | "pullState" | "pullDiff" | "reviewThreadBefore" | "apiAnswer"
>;

interface GitHubHostOptions {
  gh: HostClient;
  /** The token source git uses (a token, or the App's per repository and use). */
  tokens: TokenSource;
  /** Who it acts as, when known at its start: `health`'s login and the commits' author (null: abox's noreply address). */
  identity?: { login: string; author: CommitAuthor | null };
  /** Otherwise asked at the first `health` that needs it and kept; its failure is `health`'s HostError. */
  identify?: () => Promise<{ login: string; author: CommitAuthor | null }>;
  /** `checks`' bound in all (CHECKS_BUDGET_MS, 100 s, by default). */
  checksBudgetMs?: number;
  /** GitHub's API and how a call reaches it, for `access`' own calls (the client's are its own). */
  api?: string;
  fetch?: Fetch;
  now?: () => number;
  /** The repositories the event source cannot read now (a refused comment stream), listed in `health` with the App's. */
  unavailable?: () => Record<string, string>;
  /** The client's governor, which the App's per-read clients feed too. */
  governor?: RateGovernor;
}

/** A refused request: the argument is not one the host takes. */
const refused = (message: string): HostError => new HostError("refused", message);

/** The query's `slug`, a GitHub repository's name, or a refusal (nothing else reaches the API's path or the App's). */
function slugOf(operation: string, value: unknown): string {
  if (typeof value === "string" && validSlug(value)) return value;
  throw refused(`repo-host@1 ${operation}: ${JSON.stringify(String(value ?? "").slice(0, 120))} is not a GitHub repository (owner/name)`);
}

/** An inline review comment's item id (`owner/name#inline:ID`, events/source.ts): the comment's id. */
/** What GitHub calls a change (`health`'s `words`; no `protected`: the core's list has GitHub's paths). */
const CHANGE_WORDS = { change: "pull request", changes: "pull requests", short: "PR" } as const;
const INLINE_ITEM = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+#inline:([1-9][0-9]*)$/;

export class GitHubHost implements RepoHost {
  readonly name = "github";
  private readonly gh: HostClient;
  private readonly tokens: TokenSource;
  private identity: GitHubHostOptions["identity"];
  private readonly identify: GitHubHostOptions["identify"];
  /** The credential given last for each repository and use: the one a renewal drops (never logged, never sent back). */
  private readonly given = new Map<string, Credential>();
  private readonly checksBudgetMs: number;
  private readonly now: () => number;
  private readMode: Reads | null = null;
  private readonly accessRead: Access;
  private readonly sourceUnavailable: () => Record<string, string>;
  private readonly governor: RateGovernor;

  constructor(options: GitHubHostOptions) {
    this.gh = options.gh;
    this.tokens = options.tokens;
    this.identity = options.identity;
    this.identify = options.identify;
    this.checksBudgetMs = options.checksBudgetMs ?? CHECKS_BUDGET_MS;
    this.now = options.now ?? Date.now;
    this.sourceUnavailable = options.unavailable ?? (() => ({}));
    this.governor = options.governor;
    this.accessRead = new Access({
      tokens: options.tokens,
      gh: options.gh,
      ...(options.api !== undefined ? { api: options.api } : {}),
      ...(options.fetch !== undefined ? { fetch: options.fetch } : {}),
      login: async () => (await this.health()).login,
      now: this.now,
    });
  }

  /** The reads of its mode: the App's when its tokens are an App's, else a token's through the client. */
  private get reads(): Reads {
    this.readMode ??= this.tokens instanceof AppTokens ? new AppReads(this.tokens, this.governor) : new PatReads(this.gh, this.now);
    return this.readMode;
  }

  /** What it knows already; no GitHub call once it knows who it is. */
  async health(): Promise<HostHealth> {
    const app = this.tokens instanceof AppTokens ? this.tokens : null;
    const identify = this.identify;
    if (this.identity === undefined && identify) this.identity = await asHost(() => identify());
    return {
      status: "ok",
      auth: app ? "app" : "token",
      login: this.identity?.login ?? "",
      author: { ...(this.identity?.author ?? DEFAULT_COMMIT_AUTHOR) },
      unavailable: { ...this.sourceUnavailable(), ...(app ? app.unavailable() : {}) },
      words: { ...CHANGE_WORDS },
    };
  }

  /**
   * The repository wizard's list: a token's, every repository it can push to; the App's, every installation's
   * repositories (one it cannot list is a note). Sorted by name, at most 500 a listing (`truncated` past it).
   */
  async repos(): Promise<RepoList> {
    return asHost(() => this.reads.repos());
  }

  /**
   * One repository: a token's 404 is `exists: false`; the App cannot tell a repository it is not installed on from one
   * that does not exist, and refuses either (its suspended or moved installation too), the reason its text.
   */
  async repo(query: { slug: string }): Promise<RepoState> {
    const slug = slugOf("repo", query.slug);
    return asHost(() => this.reads.repo(slug));
  }

  /**
   * Whether the box can push to the repository, with `change` `1` open a pull request there, and with `paths` push a
   * change to those files (access.ts).
   */
  async access(query: { slug: string; change?: string | boolean; paths?: string[] }): Promise<RepoAccess> {
    const slug = slugOf("access", query.slug);
    const paths = listOf(query.paths);
    if (paths.length > ACCESS_PATHS_MAX) throw refused(`repo-host@1 access: ${paths.length} paths, at most ${ACCESS_PATHS_MAX}`);
    const long = paths.find((path) => path.length > ACCESS_PATH_CHARS);
    if (long !== undefined) throw refused(`repo-host@1 access: a path of ${long.length} characters, at most ${ACCESS_PATH_CHARS}`);
    const change = query.change === "1" || query.change === "true" || query.change === true;
    return asHost(() => this.accessRead.read(slug, change, paths));
  }

  async files(query: { slug: string; names?: string[] }): Promise<RepoFiles> {
    const slug = slugOf("files", query.slug);
    const names = listOf(query.names);
    if (names.length > MAX_FILE_NAMES) throw refused(`repo-host@1 files: ${names.length} names, at most ${MAX_FILE_NAMES}`);
    return asHost(() => this.reads.files(slug, names));
  }

  /**
   * The doctor's GitHub rows (reads.ts), then one access row per enabled repository (checks.ts' `accessRows`): without
   * a credential one failure, its hint the sealing command. Past `checksBudgetMs` it answers a transient failure.
   */
  async checks(query: { repos?: string[]; managed?: string[] }): Promise<{ checks: HostCheck[] }> {
    const repos = [...new Set(listOf(query.repos))].map((slug) => slugOf("checks", slug));
    const managed = listOf(query.managed);
    if (this.tokens.missing === true) {
      return { checks: [{ name: "github credential", level: "fail", text: this.tokens.rejectedHint ?? "no GitHub credential is sealed", about: "credential" }] };
    }
    const budget = new Budget(this.checksBudgetMs, this.now);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<never>((_resolve, reject) => {
      timer = setTimeout(() => reject(budget.late()), this.checksBudgetMs);
    });
    try {
      const rows = async (): Promise<HostCheck[]> => {
        const mode = await this.reads.checks(repos, managed, budget);
        // a credential that does not work, or an App without abox's permissions, checks no repository (the probe stopped)
        if (mode.some((row) => row.level === "fail" && (row.name === "github credential" || row.name === "github app permissions"))) return mode;
        return [...mode, ...await accessRows((slug) => this.accessRead.read(slug, true), repos, budget)];
      };
      return { checks: await Promise.race([asHost(rows), late]) };
    } finally {
      clearTimeout(timer);
    }
  }

  /** The number of the account that a login names now. */
  async account(query: { handle: string }): Promise<{ account: string }> {
    return asHost(() => this.reads.account(String(query.handle ?? "")));
  }

  async remote(query: { slug: string }): Promise<{ url: string }> {
    return { url: `https://github.com/${slugOf("remote", query.slug)}.git` };
  }

  /**
   * The token git's helper echoes, with the App token's expiry (null for a PAT). A fetch gets a read token, a push the
   * `git` one (a PAT's is the same token). `renew`: GitHub refused the last one; the App's is re-minted, a PAT has none
   * fresher so the same is answered (git does not retry it).
   */
  async credential(body: { slug: string; use: CredentialUse; renew?: boolean }): Promise<Credential> {
    const slug = slugOf("credential", body.slug);
    // only a caller that says so gets the token that can push
    if (body.use !== "fetch" && body.use !== "push") throw refused("credential: use must be fetch or push");
    const use: TokenUse = body.use === "fetch" ? "read" : "git";
    const key = `${slug}\n${use}`;
    const last = this.given.get(key);
    if (body.renew === true && last !== undefined && this.tokens.renew?.(slug, use, last.password) !== true) {
      return { ...last };
    }
    const tokens = this.tokens;
    const grant = await asHost(async () =>
      tokens.grant ? await tokens.grant(slug, use) : { token: await tokens.token(slug, use), expiresAt: null });
    const credential: Credential = {
      username: "x-access-token",
      password: grant.token,
      expires_at: grant.expiresAt === null ? null : new Date(grant.expiresAt).toISOString(),
    };
    this.given.set(key, credential);
    return { ...credential };
  }

  /**
   * An open change by exact head is `openPullForBranch`; anything else filters `listPulls` back to `since`. `signal`:
   * the request's caller gave up (serve.ts), so the paging stops.
   */
  async changes(query: ChangesQuery, signal?: AbortSignal): Promise<{ changes: Change[] }> {
    slugOf("changes", query.slug);
    const state = query.state ?? "open";
    if (query.since !== undefined && !Number.isFinite(Date.parse(query.since))) throw refused(`repo-host@1 changes: since ${JSON.stringify(query.since.slice(0, 40))} is not a time`);
    if (query.head !== undefined && state === "open") {
      const head = query.head;
      const pull = await asHost(() => this.gh.openPullForBranch(query.slug, head));
      const found = pull && (query.branch === undefined || pull.headRefName.startsWith(query.branch)) ? [pull] : [];
      return { changes: found.map((p) => changeOf(query.slug, p)) };
    }
    const pulls = await asHost(() => this.gh.listPulls(query.slug, state, query.since, signal));
    return {
      changes: pulls
        .filter((p) => (query.branch === undefined || p.headRefName.startsWith(query.branch)) && (query.head === undefined || p.headRefName === query.head))
        .map((p) => changeOf(query.slug, p)),
    };
  }

  async draft(body: { slug: string; head: string; base: string; title: string; body: string }): Promise<Change> {
    slugOf("draft", body.slug);
    return changeOf(body.slug, await asHost(() => this.gh.createDraftPr(body)));
  }

  async change(query: { id: string }): Promise<Change> {
    const { slug, number } = splitRef(query.id, "change");
    return changeOf(slug, await asHost(() => this.gh.pullState(slug, number)));
  }

  async diff(query: { id: string }): Promise<{ diff: string }> {
    const { slug, number } = splitRef(query.id, "change");
    return { diff: await asHost(() => this.gh.pullDiff(slug, number)) };
  }

  /** The review thread of an inline comment, before it. */
  async feedback(query: { id: string; before: string }): Promise<{ found: boolean; comments: Array<{ author: string; at: string; body: string }> }> {
    const { slug, number } = splitRef(query.id, "change");
    const comment = Number(INLINE_ITEM.exec(query.before)?.[1]);
    if (!Number.isSafeInteger(comment) || comment <= 0) return { found: false, comments: [] };
    const earlier = await asHost(() => this.gh.reviewThreadBefore(slug, number, comment));
    if (earlier === null) return { found: false, comments: [] };
    return { found: true, comments: earlier.map((c) => ({ author: c.author, at: c.createdAt, body: c.body })) };
  }
}

/** OPEN, CLOSED and MERGED (none: an open one, as `openPullForBranch` and `createDraftPr` answer). */
function stateOf(pull: PullSummary | PullState): ChangeState {
  const state = (pull.state ?? "OPEN").toUpperCase();
  if (state === "MERGED") return "merged";
  return state === "CLOSED" ? "closed" : "open";
}

/** A pull request as a change: its id `owner/name#N`, its number, the issue its agent branch names, the fields GitHub answered. */
function changeOf(slug: string, pull: PullSummary | PullState): Change {
  const summary = pull as Partial<PullSummary>;
  // the issue an agent branch names (agent/issue-N-…, a project's agent/PREFIX-issue-N-…): the change is the agent's
  // for that thread; a prefix naming another member by its short name leaves it out (issueRepoOf)
  const branch = agentBranchOf(pull.headRefName ?? null);
  const repo = branch === null ? null : issueRepoOf(slug, branch);
  return {
    id: `${slug}#${pull.number}`,
    url: pull.url,
    state: stateOf(pull),
    head: pull.headRefName ?? "",
    ...(typeof summary.isDraft === "boolean" ? { ready: !summary.isDraft } : {}),
    ...(summary.baseRefName ? { base: summary.baseRefName } : {}),
    ...(pull.mergedAt !== undefined ? { merged_at: pull.mergedAt } : {}),
    ...(typeof summary.isCrossRepository === "boolean" ? { cross_repository: summary.isCrossRepository } : {}),
    number: pull.number,
    ...(branch !== null && repo !== null ? { thread: `${repo}#${branch.issue}` } : {}),
    ...(summary.updatedAt ? { updated_at: summary.updatedAt } : {}),
  };
}
