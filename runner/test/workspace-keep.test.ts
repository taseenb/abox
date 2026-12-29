/** The workspace helper keeps a stopped run's work on its branch and resumes it, with real git. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { prepareUnit, type UnitPrepareOptions } from "../src/run/unit-workspace.js";
import { WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { cloneTree, projectSlotTree, slotTree, type ProjectTarget } from "../src/workspace-proto.js";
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
const KEPT = "abox: work kept when the run was stopped";

function git(cwd: string, ...args: string[]): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", env: ENV });
}

interface Repo {
  slug: string;
  seed: string;
  origin: string;
  repoDir: string;
  agentGit: Git;
  base(): string;
  /** A new commit on origin's main, fetched into agentd's repository. */
  advance(): void;
}

interface Rig {
  dir: string;
  root: string;
  repos: Record<string, Repo>;
}

function rig(t: { after: (fn: () => void) => void }, slugs = ["o/r"]): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-keep-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  const repos: Record<string, Repo> = {};
  for (const slug of slugs) {
    const name = cloneTree(slug);
    const origin = join(dir, `${name}-origin.git`);
    const seed = join(dir, `${name}-seed`);
    const repoDir = join(dir, "repos", `${name}.git`);
    git(dir, "init", "-q", "--bare", "-b", "main", origin);
    mkdirSync(seed);
    git(seed, "init", "-q", "-b", "main");
    writeFileSync(join(seed, "README.md"), `# ${slug}\n`);
    writeFileSync(join(seed, ".gitignore"), "node_modules/\n");
    git(seed, "add", "-A");
    git(seed, "commit", "-q", "-m", "initial");
    git(seed, "push", "-q", origin, "HEAD:main");
    mkdirSync(repoDir, { recursive: true });
    git(repoDir, "init", "-q", "--bare");
    const fetch = (): void => void git(repoDir, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*");
    fetch();
    repos[slug] = {
      slug,
      seed,
      origin,
      repoDir,
      agentGit: new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, slug),
      base: () => git(repoDir, "rev-parse", "refs/remotes/origin/main").trim(),
      advance: () => {
        writeFileSync(join(seed, "later.txt"), "later\n");
        git(seed, "add", "-A");
        git(seed, "commit", "-q", "-m", "later");
        git(seed, "push", "-q", origin, "HEAD:main");
        fetch();
      },
    };
  }
  return { dir, root, repos };
}

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    return await run(new WorkspaceClient(server.socket, () => []));
  } finally {
    await server.close();
  }
}

/** A build's prepare of BRANCH: `o/r`'s, or the project member's (`o/DIR`). */
function prepare(r: Rig, client: WorkspaceClient, extra: { resume?: string; slot?: number; project?: ProjectTarget } = {}): Promise<unknown> {
  const repo = r.repos[extra.project ? `o/${extra.project.dir}` : "o/r"] as Repo;
  const target = "refs/remotes/origin/main";
  return client.prepare({ git: repo.agentGit, repoDir: repo.repoDir, repo: repo.slug, branch: BRANCH, mode: "build", target, ...extra });
}

/** A tracked change, a new file and an ignored one. */
function work(tree: string): void {
  writeFileSync(join(tree, "README.md"), "changed\n");
  writeFileSync(join(tree, "new.txt"), "new\n");
  mkdirSync(join(tree, "node_modules"));
  writeFileSync(join(tree, "node_modules", "x"), "ignored\n");
}

test("release {keep}: the tracked change and the new file in one commit on the branch, no ignored file, no hook, no signature", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree("o/r"));
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    // hooks in the clone (a worktree's are its clone's) and signing asked for: neither runs
    mkdirSync(join(clone, ".git", "hooks"), { recursive: true });
    for (const hook of ["pre-commit", "commit-msg", "post-commit"]) {
      writeFileSync(join(clone, ".git", "hooks", hook), `#!/bin/sh\ntouch "${join(r.dir, hook)}"\nexit 1\n`);
      chmodSync(join(clone, ".git", "hooks", hook), 0o755);
    }
    git(clone, "config", "commit.gpgSign", "true");
    git(clone, "config", "gpg.program", "false");
    work(tree);
    const kept = await client.release({ repo: "o/r", slot: 0, keep: true });
    assert.ok(kept !== null);
    assert.equal(kept.branch, BRANCH);
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), kept.head);
    assert.equal(existsSync(tree), false, "the folder goes");
    assert.equal(git(clone, "log", "-1", "--format=%s|%an <%ae>|%P|%G?", kept.head).trim(), `${KEPT}|abox-agent <abox-agent@localhost>|${base}|N`);
    assert.deepEqual(git(clone, "diff", "--name-only", base, kept.head).trim().split("\n"), ["README.md", "new.txt"]);
    for (const hook of ["pre-commit", "commit-msg", "post-commit"]) assert.equal(existsSync(join(r.dir, hook)), false, `${hook} ran`);
  });
});

test("release {keep} of a clean tree keeps nothing and leaves the branch; a release without keep commits nothing", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree("o/r"));
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    mkdirSync(join(tree, "node_modules"));
    writeFileSync(join(tree, "node_modules", "x"), "ignored only\n");
    assert.equal(await client.release({ repo: "o/r", slot: 0, keep: true }), null);
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), base);
    assert.equal(existsSync(tree), false);
    await prepare(r, client);
    work(tree);
    assert.equal(await client.release({ repo: "o/r", slot: 0 }), null);
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), base);
    assert.equal(existsSync(tree), false);
  });
});

test("a resume checks out the kept branch with its work; a later normal prepare of that branch resets it", async (t) => {
  const r = rig(t);
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    work(tree);
    const kept = await client.release({ repo: "o/r", slot: 0, keep: true });
    await prepare(r, client, { resume: base });
    assert.equal(git(tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), BRANCH);
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), kept?.head);
    assert.equal(readFileSync(join(tree, "README.md"), "utf8"), "changed\n");
    assert.equal(readFileSync(join(tree, "new.txt"), "utf8"), "new\n");
    assert.equal(existsSync(join(tree, "node_modules")), false, "the ignored file was never kept");
    await prepare(r, client);
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), base);
    assert.equal(existsSync(join(tree, "new.txt")), false);
    assert.equal(readFileSync(join(tree, "README.md"), "utf8"), "# o/r\n");
  });
});

test("a resume after the base branch gained a commit checks out the kept branch with its work, on the kept base", async (t) => {
  const r = rig(t);
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    work(tree);
    const kept = await client.release({ repo: "o/r", slot: 0, keep: true });
    r.repos["o/r"]!.advance();
    assert.notEqual(r.repos["o/r"]!.base(), base, "the base branch moved on");
    // the client checks the helper's answer: its head is the kept base, not the target's new head
    assert.deepEqual(await prepare(r, client, { resume: base }), { prepared: true });
    assert.equal(git(tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), BRANCH);
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), kept?.head);
    assert.equal(readFileSync(join(tree, "new.txt"), "utf8"), "new\n");
    assert.equal(existsSync(join(tree, "later.txt")), false, "the base branch's new commit is not merged in");
    // the target was still fetched: the agents' clone's origin/main moved on
    assert.equal(git(tree, "rev-parse", "refs/remotes/origin/main").trim(), r.repos["o/r"]!.base());
  });
});

test("a resume is refused when the branch is missing or lacks the base it names; the clone and the branch stay", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree("o/r"));
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    await client.release({ repo: "o/r", slot: 0 });
    git(clone, "update-ref", "-d", `refs/heads/${BRANCH}`);
    await assert.rejects(prepare(r, client, { resume: r.repos["o/r"]!.base() }), (error: unknown) => {
      assert.ok(error instanceof WorkspaceError);
      assert.match(error.message, /the branch agent\/issue-1 to resume is missing/);
      return true;
    });
    await prepare(r, client);
    work(tree);
    const kept = await client.release({ repo: "o/r", slot: 0, keep: true });
    r.repos["o/r"]!.advance();
    // the base branch's new head is not under the kept work, and a commit the clone never had is not either
    for (const base of [r.repos["o/r"]!.base(), "f".repeat(40)]) {
      await assert.rejects(prepare(r, client, { resume: base }), /the branch agent\/issue-1 to resume does not hold the base agentd named/);
    }
    await assert.rejects(prepare(r, client, { resume: "main" }), /the kept work's base is not a commit id/);
    // never retried on a fresh clone: the kept branch is still there
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), kept?.head);
  });
});

test("a project's release {keep}: one entry per member, each member's work on its branch, then resumed", async (t) => {
  const r = rig(t, ["o/web", "o/api"]);
  const slot = join(r.root, projectSlotTree("shop", 1));
  await withHelper(r, async (client) => {
    await client.projectReset({ project: "shop", slot: 1, keep: ["web", "api"] });
    for (const dir of ["web", "api"]) await prepare(r, client, { slot: 1, project: { name: "shop", dir } });
    work(join(slot, "web"));
    writeFileSync(join(slot, "scratch", "notes.txt"), "scratch\n");
    const kept = await client.projectRelease({ project: "shop", slot: 1, keep: true });
    const head = git(join(r.root, cloneTree("o/web")), "rev-parse", `refs/heads/${BRANCH}`).trim();
    assert.deepEqual(kept, [
      { dir: "api", kept: null },
      { dir: "web", kept: { branch: BRANCH, head } },
    ]);
    assert.equal(git(join(r.root, cloneTree("o/api")), "rev-parse", `refs/heads/${BRANCH}`).trim(), r.repos["o/api"]!.base());
    assert.equal(existsSync(slot), false);
    await client.projectReset({ project: "shop", slot: 1, keep: ["web", "api"] });
    await prepare(r, client, { resume: r.repos["o/web"]!.base(), slot: 1, project: { name: "shop", dir: "web" } });
    assert.equal(readFileSync(join(slot, "web", "new.txt"), "utf8"), "new\n");
  });
});

test("prepareUnit prepares a resumed member on its kept base, the others on their target's head", async (t) => {
  const r = rig(t, ["o/web", "o/api"]);
  const kept = r.repos["o/web"]!.base();
  for (const slug of ["o/web", "o/api"]) r.repos[slug]!.advance();
  const asked: Array<{ repo: string; target: string; resume?: string }> = [];
  const helper = {
    prepare: async (options: { repo: string; target: string; resume?: string }) => {
      asked.push({ repo: options.repo, target: options.target, ...(options.resume ? { resume: options.resume } : {}) });
      return { prepared: true };
    },
    projectReset: async () => ({}),
  };
  // agentd's clone as it is (the rig fetched it): no network
  const quiet = (repoDir: string, args: string[]): string => execFileSync("git", args, { cwd: repoDir, encoding: "utf8", env: ENV, stdio: "pipe" });
  const local = (repoDir: string): Git => ({ fetch: async () => {}, run: async (args: string[]) => quiet(repoDir, args) }) as unknown as Git;
  const members = ["web", "api"].map((dir) => ({ repo: { slug: `o/${dir}`, base: "main" }, folder: dir }));
  const options = (resumes: (slug: string) => string | undefined): UnitPrepareOptions => ({
    unit: { name: "shop", layout: "nested", members: members as never },
    slot: 1,
    branch: BRANCH,
    helper: helper as never,
    gitFor: (slug) => local(r.repos[slug]!.repoDir),
    accessFor: (slug) => ({ repoDir: r.repos[slug]!.repoDir }),
    log: () => {},
    resumes,
  });
  const prepared = await prepareUnit(options((slug) => (slug === "o/web" ? kept : undefined)));
  assert.deepEqual(prepared, [
    { folder: "web", repo: "o/web", commit: kept },
    { folder: "api", repo: "o/api", commit: r.repos["o/api"]!.base() },
  ]);
  assert.deepEqual(asked, [
    { repo: "o/web", target: "refs/remotes/origin/main", resume: kept },
    { repo: "o/api", target: "refs/remotes/origin/main" },
  ]);
  // agentd's prepared ref is the kept base: the delivery diffs from it
  assert.equal(git(r.repos["o/web"]!.repoDir, "rev-parse", `refs/abox/prepared/${BRANCH}`).trim(), kept);
  // a kept base agentd's clone no longer has (a rewritten base branch): the prepare fails clearly
  await assert.rejects(prepareUnit(options(() => "f".repeat(40))), /the kept work cannot continue: its base commit is no longer in o\/web\. Its base branch was probably rewritten\./);
});

/** The agent commits its own work, against the prompt's word: one new file, the tree left clean. Its head. */
function ownCommit(tree: string): string {
  writeFileSync(join(tree, "own.txt"), "own\n");
  git(tree, "add", "own.txt");
  git(tree, "commit", "-q", "-m", "the agent's own commit");
  return git(tree, "rev-parse", "HEAD").trim();
}

test("a paused run whose agent committed its own work, the tree clean: release {keep, base} keeps the branch as it is, a resume holds it", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree("o/r"));
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    const own = ownCommit(tree);
    assert.deepEqual(await client.release({ repo: "o/r", slot: 0, keep: true, base }), { branch: BRANCH, head: own }, "kept, with no new commit");
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), own);
    await prepare(r, client, { resume: base });
    assert.equal(git(tree, "rev-parse", "HEAD").trim(), own);
    assert.equal(readFileSync(join(tree, "own.txt"), "utf8"), "own\n");
  });
});

test("release {keep, base} keeps nothing on a clean tree still on its base, or past a base the clone never had", async (t) => {
  const r = rig(t);
  const clone = join(r.root, cloneTree("o/r"));
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    assert.equal(await client.release({ repo: "o/r", slot: 0, keep: true, base }), null);
    assert.equal(git(clone, "rev-parse", `refs/heads/${BRANCH}`).trim(), base);
    await prepare(r, client);
    ownCommit(tree);
    assert.equal(await client.release({ repo: "o/r", slot: 0, keep: true, base: "f".repeat(40) }), null, "not past what it never had");
  });
});

test("release {keep, base} of a dirty tree after an own commit: the kept commit on top of the agent's, both resumed", async (t) => {
  const r = rig(t);
  const tree = join(r.root, slotTree("o/r", 0));
  await withHelper(r, async (client) => {
    await prepare(r, client);
    const base = r.repos["o/r"]!.base();
    const own = ownCommit(tree);
    work(tree);
    const kept = await client.release({ repo: "o/r", slot: 0, keep: true, base });
    assert.ok(kept !== null && kept.head !== own);
    assert.equal(git(join(r.root, cloneTree("o/r")), "log", "-1", "--format=%s|%P", kept.head).trim(), `${KEPT}|${own}`);
    await prepare(r, client, { resume: base });
    assert.equal(readFileSync(join(tree, "own.txt"), "utf8"), "own\n");
    assert.equal(readFileSync(join(tree, "new.txt"), "utf8"), "new\n");
  });
});

test("a project's release {keep, bases}: a member's own commit kept, a clean member on its base not; a bad request refused", async (t) => {
  const r = rig(t, ["o/web", "o/api"]);
  await withHelper(r, async (client) => {
    await client.projectReset({ project: "shop", slot: 1, keep: ["web", "api"] });
    for (const dir of ["web", "api"]) await prepare(r, client, { slot: 1, project: { name: "shop", dir } });
    const own = ownCommit(join(r.root, projectSlotTree("shop", 1), "web"));
    const bases = { web: r.repos["o/web"]!.base(), api: r.repos["o/api"]!.base() };
    assert.deepEqual(await client.projectRelease({ project: "shop", slot: 1, keep: true, bases }), [
      { dir: "api", kept: null },
      { dir: "web", kept: { branch: BRANCH, head: own } },
    ]);
    const raw = client as unknown as { ok(message: Record<string, unknown>, what: string): Promise<unknown> };
    await assert.rejects(raw.ok({ op: "project-release", project: "shop", slot: 1, bases }, "x"), /bases need keep/);
    await assert.rejects(raw.ok({ op: "project-release", project: "shop", slot: 1, keep: true, bases: { "../x": bases.web } }, "x"), /bases need keep/);
    await assert.rejects(raw.ok({ op: "release", repo: "o/r", slot: 0, base: bases.web }, "x"), /base goes with keep/);
    await assert.rejects(raw.ok({ op: "release", repo: "o/r", slot: 0, keep: true, base: "main" }, "x"), /base is not a commit id/);
  });
});
