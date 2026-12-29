import { stripUnsafeChars } from "./safetext.js";
import { redact } from "./util.js";

export const MASKED = "[MASKED]";

export const PREVIEW_CHARS = 500;

/** Masking runs on this much of the text, before the cut to `PREVIEW_CHARS`, so a multi-line block is seen whole. */
export const MASK_WINDOW_CHARS = 64 * 1024;

/** The window's tail is dropped too: a secret straddling its end would show as a fragment. */
const WINDOW_BACKOFF_CHARS = 2 * 1024;

// A name holding a secret contains one of these ("contains": a word boundary would let `APIKEY` through). `pass`,
// `pwd`, `auth` count only as whole words.
const SENSITIVE_NAME = /key|token|secret|password|passwd|passphrase|credential|private|authoriz|cookie|sessionid|(?<![a-z])(?:pass|pwd|auth)(?![a-z])/i;
const isSensitive = (name: string): boolean => SENSITIVE_NAME.test(name);

const VALUE = String.raw`"(?:\\.|[^"\\\n])*"|'[^'\n]*'|\S+`;
const ENTRY_VALUE = String.raw`"(?:\\.|[^"\\\n])*"|'[^'\n]*'|\[[^\]\n]{0,2000}\]|\{[^}\n]{0,2000}\}|[^\s,}\]]+`;

// A line number in front of a line (`read`'s `12: `, `grep -n`'s `path:12:`). Bounded rules take the `u` flag: the
// bound counts code points, as the Go masker's runes.
const LINE_NUMBER = String.raw`(?:[^\s:]{0,200}:)?\d{1,7}[:-][ \t]?`;

// Each rule finds where a name and separator end (`HEAD`), then reads the value only when the name is sensitive; it is
// not consumed otherwise, so a secret inside it is still seen (`user=bob&password=x`).
const ASSIGNMENT_HEAD = /(?<![\w])([A-Za-z_][\w.-]{0,127})([ \t]*=[ \t]*)/g;
const FLAG_HEAD = /(?<![\w-])(--[A-Za-z][\w-]{0,127})([ \t]+)(?!-)/g;
const QUOTED_HEAD = /(["'])([\w.-]+)\1([ \t]*:[ \t]*)/g;
const COLON_HEAD = /(?<![\w"'.-])([A-Za-z_][\w-]{0,127})([ \t]*:[ \t]*)(?=\S)/g;
const COLON_VALUE = String.raw`"(?:\\.|[^"\\\n])*"|'[^'\n]*'|[^\s,;})\]]+`;
const YAML_LINE = new RegExp(String.raw`^((?:${LINE_NUMBER})?[ \t]*(?:-[ \t]+)?)([A-Za-z_][\w.-]{0,127})([ \t]*:[ \t]*)(\S.*)$`, "gmu");

const PEM_BLOCK = /-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)/g;
const AUTHORIZATION = /\b((?:Proxy-)?Authorization)([ \t]*:[ \t]*)[^"'\r\n]+/gi;
const QUOTED_HEADER = /(["'])([A-Za-z][\w-]*)(:[ \t]*)([^"'\n]*)\1/g;
const BEARER = /(\bBearer[ \t]+)[A-Za-z0-9._~+/=-]{8,}/gi;
const JWT = /\beyJ[\w-]{5,512}\.[\w-]{5,4096}\.[\w-]{0,1024}/g;
// `scheme://user:password@host`; the password may hold an `@`, so it runs to the last one before the path.
const URL_USERINFO = /\b([a-z][a-z0-9+.-]{0,31}:\/\/)[^\s/@:]*:[^\s/]*@/gi;
const USER_FLAG = /(?<![\w-])(-u|--user|--proxy-user)([ \t]+)(?!-)[^\s:'"]+:[^\s'"]+/g;
const DOTENV_LINE = new RegExp(String.raw`^((?:${LINE_NUMBER})?(?:export[ \t]+)?[A-Z_][A-Z0-9_]*=)(.+)$`, "gmu");
/** Three or more such lines in one preview are a dotenv file: every value in them is masked. */
const DOTENV_BLOCK_LINES = 3;

function maskedLike(value: string): string {
  const quote = value[0];
  return (quote === '"' || quote === "'") && value.length >= 2 && value.endsWith(quote)
    ? `${quote}${MASKED}${quote}`
    : MASKED;
}

function maskCredentials(text: string): string {
  return text
    .replace(AUTHORIZATION, `$1$2${MASKED}`)
    .replace(QUOTED_HEADER, (whole, quote: string, name: string, sep: string) =>
      isSensitive(name) ? `${quote}${name}${sep}${MASKED}${quote}` : whole,
    )
    .replace(BEARER, `$1${MASKED}`)
    .replace(JWT, MASKED)
    .replace(URL_USERINFO, `$1${MASKED}@`)
    .replace(USER_FLAG, `$1$2${MASKED}`);
}

function maskDotenvBlock(text: string): string {
  if ((text.match(DOTENV_LINE) ?? []).length < DOTENV_BLOCK_LINES) return text;
  return text.replace(DOTENV_LINE, `$1${MASKED}`);
}

/** Masks the value after every head whose name is sensitive; otherwise the scan goes on inside what follows. */
function maskAfterHeads(text: string, head: RegExp, nameGroup: number, valueSource: string, mask: (value: string) => string): string {
  const value = new RegExp(valueSource, "yu");
  head.lastIndex = 0;
  let out = "";
  let from = 0;
  for (let found = head.exec(text); found !== null; found = head.exec(text)) {
    if (!isSensitive(found[nameGroup] as string)) continue;
    const start = found.index + found[0].length;
    if (text.startsWith(MASKED, start)) continue; // an earlier rule already did
    value.lastIndex = start;
    const read = value.exec(text);
    if (read === null) continue;
    out += text.slice(from, start) + mask(read[0]);
    from = head.lastIndex = start + read[0].length;
  }
  return from === 0 ? text : out + text.slice(from);
}

function maskAssignments(text: string): string {
  let masked = maskAfterHeads(text, ASSIGNMENT_HEAD, 1, VALUE, () => MASKED);
  masked = maskAfterHeads(masked, FLAG_HEAD, 1, VALUE, () => MASKED);
  masked = maskAfterHeads(masked, QUOTED_HEAD, 2, ENTRY_VALUE, maskedLike);
  masked = maskAfterHeads(masked, COLON_HEAD, 1, COLON_VALUE, maskedLike);
  return masked.replace(YAML_LINE, (whole, lead: string, name: string, sep: string) => (isSensitive(name) ? `${lead}${name}${sep}${MASKED}` : whole));
}

export function maskPreview(text: string, secrets: readonly string[]): string {
  const cut = text.length > MASK_WINDOW_CHARS;
  // Invisible characters go first: a zero-width character inside a key would hide it from every pattern.
  const window = stripUnsafeChars(cut ? text.slice(0, MASK_WINDOW_CHARS - WINDOW_BACKOFF_CHARS) : text);

  // The key block first: `redact` would take the header line away and leave the body.
  let masked = redact(window.replace(PEM_BLOCK, MASKED), secrets, MASKED);
  masked = maskDotenvBlock(maskAssignments(maskCredentials(masked)));

  const total = cut ? masked.length + (text.length - (MASK_WINDOW_CHARS - WINDOW_BACKOFF_CHARS)) : masked.length;
  if (total <= PREVIEW_CHARS) return masked;
  return `${masked.slice(0, PREVIEW_CHARS)}…[${total - PREVIEW_CHARS} more characters]`;
}

/** `maskPreview`'s rules over all of `text`, no cut; a private key keeps its line count. */
export function maskText(text: string, secrets: readonly string[]): string {
  const clean = stripUnsafeChars(text);
  let masked = clean.replace(PEM_BLOCK, (block) => MASKED + "\n".repeat(block.split("\n").length - 1));
  masked = redact(masked, secrets, MASKED);
  return maskDotenvBlock(maskAssignments(maskCredentials(masked)));
}

const DIFF_FILE_HEAD = "\ndiff --git ";

// A unified diff masked. Rules that read a line from its start (dotenv, YAML) cannot see past a diff line's `+`, `-` or
// space, so each file's lines are masked without it and given it back; a file whose line count changed is masked whole.
export function maskDiff(diff: string, secrets: readonly string[]): string {
  const clean = stripUnsafeChars(diff);
  const starts = [0];
  for (let at = clean.indexOf(DIFF_FILE_HEAD); at >= 0; at = clean.indexOf(DIFF_FILE_HEAD, at + 1)) starts.push(at + 1);
  return starts.map((start, i) => maskDiffSection(clean.slice(start, starts[i + 1] ?? clean.length), secrets)).join("");
}

function maskDiffSection(section: string, secrets: readonly string[]): string {
  const lines = section.split("\n");
  const prefixes: string[] = [];
  let inHunk = false;
  const bodies = lines.map((line) => {
    if (line.startsWith("@@")) inHunk = true;
    const prefix = inHunk && /^[ +\-\\]/.test(line) ? (line[0] as string) : "";
    prefixes.push(prefix);
    return line.slice(prefix.length);
  });
  const masked = maskText(bodies.join("\n"), secrets).split("\n");
  if (masked.length !== lines.length) return maskText(section, secrets);
  return masked.map((line, i) => (prefixes[i] as string) + line).join("\n");
}
