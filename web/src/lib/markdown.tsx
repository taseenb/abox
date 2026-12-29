import { Fragment, useMemo, type ReactNode } from "react";

import { Code, CodeBlock } from "@/components/ui/code";
import { cn } from "@/lib/cn";

/**
 * Markdown as React elements: the subset the terminal's renderer reads (cli/internal/ui/markdown.go) and the
 * extensions models write: ATX headings, paragraphs, bullet and numbered lists nested by their indentation, fenced code, block
 * quotes, rules, tables (a header row over a delimiter row, its columns' alignment; any other pipe block as written),
 * inline code, **bold**, *em* and _em_, ~~struck~~, links, and http(s) addresses written bare or in <angle brackets>.
 * Every character of the text is text: no element is made from HTML in it, and a link is an element only to an http
 * or https address without credentials; any other shows as its text and its address, as the terminal shows every link.
 *
 * An answer is the model's words, which an injected prompt can steer, so the renderer is bounded: quotes, lists
 * and links nest NEST_MAX deep at most (a deeper one is its text: a stack overflow in a render would blank the page),
 * and every scan is linear in the text (60 KB of unclosed markers would otherwise freeze the tab).
 */

/** How deep quotes and lists nest (counted together), and links in a link's text. */
export const NEST_MAX = 16;

/** The most columns a table is drawn with: a wider one is drawn as written (its cells stay linear in the text). */
export const TABLE_COLUMNS_MAX = 32;

type Block =
  | { kind: "heading"; level: number; text: string }
  | { kind: "paragraph"; lines: string[] }
  | { kind: "code"; lines: string[] }
  | { kind: "quote"; blocks: Block[] }
  | { kind: "table"; lines: string[] }
  | { kind: "rule" }
  | { kind: "list"; ordered: boolean; start: number; items: Block[][] };

type ListBlock = Extract<Block, { kind: "list" }>;
type Paragraph = Extract<Block, { kind: "paragraph" }>;

const FENCE = /^( *)(`{3,}|~{3,})/;
const HEADING_OPEN = /^ {0,3}(#{1,6})(?![^ \t])/;
// the s flag: `.` takes every character, so a line that ends in U+2028 cannot backtrack over a long run of blanks
const ITEM = /^( *)([-*+]|[0-9]{1,9}[.)])(?:([ \t]+)(.*))?$/s;
const RULE = /^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$/;
const QUOTE = /^ {0,3}> ?(.*)$/;
// cells and pipes with blanks between, no two blank runs side by side (they would backtrack quadratically)
const TABLE_SEP = /^ *\|? *:?-+:?(?: *\| *:?-+:?)*(?: *\|)? *$/;

const isBlank = (c: string | undefined): boolean => c === " " || c === "\t";

/**
 * An ATX heading's level and text, its closing #s and blanks dropped; null for any other line. By hand: a regex's lazy
 * text before an optional closing sequence backtracks quadratically over a long run of blanks.
 */
function headingOf(line: string): { level: number; text: string } | null {
  const open = HEADING_OPEN.exec(line);
  if (open === null) return null;
  const rest = line.slice(open[0].length);
  if (/[\u2028\u2029]/.test(rest)) return null; // as the regex's `.` read it: not a heading
  let start = 0;
  let end = rest.length;
  while (start < end && isBlank(rest[start])) start += 1;
  while (end > start && isBlank(rest[end - 1])) end -= 1;
  let hashes = end;
  while (hashes > start && rest[hashes - 1] === "#") hashes -= 1;
  let blanks = hashes;
  while (blanks > start && isBlank(rest[blanks - 1])) blanks -= 1;
  if (hashes < end && blanks < hashes) end = blanks; // a closing sequence: blanks, then #s to the end
  return { level: (open[1] ?? "#").length, text: rest.slice(start, end) };
}

const indentOf = (line: string): number => /^ */.exec(line)?.[0].length ?? 0;

/** A line that starts with a pipe, or one with a pipe over a delimiter row (a|b over ---|---). */
function isTable(lines: string[], i: number): boolean {
  const line = lines[i] ?? "";
  if (line.trim().startsWith("|")) return true;
  const next = lines[i + 1] ?? "";
  return line.includes("|") && next.includes("|") && next.includes("-") && TABLE_SEP.test(next);
}

type Align = "left" | "center" | "right" | null;

/** A table row's cells: split at the pipes not escaped (`\|` is a pipe in a cell), the outer ones dropped. */
function cellsOf(line: string): string[] {
  const row = line.trim();
  const cells: string[] = [];
  let cell = "";
  for (let i = 0; i < row.length; i += 1) {
    const c = row[i] ?? "";
    if (c === "\\" && row[i + 1] === "|") {
      cell += "|";
      i += 1;
    } else if (c === "|") {
      cells.push(cell);
      cell = "";
    } else cell += c;
  }
  cells.push(cell);
  if (row.startsWith("|")) cells.shift();
  if (row.endsWith("|") && !row.endsWith("\\|") && cells.length > 0) cells.pop();
  return cells.map((text) => text.trim());
}

const alignOf = (cell: string): Align => {
  const left = cell.startsWith(":");
  const right = cell.endsWith(":");
  return left && right ? "center" : right ? "right" : left ? "left" : null;
};

/**
 * A pipe block as a table: a header row, a delimiter row with as many cells (each one's alignment), then the body's
 * rows, each cut or filled to the header's width. Null when it is none (no delimiter row, other counts, more than
 * TABLE_COLUMNS_MAX columns): the block is drawn as written.
 */
export function tableOf(lines: string[]): { header: string[]; align: Align[]; rows: string[][] } | null {
  const [head, delimiter, ...body] = lines;
  if (head === undefined || delimiter === undefined || !TABLE_SEP.test(delimiter)) return null;
  const header = cellsOf(head);
  const align = cellsOf(delimiter).map(alignOf);
  if (header.length === 0 || header.length !== align.length || header.length > TABLE_COLUMNS_MAX) return null;
  const rows = body.map((line) => {
    const cells = cellsOf(line).slice(0, header.length);
    while (cells.length < header.length) cells.push("");
    return cells;
  });
  return { header, align, rows };
}

/** The code block opened at lines[i]: its lines without the fence's indentation, and the index of its last line. */
function fenced(lines: string[], i: number): [string[], number] {
  const open = FENCE.exec(lines[i] ?? "");
  const indent = open?.[1]?.length ?? 0;
  const fence = open?.[2] ?? "```";
  const code: string[] = [];
  for (i += 1; i < lines.length; i += 1) {
    const line = lines[i] ?? "";
    const trimmed = line.trim();
    if (trimmed.startsWith(fence) && trimmed.split(fence[0] ?? "`").join("") === "") return [code, i];
    code.push(line.slice(Math.min(indent, indentOf(line))));
  }
  while (code.length > 0 && (code.at(-1) ?? "").trim() === "") code.pop();
  return [code, i];
}

/** An open list item: its marker's column, the column its text starts at, its list and its blocks. */
interface Open {
  marker: number;
  content: number;
  list: ListBlock;
  item: Block[];
}

/**
 * The text's blocks, at `depth` quotes and lists deep. A list item's marker column decides its nesting (deeper than the
 * open item's: inside it); a line right after a paragraph or an item goes on its text; after a blank line, a line
 * indented to an open item's text is that item's. A quote or a list that would nest deeper than NEST_MAX is text.
 */
export function parseMarkdown(text: string, depth = 0): Block[] {
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  const root: Block[] = [];
  let stack: Open[] = [];
  let cur: Paragraph | null = null;
  const where = (): Block[] => stack.at(-1)?.item ?? root;
  // the innermost open item a line indented this far belongs to; none: the lists end
  const inside = (indent: number) => {
    while (stack.length > 0 && (stack.at(-1)?.content ?? 0) > indent) stack.pop();
  };
  // an item at this column joins an open list (its marker's column), or opens one if that stays within NEST_MAX
  const fits = (indent: number): boolean => {
    const kept = stack.findLastIndex((open) => open.marker <= indent) + 1;
    return stack[kept - 1]?.marker === indent || depth + kept < NEST_MAX;
  };
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i] ?? "";
    if (line.trim() === "") {
      cur = null;
      continue;
    }
    const indent = indentOf(line);
    const heading = headingOf(line);
    const item = ITEM.exec(line);
    if (FENCE.test(line)) {
      inside(indent);
      const [code, end] = fenced(lines, i);
      where().push({ kind: "code", lines: code });
      i = end;
      cur = null;
    } else if (heading !== null) {
      stack = [];
      if (heading.text !== "") root.push({ kind: "heading", ...heading });
      cur = null;
    } else if (RULE.test(line)) {
      stack = [];
      root.push({ kind: "rule" });
      cur = null;
    } else if (depth < NEST_MAX && QUOTE.test(line)) {
      stack = [];
      const quoted: string[] = [];
      for (; i < lines.length && QUOTE.test(lines[i] ?? ""); i += 1) quoted.push(QUOTE.exec(lines[i] ?? "")?.[1] ?? "");
      i -= 1;
      root.push({ kind: "quote", blocks: parseMarkdown(quoted.join("\n"), depth + 1) });
      cur = null;
    } else if (isTable(lines, i)) {
      stack = [];
      const table: string[] = [];
      for (; i < lines.length && (lines[i] ?? "").includes("|") && (lines[i] ?? "").trim() !== ""; i += 1) table.push(lines[i] ?? "");
      i -= 1;
      root.push({ kind: "table", lines: table });
      cur = null;
    } else if (item !== null && fits(indent)) {
      const marker = item[2] ?? "-";
      const ordered = /[0-9]/.test(marker);
      while (stack.length > 0 && (stack.at(-1)?.marker ?? 0) > indent) stack.pop();
      let top = stack.at(-1);
      if (top !== undefined && top.marker === indent && top.list.ordered !== ordered) {
        stack.pop(); // the other kind of list at the same column: a new list beside it
        top = undefined;
      }
      const blocks: Block[] = [];
      cur = { kind: "paragraph", lines: [item[4] ?? ""] };
      blocks.push(cur);
      const content = indent + marker.length + Math.max((item[3] ?? "").length, 1);
      if (top !== undefined && top.marker === indent) {
        top.list.items.push(blocks);
        top.item = blocks;
        top.content = content;
      } else {
        const list: ListBlock = { kind: "list", ordered, start: ordered ? Number.parseInt(marker, 10) : 1, items: [blocks] };
        where().push(list);
        stack.push({ marker: indent, content, list, item: blocks });
      }
    } else if (cur !== null) {
      cur.lines.push(line.trim());
    } else {
      inside(indent);
      cur = { kind: "paragraph", lines: [line.trim()] };
      where().push(cur);
    }
  }
  return root;
}

// ---- inline spans

const BOLD = 1;
const ITALIC = 2;
const CODE = 4;
const STRIKE = 8;

type Run = { kind: "text"; text: string; style: number } | { kind: "link"; url: string; runs: Run[]; style: number };

const PUNCT = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~";
const isSpace = (c: string | undefined): boolean => isBlank(c) || c === "\n";
const isWord = (c: string | undefined): boolean => c !== undefined && (c.charCodeAt(0) >= 0x80 || /\w/.test(c));

/** A marker before a non-space (an underscore not inside a word: snake_case stays text). */
function opens(s: string, i: number, n: number, ch: string): boolean {
  if (i + n >= s.length || isSpace(s[i + n])) return false;
  return ch !== "_" || i === 0 || !isWord(s[i - 1]);
}

/** A marker after a non-space (an underscore not inside a word). */
function closes(s: string, i: number, n: number, ch: string): boolean {
  if (i === 0 || isSpace(s[i - 1])) return false;
  return ch !== "_" || i + n >= s.length || !isWord(s[i + n]);
}

/** Where the last marker able to close a span starts, -1 when none can: a closer follows `from` when it is at or after it. */
function lastCloser(s: string, marker: string): number {
  for (let j = s.lastIndexOf(marker); j >= 0; j = j > 0 ? s.lastIndexOf(marker, j - 1) : -1) {
    if (closes(s, j, marker.length, marker[0] ?? "")) return j;
  }
  return -1;
}

/** Where the run of exactly n backticks closing a code span starts, -1 when none does. */
function closingTicks(s: string, from: number, n: number): number {
  for (let j = s.indexOf("`", from); j >= 0; ) {
    let m = 0;
    while (s[j + m] === "`") m += 1;
    if (m === n) return j;
    j = s.indexOf("`", j + m);
  }
  return -1;
}

const CLOSER: Record<string, string> = { "[": "]", "(": ")" };

/** The index of the bracket closing the one at s[at], nested pairs and escapes skipped; -1 when none does. */
function matching(s: string, at: number): number {
  const open = s[at] ?? "";
  const close = CLOSER[open] ?? "";
  let depth = 0;
  for (let i = at; i < s.length; i += 1) {
    if (s[i] === "\\") i += 1;
    else if (s[i] === open) depth += 1;
    else if (s[i] === close && (depth -= 1) === 0) return i;
  }
  return -1;
}

const ESCAPED = -2;

/**
 * `matching` for every bracket of s in one pass (a scan from each unclosed bracket is quadratic): an opening bracket's
 * partner or -1; ESCAPED for any other index, where `matching` from that bracket is asked instead (its escapes are
 * read from it, not from the text's start).
 */
function partners(s: string): Int32Array {
  const pair = new Int32Array(s.length).fill(ESCAPED);
  const open: Record<string, number[]> = { "[": [], "(": [] };
  for (let i = 0; i < s.length; i += 1) {
    const c = s[i] ?? "";
    if (c === "\\") i += 1;
    else if (c === "[" || c === "(") {
      pair[i] = -1;
      open[c]?.push(i);
    } else if (c === "]" || c === ")") {
      const at = open[c === "]" ? "[" : "("]?.pop();
      if (at !== undefined) pair[at] = i;
    }
  }
  return pair;
}

/** The address without the angle brackets around it (by hand: `>+$` backtracks quadratically over a long run of `>`). */
function unbracketed(url: string): string {
  let start = 0;
  let end = url.length;
  while (start < end && url[start] === "<") start += 1;
  while (end > start && url[end - 1] === ">") end -= 1;
  return url.slice(start, end);
}

/** [text](url "title") at s[at]: its text, its url (no title), the index after it; null when none starts there. */
function link(s: string, at: number, partner: (at: number) => number): { text: string; url: string; end: number } | null {
  const close = partner(at);
  if (close < 0 || s[close + 1] !== "(") return null;
  const end = partner(close + 1);
  if (end < 0) return null;
  const url = unbracketed(s.slice(close + 2, end).trim().split(/[ \t]/)[0] ?? "");
  return { text: s.slice(at + 1, close), url, end: end + 1 };
}

/** An http(s) address's start (a regex: the build keeps no origin-like string, tests/web-dist.test.sh). */
const SCHEME = /^https?:\/\//i;

/** Characters an address written bare may end with that are the sentence's, not its own (the autolink extension's list). */
const TRAILING = "?!.,:*_~'\"";

/**
 * An http(s) address at s[at]: in angle brackets (`<https://…>`, the brackets dropped), or bare after a blank, the
 * text's start or one of `*_~(` (its trailing punctuation and an unpaired closing parenthesis left out). Its url and
 * the index after it; `end` alone when none starts there: how far the scan read, so no later start before it scans
 * again (a long address with no blank in it is read once).
 */
function autolink(s: string, at: number): { url: string; end: number } | { url: null; end: number } {
  const angled = s[at] === "<";
  const from = angled ? at + 1 : at;
  if (!SCHEME.test(s.slice(from, from + 8))) return { url: null, end: at };
  if (!angled && at > 0 && !isSpace(s[at - 1]) && !"*_~(".includes(s[at - 1] ?? "")) return { url: null, end: at };
  let end = from;
  while (end < s.length && !isSpace(s[end]) && s[end] !== "<" && s[end] !== ">") end += 1;
  if (angled) {
    if (s[end] !== ">") return { url: null, end };
    const url = s.slice(from, end);
    return safeHref(url) === null ? { url: null, end } : { url, end: end + 1 };
  }
  const scanned = end;
  let opened = 0;
  let closed = 0;
  for (let i = from; i < end; i += 1) {
    if (s[i] === "(") opened += 1;
    else if (s[i] === ")") closed += 1;
  }
  for (;;) {
    const last = s[end - 1] ?? "";
    if (TRAILING.includes(last)) end -= 1;
    else if (last === ")" && closed > opened) {
      end -= 1;
      closed -= 1;
    } else break;
  }
  const url = s.slice(from, end);
  return /^https?:\/\/[^/?#]/i.test(url) && safeHref(url) !== null ? { url, end } : { url: null, end: scanned };
}

/**
 * Text's runs in base's style and its own spans': code kept as written, emphasis, links and images (as links), escapes.
 * `depth`: links this text is inside; at NEST_MAX a link is its text.
 */
function parseInline(s: string, base = 0, depth = 0): Run[] {
  const out: Run[] = [];
  let open = 0;
  let em = "";
  let buf = "";
  // the scans, once each, when first needed
  const last = new Map<string, number>();
  const closerAfter = (from: number, marker: string): boolean => {
    if (!last.has(marker)) last.set(marker, lastCloser(s, marker));
    return (last.get(marker) ?? -1) >= from;
  };
  let pairs: Int32Array | null = null;
  const partner = (at: number): number => {
    pairs ??= partners(s);
    const found = pairs[at] ?? ESCAPED;
    return found === ESCAPED ? matching(s, at) : found;
  };
  const style = () => base | open;
  // where the last address scan that found none ended: no start before it is scanned again
  let scannedTo = -1;
  const flush = () => {
    if (buf !== "") out.push({ kind: "text", text: buf, style: style() });
    buf = "";
  };
  // closes the span marker opened, or opens one when a closing marker follows; false: the marker is text
  const toggle = (flag: number, marker: string, i: number): boolean => {
    const ch = marker[0] ?? "";
    if ((open & flag) !== 0) {
      if ((flag === ITALIC && em !== ch) || !closes(s, i, marker.length, ch)) return false;
      flush();
      open &= ~flag;
      return true;
    }
    if (!opens(s, i, marker.length, ch) || !closerAfter(i + marker.length, marker)) return false;
    flush();
    open |= flag;
    if (flag === ITALIC) em = ch;
    return true;
  };
  for (let i = 0; i < s.length; ) {
    const c = s[i] ?? "";
    if (c === "\\" && PUNCT.includes(s[i + 1] ?? "\n")) {
      buf += s[i + 1];
      i += 2;
    } else if (c === "`") {
      let n = 0;
      while (s[i + n] === "`") n += 1;
      const end = closingTicks(s, i + n, n);
      if (end < 0) {
        buf += s.slice(i, i + n);
        i += n;
        continue;
      }
      let code = s.slice(i + n, end);
      if (code.length >= 2 && code.startsWith(" ") && code.endsWith(" ") && code.trim() !== "") code = code.slice(1, -1);
      flush();
      out.push({ kind: "text", text: code, style: style() | CODE });
      i = end + n;
    } else if (c === "[" || (c === "!" && s[i + 1] === "[")) {
      const at = c === "!" ? i + 1 : i;
      const found = depth < NEST_MAX ? link(s, at, partner) : null;
      if (found === null) {
        buf += c;
        i += 1;
        continue;
      }
      flush();
      const runs = found.text === "" ? [] : parseInline(found.text, style(), depth + 1);
      if (found.url === "") for (const run of runs) out.push(run);
      else out.push({ kind: "link", url: found.url, runs, style: style() });
      i = found.end;
    } else if ((c === "<" || c === "h" || c === "H") && i >= scannedTo && (s[i + 1] === "h" || s[i + 1] === "H" || c !== "<")) {
      const found = autolink(s, i);
      if (found.url === null) {
        scannedTo = Math.max(found.end, i + 1);
        buf += c;
        i += 1;
        continue;
      }
      flush();
      out.push({ kind: "link", url: found.url, runs: [], style: style() });
      i = found.end;
    } else if (s.startsWith("~~", i)) {
      if (!toggle(STRIKE, "~~", i)) buf += "~~";
      i += 2;
    } else if (s.startsWith("__", i)) {
      buf += "__"; // no strong underscore: __init__ stays text
      i += 2;
    } else if (s.startsWith("**", i)) {
      if (!toggle(BOLD, "**", i)) buf += "**";
      i += 2;
    } else if (c === "*" || c === "_") {
      if (!toggle(ITALIC, c, i)) buf += c;
      i += 1;
    } else {
      buf += c;
      i += 1;
    }
  }
  flush();
  return out;
}

/** The address a link may open: http or https, no credentials; null for any other (javascript:, data:, relative). */
export function safeHref(url: string): string | null {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  if (parsed.username !== "" || parsed.password !== "") return null;
  return parsed.href;
}

function styled(text: string, style: number, key: number): ReactNode {
  let node: ReactNode = text;
  if ((style & CODE) !== 0) node = <Code>{node}</Code>;
  if ((style & STRIKE) !== 0) node = <del>{node}</del>;
  if ((style & ITALIC) !== 0) node = <em>{node}</em>;
  if ((style & BOLD) !== 0) node = <strong className="font-semibold">{node}</strong>;
  return <Fragment key={key}>{node}</Fragment>;
}

/** The characters a link's text shows, its spans' and inner links' included. */
const plain = (runs: Run[]): string => runs.map((run) => (run.kind === "text" ? run.text : run.runs.length === 0 ? run.url : plain(run.runs))).join("");

/** The host an address's text names, as written (lowercased): "abox docs" names "abox". */
const writtenHost = (said: string): string => (/^(?:[a-z][a-z0-9+.-]*:\/\/)?([^/?#\s]*)/i.exec(said)?.[1] ?? "").toLowerCase();

/**
 * The host drawn after a link (as the CLI draws its address): an answer is the model's words, which can label
 * a link "abox docs" and point it anywhere. None when the text is the address (`isAddress`: a bare one, or its own link
 * text) or its host, as written. A look-alike host is written in other letters than the browser goes to (punycode), so
 * its host is drawn even when the text is its address.
 */
export function linkHost(href: string, text: string, isAddress = false): string | null {
  const host = new URL(href).host;
  const said = text.trim();
  if (writtenHost(said) !== host) return host;
  return isAddress || said === host || said === href || said === href.replace(/\/$/, "") ? null : host;
}

/** A link inside a link's text is drawn as its text (no anchor in an anchor). */
function inline(runs: Run[], inLink = false): ReactNode[] {
  return runs.map((run, key) => {
    if (run.kind === "text") return run.style === 0 ? run.text : styled(run.text, run.style, key);
    const href = inLink ? null : safeHref(run.url);
    const label = run.runs.length === 0 ? [styled(run.url, run.style, 0)] : inline(run.runs, true);
    const text = run.runs.length === 0 ? run.url : plain(run.runs);
    if (href === null) {
      return (
        <span key={key}>
          {label}
          {text === run.url ? null : ` (${run.url})`}
        </span>
      );
    }
    const host = linkHost(href, text, text === run.url);
    return (
      <Fragment key={key}>
        <a href={href} target="_blank" rel="noopener noreferrer" title={href} className="font-medium text-foreground underline decoration-muted-foreground underline-offset-2 hover:decoration-foreground">
          {label}
        </a>
        {host !== null ? <span className="text-muted-foreground"> ({host})</span> : null}
      </Fragment>
    );
  });
}

const HEADINGS = ["h3", "h4", "h5", "h6"] as const;

const ALIGN: Record<string, string> = { left: "text-left", center: "text-center", right: "text-right", null: "" };

function blocks(list: Block[]): ReactNode[] {
  return list.map((block, key) => {
    switch (block.kind) {
      case "heading": {
        // below the panel's own title (an h2)
        const Tag = HEADINGS[Math.min(block.level, HEADINGS.length) - 1] ?? "h6";
        return (
          <Tag key={key} className={cn("font-semibold text-foreground", block.level <= 2 ? "text-title" : "text-body")}>
            {inline(parseInline(block.text))}
          </Tag>
        );
      }
      case "paragraph":
        return <p key={key}>{inline(parseInline(block.lines.join(" ")))}</p>;
      case "code":
        return (
          <CodeBlock key={key} scrolls aria-label="Code">
            {block.lines.join("\n")}
          </CodeBlock>
        );
      case "table": {
        const table = tableOf(block.lines);
        if (table === null)
          return (
            <CodeBlock key={key} scrolls aria-label="Table">
              {block.lines.join("\n")}
            </CodeBlock>
          );
        const cell = (c: number) => cn("px-3 py-2", ALIGN[table.align[c] ?? "null"]);
        return (
          <div key={key} role="region" tabIndex={0} aria-label="Table" className="kit-bordered overflow-x-auto">
            <table className="w-full text-left text-body tabular-nums">
              <thead className="bg-muted/50 text-label text-muted-foreground">
                <tr>
                  {table.header.map((text, c) => (
                    <th key={c} scope="col" className={cn(cell(c), "font-medium")}>
                      {inline(parseInline(text))}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y">
                {table.rows.map((row, r) => (
                  <tr key={r}>
                    {row.map((text, c) => (
                      <td key={c} className={cn(cell(c), "align-top")}>
                        {inline(parseInline(text))}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        );
      }
      case "quote":
        return (
          <blockquote key={key} className="space-y-2 border-l-2 pl-3 text-muted-foreground">
            {blocks(block.blocks)}
          </blockquote>
        );
      case "rule":
        return <hr key={key} className="border-line" />;
      case "list": {
        const items = block.items.map((item, n) => (
          <li key={n} className="space-y-1 pl-1">
            {blocks(item)}
          </li>
        ));
        return block.ordered ? (
          <ol key={key} start={block.start === 1 ? undefined : block.start} className="list-decimal space-y-1 pl-5 marker:text-muted-foreground">
            {items}
          </ol>
        ) : (
          <ul key={key} className="list-disc space-y-1 pl-5 marker:text-muted-foreground">
            {items}
          </ul>
        );
      }
    }
  });
}

/**
 * Bidirectional controls and U+2028/U+2029 drawn as "?", as the CLI draws them: they reorder what follows, so a command
 * would show in another order than the text copied.
 */
const BIDI = /[\u061c\u200e\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069]/g;

export function markBidi(text: string): string {
  return text.replace(BIDI, "?");
}

/** Markdown text drawn as elements: never as HTML. */
export function Markdown({ text, className }: { text: string; className?: string }) {
  const drawn = useMemo(() => blocks(parseMarkdown(markBidi(text))), [text]);
  return <div className={cn("min-w-0 space-y-3 text-body leading-relaxed break-words", className)}>{drawn}</div>;
}
