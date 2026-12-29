import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { follow, seed, type SeedSummary } from "../dev/seed-state.js";
import { Index } from "../src/observe/index.js";
import { OwnDir } from "../src/observe/own.js";
import { runSessions, runSteps } from "../src/observe/runs.js";
import { foldLedger, parseLedger, readTrail } from "./observe-oracle.js";
import { classifyBlock } from "../src/run/blockclass.js";
import { NOW } from "./ledger-fixture.js";

async function withSeed(work: (summary: SeedSummary, dir: string) => Promise<void> | void): Promise<void> {
  const dir = mkdtempSync(join(tmpdir(), "abox-seed-"));
  try {
    await work(await seed({ dir, now: NOW }), dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

const files = (dir: string): string[] =>
  readdirSync(dir, { recursive: true, withFileTypes: true })
    .filter((e) => e.isFile())
    .map((e) => join(e.parentPath, e.name).slice(dir.length + 1))
    .sort();

test("the seeder is deterministic: the same now and seed give the same bytes", async () => {
  const a = mkdtempSync(join(tmpdir(), "abox-seed-a-"));
  const b = mkdtempSync(join(tmpdir(), "abox-seed-b-"));
  try {
    await seed({ dir: a, now: NOW });
    await seed({ dir: b, now: NOW });
    assert.deepEqual(files(a), files(b));
    for (const file of files(a)) assert.equal(readFileSync(join(a, file), "utf8"), readFileSync(join(b, file), "utf8"), file);
    await seed({ dir: b, now: NOW, seed: 2 });
    assert.notEqual(readFileSync(join(a, "state", "runs.jsonl"), "utf8"), readFileSync(join(b, "state", "runs.jsonl"), "utf8"), "another seed is another world");
  } finally {
    rmSync(a, { recursive: true, force: true });
    rmSync(b, { recursive: true, force: true });
  }
});

test("60 days, three repositories, every outcome, every blocked class, retried issues, corrections, one running", () =>
  withSeed((summary, dir) => {
    const rows = foldLedger(parseLedger(readFileSync(join(summary.stateDir, "runs.jsonl"), "utf8")), Math.floor(NOW / 1000));
    assert.equal(rows.length, summary.runs);
    assert.deepEqual([...new Set(rows.map((r) => r.repo))].sort(), ["acme/api", "acme/docs", "acme/web"]);
    const oldest = rows[0]?.started ?? "";
    assert.ok(Date.parse(oldest) <= NOW - 55 * 86_400_000, `the oldest run is ${oldest}`);
    for (const outcome of ["delivered", "blocked", "needs-info", "needs-info-exhausted", "answered", "thread-closed", "change-merged", "change-closed", "released", "running"]) {
      assert.ok(rows.some((r) => r.outcome === outcome), outcome);
    }
    assert.equal(rows.filter((r) => r.outcome === "running").length, 1);
    assert.ok(rows.some((r) => r.kind === "correction"));
    assert.ok(rows.some((r) => r.retried), "a blocked run with a later run on its issue");
    const classes = new Set(rows.filter((r) => r.block_class).map((r) => r.block_class));
    for (const klass of ["stopped", "budget-run", "budget-day", "provider-auth", "provider-quota", "provider-rate-limit", "provider-unavailable", "timeout", "permission", "no-changes", "secret", "push", "tests", "setup", "review-limit", "workspace", "other"]) {
      assert.ok(classes.has(klass), `blocked class ${klass}`);
    }
    for (const row of rows.filter((r) => r.outcome === "blocked")) assert.equal(row.block_class, classifyBlock(row.reason ?? ""), "the class is the classifier's");
    assert.ok(rows.some((r) => (r.cost_usd ?? 0) > 0.5), "costs of every size");
    assert.ok(rows.some((r) => r.models.includes("zai/glm-4.6")), "a second model stack");
    assert.ok(existsSync(join(dir, "config.json")) && existsSync(join(dir, "instance.json")) && existsSync(join(dir, "grants")));
  }));

test("trails come from the real writer: ids agree with the ledger, the sum of step costs is the run's cost, runs older than the window have none", () =>
  withSeed((summary) => {
    const rows = foldLedger(parseLedger(readFileSync(join(summary.stateDir, "runs.jsonl"), "utf8")), Math.floor(NOW / 1000));
    const horizon = NOW - 30 * 86_400_000;
    const onDisk = new Set(readdirSync(join(summary.stateDir, "trails")).flatMap((f) => (f.endsWith(".jsonl") ? [f.replace(/\.jsonl$/, "")] : [])));
    assert.equal(onDisk.size, summary.trails);
    for (const row of rows) {
      if (Date.parse(row.started) < horizon) assert.ok(!onDisk.has(row.run_id), `${row.run_id} is older than the retention window and has no trail`);
    }
    const delivered = rows.filter((r) => r.outcome === "delivered" && onDisk.has(r.run_id) && r.kind === "run");
    assert.ok(delivered.length > 10);
    for (const row of delivered.slice(0, 10)) {
      const records = readTrail(summary.stateDir, row.run_id);
      assert.ok(records.length > 8, row.run_id);
      assert.deepEqual(
        records.map((r) => r.n),
        records.map((_, i) => i + 1),
        "n is 1..N",
      );
      const steps = records.filter((r) => r.kind === "assistant");
      const cost = steps.reduce((sum, r) => sum + Number(r.cost_usd ?? 0), 0);
      if (!summary.tags["unpriced model"]?.includes(row.run_id)) assert.ok(Math.abs(cost - (row.cost_usd ?? 0)) < 1e-4, `${row.run_id}: trail ${cost} ledger ${row.cost_usd}`);
      assert.ok(records.every((r) => r.run_id === row.run_id && r.repo === row.repo && r.thread === row.thread));
      assert.ok(records.some((r) => r.kind === "synthetic" && r.source === "memory"), "the Memory record has no text");
      assert.ok(records.filter((r) => r.kind === "synthetic").every((r) => !("preview" in r) && !("text" in r)));
    }
  }));

test("the awkward cases: no trail, run-capped, with errors and a corrupt line, unpriced, running", () =>
  withSeed(async (summary) => {
    const tags = summary.tags;
    assert.ok(tags["no trail"] && tags["run-capped trail"] && tags["trail with errors"] && tags["unpriced model"] && tags.running);
    assert.ok(!existsSync(join(summary.stateDir, "trails", `${tags["no trail"]}.jsonl`)));

    const capped = readTrail(summary.stateDir, tags["run-capped trail"] as string);
    assert.equal(capped[capped.length - 1]?.kind, "truncated");
    assert.equal(capped[capped.length - 1]?.reason, "run-cap");
    assert.ok(statSync(join(summary.stateDir, "trails", `${tags["run-capped trail"]}.jsonl`)).size < 20 * 1024);

    const errors = readTrail(summary.stateDir, tags["trail with errors"] as string);
    assert.ok(errors.some((r) => r.kind === "tool" && r.status === "error" && typeof r.error === "string"));
    assert.ok(errors.some((r) => r.kind === "assistant" && typeof r.error === "string"));
    assert.ok(errors.some((r) => r.kind === "idle" && r.outcome === "failed"));
    const raw = readFileSync(join(summary.stateDir, "trails", `${tags["trail with errors"]}.jsonl`), "utf8");
    assert.ok(raw.includes("this line was cut short by a crash"), "a corrupt line in the middle");
    assert.ok(!raw.endsWith("\n"), "and a torn last line");

    const status = JSON.parse(readFileSync(join(summary.stateDir, "status.json"), "utf8"));
    assert.equal(status.state, "running");
    assert.equal(status.runs.length, 1);
    assert.equal(status.queue_len, 1);
    assert.equal(status.trail_errors, 2);
    assert.deepEqual(status.unpriced_models, ["zai/glm-5"]);
    assert.deepEqual(
      status.runs[0].agents.map((a: { agent: string; state: string }) => [a.agent, a.state]),
      [["triage", "done"], ["lead", "active"]],
      "the running run's agents",
    );
    const running = readTrail(summary.stateDir, tags.running as string);
    assert.ok(running.length > 3);
    assert.ok(running.some((r) => r.incomplete !== true && r.kind === "assistant"), "settled steps only while the run goes");
    assert.ok(!running.some((r) => r.incomplete === true), "an unsettled step is not written until the final pass");
  }));

test("the ledger: spans and every token kind, steps, paths and the stored diff", () =>
  withSeed((summary) => {
    const events = parseLedger(readFileSync(join(summary.stateDir, "runs.jsonl"), "utf8"));
    const rows = foldLedger(events, Math.floor(NOW / 1000));
    const of = (id: string) => events.filter((e) => e.run_id === id);
    const delivered = rows.filter((r) => r.outcome === "delivered" && r.kind === "run");
    for (const row of delivered) {
      assert.deepEqual(runSteps(of(row.run_id)).map((s) => [s.step, s.outcome]), [["export", "ok"], ["tests", "ok"], ["scan", "ok"], ["push", "ok"], ["change", "ok"]], row.run_id);
      const sessions = runSessions(of(row.run_id));
      assert.ok(sessions.every((s) => s.started_at !== null && s.ended_at !== null && s.tokens !== null && s.tokens.cache_read >= 0), row.run_id);
      const delivery = of(row.run_id).find((e) => e.stage === "delivery") as Record<string, any>;
      assert.ok(Array.isArray(delivery.paths) && delivery.paths.length === delivery.diff.files && delivery.diff.stored === true, row.run_id);
      const file = join(summary.stateDir, "trails", `${row.run_id}.diff`);
      if (existsSync(join(summary.stateDir, "trails", `${row.run_id}.jsonl`))) {
        const text = readFileSync(file, "utf8");
        assert.equal((text.match(/^diff --git /gm) ?? []).length, delivery.diff.files);
        assert.equal((text.match(/^\+(?!\+\+ )/gm) ?? []).length, delivery.diff.added);
        assert.equal((text.match(/^-(?!-- )/gm) ?? []).length, delivery.diff.removed);
      } else assert.ok(!existsSync(file), "the diff is pruned with the trail");
    }
    const blocked = rows.filter((r) => r.outcome === "blocked" && r.block_class === "tests");
    assert.ok(blocked.length > 0);
    for (const row of blocked) {
      assert.deepEqual(runSteps(of(row.run_id)).map((s) => s.outcome), ["ok", "failed"]);
      assert.ok(runSessions(of(row.run_id)).length > 0, "a blocked run lists its sessions");
    }
  }));

test("the index reads the whole seeded world: nothing skipped but the two bad lines, and it is quick", () =>
  withSeed((summary, dir) => {
    const own = new OwnDir(join(dir, "idx"));
    const index = new Index({ stateDir: summary.stateDir, dir: own, now: () => NOW, minSyncMs: 0 });
    try {
      const started = Date.now();
      index.sync(true);
      assert.ok(Date.now() - started < 10_000, "the first sync of the seeded state");
      assert.equal(index.stats().runs, summary.runs);
      const fold = foldLedger(parseLedger(readFileSync(join(summary.stateDir, "runs.jsonl"), "utf8")), Math.floor(NOW / 1000)).reverse();
      assert.deepEqual(index.runs({ limit: 200 }).runs, fold.slice(0, 200), "the index's newest 200 rows are the fold's");
      assert.ok(index.stats().trail_records > 1000);
      assert.equal(index.catchingUp, false);
      const errorRun = summary.tags["trail with errors"] as string;
      assert.ok((index.trail(errorRun, { limit: 200 })?.records.length ?? 0) > 5, "records around the corrupt line are still read");
      assert.ok(index.search({ q: "error" }).hits.length > 0 || index.search({ q: "overloaded" }).hits.length > 0);
    } finally {
      index.close();
    }
  }));

test("follow appends a builder step to the running run on every beat and keeps status.json alive", () =>
  withSeed(async (summary) => {
    const run = summary.running;
    assert.ok(run);
    const before = readTrail(summary.stateDir, run.plan.id).length;
    let clock = NOW;
    const stop = follow(summary.stateDir, run, 20, () => (clock += 5000));
    // wait on the beats, not on the clock: a loaded machine fires fewer of them in a given time (the bound fails a hang)
    const statusPath = join(summary.stateDir, "status.json");
    const deadline = Date.now() + 60_000;
    while (readTrail(summary.stateDir, run.plan.id).length <= before + 3 || !existsSync(statusPath) || !(Date.parse(JSON.parse(readFileSync(statusPath, "utf8")).updated_at) > NOW)) {
      assert.ok(Date.now() < deadline, "the beats did not write within a minute");
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
    await stop(); // the beats under way have written too
    const after = readTrail(summary.stateDir, run.plan.id);
    assert.ok(after.length > before + 3, `${before} -> ${after.length}`);
    assert.deepEqual(
      after.map((r) => r.n),
      after.map((_, i) => i + 1),
      "n stays 1..N",
    );
    assert.ok(after.some((r) => r.agent === "builder"));
    const status = JSON.parse(readFileSync(join(summary.stateDir, "status.json"), "utf8"));
    assert.ok(Date.parse(status.updated_at) > NOW);
  }));

test("the seeder will not wipe a state directory it did not make", async () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-seed-guard-"));
  try {
    mkdirSync(join(dir, "state"), { recursive: true });
    writeFileSync(join(dir, "state", "precious.txt"), "not a seeded state");
    await assert.rejects(seed({ dir, now: NOW }), /not a seeded state directory/);
    assert.equal(readFileSync(join(dir, "state", "precious.txt"), "utf8"), "not a seeded state");
    rmSync(join(dir, "state", "precious.txt"));
    await seed({ dir, now: NOW });
    await seed({ dir, now: NOW });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
