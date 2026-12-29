// Well-known caches stay out of a delivery: the helper writes its block into the clone's info/exclude at
// each prepare. An untracked cache is not exported; a tracked .pyc still is; the repository's own .gitignore applies.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { WorkspaceClient } from "../src/workspace.js";
import { CACHE_EXCLUDES, withCacheExcludes } from "../src/workspaced-exclude.js";
import { TEST_AUTHOR } from "./fake-ports.js";
import { startHelper } from "./workspace-server.js";

const ENV = {
  ...process.env,
  GIT_AUTHOR_NAME: "test", GIT_AUTHOR_EMAIL: "test@example.com", GIT_COMMITTER_NAME: "test", GIT_COMMITTER_EMAIL: "test@example.com",
  GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null",
};
const git = (cwd: string, ...args: string[]): string => execFileSync("git", args, { cwd, encoding: "utf8", env: ENV });

test("withCacheExcludes: the block is written last, once; the file's other lines are kept", () => {
  const block = ["# abox: caches kept out of a delivery (written at each prepare)", ...CACHE_EXCLUDES, "# abox: end"];
  assert.equal(withCacheExcludes(""), `${block.join("\n")}\n`);
  const own = "# git's own comment\n*.log\n";
  const once = withCacheExcludes(own);
  assert.equal(once, `# git's own comment\n*.log\n\n${block.join("\n")}\n`);
  assert.equal(withCacheExcludes(once), once, "idempotent");
  assert.equal(withCacheExcludes(`${once}build/\n`), `# git's own comment\n*.log\n\nbuild/\n\n${block.join("\n")}\n`, "a line added after it is kept");
  assert.deepEqual(CACHE_EXCLUDES, ["__pycache__/", "*.py[cod]", ".pytest_cache/", ".mypy_cache/", ".ruff_cache/", "node_modules/", ".venv/", ".DS_Store"]);
});

test("a prepare writes the clone's info/exclude: caches are not exported, a tracked .pyc is, the .gitignore applies", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-wx-"));
  try {
    const origin = join(dir, "origin.git");
    const seed = join(dir, "seed");
    const repoDir = join(dir, "repos", "o__r.git");
    const root = join(dir, "agents", "workspace");
    mkdirSync(root, { recursive: true });
    git(dir, "init", "-q", "--bare", "-b", "main", origin);
    mkdirSync(join(seed, "lib"), { recursive: true });
    git(seed, "init", "-q", "-b", "main");
    writeFileSync(join(seed, ".gitignore"), "dist/\n");
    writeFileSync(join(seed, "lib", "kept.pyc"), "tracked\n");
    git(seed, "add", "-A");
    git(seed, "commit", "-q", "-m", "initial");
    git(seed, "push", "-q", origin, "HEAD:main");
    mkdirSync(repoDir, { recursive: true });
    git(repoDir, "init", "-q", "--bare");
    git(repoDir, "fetch", "-q", origin, "+refs/heads/*:refs/remotes/origin/*");
    const base = git(repoDir, "rev-parse", "refs/remotes/origin/main").trim();
    const server = await startHelper({ root, env: ENV, spawnEntry: false });
    try {
      const client = new WorkspaceClient(server.socket);
      const agentGit = new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, "o/r");
      const prepare = () => client.prepare({ git: agentGit, repoDir, repo: "o/r", branch: "agent/issue-1", mode: "build", target: "refs/remotes/origin/main" });
      await prepare();
      const exclude = join(root, "o__r", ".git", "info", "exclude");
      writeFileSync(exclude, `${readFileSync(exclude, "utf8")}own-line\n`);
      await prepare();
      const text = readFileSync(exclude, "utf8");
      assert.equal(text.split("# abox: end").length, 2, "one block after two prepares");
      assert.match(text, /^own-line$/m, "a line of the file's own is kept");
      const tree = join(root, "o__r@0");
      const files: Array<[string, string]> = [["__pycache__/x.cpython-312.pyc", "c"], ["node_modules/m/index.js", "m"], ["dist/out.js", "d"],
        ["lib/kept.pyc", "changed\n"], ["src.py", "print(1)\n"]];
      for (const [file, body] of files) {
        mkdirSync(join(tree, file, ".."), { recursive: true });
        writeFileSync(join(tree, file), body);
      }
      const result = await client.export({ git: agentGit, repoDir, repo: "o/r", base });
      assert.ok(result);
      assert.deepEqual(git(repoDir, "diff", "--name-only", base, result.commit).trim().split("\n"), ["lib/kept.pyc", "src.py"]);
    } finally {
      await server.close();
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
