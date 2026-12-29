/** The GitHub client's helpers (client.ts): queries and answer reading (errors: http/errors.ts; a PAT's token source: auth/token.ts). */
import type { CommitAuthor } from "../../contracts/repo-host@1/types.ts";
import { isObject } from "../../lib/text.ts";
import { PatTokens } from "../auth/token.ts";
import type { IssueLabel, PullSummary, RestPull, TokenSource } from "./types.ts";

export const PULLS_PAGE_SIZE = 100;
export const STREAM_PAGE_SIZE = 100;
export const STREAM_MAX_PAGES = 10;
/** The most pages `listPulls` reads without `since` (1,000 pull requests, the most recently updated). */
export const PULLS_MAX_PAGES = 10;
/** The largest answer of one call read; a larger one is cut, and the call fails (`GitHub.call`). */
export const API_ANSWER_MAX_BYTES = 32 * 1024 * 1024;

/** How many stream URLs keep their last answer for a 304 (an idle repository asks the same three each minute). */
export const REMEMBERED_URLS = 300;
/** A stream answer longer than this is not kept: an idle repository's page is empty or holds its last item. */
export const REMEMBERED_MAX_CHARS = 64 * 1024;

/** At most this many numbers one GraphQL call of `threadStates` asks (GitHub's node limit is far above it). */
export const THREADS_PER_QUERY = 100;

/** GraphQL's Int: a larger number is no issue's, and would fail the whole query. */
export const GRAPHQL_INT_MAX = 2 ** 31 - 1;

/** The most pages a paged read follows (`apiList`, `viewIssue`'s comments): 5,000 items. */
export const MAX_PAGES = 50;

/**
 * The most text of a conversation's comments kept, in bytes: far more than a prompt takes, and within the core's bound
 * on an answer even when JSON escapes every character. Anybody can comment, so a thread has no size of its own.
 */
const CONVERSATION_MAX_BYTES = 8 * 1024 * 1024;

/** Drops a conversation's oldest comments (the first) past `CONVERSATION_MAX_BYTES` of text; whether it dropped any. */
export function keepNewest(comments: { body?: string | null }[]): boolean {
  let from = comments.length;
  for (let size = 0; from > 0; from -= 1) {
    size += Buffer.byteLength(comments[from - 1]?.body ?? "");
    if (size > CONVERSATION_MAX_BYTES) break;
  }
  comments.splice(0, from);
  return from > 0;
}

/** One line (gh-calls.txt and the harness's log hold a call per line): an `issueOrPullRequest` alias `tN` per number. */
export function threadsQuery(numbers: readonly number[]): string {
  const fields = numbers.map((n) => `t${n}: issueOrPullRequest(number: ${n}) { ... on Issue { state } ... on PullRequest { state } }`);
  return `query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { ${fields.join(" ")} } }`;
}

/** One issue, its labels and a page of its comments (`viewIssue`). */
export const ISSUE_QUERY =
  "query($owner: String!, $name: String!, $number: Int!, $after: String) { repository(owner: $owner, name: $name) { " +
  "issue(number: $number) { number title body url state updatedAt author { login } labels(first: 100) { nodes { name } } " +
  "comments(first: 100, after: $after) { nodes { author { login } body createdAt } pageInfo { hasNextPage endCursor } } } } }";

/** The open issues with a label, the newest first, a hundred at most (`openIssuesWithLabel`). */
export const LABELLED_QUERY =
  "query($owner: String!, $name: String!, $label: String!) { repository(owner: $owner, name: $name) { " +
  "issues(first: 100, states: OPEN, labels: [$label], orderBy: {field: CREATED_AT, direction: DESC}) { " +
  "nodes { number title url updatedAt labels(first: 100) { nodes { name } } } } } }";

/** The answer's `data.repository` when ok or failed only on NOT_FOUND at `tN` aliases; else null. */
export function unresolvedOnly(text: string, ok: boolean): Record<string, unknown> | null {
  let parsed: { data?: { repository?: unknown }; errors?: unknown } | null;
  try {
    parsed = JSON.parse(text) as typeof parsed;
  } catch {
    return null;
  }
  const repository = parsed?.data?.repository;
  if (repository === null || typeof repository !== "object" || Array.isArray(repository)) return null;
  const errors = parsed?.errors;
  if (ok && errors === undefined) return repository as Record<string, unknown>;
  const unresolved = (e: { type?: unknown; path?: unknown }): boolean =>
    e?.type === "NOT_FOUND" && Array.isArray(e.path) && e.path.length === 2 && e.path[0] === "repository" && /^t[0-9]+$/.test(String(e.path[1]));
  return Array.isArray(errors) && errors.length > 0 && errors.every(unresolved) ? (repository as Record<string, unknown>) : null;
}

export function sourceOf(options: { token?: string; tokens?: TokenSource }): TokenSource {
  if (options.tokens) return options.tokens;
  if (options.token !== undefined) return new PatTokens(options.token);
  throw new Error("a GitHub client needs a token or a token source");
}

/** A Link header's `rel="next"` (null: the last page). */
export function nextLink(headers: Headers): string | null {
  for (const part of (headers.get("link") ?? "").split(",")) {
    const match = /<([^>]+)>\s*;\s*rel="next"/.exec(part);
    if (match?.[1]) return match[1];
  }
  return null;
}

export const stringOf = (value: unknown): string => (typeof value === "string" ? value : "");

export const nodesOf = (value: unknown): unknown[] => (isObject(value) && Array.isArray(value.nodes) ? value.nodes : []);
export const labelsOf = (value: unknown): IssueLabel[] =>
  nodesOf(value).filter(isObject).map((label) => ({ name: stringOf(label.name) }));


export const DIFF_MEDIA_TYPE = "application/vnd.github.diff";

/** The author of agentd's commits for a token (the App's are its bot's): GitHub shows the address. */
export const DEFAULT_COMMIT_AUTHOR: CommitAuthor = { name: "abox", email: "noreply@abox.my" };

/** A REST pull request as the change's fields name it: MERGED when merged, its head another repository's when a fork's (or a deleted one's). */
export function pullOf(rest: RestPull): PullSummary {
  const own = (rest.base?.repo?.full_name ?? "").toLowerCase();
  const head = rest.head?.repo?.full_name?.toLowerCase();
  return {
    number: rest.number,
    url: rest.html_url,
    headRefName: rest.head?.ref ?? "",
    isDraft: rest.draft === true,
    state: rest.merged_at ? "MERGED" : String(rest.state).toUpperCase(),
    mergedAt: rest.merged_at ?? null,
    ...(rest.base?.ref ? { baseRefName: rest.base.ref } : {}),
    isCrossRepository: head === undefined || head !== own,
    ...(typeof rest.updated_at === "string" ? { updatedAt: rest.updated_at } : {}),
  };
}
