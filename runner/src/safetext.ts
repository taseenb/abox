/**
 * What the core never posts and how it quotes, whatever the channel: a public thread's scope, abox's run id, characters
 * that hide or reorder text, a CommonMark code span. Used by `publicText` (publictext.ts) and `quotedBlock`.
 */

import { hasSecret, truncate } from "./util.js";

export interface PublicTextScope {
  /** The thread's repository as a link (the repo host's remote without `.git`): the one place a link may point; "" none. */
  repoUrl: string;
  /** A project run's other members as links: a link into one stays a link too. */
  memberUrls?: readonly string[];
  otherRepos: readonly string[];
  secrets?: readonly string[];
  plain?: readonly string[];
}

/** No repository link and no other repository: every link in the text shows as text. */
export const NO_SCOPE: PublicTextScope = { repoUrl: "", otherRepos: [] };

/** Every configured repository but the thread's and, in a project, its members (`members`, any case). */
export function otherRepositories(configured: readonly string[], repo: string, members: readonly string[] = []): string[] {
  const own = new Set([repo, ...members].map((slug) => slug.toLowerCase()));
  return configured.filter((slug) => !own.has(slug.toLowerCase()));
}

export const RUN_ID = /\b\d{17}-[0-9a-f]{8}\b/;

// Characters that hide or reorder text (control, format, private-use, variation selectors, blank fillers). Tabs and
// newlines stay.
const FILLERS = [0x034f, 0x115f, 0x1160, 0x17b4, 0x17b5, 0x2800, 0x3164, 0xffa0].map((c) => String.fromCodePoint(c)).join("");
const UNSAFE_CHARS = new RegExp(
  `[\\p{Cc}\\p{Cf}\\p{Co}${FILLERS}${String.fromCodePoint(0xfe00)}-${String.fromCodePoint(0xfe0f)}${String.fromCodePoint(0xe0100)}-${String.fromCodePoint(0xe01ef)}]`,
  "gu",
);
const LINE_SEPARATORS = new RegExp(`\\r\\n|\\r|[${String.fromCodePoint(0x2028)}${String.fromCodePoint(0x2029)}]`, "g");

export function stripUnsafeChars(text: string): string {
  return text.replace(LINE_SEPARATORS, "\n").replace(UNSAFE_CHARS, (char) => (char === "\t" || char === "\n" ? char : ""));
}

const CLOSING = /\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)\b[\s:]*(?=(?:[\w.-]+\/[\w.-]+)?#\d|[a-z]{1,10}-\d|https?:\/\/)/gi;

/**
 * A thread's title as a commit's subject or a change's title: anybody may have written it, so it is one visible line
 * that notifies nobody (`@ name`) and closes no other thread (`Closes issue #12` is not a closing word's form).
 */
export function publicTitle(title: string): string {
  const line = stripUnsafeChars(title).replace(/\s*[\r\n]+\s*/g, " ").trim().replace(/(?<!\w)@(?=\w)/g, "@ ").replace(CLOSING, "$1 issue ");
  return line === "" ? "(no title)" : line;
}

export function escapeRegExp(text: string): string {
  return text.replace(/[\\^$.*+?()[\]{}|/-]/g, "\\$&");
}

export function namesRepository(text: string, slugs: readonly string[]): boolean {
  return slugs.some(
    (slug) =>
      slug !== "" &&
      new RegExp(`(?<![A-Za-z0-9_])${escapeRegExp(slug)}(?![\\w-]|\\.(?!git(?![\\w-]))\\w)`, "i").test(text),
  );
}

/** A run of backticks longer than any in the text, at least `least`: the text cannot close it. */
export function fenceFor(text: string, least: number): string {
  return "`".repeat(Math.max(least, 1 + Math.max(0, ...(text.match(/`+/g) ?? []).map((run) => run.length))));
}

export function inlineCode(text: string): string {
  const clean = stripUnsafeChars(text).replace(/\s*\n\s*/g, " ").trim();
  return codeSpan(clean);
}

/** `text` as a Markdown code span, spaced when a backtick starts or ends it. */
export function codeSpan(text: string): string {
  const fence = fenceFor(text, 1);
  const pad = text.startsWith("`") || text.endsWith("`") ? " " : "";
  return `${fence}${pad}${text}${pad}${fence}`;
}

export interface PublicTextOptions {
  inline?: boolean;
  prepare?: (clean: string) => string;
}

/**
 * Untrusted multi-line text as a quoted code block, or null when it must be left out. The model can read all of its
 * account's home, so the text is hostile on a public thread: the fence cannot be closed from inside (so `@user`,
 * `repo#12`, links, images and HTML render as plain text), every line is quoted so none starts with the mention prefix,
 * control, C1, zero-width and bidirectional characters are removed, and a credential-looking text, another configured
 * repository's name (`otherRepos`) or a run id leaves it out entirely. `tail` keeps the last lines.
 */
export function quotedBlock(
  raw: string,
  otherRepos: readonly string[],
  limit: { lines: number; chars: number; tail?: boolean },
): string | null {
  const lines = stripUnsafeChars(raw)
    .split("\n")
    .map((line) => line.trimEnd())
    .filter((line) => line.trim() !== "");
  const whole = lines.join("\n");
  if (!whole || hasSecret(whole) || RUN_ID.test(whole) || namesRepository(whole, otherRepos)) return null;
  const kept = (limit.tail ? lines.slice(-limit.lines) : lines.slice(0, limit.lines)).join("\n");
  const text =
    kept.length <= limit.chars
      ? kept
      : limit.tail
        ? `[... earlier output cut ...]\n${kept.slice(-limit.chars)}`
        : truncate(kept, limit.chars);
  const fence = fenceFor(text, 3);
  return [`> ${fence}`, ...text.split("\n").map((line) => `> ${line}`), `> ${fence}`].join("\n");
}
