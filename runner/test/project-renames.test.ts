/**
 * A project's rename: the thread records follow the renames file, so a later comment on a thread of the
 * project finds it under its new name.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import type { Deps } from "../src/daemon/deps.js";
import { followRenames, readProjectRenames, type ProjectRename } from "../src/daemon/renames.js";
import { threadUnitOf } from "../src/daemon/thread-unit.js";
import type { ThreadRecord } from "../src/state.js";

const repo = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 30, enabled: true, max_parallel_runs: 1 });
const STORE: ProjectConfig = { name: "store", repos: ["acme/web", "acme/api"], max_parallel_runs: 1, timeout_min: 60 };
const AT = { source: "github", thread: "acme/web#7" };

function deps(threads: Record<string, ThreadRecord>, renames: ProjectRename[]) {
  const config = { repos: [repo("acme/web"), repo("acme/api")], projects: [STORE] } as unknown as AgentdConfig;
  let saves = 0;
  const logs: Array<Record<string, unknown>> = [];
  const d = {
    config,
    state: { data: { threads }, save: () => void (saves += 1) },
    projectRenames: () => renames,
    log: (event: Record<string, unknown>) => void logs.push(event),
  } as unknown as Deps;
  return { d, saves: () => saves, logs };
}

const followedThread = (project: string): ThreadRecord => ({ rounds: 1, repo: "acme/web", project }) as unknown as ThreadRecord;

test("a thread of a renamed project names it anew, and its later comment finds the project", () => {
  const threads = { "github:acme/web#7": followedThread("shop"), "github:acme/web#8": followedThread("store") };
  const { d, saves } = deps(threads, [{ from: "shop", to: "shop2" }, { from: "shop2", to: "store" }]);
  // before: the project is gone for the thread
  assert.deepEqual(threadUnitOf(d, AT, "acme/web"), { kind: "gone", project: "shop" });
  followRenames(d);
  assert.equal(threads["github:acme/web#7"].project, "store");
  assert.equal(threads["github:acme/web#8"].project, "store");
  assert.equal(saves(), 1);
  assert.deepEqual(threadUnitOf(d, AT, "acme/web"), { kind: "project", start: { name: "store", folder: "web" } });
});

test("a rename of a name still configured, or to a name not configured, is not followed", () => {
  const threads = { "github:acme/web#7": followedThread("store"), "github:acme/web#9": followedThread("old") };
  const { d, saves } = deps(threads, [{ from: "store", to: "elsewhere" }, { from: "old", to: "missing" }]);
  followRenames(d);
  assert.equal(threads["github:acme/web#7"].project, "store");
  assert.equal(threads["github:acme/web#9"].project, "old");
  assert.equal(saves(), 0);
});

test("the renames file: absent or not JSON reads as none; a line not a rename is skipped", () => {
  const dir = mkdtempSync(join(tmpdir(), "renames-"));
  assert.deepEqual(readProjectRenames(join(dir, "absent.json")), []);
  const bad = join(dir, "bad.json");
  writeFileSync(bad, "{");
  assert.deepEqual(readProjectRenames(bad), []);
  const good = join(dir, "good.json");
  writeFileSync(good, JSON.stringify({ renames: [{ from: "shop", to: "store", at: "2026-12-07T00:00:00Z" }, { from: 1 }, "x"] }));
  assert.deepEqual(readProjectRenames(good), [{ from: "shop", to: "store" }]);
});
