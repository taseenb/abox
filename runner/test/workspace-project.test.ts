/** The workspace helper's project slots: `project.NAME@k/DIR` is a worktree of the member's clone. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { connect, createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { WorkspaceClient, WorkspaceError } from "../src/workspace.js";
import { cloneTree, FrameReader, projectSlotTree, slotTree, validMemberDir, writeMessage, type ProjectTarget } from "../src/workspace-proto.js";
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

interface Member {
  slug: string;
  repoDir: string;
  agentGit: Git;
  base(): string;
}

interface Rig {
  root: string;
  members: Record<string, Member>;
}

function rig(t: { after: (fn: () => void) => void }): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-project-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, "agents", "workspace");
  mkdirSync(root, { recursive: true });
  const members: Record<string, Member> = {};
  for (const slug of ["o/web", "o/api"]) {
    const name = slug.replace("/", "__");
    const origin = join(dir, `${name}-origin.git`);
    const seed = join(dir, `${name}-seed`);
    const repoDir = join(dir, "repos", `${name}.git`);
    git(dir, "init", "-q", "--bare", "-b", "main", origin);
    mkdirSync(seed);
    git(seed, "init", "-q", "-b", "main");
    writeFileSync(join(seed, "README.md"), `# ${slug}\n`);
    git(seed, "add", "-A");
    git(seed, "commit", "-q", "-m", "initial");
    git(seed, "push", "-q", origin, "HEAD:main");
    mkdirSync(repoDir, { recursive: true });
    git(repoDir, "init", "-q", "--bare");
    git(repoDir, "fetch", "-q", origin, "+refs/heads/*:refs/remotes/origin/*");
    members[slug] = {
      slug,
      repoDir,
      agentGit: new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, home: null }, slug),
      base: () => git(repoDir, "rev-parse", "refs/remotes/origin/main").trim(),
    };
  }
  return { root, members };
}

async function withHelper<T>(r: Rig, run: (client: WorkspaceClient) => Promise<T>): Promise<T> {
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    return await run(new WorkspaceClient(server.socket, () => []));
  } finally {
    await server.close();
  }
}

function prepare(
  r: Rig,
  client: WorkspaceClient,
  slug: string,
  slot: number,
  branch: string,
  project?: ProjectTarget,
  extra: { commands?: string[] } = {},
): Promise<unknown> {
  const m = r.members[slug] as Member;
  return client.prepare({
    git: m.agentGit,
    repoDir: m.repoDir,
    repo: slug,
    slot,
    branch,
    mode: "build",
    target: "refs/remotes/origin/main",
    ...(project ? { project } : {}),
    ...(extra.commands ? { commands: extra.commands } : {}),
  });
}

const web = (slot = 0): string => `project.shop${slot === 0 ? "" : `@${slot}`}/web`;

test("a project prepare: each member folder is a worktree of its clone, at slot 0 and slot 1; ABOX_SLOT is 4+k", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    for (const slot of [0, 1]) {
      await client.projectReset({ project: "shop", slot, keep: ["web", "api"] });
      await prepare(r, client, "o/web", slot, `agent/web-issue-${slot}`, { name: "shop", dir: "web" }, { commands: ['printf "%s" "$ABOX_SLOT" > slot.txt'] });
      await prepare(r, client, "o/api", slot, `agent/web-issue-${slot}`, { name: "shop", dir: "api" });
      const tree = join(r.root, projectSlotTree("shop", slot));
      for (const [dir, slug] of [["web", "o/web"], ["api", "o/api"]] as const) {
        assert.ok(lstatSync(join(tree, dir, ".git")).isFile(), `${dir} is a worktree`);
        const common = git(join(tree, dir), "rev-parse", "--path-format=absolute", "--git-common-dir").trim();
        assert.equal(realpathSync(common), realpathSync(join(r.root, cloneTree(slug), ".git")));
        assert.equal(readFileSync(join(tree, dir, "README.md"), "utf8"), `# ${slug}\n`);
      }
      assert.equal(readFileSync(join(tree, "web", "slot.txt"), "utf8"), String(4 + slot));
      assert.deepEqual(readdirSync(join(tree, "scratch")), []);
      const outcome = await client.validate({ repo: "o/api", slot, project: { name: "shop", dir: "api" }, setup: [], test: ['echo "slot=$ABOX_SLOT in $(basename "$PWD")"'], deadlineMs: 30_000 });
      assert.match(outcome.results[0]?.output ?? "", new RegExp(`slot=${4 + slot} in api`));
    }
    assert.deepEqual(await client.projectSlots({ project: "shop" }), { present: [0, 1], usable: [0, 1] });
  });
});

test("project-reset empties scratch/ and removes a member dropped from keep through its clone", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await client.projectReset({ project: "shop", slot: 0, keep: ["web", "api"] });
    await prepare(r, client, "o/web", 0, "agent/web-issue-1", { name: "shop", dir: "web" });
    await prepare(r, client, "o/api", 0, "agent/web-issue-1", { name: "shop", dir: "api" });
    const tree = join(r.root, projectSlotTree("shop", 0));
    writeFileSync(join(tree, "scratch", "notes.txt"), "left\n");
    mkdirSync(join(tree, "stray"));
    await client.projectReset({ project: "shop", slot: 0, keep: ["web"] });
    assert.deepEqual(readdirSync(tree).sort(), ["scratch", "web"]);
    assert.deepEqual(readdirSync(join(tree, "scratch")), []);
    const listed = git(join(r.root, cloneTree("o/api")), "worktree", "list", "--porcelain");
    assert.equal(listed.split("\n").filter((line) => line.startsWith("worktree ")).length, 1, "api's clone forgot the worktree");
    assert.ok(existsSync(join(r.root, cloneTree("o/api"), ".git")), "api's clone stays");
  });
});

test("a member's fresh slot-0 prepare keeps its clone while a project worktree uses it", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await client.projectReset({ project: "shop", slot: 1, keep: ["web"] });
    await prepare(r, client, "o/web", 1, "agent/web-issue-2", { name: "shop", dir: "web" });
    writeFileSync(join(r.root, web(1), "work.txt"), "paid work\n");
    // the client asks fresh only after a failed try: the request is sent by hand, up to the helper's first answer
    const m = r.members["o/web"] as Member;
    const server = await startHelper({ root: r.root, env: ENV });
    try {
      const { connect } = await import("node:net");
      const socket = connect(server.socket);
      await new Promise<void>((resolve) => socket.once("connect", () => resolve()));
      socket.write(`${JSON.stringify({ op: "prepare", repo: "o/web", remote: "https://git.example.invalid/o/web.git", slot: 0, branch: "agent/issue-9", mode: "build", target: "refs/remotes/origin/main", refs: { "refs/remotes/origin/main": m.base() }, fresh: true })}\n`);
      const first = await new Promise<string>((resolve) => socket.once("data", (chunk) => resolve(String(chunk))));
      assert.match(first, /"exists":true/, "the clone is still there after a fresh slot-0 prepare");
      socket.destroy();
    } finally {
      await server.close();
    }
    assert.match(git(join(r.root, web(1)), "status", "--porcelain"), /work\.txt/, "the project's worktree and its work are intact");
  });
});

test("a project export at slot 1 and the member's own export at slot 1 do not meet", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    const m = r.members["o/web"] as Member;
    await prepare(r, client, "o/web", 1, "agent/issue-2");
    await client.projectReset({ project: "shop", slot: 1, keep: ["web"] });
    await prepare(r, client, "o/web", 1, "agent/web-issue-3", { name: "shop", dir: "web" });
    writeFileSync(join(r.root, slotTree("o/web", 1), "own.txt"), "own\n");
    writeFileSync(join(r.root, web(1), "project.txt"), "project\n");
    const base = m.base();
    const own = await client.export({ git: m.agentGit, repoDir: m.repoDir, repo: "o/web", slot: 1, base });
    const project = await client.export({ git: m.agentGit, repoDir: m.repoDir, repo: "o/web", slot: 1, base, project: { name: "shop", dir: "web" } });
    assert.ok(own && project && own.commit !== project.commit);
    assert.equal(git(m.repoDir, "rev-parse", "refs/abox/export/o__web@1").trim(), own.commit);
    assert.equal(git(m.repoDir, "rev-parse", "refs/abox/export/project.shop@1").trim(), project.commit);
    assert.deepEqual(git(m.repoDir, "diff", "--name-only", base, project.commit).trim().split("\n"), ["project.txt"]);
    const changed = await client.changes({ repo: "o/web", slot: 1, base, project: { name: "shop", dir: "web" } });
    assert.deepEqual(changed, { paths: ["project.txt"] });
    const files = await client.files({ repo: "o/web", slot: 1, base, project: { name: "shop", dir: "web" } });
    assert.deepEqual(files, { files: [{ path: "project.txt", how: "added", added: 1, removed: 0 }], more: 0 });
  });
});

test("project-release removes every member worktree, then the slot's folder; release removes one member's", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    await client.projectReset({ project: "shop", slot: 0, keep: ["web", "api"] });
    await prepare(r, client, "o/web", 0, "agent/web-issue-1", { name: "shop", dir: "web" });
    await prepare(r, client, "o/api", 0, "agent/web-issue-1", { name: "shop", dir: "api" });
    await client.release({ repo: "o/api", slot: 0, project: { name: "shop", dir: "api" } });
    assert.ok(!existsSync(join(r.root, "project.shop@0", "api")));
    assert.ok(existsSync(join(r.root, cloneTree("o/api"), ".git")), "a member's release never touches its clone");
    await client.projectRelease({ project: "shop", slot: 0 });
    assert.ok(!existsSync(join(r.root, "project.shop@0")));
    for (const slug of ["o/web", "o/api"]) {
      const listed = git(join(r.root, cloneTree(slug)), "worktree", "list", "--porcelain");
      assert.equal(listed.split("\n").filter((line) => line.startsWith("worktree ")).length, 1);
    }
    assert.deepEqual(await client.projectSlots({ project: "shop" }), { present: [], usable: [] });
    // a slot folder whose member is not a worktree is present, not usable
    mkdirSync(join(r.root, "project.shop@2", "web"), { recursive: true });
    assert.deepEqual(await client.projectSlots({ project: "shop" }), { present: [2], usable: [] });
  });
});

test("the helper refuses a bad project name, folder or keep entry, and a seed into a project", async (t) => {
  const r = rig(t);
  await withHelper(r, async (client) => {
    for (const dir of ["scratch", "SCRATCH", ".", "..", "a/b", ""]) assert.equal(validMemberDir(dir), false, dir);
    for (const dir of ["web", "o__web", "my.repo"]) assert.equal(validMemberDir(dir), true, dir);
    await assert.rejects(client.projectReset({ project: "Shop", slot: 0, keep: [] }), /no valid project/);
    await assert.rejects(client.projectReset({ project: "shop", slot: 4, keep: [] }), /no valid slot/);
    await assert.rejects(client.projectReset({ project: "shop", slot: 0, keep: ["../x"] }), /keep is not a list of folders/);
    await assert.rejects(client.projectRelease({ project: "../x", slot: 0 }), /no valid project/);
    await assert.rejects(client.projectSlots({ project: "a" }), /no valid project/);
    await assert.rejects(prepare(r, client, "o/web", 0, "agent/x", { name: "shop", dir: "scratch" }), WorkspaceError);
    await assert.rejects(client.release({ repo: "o/web", slot: 0, project: { name: "shop", dir: ".." } }), /no valid project/);
    const m = r.members["o/web"] as Member;
    await assert.rejects(
      client.prepare({ git: m.agentGit, repoDir: m.repoDir, repo: "o/web", branch: "main", mode: "seed", target: "refs/remotes/origin/main", project: { name: "shop", dir: "web" } }),
      /a seed is the clone's/,
    );
    assert.ok(!existsSync(join(r.root, "project.shop@0")));
  });
});

test("project-folders names each project with a slot's folder: never a folder of no slot, a file, a link, a slot past the last or a name no project has; a request with a field refused, a bad name in the answer too", async (t) => {
  const r = rig(t);
  const dirs = ["project.bare", "project.demo-2@1", "project.shop@0", "project.shop@1", "project.Bad_Name", "project.x", "o__web", "project.olden@2",
    "project.late@4", "project.twice@1@2", "project.Bad_Name@1", "project.word@a", "project.empty@"];
  for (const dir of dirs) mkdirSync(join(r.root, dir), { recursive: true });
  writeFileSync(join(r.root, "project.file"), "");
  symlinkSync(join(r.root, "project.shop@0"), join(r.root, "project.link@0"));
  const server = await startHelper({ root: r.root, env: ENV });
  try {
    assert.deepEqual(await new WorkspaceClient(server.socket, () => []).projectFolders(), ["demo-2", "olden", "shop"]);
    const socket = connect(server.socket);
    await new Promise<void>((resolve, reject) => socket.once("connect", resolve).once("error", reject));
    await writeMessage(socket, { op: "project-folders", project: "../x" });
    assert.match(String((await new FrameReader(socket).message()).error), /fields the listing does not take/);
    socket.destroy();
  } finally {
    await server.close();
  }
  const dir = mkdtempSync(join(tmpdir(), "abox-fake-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const fake = createServer((conn) => {
    conn.on("error", () => undefined);
    void new FrameReader(conn).message().then(() => writeMessage(conn, { names: ["shop", "../x"] }));
  });
  await new Promise<void>((resolve) => fake.listen(join(dir, "s"), resolve));
  try {
    await assert.rejects(new WorkspaceClient(join(dir, "s"), () => []).projectFolders(), /project folders agentd cannot read/);
  } finally {
    await new Promise<void>((resolve) => fake.close(() => resolve()));
  }
});
