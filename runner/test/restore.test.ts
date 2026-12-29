import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { preparedRef } from "../src/run/build.js";
import { mergeRestore, mergeState } from "../src/restore.js";
import { emptyState, StateStore, type ActiveRun, type DaemonState } from "../src/state.js";

const run = (run_id: string): ActiveRun =>
  ({ run_id, source: "github", thread: "o/r#1", repo: "o/r", session_id: "ses_1", phase: "building" }) as unknown as ActiveRun;

function state(overrides: Partial<DaemonState>, mentions: Partial<DaemonState["mentions"]> = {}): DaemonState {
  const base = emptyState();
  return { ...base, ...overrides, mentions: { ...base.mentions, ...mentions } };
}

const T1 = "2026-11-01T10:00:00.000Z";
const T2 = "2026-11-02T10:00:00.000Z";

test("the merge keeps the newer processed, the live runs and threads, the higher spend, and takes what it lacks", () => {
  const live = state(
    {
      runs: [run("live")],
      spend: { "2026-11-01": 2, "2026-11-02": 1 },
      threads: { "github:o/r#1": { state: "review", rounds: 1, changes: [{ repo: "o/r", branch: "agent/issue-1-a", change: "o/r#7" }] }, "github:o/r#5": { state: "idle", rounds: 1 } },
    },
    { processed: { k1: T1 } },
  );
  const restored = state(
    {
      runs: [run("old")],
      spend: { "2026-11-01": 5, "2026-10-31": 3 },
      threads: {
        "github:o/r#1": { state: "review", rounds: 1, changes: [{ repo: "o/r", branch: "agent/issue-1-a", change: "o/r#9" }] },
        "github:o/r#2": { state: "blocked", rounds: 1 },
        "github:o/r#5": { state: "done", rounds: 0, completed: { state: "merged", change: "o/r#5", at: T1 } },
      },
    },
    { processed: { k1: T2, k2: T1 } },
  );
  const merged = mergeState(live, restored);
  assert.deepEqual(merged.runs.map((r) => r.run_id), ["live"]);
  assert.deepEqual(merged.mentions.processed, { k1: T2, k2: T1 });
  assert.deepEqual(merged.spend, { "2026-11-01": 5, "2026-11-02": 1, "2026-10-31": 3 });
  assert.equal(merged.threads["github:o/r#1"]?.changes?.[0]?.change, "o/r#7");
  assert.equal(merged.threads["github:o/r#2"]?.state, "blocked");
  assert.deepEqual(merged.threads["github:o/r#5"], { state: "idle", rounds: 1, completed: { state: "merged", change: "o/r#5", at: T1 } });
  assert.equal(merged.sources, undefined, "no source's cursor on either side: none");
});

test("an event source's cursor stays the live box's; a backup's is taken only for a source the live state has none for", () => {
  const live = state({ sources: { github: { cursor: "live" } } });
  const restored = state({ sources: { github: { cursor: "old" }, other: { cursor: "backup" } } });
  assert.deepEqual(mergeState(live, restored).sources, { github: { cursor: "live" }, other: { cursor: "backup" } });
  assert.deepEqual(mergeState(state({}), restored).sources, { github: { cursor: "old" }, other: { cursor: "backup" } }, "a fresh box");
});

function box(t: { after: (fn: () => void) => void }): { dir: string; restore: string } {
  const dir = mkdtempSync(join(tmpdir(), "abox-restore-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const restore = join(dir, "restore");
  mkdirSync(join(restore, "trails"), { recursive: true });
  mkdirSync(join(dir, "trails"));
  return { dir, restore };
}

const line = (ts: string, run_id: string): string => JSON.stringify({ ts, run_id, event: "start" });

test("the restore folder is merged into the state, the ledger and the trails, then removed", (t) => {
  const { dir, restore } = box(t);
  new StateStore(join(dir, "state.json")).save(state({ runs: [run("live")] }));
  new StateStore(join(restore, "state.json")).save(state({ spend: { "2026-11-01": 4 } }));
  writeFileSync(join(dir, "runs.jsonl"), `${line(T2, "b")}\n`);
  writeFileSync(join(restore, "runs.jsonl"), `${line(T1, "a")}\n${line(T2, "b")}\n`);
  writeFileSync(join(dir, "trails", "b.jsonl"), "live\n");
  writeFileSync(join(restore, "trails", "a.jsonl"), "old\n");
  writeFileSync(join(restore, "trails", "b.jsonl"), "old\n");

  mergeRestore(dir, join(dir, "repos"), () => undefined);

  const merged = new StateStore(join(dir, "state.json")).load();
  assert.deepEqual([merged.runs.map((r) => r.run_id), merged.spend], [["live"], { "2026-11-01": 4 }]);
  assert.equal(readFileSync(join(dir, "runs.jsonl"), "utf8"), `${line(T1, "a")}\n${line(T2, "b")}\n`);
  assert.deepEqual(["a", "b"].map((id) => readFileSync(join(dir, "trails", `${id}.jsonl`), "utf8")), ["old\n", "live\n"]);
  assert.equal(existsSync(restore), false);
});

test("a part that cannot be read stays, logged, and the others are merged", (t) => {
  const { dir, restore } = box(t);
  writeFileSync(join(restore, "state.json"), "{not json");
  writeFileSync(join(restore, "runs.jsonl"), `${line(T1, "a")}\n`);
  const logged: Array<Record<string, unknown>> = [];

  mergeRestore(dir, join(dir, "repos"), (entry) => logged.push(entry));

  assert.equal(readFileSync(join(dir, "runs.jsonl"), "utf8"), `${line(T1, "a")}\n`);
  assert.equal(existsSync(join(restore, "state.json")), true);
  assert.deepEqual(logged.filter((e) => e.level === "warn").map((e) => e.part), ["state.json"]);
});

test("the handoffs and the decisions of the threads the live box lacks come back; a followed thread keeps its own", (t) => {
  const { dir, restore } = box(t);
  const [back, followed] = ["github:o/r#1", "github:o/r#2"].map((key) => encodeURIComponent(key)) as [string, string];
  new StateStore(join(dir, "state.json")).save(state({ threads: { "github:o/r#2": { state: "working", rounds: 1 } } }));
  new StateStore(join(restore, "state.json")).save(state({ threads: { "github:o/r#1": { state: "paused", rounds: 1 }, "github:o/r#2": { state: "done", rounds: 1 } } }));
  for (const task of [back, followed]) {
    mkdirSync(join(restore, "handoffs", task, "earlier-1"), { recursive: true });
    mkdirSync(join(restore, "decisions"), { recursive: true });
    writeFileSync(join(restore, "handoffs", task, "2.json"), "archive");
    writeFileSync(join(restore, "handoffs", task, "earlier-1", "1.json"), "earlier");
    writeFileSync(join(restore, "decisions", `${task}.json`), "archive");
  }

  mergeRestore(dir, join(dir, "repos"), () => undefined);

  assert.equal(readFileSync(join(dir, "handoffs", back, "2.json"), "utf8"), "archive");
  assert.equal(readFileSync(join(dir, "handoffs", back, "earlier-1", "1.json"), "utf8"), "earlier");
  assert.equal(readFileSync(join(dir, "decisions", `${back}.json`), "utf8"), "archive");
  assert.equal(existsSync(join(dir, "handoffs", followed)) || existsSync(join(dir, "decisions", `${followed}.json`)), false, "the live task has none of an earlier one's");
  assert.equal(existsSync(restore), false);
});

test("a restored thread drops the kept work whose branch the box lacks, and keeps the one it has", (t) => {
  const { dir, restore } = box(t);
  const kept = (branch: string) => [{ repo: "o/r", branch, base: "main" }];
  const repo = join(dir, "repos", "o__r.git");
  const git = (...args: string[]): string => execFileSync("git", ["--git-dir", repo, ...args], { encoding: "utf8", env: { ...process.env, GIT_AUTHOR_NAME: "a", GIT_AUTHOR_EMAIL: "a@b", GIT_COMMITTER_NAME: "a", GIT_COMMITTER_EMAIL: "a@b" } }).trim();
  mkdirSync(repo, { recursive: true });
  execFileSync("git", ["init", "-q", "--bare", repo]);
  const tree = execFileSync("git", ["--git-dir", repo, "mktree"], { input: "", encoding: "utf8" }).trim();
  git("update-ref", preparedRef("agent/here"), git("commit-tree", tree, "-m", "x"));
  new StateStore(join(dir, "state.json")).save(state({ threads: { "github:o/r#3": { state: "paused", rounds: 1, kept: kept("agent/live") } } }));
  new StateStore(join(restore, "state.json")).save(state({ threads: {
    "github:o/r#1": { state: "cancelled", rounds: 1, kept: kept("agent/gone") },
    "github:o/r#2": { state: "cancelled", rounds: 1, kept: kept("agent/here") },
    "github:o/r#4": { state: "cancelled", rounds: 1, kept: [{ repo: "o/new", branch: "agent/here", base: "main" }] },
  } }));

  mergeRestore(dir, join(dir, "repos"), () => undefined);

  const { threads } = new StateStore(join(dir, "state.json")).load();
  assert.deepEqual([1, 2, 3, 4].map((n) => threads[`github:o/r#${n}`]?.kept?.map((entry) => entry.branch)), [undefined, ["agent/here"], ["agent/live"], undefined]);
  assert.equal(threads["github:o/r#1"]?.state, "cancelled", "the task itself comes back");
  // the agents' clone may lack it still: the prepare reads the mark, never on the live box's own work
  assert.deepEqual([2, 3].map((n) => threads[`github:o/r#${n}`]?.kept?.[0]?.restored), [true, undefined]);
});

test("the state waits for the tasks' files: a part that failed is merged at the next start, a live task's files stay its own", (t) => {
  const { dir, restore } = box(t);
  const [back, started] = ["github:o/r#1", "github:o/r#2"].map((key) => encodeURIComponent(key)) as [string, string];
  new StateStore(join(dir, "state.json")).save(state({}));
  new StateStore(join(restore, "state.json")).save(state({ threads: { "github:o/r#1": { state: "paused", rounds: 1 }, "github:o/r#2": { state: "paused", rounds: 1 } } }));
  mkdirSync(join(restore, "decisions"), { recursive: true });
  for (const task of [back, started]) writeFileSync(join(restore, "decisions", `${task}.json`), "archive");
  // the live folder cannot be made: a file has its name
  writeFileSync(join(dir, "decisions"), "in the way");
  const logged: Array<Record<string, unknown>> = [];
  mergeRestore(dir, join(dir, "repos"), (entry) => logged.push(entry));
  assert.deepEqual(logged.filter((entry) => entry.level === "warn").map((entry) => entry.part), ["decisions", "state.json"]);
  assert.deepEqual(new StateStore(join(dir, "state.json")).load().threads, {});

  // a task started meanwhile on one of the threads
  rmSync(join(dir, "decisions"));
  mkdirSync(join(dir, "decisions"));
  writeFileSync(join(dir, "decisions", `${started}.json`), "live");
  new StateStore(join(dir, "state.json")).save(state({ threads: { "github:o/r#2": { state: "working", rounds: 1 } } }));
  mergeRestore(dir, join(dir, "repos"), () => undefined);
  assert.deepEqual([back, started].map((task) => readFileSync(join(dir, "decisions", `${task}.json`), "utf8")), ["archive", "live"]);
  const { threads } = new StateStore(join(dir, "state.json")).load();
  assert.deepEqual([threads["github:o/r#1"]?.state, threads["github:o/r#2"]?.state], ["paused", "working"]);
  assert.equal(existsSync(restore), false);
});

test("an entry whose name does not decode is not a task's: the others are merged", (t) => {
  const { dir, restore } = box(t);
  const back = encodeURIComponent("github:o/r#1");
  new StateStore(join(restore, "state.json")).save(state({ threads: { "github:o/r#1": { state: "paused", rounds: 1 } } }));
  mkdirSync(join(restore, "handoffs", back), { recursive: true });
  writeFileSync(join(restore, "handoffs", back, "1.json"), "archive");
  writeFileSync(join(restore, "handoffs", "100%.json"), "stray");
  mergeRestore(dir, join(dir, "repos"), () => undefined);
  assert.equal(readFileSync(join(dir, "handoffs", back, "1.json"), "utf8"), "archive");
  assert.equal(existsSync(join(dir, "handoffs", "100%.json")), false);
  assert.equal(new StateStore(join(dir, "state.json")).load().threads["github:o/r#1"]?.state, "paused");
  assert.equal(existsSync(restore), false);
});
