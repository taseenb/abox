/**
 * The explorer's tree in the workspace helper: `OWNER__REPO@explore`, a worktree of the repository's
 * clone checked out detached at one commit. No branch is made or moved, no prepare command runs, and `slots` never
 * lists it. Each prepare makes it afresh; a release removes it.
 */
import { rmSync } from "node:fs";
import { join } from "node:path";
import type { Writable } from "node:stream";

import { Context, HelperError, usable } from "./workspaced-context.js";
import { exploreTree, writeMessage, type PrepareRequest } from "./workspace-proto.js";

function exploreDir(ctx: Context, slug: string): string {
  return join(ctx.root, exploreTree(slug));
}

async function removeTree(ctx: Context, main: string, dir: string, clone: boolean): Promise<void> {
  if (clone) await ctx.git(main, ["worktree", "remove", "--force", dir]);
  rmSync(dir, { recursive: true, force: true });
  if (clone) await ctx.mustGit(main, ["worktree", "prune"]);
}

/** The tree made afresh at `commit` (the target's, or the kept work's head), which the clone must hold. */
async function checkoutExplore(ctx: Context, main: string, slug: string, commit: string): Promise<void> {
  if ((await ctx.git(main, ["cat-file", "-e", `${commit}^{commit}`])).code !== 0) {
    throw new HelperError("the working tree does not hold the commit to explore");
  }
  const dir = exploreDir(ctx, slug);
  await removeTree(ctx, main, dir, true);
  await ctx.mustGit(main, ["worktree", "add", "-q", "--force", "--detach", dir, commit]);
}

/**
 * An explore prepare: the tree at the kept branch's head when the request names one and the clone has it (the
 * answer's `kept: true`), else at the target's commit (`kept: false`; no `kept` when none was named). The branch is
 * only read: never made, moved or checked out.
 */
export async function prepareExploreTree(ctx: Context, main: string, request: PrepareRequest, commit: string, output: Writable): Promise<void> {
  const kept = request.kept === undefined ? null : await ctx.git(main, ["rev-parse", "-q", "--verify", `refs/heads/${request.kept}^{commit}`]);
  const head = kept !== null && kept.code === 0 ? kept.stdout.trim() : commit;
  await checkoutExplore(ctx, main, request.repo, head);
  await writeMessage(output, { ok: true, head, ...(kept !== null ? { kept: kept.code === 0 } : {}) });
}

export async function releaseExplore(ctx: Context, slug: string, output: Writable): Promise<void> {
  const main = ctx.cloneDir(slug);
  await removeTree(ctx, main, exploreDir(ctx, slug), await usable(ctx, main));
  await writeMessage(output, { ok: true });
}
