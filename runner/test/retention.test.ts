import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { pruneTrails } from "../src/retention.js";

const DAY = 24 * 60 * 60 * 1000;
const NOW = Date.UTC(2026, 10, 3, 12, 0, 0);

function setup(t: { after: (fn: () => void) => void }, files: Record<string, { ageDays: number; bytes?: number }>): { dir: string; has: (name: string) => boolean } {
  const root = mkdtempSync(join(tmpdir(), "abox-retention-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const dir = join(root, "trails");
  mkdirSync(dir);
  for (const [name, { ageDays, bytes }] of Object.entries(files)) {
    const file = join(dir, name);
    writeFileSync(file, "x".repeat(bytes ?? 100));
    const when = new Date(NOW - ageDays * DAY);
    utimesSync(file, when, when);
  }
  return { dir, has: (name) => existsSync(join(dir, name)) };
}

test("trails older than the retention are deleted, newer ones stay", (t) => {
  const { dir, has } = setup(t, { "a.jsonl": { ageDays: 40 }, "b.jsonl": { ageDays: 31 }, "c.jsonl": { ageDays: 29 }, "d.jsonl": { ageDays: 0 } });
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 0, now: NOW });
  assert.deepEqual([has("a.jsonl"), has("b.jsonl"), has("c.jsonl"), has("d.jsonl")], [false, false, true, true]);
  assert.deepEqual(result.removed.sort(), ["a.jsonl", "b.jsonl"]);
});

test("a diff's leftover temporary goes at every prune, both limits off too; the run's diff and trail stay", (t) => {
  const { dir, has } = setup(t, {
    "r1.diff.tmp": { ageDays: 0 },
    "r2.diff.tmp": { ageDays: 50 },
    "r1.diff": { ageDays: 0 },
    "r1.jsonl": { ageDays: 0 },
    "notes.tmp": { ageDays: 50 },
  });
  const result = pruneTrails(dir, { retentionDays: 0, maxMb: 0, now: NOW });
  assert.deepEqual(result.removed.sort(), ["r1.diff.tmp", "r2.diff.tmp"]);
  assert.deepEqual([has("r1.diff.tmp"), has("r2.diff.tmp"), has("r1.diff"), has("r1.jsonl"), has("notes.tmp")], [false, false, true, true, true]);
  const again = setup(t, { "r3.diff.tmp": { ageDays: 0, bytes: 5000 }, "r3.jsonl": { ageDays: 0, bytes: 100 } });
  const kept = pruneTrails(again.dir, { retentionDays: 30, maxMb: 1, now: NOW });
  assert.deepEqual([kept.removed, kept.kept, kept.bytes], [["r3.diff.tmp"], 1, 100]);
});

test("0 days keeps trails forever", (t) => {
  const { dir, has } = setup(t, { "a.jsonl": { ageDays: 4000 } });
  assert.deepEqual(pruneTrails(dir, { retentionDays: 0, maxMb: 0, now: NOW }).removed, []);
  assert.ok(has("a.jsonl"));
});

test("over the size cap, the oldest go first until the total is under it", (t) => {
  const mb = (n: number): number => n * 1024 * 1024;
  const { dir, has } = setup(t, {
    "old.jsonl": { ageDays: 5, bytes: mb(1) },
    "mid.jsonl": { ageDays: 3, bytes: mb(1) },
    "new.jsonl": { ageDays: 1, bytes: mb(1) },
  });
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 2, now: NOW });
  assert.deepEqual(result.removed, ["old.jsonl"]);
  assert.deepEqual([has("old.jsonl"), has("mid.jsonl"), has("new.jsonl")], [false, true, true]);
  assert.equal(result.bytes, mb(2));
});

test("age is applied first, then the size cap on what is left", (t) => {
  const mb = (n: number): number => n * 1024 * 1024;
  const { dir, has } = setup(t, {
    "ancient.jsonl": { ageDays: 90, bytes: mb(1) },
    "a.jsonl": { ageDays: 5, bytes: mb(1) },
    "b.jsonl": { ageDays: 1, bytes: mb(1) },
  });
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 1, now: NOW });
  assert.deepEqual(result.removed.sort(), ["a.jsonl", "ancient.jsonl"]);
  assert.ok(has("b.jsonl"));
});

test("a size cap of 0 means no cap", (t) => {
  const { dir } = setup(t, { "a.jsonl": { ageDays: 1, bytes: 5 * 1024 * 1024 } });
  assert.deepEqual(pruneTrails(dir, { retentionDays: 30, maxMb: 0, now: NOW }).removed, []);
});

test("the trail of the active run is never deleted, however old or large", (t) => {
  const mb = (n: number): number => n * 1024 * 1024;
  const { dir, has } = setup(t, {
    "active.jsonl": { ageDays: 90, bytes: mb(3) },
    "other.jsonl": { ageDays: 50, bytes: mb(1) },
  });
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 1, now: NOW, keep: ["active"] });
  assert.deepEqual(result.removed, ["other.jsonl"]);
  assert.ok(has("active.jsonl"), "still over the cap, and that is accepted");
});

test("only trail files are touched: runs.jsonl, other files and directories are left alone", (t) => {
  const { dir, has } = setup(t, {
    "runs.jsonl": { ageDays: 400 },
    "notes.txt": { ageDays: 400 },
    "t.jsonl.tmp": { ageDays: 400 },
    "t.diff.tmp": { ageDays: 400 },
    "old.jsonl": { ageDays: 400 },
  });
  mkdirSync(join(dir, "sub.jsonl"));
  mkdirSync(join(dir, "sub.diff.tmp"));
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 0, now: NOW });
  assert.deepEqual(result.removed.sort(), ["old.jsonl", "t.diff.tmp"]);
  assert.ok(has("runs.jsonl") && has("notes.txt") && has("t.jsonl.tmp") && has("sub.jsonl") && has("sub.diff.tmp"));
});

test("a run's delivered diff goes with its trail: one age (the newer file's), both counted in the cap", (t) => {
  const mb = (n: number): number => n * 1024 * 1024;
  const { dir, has } = setup(t, {
    "a.jsonl": { ageDays: 40 },
    "a.diff": { ageDays: 40 },
    // the diff is older than its trail (written at delivery): it stays while the trail does
    "b.diff": { ageDays: 45 },
    "b.jsonl": { ageDays: 1 },
    "c.diff": { ageDays: 50 },
  });
  const aged = pruneTrails(dir, { retentionDays: 30, maxMb: 0, now: NOW });
  assert.deepEqual(aged.removed, ["c.diff", "a.diff", "a.jsonl"], "oldest run first");
  assert.ok(has("b.diff") && has("b.jsonl"));
  assert.equal(aged.kept, 2);

  const capped = setup(t, {
    "old.jsonl": { ageDays: 5, bytes: mb(1) },
    "old.diff": { ageDays: 5, bytes: mb(1) },
    "new.jsonl": { ageDays: 1, bytes: mb(1) },
  });
  const result = pruneTrails(capped.dir, { retentionDays: 30, maxMb: 2, now: NOW });
  assert.deepEqual(result.removed, ["old.diff", "old.jsonl"], "the diff's bytes put the box over the cap");
  assert.equal(result.bytes, mb(1));
});

test("the active run's diff is never deleted either", (t) => {
  const { dir, has } = setup(t, { "active.jsonl": { ageDays: 90 }, "active.diff": { ageDays: 90 }, "other.diff": { ageDays: 90 } });
  const result = pruneTrails(dir, { retentionDays: 30, maxMb: 0, now: NOW, keep: ["active"] });
  assert.deepEqual(result.removed, ["other.diff"]);
  assert.ok(has("active.jsonl") && has("active.diff"));
});

test("a directory that does not exist is nothing to prune", () => {
  const result = pruneTrails(join(tmpdir(), "abox-no-such-trails-dir"), { retentionDays: 30, maxMb: 1024, now: NOW });
  assert.deepEqual(result, { removed: [], kept: 0, bytes: 0 });
});
