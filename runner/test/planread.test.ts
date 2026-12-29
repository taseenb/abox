// A plan read from a commit in a repository as agentd reads one (`ls-tree`, then `cat-file blob`):
// a valid plan beside a file and a folder that are not the plan's, a file over 64 KiB refused before it is read, a link,
// a missing folder, a commit that is not one.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

import { readPlan } from "../src/daemon/planread.js";
import { Git } from "../src/git.js";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { TEST_AUTHOR } from "./fake-ports.js";

const GIT_ENV = {
  ...process.env, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null", GIT_TERMINAL_PROMPT: "0",
  GIT_AUTHOR_NAME: "t", GIT_AUTHOR_EMAIL: "t@example.com", GIT_COMMITTER_NAME: "t", GIT_COMMITTER_EMAIL: "t@example.com",
};
const git = (cwd: string, ...args: string[]): string => execFileSync("git", args, { cwd, encoding: "utf8", env: GIT_ENV });

/** A repository with `files` committed (a value `{ link }` is a symbolic link); returns it and the commit. */
function committed(t: TestContext, files: Record<string, string | { link: string }>): { dir: string; commit: string } {
  const dir = mkdtempSync(join(tmpdir(), "abox-planread-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  git(dir, "init", "-q", "-b", "main");
  writeFileSync(join(dir, "base.txt"), "base\n");
  for (const [path, content] of Object.entries(files)) {
    mkdirSync(dirname(join(dir, path)), { recursive: true });
    if (typeof content === "string") writeFileSync(join(dir, path), content);
    else symlinkSync(content.link, join(dir, path));
  }
  git(dir, "add", "-A");
  git(dir, "commit", "-qm", "the plan");
  return { dir, commit: git(dir, "rev-parse", "HEAD").trim() };
}

/** agentd's Git, its commands recorded. */
function recordingGit(): { git: Git; calls: string[][] } {
  const real = new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null });
  const calls: string[][] = [];
  const tryRun: Git["tryRun"] = (args, options) => {
    calls.push(args);
    return real.tryRun(args, options);
  };
  return { git: Object.assign(Object.create(real) as Git, { tryRun }), calls };
}

const DIR = "plans/7-add-a-loader";
const README = "# Add a loader\n\nBudget: $9\n";

test("a valid plan at a commit: the README and the phases read, a file and a folder that are not the plan's left alone", async (t) => {
  const repo = committed(t, {
    [`${DIR}/README.md`]: README,
    [`${DIR}/phase-1-loader.md`]: "# The loader\n- [x] read\n- [ ] parse\n",
    [`${DIR}/phase-2-tests.md`]: "# Tests\n- [ ] unit\n",
    [`${DIR}/notes.md`]: "the planner's notes\n",
    [`${DIR}/drafts/phase-9-x.md`]: "not read\n",
    "plans/8-other/README.md": "another plan\n",
  });
  const { git: g, calls } = recordingGit();
  const result = await readPlan(g, repo.dir, repo.commit, `${DIR}/`);
  assert.deepEqual(result, {
    ok: true,
    plan: {
      estimate: 9,
      phases: [
        { file: "phase-1-loader.md", n: 1, title: "The loader", done: 1, total: 2 },
        { file: "phase-2-tests.md", n: 2, title: "Tests", done: 0, total: 1 },
      ],
    },
    // the files' texts, for a phase's prompt
    files: new Map([[`README.md`, README], ["phase-1-loader.md", "# The loader\n- [x] read\n- [ ] parse\n"], ["phase-2-tests.md", "# Tests\n- [ ] unit\n"]]),
  });
  assert.equal(calls.filter((args) => args[0] === "cat-file").length, 3, "notes.md and the subfolder are never read");
});

test("a file over 64 KiB is refused from its size, before it is read", async (t) => {
  const repo = committed(t, {
    [`${DIR}/README.md`]: README,
    [`${DIR}/phase-1-big.md`]: `# Big\n- [ ] a\n${"x".repeat(64 * 1024)}`,
  });
  const { git: g, calls } = recordingGit();
  assert.deepEqual(await readPlan(g, repo.dir, repo.commit, DIR), { ok: false, why: "phase-1-big.md is larger than 64 KiB." });
  assert.equal(calls.filter((args) => args[0] === "cat-file").length, 1, "only the README was read");
});

test("a link is not a regular file; a missing folder, a missing README and a commit that is not one are refused", async (t) => {
  const linked = committed(t, { [`${DIR}/README.md`]: { link: "/etc/passwd" }, [`${DIR}/phase-1-a.md`]: "# A\n- [ ] a\n" });
  const { git: g } = recordingGit();
  assert.deepEqual(await readPlan(g, linked.dir, linked.commit, DIR), { ok: false, why: "README.md is not a regular file." });

  const none = committed(t, { "plans/other/README.md": README });
  assert.deepEqual(await readPlan(g, none.dir, none.commit, DIR), { ok: false, why: `The plan's folder ${DIR} is not in the pushed commit.` });

  const noReadme = committed(t, { [`${DIR}/phase-1-a.md`]: "# A\n- [ ] a\n" });
  assert.deepEqual(await readPlan(g, noReadme.dir, noReadme.commit, DIR), { ok: false, why: "The plan has no README.md." });

  for (const commit of ["--output=/tmp/x", "HEAD", "0".repeat(40)]) {
    assert.deepEqual(await readPlan(g, none.dir, commit, DIR), { ok: false, why: "The plan's commit could not be read." }, commit);
  }
});
