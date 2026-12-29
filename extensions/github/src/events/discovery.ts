import type { StreamPage, ThreadState } from "../api/types.ts";
import {
  atSecond,
  baselineCursor,
  collectMentions,
  fromApiComment,
  fromApiIssue,
  isBotAuthor,
  parseMention,
  type Mention,
  type MentionComment,
  type MentionCursor,
} from "./mention.ts";

/** Mention discovery, GitHub's source's: GitHub I/O only; the core's `route` (route.ts) picks the action. */

export interface DiscoveryApi {
  listIssueCommentsSince(slug: string, since: string): Promise<StreamPage>;
  listPullCommentsSince(slug: string, since: string): Promise<StreamPage>;
  listIssuesSince(slug: string, since: string): Promise<StreamPage>;
  issueBodyEditedAt(slug: string, number: number): Promise<string | null>;
  listPullReviews(slug: string, pr: number): Promise<StreamPage>;
  /** Who last edited an issue's body, a comment or a review (by its GraphQL id); `login` null when GitHub names no person. */
  lastEditor(slug: string, target: { issue: number } | { node: string }): Promise<LastEdit>;
  getIssueRoutingState(slug: string, number: number): Promise<ThreadState>;
}

export type LastEdit = { edited: false } | { edited: true; login: string | null; account?: string };

/** What an author is when GitHub names no person who edited their mention: GitHub's own name for an unknown actor. */
const UNKNOWN_EDITOR = "ghost";

/**
 * A mention's author is whoever last edited it, so a person who adds `/abox` to another's comment is named as the
 * item's author, not the writer; an editor who is no person's account is `ghost`. GitHub is asked for every mention: its
 * lists give whole seconds, and no edit time for a review, so they cannot say that a text was never edited.
 */
async function byLastEditor(api: DiscoveryApi, repo: string, mention: Mention): Promise<void> {
  const c = mention.comment;
  const target = c.kind === "issue-body" ? { issue: c.number } : c.nodeId ? { node: c.nodeId } : null;
  const edit: LastEdit = target === null ? { edited: true, login: null } : await api.lastEditor(repo, target);
  if (!edit.edited) return;
  c.login = edit.login?.trim() || UNKNOWN_EDITOR;
  delete c.account;
  if (edit.account !== undefined) c.account = edit.account;
}

interface PollInput {
  api: DiscoveryApi;
  repo: string;
  cursor: MentionCursor | undefined;
  /** The issue bodies the core settled: never given again, whatever edit lists their issue. */
  settledBodies?: ReadonlySet<number>;
  prefix: string;
  botLogin: string;
  now: Date;
  /** The threads the core follows (trigger@1's `follow`): their plain comments come as messages, from the same streams. */
  follow?: ReadonlySet<string>;
  /** Given what the poll read, for a `follow_only` ask at the same `since` (`followedMessages`). */
  keep?: (read: PollRead) => void;
}

/** What a poll read of a repository from `since`: its comments and its threads' states. */
export interface PollRead {
  since: string;
  comments: readonly MentionComment[];
  states: ReadonlyMap<number, string>;
}

/**
 * A `follow_only` ask's plain messages on the threads followed: from what the last poll read at the same
 * `since` (no GitHub call but a last editor's), else from a poll of their own (a restarted source).
 */
export async function followedMessages(input: Omit<PollInput, "cursor" | "keep"> & { since: string; read?: PollRead }): Promise<Mention[]> {
  const { read } = input;
  if (read === undefined || read.since !== input.since) {
    const outcome = await pollMentions({ ...input, cursor: { since: input.since } });
    return outcome.kind === "polled" ? outcome.mentions.filter((mention) => mention.plain === true) : [];
  }
  const collected = collectMentions({ ...input, comments: read.comments, cursor: { since: input.since } });
  const plain = collected.mentions.filter((mention) => mention.plain === true);
  for (const mention of plain) {
    await byLastEditor(input.api, input.repo, mention);
    if (read.states.get(mention.comment.number) === "closed") mention.closed = true;
  }
  return plain;
}

type PollOutcome =
  | { kind: "baseline"; cursor: MentionCursor }
  | {
      kind: "polled";
      mentions: Mention[];
      /** The issues opened at or after the cursor with no command in their body, by a person. */
      opened: Opened[];
      /** Persist only after every mention above is handled. */
      nextCursor: MentionCursor;
      truncated: boolean;
    };

/** A new issue with no command (the source's `opened`): its repository, number, author, title and creation time. */
export interface Opened {
  repo: string;
  number: number;
  login: string;
  account?: string;
  title: string;
  createdAt: string;
  /** Closed already when the list was read. */
  closed?: true;
}

function lastUpdate(page: StreamPage): number | null {
  let last: number | null = null;
  for (const item of page.items) {
    const at = Date.parse(item.updated_at ?? item.created_at ?? "");
    if (Number.isFinite(at) && (last === null || at > last)) last = at;
  }
  return last;
}

/** The first poll of a repo only records "now", so history never replays. Errors propagate: the caller backs off, the cursor stays. */
export async function pollMentions(input: PollInput): Promise<PollOutcome> {
  if (!input.cursor) return { kind: "baseline", cursor: baselineCursor(input.now) };

  // At GitHub's precision: a comment of the cursor's own second is read (`atSecond`)
  const since = atSecond(input.cursor.since);
  const [issues, pulls, bodies] = await Promise.all([
    input.api.listIssueCommentsSince(input.repo, since),
    input.api.listPullCommentsSince(input.repo, since),
    input.api.listIssuesSince(input.repo, since),
  ]);
  const comments: MentionComment[] = [];
  for (const raw of issues.items) {
    const comment = fromApiComment(raw, "issue", input.repo);
    if (comment) comments.push(comment);
  }
  for (const raw of pulls.items) {
    const comment = fromApiComment(raw, "inline", input.repo);
    if (comment) comments.push(comment);
  }

  // An issue's body is read when the issue was opened or its body edited at or after the cursor; other updates never
  // replay it. Keyed `issue-body:N`, settled once. A body given for its edit is `edited`, as an edited
  // comment is: the core never reads an edit of one it took, nor of an old one.
  const sinceMs = Date.parse(since);
  const opened: Opened[] = [];
  for (const raw of bodies.items) {
    const body = fromApiIssue(raw, input.repo);
    if (!body || input.settledBodies?.has(body.number)) continue;
    // a new issue with no command, not the box's own: `opened`, from the list already read
    if (!parseMention(body.body, input.prefix)) {
      if (Date.parse(body.createdAt) >= sinceMs && !isBotAuthor(body.login, input.botLogin)) {
        opened.push({
          repo: input.repo,
          number: body.number,
          login: body.login,
          ...(body.account !== undefined ? { account: body.account } : {}),
          title: (raw.title ?? "").trim(),
          createdAt: body.createdAt,
          ...(raw.state === "closed" ? { closed: true as const } : {}),
        });
      }
      continue;
    }
    if (!(Date.parse(body.createdAt) >= sinceMs)) {
      const edited = await input.api.issueBodyEditedAt(input.repo, body.number);
      if (edited === null || !(Date.parse(edited) >= sinceMs)) continue;
      body.edited = true;
    }
    comments.push(body);
  }

  // Review bodies: GitHub lists no repository-wide reviews, so each pull request updated at or after the cursor is
  // asked for its reviews; one submitted at or after it is a comment as any other (`review:ID`).
  for (const raw of bodies.items) {
    if (raw.pull_request === undefined || raw.pull_request === null) continue;
    const pr = raw.number;
    if (typeof pr !== "number" || !Number.isSafeInteger(pr) || pr <= 0) continue;
    if (!(Date.parse(raw.updated_at ?? "") >= sinceMs)) continue;
    const reviews = await input.api.listPullReviews(input.repo, pr);
    for (const review of reviews.items) {
      const comment = fromApiComment(review, "review", input.repo);
      if (comment && Date.parse(comment.createdAt) >= sinceMs) comments.push(comment);
    }
  }

  const collected = collectMentions({
    comments,
    cursor: input.cursor,
    prefix: input.prefix,
    botLogin: input.botLogin,
    ...(input.follow !== undefined ? { follow: input.follow } : {}),
  });

  for (const mention of collected.mentions) await byLastEditor(input.api, input.repo, mention);

  // Each thread's state from the issues list this poll read, no other call: an issue or a pull request
  // (closed or merged: `closed`) a comment updated is in it; one it does not hold (a cut list) stays unknown
  const states = new Map<number, string>();
  for (const raw of bodies.items) {
    if (typeof raw.number === "number" && typeof raw.state === "string") states.set(raw.number, raw.state);
  }
  for (const mention of collected.mentions) {
    if (states.get(mention.comment.number) === "closed") mention.closed = true;
  }
  input.keep?.({ since: input.cursor.since, comments, states });

  // The streams share one cursor: moving it past a truncated stream's last item would skip comments it never returned.
  let nextCursor = collected.nextCursor;
  // the issues list's updates move it too: an issue whose body was not read (none, or too old) still passed
  for (const raw of bodies.items) {
    const at = raw.updated_at ?? "";
    if (Date.parse(at) > Date.parse(nextCursor.since)) nextCursor = { since: at };
  }
  const truncated = issues.truncated || pulls.truncated || bodies.truncated;
  for (const page of [issues, pulls, bodies]) {
    if (!page.truncated) continue;
    const limit = lastUpdate(page);
    if (limit !== null && limit < Date.parse(nextCursor.since)) {
      const item = page.items.find((entry) => Date.parse(entry.updated_at ?? entry.created_at ?? "") === limit);
      nextCursor = { since: item?.updated_at ?? item?.created_at ?? nextCursor.since };
    }
  }
  return { kind: "polled", mentions: collected.mentions, opened, nextCursor, truncated };
}

/** The issue an agent branch names, and a project task's prefix (the origin member's folder: a short name or `OWNER__REPO`). */
interface AgentBranch {
  issue: number;
  prefix?: string;
}

/**
 * An agent branch: a repository's `agent/issue-N…`, or a project task's `agent/PREFIX-issue-N…`. The plain
 * form is read first; a prefix is the shortest that `-issue-N` follows (a slug may hold `issue-7` too). Else null.
 */
export function agentBranchOf(headRef: string | null): AgentBranch | null {
  const plain = /^agent\/issue-(\d+)(?:-|$)/.exec(headRef ?? "");
  const prefixed = plain ? null : /^agent\/([A-Za-z0-9_.-]+?)-issue-(\d+)(?:-|$)/.exec(headRef ?? "");
  const issue = Number(plain?.[1] ?? prefixed?.[2]);
  if (!Number.isSafeInteger(issue) || issue <= 0) return null;
  return prefixed ? { issue, prefix: prefixed[1] } : { issue };
}

/**
 * The repository whose issue an agent branch on `slug` names: `slug` with no prefix or a prefix naming it (its short name
 * ignoring case, or its `OWNER__REPO`); another repository's `OWNER/REPO` for its `OWNER__REPO`; null for another
 * repository's short name. The extension cannot know that one's owner, so the change names no thread: the core knows a
 * project's member change by the branch it recorded.
 */
export function issueRepoOf(slug: string, branch: AgentBranch): string | null {
  const prefix = branch.prefix?.toLowerCase();
  if (prefix === undefined) return slug;
  const [owner = "", name = ""] = slug.split("/");
  if (prefix === name.toLowerCase() || prefix === `${owner}__${name}`.toLowerCase()) return slug;
  const other = /^([A-Za-z0-9-]+)__([A-Za-z0-9_.-]+)$/.exec(branch.prefix ?? "");
  return other ? `${other[1]}/${other[2]}` : null;
}

interface ThreadResolution {
  /** For a foreign pull request, the pull request itself. */
  issue: number;
  title: string;
  subject: "issue" | "agent-pr" | "foreign-pr";
  open: boolean;
  /** The issue's (none for a foreign pull request). */
  labels: string[];
  /** A pull request from another repository (a fork): never a change the agent opened. */
  fork?: boolean;
  /** A pull request's head branch. */
  head?: string;
  /** The issue's repository when it is not the pull request's (a project's member: an `OWNER__REPO` prefix). */
  repo?: string;
  body: string;
  url: string;
  author: string;
}

export async function resolveContext(api: DiscoveryApi, slug: string, number: number): Promise<ThreadResolution> {
  const thread = await api.getIssueRoutingState(slug, number);
  const of = (state: ThreadState) => ({ body: state.body, url: state.url, author: state.author });
  if (!thread.isPull) {
    return { issue: thread.number, title: thread.title, subject: "issue", open: thread.state === "open", labels: thread.labels, ...of(thread) };
  }

  const pullOpen = thread.state === "open" && !thread.merged;
  const branch = thread.crossRepository ? null : agentBranchOf(thread.headRef);
  // a project member's short name names no repository the extension can look in: as a branch naming no issue
  const repo = branch === null ? null : issueRepoOf(slug, branch);
  if (branch === null || repo === null) {
    return {
      issue: thread.number,
      title: thread.title,
      subject: "foreign-pr",
      open: pullOpen,
      labels: [],
      ...(thread.crossRepository ? { fork: true } : {}),
      ...(thread.headRef !== null ? { head: thread.headRef } : {}),
      ...of(thread),
    };
  }
  const issue = await api.getIssueRoutingState(repo, branch.issue);
  return {
    issue: branch.issue,
    ...(repo !== slug ? { repo } : {}),
    title: issue.title,
    subject: "agent-pr",
    // Nothing runs for a closed issue, even through its still-open pull request.
    open: pullOpen && issue.state === "open",
    labels: issue.labels,
    ...of(issue),
  };
}

