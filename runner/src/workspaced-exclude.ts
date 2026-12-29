/**
 * Well-known caches stay out of a delivery: the helper writes a fixed list into the clone's
 * `.git/info/exclude` at each prepare (shared by its worktrees, never pushed). Its own block between `# abox` markers is
 * replaced; the file's other lines are kept. An exclude never hides a tracked file, and the repository's own
 * `.gitignore` still applies.
 */
import { lstatSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export const CACHE_EXCLUDES = ["__pycache__/", "*.py[cod]", ".pytest_cache/", ".mypy_cache/", ".ruff_cache/", "node_modules/", ".venv/", ".DS_Store"];

const START = "# abox: caches kept out of a delivery (written at each prepare)";
const END = "# abox: end";

/** The file's text with abox's block written last (a block already there is replaced). */
export function withCacheExcludes(text: string): string {
  const kept: string[] = [];
  let inside = false;
  for (const line of text.split("\n")) {
    if (line === START) inside = true;
    else if (inside && line === END) inside = false;
    else if (!inside) kept.push(line);
  }
  while (kept.length > 0 && kept[kept.length - 1] === "") kept.pop();
  return [...kept, ...(kept.length > 0 ? [""] : []), START, ...CACHE_EXCLUDES, END, ""].join("\n");
}

/** Writes the block into `main`'s `.git/info/exclude`; a link in its place is not followed (it is replaced). */
export function writeCacheExcludes(main: string): void {
  const info = join(main, ".git", "info");
  mkdirSync(info, { recursive: true, mode: 0o750 });
  const file = join(info, "exclude");
  let text = "";
  try {
    if (lstatSync(file).isFile()) text = readFileSync(file, "utf8");
    else rmSync(file, { recursive: true, force: true });
  } catch {
    text = "";
  }
  const next = withCacheExcludes(text);
  if (next !== text) writeFileSync(file, next, { mode: 0o640 });
}
