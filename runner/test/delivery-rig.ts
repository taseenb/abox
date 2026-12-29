import "./isolate-host.js";
/**
 * A delivery as agentd makes one: a local origin repository, agentd's bare repository, the agents' working trees
 * behind the workspace helper, and the branch prepared.
 */
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { WorkspaceAccess } from "../src/run/build.js";
import { prepareUnit } from "../src/run/unit-workspace.js";
import { verifyAndDeliver, type DeliveryOptions } from "../src/run/verify-unit.js";
import type { RepoConfig } from "../src/config.js";
import { Git, type GitHost, type GitRemote } from "../src/git.js";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { WorkspaceClient } from "../src/workspace.js";
import { startHelper, type HelperServer } from "./workspace-server.js";
import { TEST_AUTHOR } from "./fake-ports.js";

export const GIT_ENV = {
  ...process.env,
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: "/dev/null",
  GIT_TERMINAL_PROMPT: "0",
  GIT_AUTHOR_NAME: "t",
  GIT_AUTHOR_EMAIL: "t@example.com",
  GIT_COMMITTER_NAME: "t",
  GIT_COMMITTER_EMAIL: "t@example.com",
};

export function rigGit(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", env: GIT_ENV });
}

export interface DeliveryRig {
  dir: string;
  origin: string;
  repoDir: string;
  tree: string;
  access: WorkspaceAccess;
  remote: GitRemote;
  helper: HelperServer;
  git(host?: GitHost): Git;
  originFile(branch: string, path: string): string;
  close(): Promise<void>;
}

export async function deliveryRig(
  repo: RepoConfig,
  files: Record<string, string>,
  options: { pr?: Record<string, string>; t?: { after: (fn: () => void | Promise<void>) => void } } = {},
): Promise<DeliveryRig> {
  const dir = mkdtempSync(join(tmpdir(), "abox-deliver-"));
  const name = repo.slug.replace("/", "__");
  const origin = join(dir, `${name}.git`);
  const seed = join(dir, "seed");
  const repoDir = join(dir, "repos", `${name}.git`);
  const root = join(dir, "agents");
  mkdirSync(root, { recursive: true });
  rigGit(dir, "init", "-q", "--bare", "-b", "main", origin);
  mkdirSync(seed);
  rigGit(seed, "init", "-q", "-b", "main");
  rigGit(seed, "remote", "add", "origin", origin);
  for (const [path, content] of Object.entries(files)) writeFileSync(join(seed, path), content);
  rigGit(seed, "add", "-A");
  rigGit(seed, "commit", "-q", "-m", "base");
  rigGit(seed, "push", "-q", "origin", "HEAD:main");
  if (options.pr) {
    rigGit(seed, "checkout", "-q", "-b", "agent/issue-1");
    for (const [path, content] of Object.entries(options.pr)) writeFileSync(join(seed, path), content);
    rigGit(seed, "add", "-A");
    rigGit(seed, "commit", "-q", "-m", "agent: A feature (#1)");
    rigGit(seed, "push", "-q", "origin", "HEAD:agent/issue-1");
  }
  const remote: GitRemote = { url: () => origin, protocols: ["file"] };
  // the rig's git pushes to a local origin (the test remote): the agents' origin names it
  const helper = await startHelper({ root, env: GIT_ENV, localRemotes: true });
  // the rig has no extensions: never the host's /etc/abox/extensions.json (a real box's mise would run `mise install` here)
  const access: WorkspaceAccess = { helper: new WorkspaceClient(helper.socket, () => []), repoDir };
  // the repo host's credentials (and their failures) as agentd's git gets them: repo-host@1's fake unless given
  const git = (host: GitHost = fakeRepoHost()): Git => new Git({ host, author: TEST_AUTHOR, testRemote: remote, home: null }).forRepo(repo.slug);
  const close = async (): Promise<void> => {
    await helper.close();
    rmSync(dir, { recursive: true, force: true });
  };
  // closed whatever happens next: a helper left listening keeps the test file from ever exiting
  options.t?.after(close);
  try {
    await prepareFlat({ git: git(), access, repo, branch: "agent/issue-1", correction: options.pr !== undefined });
  } catch (error) {
    if (!options.t) await close();
    throw error;
  }
  const rig: DeliveryRig = {
    dir,
    origin,
    repoDir,
    // slot 0's worktree beside the clone `name` (the clone is never a slot)
    tree: join(root, `${name}@0`),
    access,
    remote,
    helper,
    git,
    originFile: (branch, path) => rigGit(dir, "--git-dir", origin, "show", `${branch}:${path}`),
    close,
  };
  return rig;
}

/** The one prepare for a lone repository: a flat unit of one, its member at the slot's tree; the commit prepared. */
export async function prepareFlat(options: { git: Git; access: WorkspaceAccess; repo: RepoConfig; branch: string; correction?: boolean }): Promise<string> {
  const { git, access, repo } = options;
  const [member] = await prepareUnit({
    unit: { name: repo.slug, layout: "flat", members: [{ repo, folder: "" }] },
    slot: access.slot ?? 0,
    branch: options.branch,
    helper: access.helper as Pick<WorkspaceClient, "prepare" | "projectReset">,
    gitFor: () => git,
    accessFor: () => access,
    log: () => {},
    ...(options.correction ? { corrects: () => true } : {}),
  });
  return member!.commit;
}

/** A lone repository's delivery as these tests give it (`repo`, `git`, `access`, `env`): the one delivery over a flat unit of one. */
export function deliverFlat(
  options: Omit<DeliveryOptions, "layout" | "origin" | "members"> & { repo: RepoConfig; git: Git; access: WorkspaceAccess; env?: Record<string, string> },
): ReturnType<typeof verifyAndDeliver> {
  const { repo, git, access, env, ...rest } = options;
  return verifyAndDeliver({ ...rest, layout: "flat", origin: repo.slug, members: [{ repo, git, access, ...(env ? { env } : {}) }] });
}
