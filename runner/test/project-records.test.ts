/**
 * A project task's records (`changes` per member, the only copy), the thread's lookups by a member's branch or change,
 * and the prefixed branch. The GitHub extension's reading of that branch (a change's thread, a pull request's context)
 * is its own test: extensions/github/test/poll-context.test.ts.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Deps } from "../src/daemon/deps.js";
import { followed, followedThreads, noteClaim, noteChange, noteMemberChange, originOf, threadOfChange } from "../src/daemon/threads.js";
import { branchFor } from "../src/run/branch.js";
import { StateStore, emptyState, type ActiveRun, type ThreadRecord } from "../src/state.js";
import { changesOf, putChange, validChanges, type ChangeHolder } from "../src/state-changes.js";

function deps(): Deps {
  return { state: { data: emptyState() } } as unknown as Deps;
}

const AT = { source: "github", thread: "acme/web#3", repo: "acme/web", project: "shop" };
const BRANCH = "agent/web-issue-3-add-a-cart";

function run(overrides: Partial<ActiveRun> = {}): ActiveRun {
  return {
    run_id: "run-1", source: "github", thread: "acme/web#3", repo: "acme/web", number: 3, title: "Add a cart", phase: "building",
    session_id: "ses_1", branch: BRANCH, base: "main", change: null, started_at: "2026-12-01T10:00:00.000Z",
    timeout_at: "2026-12-01T11:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null,
    triage_rounds: 1, correction: false, verdict: null, resume_sent: false, wake_at: null, ...overrides,
  };
}

test("changesOf reads a one-repository record as a list of one, a project's as its changes", () => {
  assert.deepEqual(changesOf({ repo: "o/r", branch: "agent/issue-1-x", change: "o/r#2" }), [{ repo: "o/r", branch: "agent/issue-1-x", change: "o/r#2" }]);
  assert.deepEqual(changesOf({ repo: "o/r", branch: "agent/issue-1-x" }), [{ repo: "o/r", branch: "agent/issue-1-x" }]);
  assert.deepEqual(changesOf(run({ repo: "o/r", branch: "b", change: null })), [{ repo: "o/r", branch: "b" }]);
  assert.deepEqual(changesOf({ repo: "o/r" }), []);
  assert.deepEqual(changesOf({ branch: "b" }), []);
  const changes = [{ repo: "a/x", branch: "b" }, { repo: "a/y", branch: "b", change: "a/y#4" }];
  assert.deepEqual(changesOf({ repo: "a/x", branch: "b", changes }), changes);
});

test("putChange upserts by repository", () => {
  const held: ChangeHolder = {};
  putChange(held, { repo: "acme/web", branch: BRANCH });
  putChange(held, { repo: "acme/api", branch: BRANCH });
  assert.deepEqual(held.changes, [{ repo: "acme/web", branch: BRANCH }, { repo: "acme/api", branch: BRANCH }]);
  putChange(held, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" });
  putChange(held, { repo: "acme/web", branch: BRANCH, change: "acme/web#8" });
  assert.deepEqual(held.changes, [
    { repo: "acme/web", branch: BRANCH, change: "acme/web#8" },
    { repo: "acme/api", branch: BRANCH, change: "acme/api#9" },
  ]);
  // noted again on the same branch, the change stays; on a new branch it goes
  putChange(held, { repo: "acme/api", branch: BRANCH });
  assert.equal(held.changes?.[1]?.change, "acme/api#9");
  putChange(held, { repo: "acme/api", branch: "agent/web-issue-3-other" });
  assert.deepEqual(held.changes?.[1], { repo: "acme/api", branch: "agent/web-issue-3-other" });
});

test("validChanges drops malformed entries and a field that is not a list", () => {
  assert.equal(validChanges(undefined), undefined);
  assert.equal(validChanges({ repo: "a/x" }), undefined);
  assert.deepEqual(
    validChanges([{ repo: "a/x", branch: "b", extra: 1 }, { repo: "a/y" }, { repo: "", branch: "b" }, { repo: "a/z", branch: "b", change: 4 }, "x", null]),
    [{ repo: "a/x", branch: "b" }],
  );
});

test("state.json: a project thread holds its changes only, a run its own fields; malformed changes and project are dropped on load", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-project-records-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const d = deps();
  noteClaim(d, AT, 1, BRANCH);
  noteMemberChange(d, AT, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" });
  noteMemberChange(d, AT, { repo: "acme/web", branch: BRANCH, change: "acme/web#8" });
  d.state.data.runs.push(run({ project: "shop" }));
  const file = join(dir, "state.json");
  new StateStore(file).save(d.state.data);

  const loaded = new StateStore(file).load();
  const record = loaded.threads["github:acme/web#3"]!;
  assert.equal(record.repo, "acme/web");
  assert.equal("branch" in record, false);
  assert.equal("change" in record, false);
  assert.equal(record.project, "shop");
  assert.deepEqual(record.changes, [
    { repo: "acme/web", branch: BRANCH, change: "acme/web#8" },
    { repo: "acme/api", branch: BRANCH, change: "acme/api#9" },
  ]);
  const loadedRun = loaded.runs[0]!;
  assert.equal(loadedRun.repo, "acme/web");
  assert.equal(loadedRun.branch, BRANCH);
  assert.equal(loadedRun.change, null);
  assert.equal(loadedRun.project, "shop");

  const raw = JSON.parse(readFileSync(file, "utf8"));
  raw.threads["github:acme/web#3"].project = 7;
  raw.threads["github:acme/web#3"].changes = [{ repo: "acme/api" }, { repo: "acme/web", branch: BRANCH }];
  writeFileSync(file, JSON.stringify(raw));
  const lenient = new StateStore(file).load();
  assert.equal(lenient.threads["github:acme/web#3"]?.project, undefined);
  assert.deepEqual(lenient.threads["github:acme/web#3"]?.changes, [{ repo: "acme/web", branch: BRANCH }]);
});

test("the one claim note and a change note write the one shape, a plain thread's and a project's", () => {
  const d = deps();
  const plain = { source: "github", thread: "acme/web#7", repo: "acme/web" };
  noteClaim(d, plain, 1, "agent/issue-7-x");
  assert.deepEqual(d.state.data.threads["github:acme/web#7"], { state: "idle", rounds: 1, repo: "acme/web", unit: { name: "acme/web", layout: "flat" }, changes: [{ repo: "acme/web", branch: "agent/issue-7-x" }] });
  noteChange(d, plain, "acme/web#70", "agent/issue-7-x");
  noteClaim(d, AT, 1, BRANCH);
  assert.deepEqual(d.state.data.threads["github:acme/web#3"], { state: "idle", rounds: 1, repo: "acme/web", project: "shop", unit: { name: "shop", layout: "nested" }, changes: [{ repo: "acme/web", branch: BRANCH }] });
  noteMemberChange(d, AT, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" });
  assert.deepEqual(d.state.data.threads["github:acme/web#3"]?.changes, [{ repo: "acme/web", branch: BRANCH }, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" }]);
  // the plain thread's change: found by its id and by its branch, the next claim forgets it
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/web#70", head: "x" }), { source: "github", thread: "acme/web#7" });
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/web#71", head: "agent/issue-7-x", repo: "Acme/Web" }), { source: "github", thread: "acme/web#7" });
  assert.equal(threadOfChange(d, "github", { id: "acme/api#71", head: "agent/issue-7-x", repo: "acme/api" }), null);
  noteClaim(d, plain, 2, "agent/issue-7-x");
  assert.deepEqual(d.state.data.threads["github:acme/web#7"]?.changes, [{ repo: "acme/web", branch: "agent/issue-7-x" }]);
});

test("a one-repository thread's record has the one shape: no project, its repository's one entry in changes", () => {
  const d = deps();
  const plain = { source: "github", thread: "acme/web#4", repo: "acme/web" };
  noteClaim(d, plain, 1, "agent/issue-4-x");
  noteChange(d, plain, "acme/web#5", "agent/issue-4-x");
  const record: ThreadRecord | undefined = d.state.data.threads["github:acme/web#4"];
  assert.deepEqual(record, { state: "idle", rounds: 1, repo: "acme/web", unit: { name: "acme/web", layout: "flat" }, changes: [{ repo: "acme/web", branch: "agent/issue-4-x", change: "acme/web#5" }] });
});

test("a project's thread whose rounds went back to 0 is followed while a member's change is open", () => {
  const d = deps();
  noteClaim(d, AT, 1, BRANCH);
  const record = d.state.data.threads["github:acme/web#3"]!;
  record.rounds = 0;
  assert.equal(followed(record), false);
  // a change of its own open: no top-level `change` on a project record, its `changes` decide
  noteMemberChange(d, AT, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" });
  assert.equal("change" in record, false);
  assert.equal(followed(record), true);
  record.changes = record.changes!.map((member) => ({ ...member, ended: { state: "merged" as const, at: "2026-12-06T00:00:00Z" } }));
  assert.equal(followed(record), false);
});

test("a project's thread is followed in each member it recorded, and a member's change maps to it", () => {
  const d = deps();
  noteClaim(d, { source: "github", thread: "acme/web#1", repo: "acme/web" }, 1, "agent/issue-1-x");
  noteClaim(d, AT, 1, BRANCH);
  noteMemberChange(d, AT, { repo: "acme/api", branch: BRANCH, change: "acme/api#9" });
  noteMemberChange(d, AT, { repo: "acme/docs", branch: "agent/web-issue-3-docs" });
  const ref = { source: "github", thread: "acme/web#3" };
  assert.deepEqual(followedThreads(d, "acme/web"), [{ source: "github", thread: "acme/web#1" }, ref]);
  assert.deepEqual(followedThreads(d, "acme/api"), [ref]);
  assert.deepEqual(followedThreads(d, "acme/docs"), [ref]);
  assert.deepEqual(followedThreads(d, "acme/other"), []);
  // by the member's change, by its branch (in its repository, when the caller knows it); the host's word otherwise
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/api#9", head: "other" }), ref);
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/api#10", head: BRANCH, repo: "acme/api" }), ref);
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/docs#2", head: "agent/web-issue-3-docs" }), ref);
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/docs#2", head: "agent/web-issue-3-docs", repo: "acme/docs" }), ref);
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/other#2", head: "agent/web-issue-3-docs", repo: "acme/other", thread: "acme/other#1" }), {
    source: "github",
    thread: "acme/other#1",
  });
  assert.equal(threadOfChange(d, "github", { id: "acme/other#2", head: "agent/web-issue-3-x" }), null);
  // another source's change: the member's counts
  assert.deepEqual(originOf(d, "jira", "acme/api#9"), ref);
});

test("branchFor: a project task's prefix, today's form without one", () => {
  assert.equal(branchFor("issue-12", "Add fast mode!"), "agent/issue-12-add-fast-mode");
  assert.equal(branchFor("issue-12", "Add fast mode!", "web"), "agent/web-issue-12-add-fast-mode");
  assert.equal(branchFor("issue-3", "!!!", "acme__web"), "agent/acme__web-issue-3");
  assert.equal(branchFor("issue-1", "x".repeat(200), "web").length, "agent/web-issue-1-".length + 48);
});
