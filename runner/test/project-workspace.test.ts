/** A project task's workspace (dark): prepare, correction prepare, release at a run's end, recovery. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import { endRun, workspaceOfRun } from "../src/daemon/context.js";
import type { Deps } from "../src/daemon/deps.js";
import { recoverSlots } from "../src/daemon/recovery-slots.js";
import { waitAgain } from "../src/daemon/waiting.js";
import { Git } from "../src/git.js";
import { prepareUnit, type UnitPrepareOptions } from "../src/run/unit-workspace.js";
import type { ActiveRun } from "../src/state.js";
import { membersOf, projectUnit } from "../src/units.js";
import { WorkspaceClient } from "../src/workspace.js";
import { projectSlotTree } from "../src/workspace-proto.js";
import { startHelper } from "./workspace-server.js";
import { TEST_AUTHOR } from "./fake-ports.js";

const ENV = {
  ...process.env,
  GIT_AUTHOR_NAME: "test",
  GIT_AUTHOR_EMAIL: "test@example.com",
  GIT_COMMITTER_NAME: "test",
  GIT_COMMITTER_EMAIL: "test@example.com",
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_CONFIG_GLOBAL: "/dev/null",
};

function git(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", env: ENV }).trim();
}

const repoConfig = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });
const BRANCH = "agent/web-issue-1-a-feature";

interface Rig {
  root: string;
  reposRoot: string;
  seeds: Record<string, string>;
  origins: Record<string, string>;
  repos: RepoConfig[];
  git: Git;
}

/** One origin per member (`main` with a README); agentd's bare repositories are left for the prepare to make. */
function rig(t: { after: (fn: () => void) => void }, slugs: string[]): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-project-ws-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  const seeds: Record<string, string> = {};
  const origins: Record<string, string> = {};
  for (const slug of slugs) {
    const name = slug.replace("/", "__");
    origins[slug] = join(dir, `${name}-origin.git`);
    seeds[slug] = join(dir, `${name}-seed`);
    git(dir, "init", "-q", "--bare", "-b", "main", origins[slug]!);
    mkdirSync(seeds[slug]!);
    git(seeds[slug]!, "init", "-q", "-b", "main");
    writeFileSync(join(seeds[slug]!, "README.md"), `# ${slug}\n`);
    git(seeds[slug]!, "add", "-A");
    git(seeds[slug]!, "commit", "-q", "-m", "initial");
    git(seeds[slug]!, "push", "-q", origins[slug]!, "HEAD:main");
  }
  const remote = { url: (slug: string) => origins[slug]!, protocols: ["file"] };
  const agentGit = new Git({ host: fakeRepoHost() as never, author: TEST_AUTHOR, testRemote: remote, home: null });
  return { root, reposRoot: join(dir, "repos"), seeds, origins, repos: slugs.map(repoConfig), git: agentGit };
}

const repoDirOf = (r: Rig, slug: string): string => join(r.reposRoot, `${slug.replace("/", "__")}.git`);
const head = (r: Rig, slug: string, ref: string): string => git(r.seeds[slug]!, "rev-parse", ref);

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV, localRemotes: true });
  try {
    return await run(new WorkspaceClient(server.socket, () => []));
  } finally {
    await server.close();
  }
}

function project(r: Rig, slugs: string[]): ProjectConfig {
  return { name: "shop", repos: slugs, max_parallel_runs: 2, timeout_min: 60 };
}

function options(r: Rig, client: WorkspaceClient, slugs: string[], slot: number): UnitPrepareOptions {
  return {
    unit: { name: "shop", layout: "nested", members: membersOf({ repos: r.repos }, project(r, slugs)) },
    slot,
    branch: BRANCH,
    helper: client,
    gitFor: (slug) => r.git.forRepo(slug),
    accessFor: (slug) => ({ repoDir: repoDirOf(r, slug) }),
    log: () => {},
  };
}

/** The member's delivered change: one commit on the task's branch at its origin. */
function pushBranch(r: Rig, slug: string): void {
  const seed = r.seeds[slug]!;
  git(seed, "checkout", "-q", "-b", BRANCH);
  writeFileSync(join(seed, "feature.txt"), "done\n");
  git(seed, "add", "-A");
  git(seed, "commit", "-q", "-m", "the feature");
  git(seed, "push", "-q", r.origins[slug]!, `HEAD:${BRANCH}`);
}

function assertOnBranchAt(folder: string, commit: string, branch = BRANCH): void {
  assert.equal(git(folder, "rev-parse", "HEAD"), commit, `${folder} at ${commit}`);
  assert.equal(git(folder, "symbolic-ref", "--short", "HEAD"), branch);
}

test("a two-member build prepare: each folder on the branch at its base, scratch/ emptied, a dropped member's folder gone", async (t) => {
  const r = rig(t, ["o/web", "o/api", "o/docs"]);
  await withHelper(r, async (client) => {
    await prepareUnit(options(r, client, ["o/web", "o/api", "o/docs"], 1));
    const tree = join(r.root, projectSlotTree("shop", 1));
    assert.deepEqual(readdirSync(tree).sort(), ["api", "docs", "scratch", "web"]);
    writeFileSync(join(tree, "scratch", "x"), "stale\n");

    const prepared = await prepareUnit(options(r, client, ["o/web", "o/api"], 1));
    assert.deepEqual(prepared, [
      { folder: "web", repo: "o/web", commit: head(r, "o/web", "main") },
      { folder: "api", repo: "o/api", commit: head(r, "o/api", "main") },
    ]);
    assert.deepEqual(readdirSync(tree).sort(), ["api", "scratch", "web"]);
    assert.deepEqual(readdirSync(join(tree, "scratch")), []);
    for (const slug of ["o/web", "o/api"]) {
      assertOnBranchAt(join(tree, slug.slice(2)), head(r, slug, "main"));
      assert.equal(git(repoDirOf(r, slug), "rev-parse", `refs/abox/prepared/${BRANCH}`), head(r, slug, "main"));
    }
    await client.projectRelease({ project: "shop", slot: 1 });
    assert.deepEqual(await client.projectSlots({ project: "shop" }), { present: [], usable: [] });
  });
});

test("a correction prepare: the member whose change has the branch at the branch's head, the other at its base", async (t) => {
  const r = rig(t, ["o/web", "o/api"]);
  pushBranch(r, "o/web");
  await withHelper(r, async (client) => {
    // the thread's changes: o/web's has the branch, o/api's another
    const changes = [{ repo: "o/web", branch: BRANCH, change: "o/web#5" }, { repo: "o/api", branch: "agent/other" }];
    const prepared = await prepareUnit({
      ...options(r, client, ["o/web", "o/api"], 0),
      corrects: (slug) => changes.some((entry) => entry.repo === slug && entry.branch === BRANCH),
    });
    const tree = join(r.root, projectSlotTree("shop", 0));
    assert.deepEqual(prepared.map((member) => member.commit), [head(r, "o/web", BRANCH), head(r, "o/api", "main")]);
    assertOnBranchAt(join(tree, "web"), head(r, "o/web", BRANCH));
    assertOnBranchAt(join(tree, "api"), head(r, "o/api", "main"));
  });
});

function fakeDeps(calls: unknown[][]): Deps {
  return {
    paths: { workspaceRoot: "/ws" },
    store: { get: () => undefined, save: () => {}, clear: (id: string) => calls.push(["clear", id]) },
    workspace: {
      release: async (options: unknown) => void calls.push(["release", options]),
      projectRelease: async (options: unknown) => void calls.push(["project-release", options]),
    },
    log: () => {},
  } as unknown as Deps;
}

const run = (over: Partial<ActiveRun>): ActiveRun =>
  ({ run_id: "run-1", repo: "o/web", thread: "o/web#1", branch: BRANCH, phase: "building", slot: 0, ...over }) as ActiveRun;

test("endRun and waitAgain release a project run's slot with project-release (slot 0 too), a repository run's with release", async () => {
  const calls: unknown[][] = [];
  const d = fakeDeps(calls);
  await endRun(d, run({ project: "shop" }));
  await endRun(d, run({ slot: 1 }));
  await waitAgain(d, run({ project: "shop", slot: 2 }), { reason: "r", since: "2026-12-06T00:00:00Z" });
  assert.deepEqual(calls, [
    ["project-release", { project: "shop", slot: 0 }],
    ["clear", "run-1"],
    ["release", { repo: "o/web", slot: 1 }],
    ["clear", "run-1"],
    ["project-release", { project: "shop", slot: 2 }],
  ]);
  assert.equal(workspaceOfRun(d, run({ project: "shop", slot: 2 })), "/ws/project.shop@2");
  assert.equal(workspaceOfRun(d, run({ slot: 1 })), "/ws/o__web@1");
});

test("recovery prepares again a held project slot that is not usable (a correcting run's changed member at its branch)", async (t) => {
  const r = rig(t, ["o/web", "o/api"]);
  pushBranch(r, "o/web");
  const logs: Array<Record<string, unknown>> = [];
  await withHelper(r, async (client) => {
    const building = run({ project: "shop", slot: 1, branch: "agent/web-issue-2-other" });
    // the changes are the thread's (the run records none): recovery reads them there, as a correction's prepare does
    const correcting = run({ run_id: "run-2", project: "shop", slot: 0, correction: true, source: "host", thread: "o/web#2" });
    const record = { rounds: 1, project: "shop", repo: "o/web", branch: BRANCH, change: "o/web#5", changes: [{ repo: "o/web", branch: BRANCH, change: "o/web#5" }] };
    const d = {
      state: { data: { threads: { "host:o/web#2": record } } },
      paths: { workspaceRoot: r.root, reposRoot: r.reposRoot },
      config: { repos: r.repos, projects: [project(r, ["o/web", "o/api"])] },
      store: { list: () => [building, correcting] },
      workspace: client,
      git: r.git,
      log: (event: Record<string, unknown>) => void logs.push(event),
    } as unknown as Deps;
    await recoverSlots(d, projectUnit(d.config, project(r, ["o/web", "o/api"])));
    for (const slot of [0, 1]) {
      assert.deepEqual(readdirSync(join(r.root, projectSlotTree("shop", slot))).sort(), ["api", "scratch", "web"]);
    }
    assertOnBranchAt(join(r.root, projectSlotTree("shop", 1), "web"), head(r, "o/web", "main"), "agent/web-issue-2-other");
    assertOnBranchAt(join(r.root, projectSlotTree("shop", 0), "web"), head(r, "o/web", BRANCH));
    assertOnBranchAt(join(r.root, projectSlotTree("shop", 0), "api"), head(r, "o/api", "main"));
    assert.deepEqual(await client.projectSlots({ project: "shop" }), { present: [0, 1], usable: [0, 1] });

    // an agent's file, node_modules or .git at the slot's root: the slot stays usable, and a restart prepares nothing again
    const tree = join(r.root, projectSlotTree("shop", 1));
    writeFileSync(join(tree, "PLAN.md"), "notes\n");
    mkdirSync(join(tree, "node_modules"));
    mkdirSync(join(tree, ".git"));
    writeFileSync(join(tree, "web", "work.txt"), "uncommitted\n");
    const first = logs.filter((event) => event.msg === "a project run's working tree was gone at startup: prepared again");
    assert.deepEqual(first.map((event) => [event.project, event.slot]), [["shop", 1], ["shop", 0]]);
    logs.length = 0;
    await recoverSlots(d, projectUnit(d.config, project(r, ["o/web", "o/api"])));
    assert.deepEqual(logs.filter((event) => event.msg === "a project run's working tree was gone at startup: prepared again"), []);
    assert.equal(readFileSync(join(tree, "web", "work.txt"), "utf8"), "uncommitted\n");
    assert.deepEqual(await client.projectSlots({ project: "shop", members: ["web", "api"] }), { present: [0, 1], usable: [0, 1] });
    // a member's folder that is not a worktree still makes its slot not usable
    rmSync(join(tree, "api", ".git"));
    assert.deepEqual(await client.projectSlots({ project: "shop", members: ["web", "api"] }), { present: [0, 1], usable: [0] });
  });
});
