/**
 * Plan mode's settings: a repository's `plan_first`, `plan_folder` and `keep_plan`, a project's `plan_first`. The CLI's
 * twin is box.Validate's (`cli/internal/box/config.go`, `limits.go`), pinned by cli/testdata/config-vectors.json.
 */

/** A repository's `plan_folder` when absent: the plan's files go in `plans/<issue>-<slug>/` on the branch. */
const DEFAULT_PLAN_FOLDER = "plans";
const PLAN_SEGMENT = /^[A-Za-z0-9._-]+$/;

/** A relative path of at most 100 characters, its segments of letters, digits, ".", "_" and "-", none ".", ".." or .git. */
function isPlanFolder(value: unknown): value is string {
  if (typeof value !== "string" || value === "" || value.length > 100) return false;
  return value.split("/").every((seg) => PLAN_SEGMENT.test(seg) && seg !== "." && seg !== ".." && seg.toLowerCase() !== ".git");
}

/** `plan_first`, kept when set (a project's `false` wins over its repository's `true`). */
export function planFirstKey(value: unknown, field: string): { plan_first?: boolean } {
  if (value === undefined) return {};
  if (typeof value !== "boolean") throw new Error(`${field} must be a boolean`);
  return { plan_first: value };
}

export interface RepoPlanKeys {
  plan_first?: boolean;
  /** Absent: `DEFAULT_PLAN_FOLDER` (`planFolderOf`). */
  plan_folder?: string;
  /** False: the last phase's commit drops the plan folder (absent: kept in the merged pull request). */
  keep_plan?: false;
}

/** A repository entry's plan keys, each checked (`at`: `repos[N]`). */
export function repoPlanKeys(entry: Record<string, unknown>, at: string): RepoPlanKeys {
  const out: RepoPlanKeys = planFirstKey(entry.plan_first, `${at}.plan_first`);
  if (entry.plan_folder !== undefined) {
    if (!isPlanFolder(entry.plan_folder)) {
      throw new Error(`${at}.plan_folder must be a relative folder such as plans, at most 100 characters: letters, digits, '.', '_' and '-' between slashes, no '..' and no .git`);
    }
    out.plan_folder = entry.plan_folder;
  }
  if (entry.keep_plan === false) out.keep_plan = false;
  else if (entry.keep_plan !== undefined && entry.keep_plan !== true) throw new Error(`${at}.keep_plan must be a boolean`);
  return out;
}

export function planFolderOf(repo: { plan_folder?: string } | undefined): string {
  return repo?.plan_folder ?? DEFAULT_PLAN_FOLDER;
}
