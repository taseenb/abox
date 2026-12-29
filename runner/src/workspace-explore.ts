/**
 * The explorer's tree, agentd's side: the workspace helper checks out a commit detached in
 * `OWNER__REPO@explore`, a worktree of the agents' clone (no branch made or moved, no prepare command, never a slot),
 * and removes it after each answer.
 */
import type { Git } from "./git.js";
import type { WorkspaceClient } from "./workspace.js";

interface ExploreTarget {
  git: Git;
  /** agentd's clone, which holds the target and sends it. */
  repoDir: string;
  repo: string;
  /** An origin ref: the open change's pushed head, or the base branch's head. */
  target: string;
  /** The task's kept branch (the record's `kept`), which the agents' clone holds: its head checked out when there. */
  kept?: string;
}

/** The tree prepared. The kept branch's head when the tree is on it (the helper read it), else null: the target's. */
export async function prepareExplore(client: Pick<WorkspaceClient, "prepare">, options: ExploreTarget): Promise<string | null> {
  const prepared = await client.prepare({
    git: options.git,
    repoDir: options.repoDir,
    repo: options.repo,
    branch: "",
    mode: "explore",
    target: options.target,
    commands: [],
    ...(options.kept !== undefined ? { kept: options.kept } : {}),
  });
  return options.kept !== undefined ? (prepared.kept ?? null) : null;
}

export async function releaseExplore(client: Pick<WorkspaceClient, "release">, repo: string): Promise<void> {
  await client.release({ repo, slot: 0, explore: true });
}
