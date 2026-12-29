// A contract's HTTP envelope, written once for its fakes and its providers: a request's JSON body read
// with a bound, a JSON answer sent (the given secrets masked), a module run as the main one, an exit once standard output
// is out, and the type of a contract's operation table. Plain Node, no dependency; a provider carries it in its kit (extensions/ID/contracts/lib/serve.ts,
// scripts/dev/kit.mjs), an author's tree beside contract.json and listen.ts.
import { realpathSync } from "node:fs";
import type { IncomingMessage, ServerResponse } from "node:http";
import { fileURLToPath } from "node:url";

export type Json = Record<string, unknown>;

/** An operation's name and its route in contract.json. */
export interface OperationRow {
  operation: string;
  route: readonly ["GET" | "POST", string];
}

// an optional method has its row too (a provider of an older revision lacks it)
type MethodNames<T> = { [K in keyof T]-?: NonNullable<T[K]> extends (...args: never[]) => unknown ? K : never }[keyof T];

/** A row for every method of T and none other. */
export type OperationTable<T> = { readonly [K in MethodNames<T>]: OperationRow };

/** The largest body `readBody` and `readJson` take unless told otherwise, in bytes (1 MiB). */
export const BODY_MAX_BYTES = 1 << 20;

/** What a masked secret reads as in an answer: agentd's own redaction mark. */
export const MASKED = "[MASKED]";

/** A secret shorter than this is not masked: it would mask ordinary words. */
export const SECRET_MIN_CHARS = 8;

/** A request's body as text, trimmed; `null` once it is larger than `max` bytes (the rest is not read). */
export async function readBody(req: IncomingMessage, max: number = BODY_MAX_BYTES): Promise<string | null> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    size += (chunk as Buffer).length;
    if (size > max) return null;
    chunks.push(chunk as Buffer);
  }
  return Buffer.concat(chunks).toString("utf8").trim();
}

/** A body's text as a JSON object: `{}` when empty; `null` when it does not parse or is not an object. */
export function jsonObject(text: string): Json | null {
  if (text === "") return {};
  try {
    const value = JSON.parse(text) as unknown;
    return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Json) : null;
  } catch {
    return null;
  }
}

/** A request's body as a JSON object (`{}` when empty); `null` when larger than `max` bytes or not a JSON object. */
export async function readJson(req: IncomingMessage, max: number = BODY_MAX_BYTES): Promise<Json | null> {
  const text = await readBody(req, max);
  return text === null ? null : jsonObject(text);
}

/**
 * The text of an answer: `body` as JSON (`{}` for nothing), each secret of `SECRET_MIN_CHARS` or more masked, as written
 * and as JSON escapes it (a secret holding a quote, a backslash or a newline, such as a PEM key, is escaped in the text).
 */
export function answerText(body: unknown, secrets: readonly string[] = []): string {
  let data = JSON.stringify(body ?? {});
  for (const secret of secrets) {
    if (secret.length < SECRET_MIN_CHARS) continue;
    for (const form of new Set([JSON.stringify(secret).slice(1, -1), secret])) data = data.split(form).join(MASKED);
  }
  return data;
}

/** Answers `status` with `body` as JSON (`answerText`: the secrets masked), its length declared. */
export function send(res: ServerResponse, status: number, body: unknown, secrets: readonly string[] = []): void {
  const data = answerText(body, secrets);
  res.writeHead(status, { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) });
  res.end(data);
}

/** Whether the module at `url` (its `import.meta.url`) is the one node was asked to run, through a link too. */
export function isMain(url: string): boolean {
  try {
    return process.argv[1] !== undefined && realpathSync(process.argv[1]) === realpathSync(fileURLToPath(url));
  } catch {
    return false;
  }
}

/** Exits with `code` once what was written to standard output is out (a pipe's writes are not synchronous everywhere). */
export function exitAfterFlush(code: number): void {
  process.stdout.write("", () => process.exit(code));
}
