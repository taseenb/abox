import type { RunRow } from "./types.js";

/**
 * Every repository a run is on: one row for a plain run (its repository), one per member for a project
 * run. Every repository filter of the index matches through it, so a project run is found by any of its members. A
 * slug is compared without case (`o/Site` is found as `o/site`), its index too.
 */
export const RUN_REPOS_SCHEMA = `CREATE TABLE run_repos (run_id TEXT NOT NULL, repo TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY (run_id, repo));
CREATE INDEX run_repos_repo ON run_repos (repo);`;

/** The SQL condition on a run id column that its run is on the bound repository. */
export const onRepo = (column: string): string => `${column} IN (SELECT run_id FROM run_repos WHERE repo = ?)`;

type Write = (sql: string, ...params: string[]) => void;

/** A run's repositories, its origin first (`repos ?? [repo]`): the one reader of a run's members. */
export function reposOfRun(row: Pick<RunRow, "repo" | "repos">): string[] {
  return [...new Set([row.repo, ...(row.repos ?? [])])];
}

/** The run's rows replaced: its repository first, then any other member. */
export function putRunRepos(write: Write, row: Pick<RunRow, "run_id" | "repo" | "repos">): void {
  write("DELETE FROM run_repos WHERE run_id = ?", row.run_id);
  for (const repo of reposOfRun(row)) write("INSERT OR IGNORE INTO run_repos (run_id, repo) VALUES (?, ?)", row.run_id, repo);
}
