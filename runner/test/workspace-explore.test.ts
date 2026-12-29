/**
 * The explorer's tree, with real git: `OWNER__REPO@explore` checked out detached at a commit (the
 * target's, or a kept branch's head when the clone has it), no branch made or moved, no prepare command; removed by
 * `release {explore}`; never one of `slots`; a project target, a bad kept name and `kept` outside an explore refused.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { prepareExplore, releaseExplore } from "../src/workspace-explore.js";
import { cloneTree, exploreTree, slotTree } from "../src/workspace-proto.js";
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
const BRANCH = "agent/issue-1";
const SLUG = "o/r";

function git(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", env: ENV });
}

function rig(t: { after: (fn: () => void) => void }) {
  const dir = mkdtempSync(join(tmpdir(), "abox-explore-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  const origin = join(dir, "origin.git");
  const seed = join(dir, "seed");
  const repoDir = join(dir, "repos", "o__r.git");
  git(dir, "init", "-q", "--bare", "-b", "main", origin);
  mkdirSync(seed);
  git(seed, "init", "-q", "-b", "main");
  writeFileSync(join(seed, "hello.txt"), "first line\nsecond\n");
  git(seed, "add", "-A");
  git(seed, "commit", "-q", "-m", "initial");
  git(seed, "push", "-q", origin, "HEAD:main");
  git(seed, "checkout", "-q", "-b", "feature");
  writeFileSync(join(seed, "hello.txt"), "changed on the change\n");
  git(seed, "commit", "-q", "-am", "the change");
  git(seed, "push", "-q", origin, "HEAD:feature");
  mkdirSync(repoDir, { recursive: true });
  git(repoDir, "init", "-q", "--bare");
  git(repoDir, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*");
  const agentGit = new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, SLUG);
  return { dir, root, repoDir, agentGit, head: (ref: string) => git(repoDir, "rev-parse", ref).trim() };
}

type Rig = ReturnType<typeof rig>;

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    return await run(new WorkspaceClient(server.socket, () => ["touch prepared"]));
  } finally {
    await server.close();
  }
}

const explore = (r: Rig, client: WorkspaceClient, target: string, kept?: string) =>
  prepareExplore(client, { git: r.agentGit, repoDir: r.repoDir, repo: SLUG, target, ...(kept !== undefined ? { kept } : {}) });

test("explore: the tree is a worktree of the clone at the target's commit, detached; no branch made, no prepare command", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree(SLUG));
  const tree = join(r.root, exploreTree(SLUG));
  assert.equal(exploreTree(SLUG), "o__r@explore");
  await withHelper(r, async (client) => explore(r, client, "refs/remotes/origin/main"));
  assert.equal(git(tree, "rev-parse", "HEAD").trim(), r.head("refs/remotes/origin/main"));
  assert.equal(git(tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "HEAD", "detached");
  assert.equal(realpathSync(git(tree, "rev-parse", "--path-format=absolute", "--git-common-dir").trim()), realpathSync(join(clone, ".git")));
  assert.equal(git(clone, "for-each-ref", "refs/heads").trim(), "", "no branch made");
  assert.equal(existsSync(join(tree, "prepared")), false, "no prepare command ran");
  // again at the change's head: made afresh, a stray file gone
  writeFileSync(join(tree, "stray.txt"), "x\n");
  await withHelper(r, async (client) => explore(r, client, "refs/remotes/origin/feature"));
  assert.equal(git(tree, "rev-parse", "HEAD").trim(), r.head("refs/remotes/origin/feature"));
  assert.equal(existsSync(join(tree, "stray.txt")), false);
  assert.equal(git(clone, "for-each-ref", "refs/heads").trim(), "");
});

test("explore: the kept branch's head checked out detached, none made or moved; slots never list the tree; release removes it; a missing one: the target", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree(SLUG));
  const tree = join(r.root, exploreTree(SLUG));
  await withHelper(r, async (client) => {
    // a stopped run's kept work: slot 0 on BRANCH, a change, released with keep
    await client.prepare({ git: r.agentGit, repoDir: r.repoDir, repo: SLUG, branch: BRANCH, mode: "build", target: "refs/remotes/origin/main", commands: [] });
    writeFileSync(join(r.root, slotTree(SLUG, 0), "hello.txt"), "kept work\n");
    const kept = await client.release({ repo: SLUG, slot: 0, keep: true });
    assert.ok(kept !== null);
    const before = git(clone, "for-each-ref", "refs/heads");
    assert.equal(await explore(r, client, "refs/remotes/origin/main", BRANCH), kept.head, "the answer names the kept branch's head");
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), kept.head);
    assert.equal(git(clone, "for-each-ref", "refs/heads"), before, "no branch made or moved");
    assert.equal(git(tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "HEAD", "detached, never on the kept branch");
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), kept.head, "the kept branch is where it was");
    assert.deepEqual(await client.slots({ repo: SLUG }), { present: [], usable: [] }, "the explorer's tree is no slot");
    await releaseExplore(client, SLUG);
    assert.equal(existsSync(tree), false);
    assert.equal(git(clone, "worktree", "list", "--porcelain").includes("@explore"), false);
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), kept.head);
    // a release of no tree is fine
    await releaseExplore(client, SLUG);
    // a kept branch the clone does not hold: the target's commit, and no branch made
    assert.equal(await explore(r, client, "refs/remotes/origin/feature", "agent/issue-9"), null);
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), r.head("refs/remotes/origin/feature"));
    assert.equal(git(clone, "for-each-ref", "refs/heads"), before);
  });
});

test("explore: a project target, a slot, prepare commands, a resume, keep and a bad kept name are refused; kept outside an explore too", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    const base = { git: r.agentGit, repoDir: r.repoDir, repo: SLUG, branch: "", mode: "explore" as const, target: "refs/remotes/origin/main" };
    await assert.rejects(client.prepare({ ...base, project: { name: "shop", dir: "web" }, commands: [] }), (e: unknown) =>
      e instanceof WorkspaceError && /an explore is the repository's tree alone/.test(e.message));
    await assert.rejects(client.prepare({ ...base, slot: 1, commands: [] }), /an explore is the repository's tree alone/);
    await assert.rejects(client.prepare({ ...base, commands: ["true"] }), /an explore is the repository's tree alone/);
    // the kept work is named by its branch, never by a commit; a name that is not a branch's is refused
    await assert.rejects(client.prepare({ ...base, resume: r.head("refs/remotes/origin/main"), commands: [] }), /an explore is the repository's tree alone/);
    for (const bad of ["-x", "a..b", "a b", "refs/heads/x^{commit}", "x.lock", ""]) {
      await assert.rejects(explore(r, client, "refs/remotes/origin/main", bad), /kept branch is not a branch name|has no kept branch/, bad);
    }
    // only an explore names a kept branch
    await assert.rejects(client.prepare({ ...base, branch: BRANCH, mode: "build", kept: BRANCH, commands: [] }), /only an explore names a kept branch/);
    await assert.rejects(client.release({ repo: SLUG, slot: 0, keep: true, explore: true }), /keeps nothing/);
    assert.equal(existsSync(join(r.root, exploreTree(SLUG))), false);
  });
});
