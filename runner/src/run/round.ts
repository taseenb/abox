/**
 * A question round: its comment, and the reading of a person's reply to it. Pure. The questions are
 * model text: each goes through `postable` (masked, the public scope, cut). A reply is a person's words: the parser
 * only places them on the open questions' numbers, it never reads a command from them.
 */
import { DEFAULT_PREFIX } from "../config.js";
import { postable, WITHHELD, type RenderContext } from "./comments.js";
import type { DecisionEntry } from "./decisions-prompt.js";
import type { FooterSpec } from "./footer.js";

const LETTERS = "abcdefghijklmnopqrstuvwxyz";

/**
 * An entry as people can answer it: with its question or its recommendation left out of the comment it has no
 * recommendation, so neither a yes nor `go` accepts a text that nobody read; an option left out is no option.
 */
export function withoutUnseen(entry: DecisionEntry, ctx: RenderContext | undefined): DecisionEntry {
  const seen = (text: string): boolean => postable(text, ctx, "", { inline: true }) !== WITHHELD;
  const { options, ...rest } = entry;
  const kept = (options ?? []).filter(seen);
  const recommended = [entry.topic, entry.question, entry.recommended].every(seen) ? entry.recommended : "";
  return { ...rest, recommended, ...(kept.length > 0 ? { options: kept } : {}) };
}

/**
 * The round's comment: its questions numbered, each with its recommendation and its options (`a)`, `b)`), then what a
 * person can do (the round is in the footer, `roundFooter`).
 */
export function renderRound(entries: readonly DecisionEntry[], ctx: RenderContext | undefined): string {
  const prefix = ctx?.prefix ?? DEFAULT_PREFIX;
  const shown = (text: string): string => postable(text, ctx, "", { inline: true });
  const lines: string[] = [];
  for (const entry of entries) {
    lines.push(`${entry.n}. **${shown(entry.topic)}**: ${shown(entry.question)} → *${entry.recommended === "" ? "No recommendation" : `Recommended: ${shown(entry.recommended)}`}*`);
    for (const [i, option] of (entry.options ?? []).entries()) lines.push(`   - ${LETTERS[i]}) ${shown(option)}`);
  }
  lines.push("", `Reply here to answer, or \`${prefix} go\` to accept the recommendations for the rest.`);
  return lines.join("\n");
}

/** A round's footer: `questions · round 1 of 5`. */
export function roundFooter(round: number, of: number): FooterSpec {
  return { kind: "questions", detail: `round ${round} of ${of}` };
}

/** Numbers as words: "2", "2 and 4", "1, 2 and 4". */
const listed = (numbers: readonly number[]): string =>
  numbers.length < 2 ? numbers.join("") : `${numbers.slice(0, -1).join(", ")} and ${numbers.at(-1)}`;

/** The reply, every time, to a message that answers no open question (nor asks, steers or talks). */
export function unplacedText(prefix: string, open: readonly number[]): string {
  return `abox could not match this to a question. ${replyHow(prefix)} Still open: ${listed(open)}.`;
}

/** How to answer a round: a number, or `go`. */
const replyHow = (prefix: string): string => `Reply with its number, such as \`2: …\`, or \`${prefix} go\` for the recommendations.`;

/**
 * The reply, every time, to a message kept for the next session while a round waits (`lead`: "Kept for the
 * agent's next session. "), or not read there (the day's cap, a failure): what is still open.
 */
export function stillOpenText(lead: string, prefix: string, open: readonly number[]): string {
  return `${lead}Still open: ${listed(open)}. ${replyHow(prefix)}`;
}

/** The reply, every time, to a partial answer: what was noted, what is still open, and `go`. */
export function notedText(prefix: string, noted: readonly number[], open: readonly number[]): string {
  const what = noted.length === 1 ? `the answer to ${noted[0]}` : `the answers to ${listed(noted)}`;
  const go = open.length === 1 ? "the recommendation for it" : "the recommendations for those";
  return `Noted ${what}. Still open: ${listed(open)}. \`${prefix} go\` takes ${go}.`;
}

/** The words for the questions still open while a round waits: "Waiting for answers to 2 and 4." */
export function waitingText(open: readonly number[]): string {
  if (open.length === 0) return "";
  if (open.length === 1) return `Waiting for the answer to ${open[0]}.`;
  return `Waiting for answers to ${listed(open)}.`;
}

/** One answer a reply gives: `yes` takes the recommendation; `reply` is the person's words or the option they chose. */
interface ParsedAnswer {
  n: number;
  text: string;
  how: "reply" | "yes";
}

const YES = /^(?:yes|y|ok|okay|👍)$/iu;
const ALL_YES = /^(?:yes|y|ok|okay|👍|yes to all|all yes)$/iu;
/**
 * `N: text`, `N) text`, `N. text` and `N text` (a `.` only before a space: `1.5` is text); the second group is the mark
 * after the number. Only `N:` and `N)` take free text as exact: after `N.` or a space only a yes or an
 * option letter is ("2 days ago this broke" and a numbered list are the interpreter's).
 */
const NUMBERED = /^#?(\d{1,4})(\s*[:)]|\.(?=\s|$)|\s|$)\s*([\s\S]*)$/u;
/**
 * A comma, a semicolon or a full stop (before white space: `1.5` and `v2.0` are text) before a number, where a line
 * holds several answers ("1 yes, 2 b, 3: use Postgres", "1 yes. 2: length only").
 */
const BEFORE_NUMBER = /(?:[,;]|\.(?=\s))\s*(?=#?(\d{1,4})(?:\s*[:)]|\.(?=\s|$)|\s|$))/gu;

/** An option by its letter: `b`, `b)`, `b.`. */
const LETTER = /^([a-z])[).]?$/iu;

/** Trailing punctuation is not part of a `yes`. */
const bare = (text: string): string => text.trim().replace(/[.!]+$/u, "").trim();

/**
 * A line's parts: split before each open question's number only (`ports 80, 443` stays one part). Only a
 * line that starts with a number splits: "1 yes. 2: d" is two parts, and "Use port 80. 2 replicas" stays whole (free
 * text is never cut before a number). A first number that is not open still splits ("4 yes, 1 yes": 4 is ignored).
 */
function partsOf(line: string, open: ReadonlyMap<number, DecisionEntry>): string[] {
  if (!NUMBERED.test(line)) return [line];
  const parts: string[] = [];
  let start = 0;
  for (const match of line.matchAll(BEFORE_NUMBER)) {
    if (!open.has(Number(match[1]))) continue;
    parts.push(line.slice(start, match.index));
    start = match.index + match[0].length;
  }
  parts.push(line.slice(start));
  return parts.map((part) => part.trim()).filter((part) => part !== "");
}

/** What `rest` answers to `entry`: its recommendation, an option by its letter, or free text; null: nothing. */
function answerOf(entry: DecisionEntry, rest: string): ParsedAnswer | null {
  if (rest === "") return null;
  if (YES.test(bare(rest))) return entry.recommended === "" ? null : { n: entry.n, text: entry.recommended, how: "yes" };
  const letter = LETTER.exec(rest);
  if (letter) {
    // a letter is an option only on a question with options; on one without, it answers nothing
    const option = entry.options?.[LETTERS.indexOf(letter[1]!.toLowerCase())];
    return option === undefined ? null : { n: entry.n, text: option, how: "reply" };
  }
  return { n: entry.n, text: rest, how: "reply" };
}

/**
 * A person's reply read against the open questions: lines or parts (a line that starts with a number splits at `,`,
 * `;` or `. ` before each open question's number; a line that starts with free text stays whole), each
 * `N yes` (also `y`, `ok`, 👍), `N b` (an option), or `N: text` (also `N. text`, `N) text`, `N text`); a bare `yes`
 * (or `yes to all`, `all yes`) takes every open recommendation; with one question open, a reply with no numbered part
 * is its answer, whole ("Use port 80. 2 replicas"). A number that is not open is ignored, a quoted line (`>`) is
 * skipped, and an unnumbered line after a free answer continues it. `unplaced`: the reply answered nothing.
 * `exact`: every part is a form the parser knows (`N: text` or `N) text` and its continuation, `N yes`, `N b`, a
 * bare yes, or with one question open a lone option letter): only then is the reply placed by code; else the
 * interpreter reads it, so a question or an instruction is never taken as an answer (free text with one question open
 * is not exact, nor a free `N text` or `N. text`: "2 days ago this broke", a numbered list).
 */
export function parseReply(text: string, open: readonly DecisionEntry[]): { answers: ParsedAnswer[]; unplaced: boolean; exact: boolean } {
  const byN = new Map(open.map((entry) => [entry.n, entry]));
  const lines = text
    .split(/\r?\n/u)
    .map((line) => line.trim())
    .filter((line) => line !== "" && !line.startsWith(">"))
    .map((line) => line.replace(/^[-*•]\s+/u, ""));
  const body = lines.join("\n").trim();
  const found = new Map<number, ParsedAnswer>();
  let exact = true;
  if (body !== "" && ALL_YES.test(bare(body))) {
    for (const entry of open) if (entry.recommended !== "") found.set(entry.n, { n: entry.n, text: entry.recommended, how: "yes" });
  } else if (body !== "") {
    let numbered = false;
    let last: ParsedAnswer | null = null;
    for (const part of lines.flatMap((line) => partsOf(line, byN))) {
      const match = NUMBERED.exec(part);
      if (match === null) {
        if (last !== null) last.text = `${last.text}\n${part}`;
        else exact = false;
        continue;
      }
      numbered = true;
      last = null;
      const entry = byN.get(Number(match[1]));
      const rest = match[3]!.trim();
      // After `N.` or a space only a yes or an option letter is a form; free text there is the interpreter's
      if (!/[:)]/u.test(match[2]!) && !YES.test(bare(rest)) && !LETTER.test(rest)) exact = false;
      const answer = entry === undefined ? null : answerOf(entry, rest);
      if (answer === null) {
        if (entry !== undefined) exact = false;
        continue;
      }
      found.set(answer.n, answer);
      if (answer.how === "reply") last = answer;
    }
    if (!numbered && open.length === 1) {
      const answer = answerOf(open[0]!, body);
      if (answer !== null) found.set(answer.n, answer);
      exact = answer !== null && LETTER.test(body);
    }
  }
  const answers = [...found.values()].sort((a, b) => a.n - b.n);
  return { answers, unplaced: answers.length === 0, exact: exact && answers.length > 0 };
}
