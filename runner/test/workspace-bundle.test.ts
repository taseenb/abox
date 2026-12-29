/** What agentd's git takes from an agent's change: bounded in memory and time, and never judged from a part of it. */
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { deflateSync } from "node:zlib";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { describeChanges } from "../src/run/checks.js";
import { indexPack, largestNewBlob } from "../src/workspace-bundle.js";
import { ExportRefusedError } from "../src/workspace.js";
import { TEST_AUTHOR } from "./fake-ports.js";

const MIB = 1024 * 1024;

function scratch(t: TestContext): string {
  const dir = mkdtempSync(join(tmpdir(), "abox-bundle-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

const gitWith = (gitBin?: string): Git => new Git({ host: fakeRepoHost(), author: TEST_AUTHOR, ...(gitBin ? { gitBin } : {}) });

function program(dir: string, body: string): string {
  const file = join(dir, "git-stub");
  writeFileSync(file, `#!/bin/sh\n${body}\n`);
  chmodSync(file, 0o755);
  return file;
}

/** A pack of one 8 MiB blob of zeros and a delta that copies it `times` times. */
function deltaPack(times: number): Buffer {
  const varint = (n: number): number[] => (n < 128 ? [n] : [(n % 128) | 128, ...varint(Math.floor(n / 128))]);
  const header = (type: number, size: number): Buffer => {
    const rest = Math.floor(size / 16);
    return Buffer.from([(type << 4) | size % 16 | (rest > 0 ? 128 : 0), ...(rest > 0 ? varint(rest) : [])]);
  };
  const base = Buffer.alloc(8 * MIB);
  const id = createHash("sha1").update(`blob ${base.length}\0`).update(base).digest();
  // each copy: offset 0, three bytes of length
  const copies = Array.from({ length: times }, () => [0x80 | 0x70, 0, 0, 0x80]).flat();
  const delta = Buffer.from([...varint(base.length), ...varint(base.length * times), ...copies]);
  const count = Buffer.from([0, 0, 0, 2]);
  const pack = Buffer.concat([Buffer.from("PACK"), Buffer.from([0, 0, 0, 2]), count, header(3, base.length), deflateSync(base), header(7, delta.length), id, deflateSync(delta)]);
  return Buffer.concat([pack, createHash("sha1").update(pack).digest()]);
}

test("a pack whose object unpacks past the memory limit is refused, and a smaller one is taken", async (t) => {
  const dir = scratch(t);
  const git = gitWith();
  await git.run(["init", "-q", "--bare"], { cwd: dir });
  const file = join(dir, "pack");
  writeFileSync(file, deltaPack(2));
  assert.equal((await indexPack(git, dir, file, 0)).code, 0);
  writeFileSync(file, deltaPack(40));
  const large = await indexPack(git, dir, file, 0);
  assert.notEqual(large.code, 0);
  assert.match(large.stderr, /over limit/);
});

test("a git that does not end while it reads an export is stopped, and the export refused", async (t) => {
  const dir = scratch(t);
  const file = join(dir, "pack");
  writeFileSync(file, "x");
  await assert.rejects(indexPack(gitWith(program(dir, "exec sleep 60")), dir, file, 0, 50), (error: Error) => error instanceof ExportRefusedError && /too long/.test(error.message));
});

test("a file whose diff needs too much memory ends the check, not agentd", async (t) => {
  const dir = scratch(t);
  const git = gitWith();
  await git.run(["init", "-q", "--bare"], { cwd: dir });
  const commit = async (tree: string, ...parents: string[]): Promise<string> =>
    (await git.run(["-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, ...parents.flatMap((id) => ["-p", id]), "-m", "x"], { cwd: dir })).trim();
  const empty = (await git.run(["mktree"], { cwd: dir, input: "" })).trim();
  const blob = (await git.run(["hash-object", "-w", "--stdin"], { cwd: dir, input: "\n".repeat(24 * MIB) })).trim();
  const tree = (await git.run(["mktree"], { cwd: dir, input: `100644 blob ${blob}\tlines.txt\n` })).trim();
  const base = await commit(empty);
  await assert.rejects(describeChanges(git, dir, { base, commit: await commit(tree, base), tree }), /over limit/);
});

test("a list of files that git's output limit cut short is refused, not read in part", async () => {
  const cut = { tryRun: async (args: string[]) => ({ code: 0, stdout: "", stderr: "", timedOut: false, ...(args.includes("diff-tree") ? { truncated: true } : {}) }) } as unknown as Git;
  await assert.rejects(describeChanges(cut, "/", { base: "a", commit: "b", tree: "c" }), /too large to scan/);
  await assert.rejects(largestNewBlob(cut, "/", "a", "b"), ExportRefusedError);
});
