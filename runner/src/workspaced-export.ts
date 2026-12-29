/**
 * An export limited to some paths (`export.only`): the planning run's delivery sends its plan folder
 * alone. The index is set back to the base's tree, then only those paths are staged (`git add -A -- PATH...`); the rest
 * of the tree is left as it is (never deleted) and its paths' count logged. Each path is checked as untrusted: a
 * relative path inside the repository, no `.` or `..` part, no `.git`, no leading `-` or `:` (a pathspec's magic).
 */
import { existsSync } from "node:fs";
import { join } from "node:path";

import type { Context } from "./workspaced-context.js";
import { HelperError } from "./workspaced-context.js";

/** The most paths an export may name, and a path's length. */
const MAX_ONLY_PATHS = 8;
const MAX_ONLY_PATH = 200;

function onlyPath(value: unknown): string {
  if (typeof value !== "string" || value === "" || value.length > MAX_ONLY_PATH) throw new HelperError("an export's path is not valid");
  if (value.startsWith("/") || value.startsWith("-") || value.startsWith(":") || /[\u0000-\u001f\u007f\\*?[\]]/.test(value)) {
    throw new HelperError("an export's path is not valid");
  }
  if (!value.split("/").every((part) => part !== "" && part !== "." && part !== ".." && part.toLowerCase() !== ".git")) {
    throw new HelperError("an export's path is not valid");
  }
  return value;
}

/** A request's `only`: absent, or 1 to 8 checked paths. */
export function onlyOf(request: Record<string, unknown>): { only?: string[] } {
  if (request.only === undefined) return {};
  if (!Array.isArray(request.only) || request.only.length === 0 || request.only.length > MAX_ONLY_PATHS) throw new HelperError("an export's paths are not valid");
  return { only: request.only.map(onlyPath) };
}

/** A request's `drop`: absent, or 1 to 8 checked paths. */
export function dropOf(request: Record<string, unknown>): { drop?: string[] } {
  if (request.drop === undefined) return {};
  if (!Array.isArray(request.drop) || request.drop.length === 0 || request.drop.length > MAX_ONLY_PATHS) throw new HelperError("an export's paths are not valid");
  return { drop: request.drop.map(onlyPath) };
}

/**
 * The paths a change drops, before it is staged: out of the index (`git rm -r --cached`), then their files out of
 * the tree (`git clean`, which follows no link), so the staging that follows cannot take them back.
 */
async function dropPaths(ctx: Context, dir: string, drop: readonly string[]): Promise<void> {
  const specs = drop.map((path) => `:(literal)${path}`);
  await ctx.mustGit(dir, ["rm", "-r", "-q", "--cached", "--ignore-unmatch", "--", ...specs]);
  await ctx.mustGit(dir, ["clean", "-f", "-d", "-q", "--", ...specs]);
}

/**
 * Stages the change: every path (`git add -A`), or with `only` the base's tree and those paths' changes alone; the
 * paths left out are counted and logged (never their names: the agent's tree is untrusted). `drop`'s paths go first.
 */
export async function stageExport(ctx: Context, dir: string, request: { repo: string; base: string; only?: readonly string[]; drop?: readonly string[] }): Promise<void> {
  if (request.drop !== undefined) await dropPaths(ctx, dir, request.drop);
  if (request.only === undefined) {
    await ctx.mustGit(dir, ["add", "-A"]);
    return;
  }
  await ctx.mustGit(dir, ["read-tree", `${request.base}^{tree}`]);
  // a path neither in the tree nor in the base has nothing to stage (git refuses a pathspec that matches nothing)
  const present: string[] = [];
  for (const path of request.only) {
    if (existsSync(join(dir, path)) || (await ctx.mustGit(dir, ["ls-files", "-z", "--", `:(literal)${path}`])) !== "") present.push(`:(literal)${path}`);
  }
  if (present.length > 0) await ctx.mustGit(dir, ["add", "-A", "--", ...present]);
  const changed = await ctx.mustGit(dir, ["diff", "--name-only", "-z"]);
  const untracked = await ctx.mustGit(dir, ["ls-files", "--others", "--exclude-standard", "-z"]);
  const left = [...changed.split("\0"), ...untracked.split("\0")].filter(Boolean).length;
  if (left > 0) ctx.log(`workspace helper: the export of ${request.repo} took only its paths; ${left} other path${left === 1 ? " was" : "s were"} left out`);
}
