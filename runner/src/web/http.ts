import type { IncomingMessage, ServerResponse } from "node:http";
import { gzipSync } from "node:zlib";

/** HTTP helpers of the web server: headers, Host and Origin checks, a bounded JSON body, cookies. */

/** Everything the page may load comes from its own origin: no inline script, no eval, no framing, no form posts. */
export const CSP = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'";

/**
 * An extension's page: sandboxed (an opaque origin wherever it is opened, so no cookie and no reach into the UI), its
 * own scripts and styles only, no fetch, no form post; the UI alone may frame it.
 */
export const PAGE_CSP =
  "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'none'; form-action 'none'; frame-ancestors 'self'; base-uri 'none'";

const BODY_MAX_BYTES = 1024 * 1024;

const SESSION_COOKIE = "abox_web";

/** Cookies are per host, not port: two boxes tunnelled to two local ports would overwrite each other's under one name. */
export function cookieName(installId: string | null): string {
  return installId === null ? SESSION_COOKIE : `${SESSION_COOKIE}_${installId}`;
}

export class HttpError extends Error {
  readonly status: number;

  constructor(
    status: number,
    message: string,
  ) {
    super(message);
    this.status = status;
  }
}

export function applySecurityHeaders(res: ServerResponse): void {
  res.setHeader("Content-Security-Policy", CSP);
  res.setHeader("X-Content-Type-Options", "nosniff");
  res.setHeader("Referrer-Policy", "no-referrer");
  res.setHeader("X-Frame-Options", "DENY");
}

export function sendJson(res: ServerResponse, status: number, body: unknown, headers: Record<string, string> = {}): void {
  const text = JSON.stringify(body);
  res.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Length": Buffer.byteLength(text),
    "Cache-Control": "no-store",
    ...headers,
  });
  res.end(text);
}

export const GZIP_MIN_BYTES = 64 * 1024;

export function acceptsGzip(header: string | string[] | undefined): boolean {
  const text = Array.isArray(header) ? header.join(",") : (header ?? "");
  return text.split(",").some((part) => {
    const [name, ...params] = part.split(";").map((item) => item.trim().toLowerCase());
    if (name !== "gzip" && name !== "*") return false;
    const q = params.find((param) => param.startsWith("q="));
    return q === undefined || Number(q.slice(2)) > 0;
  });
}

export function sendJsonTo(req: IncomingMessage, res: ServerResponse, status: number, body: unknown): void {
  const text = JSON.stringify(body);
  if (Buffer.byteLength(text) < GZIP_MIN_BYTES || !acceptsGzip(req.headers["accept-encoding"])) return sendJson(res, status, body);
  const zipped = gzipSync(text);
  res.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Content-Encoding": "gzip",
    "Content-Length": zipped.length,
    "Cache-Control": "no-store",
    Vary: "Accept-Encoding",
  });
  res.end(zipped);
}

export function sendError(res: ServerResponse, status: number, message: string, headers: Record<string, string> = {}): void {
  sendJson(res, status, { error: message }, headers);
}

export function methodNotAllowed(res: ServerResponse, allow: string): void {
  sendError(res, 405, "method not allowed", { Allow: allow });
}

const LOOPBACK_HOST = /^(?:127\.0\.0\.1|localhost):([1-9][0-9]{0,4})$/;

export function allowedHost(host: string | undefined): boolean {
  const port = host === undefined ? null : LOOPBACK_HOST.exec(host)?.[1];
  return port !== undefined && port !== null && Number(port) <= 65535;
}

/** Without an Origin header (curl, a same-origin GET) the request passes; with one it must be this page's own. */
export function originMatches(origin: string | undefined, host: string | undefined): boolean {
  return origin === undefined || (host !== undefined && origin === `http://${host}`);
}

export function isJsonContentType(value: string | undefined): boolean {
  return value !== undefined && /^application\/json\s*(;\s*charset\s*=\s*"?utf-8"?\s*)?$/i.test(value);
}

/** The request's body: at most `max` bytes (413). */
export async function readBody(req: IncomingMessage, max = BODY_MAX_BYTES): Promise<string> {
  const declared = req.headers["content-length"];
  if (declared !== undefined && Number(declared) > max) throw new HttpError(413, "request body too large");
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    const buffer = chunk as Buffer;
    size += buffer.length;
    if (size > max) {
      req.destroy();
      throw new HttpError(413, "request body too large");
    }
    chunks.push(buffer);
  }
  return Buffer.concat(chunks).toString("utf8");
}

export function jsonOf(body: string): unknown {
  try {
    return JSON.parse(body) as unknown;
  } catch {
    throw new HttpError(400, "the body is not JSON");
  }
}

export function parseCookies(header: string | undefined): Map<string, string> {
  const cookies = new Map<string, string>();
  if (!header || header.length > 16 * 1024) return cookies; // a browser may send other sites' cookies of this host too: up to the 16 KiB Node accepts
  for (const part of header.split(";")) {
    const at = part.indexOf("=");
    if (at <= 0) continue;
    const name = part.slice(0, at).trim();
    if (!cookies.has(name)) cookies.set(name, part.slice(at + 1).trim());
  }
  return cookies;
}

export function sessionCookie(name: string, value: string, maxAgeSeconds: number): string {
  return `${name}=${value}; HttpOnly; SameSite=Strict; Path=/; Max-Age=${maxAgeSeconds}`;
}
