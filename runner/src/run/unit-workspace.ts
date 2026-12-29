/**
 * The one prepare: a run's unit in its slot, every member on the run's branch. A flat unit's one member is the
 * slot's tree itself (`OWNER__REPO@k`, folder `""`); a nested unit's slot `project.NAME@k` holds one folder per member,
 * each a worktree of the member's clone, and `scratch/`. The helper's requests stay one repository each; a
 * nested unit's carry the project target, and its `project-reset` comes first (scratch emptied, a folder no longer a
 * member removed).
 */
import type { Git } from "../git.js";
import type { Unit } from "../units.js";
import type { WorkspaceClient } from "../workspace.js";
import { commitOf, ensureRepository, markPrepared, type WorkspaceAccess } from "./build.js";
import { WorkspaceError } from "../workspace.js";
import { COMMIT_ID, resumeMissingText } from "../workspace-proto.js";

type UnitHelper = Pick<WorkspaceClient, "prepare" | "projectReset">;

/** A member as prepared: its folder in the slot (`""` for a flat unit's), its slug, the commit its folder was reset to. */
export interface PreparedMember {
  folder: string;
  repo: string;
  commit: string;
}

export interface UnitPrepareOptions {
  unit: Pick<Unit, "name" | "layout" | "members">;
  slot: number;
  branch: string;
  /**
   * A correction: the members reset to `origin/<branch>` (correction mode, ignored output kept); every other member to
   * its base on the same branch (build mode). Absent for a build: every member at `origin/<its base>`.
   */
  corrects?: (slug: string) => boolean;
  /**
   * A retry of a stopped run: a member's kept work's base (a commit), whose kept branch is checked out as it
   * is and prepared on that base, wherever its base branch is now; undefined for a member with nothing kept. A corrected
   * member's too (a paused correction's resume; its base is the change's head it was prepared on).
   */
  resumes?: (slug: string) => string | undefined;
  /** The agents' clone lacks a member's kept branch: whether the member starts again without it; else it fails. */
  lost?: (slug: string) => boolean;
  helper: UnitHelper;
  gitFor: (slug: string) => Git;
  accessFor: (slug: string) => Pick<WorkspaceAccess, "repoDir">;
  log: (event: Record<string, unknown>) => void;
}

/** Kept work that cannot continue, whatever is tried again: the task blocks with these words. */
export class KeptWorkError extends Error {}

/** Fetch each member, then the helper hard-resets its folder to its target. A member's failure fails the whole prepare. */
export async function prepareUnit(options: UnitPrepareOptions): Promise<PreparedMember[]> {
  const { unit, slot, branch, helper, log } = options;
  const corrects = options.corrects ?? (() => false);
  // where the folders sit: only a nested unit's slot holds folders to keep or remove
  const nested = unit.layout === "nested";
  if (nested) await helper.projectReset({ project: unit.name, slot, keep: unit.members.map((member) => member.folder) });
  const prepared: PreparedMember[] = [];
  for (const { repo, folder } of unit.members) {
    const git = options.gitFor(repo.slug);
    const { repoDir } = options.accessFor(repo.slug);
    await ensureRepository(git, repoDir, repo.slug, log);
    await git.fetch(repoDir);
    const correction = corrects(repo.slug);
    let kept = options.resumes?.(repo.slug);
    const target = `refs/remotes/origin/${correction ? branch : repo.base}`;
    let commit = kept === undefined ? await commitOf(git, repoDir, target) : await keptBase(git, repoDir, repo.slug, kept);
    // a correction is pushed as a fast-forward: kept work under commits pushed since could never be delivered
    if (kept !== undefined && correction && (await commitOf(git, repoDir, target)) !== commit) {
      throw new KeptWorkError(`the kept work cannot continue: ${branch} has new commits in ${repo.slug} since the run stopped. Stop the task, then start it again to work from the branch as it is now.`);
    }
    const prepare = async (): Promise<void> => {
      await markPrepared(git, repoDir, branch, commit);
      await helper.prepare({
        git,
        repoDir,
        repo: repo.slug,
        slot,
        branch,
        mode: correction ? "correction" : "build",
        target,
        ...(correction ? { also: [`refs/remotes/origin/${repo.base}`] } : {}),
        ...(kept === undefined ? {} : { resume: commit }),
        ...(nested ? { project: { name: unit.name, dir: folder } } : {}),
      });
    };
    try {
      await prepare();
    } catch (error) {
      const missing = kept !== undefined && error instanceof WorkspaceError && error.message.endsWith(resumeMissingText(branch));
      if (!missing || options.lost?.(repo.slug) !== true) throw error;
      kept = undefined;
      commit = await commitOf(git, repoDir, target);
      await prepare();
    }
    prepared.push({ folder, repo: repo.slug, commit });
  }
  return prepared;
}

/** A kept work's base in agentd's clone (a base branch rewritten since may have taken it): the prepare fails clearly. */
async function keptBase(git: Git, repoDir: string, slug: string, base: string): Promise<string> {
  const found = COMMIT_ID.test(base) ? await commitOf(git, repoDir, base).catch(() => null) : null;
  if (found === null) throw new KeptWorkError(`the kept work cannot continue: its base commit is no longer in ${slug}. Its base branch was probably rewritten.`);
  return found;
}
