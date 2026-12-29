import { DEFAULT_PREFIX, PREFIX_PATTERN, isValidPrefix } from "../../lib/text.ts";

export { DEFAULT_PREFIX, isValidPrefix };

/**
 * `/abox` mentions as GitHub's source extracts them: the text after the prefix, which the core's grammar reads (its
 * verbs, its options); the source knows no verb and no trust. Pure: no I/O, no clocks.
 */

interface ParsedMention {
  message: string;
}

const LEADING_INDENT = /^ {0,3}/;

/** CommonMark fences: a backtick fence's info string may not contain a backtick. */
const OPEN_BACKTICK_FENCE = /^ {0,3}(`{3,})[^`]*$/;
const OPEN_TILDE_FENCE = /^ {0,3}(~{3,}).*$/;
const CLOSE_FENCE = /^ {0,3}(`{3,}|~{3,})\s*$/;

interface Fence {
  char: string;
  length: number;
}

function openingFence(line: string): Fence | null {
  const match = OPEN_BACKTICK_FENCE.exec(line) ?? OPEN_TILDE_FENCE.exec(line);
  const marker = match?.[1];
  return marker ? { char: marker.charAt(0), length: marker.length } : null;
}

function closesFence(line: string, fence: Fence): boolean {
  const marker = CLOSE_FENCE.exec(line)?.[1];
  return marker !== undefined && marker.charAt(0) === fence.char && marker.length >= fence.length;
}

/** The first line starting with the prefix (any case) begins the mention; fenced code and `>` quotes never count. */
export function parseMention(body: string, prefix: string): ParsedMention | null {
  if (!isValidPrefix(prefix)) {
    throw new Error(`invalid mention prefix ${JSON.stringify(prefix)}: expected ${PREFIX_PATTERN}`);
  }
  const wanted = prefix.toLowerCase();
  const lines = body.split(/\r\n|\r|\n/);
  let fence: Fence | null = null;
  for (let index = 0; index < lines.length; index++) {
    const raw = lines[index] ?? "";
    if (fence) {
      if (closesFence(raw, fence)) fence = null;
      continue;
    }
    const opening = openingFence(raw);
    if (opening) {
      fence = opening;
      continue;
    }
    const line = raw.replace(LEADING_INDENT, "");
    if (!line.toLowerCase().startsWith(wanted)) continue;
    const rest = line.slice(prefix.length);
    if (rest !== "" && !/^\s/.test(rest)) continue;
    const message = [rest, ...lines.slice(index + 1)].join("\n").trim();
    return { message };
  }
  return null;
}

/**
 * `issue`: issue and PR conversation comments (one GitHub stream); `inline`: review comments (own id space);
 * `issue-body`: an issue's own body (its id the issue's number: one mention an issue, ever); `review`: a pull request
 * review's body (its id the review's, any state: approved, changes requested, commented).
 */
type CommentKind = "issue" | "inline" | "issue-body" | "review";

export interface MentionComment {
  id: number;
  kind: CommentKind;
  repo: string;
  number: number;
  login: string;
  /** The author's number on GitHub (`accountOf`). */
  account?: string;
  body: string;
  createdAt: string;
  updatedAt: string;
  /** GraphQL's id of a comment or a review: its last editor is asked by it (discovery.ts `byLastEditor`). */
  nodeId?: string;
  path?: string;
  line?: number;
  /** An issue's body given for its edit: the issue opened before the cursor, its body edited at or after it. */
  edited?: true;
}

export interface Mention extends ParsedMention {
  comment: MentionComment;
  /** A comment with no prefix on a thread the core follows: a plain message, its text the whole body. */
  plain?: true;
  /** Its thread is closed, as the poll's issues list says (discovery.ts); unset when the list does not hold it. */
  closed?: true;
}

/** What a comment is to GitHub's source: no mention, one it ignores, or a mention. */
type Recognition =
  | { kind: "none" }
  /** Written by the bot itself or a `[bot]` account: never answered, to avoid loops. */
  | { kind: "ignored"; reason: "bot" }
  | { kind: "mention"; mention: Mention };

interface ClassifyContext {
  prefix: string;
  botLogin: string;
}

/** The box's own login, or a `[bot]` account: never answered, to avoid loops. */
export function isBotAuthor(login: string, botLogin: string): boolean {
  const author = login.trim().toLowerCase();
  if (author.endsWith("[bot]")) return true;
  const bot = botLogin.trim().toLowerCase();
  return bot !== "" && author === bot;
}

/**
 * The source's half of reading a comment: its mention, or none. Who may start, steer or stop anything is the core's
 * (its people list, daemon/admit.ts), and what the text says its grammar's (grammar.ts).
 */
export function recognise(comment: MentionComment, context: ClassifyContext): Recognition {
  if (isBotAuthor(comment.login, context.botLogin)) return { kind: "ignored", reason: "bot" };
  const parsed = parseMention(comment.body, context.prefix);
  if (!parsed) return { kind: "none" };
  return { kind: "mention", mention: { ...parsed, comment } };
}

interface ApiUser {
  login?: string | null;
  id?: number | null;
  type?: string | null;
}

/** A person's number on GitHub: it outlives a new login, and no other account gets it. None for a bot. */
export function accountOf(user: ApiUser | null | undefined): { account?: string } {
  return user?.type === "User" && Number.isSafeInteger(user.id) ? { account: String(user.id) } : {};
}

/** The fields of `GET issues/comments` and `GET pulls/comments` items that mention handling reads. */
export interface ApiStreamComment {
  id: number;
  node_id?: string | null;
  body?: string | null;
  user?: ApiUser | null;
  created_at?: string | null;
  updated_at?: string | null;
  issue_url?: string | null;
  pull_request_url?: string | null;
  /** Inline review comments only; `line` is null once the diff is outdated. */
  path?: string | null;
  line?: number | null;
  original_line?: number | null;
  /**
   * The issues list only: the issue's number, its title, `pull_request` set when the issue is a pull request, and its
   * state (`open` or `closed`; a merged pull request is `closed`).
   */
  number?: number | null;
  title?: string | null;
  pull_request?: unknown;
  state?: string | null;
}

/** An issue of the issues list as its body's comment (`issue-body`, keyed by its number); null for a pull request. */
export function fromApiIssue(raw: ApiStreamComment, repo: string): MentionComment | null {
  if (raw.pull_request !== undefined && raw.pull_request !== null) return null;
  const number = raw.number;
  if (typeof number !== "number" || !Number.isSafeInteger(number) || number <= 0) return null;
  const login = raw.user?.login?.trim();
  if (!login) return null;
  const createdAt = (raw.created_at ?? raw.updated_at ?? "").trim();
  if (!createdAt) return null;
  return {
    id: number,
    kind: "issue-body",
    repo,
    number,
    login,
    ...accountOf(raw.user),
    body: raw.body ?? "",
    createdAt,
    updatedAt: (raw.updated_at ?? "").trim() || createdAt,
  };
}

function trailingNumber(url: string | null | undefined): number | null {
  const match = /\/(\d+)\/?$/.exec(url ?? "");
  const value = match ? Number(match[1]) : NaN;
  return Number.isSafeInteger(value) && value > 0 ? value : null;
}

export function fromApiComment(
  raw: ApiStreamComment,
  kind: CommentKind,
  repo: string,
): MentionComment | null {
  if (!Number.isSafeInteger(raw.id) || raw.id <= 0) return null;
  const login = raw.user?.login?.trim();
  if (!login) return null;
  const number = trailingNumber(kind === "issue" ? raw.issue_url : raw.pull_request_url);
  // a review with an empty body (an approval alone) holds nothing
  if (kind === "review" && (raw.body ?? "").trim() === "") return null;
  if (number === null) return null;
  const createdAt = (raw.created_at ?? raw.updated_at ?? "").trim();
  if (!createdAt) return null;
  const path = raw.path?.trim();
  const line = raw.line ?? raw.original_line;
  return {
    id: raw.id,
    kind,
    repo,
    number,
    login,
    ...accountOf(raw.user),
    body: raw.body ?? "",
    createdAt,
    updatedAt: (raw.updated_at ?? "").trim() || createdAt,
    ...(raw.node_id ? { nodeId: raw.node_id } : {}),
    ...(path ? { path } : {}),
    ...(typeof line === "number" && Number.isSafeInteger(line) && line > 0 ? { line } : {}),
  };
}

/** GitHub's `since` is inclusive: a comment at it comes again on the next poll, and the core drops the ids it settled. */
export interface MentionCursor {
  since: string;
}

export function baselineCursor(now: Date): MentionCursor {
  return { since: now.toISOString() };
}

/**
 * A cursor at GitHub's precision: its stamps are whole seconds, so a cursor with milliseconds (a baseline's,
 * a skip's) reads from the second it names; 10:00:00Z is not before 10:00:00.365Z. One already whole is kept as it is.
 */
export function atSecond(since: string): string {
  const ms = Date.parse(since);
  return Number.isFinite(ms) && ms % 1000 !== 0 ? new Date(Math.floor(ms / 1000) * 1000).toISOString() : since;
}

/** Comment identity: ids are unique per comment type, so the key carries the stream and repo. */
export function commentKey(comment: Pick<MentionComment, "repo" | "kind" | "id">): string {
  return `${comment.repo}#${comment.kind}:${comment.id}`;
}

interface CollectInput extends ClassifyContext {
  comments: readonly MentionComment[];
  cursor: MentionCursor;
  /** The threads the core follows (`OWNER/NAME#N`): their comments with no prefix are plain messages. */
  follow?: ReadonlySet<string>;
}

interface CollectResult {
  mentions: Mention[];
  /** Persist only after the mentions are recorded, so a crash between poll and handling re-delivers them. */
  nextCursor: MentionCursor;
}

function byUpdate(a: Mention, b: Mention): number {
  return (
    Date.parse(a.comment.updatedAt) - Date.parse(b.comment.updatedAt) ||
    a.comment.id - b.comment.id
  );
}

/** The mentions at or after the cursor, each id once, and the plain messages on the followed threads. */
export function collectMentions(input: CollectInput): CollectResult {
  const since = Date.parse(atSecond(input.cursor.since));
  const seen = new Set<string>();
  const mentions: Mention[] = [];
  let next = input.cursor.since;
  let nextMs = Date.parse(next);

  for (const comment of input.comments) {
    const updated = Date.parse(comment.updatedAt);
    if (Number.isFinite(updated) && updated > nextMs) {
      next = comment.updatedAt;
      nextMs = updated;
    }
    if (Number.isFinite(updated) && updated < since) continue;
    const key = commentKey(comment);
    if (seen.has(key)) continue;
    seen.add(key);
    const result = recognise(comment, input);
    if (result.kind === "mention") mentions.push(result.mention);
    // an issue's body is never a message: a new issue is followed by no one yet
    else if (result.kind === "none" && comment.kind !== "issue-body" && input.follow?.has(`${comment.repo}#${comment.number}`)) {
      mentions.push({ message: comment.body.trim(), comment, plain: true });
    }
  }

  mentions.sort(byUpdate);
  return { mentions, nextCursor: { since: next } };
}

