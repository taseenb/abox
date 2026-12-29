/** The workspace helper's slots: every slot k (0 to 3) is a worktree `<tree>@k` of the repository's clone `<tree>`. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { CHANGES_MAX, FILES_MAX, slotTree, TREE_MAX } from "../src/workspace-proto.js";
import { emptyClone } from "../src/workspaced-clone.js";
import { Context } from "../src/workspaced-context.js";
import { nearest } from "../src/workspaced-files.js";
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
  return execFileSync("git", args, { cwd, encoding: "utf8", env: ENV });
}

interface Rig {
  dir: string;
  repoDir: string;
  root: string;
  agentGit: Git;
  base(): string;
  tree(slot: number): string;
  /** The clone every slot's worktree shares: never a slot. */
  clone: string;
}

function rig(t: { after: (fn: () => void) => void }): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-slots-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const origin = join(dir, "origin.git");
  const seed = join(dir, "seed");
  const repoDir = join(dir, "repos", "o__r.git");
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  git(dir, "init", "-q", "--bare", "-b", "main", origin);
  mkdirSync(seed);
  git(seed, "init", "-q", "-b", "main");
  writeFileSync(join(seed, "README.md"), "# test\n");
  writeFileSync(join(seed, ".gitignore"), "node_modules/\n");
  git(seed, "add", "-A");
  git(seed, "commit", "-q", "-m", "initial");
  git(seed, "push", "-q", origin, "HEAD:main");
  mkdirSync(repoDir, { recursive: true });
  git(repoDir, "init", "-q", "--bare");
  git(repoDir, "fetch", "-q", origin, "+refs/heads/*:refs/remotes/origin/*");
  return {
    dir,
    repoDir,
    root,
    agentGit: new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, "o/r"),
    base: () => git(repoDir, "rev-parse", "refs/remotes/origin/main").trim(),
    tree: (slot) => join(root, slotTree("o/r", slot)),
    clone: join(root, "o__r"),
  };
}

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    return await run(new WorkspaceClient(server.socket, () => []));
  } finally {
    await server.close();
  }
}

function prepare(r: Rig, client: WorkspaceClient, slot: number, branch: string, commands?: string[]): Promise<unknown> {
  return client.prepare({
    git: r.agentGit,
    repoDir: r.repoDir,
    repo: "o/r",
    slot,
    branch,
    mode: "build",
    target: "refs/remotes/origin/main",
    ...(commands ? { commands } : {}),
  });
}

test("slot 1 and slot 0 are worktrees of the clone (made first when it is missing), each on its own branch at the base", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 1, "agent/issue-2");
    assert.equal(r.tree(1), join(r.root, "o__r@1"));
    assert.ok(lstatSync(join(r.clone, ".git")).isDirectory(), "the clone");
    assert.ok(!existsSync(r.tree(0)), "slot 0 is not the clone");
    assert.ok(lstatSync(join(r.tree(1), ".git")).isFile(), "slot 1 is a worktree");
    await prepare(r, client, 0, "agent/issue-1");
    assert.equal(r.tree(0), join(r.root, "o__r@0"));
    assert.ok(lstatSync(join(r.tree(0), ".git")).isFile(), "slot 0 is a worktree");
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
    assert.equal(git(r.clone, "worktree", "list", "--porcelain").split("\n").filter((line) => line.startsWith("worktree ")).length, 3);
    assert.equal(git(r.tree(1), "rev-parse", "HEAD").trim(), r.base());
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2");
    assert.equal(readFileSync(join(r.tree(1), "README.md"), "utf8"), "# test\n");
  });
});

test("two slots work on two branches at once; a branch slot 0 holds can be checked out in slot 1", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-2");
    writeFileSync(join(r.tree(0), "zero.txt"), "0\n");
    writeFileSync(join(r.tree(1), "one.txt"), "1\n");
    assert.ok(!existsSync(join(r.tree(1), "zero.txt")));
    assert.ok(!existsSync(join(r.tree(0), "one.txt")));
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
    await prepare(r, client, 2, "agent/issue-1");
    assert.equal(git(r.tree(2), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
    mkdirSync(join(r.tree(1), "node_modules"));
    await prepare(r, client, 1, "agent/issue-3");
    assert.ok(!existsSync(join(r.tree(1), "one.txt")));
    assert.ok(!existsSync(join(r.tree(1), "node_modules")));
  });
});

test("a leftover slot directory that is not a worktree any more is made again", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    mkdirSync(r.tree(1));
    writeFileSync(join(r.tree(1), "stray.txt"), "left by a crash\n");
    await prepare(r, client, 1, "agent/issue-2");
    assert.ok(lstatSync(join(r.tree(1), ".git")).isFile());
    assert.ok(!existsSync(join(r.tree(1), "stray.txt")));
    rmSync(r.tree(1), { recursive: true, force: true });
    await prepare(r, client, 1, "agent/issue-2");
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2");
  });
});

// a refused prepare of slot 0 is retried `fresh`, which must not remove the clone every other slot's worktree lives on:
// another run's work would be lost
test("a fresh try on slot 0 never removes the clone another slot's worktree lives on", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-2");
    writeFileSync(join(r.tree(1), "work-of-run-b.txt"), "paid work\n");
    // slot 0's index lock, in its worktree's git folder inside the clone
    writeFileSync(join(r.clone, ".git", "worktrees", "o__r@0", "index.lock"), "");
    await prepare(r, client, 0, "agent/issue-3");
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-3");
    assert.match(git(r.tree(1), "status", "--porcelain"), /work-of-run-b/, "slot 1's worktree and its work are intact");
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2");
    assert.deepEqual((await client.slots({ repo: "o/r" })).usable, [0, 1]);
  });
});

// git keeps a branch as a file under refs/heads/, so a leftover `agent/issue-5/x` blocks a new `agent/issue-5` ("cannot
// lock ref"): a leftover no tree is on is deleted and the checkout tried once more
test("a leftover branch in the way of the new one's name is deleted when no tree is on it, in slot 0 and in slot k", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-2");
    writeFileSync(join(r.tree(1), "work-of-run-b.txt"), "paid work\n");
    git(r.tree(0), "branch", "agent/issue-5/x");
    git(r.tree(0), "branch", "agent/issue-6");
    await prepare(r, client, 0, "agent/issue-5");
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-5");
    assert.equal(git(r.tree(0), "branch", "--list", "agent/issue-5/x").trim(), "", "the leftover is gone");
    await prepare(r, client, 2, "agent/issue-6/y");
    assert.equal(git(r.tree(2), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-6/y");
    assert.match(git(r.tree(1), "status", "--porcelain"), /work-of-run-b/, "slot 1's worktree and its work are intact");
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2");
  });
});

test("a branch in the way that a tree is on stays, and the prepare fails", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-7/x");
    await assert.rejects(prepare(r, client, 0, "agent/issue-7"), /'refs\/heads\/agent\/issue-7\/x' exists; cannot create/);
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-7/x", "slot 1 keeps its branch");
    // slot 0 is a slot like any: the fresh try made its worktree again, and the checkout failed again
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "HEAD");
  });
});

test("export per slot: each slot's change under its own ref, here and in agentd's repository", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-2");
    const base = r.base();
    writeFileSync(join(r.tree(0), "zero.txt"), "0\n");
    writeFileSync(join(r.tree(1), "one.txt"), "1\n");
    const zero = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", slot: 0, base });
    const one = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", slot: 1, base });
    assert.ok(zero && one && zero.commit !== one.commit);
    assert.equal(git(r.repoDir, "rev-parse", "refs/abox/export/o__r@0").trim(), zero.commit);
    assert.equal(git(r.repoDir, "rev-parse", "refs/abox/export/o__r@1").trim(), one.commit);
    assert.deepEqual(git(r.repoDir, "diff", "--name-only", base, zero.commit).trim().split("\n"), ["zero.txt"]);
    assert.deepEqual(git(r.repoDir, "diff", "--name-only", base, one.commit).trim().split("\n"), ["one.txt"]);
    assert.equal(git(r.tree(0), "rev-parse", "refs/abox/export/o__r@1").trim(), one.commit, "the slots share refs/");
  });
});

test("validate and the prepare commands run in the slot's tree with ABOX_SLOT", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 1, "agent/issue-2", ['printf "%s %s" "$ABOX_SLOT" "$(basename "$PWD")" > prepared.txt']);
    assert.equal(readFileSync(join(r.tree(1), "prepared.txt"), "utf8"), "1 o__r@1");
    const outcome = await client.validate({ repo: "o/r", slot: 1, setup: [], test: ['echo "slot=$ABOX_SLOT in $(basename "$PWD")"'], deadlineMs: 30_000 });
    assert.equal(outcome.results.length, 1);
    assert.equal(outcome.results[0]?.code, 0);
    assert.match(outcome.results[0]?.output ?? "", /slot=1 in o__r@1/);
    await prepare(r, client, 0, "agent/issue-1");
    const zero = await client.validate({ repo: "o/r", slot: 0, setup: [], test: ['echo "slot=$ABOX_SLOT"'], deadlineMs: 30_000 });
    assert.match(zero.results[0]?.output ?? "", /slot=0/);
  });
});

test("changes: committed, staged, unstaged and untracked paths since the base, and too many past the cap", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 1, "agent/issue-2");
    const base = r.base();
    const tree = r.tree(1);
    assert.deepEqual(await client.changes({ repo: "o/r", slot: 1, base }), { paths: [] });
    mkdirSync(join(tree, "src", "api"), { recursive: true });
    writeFileSync(join(tree, "src", "api", "committed.ts"), "1\n");
    git(tree, "add", "-A");
    git(tree, "commit", "-q", "-m", "an agent committed");
    writeFileSync(join(tree, "staged.txt"), "s\n");
    git(tree, "add", "staged.txt");
    writeFileSync(join(tree, "README.md"), "# changed\n");
    mkdirSync(join(tree, "docs"));
    writeFileSync(join(tree, "docs", "new.md"), "n\n");
    const got = await client.changes({ repo: "o/r", slot: 1, base });
    assert.ok("paths" in got);
    assert.deepEqual([...got.paths].sort(), ["README.md", "docs/", "src/api/committed.ts", "staged.txt"]);
    mkdirSync(join(tree, "many"));
    for (let i = 0; i <= CHANGES_MAX; i++) writeFileSync(join(tree, "many", `f${i}.txt`), "x\n");
    git(tree, "add", "many");
    assert.deepEqual(await client.changes({ repo: "o/r", slot: 1, base }), { tooMany: true });
  });
});

test("files: the names and numbers of lines of all that is changed since the base, and what the repository has, the task's own first", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 1, "agent/issue-2");
    const [base, tree] = [r.base(), r.tree(1)];
    const files = async (near?: string[]) => await client.files({ repo: "o/r", slot: 1, base, ...(near ? { near } : {}) });
    assert.deepEqual(await files(), { files: [], more: 0 });
    assert.deepEqual(await files([]), { files: [], more: 0, tree: { paths: [".gitignore", "README.md"], more: 0 } });
    mkdirSync(join(tree, "src"));
    writeFileSync(join(tree, "src", "committed.ts"), "1\n2\n3\n");
    git(tree, "add", "-A");
    git(tree, "commit", "-q", "-m", "an agent committed");
    writeFileSync(join(tree, "README.md"), "# changed\nand more\n");
    writeFileSync(join(tree, "staged.txt"), "s");
    git(tree, "add", "staged.txt");
    rmSync(join(tree, ".gitignore"));
    writeFileSync(join(tree, "new\tname.md"), "n\nm");
    writeFileSync(join(tree, "image.bin"), Buffer.from([1, 0, 2, 10]));
    symlinkSync("/etc/passwd", join(tree, "link"));
    git(tree, "config", "diff.external", "/bin/false");
    const index = readFileSync(join(r.clone, ".git", "worktrees", slotTree("o/r", 1), "index"));
    const got = await files(["src"]);
    assert.deepEqual([...got.files].sort((a, b) => (a.path < b.path ? -1 : 1)), [
      { path: ".gitignore", how: "deleted", added: 0, removed: 1 },
      { path: "README.md", how: "edited", added: 2, removed: 1 },
      { path: "image.bin", how: "added", added: null, removed: 0 },
      { path: "link", how: "added", added: null, removed: 0 },
      { path: "new\tname.md", how: "added", added: 2, removed: 0 },
      { path: "src/committed.ts", how: "added", added: 3, removed: 0 },
      { path: "staged.txt", how: "added", added: 1, removed: 0 },
    ]);
    assert.deepEqual(got.tree?.paths, [".gitignore", "README.md"], "the repository as it was at the base");
    assert.deepEqual(readFileSync(join(r.clone, ".git", "worktrees", slotTree("o/r", 1), "index")), index, "the agents' index is not touched");
    git(tree, "rm", "-q", "--cached", "README.md");
    assert.deepEqual((await files()).files.filter(({ path }) => path === "README.md"), [{ path: "README.md", how: "edited", added: null, removed: null }], "out of the index and still there: one file");
    for (let i = 0; i <= FILES_MAX; i++) writeFileSync(join(tree, `z${i}.txt`), "x\n");
    const many = await files();
    assert.deepEqual([many.files.length, many.more], [FILES_MAX, 8]);
    await assert.rejects(client.files({ repo: "o/r", slot: 2, base }), /the working tree is missing/);
    await assert.rejects(client.files({ repo: "o/r", slot: 1, base: "0".repeat(40) }), /does not hold the base/);
  });
});

test("nearest: the files that the task is about, then the ones nearest the root, and how many are left out", () => {
  const deep = Array.from({ length: TREE_MAX }, (_none, n) => `packages/other/src/f${String(n).padStart(3, "0")}.ts`);
  const { paths, more } = nearest([...deep, "README.md", "packages/billing/src/a.ts", "packages/billing-old/b.ts"], ["packages/billing", "go.mod"]);
  assert.deepEqual([paths.length, more], [TREE_MAX, 3]);
  assert.ok(["README.md", "packages/billing/src/a.ts", "packages/billing-old/b.ts"].every((path) => paths.includes(path)));
  assert.deepEqual(nearest(["b", "a"], ["."]), { paths: ["a", "b"], more: 0 });
});

test("release: a slot's worktree removed and pruned, slot 0's too, its branch kept and the clone stays; a missing one is fine", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 1, "agent/issue-2");
    await client.release({ repo: "o/r", slot: 1 });
    assert.ok(!existsSync(r.tree(1)));
    assert.ok(!git(r.clone, "worktree", "list", "--porcelain").includes("o__r@1"));
    await client.release({ repo: "o/r", slot: 0 });
    assert.ok(!existsSync(r.tree(0)));
    assert.ok(!git(r.clone, "worktree", "list", "--porcelain").includes("o__r@0"));
    assert.equal(git(r.clone, "rev-parse", "agent/issue-1").trim(), r.base(), "the branch is kept");
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [], usable: [] }, "the clone is no slot");
    await client.release({ repo: "o/r", slot: 2 });
    await client.release({ repo: "o/x", slot: 0 });
    mkdirSync(r.tree(3));
    await client.release({ repo: "o/r", slot: 3 });
    assert.ok(!existsSync(r.tree(3)));
  });
});

test("slots: the slots with a directory, and which of them are a usable tree (read-only)", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [], usable: [] }, "nothing yet");
    await prepare(r, client, 0, "agent/issue-1");
    await prepare(r, client, 2, "agent/issue-3");
    mkdirSync(r.tree(1));
    writeFileSync(r.tree(3), "not a tree\n");
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [0, 1, 2], usable: [0, 2] });
    assert.ok(existsSync(r.tree(1)) && existsSync(r.tree(2)), "nothing is changed");
    await assert.rejects(client.slots({ repo: "o/r@1" }), /no valid repository/);
  });
});

test("the helper refuses a slot that is not 0 to 3 and a repository name with @", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    for (const slot of [4, -1, "1", 1.5, null]) {
      await assert.rejects(
        client.release({ repo: "o/r", slot: slot as number }),
        (error: Error) => error instanceof WorkspaceError && /no valid slot/.test(error.message),
        String(slot),
      );
    }
    await assert.rejects(client.release({ repo: "o/r@1", slot: 0 }), /no valid repository/);
  });
});

/** A clone in which an agent checked out a run's branch, its files there; `@1` is a worktree of it. */
async function checkedOutClone(r: Rig, client: WorkspaceClient): Promise<void> {
  await prepare(r, client, 1, "agent/issue-2");
  git(r.clone, "checkout", "-q", "-f", "-B", "agent/issue-1", "refs/remotes/origin/main");
  writeFileSync(join(r.clone, "stray.txt"), "left in the clone\n");
  writeFileSync(join(r.clone, "README.md"), "# an uncommitted change\n");
  mkdirSync(join(r.clone, "src", "deep"), { recursive: true });
  writeFileSync(join(r.clone, "src", "deep", "a.txt"), "a\n");
}

/** Outside the clone: a folder and a file the checkout's links point at, which the emptying never touches. */
function outsideLinks(r: Rig): { dir: string; file: string } {
  const dir = join(r.dir, "outside");
  mkdirSync(dir);
  writeFileSync(join(dir, "keep.txt"), "keep\n");
  const file = join(r.dir, "outside.txt");
  writeFileSync(file, "keep\n");
  symlinkSync(dir, join(r.clone, "link-dir"));
  symlinkSync(file, join(r.clone, "link-file"));
  symlinkSync(dir, join(r.clone, "src", "deep", "link-dir"));
  return { dir, file };
}

/** The clone holds `.git` only, as a fresh one does: no index entry, nothing in `git status`, HEAD unborn. */
function assertEmptied(r: Rig): void {
  assert.deepEqual(readdirSync(r.clone), [".git"], "the clone holds .git only");
  assert.equal(git(r.clone, "ls-files"), "", "its index is empty");
  assert.equal(git(r.clone, "status", "--porcelain", "--untracked-files=all"), "", "git status shows nothing");
  assert.match(git(r.clone, "symbolic-ref", "HEAD"), /^refs\/heads\//, "HEAD is a fresh clone's");
  assert.throws(() => git(r.clone, "rev-parse", "-q", "--verify", "HEAD"), "unborn, as a fresh clone's");
  assert.equal(git(r.clone, "rev-parse", "agent/issue-1").trim(), r.base(), "its branch is kept");
}

async function withLog<T>(r: Rig, run: (client: WorkspaceClient, logged: string[]) => Promise<T>): Promise<T> {
  const logged: string[] = [];
  const server = await startHelper({ root: r.root, env: ENV, log: (text) => logged.push(text) });
  try {
    return await run(new WorkspaceClient(server.socket, () => []), logged);
  } finally {
    await server.close();
  }
}

const CHECKOUT = /a clone held a checkout/;

test("a checkout in the clone: the next prepare of @0 detaches the clone and empties it (.git kept), slot 1 and its work untouched", async (t) => {
  const r = rig(t);
  await withLog(r, async (client, logged) => {
    await checkedOutClone(r, client);
    const outside = outsideLinks(r);
    writeFileSync(join(r.tree(1), "slot-1-work.txt"), "work\n");
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [1], usable: [1] }, "the clone is never listed as slot 0");
    await prepare(r, client, 0, "agent/issue-1");
    assert.ok(lstatSync(join(r.tree(0), ".git")).isFile(), "slot 0 is a worktree");
    assert.equal(git(r.tree(0), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
    assertEmptied(r);
    assert.equal(readFileSync(join(outside.dir, "keep.txt"), "utf8"), "keep\n", "a link's folder is never followed");
    assert.equal(readFileSync(outside.file, "utf8"), "keep\n", "a link's file is never touched");
    assert.equal(git(r.tree(1), "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-2", "slot 1 is intact");
    assert.equal(readFileSync(join(r.tree(1), "slot-1-work.txt"), "utf8"), "work\n", "and its work");
    assert.equal(readFileSync(join(r.tree(0), "README.md"), "utf8"), "# test\n", "slot 0 checks out the base");
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [0, 1], usable: [0, 1] });
    const lines = logged.filter((line) => CHECKOUT.test(line));
    assert.deepEqual(lines, ["workspace helper: a clone held a checkout: 6 entries removed, its index emptied"], "once, a count, no names");
    await prepare(r, client, 2, "agent/issue-3");
    await client.release({ repo: "o/r", slot: 2 });
    assert.equal(logged.filter((line) => CHECKOUT.test(line)).length, 1, "a second prepare and a release do nothing");
    assertEmptied(r);
  });
});

test("a checkout in the clone: recovery's release of an unheld slot detaches the clone and empties it, its branch kept", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await checkedOutClone(r, client);
    await client.release({ repo: "o/r", slot: 1 });
    assert.ok(!existsSync(r.tree(1)));
    assertEmptied(r);
    assert.deepEqual(await client.slots({ repo: "o/r" }), { present: [], usable: [] });
  });
});

test("a detached clone that holds files is emptied too", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await checkedOutClone(r, client);
    git(r.clone, "checkout", "-q", "--detach");
    await prepare(r, client, 0, "agent/issue-1");
    assertEmptied(r);
  });
});

test("a fresh clone is left as it is: no checkout, nothing logged", async (t) => {
  const r = rig(t);
  await withLog(r, async (client, logged) => {
    await prepare(r, client, 0, "agent/issue-1");
    const head = git(r.clone, "symbolic-ref", "HEAD");
    assert.deepEqual(readdirSync(r.clone), [".git"]);
    await prepare(r, client, 1, "agent/issue-2");
    await client.release({ repo: "o/r", slot: 1 });
    assert.equal(git(r.clone, "symbolic-ref", "HEAD"), head, "HEAD unchanged");
    assert.deepEqual(readdirSync(r.clone), [".git"]);
    assert.equal(logged.filter((line) => CHECKOUT.test(line)).length, 0);
  });
});

test("emptyClone touches only a clone folder directly in the root: never a link to one, a slot or a deeper path", async (t) => {
  const r = rig(t);
  const ctx = new Context({ root: r.root, env: ENV, log: () => undefined }, new AbortController().signal);
  const outside = join(r.dir, "elsewhere");
  mkdirSync(join(outside, ".git"), { recursive: true });
  writeFileSync(join(outside, "keep.txt"), "keep\n");
  symlinkSync(outside, join(r.root, "o__linked"));
  mkdirSync(join(r.root, "o__r@1", ".git"), { recursive: true });
  mkdirSync(join(r.root, "o__r@1", "sub", ".git"), { recursive: true });
  writeFileSync(join(r.root, "o__r@1", "keep.txt"), "keep\n");
  writeFileSync(join(r.root, "o__r@1", "sub", "keep.txt"), "keep\n");
  for (const path of [join(r.root, "o__linked"), join(r.root, "o__r@1"), join(r.root, "o__r@1", "sub"), r.dir]) {
    await emptyClone(ctx, path);
  }
  assert.equal(readFileSync(join(outside, "keep.txt"), "utf8"), "keep\n", "a linked clone path is never followed");
  assert.equal(readFileSync(join(r.root, "o__r@1", "keep.txt"), "utf8"), "keep\n", "a slot is never a clone");
  assert.equal(readFileSync(join(r.root, "o__r@1", "sub", "keep.txt"), "utf8"), "keep\n", "nor a deeper path");
  assert.ok(existsSync(r.repoDir), "nor one outside the root");
  ctx.cleanup();
});
