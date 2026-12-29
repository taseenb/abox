import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { cleanEnv } from "../../contracts/lib/run.js";
import { harnessEnvPrefixesOf, repoHostEnvPrefixesOf } from "./config.js";
import { findsSecret, maskSpans, secretSpans } from "./secretscan.js";

/** What may become a file name: one rule for the trail writer and every reader of `trails/`. */
export const SAFE_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

export function hasSecret(text: string, exact: readonly string[] = []): boolean {
  for (const value of exact) {
    if (value && value.length >= 8 && text.includes(value)) return true;
  }
  return findsSecret(text);
}

/** Removes credential-looking strings (secret-scan rules, abox's own shapes) and exact secret values of 8+ characters. */
export function redact(text: string, exact: readonly string[] = [], mark = "[REDACTED]"): string {
  let out = text;
  for (const value of exact) {
    if (value && value.length >= 8) out = out.split(value).join(mark);
  }
  return maskSpans(out, secretSpans(out), mark);
}

export function nowIso(): string {
  return new Date().toISOString();
}

/** Variable names providers read their key from (`providers.<id>.env`): scrubbed from every environment. */
let scrubbedProviderEnv: readonly string[] = [];

export function setScrubbedEnv(names: readonly string[]): void {
  scrubbedProviderEnv = [...names];
}

/** A reload's names join the list: a name scrubbed once stays so until agentd restarts. */
export function addScrubbedEnv(names: readonly string[]): void {
  scrubbedProviderEnv = [...new Set([...scrubbedProviderEnv, ...names])];
}

const PROVIDER_CREDENTIAL = /^provider_[a-z0-9][a-z0-9.-]*$/;

export function readProviderKeys(dir: string | undefined = process.env.CREDENTIALS_DIRECTORY): string[] {
  const values: string[] = [];
  if (dir && existsSync(dir)) {
    for (const name of readdirSync(dir).sort()) {
      if (!PROVIDER_CREDENTIAL.test(name)) continue;
      let value = "";
      try {
        value = readFileSync(join(dir, name), "utf8").trim();
      } catch {
        continue;
      }
      if (value && !values.includes(value)) values.push(value);
    }
  }
  return values;
}

const DAEMON_ENV_CREDENTIALS = [
  "CREDENTIALS_DIRECTORY",
  "GH_TOKEN",
  "GITHUB_TOKEN",
  "GH_ENTERPRISE_TOKEN",
];

/** The fixed credentials, the providers' variables and every variable under a harness's or a repo host's env_prefixes (a server's password among them) go. */
export function sanitizeProcessEnv(env: NodeJS.ProcessEnv = process.env): void {
  for (const key of [...DAEMON_ENV_CREDENTIALS, ...scrubbedProviderEnv]) delete env[key];
  const prefixes = [...harnessEnvPrefixesOf(env), ...repoHostEnvPrefixesOf(env)];
  for (const key of Object.keys(env)) if (prefixes.some((p) => key.startsWith(p))) delete env[key];
}

/** Setup/test commands must not see the model key (generated code is untrusted); `gh` in tests fails closed. */
export function verifyEnv(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  return cleanEnv(env, scrubbedProviderEnv, [...harnessEnvPrefixesOf(env), ...repoHostEnvPrefixesOf(env)]);
}

export function tailOutput(text: string, maxLines = 100, maxBytes = 8192): string {
  const lines = text.replace(/\r\n/g, "\n").trimEnd().split("\n");
  let value = lines.slice(Math.max(0, lines.length - maxLines)).join("\n");
  if (value.length > maxBytes) value = value.slice(value.length - maxBytes);
  return value.trim();
}

export function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function truncate(text: string, max: number): string {
  if (text.length <= max) return text;
  return `${text.slice(0, max)}\n\n[... truncated ${text.length - max} characters ...]`;
}

// Lines a model habitually adds to a run summary that add nothing for the reviewer (the prompts ask for none).
const SUMMARY_NOISE: readonly RegExp[] = [
  /\breview(?:er)?\b[^.\n]*\b(?:approv(?:e|ed|al)|needs[ -]?changes|lgtm)\b/i,
  /^\s*reviewer\b/i,
  /^\s*final verification\b/i,
  /^\s*no remaining risk\b/i,
  /\bpr test gate\b/i,
  /^\s*working tree\b/i,
  /\b(?:nothing|not|never|isn't|wasn't|no)\b[^.\n]*\bcommit(?:s|ted)?\b/i,
  /\b(?:nothing|not|never|isn't|wasn't|no)\b[^.\n]*\bpush(?:es|ed)?\b/i,
  /\buncommitted\b/i,
  /\b(?:unstaged|un-staged)\b/i,
  /\bHEAD unchanged\b/i,
  /^\s*no risk\b/i,
  /\b(?:od -c|cat -A|xxd|hexdump|sha(?:1|256|512)sum|md5sum|checksum|byte[- ]for[- ]byte|byte[- ]identical|exact bytes|no trailing spaces|git status --short)\b/i,
  /^\s*(?:[-*]\s+)?(?:\*\*)?plan(?:\*\*)?\s*:/i,
  /^\s*(?:[-*]\s+)?(?:\*\*)?notes?(?:\*\*)?\s*:(?:\*\*)?\s*(?:none|n\/a)\.?\s*$/i,
  /^\s*(?:none|n\/a|no caveats)\.?\s*$/i,
];

/** Decimals and filenames have no space after the dot. A clause ending in a semicolon keeps it. */
const SUMMARY_SENTENCE = /(?<=[.!?])\s+(?=[A-Z*_`([-])|(?<=;)\s+/;

function codeSpans(line: string): Array<[number, number]> {
  const runs = [...line.matchAll(/`+/g)].map((match) => ({ start: match.index ?? 0, length: match[0].length }));
  const spans: Array<[number, number]> = [];
  for (let i = 0; i < runs.length; i += 1) {
    const open = runs[i];
    if (!open) continue;
    const closeIndex = runs.findIndex((run, j) => j > i && run.length === open.length);
    const close = closeIndex < 0 ? undefined : runs[closeIndex];
    if (!close) continue;
    spans.push([open.start, close.start + close.length]);
    i = closeIndex;
  }
  return spans;
}

function splitSummaryLine(raw: string): string[] {
  const spans = codeSpans(raw);
  const parts: string[] = [];
  let from = 0;
  const splitter = new RegExp(SUMMARY_SENTENCE.source, "g");
  for (const match of raw.matchAll(splitter)) {
    const at = match.index ?? 0;
    if (spans.some(([start, end]) => at >= start && at < end)) continue;
    parts.push(raw.slice(from, at));
    from = at + match[0].length;
  }
  parts.push(raw.slice(from));
  return parts;
}

/** More than any caller keeps; the patterns above take the square of a line's length. */
const SUMMARY_READ_MAX = 8_000;

export function tidySummary(text: string, maxLines: number): string {
  const kept: string[] = [];
  for (const raw of text.slice(0, SUMMARY_READ_MAX).replace(/\r\n?/g, "\n").split("\n")) {
    if (!raw.trim()) {
      if (kept.length > 0 && kept[kept.length - 1]?.trim()) kept.push("");
      continue;
    }
    const parts = splitSummaryLine(raw).map((part) => part.replace(/[ \t]+$/g, ""));
    const survivors = parts
      .map((part, index) => ({ part, index, bare: part.replace(/;$/, "") }))
      .filter(({ bare }) => bare.trim() && !SUMMARY_NOISE.some((pattern) => pattern.test(bare)));
    const last = survivors.at(-1);
    const clean = survivors
      // A kept clause before a dropped one must not end on a dangling semicolon; one ending the line as written stays.
      .map(({ part, bare, index }) => (index === last?.index && index < parts.length - 1 ? bare : part))
      .join(" ")
      .replace(/\s+/g, " ")
      .trim();
    if (!clean) continue;
    kept.push(clean);
  }
  while (kept.length > 0 && !kept[kept.length - 1]?.trim()) kept.pop();
  return kept.slice(0, maxLines).join("\n");
}

/** A HostError (contracts.ts) says what its cause said: the source's or the host's failure. */
export function errorMessage(error: unknown): string {
  // a contract's error from a provider's socket says the provider's text alone (contracts-http.ts)
  if (error instanceof Error && (error.name === "HostError" || error.name === "HarnessError") && error.cause !== undefined) {
    return errorMessage(error.cause);
  }
  if (error instanceof Error) {
    const name = error.name && error.name !== "Error" ? error.name : "";
    const message = error.message || "";
    if (message) return name && !message.startsWith(name) ? `${name}: ${message}` : message;
    return name || String(error);
  }
  if (error && typeof error === "object") {
    const tagged = error as { _tag?: unknown; message?: unknown };
    if (typeof tagged._tag === "string" && tagged._tag) return tagged._tag;
    if (typeof tagged.message === "string" && tagged.message) return tagged.message;
  }
  return String(error);
}
