/** The shapes the GitHub client (client.ts) answers and asks: issues, pull requests, comments, its token source. */
import type { ApiStreamComment } from "../events/mention.ts";
import type { Fetch } from "../http/rest.ts";

export interface IssueLabel {
  name: string;
}

export interface IssueSummary {
  number: number;
  title: string;
  labels: IssueLabel[];
  updatedAt: string;
  url: string;
}

export interface IssueComment {
  author?: { login?: string };
  body?: string;
  createdAt?: string;
}

export interface IssueDetail extends IssueSummary {
  body: string;
  author?: { login?: string };
  comments: IssueComment[];
  /** The oldest comments were left out (`keepNewest`). */
  commentsCut?: boolean;
}

export interface PullSummary {
  number: number;
  url: string;
  headRefName: string;
  isDraft: boolean;
  state?: string;
  mergedAt?: string | null;
  baseRefName?: string;
  isCrossRepository?: boolean;
  /** When it last changed (ISO 8601): the REST list's `updated_at`. */
  updatedAt?: string;
}

/** A pull request as GitHub's REST list answers it (`GET /repos/O/R/pulls`): the fields `listPulls` reads. */
export interface RestPull {
  number: number;
  html_url: string;
  state: string;
  draft?: boolean;
  merged_at?: string | null;
  updated_at?: string;
  head?: { ref?: string; repo?: { full_name?: string } | null };
  base?: { ref?: string; repo?: { full_name?: string } | null };
}
export interface PullState {
  number: number;
  url: string;
  state: string;
  mergedAt?: string | null;
  headRefName?: string;
}

export interface ApiComment {
  id: number;
  body?: string | null;
  user?: { login?: string | null } | null;
  created_at?: string | null;
  submitted_at?: string | null;
  state?: string | null;
  path?: string | null;
  line?: number | null;
}

/** A pull request is an issue in the API: `labels` and state from the issue, `headRef`/`merged` from the pull. */
export interface ThreadState {
  number: number;
  title: string;
  state: "open" | "closed";
  labels: string[];
  isPull: boolean;
  merged: boolean;
  headRef: string | null;
  /** A fork's (or deleted) head branch proves nothing: anyone can name it like the agent's. */
  crossRepository: boolean;
  /** The issue's text, link and author, from the same answer ("" when it has none). */
  body: string;
  url: string;
  author: string;
}

export interface StreamPage {
  items: ApiStreamComment[];
  truncated: boolean;
}
/**
 * `api` for API calls, `read` for a clone or a fetch, `git` for a push. A token serves them all; a
 * GitHub App's are narrowed to one repository and one use.
 */
export type TokenUse = "api" | "git" | "read";

/**
 * Asked on every call so a source can renew an hour-lived token. `repo` null: no repository, which only a personal
 * access token can answer.
 */
export interface TokenSource {
  token(repo: string | null, use: TokenUse): Promise<string>;
  /** `token` and when it expires (ms since the epoch), for a source whose tokens do (a GitHub App's). */
  grant?(repo: string | null, use: TokenUse): Promise<{ token: string; expiresAt: number }>;
  /** GitHub refused `token` (401): drop it; true when asking again could yield a better one. */
  renew?(repo: string | null, use: TokenUse, token: string): boolean;
  /** What the admin reads and does when GitHub refuses the credential (an `auth` HostError's `hint`). */
  readonly rejectedHint?: string;
  /** No credential is sealed: every call fails, `rejectedHint` the command that seals one. */
  readonly missing?: boolean;
  /**
   * The rate limit window an answer for `repo` counts against (http/governor.ts): its App installation's,
   * once known; null or none: the token's single one.
   */
  window?(repo: string | null): string | null;
}

/** One API call as it ended (status 0: no answer), with what it said of a failure. */
export interface ApiAnswer {
  ok: boolean;
  status: number;
  headers: Headers;
  text: string;
  detail: string;
}
/** How a call reaches GitHub (http/rest.ts): Node's `fetch` by default; the tests' fake answers in process. */
export type { Fetch };

export interface GitHubOptions {
  token?: string;
  tokens?: TokenSource;
  /** GitHub's API: https://api.github.com by default. */
  api?: string;
  fetch?: Fetch;
  /** Sees every answer's rate headers and the window it counts against: the source's `next_ms` (http/governor.ts). */
  governor?: { saw(headers: Headers, window: string): void };
}
export interface ApiRequest {
  method?: "GET" | "POST" | "PATCH" | "DELETE";
  path: string;
  body?: unknown;
  accept?: string;
  timeoutMs?: number;
  /** A stream URL: its last ETag is sent, and a 304 answers that answer again (client.ts `remembered`). */
  conditional?: boolean;
}
