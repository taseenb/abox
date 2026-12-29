/**
 * The workspace helper's run branch: the checkout a prepare makes, a stopped run's work kept on its branch,
 * and a later prepare that resumes that branch as it is.
 */
import { Context, gitFailed, HelperError, usable, usableWorktree } from "./workspaced-context.js";
import { resumeMissingText, type Kept, type PrepareRequest } from "./workspace-proto.js";

/** The helper's own commits in the agents' tree (an export, kept work): they never leave the box under this name. */
export const HELPER_IDENTITY = {
  GIT_AUTHOR_NAME: "abox-agent",
  GIT_AUTHOR_EMAIL: "abox-agent@localhost",
  GIT_COMMITTER_NAME: "abox-agent",
  GIT_COMMITTER_EMAIL: "abox-agent@localhost",
};

const KEPT_MESSAGE = "abox: work kept when the run was stopped";

/** git's refusal when another branch's name is in the way (`a` vs `a/b`: a file and a directory). */
const REF_IN_THE_WAY = /'(refs\/heads\/[^']+)' exists; cannot create '/;

async function branchesInTrees(ctx: Context, main: string): Promise<Set<string>> {
  const listed = await ctx.mustGit(main, ["worktree", "list", "--porcelain"]);
  return new Set(listed.split("\n").flatMap((line) => (line.startsWith("branch ") ? [line.slice("branch ".length)] : [])));
}

/** A leftover branch in the way is deleted when no tree is on it, then the checkout retried once; else the prepare fails. */
async function checkoutBranch(ctx: Context, main: string, dir: string, checkout: string[]): Promise<void> {
  const first = await ctx.git(dir, checkout);
  if (first.code === 0) return;
  const inTheWay = REF_IN_THE_WAY.exec(first.stderr)?.[1];
  if (inTheWay === undefined || (await branchesInTrees(ctx, main)).has(inTheWay)) throw gitFailed(checkout, first);
  await ctx.mustGit(main, ["update-ref", "-d", inTheWay]);
  await ctx.mustGit(dir, checkout);
}

/** A resume's branch: it must exist and hold its kept work's base (the base branch may have moved on since). Its head. */
async function resumable(ctx: Context, dir: string, branch: string, base: string): Promise<string> {
  const ref = `refs/heads/${branch}`;
  const head = await ctx.git(dir, ["rev-parse", "-q", "--verify", `${ref}^{commit}`]);
  if (head.code !== 0) throw new HelperError(resumeMissingText(branch));
  const held =
    (await ctx.git(dir, ["cat-file", "-e", `${base}^{commit}`])).code === 0 &&
    (await ctx.git(dir, ["merge-base", "--is-ancestor", base, ref])).code === 0;
  if (!held) throw new HelperError(`the branch ${branch} to resume does not hold the base agentd named`);
  return head.stdout.trim();
}

/**
 * The run's branch in the tree, on the prepared commit (`-B`: an existing branch is reset, as a correction's is to its
 * target); with `resume`, the existing branch as it is (no `-B`, no target), never created or deleted, on the base it
 * names. Answers its head.
 */
export async function checkoutRun(ctx: Context, main: string, dir: string, request: PrepareRequest, commit: string): Promise<string> {
  const branch = request.branch;
  const resumed = request.resume !== undefined ? await resumable(ctx, dir, branch, request.resume) : null;
  const head = await ctx.git(dir, ["rev-parse", "-q", "--verify", "HEAD"]);
  if (head.code === 0) await ctx.mustGit(dir, ["reset", "-q", "--hard", "HEAD"]);
  // A build's ignored output goes too: a run never inherits another's state. A correction keeps it.
  await ctx.mustGit(dir, ["clean", request.mode === "correction" ? "-fd" : "-fdx"]);
  if (resumed !== null) {
    await ctx.mustGit(dir, ["checkout", "-q", "-f", "--ignore-other-worktrees", "--no-guess", branch, "--"]);
  } else {
    // another slot may hold the branch (a correction after its build, a run released on a crash)
    await checkoutBranch(ctx, main, dir, ["checkout", "-q", "-f", "--ignore-other-worktrees", "-B", branch, request.target]);
    if (request.mode === "correction") {
      await ctx.mustGit(dir, ["reset", "-q", "--hard", request.target]);
      await ctx.mustGit(dir, ["clean", "-fd"]);
    }
  }
  const current = (await ctx.mustGit(dir, ["rev-parse", "--abbrev-ref", "HEAD"])).trim();
  if (current !== branch) throw new HelperError(`the working tree is on ${current || "an unknown branch"}, expected ${branch}`);
  const now = (await ctx.mustGit(dir, ["rev-parse", "HEAD"])).trim();
  if (now !== (resumed ?? commit)) throw new HelperError(resumed ? "the working tree is not on the branch to resume" : "the working tree is not on the commit agentd named");
  return now;
}

/** The tree's head moved past `base` (the commit its run was prepared on): its branch holds commits of its own. */
async function movedPast(ctx: Context, dir: string, base: string): Promise<boolean> {
  const head = (await ctx.mustGit(dir, ["rev-parse", "HEAD"])).trim();
  return head !== base && (await ctx.git(dir, ["merge-base", "--is-ancestor", base, "HEAD"])).code === 0;
}

/**
 * A stopped run's work kept: the tree's changes (tracked, and untracked files that are not ignored) as one commit
 * on the tree's branch, with no hook (the helper's git sets no hooks path) and no signature. A clean tree whose
 * head moved past `base` (the agents' own commits) is kept as it is, with no new commit. Null when there is nothing to
 * keep (no change and no commit past `base`, no tree, or a tree on no branch): the branch is not moved. A failed commit
 * is an error, and the caller removes nothing.
 */
export async function keepWork(ctx: Context, main: string, dir: string, base?: string): Promise<Kept | null> {
  if (!(await usable(ctx, main)) || !(await usableWorktree(ctx, main, dir))) return null;
  const ref = await ctx.git(dir, ["symbolic-ref", "-q", "--short", "HEAD"]);
  if (ref.code !== 0) return null;
  const status = await ctx.mustGit(dir, ["status", "--porcelain=v1", "-z", "--untracked-files=normal"]);
  if (status !== "") {
    await ctx.mustGit(dir, ["add", "-A"]);
    const commit = ["-c", "commit.gpgSign=false", "commit", "-q", "--no-verify", "--no-gpg-sign", "-m", KEPT_MESSAGE];
    await ctx.mustGit(dir, commit, HELPER_IDENTITY);
  } else if (base === undefined || !(await movedPast(ctx, dir, base))) {
    return null;
  }
  return { branch: ref.stdout.trim(), head: (await ctx.mustGit(dir, ["rev-parse", "HEAD"])).trim() };
}
