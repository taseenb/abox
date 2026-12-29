/**
 * The workspace helper's clone (`OWNER__REPO`): objects and refs for every slot, with no checkout of its own. The agents
 * can write in it: a checkout made there is taken out, so a clone holds `.git` only, as a fresh one does, and nothing
 * in it reads as work to review.
 */
import { lstatSync, readdirSync, rmSync } from "node:fs";
import { join, relative, sep } from "node:path";

import { Context } from "./workspaced-context.js";

/**
 * A clone with a branch checked out goes back to a detached one: git lets one worktree hold a branch, so it would keep
 * the branch from its slot. The checkout's files then go too (`emptyClone`).
 */
export async function detachClone(ctx: Context, main: string): Promise<void> {
  if (
    (await ctx.git(main, ["symbolic-ref", "-q", "HEAD"])).code === 0 &&
    (await ctx.git(main, ["rev-parse", "-q", "--verify", "HEAD"])).code === 0
  ) {
    await ctx.mustGit(main, ["checkout", "-q", "--detach"]);
  }
  await emptyClone(ctx, main);
}

/**
 * A clone whose index or folder holds anything loses it: every entry but `.git` is removed, the index is emptied and
 * HEAD goes back to a fresh clone's unborn branch, so `git status` in it shows nothing. Only the clone path the helper
 * computed (`ctx.cloneDir`, directly in its root) is touched, never a path read from the tree; each entry is removed
 * by its own path, a symbolic link as a link (its target is never followed). Slots and `@explore` are sibling folders.
 */
export async function emptyClone(ctx: Context, main: string): Promise<void> {
  if (!cloneOfRoot(ctx, main) || !realDir(main) || !realDir(join(main, ".git"))) return;
  const entries = readdirSync(main).filter((name) => name !== ".git");
  const listed = await ctx.git(main, ["ls-files", "-z"]);
  if (entries.length === 0 && listed.code === 0 && listed.stdout === "") return;
  for (const name of entries) rmSync(join(main, name), { recursive: true, force: true });
  await ctx.mustGit(main, ["read-tree", "--empty"]);
  const head = await unbornHead(ctx, main);
  if (head) await ctx.mustGit(main, ["symbolic-ref", "HEAD", head]);
  const count = `${entries.length} ${entries.length === 1 ? "entry" : "entries"}`;
  ctx.log(`workspace helper: a clone held a checkout: ${count} removed, its index emptied`);
}

/** A clone's own folder: one name directly in the helper's root, never a slot's or `@explore` (they hold `@`). */
function cloneOfRoot(ctx: Context, main: string): boolean {
  const name = relative(ctx.root, main);
  return name !== "" && !name.includes(sep) && !name.startsWith(".") && !name.includes("@");
}

/** A directory itself, never a symbolic link to one. */
function realDir(path: string): boolean {
  try {
    return lstatSync(path).isDirectory();
  } catch {
    return false;
  }
}

/**
 * The branch a fresh clone's HEAD names (`git init`'s default, unborn), when the clone has no branch of that name:
 * HEAD never names a branch a slot may check out. Otherwise HEAD stays detached.
 */
async function unbornHead(ctx: Context, main: string): Promise<string | null> {
  const scratch = ctx.scratch();
  await ctx.mustGit(scratch, ["init", "-q"]);
  const ref = (await ctx.mustGit(scratch, ["symbolic-ref", "-q", "HEAD"])).trim();
  if (!ref.startsWith("refs/heads/")) return null;
  return (await ctx.git(main, ["show-ref", "--verify", "-q", ref])).code === 0 ? null : ref;
}
