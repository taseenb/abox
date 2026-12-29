import { errorMessage, isObject } from "../../lib/text.ts";
import { DEFAULT_API, rest } from "../http/rest.ts";
import { TOKEN_WINDOW } from "../http/governor.ts";
import { HostError } from "../../contracts/trigger@1/types.ts";
import { GitHubApiError, GitHubAuthError, authHint, bodyMessage, detailOf, graphqlFailure } from "../http/errors.ts";
import { earlierInThread, type ApiReviewComment, type ThreadComment } from "../events/comments.ts";
import type { LastEdit } from "../events/discovery.ts";
import { accountOf, type ApiStreamComment } from "../events/mention.ts";
import type {
  ApiAnswer, ApiComment, ApiRequest, Fetch, GitHubOptions, IssueComment, IssueDetail, IssueSummary, PullState,
  PullSummary, RestPull, StreamPage, ThreadState, TokenSource,
} from "./types.ts";
import {
  API_ANSWER_MAX_BYTES, DIFF_MEDIA_TYPE, REMEMBERED_MAX_CHARS, REMEMBERED_URLS, GRAPHQL_INT_MAX, ISSUE_QUERY, LABELLED_QUERY, MAX_PAGES,
  PULLS_MAX_PAGES, PULLS_PAGE_SIZE, STREAM_MAX_PAGES, STREAM_PAGE_SIZE, THREADS_PER_QUERY,
  keepNewest, labelsOf, nextLink, nodesOf, pullOf, sourceOf, stringOf, threadsQuery, unresolvedOnly,
} from "./queries.ts";

/** GitHub's REST and GraphQL API through Node's `fetch`: the token only in each request's Authorization header,
 * never in a log, an error or a file. */
export class GitHub {
  private readonly tokens: TokenSource;
  private readonly api: string;
  private readonly fetch?: Fetch;
  private readonly governor?: GitHubOptions["governor"];
  /** Each stream URL's last answer and its ETag, in memory, the oldest dropped past `REMEMBERED_URLS`. */
  private readonly remembered = new Map<string, { etag: string; text: string }>();

  constructor(options: GitHubOptions) {
    this.tokens = sourceOf(options);
    this.api = (options.api ?? DEFAULT_API).replace(/\/+$/, "");
    if (options.fetch !== undefined) this.fetch = options.fetch;
    if (options.governor !== undefined) this.governor = options.governor;
  }

  private urlOf(path: string): string {
    return path.startsWith(this.api + "/") ? path : `${this.api}/${path.replace(/^\/+/, "")}`;
  }

  /** The rate limit window `repo`'s answers count against: its installation's, else the token's. */
  window(repo: string | null): string {
    return this.tokens.window?.(repo) ?? TOKEN_WINDOW;
  }

  private shown(path: string): string {
    return this.urlOf(path).slice(this.api.length);
  }

  /**
   * One call as it ended; a 401 throws GitHubAuthError, after one retry when its source renewed the token. An answer
   * cut at `API_ANSWER_MAX_BYTES` is a failed one: no reader takes a part for the whole.
   */
  private async call(repo: string | null, request: ApiRequest): Promise<ApiAnswer> {
    const method = request.method ?? "GET";
    const url = this.urlOf(request.path);
    const kept = request.conditional === true ? this.remembered.get(url) : undefined;
    for (let attempt = 0; ; attempt += 1) {
      const token = await this.tokens.token(repo, "api");
      const answer = await rest(
        {
          url,
          method,
          bearer: token,
          timeoutMs: request.timeoutMs ?? 60_000,
          ...(request.body !== undefined ? { body: request.body } : {}),
          ...(request.accept !== undefined ? { accept: request.accept } : {}),
          ...(kept !== undefined ? { ifNoneMatch: kept.etag } : {}),
        },
        { maxBytes: API_ANSWER_MAX_BYTES, ...(this.fetch !== undefined ? { fetch: this.fetch } : {}) },
      );
      if (!answer.answered) {
        const why = answer.why === "timed out" ? "timed out" : errorMessage(answer.error);
        return { ok: false, status: 0, headers: new Headers(), text: "", detail: `no answer from GitHub (${why})` };
      }
      const { status, headers, text } = answer;
      this.governor?.saw(headers, this.window(repo));
      // a 304: nothing new since the answer kept (GitHub does not count it against the rate limit)
      if (status === 304 && kept !== undefined) {
        this.remember(url, kept.etag, kept.text);
        return { ok: true, status, headers, text: kept.text, detail: "" };
      }
      if (request.conditional === true && status === 200 && text !== null) this.remember(url, headers.get("etag"), text);
      // a request with a key never follows a redirect: a 3xx is a failed answer
      if (status >= 300 && status <= 399) return { ok: false, status, headers, text: "", detail: "GitHub answered a redirect" };
      if (text === null) return { ok: false, status, headers, text: "", detail: `the answer was cut at ${API_ANSWER_MAX_BYTES >> 20} MiB` };
      const ok = status >= 200 && status <= 299;
      const detail = ok ? "" : detailOf(status, text);
      if (status !== 401) return { ok, status, headers, text, detail };
      if (attempt === 0 && this.tokens.renew?.(repo, "api", token)) continue;
      throw new GitHubAuthError(`GitHub ${method} ${this.shown(request.path)} failed: ${detail}`, authHint(bodyMessage(text), this.tokens.rejectedHint));
    }
  }

  /** Keeps a stream URL's answer for its next 304: a small one with an ETag only; the oldest goes past `REMEMBERED_URLS`. */
  private remember(url: string, etag: string | null, text: string): void {
    this.remembered.delete(url);
    if (etag === null || etag === "" || text.length > REMEMBERED_MAX_CHARS) return;
    this.remembered.set(url, { etag, text });
    for (const oldest of this.remembered.keys()) {
      if (this.remembered.size <= REMEMBERED_URLS) break;
      this.remembered.delete(oldest);
    }
  }

  /** The call's body (its JSON parsed, unless `raw`); a failure throws a GitHubApiError, naming the call and what GitHub said. */
  private async answer(repo: string | null, request: ApiRequest): Promise<ApiAnswer> {
    const answer = await this.call(repo, request);
    if (answer.ok) return answer;
    throw new GitHubApiError(`GitHub ${request.method ?? "GET"} ${this.shown(request.path)} failed: ${answer.detail}`, answer);
  }

  private async json(repo: string | null, request: ApiRequest): Promise<unknown> {
    return JSON.parse((await this.answer(repo, request)).text) as unknown;
  }

  /** A GraphQL query's `data.repository`; GitHub's errors (it answers them with a 200) fail the call. */
  private async graphql(slug: string, query: string, variables: Record<string, unknown>, withNode = false): Promise<Record<string, unknown>> {
    const [owner = "", name = ""] = slug.split("/");
    const body = { query, variables: { owner, name, ...variables } };
    const doc = await this.json(slug, { method: "POST", path: "graphql", body });
    const failed = (): HostError => graphqlFailure(JSON.stringify(doc), `unexpected answer for ${slug}`);
    if (isObject(doc) && Array.isArray(doc.errors) && doc.errors.length > 0) throw failed();
    const repository = isObject(doc) && isObject(doc.data) ? doc.data.repository : null;
    if (!isObject(repository)) throw failed();
    // a top-level `node` (a comment by its id) comes with the repository's answer, as `node`
    return withNode && isObject(doc) && isObject(doc.data) ? { ...repository, node: doc.data.node } : repository;
  }

  /** A GET whose failure the caller reads (host/reads.ts); only a rejected credential throws. */
  async apiAnswer(repo: string | null, path: string, timeoutMs = 60_000): Promise<ApiAnswer> {
    return this.call(repo, { path, timeoutMs });
  }

  /** Never assume the authenticated account equals the repository owner. */
  async login(): Promise<string> {
    const user = await this.json(null, { path: "user" });
    return isObject(user) ? stringOf(user.login) : "";
  }

  /** An explicit page loop (stops early, reports a cut), oldest update first; `since` is inclusive, callers de-duplicate by id. */
  private async stream(
    slug: string,
    resource: "issues/comments" | "pulls/comments" | "issues",
    since: string,
    maxPages: number,
  ): Promise<StreamPage> {
    const items: ApiStreamComment[] = [];
    // the issues list is open ones by default: a closed issue's body still counts as it did when it was opened
    const state = resource === "issues" ? "&state=all" : "";
    for (let page = 1; page <= maxPages; page += 1) {
      const parsed = await this.json(slug, {
        path: `repos/${slug}/${resource}?since=${since}${state}&sort=updated&direction=asc&per_page=${STREAM_PAGE_SIZE}&page=${page}`,
        timeoutMs: 120_000, conditional: true,
      });
      if (!Array.isArray(parsed)) throw new Error(`unexpected ${resource} payload for ${slug}`);
      items.push(...(parsed as ApiStreamComment[]));
      if (parsed.length < STREAM_PAGE_SIZE) return { items, truncated: false };
    }
    return { items, truncated: true };
  }

  async listIssueCommentsSince(slug: string, since: string, options: { maxPages?: number } = {}): Promise<StreamPage> {
    return this.stream(slug, "issues/comments", since, options.maxPages ?? STREAM_MAX_PAGES);
  }

  async listPullCommentsSince(slug: string, since: string, options: { maxPages?: number } = {}): Promise<StreamPage> {
    return this.stream(slug, "pulls/comments", since, options.maxPages ?? STREAM_MAX_PAGES);
  }

  async listIssuesSince(slug: string, since: string, options: { maxPages?: number } = {}): Promise<StreamPage> {
    return this.stream(slug, "issues", since, options.maxPages ?? STREAM_MAX_PAGES);
  }

  /** A pull request's submitted reviews as stream comments (a review's body may hold a mention); pending ones left out. */
  async listPullReviews(slug: string, pr: number, options: { maxPages?: number } = {}): Promise<StreamPage> {
    const items: ApiStreamComment[] = [];
    for (let page = 1; page <= (options.maxPages ?? STREAM_MAX_PAGES); page += 1) {
      const parsed = await this.json(slug, {
        path: `repos/${slug}/pulls/${pr}/reviews?per_page=${STREAM_PAGE_SIZE}&page=${page}`,
        timeoutMs: 120_000,
      });
      if (!Array.isArray(parsed)) throw new Error(`unexpected reviews payload for ${slug}#${pr}`);
      for (const raw of parsed as Array<ApiStreamComment & { submitted_at?: string | null }>) {
        if (typeof raw.submitted_at !== "string" || raw.submitted_at === "") continue;
        items.push({ ...raw, created_at: raw.submitted_at, updated_at: raw.submitted_at, pull_request_url: `https://api.github.com/repos/${slug}/pulls/${pr}` });
      }
      if (parsed.length < STREAM_PAGE_SIZE) return { items, truncated: false };
    }
    return { items, truncated: true };
  }

  /** When the issue's body was last edited (GraphQL `lastEditedAt`), null when it never was. */
  async issueBodyEditedAt(slug: string, number: number): Promise<string | null> {
    const repository = await this.graphql(
      slug,
      "query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { issue(number: $number) { lastEditedAt } } }",
      { number },
    );
    const issue = isObject(repository.issue) ? repository.issue : null;
    return issue && typeof issue.lastEditedAt === "string" ? issue.lastEditedAt : null;
  }

  /**
   * Who last edited an issue's body, a comment or a review: GitHub's `editor`. `login` null when that is no person's
   * account (deleted, an App). The order of GitHub's list of edits is not documented, so it is never asked.
   */
  async lastEditor(slug: string, target: { issue: number } | { node: string }): Promise<LastEdit> {
    const FIELDS = "lastEditedAt editor { __typename login ... on User { databaseId } }";
    const repository = "issue" in target
      ? await this.graphql(slug, `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { issue(number: $number) { ${FIELDS} } } }`, { number: target.issue })
      : await this.graphql(slug, `query($owner: String!, $name: String!, $node: ID!) { repository(owner: $owner, name: $name) { id } node(id: $node) { ... on Comment { ${FIELDS} } } }`, { node: target.node }, true);
    const found = "issue" in target ? repository.issue : repository.node;
    if (!isObject(found)) return { edited: true, login: null };
    if (typeof found.lastEditedAt !== "string") return { edited: false };
    const editor = found.editor;
    // an App's login has no `[bot]` here and could be read as a person's
    if (!isObject(editor) || editor.__typename !== "User") return { edited: true, login: null };
    return { edited: true, login: stringOf(editor.login) || null, ...accountOf({ type: "User", id: editor.databaseId as number }) };
  }

  /** `null` when the comment was never seen (past the page cap, or deleted). */
  async reviewThreadBefore(
    slug: string,
    pr: number,
    commentId: number,
    options: { maxPages?: number } = {},
  ): Promise<ThreadComment[] | null> {
    const items: ApiReviewComment[] = [];
    for (let page = 1; page <= (options.maxPages ?? STREAM_MAX_PAGES); page += 1) {
      const parsed = await this.json(slug, {
        path: `repos/${slug}/pulls/${pr}/comments?sort=created&direction=asc&per_page=${STREAM_PAGE_SIZE}&page=${page}`,
        timeoutMs: 120_000,
      });
      if (!Array.isArray(parsed)) throw new Error(`unexpected pull request review comments payload for ${slug}#${pr}`);
      items.push(...(parsed as ApiReviewComment[]));
      if (parsed.length < STREAM_PAGE_SIZE || parsed.some((item) => (item as ApiReviewComment | null)?.id === commentId)) break;
    }
    if (!items.some((item) => item?.id === commentId)) return null;
    return earlierInThread(items, commentId);
  }

  async reactToIssue(slug: string, number: number, content: string): Promise<void> {
    await this.answer(slug, { method: "POST", path: `repos/${slug}/issues/${number}/reactions`, body: { content } });
  }

  async react(slug: string, commentId: number, content: string, inline: boolean): Promise<void> {
    const resource = inline ? "pulls/comments" : "issues/comments";
    await this.answer(slug, { method: "POST", path: `repos/${slug}/${resource}/${commentId}/reactions`, body: { content } });
  }

  async getIssueRoutingState(slug: string, number: number): Promise<ThreadState> {
    const issue = (await this.json(slug, { path: `repos/${slug}/issues/${number}` })) as {
      number?: unknown;
      title?: unknown;
      state?: unknown;
      labels?: unknown;
      pull_request?: unknown;
      body?: unknown;
      html_url?: unknown;
      user?: { login?: unknown } | null;
    };
    if (typeof issue.number !== "number" || (issue.state !== "open" && issue.state !== "closed")) {
      throw new Error(`unexpected issue payload for ${slug}#${number}`);
    }
    const labels = Array.isArray(issue.labels)
      ? issue.labels
          .map((label) => (typeof label === "string" ? label : (label as { name?: unknown })?.name))
          .filter((name): name is string => typeof name === "string")
      : [];
    const thread: ThreadState = {
      number: issue.number,
      title: typeof issue.title === "string" ? issue.title : "",
      state: issue.state,
      labels,
      isPull: false,
      merged: false,
      headRef: null,
      crossRepository: false,
      body: typeof issue.body === "string" ? issue.body : "",
      url: typeof issue.html_url === "string" ? issue.html_url : "",
      author: typeof issue.user?.login === "string" ? issue.user.login : "",
    };
    if (!issue.pull_request) return thread;

    const pull = (await this.json(slug, { path: `repos/${slug}/pulls/${number}` })) as {
      merged?: unknown;
      head?: { ref?: unknown; repo?: { full_name?: unknown } | null } | null;
    };
    thread.isPull = true;
    thread.merged = pull.merged === true;
    thread.headRef = typeof pull.head?.ref === "string" ? pull.head.ref : null;
    const headRepo = pull.head?.repo?.full_name;
    thread.crossRepository = typeof headRepo !== "string" || headRepo.toLowerCase() !== slug.toLowerCase();
    return thread;
  }

  /** The issue, its labels, state (`OPEN` or `CLOSED`) and its comments (`ISSUE_QUERY`, a hundred a page; `keepNewest`). */
  async viewIssue(slug: string, number: number): Promise<IssueDetail & { state: string }> {
    let detail: (IssueDetail & { state: string }) | null = null;
    let after: string | null = null;
    for (let page = 0; page < MAX_PAGES; page += 1) {
      const repository = await this.graphql(slug, ISSUE_QUERY, { number, after });
      const issue = repository.issue;
      if (!isObject(issue)) throw new HostError("refused", `GitHub has no issue ${slug}#${number}`);
      const comments = nodesOf(issue.comments).filter(isObject).map((comment): IssueComment => ({
        ...(isObject(comment.author) ? { author: { login: stringOf(comment.author.login) } } : {}),
        body: stringOf(comment.body),
        createdAt: stringOf(comment.createdAt),
      }));
      detail ??= {
        number: typeof issue.number === "number" ? issue.number : number,
        title: stringOf(issue.title),
        body: stringOf(issue.body),
        url: stringOf(issue.url),
        state: stringOf(issue.state),
        updatedAt: stringOf(issue.updatedAt),
        ...(isObject(issue.author) ? { author: { login: stringOf(issue.author.login) } } : {}),
        labels: labelsOf(issue.labels),
        comments: [],
      };
      detail.comments.push(...comments);
      if (keepNewest(detail.comments)) detail.commentsCut = true;
      const info = isObject(issue.comments) && isObject(issue.comments.pageInfo) ? issue.comments.pageInfo : {};
      if (info.hasNextPage !== true || typeof info.endCursor !== "string") break;
      after = info.endCursor;
    }
    return detail as IssueDetail & { state: string };
  }

  /**
   * Each number's state (`OPEN`, `CLOSED`, `MERGED`) by GraphQL, one alias per number, `THREADS_PER_QUERY` a call. null:
   * a number GitHub does not resolve (NOT_FOUND at its alias) or past GraphQL's Int, never asked; another error fails.
   */
  async threadStates(slug: string, numbers: readonly number[]): Promise<Map<number, string | null>> {
    const [owner = "", name = ""] = slug.split("/");
    const states = new Map<number, string | null>(numbers.map((n) => [n, null]));
    const asked = [...states.keys()].filter((n) => Number.isSafeInteger(n) && n > 0 && n <= GRAPHQL_INT_MAX);
    for (let start = 0; start < asked.length; start += THREADS_PER_QUERY) {
      const chunk = asked.slice(start, start + THREADS_PER_QUERY);
      const answer = await this.call(slug, { method: "POST", path: "graphql", body: { query: threadsQuery(chunk), variables: { owner, name } } });
      if (!answer.ok) throw new GitHubApiError(`GitHub POST /graphql failed: ${answer.detail}`, answer);
      const repository = unresolvedOnly(answer.text, answer.ok);
      if (repository === null) throw graphqlFailure(answer.text, `unexpected answer for ${slug}`);
      for (const n of chunk) {
        const node = repository[`t${n}`] as { state?: unknown } | null | undefined;
        states.set(n, typeof node?.state === "string" ? node.state.toUpperCase() : null);
      }
    }
    return states;
  }

  async openIssuesWithLabel(slug: string, label: string): Promise<IssueSummary[]> {
    const repository = await this.graphql(slug, LABELLED_QUERY, { label });
    return nodesOf(repository.issues).filter(isObject).map((issue) => ({
      number: typeof issue.number === "number" ? issue.number : 0,
      title: stringOf(issue.title),
      labels: labelsOf(issue.labels),
      updatedAt: stringOf(issue.updatedAt),
      url: stringOf(issue.url),
    }));
  }

  async comment(slug: string, number: number, body: string): Promise<string> {
    const posted = await this.json(slug, { method: "POST", path: `repos/${slug}/issues/${number}/comments`, body: { body } });
    return isObject(posted) ? stringOf(posted.html_url) : "";
  }

  /** A closed issue opened again (Issues write); a pull request is refused, never reopened. */
  async reopenIssue(slug: string, number: number): Promise<void> {
    const issue = await this.json(slug, { path: `repos/${slug}/issues/${number}` });
    if (isObject(issue) && issue.pull_request !== undefined) throw new HostError("refused", `${slug}#${number} is a pull request: abox reopens only issues`);
    await this.answer(slug, { method: "PATCH", path: `repos/${slug}/issues/${number}`, body: { state: "open" } });
  }

  async addLabel(slug: string, number: number, label: string): Promise<void> {
    await this.answer(slug, { method: "POST", path: `repos/${slug}/issues/${number}/labels`, body: { labels: [label] } });
  }

  /** A label the issue does not have (GitHub's 404) is removed already. */
  async removeLabel(slug: string, number: number, label: string): Promise<void> {
    const request: ApiRequest = { method: "DELETE", path: `repos/${slug}/issues/${number}/labels/${encodeURIComponent(label)}` };
    const answer = await this.call(slug, request);
    if (!answer.ok && answer.status !== 404) throw new GitHubApiError(`GitHub DELETE ${this.shown(request.path)} failed: ${answer.detail}`, answer);
  }

  async listLabels(slug: string): Promise<Set<string>> {
    const parsed = await this.json(slug, { path: `repos/${slug}/labels?per_page=100` });
    return new Set((Array.isArray(parsed) ? parsed : []).filter(isObject).map((entry) => stringOf(entry.name)));
  }

  /** A label of that name already there (GitHub's 422 `already_exists`) is created. */
  async createLabel(slug: string, label: string, color: string, description: string): Promise<void> {
    const request: ApiRequest = { method: "POST", path: `repos/${slug}/labels`, body: { name: label, color, description } };
    const answer = await this.call(slug, request);
    if (answer.ok || (answer.status === 422 && /already_exists/.test(answer.text))) return;
    throw new GitHubApiError(`GitHub POST ${this.shown(request.path)} failed: ${answer.detail}`, answer);
  }

  /** The open pull request whose head is `branch` of `slug` itself (a fork's of the same name is not). */
  async openPullForBranch(slug: string, branch: string): Promise<PullSummary | null> {
    const owner = slug.split("/")[0] ?? "";
    const head = encodeURIComponent(`${owner}:${branch}`);
    const parsed = await this.json(slug, { path: `repos/${slug}/pulls?head=${head}&state=open&per_page=1` });
    const first = Array.isArray(parsed) ? (parsed[0] as RestPull | undefined) : undefined;
    return first ? { number: first.number, url: first.html_url, headRefName: first.head?.ref ?? "", isDraft: first.draft === true } : null;
  }

  /**
   * `slug`'s pull requests in `state`, most recently updated first, page after page of 100 until one ends before
   * `since` (`PULLS_MAX_PAGES` without it); each number once (one updated mid-read can come twice). A caller that gave
   * up (`signal`: its request's connection closed) stops the paging before the next page.
   */
  async listPulls(slug: string, state: "open" | "all", since?: string, signal?: AbortSignal): Promise<PullSummary[]> {
    const from = since === undefined ? Number.NEGATIVE_INFINITY : Date.parse(since);
    const pulls = new Map<number, PullSummary>();
    for (let page = 1; since !== undefined || page <= PULLS_MAX_PAGES; page += 1) {
      signal?.throwIfAborted();
      const parsed = await this.json(slug, {
        path: `repos/${slug}/pulls?state=${state}&sort=updated&direction=desc&per_page=${PULLS_PAGE_SIZE}&page=${page}`,
        timeoutMs: 120_000,
      });
      if (!Array.isArray(parsed)) throw new Error(`unexpected pulls payload for ${slug}`);
      let older = false;
      for (const rest of parsed as RestPull[]) {
        if (Date.parse(rest.updated_at ?? "") < from) {
          older = true;
          continue;
        }
        if (!pulls.has(rest.number)) pulls.set(rest.number, pullOf(rest));
      }
      if (older || parsed.length < PULLS_PAGE_SIZE) break;
    }
    return [...pulls.values()];
  }

  async pullDiff(slug: string, pr: number): Promise<string> {
    return (await this.answer(slug, { path: `repos/${slug}/pulls/${pr}`, accept: DIFF_MEDIA_TYPE, timeoutMs: 120_000 })).text;
  }

  async pullState(slug: string, pr: number): Promise<PullState> {
    const rest = (await this.json(slug, { path: `repos/${slug}/pulls/${pr}` })) as RestPull;
    return {
      number: rest.number,
      url: rest.html_url,
      state: rest.merged_at ? "MERGED" : String(rest.state).toUpperCase(),
      mergedAt: rest.merged_at ?? null,
      ...(rest.head?.ref !== undefined ? { headRefName: rest.head.ref } : {}),
    };
  }

  async createDraftPr(options: {
    slug: string;
    head: string;
    base: string;
    title: string;
    body: string;
  }): Promise<PullSummary> {
    const request: ApiRequest = {
      method: "POST",
      path: `repos/${options.slug}/pulls`,
      body: { title: options.title, head: options.head, base: options.base, body: options.body, draft: true },
      timeoutMs: 120_000,
    };
    const answer = await this.call(options.slug, request);
    // GitHub's 422 "A pull request already exists for …": the head's open one is the answer (any other 422 is refused)
    const exists = answer.status === 422 && /pull request already exists/i.test(answer.text);
    if (!answer.ok && !exists) throw new GitHubApiError(`GitHub POST ${this.shown(request.path)} failed: ${answer.detail}`, answer);
    const created = answer.ok ? (JSON.parse(answer.text) as unknown) : null;
    if (isObject(created) && typeof created.number === "number") {
      return { number: created.number, url: stringOf(created.html_url), headRefName: options.head, isDraft: true };
    }
    const existing = await this.openPullForBranch(options.slug, options.head);
    if (!existing) throw new Error(`GitHub POST /repos/${options.slug}/pulls answered no pull request`);
    return existing;
  }

  /** A paged list's comments, following GitHub's Link pages (`MAX_PAGES` at most; `keepNewest`). */
  private async apiList(slug: string, path: string): Promise<ApiComment[]> {
    const items: ApiComment[] = [];
    let next: string | null = `${path}?per_page=100`;
    for (let page = 0; next !== null && page < MAX_PAGES; page += 1) {
      const answer = await this.answer(slug, { path: next, timeoutMs: 120_000 });
      const parsed = JSON.parse(answer.text) as unknown;
      if (!Array.isArray(parsed)) throw new Error(`unexpected list payload for ${path}`);
      for (const item of parsed) if (isObject(item)) items.push(item as unknown as ApiComment);
      keepNewest(items);
      next = nextLink(answer.headers);
    }
    return items;
  }

  async conversationComments(slug: string, number: number): Promise<ApiComment[]> {
    return this.apiList(slug, `repos/${slug}/issues/${number}/comments`);
  }
}
