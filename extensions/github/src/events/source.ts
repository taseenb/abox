/**
 * trigger@1 over GitHub: mentions in comments and bodies as signals (the text after the prefix; no verb, no trust), the issue as context, replies as comments,
 * the eyes reaction as an item's ack, a thread's status as the `agent:*` labels (labels.ts `statusCalls`).
 *
 * Its only state is the cursor the core keeps and passes back (`after`): each repository's `since` (cursor.ts). A
 * repository without one starts from its first poll, never from the start of its history; an item not acknowledged
 * comes again on the next poll (after a restart too). `prepare` is cached per repository for `PREPARED_FOR`; a failed
 * status label write drops that repository's cache.
 */
import { HostError } from "../../contracts/trigger@1/types.ts";
import type {
  TriggerSource,
  ItemsPage,
  ItemsQuery,
  Ok,
  Posted,
  SourceHealth,
  ThreadContext,
  TaskState,
  Signal,
} from "../../contracts/trigger@1/types.ts";
import { prepareLabels, reopenThread, threadsClosed, threadsShowing } from "./channel.ts";
import { MARKS, shownOf, statusCalls } from "./labels.ts";
import { followedMessages, pollMentions, resolveContext, type Opened, type PollRead } from "./discovery.ts";
import { commentKey, type Mention } from "./mention.ts";
import { acknowledged, encodeCursor, keepOnly, readCursor, settledBodies } from "./cursor.ts";
import { errorMessage } from "../../lib/text.ts";
import type { ApiComment, IssueDetail } from "../api/types.ts";
import type { GitHub } from "../api/client.ts";
import { GitHubAppRepoError, asHost, hostErrorOf, splitRef } from "../http/errors.ts";
import type { Governors } from "../http/governor.ts";

export type SourceClient = Pick<
  GitHub,
  | "listIssueCommentsSince"
  | "listPullCommentsSince"
  | "listIssuesSince"
  | "issueBodyEditedAt"
  | "lastEditor"
  | "listPullReviews"
  | "reactToIssue"
  | "getIssueRoutingState"
  | "react"
  | "viewIssue"
  | "comment"
  | "window"
  | "conversationComments"
  | "addLabel"
  | "removeLabel"
  | "listLabels"
  | "createLabel"
  | "openIssuesWithLabel"
  | "threadStates"
  | "reopenIssue"
>;

interface GitHubSourceOptions {
  gh: SourceClient;
  /** The repositories to poll, in order, when `items` names none (the core always names them); unset: none. */
  repos?: () => readonly string[];
  prefix: () => string;
  /** Who the source acts as on GitHub (`health`'s `login`): its own comments are skipped. */
  botLogin: string;
  log?: (event: Record<string, unknown>) => void;
  now?: () => Date;
  /**
   * The client's governor: under pressure, `items` answers a `next_ms` (http/governor.ts), the largest that
   * the windows of the repositories it polled need.
   */
  governor?: Pick<Governors, "nextMs">;
}

export { shownOf } from "./labels.ts";

/**
 * An item's id is its comment's key (mention.ts `commentKey`): `owner/name#issue:ID`, `owner/name#inline:ID`, or
 * `owner/name#issue-body:N` (a mention in issue N's body), `owner/name#review:ID` (in a pull request review's body).
 */
const ITEM_ID = /^([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)#(issue|inline|issue-body|review):([1-9][0-9]*)$/;

/** How long a repository's labels, once made sure of, are taken to exist: a `prepare` within it makes no call. */
export const PREPARED_FOR = 24 * 60 * 60 * 1000;

/** `issue:N` or `pull:N`: the issue or the pull request a reply goes to (a pull request's conversation is its issue's). */
const REPLY_TO = /^(issue|pull):([1-9][0-9]*)$/;

export class GitHubSource implements TriggerSource {
  readonly name = "github";
  private readonly gh: SourceClient;
  private readonly options: GitHubSourceOptions;
  private readonly now: () => Date;
  private readonly log: (event: Record<string, unknown>) => void;
  /** Per repository (lower case), when `prepare` last made sure of its labels (ms since the epoch). */
  private readonly prepared = new Map<string, number>();
  /** Per repository, what its last poll read (`follow_only` asks read it, not GitHub). */
  private readonly read = new Map<string, PollRead>();
  /** The repositories whose comment streams GitHub refuses, with its message: logged once a message, read again each poll. */
  private readonly refusedStreams = new Map<string, string>();
  /** When `items` last polled (ms since the epoch): the governor doubles the interval between two asks. */
  private lastAsk: number | null = null;

  constructor(options: GitHubSourceOptions) {
    this.options = options;
    this.gh = options.gh;
    this.now = options.now ?? (() => new Date());
    this.log = options.log ?? (() => {});
  }

  /** The repositories whose comment streams GitHub refuses now (`refused`): the host's health lists them. */
  unavailable(): Record<string, string> {
    return Object.fromEntries([...this.refusedStreams.keys()].map((repo) => [repo, "refused"]));
  }

  /** What it knows already, no GitHub call: its login, its marks (the four labels) and its words (an issue). */
  async health(): Promise<SourceHealth> {
    return { status: "ok", login: this.options.botLogin, marks: { ...MARKS }, words: { thread: "issue", threads: "issues" } };
  }

  /**
   * `after` says where each repository is; its items are acknowledged but those in `retry` (cursor.ts `acknowledged`).
   * Without it every repository starts from now. Unless `limit` is 0, each repository in `repos` is polled once (its
   * first poll only records now): its signals oldest first (a positive `limit` is not applied). A repository not in
   * `repos` keeps its `since` and its settled bodies; `limit: 0` answers the acknowledged cursor, keeping only `repos`'
   * entries. `wait` is not honoured in-process: the core asks at each discovery tick.
   */
  async items(query: ItemsQuery): Promise<ItemsPage> {
    const cursor = readCursor(query.after, this.log);
    const retry = new Set(query.retry ?? []);
    const since = acknowledged(cursor, retry, this.log);
    const bodies = settledBodies(cursor, retry);
    if (query.limit === 0) {
      const only = <T>(value: Record<string, T>) => (query.repos === undefined ? value : keepOnly(value, query.repos));
      return { items: [], cursor: encodeCursor({ since: only(since), bodies: only(bodies) }) };
    }
    if (query.follow_only === true) return await this.followOnly(since, query);
    const now = this.now().getTime();
    const interval = this.lastAsk === null ? null : Math.max(0, now - this.lastAsk);
    this.lastAsk = now;
    const repos = query.repos ?? this.options.repos?.() ?? [];
    const follow = new Set(query.follow ?? []);
    // With no `after`, a first sight starts from `since` (the core's skip), never later than now
    const start = query.after === undefined ? startOf(query.since, this.now()) : undefined;
    const page = await this.poll(since, bodies, repos, query.prefix ?? this.options.prefix(), follow, start);
    // each repository's window once it was read (a mint names its installation); one not known yet: the token's
    const governor = this.options.governor;
    if (governor === undefined) return page;
    const next = governor.nextMs(interval, repos.map((repo) => this.gh.window(repo)));
    if (next === null) return page;
    this.log({ level: "info", msg: "GitHub's rate limit is pressed: the next poll waits", next_ms: next });
    return { ...page, next_ms: next };
  }

  async ack(body: { id: string }): Promise<Ok> {
    const match = ITEM_ID.exec(body.id);
    // GitHub has no reaction on a review: its ack is none (the answer on the pull request says it was taken)
    if (match?.[1] && match[2] && match[3] && match[2] !== "review") {
      const slug = match[1];
      const id = Number(match[3]);
      await asHost(() =>
        match[2] === "issue-body" ? this.gh.reactToIssue(slug, id, "eyes") : this.gh.react(slug, id, "eyes", match[2] === "inline"));
    }
    return { ok: true };
  }

  /**
   * The issue's context for the prompts, without its comments. A pull request's conversation resolves to the issue its
   * agent branch names, else to the pull request itself, `foreign`, with its `change` unless it is a fork's.
   */
  async context(query: { thread: string; comments?: boolean }): Promise<ThreadContext> {
    const { slug, number } = splitRef(query.thread, "thread");
    if (query.comments === false) {
      const thread = await asHost(() => resolveContext(this.gh, slug, number));
      return {
        title: thread.title,
        body: thread.body,
        url: thread.url,
        author: thread.author,
        labels: thread.labels,
        comments: [],
        open: thread.open,
        number: thread.issue,
        // foreign, still the change it is: the core serves it when another source's thread recorded that change
        ...(thread.subject === "agent-pr" || (thread.subject === "foreign-pr" && !thread.fork) ? { change: `${slug}#${number}` } : {}),
        ...(thread.subject === "foreign-pr" ? { foreign: true, ...(thread.fork ? { fork: true } : {}) } : {}),
        ...(thread.head !== undefined ? { head: thread.head } : {}),
        reply_to: `${thread.subject === "issue" ? "issue" : "pull"}:${number}`,
        thread: `${thread.repo ?? slug}#${thread.issue}`,
        thread_short: `issue-${thread.issue}`,
        shown: shownOf(thread.labels),
      };
    }
    const issue: IssueDetail & { state?: string } = await asHost(() => this.gh.viewIssue(slug, number));
    const labels = issue.labels.map((label) => label.name);
    return {
      title: issue.title,
      body: issue.body ?? "",
      url: issue.url,
      author: issue.author?.login ?? "unknown",
      labels,
      comments: (issue.comments ?? []).map((comment) => ({
        author: comment.author?.login ?? "unknown",
        at: comment.createdAt ?? "",
        body: comment.body ?? "",
      })),
      ...(issue.commentsCut ? { comments_cut: true } : {}),
      open: (issue.state ?? "OPEN").toUpperCase() === "OPEN",
      number: issue.number,
      reply_to: `issue:${number}`,
      thread: `${slug}#${issue.number}`,
      thread_short: `issue-${issue.number}`,
      shown: shownOf(labels),
    };
  }

  /**
   * Posts `text` as it is (the core made the model's parts safe). With `once`, a comment by the box's own login
   * already holding it answers instead (a failed read posts; a stranger's copy of a marker never counts). No `reply_to`:
   * on the thread itself. A comment is never edited: a field the operation does not name, such as `edit`, is ignored.
   */
  async reply(body: { thread: string; text: string; reply_to?: string; run_id?: string; once?: string; mention?: string }): Promise<Posted> {
    const thread = splitRef(body.thread, "thread");
    const to = REPLY_TO.exec(body.reply_to ?? "");
    const number = to ? Number(to[2]) : thread.number;
    const slug = thread.slug;
    if (body.once !== undefined) {
      const marker = body.once;
      let comments: ApiComment[] | null = null;
      try {
        comments = await this.gh.conversationComments(slug, number);
      } catch (error) {
        this.log({ level: "warn", msg: "could not check for an existing notification", repo: slug, issue: number, error: errorMessage(error) });
      }
      const own = this.options.botLogin.trim().toLowerCase();
      const ours = (comment: ApiComment): boolean => own !== "" && (comment.user?.login ?? "").trim().toLowerCase() === own;
      const found = comments?.find((comment) => ours(comment) && (comment.body ?? "").includes(marker));
      if (found) return { id: String(found.id) };
    }
    const text = withMention(body.text, mentionOf(body.mention));
    const out = await asHost(() => this.gh.comment(slug, number, text));
    const url = out.trim().split("\n").at(-1) ?? "";
    return { id: /#issuecomment-(\d+)$/.exec(url)?.[1] ?? url, ...(url ? { url } : {}) };
  }

  /**
   * The status's label writes (labels.ts `statusCalls`), each tried whatever the one before did;
   * when one failed, the first that backs off (a rejected credential, a rate limit), else the first, is thrown after.
   */
  async status(body: { thread: string; state: TaskState; run_id?: string; from?: TaskState; undo?: boolean }): Promise<Ok> {
    const { slug, number } = splitRef(body.thread, "thread");
    const failures: HostError[] = [];
    for (const [op, label] of statusCalls(body)) {
      try {
        await asHost(() => (op === "add" ? this.gh.addLabel(slug, number, label) : this.gh.removeLabel(slug, number, label)));
      } catch (error) {
        failures.push(hostErrorOf(error));
      }
    }
    const failed = failures.find((failure) => failure.kind === "auth" || failure.kind === "rate") ?? failures[0];
    if (failed) {
      this.prepared.delete(slug.toLowerCase()); // a label may be missing: the next prepare lists again
      throw failed;
    }
    return { ok: true };
  }

  /** The repository's labels exist, missing ones created; no call within `PREPARED_FOR` of the last time. */
  async prepare(body: { repo: string }): Promise<Ok> {
    const key = body.repo.toLowerCase();
    const now = this.now().getTime();
    const at = this.prepared.get(key);
    if (at !== undefined && now >= at && now - at < PREPARED_FOR) return { ok: true };
    this.prepared.delete(key);
    await prepareLabels(this.gh, body.repo);
    this.prepared.set(key, now);
    return { ok: true };
  }

  async shown(query: { repo: string; state: TaskState }): Promise<{ threads: string[] }> {
    return { threads: await threadsShowing(this.gh, query.repo, query.state) };
  }

  async open(query: { threads: string[] }): Promise<{ closed: string[] }> {
    return { closed: await threadsClosed(this.gh, query?.threads ?? []) };
  }

  /** A closed issue opened again; a pull request is refused. */
  async reopen(body: { thread: string }): Promise<Ok> {
    await reopenThread(this.gh, body?.thread ?? "");
    return { ok: true };
  }

  /**
   * `follow_only`: the plain messages on `follow`'s threads only, from the comments the last poll read at
   * the same `since` (cached per repository: no stream read again); the cursor given back as it came.
   */
  private async followOnly(since: Record<string, string>, query: ItemsQuery): Promise<ItemsPage> {
    const follow = new Set(query.follow ?? []);
    const found: Mention[] = [];
    for (const repo of follow.size > 0 ? query.repos ?? this.options.repos?.() ?? [] : []) {
      const at = since[repo];
      if (at === undefined) continue;
      const read = this.read.get(repo);
      found.push(...(await followedMessages({ api: this.gh, repo, since: at, ...(read !== undefined ? { read } : {}),
        prefix: query.prefix ?? this.options.prefix(), botLogin: this.options.botLogin, now: this.now(), follow })));
    }
    found.sort((a, b) => Date.parse(a.comment.updatedAt) - Date.parse(b.comment.updatedAt) || a.comment.id - b.comment.id);
    return { items: found.map(signalOf), cursor: query.after ?? encodeCursor({ since }) };
  }

  private async poll(
    since: Record<string, string>,
    bodies: Record<string, number[]>,
    repos: readonly string[],
    prefix: string,
    follow: ReadonlySet<string>,
    start?: string,
  ): Promise<ItemsPage> {
    const now = this.now();
    const kept = { ...since };
    const next: Record<string, string> = {};
    const taken: Record<string, number[]> = {};
    const mentions: Mention[] = [];
    const opened: Opened[] = [];
    for (const repo of repos) {
      let outcome: Awaited<ReturnType<typeof pollMentions>>;
      try {
        outcome = await pollMentions({
          api: this.gh,
          repo,
          cursor: kept[repo] === undefined ? undefined : { since: kept[repo] },
          settledBodies: new Set(bodies[repo] ?? []),
          prefix,
          botLogin: this.options.botLogin,
          now,
          ...(follow.size > 0 ? { follow } : {}),
          keep: (read) => void this.read.set(repo, read),
        });
      } catch (error) {
        const failure = hostErrorOf(error);
        // A refused repository (a token's 403 or 404, the App's): logged once a message and listed in the host's health.
        // The App's cached problem is AppTokens' (logged and listed there already).
        if (failure.kind === "refused") {
          if (!(error instanceof GitHubAppRepoError) && this.refusedStreams.get(repo) !== failure.message) {
            this.log({ level: "warn", msg: "GitHub refuses the comment streams, so mentions here are not read", repo, error: failure.message });
          }
          if (!(error instanceof GitHubAppRepoError)) this.refusedStreams.set(repo, failure.message);
          continue;
        }
        if (failure.kind === "auth" || failure.kind === "rate") throw failure;
        this.log({ level: "error", msg: "could not read the comment streams", repo, error: errorMessage(error) });
        continue;
      }
      if (this.refusedStreams.delete(repo)) this.log({ level: "info", msg: "GitHub answers the comment streams again", repo });
      if (outcome.kind === "baseline") {
        kept[repo] = start ?? outcome.cursor.since;
        this.log({ level: "info", msg: `first sight of a repository; mentions start from ${start !== undefined ? "the time asked" : "now"}`, repo, since: kept[repo] });
        continue;
      }
      this.log({
        level: "info",
        msg: "mention discovery",
        repo,
        mentions: outcome.mentions.length,
        truncated: outcome.truncated,
      });
      next[repo] = outcome.nextCursor.since;
      for (const m of outcome.mentions) {
        if (m.comment.kind === "issue-body") (taken[repo] ??= []).push(m.comment.number);
      }
      mentions.push(...outcome.mentions);
      opened.push(...outcome.opened);
    }
    mentions.sort(
      (a, b) => Date.parse(a.comment.updatedAt) - Date.parse(b.comment.updatedAt) || a.comment.id - b.comment.id,
    );
    // the new issues after the commands, oldest first
    opened.sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.number - b.number);
    const items = [...mentions.map(signalOf), ...opened.map(openedSignalOf)];
    // every repository's settled bodies, the ones not asked this time too (a pass asks only the repositories
    // due); the acknowledgement keeps only the configured ones, so one no longer configured does not grow the cursor
    return { items, cursor: encodeCursor({ since: kept, next, bodies, taken }) };
  }
}

/** `items`' `since` as a first sight's start: a time, and now when it is later; none when absent or unreadable. */
function startOf(since: string | undefined, now: Date): string | undefined {
  const at = since === undefined ? NaN : Date.parse(since);
  if (!Number.isFinite(at)) return undefined;
  return new Date(Math.min(at, now.getTime())).toISOString();
}

/** A login GitHub would take as a mention (letters, digits, `-`, a `[bot]` suffix); anything else is not written. */
const LOGIN = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:\[bot\])?$/;

/** `reply`'s `mention`: GitHub's `@login `, or nothing for a login it would not take. */
function mentionOf(login: string | undefined): string {
  return login !== undefined && LOGIN.test(login) ? `@${login} ` : "";
}

/** The mention at the start of the text. */
function withMention(text: string, mention: string): string {
  return mention + text;
}

const personOf = (by: { login: string; account?: string }): Signal["person"] =>
  ({ id: by.login, name: by.login, ...(by.account !== undefined ? { account: by.account } : {}) });

/**
 * A mention as a signal (`kind: command`, its text what follows the prefix; a plain comment on a followed thread:
 * `message`, its text the whole body): its person the comment's author (an edit's: its last editor, discovery.ts), its
 * `ref` the comment's id (the ledger's `trigger.ref`); a review comment's `location` its path and line.
 */
function signalOf(mention: Mention): Signal {
  const { comment } = mention;
  const inline = comment.kind === "inline";
  // a body (an issue's, a review's) is no comment: the run's trigger names none
  const body = comment.kind === "issue-body" || comment.kind === "review";
  return {
    id: commentKey(comment),
    source: "github",
    thread: `${comment.repo}#${comment.number}`,
    thread_short: `issue-${comment.number}`,
    kind: mention.plain === true ? "message" : "command",
    text: mention.message,
    person: personOf(comment),
    reply_to: `${inline ? "pull" : "issue"}:${comment.number}`,
    repo: comment.repo,
    at: comment.createdAt,
    ...(comment.path ? { location: { path: comment.path, ...(comment.line ? { line: comment.line } : {}) } } : {}),
    ...(body ? {} : { ref: String(comment.id) }),
    // the issues list said its thread is closed: the core answers no stranger there
    ...(mention.closed ? { closed: true as const } : {}),
    // a comment edited after it was written (a body's or a review's times say no such thing);
    // an issue's body given for its edit (discovery.ts), not a new issue's
    ...(comment.edited === true || (!body && Date.parse(comment.updatedAt) > Date.parse(comment.createdAt))
      ? { edited: true as const }
      : {}),
  };
}

/** A new issue with no command as a signal (`kind: opened`): its text the title, its person the author. */
function openedSignalOf(issue: Opened): Signal {
  return {
    id: `${issue.repo}#opened:${issue.number}`,
    source: "github",
    thread: `${issue.repo}#${issue.number}`,
    thread_short: `issue-${issue.number}`,
    kind: "opened",
    text: issue.title,
    person: personOf(issue),
    reply_to: `issue:${issue.number}`,
    repo: issue.repo,
    at: issue.createdAt,
    ...(issue.closed ? { closed: true as const } : {}),
  };
}
