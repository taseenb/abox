/**
 * A project's delivery as agentd makes one: `o/r` (the origin) and `o/site` in project `shop`, a local
 * origin each, agentd's bare repositories, the project's slot 0 prepared on the branch behind the workspace helper.
 */
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { RepoConfig } from "../src/config.js";
import { Git } from "../src/git.js";
import { prepareUnit } from "../src/run/unit-workspace.js";
import type { MemberAccess } from "../src/run/verify-unit.js";
import { membersOf } from "../src/units.js";
import { WorkspaceClient } from "../src/workspace.js";
import { projectSlotTree } from "../src/workspace-proto.js";
import { startHelper, type HelperServer } from "./workspace-server.js";
import { TEST_AUTHOR } from "./fake-ports.js";

export const ENV = {
  ...process.env,
  GIT_AUTHOR_NAME: "test",
  GIT_AUTHOR_EMAIL: "test@example.com",
  GIT_COMMITTER_NAME: "test",
  GIT_COMMITTER_EMAIL: "test@example.com",
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: "/dev/null",
};
export const BRANCH = "agent/r-issue-1-a-feature";

export function git(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", env: ENV }).trim();
}

export const repoConfig = (slug: string, test: string[] = []): RepoConfig => ({ slug, base: "main", setup: [], test, timeout_min: 60, enabled: true, max_parallel_runs: 1 });

export interface ProjectRig {
  dir: string;
  tree: string;
  origins: Record<string, string>;
  repos: RepoConfig[];
  git: Git;
  host: ReturnType<typeof fakeRepoHost>;
  client: WorkspaceClient;
  members: MemberAccess[];
  root: string;
  reposRoot: string;
  originHas(slug: string, ref: string): boolean;
}

/** `o/r` (the origin) and `o/site` in project `shop` (or the members `slugs` names), slot 0 prepared on the branch. */
export async function projectRig(
  t: { after: (fn: () => void | Promise<void>) => void },
  tests: Record<string, string[]> = {},
  slugs: readonly string[] = ["o/r", "o/site"],
): Promise<ProjectRig> {
  const dir = mkdtempSync(join(tmpdir(), "abox-verify-project-"));
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  const origins: Record<string, string> = {};
  for (const slug of slugs) {
    const name = slug.replace("/", "__");
    origins[slug] = join(dir, `${name}-origin.git`);
    const seed = join(dir, `${name}-seed`);
    git(dir, "init", "-q", "--bare", "-b", "main", origins[slug]!);
    mkdirSync(seed);
    git(seed, "init", "-q", "-b", "main");
    writeFileSync(join(seed, "README.md"), `# ${slug}\n`);
    git(seed, "add", "-A");
    git(seed, "commit", "-q", "-m", "initial");
    git(seed, "push", "-q", origins[slug]!, "HEAD:main");
  }
  const host = fakeRepoHost();
  const agentGit = new Git({ host: host as never, author: TEST_AUTHOR, testRemote: { url: (slug: string) => origins[slug]!, protocols: ["file"] }, home: null });
  const server: HelperServer = await startHelper({ root, env: ENV, localRemotes: true });
  t.after(async () => {
    await server.close();
    rmSync(dir, { recursive: true, force: true });
  });
  const client = new WorkspaceClient(server.socket, () => []);
  const repos = slugs.map((slug) => repoConfig(slug, tests[slug] ?? []));
  const reposRoot = join(dir, "repos");
  const repoDir = (slug: string): string => join(reposRoot, `${slug.replace("/", "__")}.git`);
  const project = { name: "shop", repos: [...slugs], max_parallel_runs: 1, timeout_min: 30 };
  const members = membersOf({ repos }, project);
  await prepareUnit({
    unit: { name: "shop", layout: "nested", members },
    slot: 0,
    branch: BRANCH,
    helper: client,
    gitFor: (slug) => agentGit.forRepo(slug),
    accessFor: (slug) => ({ repoDir: repoDir(slug) }),
    log: () => {},
  });
  return {
    dir,
    tree: join(root, projectSlotTree("shop", 0)),
    origins,
    repos,
    git: agentGit,
    host,
    client,
    root,
    reposRoot,
    members: members.map((member) => ({
      repo: member.repo,
      git: agentGit.forRepo(member.repo.slug),
      access: { helper: client, repoDir: repoDir(member.repo.slug), slot: 0, project: { name: "shop", dir: member.folder } },
    })),
    originHas: (slug, ref) => {
      try {
        git(dir, "--git-dir", origins[slug]!, "rev-parse", "-q", "--verify", ref);
        return true;
      } catch {
        return false;
      }
    },
  };
}

