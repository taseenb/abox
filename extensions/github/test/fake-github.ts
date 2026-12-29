import { appendFileSync, existsSync, readFileSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { DIFF_MEDIA_TYPE, ISSUE_QUERY, LABELLED_QUERY } from "../src/api/queries.ts";
import type { Fetch } from "../src/api/types.ts";

/**
 * A repository of gh-repos.json, the chassis's reads' fixture: `files` its root files (a text, or `{base64}` bytes),
 * `dirs` its root folders, `empty` no commit yet.
 */
export interface FakeGhRepo {
  full_name: string;
  default_branch?: string;
  private?: boolean;
  permissions?: { push?: boolean };
  owner?: { login: string };
  files?: Record<string, string | { base64: string }>;
  dirs?: string[];
  empty?: boolean;
}

/** gh-repos.json's default: acme/web, public, pushable, a package.json and a src/ at its root. */
export const DEFAULT_GH_REPOS: FakeGhRepo[] = [
  {
    full_name: "acme/web",
    default_branch: "main",
    private: false,
    permissions: { push: true },
    owner: { login: "acme" },
    files: { "package.json": '{"scripts":{"test":"node --test"}}\n' },
    dirs: ["src"],
  },
];

/** The token of a personal access token's box; the GitHub App's tokens are `ghs_appTest` and ten digits. */
export const FAKE_PAT = "test-gh-token";

/**
 * A call as gh-calls.txt holds it, one line: the method and the path below the API (its query too), the media type when
 * not JSON's, and the JSON body without its `body` (a comment's or a pull request's text, in gh-writes.jsonl).
 */
export function callLine(method: string, path: string, accept: string | null, body: unknown): string {
  let line = `${method} ${path}`;
  if (accept !== null && accept !== "application/vnd.github+json") line += ` accept=${accept}`;
  if (body !== null && typeof body === "object" && !Array.isArray(body)) {
    const { body: _text, ...rest } = body as Record<string, unknown>;
    if (Object.keys(rest).length > 0) line += ` ${JSON.stringify(rest)}`;
  }
  return line;
}

/** A call's end: its status and body (a JSON value, or a text), the headers it adds. */
class Answer {
  readonly status: number;
  readonly body: unknown;
  readonly headers: Record<string, string>;

  constructor(status: number, body: unknown, headers: Record<string, string> = {}) {
    this.status = status;
    this.body = body;
    this.headers = headers;
  }
}

/**
 * The fake GitHub API of the e2e harness and the github extension's tests, run in the test process: GitHub's server
 * calls it as it would `fetch` (`Fetch`), the token in the Authorization header, its fixtures in `dir`. It serves reads
 * from fixture files and records every call (gh-calls.txt, a line each: `callLine`) and every write (side files for the
 * assertions, and gh-writes.jsonl for the goldens: the method, the path, the body and the status). The chassis's reads
 * (never agentd's) answer from gh-user.json (`GET /user`: `login`, `scopes`, `expires`; default the login bot with the
 * repo scope) and gh-repos.json (`FakeGhRepo`s). Synchronous: each call reads and writes its small files whole before
 * the next starts.
 */
export function fakeGitHub(dir: string): Fetch {
  return async (url, init) => {
    const method = (init.method ?? "GET").toUpperCase();
    const headers = new Headers(init.headers);
    const target = new URL(url);
    const path = target.pathname + target.search;
    const text = typeof init.body === "string" ? init.body : "";
    let body: unknown = null;
    if (text !== "") body = JSON.parse(text) as unknown;
    let write = false;
    let answer: Answer;
    try {
      answer = respond();
    } catch (error) {
      if (!(error instanceof Answer)) throw error;
      answer = error;
    }
    if (write) {
      const entry: Record<string, unknown> = { method, path, ...(body !== null ? { body } : {}), status: answer.status };
      appendFileSync(join(dir, "gh-writes.jsonl"), JSON.stringify(entry) + "\n");
    }
    const isText = typeof answer.body === "string";
    return new Response(isText ? (answer.body as string) : JSON.stringify(answer.body), {
      status: answer.status,
      headers: { "Content-Type": isText ? "text/plain" : "application/json", ...answer.headers },
    });

    function respond(): Answer {
      const fail = (status: number, message: string): never => {
        throw new Answer(status, { message, documentation_url: "https://docs.github.com/rest", status: String(status) });
      };
      // a personal access token box's token, or one the GitHub App minted (logged with the call, so a test can
      // see which repository's token each call carried)
      // git's push check (the access read): the credential as basic auth, the status from gh-repos.json's push
      const basic = /^Basic (.*)$/.exec(headers.get("authorization") ?? "")?.[1];
      const refs = /^\/([^/]+\/[^/]+)\.git\/info\/refs$/.exec(target.pathname);
      if (basic !== undefined || refs !== null) {
        const password = Buffer.from(basic ?? "", "base64").toString("utf8").replace(/^[^:]*:/, "");
        if (refs === null || (password !== FAKE_PAT && !/^ghs_appTest[0-9]{10}$/.test(password))) throw new Answer(401, "Invalid username or token.");
        appendFileSync(join(dir, "gh-calls.txt"), `${method} ${path}\n`);
        const reposFile = join(dir, "gh-repos.json");
        const known = existsSync(reposFile) ? (JSON.parse(readFileSync(reposFile, "utf8")) as FakeGhRepo[]) : DEFAULT_GH_REPOS;
        const found = known.find((r) => r.full_name.toLowerCase() === (refs[1] ?? "").toLowerCase());
        // one gh-repos.json does not name: the e2e rig's own when its local remote serves it (OWNER__NAME.git in this
        // folder, agentd's ABOX_AGENTD_GIT_REMOTE), which the box pushes to; else GitHub's 404
        if (found === undefined && existsSync(join(dir, `${(refs[1] ?? "").replace("/", "__")}.git`))) throw new Answer(200, "001f# service=git-receive-pack\n0000");
        if (found === undefined) throw new Answer(404, "Repository not found.");
        if (!(found.permissions && found.permissions.push)) throw new Answer(403, "Permission denied.");
        throw new Answer(200, "001f# service=git-receive-pack\n0000");
      }
      const token = /^Bearer (.*)$/.exec(headers.get("authorization") ?? "")?.[1] ?? "";
      const appToken = /^ghs_appTest[0-9]{10}$/.test(token);
      if (token !== FAKE_PAT && !appToken) throw new Answer(400, { message: "missing or wrong token: " + String(token) });
      const line = callLine(method, path, headers.get("accept"), body);
      appendFileSync(join(dir, "gh-calls.txt"), line + "\n");
      if (appToken) appendFileSync(join(dir, "gh-app-tokens.txt"), token + " " + line + "\n");
      const read = <T>(name: string, fallback: T): T => {
        const file = join(dir, name);
        return existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as T) : fallback;
      };
      const writeJson = (file: string, value: unknown): void => writeFileSync(file, JSON.stringify(value, null, 2) + "\n");
      const slugMatch = /^\/repos\/([^/]+\/[^/?]+)/.exec(target.pathname);
      const variables = (body as { variables?: Record<string, unknown> } | null)?.variables ?? {};
      const repo = slugMatch?.[1] ?? (typeof variables.owner === "string" ? `${variables.owner}/${String(variables.name)}` : undefined);
      // a fixture of one repository (NAME-owner_name.json) when it has one, else the shared one (NAME.json)
      const repoKey = "-" + (repo ?? "o/r").replace(/[^A-Za-z0-9]+/g, "_");
      const repoFile = (name: string): string => join(dir, name.replace(/\.(json|txt)$/, "") + repoKey + (name.endsWith(".txt") ? ".txt" : ".json"));
      const fileOf = (name: string): string => (existsSync(repoFile(name)) ? repoFile(name) : join(dir, name));
      const readRepo = <T>(name: string, fallback: T): T => {
        const file = fileOf(name);
        return existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as T) : fallback;
      };
      const writeRepo = (name: string, value: unknown): void => writeJson(fileOf(name), value);
      const rateFile = join(dir, "rate-limit.json");
      if (existsSync(rateFile)) {
        const rule = JSON.parse(readFileSync(rateFile, "utf8")) as { match: string; status?: number; message?: string };
        if (line.includes(rule.match)) fail(rule.status ?? 403, rule.message || "API rate limit exceeded for this token");
      }
      // The GitHub writes, for the goldens: every call but a GET and a GraphQL query, that reached this point (polls and
      // rate-limited calls are not recorded).
      const query = typeof (body as { query?: unknown } | null)?.query === "string" ? ((body as { query: string }).query) : null;
      write = method !== "GET" && !(target.pathname === "/graphql" && query !== null && /^query\b/.test(query));
      const params = target.searchParams;
      const perPage = Number(params.get("per_page") || 30);
      const page = Number(params.get("page") || 1);
      const paged = <T>(items: T[]): T[] => items.slice((page - 1) * perPage, page * perPage);
      const ghRepos = (): FakeGhRepo[] =>
        read("gh-repos.json", DEFAULT_GH_REPOS).slice().sort((x, y) => (x.full_name.toLowerCase() < y.full_name.toLowerCase() ? -1 : 1));
      const restRepo = (r: FakeGhRepo): Record<string, unknown> => ({
        full_name: r.full_name,
        default_branch: r.default_branch ?? "main",
        private: !!r.private,
        owner: { login: (r.owner && r.owner.login) || (r.full_name.split("/")[0] as string) },
        permissions: { push: !!(r.permissions && r.permissions.push) },
      });
      const p = target.pathname;

      // Who the token is (login() and the chassis's checks), with GitHub's scope and expiry headers.
      if (method === "GET" && p === "/user") {
        // scopes null: a fine-grained token's answer, no scopes header
        const user = read<{ login?: string; scopes?: string | null; expires?: string }>("gh-user.json", {});
        throw new Answer(200, { login: user.login ?? "bot" }, {
          ...(user.scopes === null ? {} : { "X-OAuth-Scopes": user.scopes ?? "repo" }),
          ...(user.expires ? { "GitHub-Authentication-Token-Expiration": user.expires } : {}),
        });
      }
      // The repositories it reaches, a page at a time.
      if (method === "GET" && p === "/user/repos") {
        if (existsSync(join(dir, "fail-user-repos"))) fail(403, "Resource not accessible by personal access token");
        throw new Answer(200, paged(ghRepos()).map(restRepo));
      }
      if (method === "POST" && p === "/graphql") return graphql(query ?? "");

      // The chassis's reads of one repository (reads.ts): the repository, its root, a root file's base64 text (a line
      // feed every 60 characters, as GitHub's).
      const repoPath = /^\/repos\/([^/]+\/[^/]+)$/.exec(p);
      const contentsPath = /^\/repos\/([^/]+\/[^/]+)\/contents\/(.*)$/.exec(p);
      if (method === "GET" && (repoPath || contentsPath)) {
        const slug = ((repoPath || contentsPath) as RegExpExecArray)[1] as string;
        const r = ghRepos().find((entry) => entry.full_name.toLowerCase() === slug.toLowerCase()) ?? fail(404, "Not Found");
        if (repoPath) throw new Answer(200, restRepo(r));
        if (r.empty) fail(404, "This repository is empty.");
        const files = r.files || {};
        const name = (contentsPath as RegExpExecArray)[2] as string;
        if (name === "") {
          const entries = [...(r.dirs || []).map((n) => ({ type: "dir", name: n })), ...Object.keys(files).map((n) => ({ type: "file", name: n }))];
          throw new Answer(200, entries.sort((x, y) => (x.name < y.name ? -1 : 1)));
        }
        if (!Object.prototype.hasOwnProperty.call(files, name)) fail(404, "Not Found");
        const value = files[name] as string | { base64: string };
        const encoded = (typeof value === "string" ? Buffer.from(value, "utf8").toString("base64") : value.base64).replace(/(.{60})/g, "$1\n");
        throw new Answer(200, { type: "file", name, encoding: "base64", content: encoded + "\n" });
      }
      // Reactions: a POST records the target and content; "fail-reactions" makes it fail.
      if (method === "POST" && /\/reactions$/.test(p)) {
        if (existsSync(join(dir, "fail-reactions"))) fail(403, "Forbidden");
        appendFileSync(join(dir, "reactions.txt"), p.slice(1) + " content=" + String((body as { content?: unknown }).content) + "\n");
        throw new Answer(201, {});
      }
      // The two comment streams: issue/PR conversation comments and inline review comments.
      type Stamped = { id: number; updated_at?: string; created_at?: string };
      // each with its GraphQL id, as GitHub's: here the fixture that holds it and its id in there (`editsOf`)
      const withNodes = (name: string): Stamped[] => readRepo<Stamped[]>(name, []).map((item) => ({ ...item, node_id: `${name}:${item.id}` }));
      if (method === "GET" && /^\/repos\/[^/]+\/[^/]+\/(issues|pulls)\/comments$/.test(p)) {
        const kind = p.includes("/pulls/") ? "pulls" : "issues";
        const since = Date.parse(params.get("since") || "1970-01-01T00:00:00Z");
        const stamp = (item: Stamped): number => Date.parse(item.updated_at || item.created_at || "");
        const items = withNodes("stream-" + kind + ".json")
          .filter((item) => stamp(item) >= since)
          .sort((x, y) => stamp(x) - stamp(y) || x.id - y.id);
        throw new Answer(200, paged(items));
      }
      // The issues list (an issue's body may hold a mention): stream-bodies.json, by update, from `since`.
      if (method === "GET" && /^\/repos\/[^/]+\/[^/]+\/issues$/.test(p) && params.has("since")) {
        const since = Date.parse(params.get("since") || "1970-01-01T00:00:00Z");
        const stamp = (item: Stamped): number => Date.parse(item.updated_at || item.created_at || "");
        const items = readRepo<Stamped[]>("stream-bodies.json", [])
          .filter((item) => stamp(item) >= since)
          .sort((x, y) => stamp(x) - stamp(y) || x.id - y.id);
        throw new Answer(200, paged(items));
      }
      // The pull requests, as the REST list answers them (listPulls, openPullForBranch's `head`): the most recently
      // updated first, paged. An entry's `updatedAt` is its update time, else prs.json's last write (any change to the
      // table updates them all).
      const own = repo ?? "o/r";
      const restPulls = (): Record<string, any>[] => {
        const file = fileOf("prs.json");
        const written = existsSync(file) ? statSync(file).mtime.toISOString() : new Date(0).toISOString();
        return readRepo<Record<string, any>[]>("prs.json", []).map((pr) => {
          const state = String(pr.state || "OPEN").toUpperCase();
          const updated = String(pr.updatedAt || written);
          return {
            number: pr.number,
            html_url: pr.url,
            title: pr.title || "Draft",
            state: state === "OPEN" ? "open" : "closed",
            draft: !!pr.isDraft,
            merged: state === "MERGED" || !!pr.mergedAt,
            merged_at: pr.mergedAt || (state === "MERGED" ? updated : null),
            updated_at: updated,
            head: { ref: pr.headRefName, repo: { full_name: pr.isCrossRepository ? "someone-else/" + own.split("/")[1] : own } },
            base: { ref: pr.baseRefName || "main", repo: { full_name: own } },
          };
        });
      };
      if (method === "GET" && /^\/repos\/[^/]+\/[^/]+\/pulls$/.test(p)) {
        const wanted = params.get("state") || "open";
        const head = params.get("head");
        const shown = restPulls()
          .filter((r) => (wanted === "all" || r.state === wanted) && (head === null || `${own.split("/")[0]}:${r.head.ref}` === head))
          .sort((x, y) => Date.parse(y.updated_at) - Date.parse(x.updated_at) || y.number - x.number);
        throw new Answer(200, paged(shown));
      }
      // A conversation's comments (conversationComments: a reply's `once`), as the comment POSTs posted them.
      const conversationMatch = /^\/repos\/[^/]+\/[^/]+\/issues\/(\d+)\/comments$/.exec(p);
      if (method === "GET" && conversationMatch) throw new Answer(200, readRepo<unknown[]>("conversation-" + conversationMatch[1] + ".json", []));
      // The review comments of one pull request, oldest first (the thread of an inline mention).
      const reviewMatch = /^\/repos\/[^/]+\/[^/]+\/pulls\/(\d+)\/comments$/.exec(p);
      if (method === "GET" && reviewMatch) {
        const items = readRepo<Stamped[]>("review-comments-" + reviewMatch[1] + ".json", []).sort((x, y) => x.id - y.id);
        throw new Answer(200, paged(items));
      }
      // A pull request's submitted reviews (a review's body may hold a mention): reviews-N.json, by id.
      const reviewsMatch = /^\/repos\/[^/]+\/[^/]+\/pulls\/(\d+)\/reviews$/.exec(p);
      if (method === "GET" && reviewsMatch) {
        const items = withNodes("reviews-" + reviewsMatch[1] + ".json").sort((x, y) => x.id - y.id);
        throw new Answer(200, paged(items));
      }
      // An issue and a pull request (routing, pullState), a pull request's diff (its media type).
      const threadMatch = method === "GET" && /^\/repos\/[^/]+\/[^/]+\/(issues|pulls)\/(\d+)$/.exec(p);
      if (threadMatch) {
        const number = Number(threadMatch[2]);
        const issue = readRepo<Record<string, any>[]>("issues.json", []).find((entry) => entry.number === number);
        const pull = restPulls().find((entry) => entry.number === number);
        if (threadMatch[1] === "pulls") {
          if (headers.get("accept") === DIFF_MEDIA_TYPE) {
            const file = fileOf("pr-diff.txt");
            throw new Answer(200, (existsSync(file) ? readFileSync(file, "utf8") : "") + "\n");
          }
          throw new Answer(200, pull ?? fail(404, "Not Found"));
        }
        if (issue) {
          throw new Answer(200, { number, title: issue.title, state: String(issue.state || "OPEN").toLowerCase(), labels: issue.labels || [], ...(issue.url ? { html_url: issue.url } : {}) });
        }
        if (pull) throw new Answer(200, { number, title: pull.title, state: pull.state, labels: [], pull_request: { url: pull.html_url } });
        fail(404, "Not Found");
      }
      type Labelled = { number: number; state?: string; labels?: Array<{ name: string }> };
      // a conversation's comment, kept for its reads (the issue's and the pull request's are one conversation)
      const converse = (number: string, text: string): void => {
        const conversation = readRepo<Array<{ id: number }>>("conversation-" + number + ".json", []);
        conversation.push({ id: conversation.length + 1, body: text, user: { login: "bot" } } as { id: number });
        writeJson(repoFile("conversation-" + number + ".json"), conversation);
      };
      // A conversation comment (an issue's, a pull request's: one endpoint): comments.txt and comment-targets.txt hold
      // each, pr-comments.txt those on a pull request too.
      const commentMatch = method === "POST" && /^\/repos\/[^/]+\/[^/]+\/issues\/(\d+)\/comments$/.exec(p);
      if (commentMatch) {
        const number = commentMatch[1] as string;
        const text = String((body as { body?: unknown }).body ?? "");
        const isPull = restPulls().some((entry) => entry.number === Number(number));
        if (isPull && existsSync(join(dir, "fail-pr-comment"))) {
          unlinkSync(join(dir, "fail-pr-comment"));
          fail(500, "pr comment failed for test");
        }
        converse(number, text);
        appendFileSync(join(dir, "comments.txt"), text);
        appendFileSync(join(dir, "comment-targets.txt"), "\u0001TARGET " + number + "\u0001\n" + text + "\n");
        if (isPull) appendFileSync(join(dir, "pr-comments.txt"), "PR " + number + "\n" + text + "\n");
        // GitHub's shape: the comment's numeric id, and its link ending #issuecomment-ID (the source's Posted.id)
        const seq = join(dir, "comment-seq");
        const id = (existsSync(seq) ? Number(readFileSync(seq, "utf8")) : 0) + 1;
        writeFileSync(seq, String(id));
        // each comment's text and issue, by its id (comment-texts.json)
        const texts = read<Record<string, { number: number; text: string }>>("comment-texts.json", {});
        texts[String(id)] = { number: Number(number), text };
        writeJson(join(dir, "comment-texts.json"), texts);
        throw new Answer(201, { id, html_url: "https://github.com/" + own + "/issues/" + number + "#issuecomment-" + id });
      }
      // An issue's state set (trigger@1's reopen): issues.json's issue and view.json take it; reopened.txt records it.
      const stateMatch = method === "PATCH" && /^\/repos\/[^/]+\/[^/]+\/issues\/(\d+)$/.exec(p);
      if (stateMatch) {
        const number = Number(stateMatch[1]);
        const state = String((body as { state?: unknown }).state ?? "").toUpperCase();
        const issues = readRepo<Labelled[]>("issues.json", []);
        if (!issues.some((issue) => issue.number === number)) fail(404, "Not Found");
        for (const issue of issues) if (issue.number === number) issue.state = state;
        writeRepo("issues.json", issues);
        const view = readRepo<Record<string, any>>("view.json", {});
        if (view.number === undefined || view.number === number) writeRepo("view.json", { ...view, state });
        appendFileSync(join(dir, "reopened.txt"), number + " " + state + "\n");
        throw new Answer(200, { number, state: state.toLowerCase() });
      }
      // An issue's labels: added (a POST), removed (a DELETE of one); labels.txt records each (NUMBER --add-label NAME, NUMBER --remove-label NAME).
      const labelsMatch = /^\/repos\/[^/]+\/[^/]+\/issues\/(\d+)\/labels(?:\/([^/]+))?$/.exec(p);
      if (labelsMatch && (method === "POST" || method === "DELETE")) {
        const number = Number(labelsMatch[1]);
        const add = method === "POST" ? String(((body as { labels?: unknown[] }).labels ?? [])[0]) : undefined;
        const remove = method === "DELETE" ? decodeURIComponent(labelsMatch[2] ?? "") : undefined;
        const issues = readRepo<Labelled[]>("issues.json", []);
        for (const issue of issues) {
          if (issue.number !== number) continue;
          const labels = new Set((issue.labels || []).map((label) => label.name));
          if (add) labels.add(add);
          if (remove) labels.delete(remove);
          issue.labels = [...labels].map((name) => ({ name }));
        }
        writeRepo("issues.json", issues);
        appendFileSync(join(dir, "labels.txt"), `${number} ${add !== undefined ? "--add-label " + add : "--remove-label " + remove}\n`);
        throw new Answer(method === "POST" ? 200 : 204, method === "POST" ? [] : "");
      }
      if (method === "GET" && /^\/repos\/[^/]+\/[^/]+\/labels$/.test(p)) throw new Answer(200, readRepo("labels.json", []));
      if (method === "POST" && /^\/repos\/[^/]+\/[^/]+\/labels$/.test(p)) {
        const fields = body as { name: string; color: string; description: string };
        const labels = readRepo<Array<{ name: string | undefined }>>("labels.json", []);
        labels.push({ name: fields.name });
        writeRepo("labels.json", labels);
        appendFileSync(join(dir, "label-create.txt"), `${fields.name} ${fields.color} ${fields.description}\n`);
        throw new Answer(201, { name: fields.name });
      }
      if (method === "POST" && /^\/repos\/[^/]+\/[^/]+\/pulls$/.test(p)) {
        if (existsSync(join(dir, "fail-pr-create"))) {
          unlinkSync(join(dir, "fail-pr-create"));
          fail(500, "pr create failed for test");
        }
        const fields = body as { head: string; base: string; title: string; body: string };
        // the access read's empty POST (a fine-grained token's pull requests): GitHub's validation refuses it
        if (typeof fields?.head !== "string" || fields.head === "") fail(422, "Validation Failed");
        const prs = readRepo<unknown[]>("prs.json", []);
        // PR numbers share GitHub's issue namespace; start above the fake issue numbers so the issue and PR comment
        // endpoints never collide.
        const number = 101 + prs.length;
        const pr = { number, url: "https://github.com/" + own + "/pull/" + number, headRefName: fields.head, baseRefName: fields.base, isDraft: true, state: "OPEN" };
        prs.push(pr);
        writeRepo("prs.json", prs);
        writeFileSync(join(dir, "pr-body.txt"), fields.body);
        // each repository's last body too (a project's task opens one per member)
        writeFileSync(repoFile("pr-body.txt"), fields.body);
        if (existsSync(join(dir, "create-pr-then-fail"))) {
          unlinkSync(join(dir, "create-pr-then-fail"));
          fail(502, "pr create response lost for test");
        }
        throw new Answer(201, { number, html_url: pr.url, draft: true, head: { ref: fields.head } });
      }
      return fail(404, "unexpected call: " + line);

      // Who edited an issue's body or a comment (lastEditor): its fixture's `edits`, the logins, the newest edit first, as
      // GitHub lists them; `editor` is the newest one's. No `edits`: never edited.
      function editsOf(text: string): Record<string, unknown> {
        const [name = "", id] = variables.node === undefined ? ["stream-bodies.json", variables.number] : String(variables.node).split(":");
        type Edited = { id: number; number?: number; updated_at?: string; edits?: string[] };
        const item = readRepo<Edited[]>(name, []).find((entry) => (variables.node === undefined ? entry.number : entry.id) === Number(id));
        const edits = (item?.edits ?? []).map((login) => ({ editor: { __typename: "User", login } }));
        const [, end, count] = /userContentEdits\((first|last): ([0-9]+)\)/.exec(text) ?? [];
        return {
          lastEditedAt: edits.length > 0 ? item?.updated_at : null,
          editor: edits[0]?.editor ?? null,
          ...(end !== undefined ? { userContentEdits: { nodes: end === "first" ? edits.slice(0, Number(count)) : edits.slice(-Number(count)) } } : {}),
        };
      }

      // The GraphQL queries: the closed among a repository's threads (threadStates: GitHub's answer to
      // issueOrPullRequest by number, as fixtures/github-graphql-threads.json, recorded from GitHub: each alias `tN` the
      // issue's state in the issue table, else the pull request's in prs.json, else null with a NOT_FOUND error), an
      // issue (ISSUE_QUERY: view.json, view-N.json), the open issues with a label (LABELLED_QUERY: issues.json).
      function graphql(text: string): Answer {
        if (text === ISSUE_QUERY) {
          const number = Number(variables.number);
          const specific = repoFile("view-" + number + ".json");
          const file = existsSync(specific) ? specific : fileOf("view.json");
          const view = JSON.parse(readFileSync(file, "utf8")) as Record<string, any>;
          const issue = {
            ...view,
            labels: { nodes: view.labels ?? [] },
            comments: { nodes: view.comments ?? [], pageInfo: { hasNextPage: false, endCursor: null } },
          };
          return new Answer(200, { data: { repository: { issue } } });
        }
        if (text === LABELLED_QUERY) {
          const label = String(variables.label);
          const nodes = readRepo<Labelled[]>("issues.json", [])
            .filter((issue) => (issue.state ?? "OPEN").toUpperCase() === "OPEN" && (issue.labels || []).some((entry) => entry.name === label))
            .map((issue) => ({ ...issue, labels: { nodes: issue.labels ?? [] } }));
          return new Answer(200, { data: { repository: { issues: { nodes } } } });
        }
        if (text.includes(" editor {")) {
          const found = editsOf(text);
          return new Answer(200, { data: { repository: { id: "R", issue: found }, node: found } });
        }
        const issues = readRepo<{ number: number; state?: string }[]>("issues.json", []);
        const pulls = readRepo<{ number: number; state?: string }[]>("prs.json", []);
        const repository: Record<string, { state: string } | null> = {};
        const errors: unknown[] = [];
        for (const [, n] of text.matchAll(/t([0-9]+): issueOrPullRequest\(number: \1\)/g)) {
          const found = issues.find((entry) => entry.number === Number(n)) ?? pulls.find((entry) => entry.number === Number(n));
          repository["t" + n] = found ? { state: String(found.state || "OPEN").toUpperCase() } : null;
          if (!found) errors.push({ type: "NOT_FOUND", path: ["repository", "t" + n], message: "Could not resolve to an issue or pull request with the number of " + n + "." });
        }
        return new Answer(200, { data: { repository }, ...(errors.length > 0 ? { errors } : {}) });
      }
    }
  };
}
