import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { connect, createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { ExportRefusedError, ExportTooLargeError, PrepareCommandError, WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { EXPORT_MAX_BYTES, FrameReader, LINE_MAX_BYTES, writeMessage } from "../src/workspace-proto.js";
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
  origin: string;
  repoDir: string;
  root: string;
  /** Slot 0's worktree (`o__r@0`). */
  tree: string;
  /** The clone every slot's worktree shares: never a slot. */
  clone: string;
  seed: string;
  agentGit: Git;
  base(): string;
  push(file: string, content: string, message: string, branch?: string): void;
  fetch(): void;
}

function rig(): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-wh-"));
  const origin = join(dir, "origin.git");
  const seed = join(dir, "seed");
  const repoDir = join(dir, "repos", "o__r.git");
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  git(dir, "init", "-q", "--bare", "-b", "main", origin);
  mkdirSync(seed);
  git(seed, "init", "-q", "-b", "main");
  git(seed, "remote", "add", "origin", origin);
  writeFileSync(join(seed, "README.md"), "# test\n");
  writeFileSync(join(seed, ".gitignore"), "node_modules/\n");
  git(seed, "add", "-A");
  git(seed, "commit", "-q", "-m", "initial");
  git(seed, "push", "-q", "origin", "HEAD:main");
  mkdirSync(repoDir, { recursive: true });
  git(repoDir, "init", "-q", "--bare");
  const fetch = (): void => {
    git(repoDir, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/remotes/origin/*");
  };
  fetch();
  return {
    dir,
    origin,
    repoDir,
    root,
    tree: join(root, "o__r@0"),
    clone: join(root, "o__r"),
    seed,
    agentGit: new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, "o/r"),
    base: () => git(repoDir, "rev-parse", "refs/remotes/origin/main").trim(),
    push: (file, content, message, branch = "main") => {
      git(seed, "checkout", "-q", "-B", branch, branch === "main" ? "origin/main" : "HEAD");
      writeFileSync(join(seed, file), content);
      git(seed, "add", "-A");
      git(seed, "commit", "-q", "-m", message);
      git(seed, "push", "-q", "origin", `HEAD:${branch}`);
      git(seed, "fetch", "-q", "origin");
    },
    fetch,
  };
}

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>, spawnEntry = false): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV, spawnEntry });
  try {
    return await run(new WorkspaceClient(server.socket));
  } finally {
    await server.close();
  }
}

async function prepareBuild(r: Rig, client: WorkspaceClient, branch = "agent/issue-1"): Promise<string> {
  await client.prepare({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch, mode: "build", target: "refs/remotes/origin/main" });
  return r.base();
}

test("prepare makes the agents' clone from nothing: the base, the branch, origin's URL (the request's remote) and ref", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const commit = await prepareBuild(r, client);
      assert.equal(readFileSync(join(r.tree, "README.md"), "utf8"), "# test\n");
      assert.equal(git(r.tree, "rev-parse", "HEAD").trim(), commit);
      assert.equal(git(r.tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
      assert.equal(git(r.tree, "rev-parse", "refs/remotes/origin/main").trim(), commit);
      // agentd's git asks the repo host (the fake's: https://git.example.invalid/SLUG.git) and sends it
      assert.equal(git(r.tree, "config", "remote.origin.url").trim(), "https://git.example.invalid/o/r.git");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("prepare sends only what the clone lacks, and nothing when it has the commit; a build discards the last run", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      writeFileSync(join(r.tree, "README.md"), "dirty\n");
      mkdirSync(join(r.tree, "node_modules"));
      writeFileSync(join(r.tree, "node_modules", "x"), "ignored\n");
      writeFileSync(join(r.tree, "stray.txt"), "untracked\n");
      r.push("second.txt", "two\n", "second");
      r.fetch();
      const bundles: string[][] = [];
      const spy = new Proxy(r.agentGit, {
        get(target, prop, receiver) {
          const value = Reflect.get(target, prop, receiver);
          if (prop === "run") {
            return (args: string[], opts: { cwd?: string }) => {
              if (args[0] === "bundle") bundles.push(args);
              return (value as Git["run"]).call(target, args, opts);
            };
          }
          return typeof value === "function" ? value.bind(target) : value;
        },
      });
      r.base();
      await client.prepare({ git: spy, repoDir: r.repoDir, repo: "o/r", branch: "agent/issue-2", mode: "build", target: "refs/remotes/origin/main" });
      assert.equal(bundles.length, 1);
      assert.ok(bundles[0]!.some((arg) => arg.startsWith("^")), "the second bundle names what the clone has");
      assert.equal(readFileSync(join(r.tree, "README.md"), "utf8"), "# test\n");
      assert.equal(readFileSync(join(r.tree, "second.txt"), "utf8"), "two\n");
      assert.equal(existsSync(join(r.tree, "stray.txt")), false);
      assert.equal(existsSync(join(r.tree, "node_modules")), false, "a build removes ignored output");
      await client.prepare({ git: spy, repoDir: r.repoDir, repo: "o/r", branch: "agent/issue-3", mode: "build", target: "refs/remotes/origin/main" });
      assert.equal(bundles.length, 1, "nothing is sent for a commit the clone has");
      assert.equal(git(r.tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-3");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("prepare remakes a clone whose .git is gone, a file or a link", async () => {
  for (const breakIt of [
    (tree: string) => rmSync(join(tree, ".git"), { recursive: true, force: true }),
    (tree: string) => {
      rmSync(join(tree, ".git"), { recursive: true, force: true });
      writeFileSync(join(tree, ".git"), "gitdir: /elsewhere\n");
    },
  ]) {
    const r = rig();
    try {
      await withHelper(r, async (client) => {
        await prepareBuild(r, client);
        breakIt(r.clone);
        writeFileSync(join(r.tree, "leftover.txt"), "x\n");
        const commit = await prepareBuild(r, client);
        assert.equal(git(r.tree, "rev-parse", "HEAD").trim(), commit);
        assert.equal(existsSync(join(r.tree, "leftover.txt")), false);
      });
    } finally {
      rmSync(r.dir, { recursive: true, force: true });
    }
  }
});

test("a correction keeps the PR branch's commits and the ignored build output", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      mkdirSync(join(r.tree, "node_modules"));
      writeFileSync(join(r.tree, "node_modules", "x"), "kept\n");
      r.push("feature.txt", "pr\n", "pr commit", "agent/issue-1");
      r.fetch();
      const commit = git(r.repoDir, "rev-parse", "refs/remotes/origin/agent/issue-1").trim();
      writeFileSync(join(r.tree, "stray.txt"), "untracked\n");
      await client.prepare({
        git: r.agentGit,
        repoDir: r.repoDir,
        repo: "o/r",
        branch: "agent/issue-1",
        mode: "correction",
        target: "refs/remotes/origin/agent/issue-1",
        also: ["refs/remotes/origin/main"],
      });
      assert.equal(git(r.tree, "rev-parse", "HEAD").trim(), commit);
      assert.equal(readFileSync(join(r.tree, "feature.txt"), "utf8"), "pr\n");
      assert.equal(readFileSync(join(r.tree, "node_modules", "x"), "utf8"), "kept\n");
      assert.equal(existsSync(join(r.tree, "stray.txt")), false);
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("prepare sends the tags of the prepared history, and a correction's base too", async () => {
  const r = rig();
  try {
    git(r.seed, "tag", "-a", "v1.0", "-m", "release one");
    git(r.seed, "push", "-q", "origin", "v1.0");
    git(r.repoDir, "fetch", "-q", r.origin, "+refs/tags/*:refs/tags/*");
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      assert.equal(git(r.tree, "describe", "--tags").trim(), "v1.0");
      assert.equal(git(r.tree, "rev-parse", "--abbrev-ref", "@{upstream}").trim(), "origin/main", "the branch tracks its origin ref");
      r.push("feature.txt", "pr\n", "pr commit", "agent/issue-1");
      r.push("main2.txt", "later\n", "base moved on");
      r.fetch();
      await client.prepare({
        git: r.agentGit,
        repoDir: r.repoDir,
        repo: "o/r",
        branch: "agent/issue-1",
        mode: "correction",
        target: "refs/remotes/origin/agent/issue-1",
        also: ["refs/remotes/origin/main"],
      });
      assert.equal(git(r.tree, "rev-parse", "refs/remotes/origin/main").trim(), r.base(), "the correction's origin/<base> is current");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the helper refuses refs that are not origin's or tags, and a target outside them", async () => {
  const r = rig();
  const server = await startHelper({ root: r.root, env: ENV });
  const ask = async (request: Record<string, unknown>): Promise<string> => {
    const socket = connect(server.socket);
    const chunks: Buffer[] = [];
    socket.on("data", (chunk: Buffer) => chunks.push(chunk));
    await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
    socket.write(`${JSON.stringify(request)}\n`);
    socket.setTimeout(2_000, () => socket.destroy());
    await new Promise<void>((resolve) => socket.once("close", () => resolve()));
    return Buffer.concat(chunks).toString("utf8");
  };
  try {
    const commit = r.base();
    const base = { op: "prepare", repo: "o/r", branch: "b", mode: "build", target: "refs/remotes/origin/main" };
    assert.match(await ask({ ...base, refs: { "refs/heads/main": commit, "refs/remotes/origin/main": commit } }), /neither origin's nor a tag/);
    assert.match(await ask({ ...base, refs: { "refs/remotes/origin/../../x": commit } }), /neither origin's nor a tag/);
    assert.match(await ask({ ...base, refs: { "refs/tags/v1": commit } }), /target is not one of its refs/);
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("an annotated tag made later on a commit the clone has reaches it (code review C1)", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      git(r.seed, "tag", "-a", "v2.0", "-m", "tagged later", "origin/main");
      git(r.seed, "push", "-q", "origin", "v2.0");
      git(r.repoDir, "fetch", "-q", r.origin, "+refs/tags/*:refs/tags/*");
      writeFileSync(join(r.clone, ".git", "kept-marker"), "the clone was not made again\n");
      await prepareBuild(r, client, "agent/issue-2");
      assert.equal(git(r.tree, "describe", "--tags").trim(), "v2.0");
      assert.equal(existsSync(join(r.clone, ".git", "kept-marker")), true, "the tag needed the clone made again");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("a clone the helper cannot bring up to date is made again from the whole bundle (code review C8)", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      const missing = "1".repeat(40);
      execFileSync("sh", ["-c", `echo ${missing} > .git/refs/remotes/origin/lie`], { cwd: r.clone });
      execFileSync("sh", ["-c", "rm -rf .git/objects/pack/* .git/objects/[0-9a-f][0-9a-f]"], { cwd: r.clone });
      r.push("next.txt", "next\n", "next");
      r.fetch();
      await prepareBuild(r, client, "agent/issue-2");
      assert.equal(readFileSync(join(r.tree, "next.txt"), "utf8"), "next\n");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("a bundle that cannot be written is an error, never a crash (code review C3)", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-c3-"));
  try {
    const { PassThrough } = await import("node:stream");
    const input = new PassThrough();
    const reader = new FrameReader(input);
    input.write(Buffer.alloc(1024));
    await assert.rejects(reader.bytesTo(join(dir, "no", "such", "dir", "b.bundle"), 1024), /could not write the bundle/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("a seed makes a missing clone, the clone only (no slot), and leaves an existing one alone", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const seed = { git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch: "main", mode: "seed" as const, target: "refs/remotes/origin/main" };
      assert.deepEqual(await client.prepare(seed), { prepared: true });
      assert.equal(git(r.clone, "rev-parse", "refs/remotes/origin/main").trim(), r.base());
      assert.equal(existsSync(r.tree), false, "a seed makes no slot");
      assert.equal(git(r.clone, "worktree", "list", "--porcelain").split("\n").filter((line) => line.startsWith("worktree ")).length, 1);
      writeFileSync(join(r.clone, ".git", "kept-marker"), "kept\n");
      assert.deepEqual(await client.prepare(seed), { prepared: false });
      assert.equal(readFileSync(join(r.clone, ".git", "kept-marker"), "utf8"), "kept\n");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("prepare runs the extensions' commands in the agents' tree after the checkout, in order; a seed never (it makes no tree)", async () => {
  const r = rig();
  const log = join(r.dir, "ran.txt");
  const commands = [`echo "one $(git rev-parse --abbrev-ref HEAD) $(pwd)" >> ${log}`, `echo two >> ${log}`];
  try {
    await withHelper(r, async (client) => {
      const target = "refs/remotes/origin/main";
      await client.prepare({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch: "main", mode: "seed", target, commands });
      await client.prepare({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch: "main", mode: "seed", target, commands });
      await client.prepare({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch: "agent/issue-1", mode: "build", target, commands });
      const tree = realpathSync(r.tree);
      assert.equal(readFileSync(log, "utf8"), `one agent/issue-1 ${tree}\ntwo\n`);
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("by default a prepare runs the installed extensions' commands, read from the runtime summary at each prepare", async (t) => {
  const r = rig();
  const log = join(r.dir, "ran.txt");
  const summary = join(r.dir, "extensions.json");
  writeFileSync(
    summary,
    JSON.stringify({
      extensions: {
        mise: { version: "1.0.0", options: {}, prepare: [`echo mise >> ${log}`] },
        docker: { version: "1.0.0", options: {} },
        aaa: { version: "1.0.0", options: {}, prepare: [`echo first >> ${log}`, 7, ""] },
      },
    }),
  );
  const saved = process.env.ABOX_EXTENSIONS;
  process.env.ABOX_EXTENSIONS = summary;
  t.after(() => {
    if (saved === undefined) delete process.env.ABOX_EXTENSIONS;
    else process.env.ABOX_EXTENSIONS = saved;
    rmSync(r.dir, { recursive: true, force: true });
  });
  await withHelper(r, async (client) => {
    await prepareBuild(r, client);
    assert.equal(readFileSync(log, "utf8"), "first\nmise\n");
    rmSync(summary);
    await prepareBuild(r, client, "agent/issue-2");
    assert.equal(readFileSync(log, "utf8"), "first\nmise\n");
  });
});

test("a failing prepare command fails the prepare with its output, once: the clone is not made again", async () => {
  const r = rig();
  const count = join(r.dir, "count.txt");
  try {
    await withHelper(r, async (client) => {
      const prepare = client.prepare({
        git: r.agentGit,
        repoDir: r.repoDir,
        repo: "o/r",
        branch: "agent/issue-1",
        mode: "build",
        target: "refs/remotes/origin/main",
        commands: [`echo x >> ${count}; echo installing; echo "no such tool" >&2; exit 4`, "touch never.txt"],
      });
      await assert.rejects(prepare, (error: Error) => {
        assert.ok(error instanceof PrepareCommandError, String(error));
        assert.match(error.message, /^the prepare command `echo x .*` failed \(exit 4\): installing no such tool$/);
        return true;
      });
      assert.equal(readFileSync(count, "utf8"), "x\n");
      assert.equal(existsSync(join(r.tree, "never.txt")), false);
      assert.equal(git(r.tree, "rev-parse", "--abbrev-ref", "HEAD").trim(), "agent/issue-1");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the helper refuses prepare commands that are not a list of strings", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const bad = { git: r.agentGit, repoDir: r.repoDir, repo: "o/r", branch: "main", mode: "build" as const, target: "refs/remotes/origin/main" };
      await assert.rejects(client.prepare({ ...bad, commands: [1 as unknown as string] }), /the request's prepare commands is not a list of commands/);
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the commands keep the unit's PATH in their login shell (Debian's /etc/profile sets PATH outright)", async () => {
  const r = rig();
  const bin = join(r.dir, "tools");
  mkdirSync(bin);
  writeFileSync(join(bin, "abox-test-tool"), "#!/bin/sh\necho found\n", { mode: 0o755 });
  const server = await startHelper({ root: r.root, env: { ...ENV, PATH: `${bin}:${process.env.PATH ?? "/usr/bin:/bin"}` } });
  try {
    const client = new WorkspaceClient(server.socket);
    await client.prepare({
      git: r.agentGit,
      repoDir: r.repoDir,
      repo: "o/r",
      branch: "agent/issue-1",
      mode: "build",
      target: "refs/remotes/origin/main",
      commands: ["abox-test-tool > tool.txt"],
    });
    assert.equal(readFileSync(join(r.tree, "tool.txt"), "utf8"), "found\n");
    const outcome = await client.validate({ repo: "o/r", setup: ["abox-test-tool"], test: [], deadlineMs: 60_000 });
    assert.deepEqual(outcome.results.map((line) => [line.code, line.output]), [[0, "found"]]);
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("export: nothing when the tree is the prepared one; one commit on it otherwise, the agents' commits folded in", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const base = await prepareBuild(r, client);
      assert.equal(await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base }), null);
      writeFileSync(join(r.tree, "a.txt"), "first\n");
      git(r.tree, "add", "-A");
      git(r.tree, "commit", "-q", "-m", "an agent committed despite the rules");
      writeFileSync(join(r.tree, "b.txt"), "second\n");
      const result = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base });
      assert.ok(result);
      assert.equal(git(r.repoDir, "rev-parse", "refs/abox/export/o__r@0").trim(), result.commit);
      assert.equal(git(r.repoDir, "rev-list", "--parents", "-n", "1", result.commit).trim(), `${result.commit} ${base}`);
      assert.deepEqual(git(r.repoDir, "diff", "--name-only", base, result.commit).trim().split("\n"), ["a.txt", "b.txt"]);
      assert.equal(git(r.repoDir, "show", `${result.commit}:b.txt`), "second\n");
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("export.only: only those paths' changes are exported; a stray file is left in the tree; bad paths are refused", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const base = await prepareBuild(r, client);
      assert.equal(await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, only: ["plans/7-x"] }), null);
      mkdirSync(join(r.tree, "plans", "7-x"), { recursive: true });
      writeFileSync(join(r.tree, "plans", "7-x", "README.md"), "# Plan\n");
      writeFileSync(join(r.tree, "stray.txt"), "not the plan's\n");
      git(r.tree, "add", "stray.txt");
      const result = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, only: ["plans/7-x"] });
      assert.ok(result);
      assert.deepEqual(git(r.repoDir, "diff", "--name-only", base, result.commit).trim().split("\n"), ["plans/7-x/README.md"]);
      assert.equal(readFileSync(join(r.tree, "stray.txt"), "utf8"), "not the plan's\n");
      // at most eight paths; a glob's characters are refused (the paths reach git as `:(literal)PATH`: a second guard)
      const eight = ["plans/7-x", ...Array.from({ length: 7 }, (_, n) => `plans/other-${n}`)];
      const bad = [["../x"], ["/etc"], [":(glob)*"], ["a/.git/b"], [], [...eight, "plans/one-more"], ["plans/*"], ["plans/7-?"], ["plans/[7]"]];
      for (const only of bad) {
        await assert.rejects(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, only }), /not valid/, only.join(" "));
      }
      await assert.doesNotReject(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, only: eight }));
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("export.drop: the folder leaves the change (tracked and untracked files), out of the tree; bad paths are refused", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const base = await prepareBuild(r, client);
      mkdirSync(join(r.tree, "plans", "7-x"), { recursive: true });
      writeFileSync(join(r.tree, "plans", "7-x", "README.md"), "# Plan\n");
      git(r.tree, "add", "-A");
      git(r.tree, "commit", "-q", "-m", "the plan, committed in the tree");
      writeFileSync(join(r.tree, "plans", "7-x", "phase-1-a.md"), "# A\n\n- [x] code\n");
      writeFileSync(join(r.tree, "code.txt"), "the phase's code\n");
      const result = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, drop: ["plans/7-x"] });
      assert.ok(result);
      assert.deepEqual(git(r.repoDir, "diff", "--name-only", base, result.commit).trim().split("\n"), ["code.txt"]);
      assert.equal(existsSync(join(r.tree, "plans", "7-x")), false, "the folder is gone from the tree");
      for (const drop of [["../x"], ["/etc"], [":(glob)*"], ["a/.git/b"], []]) {
        await assert.rejects(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base, drop }), /not valid/);
      }
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("export of a base the clone does not hold, or of a missing clone, is the helper's error", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await assert.rejects(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base: "0".repeat(40) }), (error: Error) => {
        assert.ok(error instanceof WorkspaceError);
        assert.match(error.message, /the working tree is missing/);
        return true;
      });
      await prepareBuild(r, client);
      await assert.rejects(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base: "1".repeat(40) }), /does not hold the prepared commit/);
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("validate: setup then tests, stopping at the first failure, in the agents' tree, without a credential", async () => {
  const r = rig();
  // token-shaped values built here: no credential-shaped literal in the repository
  const server = await startHelper({ root: r.root, env: { ...ENV, GH_TOKEN: `${"gh" + "p_"}${"0".repeat(36)}` } });
  try {
    const client = new WorkspaceClient(server.socket);
    await prepareBuild(r, client);
    const outcome = await client.validate({
      repo: "o/r",
      setup: ['test -f README.md && echo setup-ok', 'test -z "${GH_TOKEN:-}" && test -z "${CREDENTIALS_DIRECTORY:-}"'],
      test: ["echo out; echo err >&2; exit 3", "echo never"],
      deadlineMs: 60_000,
    });
    assert.equal(outcome.timeout, null);
    assert.deepEqual(
      outcome.results.map((line) => [line.kind, line.code]),
      [
        ["setup", 0],
        ["setup", 0],
        ["tests", 3],
      ],
    );
    assert.equal(outcome.results[0]!.output, "setup-ok");
    assert.equal(outcome.results[2]!.output, "out\n\nerr");
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("validate: the repository's environment reaches the commands; a reserved name or a broken value does not", async () => {
  const r = rig();
  const logs: string[] = [];
  const server = await startHelper({ root: r.root, env: ENV, log: (text) => logs.push(text) });
  try {
    const client = new WorkspaceClient(server.socket);
    await prepareBuild(r, client);
    const outcome = await client.validate({
      repo: "o/r",
      setup: [],
      test: [
        'test "$APP_MODE" = staging-sandbox && test "$HTTPS_PROXY" = http://127.0.0.1:49382 && test "$PATH" != /evil && ' +
          'test -z "${GH_TOKEN:-}" && test -z "${MULTI:-}" && echo env-ok',
      ],
      deadlineMs: 60_000,
      env: { APP_MODE: "staging-sandbox", HTTPS_PROXY: "http://127.0.0.1:49382", PATH: "/evil", GH_TOKEN: "x", MULTI: "a\nb" },
    });
    assert.deepEqual(
      outcome.results.map((line) => [line.code, line.output]),
      [[0, "env-ok"]],
    );
    assert.ok(logs.some((line) => /left out of o\/r's environment: PATH, GH_TOKEN, MULTI/.test(line)), logs.join("\n"));
    assert.ok(!logs.join("\n").includes("staging-sandbox"), "a value is never logged");
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("a prepare's remote is an https:// URL with no user or password; a local one only under the test setting", async () => {
  const r = rig();
  const plain = await startHelper({ root: r.root, env: ENV });
  const testing = await startHelper({ root: r.root, env: ENV, localRemotes: true });
  const ask = async (socketPath: string, request: Record<string, unknown>): Promise<string> => {
    const socket = connect(socketPath);
    await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
    await writeMessage(socket, request);
    const answer = await new FrameReader(socket).message();
    socket.destroy();
    return String(answer.error);
  };
  try {
    const commit = r.base();
    const base = { op: "prepare", repo: "o/r", branch: "b", mode: "build", target: "refs/remotes/origin/main", refs: { "refs/remotes/origin/main": commit } };
    const bad = [
      "ftp://example.com/o/r.git",
      "https://user:secret@example.com/o/r.git",
      "https://token@example.com/o/r.git",
      "https://example.com/o/r.git\n[core]",
      "https://example.com/o/\u0007r.git",
      "https://example.com/o r.git",
      "ext::sh -c touch% /tmp/pwned",
      "git@example.com:o/r.git",
    ];
    for (const remote of bad) {
      assert.match(await ask(plain.socket, { ...base, remote }), /^the request's remote is not an https:\/\/ URL without a user or password$/, String(remote));
      assert.match(await ask(testing.socket, { ...base, remote }), /^the request's remote is neither an https:\/\/ URL without a user or password nor a local repository$/, String(remote));
    }
    for (const remote of ["/srv/git/o/r.git", "file:///srv/git/o/r.git", "http://127.0.0.1:8080/o/r.git", "http://example.com/o/r.git"]) {
      assert.match(await ask(plain.socket, { ...base, remote }), /remote is not an https:\/\/ URL/, `${remote} without the test setting`);
    }
    assert.match(await ask(plain.socket, base), /^the request has no remote$/);
    assert.match(await ask(plain.socket, { ...base, remote: 42 }), /^the request has no remote$/);
    assert.equal(existsSync(r.tree), false, "a refused request made a clone");
    // under the test setting the remote may be the local repository agentd's git uses (ABOX_AGENTD_GIT_REMOTE)
    const local = new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, testRemote: { url: () => r.origin, protocols: ["file"] } }, "o/r");
    await new WorkspaceClient(testing.socket, () => []).prepare({ git: local, repoDir: r.repoDir, repo: "o/r", branch: "b", mode: "build", target: "refs/remotes/origin/main" });
    assert.equal(git(r.tree, "config", "remote.origin.url").trim(), r.origin);
  } finally {
    await plain.close();
    await testing.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("validate: a request whose env is not an object of strings is refused", async () => {
  const r = rig();
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    await prepareBuild(r, new WorkspaceClient(server.socket));
    for (const env of [["A=1"], { A: 1 }, "A=1"]) {
      const socket = connect(server.socket);
      await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
      await writeMessage(socket, { op: "validate", repo: "o/r", setup: [], test: ["true"], deadline_ms: 60_000, env });
      const answer = await new FrameReader(socket).message();
      socket.destroy();
      assert.match(String(answer.error), /env is not an object/);
    }
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("validate: the deadline stops a command and the ones after it", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      await prepareBuild(r, client);
      const outcome = await client.validate({ repo: "o/r", setup: ["sleep 5"], test: ["echo never"], deadlineMs: 300 });
      assert.equal(outcome.results.length, 1);
      assert.equal(outcome.results[0]!.timedOut, true);
      const late = await client.validate({ repo: "o/r", setup: [], test: ["echo never"], deadlineMs: 0 });
      assert.deepEqual(late, { results: [], timeout: "tests" });
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("validate: agentd going away ends the command", async () => {
  const r = rig();
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    await prepareBuild(r, new WorkspaceClient(server.socket));
    const marker = join(r.dir, "late-marker");
    const socket = connect(server.socket);
    await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
    await writeMessage(socket, { op: "validate", repo: "o/r", setup: [`sleep 2; touch ${marker}`], test: [], deadline_ms: 60_000 });
    await new Promise((resolve) => setTimeout(resolve, 300));
    socket.destroy();
    await new Promise((resolve) => setTimeout(resolve, 3_000));
    assert.equal(existsSync(marker), false, "the command was killed when agentd left");
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

async function fakeHelper(answer: (socket: import("node:net").Socket) => Promise<void>): Promise<{ socket: string; close(): Promise<void> }> {
  const dir = mkdtempSync(join(tmpdir(), "abox-fake-"));
  const path = join(dir, "s");
  const server = createServer((conn) => {
    conn.on("error", () => undefined);
    const reader = new FrameReader(conn);
    void reader.message().then(() => answer(conn)).catch(() => conn.destroy());
  });
  await new Promise<void>((resolve) => server.listen(path, resolve));
  return {
    socket: path,
    close: async () => {
      await new Promise<void>((resolve) => server.close(() => resolve()));
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

function bundleAnswer(file: string, commit: string) {
  return async (socket: import("node:net").Socket): Promise<void> => {
    const bytes = readFileSync(file);
    await writeMessage(socket, { bundle: bytes.length });
    socket.write(bytes);
    await writeMessage(socket, { ok: true, commit });
  };
}

test("an export is refused when its parent is not the prepared commit, when it carries another ref, or when fsck refuses it", async () => {
  const r = rig();
  try {
    const base = await withHelper(r, (client) => prepareBuild(r, client));
    writeFileSync(join(r.tree, "x.txt"), "1\n");
    git(r.tree, "add", "-A");
    git(r.tree, "commit", "-q", "-m", "one");
    writeFileSync(join(r.tree, "x.txt"), "2\n");
    git(r.tree, "add", "-A");
    git(r.tree, "commit", "-q", "-m", "two");
    const two = git(r.tree, "rev-parse", "HEAD").trim();
    git(r.tree, "update-ref", "refs/abox/export/o__r@0", two);
    const wrongParent = join(r.dir, "wrong-parent.bundle");
    git(r.tree, "bundle", "create", "-q", wrongParent, "refs/abox/export/o__r@0", `^${base}`);
    git(r.tree, "update-ref", "refs/heads/extra", two);
    const extraRef = join(r.dir, "extra-ref.bundle");
    git(r.tree, "bundle", "create", "-q", extraRef, "refs/abox/export/o__r@0", "refs/heads/extra", `^${base}`);
    // a tree with a `.git` entry: fsck's hasDotgit
    const blob = execFileSync("git", ["hash-object", "-w", "--stdin"], { cwd: r.tree, input: "[core]\n", env: ENV, encoding: "utf8" }).trim();
    const inner = execFileSync("git", ["mktree"], { cwd: r.tree, input: `100644 blob ${blob}\tconfig\n`, env: ENV, encoding: "utf8" }).trim();
    const evil = execFileSync("git", ["hash-object", "-t", "tree", "-w", "--literally", "--stdin"], {
      cwd: r.tree,
      input: Buffer.concat([Buffer.from("40000 .git\0"), Buffer.from(inner, "hex")]),
      env: ENV,
      encoding: "utf8",
    }).trim();
    const evilCommit = git(r.tree, "commit-tree", evil, "-p", base, "-m", "evil").trim();
    git(r.tree, "update-ref", "refs/abox/export/o__r@0", evilCommit);
    const fsckBad = join(r.dir, "fsck.bundle");
    git(r.tree, "bundle", "create", "-q", fsckBad, "refs/abox/export/o__r@0", `^${base}`);

    for (const [file, commit, want] of [
      [wrongParent, two, /not one commit on the prepared one/],
      [extraRef, two, /not one commit under refs\/abox\/export/],
      [fsckBad, evilCommit, /git refused the export/],
    ] as const) {
      const fake = await fakeHelper(bundleAnswer(file, commit));
      try {
        await assert.rejects(new WorkspaceClient(fake.socket).export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base }), (error: Error) => {
          assert.ok(error instanceof ExportRefusedError, `${error.name}: ${error.message}`);
          assert.match(error.message, want);
          return true;
        });
      } finally {
        await fake.close();
      }
    }
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("an export with a file over 100 MiB is refused", async () => {
  const r = rig();
  try {
    await withHelper(r, async (client) => {
      const base = await prepareBuild(r, client);
      // compresses to almost nothing: the bundle is small, the file is not
      writeFileSync(join(r.tree, "big.bin"), Buffer.alloc(101 * 1024 * 1024));
      await assert.rejects(client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base }), (error: Error) => {
        assert.ok(error instanceof ExportRefusedError);
        assert.match(error.message, /a file larger than abox takes \(100 MiB\)/);
        return true;
      });
    });
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the helper's error text reaches agentd cleaned and capped", async () => {
  const r = rig();
  const fake = await fakeHelper(async (socket) => {
    await writeMessage(socket, { error: `line one\n\u001b[31mred${"x".repeat(5000)}` });
  });
  try {
    await assert.rejects(new WorkspaceClient(fake.socket).export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base: r.base() }), (error: Error) => {
      assert.ok(error instanceof WorkspaceError);
      assert.doesNotMatch(error.message, /[\u0000-\u001f]/);
      assert.ok(error.message.length < 1100, String(error.message.length));
      return true;
    });
  } finally {
    await fake.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("an export larger than agentd takes is refused before a byte of it is read", async () => {
  const r = rig();
  const fake = await fakeHelper(async (socket) => {
    await writeMessage(socket, { bundle: EXPORT_MAX_BYTES + 1 });
  });
  try {
    await assert.rejects(
      new WorkspaceClient(fake.socket).export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base: r.base() }),
      (error: Error) => error instanceof ExportTooLargeError,
    );
  } finally {
    await fake.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the helper refuses a malformed request, an over-long line and a bundle cut short, and stays well", async () => {
  const r = rig();
  const server = await startHelper({ root: r.root, env: ENV });
  const exchange = async (bytes: string | Buffer, closeAfter = false): Promise<string> => {
    const socket = connect(server.socket);
    const chunks: Buffer[] = [];
    socket.on("data", (chunk: Buffer) => chunks.push(chunk));
    await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
    socket.write(bytes);
    if (closeAfter) setTimeout(() => socket.end(), 200);
    await new Promise<void>((resolve) => socket.once("close", () => resolve()));
    return Buffer.concat(chunks).toString("utf8");
  };
  try {
    assert.match(await exchange('{"op":"nope"}\n'), /"error":"an unknown operation"/);
    assert.match(await exchange('{"op":"export","repo":"../etc","base":"' + "a".repeat(40) + '"}\n'), /no valid repository/);
    assert.match(await exchange("x".repeat(LINE_MAX_BYTES + 10)), /longer than/);
    const commit = r.base();
    const cut = await exchange(
      `${JSON.stringify({ op: "prepare", repo: "o/r", remote: "https://git.example.invalid/o/r.git", branch: "b", mode: "build", target: "refs/remotes/origin/main", refs: { "refs/remotes/origin/main": commit } })}\n{"bundle":100}\nshort`,
      true,
    );
    assert.match(cut, /"have":\[\]/);
    await prepareBuild(r, new WorkspaceClient(server.socket));
  } finally {
    await server.close();
    rmSync(r.dir, { recursive: true, force: true });
  }
});

test("the real entry, started per connection with the connection as its standard input and output", async () => {
  const r = rig();
  try {
    await withHelper(
      r,
      async (client) => {
        const base = await prepareBuild(r, client);
        writeFileSync(join(r.tree, "c.txt"), "spawned\n");
        const result = await client.export({ git: r.agentGit, repoDir: r.repoDir, repo: "o/r", base });
        assert.ok(result);
        const outcome = await client.validate({ repo: "o/r", setup: [], test: ["cat c.txt"], deadlineMs: 30_000 });
        assert.equal(outcome.results[0]!.output, "spawned");
      },
      true,
    );
  } finally {
    rmSync(r.dir, { recursive: true, force: true });
  }
});
