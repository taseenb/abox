import { readFileSync, realpathSync, statSync } from "node:fs";
import { extname, join, relative, sep } from "node:path";

/**
 * Read from disk on every request and never held in memory, so an upgrade or a new local build shows with no restart. A
 * dotfile, a directory, a path that leaves the root and a symlink out of it are a 404. One root per call: the UI's
 * (`app`: an extensionless path is a client route and gets `index.html`, `assets/` are hashed and kept a year) or an
 * extension page's (a folder's `index.html` only, every file revalidated).
 */

const TYPES: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  // a page's .ts: the engine stripped its types when it placed it, so it is JavaScript
  ".ts": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".webp": "image/webp",
  ".woff2": "font/woff2",
  ".json": "application/json; charset=utf-8",
  ".txt": "text/plain; charset=utf-8",
};

interface StaticResult {
  status: 200 | 400 | 404;
  headers: Record<string, string>;
  body: Buffer;
}

const plain = (status: 400 | 404, message: string): StaticResult => ({
  status,
  headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" },
  body: Buffer.from(`${message}\n`),
});

type Target = { file: string } | { bad: true } | null;

function resolveStatic(root: string, rawPath: string, app: boolean): Target {
  let decoded: string;
  try {
    decoded = decodeURIComponent(rawPath);
  } catch {
    return { bad: true };
  }
  if (decoded.includes("\0") || decoded.includes("\\")) return null;
  const segments = decoded.split("/").filter((segment) => segment !== "");
  if (segments.some((segment) => segment.startsWith("."))) return null; // dotfiles, `.` and `..` alike
  const last = segments[segments.length - 1];
  if (last === undefined || (app && extname(last) === "")) return { file: join(root, "index.html") };
  return { file: join(root, ...segments) };
}

function readInside(root: string, path: string): Buffer | null {
  try {
    const real = realpathSync(path);
    const realRoot = realpathSync(root);
    if (!real.startsWith(realRoot + sep)) return null;
    if (!statSync(real).isFile()) return null;
    return readFileSync(real);
  } catch {
    return null;
  }
}

const cacheControl = (name: string, app: boolean): string => (app && name.startsWith("assets/") ? "public, max-age=31536000, immutable" : "no-cache");

export function serveStatic(root: string, rawPath: string, options: { app: boolean } = { app: true }): StaticResult {
  const target = resolveStatic(root, rawPath, options.app);
  if (target === null) return plain(404, "not found");
  if ("bad" in target) return plain(400, "bad request");
  const type = TYPES[extname(target.file).toLowerCase()];
  const body = type === undefined ? null : readInside(root, target.file);
  if (type === undefined || body === null) return plain(404, "not found");
  const name = relative(root, target.file).split(sep).join("/");
  return { status: 200, headers: { "Content-Type": type, "Content-Length": String(body.length), "Cache-Control": cacheControl(name, options.app) }, body };
}
