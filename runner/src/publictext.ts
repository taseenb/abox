import { hasSecret } from "./util.js";
import { escapeRegExp, namesRepository, RUN_ID, stripUnsafeChars, type PublicTextOptions, type PublicTextScope } from "./safetext.js";

// Model text on a public thread is hostile data (the model reads all of its account's home and speaks as the bot).
// `publicText` is the core's: it makes a model's words inert for CommonMark with the common autolink extensions, whatever
// the event source (a source makes its own channel's syntax safe on top). It keeps markdown that reads as written but
// nothing that acts: no image (data leaves in its URL), HTML, ping, link out of the thread's repository (the scope's
// `repoUrl`), or line another bot could take for a command. Nothing is dropped from the middle (what is left could join
// into `@<b>alice`): it is escaped.

const NAMED: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", commat: "@", num: "#", sol: "/" };

function safeCodePoint(code: number): string {
  return Number.isInteger(code) && code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : "";
}

/** The text as a reader sees it after markdown (escapes, references, emphasis resolved): split-up names are whole. */
function readerView(text: string): string {
  return text
    .replace(/\\([!-/:-@[-`{-~])/g, "$1")
    .replace(/&#x([0-9a-f]{1,6});/gi, (_m, hex: string) => safeCodePoint(parseInt(hex, 16)))
    .replace(/&#(\d{1,7});/g, (_m, dec: string) => safeCodePoint(parseInt(dec, 10)))
    .replace(/&(amp|lt|gt|quot|apos|commat|num|sol);/gi, (_m, name: string) => NAMED[name.toLowerCase()] ?? "")
    .replace(/%2f/gi, "/")
    .replace(/[*~`]/g, "");
}

function maskPlain(text: string, plain: readonly string[] = []): string {
  let out = text;
  for (const value of plain) if (value.length >= 8) out = out.split(value).join("[REDACTED]");
  return out;
}

function mustNotPost(text: string, scope: PublicTextScope): boolean {
  for (const form of [text, readerView(text)]) {
    if (hasSecret(form, scope.secrets) || RUN_ID.test(form) || namesRepository(form, scope.otherRepos)) return true;
  }
  return false;
}

const ASCII_PUNCTUATION = /[!-/:-@[-`{-~]/;
const ALNUM = /[A-Za-z0-9]/;

const IMAGE = /!\[[^[\]]*\]\([^()\s]*(?:\([^()\s]*\)[^()\s]*)*(?:\s+(?:"[^"]*"|'[^']*'))?\)/y;
const LINK = /\[([^[\]`\\<>]*)\]\(([^()\s<>`\\]*)\)/y;
const LINK_TEXT = /^[\w ,;'"()+#-]{1,80}$/;
const ENTITY = /&(?:#\d+|#x[0-9a-f]+|[a-z][a-z0-9]*);/iy;
const MENTION = /@[A-Za-z0-9][A-Za-z0-9-]*(?:\/[A-Za-z0-9_.-]+)?/y;
const URL_AT = /(?:(?:https?|ftp):\/\/|www\.)[^\s<>`|\\]+/iy;
const EMAIL = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+/y;
const REFERENCE = /[A-Za-z0-9-]+(?:\/[A-Za-z0-9._-]+(?:#\d+|@[0-9a-f]{7,40}(?![0-9A-Za-z]))|@[0-9a-f]{7,40}(?![0-9A-Za-z]))/y;
const COMMAND = /^(\s*)(\/[A-Za-z][^\s`\\]*)/;

function matchAt(pattern: RegExp, text: string, index: number): RegExpExecArray | null {
  pattern.lastIndex = index;
  return pattern.exec(text);
}

/** A link into the thread's own repository or, in a project, a member's (`memberUrls`), never out of them. */
function inScope(url: string, scope: PublicTextScope): boolean {
  return isRepoUrl(url, scope.repoUrl) || (scope.memberUrls ?? []).some((memberUrl) => isRepoUrl(url, memberUrl));
}

/** A link into the repository (`repoUrl`, the repo host's remote without `.git`), never out of it. */
function isRepoUrl(url: string, repoUrl: string): boolean {
  if (repoUrl === "") return false;
  const match = new RegExp(`^${escapeRegExp(repoUrl)}([/?#][A-Za-z0-9._~/?#=&%:+@-]*)?$`, "i").exec(url);
  if (!match) return false;
  const rest = match[1] ?? "";
  return !/(^|[/?#])(?:\.|\.\.|%2e|%2e\.|\.%2e|%2e%2e)(?=[/?#]|$)/i.test(rest);
}

function trimAddress(url: string): string {
  let end = url.length;
  while (end > 0 && ".,;:!?'\")]}*_~".includes(url.charAt(end - 1))) end -= 1;
  return url.slice(0, end);
}

function renderProse(line: string, scope: PublicTextScope, startsLine: boolean): string {
  // Kept as parts and the last character: reading the end of a growing string flattens it (quadratic on a long line).
  const parts: string[] = [];
  let last = "";
  const emit = (part: string): void => {
    if (part === "") return;
    if (last === "`" && part.startsWith("`")) parts.push(" ");
    parts.push(part);
    last = part.charAt(part.length - 1);
  };
  const code = (value: string): string => `\`${value}\``;
  const prevIsAlnum = (): boolean => ALNUM.test(last);

  let i = 0;
  while (i < line.length) {
    const ch = line.charAt(i);

    if (ch === "\\") {
      const next = line.charAt(i + 1);
      if (next === "@") {
        i += 1;
      } else if (next !== "" && ASCII_PUNCTUATION.test(next)) {
        emit(ch + next);
        i += 2;
      } else {
        // A lone backslash is shown as one: doubled, it cannot escape what we emit after it.
        emit("\\\\");
        i += 1;
      }
      continue;
    }

    if (ch === "<" || ch === "|" || ch === "~" || (ch === "$" && !/[0-9]/.test(line.charAt(i + 1)))) {
      // HTML is shown, not stripped (stripping lets neighbours join). `$` is escaped so no `$...$` formula forms;
      // before a digit (a price) it stays.
      emit(`\\${ch}`);
      i += 1;
      continue;
    }

    if (ch === "`") {
      let run = 1;
      while (line.charAt(i + run) === "`") run += 1;
      let close = -1;
      for (let j = i + run; j < line.length && close < 0; ) {
        if (line.charAt(j) !== "`") {
          j += 1;
          continue;
        }
        let length = 1;
        while (line.charAt(j + length) === "`") length += 1;
        if (length === run) close = j;
        else j += length;
      }
      if (close >= 0) {
        emit(line.slice(i, close + run));
        i = close + run;
      } else {
        // A backtick that opens no span here must not open one later, after our own wrapping.
        emit("\\`".repeat(run));
        i += run;
      }
      continue;
    }

    if (ch === "!" && line.charAt(i + 1) === "[") {
      const image = matchAt(IMAGE, line, i);
      if (image) {
        emit("(image removed)");
        i += image[0].length;
        continue;
      }
    }

    if (ch === "[") {
      const link = matchAt(LINK, line, i);
      if (link && inScope(link[2] ?? "", scope) && LINK_TEXT.test(link[1] ?? "")) {
        emit(link[0]);
        i += link[0].length;
      } else {
        // Every other `[` stays text; taking out the brackets would let `@[ali](x)ce` join into a ping.
        emit("\\[");
        i += 1;
      }
      continue;
    }

    if (ch === "&" && matchAt(ENTITY, line, i)) {
      // `&#64;alice` would decode to a ping: keep the entity as text.
      emit("\\&");
      i += 1;
      continue;
    }

    if (ch === "@" && !prevIsAlnum()) {
      const mention = matchAt(MENTION, line, i);
      if (mention) {
        emit(code(mention[0]));
        i += mention[0].length;
        continue;
      }
    }

    if (ALNUM.test(ch) && !prevIsAlnum()) {
      const found = matchAt(URL_AT, line, i);
      if (found) {
        const url = trimAddress(found[0]);
        if (url.length > 0) {
          emit(inScope(url, scope) ? url : code(url));
          i += url.length;
          continue;
        }
      }
      const email = matchAt(EMAIL, line, i);
      if (email) {
        emit(code(email[0]));
        i += email[0].length;
        continue;
      }
      const reference = matchAt(REFERENCE, line, i);
      if (reference) {
        emit(code(reference[0]));
        i += reference[0].length;
        continue;
      }
    }

    emit(ch);
    i += 1;
  }

  // No line may start with a slash command (abox's own prefix, other bots' `/lgtm`): its first word is shown as code.
  const out = parts.join("");
  if (startsLine) {
    const command = COMMAND.exec(out);
    if (command) {
      const rest = out.slice(command[0].length);
      return `${command[1]}${code(command[2] ?? "")}${rest.startsWith("`") ? " " : ""}${rest}`;
    }
  }
  return out;
}

interface Fence {
  char: string;
  length: number;
}

const OPEN_FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const CLOSE_FENCE = /^ {0,3}(`{3,}|~{3,})\s*$/;
const ACTIVE_FENCES = new Set(["mermaid", "geojson", "topojson", "stl", "math", "suggestion"]);

function openingFence(line: string): (Fence & { info: string }) | null {
  const match = OPEN_FENCE.exec(line);
  const marker = match?.[1];
  if (!match || !marker) return null;
  const info = (match[2] ?? "").trim();
  // A backtick fence's info string cannot hold a backtick: that line is inline code, not a fence.
  if (marker.startsWith("`") && info.includes("`")) return null;
  return { char: marker.charAt(0), length: marker.length, info };
}

function closesFence(line: string, fence: Fence): boolean {
  const marker = CLOSE_FENCE.exec(line)?.[1];
  return marker !== undefined && marker.charAt(0) === fence.char && marker.length >= fence.length;
}

function safeInfo(info: string): string {
  const word = info.split(/\s+/)[0] ?? "";
  return /^[A-Za-z0-9_+#.-]{1,20}$/.test(word) && !ACTIVE_FENCES.has(word.toLowerCase()) ? word : "";
}

// null when the text must not be posted (a credential, a run id, another configured repository, as written or as read);
// "" when nothing is left. A caller never says what was refused.
export function publicText(text: string, scope: PublicTextScope, options: PublicTextOptions = {}): string | null {
  const clean = maskPlain(stripUnsafeChars(text), scope.plain).trim();
  if (!clean) return "";
  if (mustNotPost(clean, scope)) return null;
  const shaped = (options.prepare ? options.prepare(clean) : clean).trim();
  if (!shaped) return "";

  let result: string;
  if (options.inline) {
    result = renderProse(shaped.replace(/\s*\n\s*/g, " "), scope, false);
  } else {
    const out: string[] = [];
    let fence: Fence | null = null;
    for (const line of shaped.split("\n")) {
      if (fence) {
        if (closesFence(line, fence)) {
          out.push(fence.char.repeat(fence.length));
          fence = null;
        } else {
          // Code is shown as written; a line starting with a slash gets a space (no line of ours may start one).
          out.push(line.startsWith("/") ? ` ${line}` : line);
        }
        continue;
      }
      const opening = openingFence(line);
      if (opening) {
        fence = { char: opening.char, length: opening.length };
        out.push(`${opening.char.repeat(opening.length)}${safeInfo(opening.info)}`);
        continue;
      }
      out.push(renderProse(line, scope, true));
    }
    if (fence) out.push(fence.char.repeat(fence.length));
    result = out.join("\n");
  }
  result = result.trim();
  // The same checks on what is about to be posted: nothing the scan did may have made a name whole.
  return mustNotPost(result, scope) ? null : result;
}
