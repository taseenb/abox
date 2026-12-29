/**
 * Restarts owed to the runs in flight: while abox owes a unit the runs use a restart new runs wait, and agentd rings
 * once none is in flight.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { AgentdConfig } from "../src/config.js";
import { QUEUE_REASONS } from "../src/route.js";
import { admission } from "../src/daemon/admission.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { testExternal } from "./fake-ports.js";
import { startDaemon } from "../src/daemon/loop.js";
import { startPending } from "../src/daemon/control-source.js";
import { reconsiderWaiting } from "../src/daemon/resume.js";
import { idlePath, readRestartOwed, signalIdle } from "../src/daemon/restartowed.js";
import { writeBoxStatus } from "../src/daemon/status.js";
import type { ActiveRun, PendingMention } from "../src/state.js";

const NOW = Date.parse("2026-11-21T12:00:00Z");
const SERVER = ["abox-opencode.service"];

function deps(t: { after: (fn: () => void) => void }, world: { owed: string[] | null; paused?: boolean }): Deps {
  const dir = mkdtempSync(join(tmpdir(), "abox-restartowed-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const config = {
    repos: [],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_parallel_runs: "auto" },
    mentions: { prefix: "/abox" },
  } as unknown as AgentdConfig;
  const d = makeDeps(testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    ledger: { appendEvent: () => {} },
    server: { url: "http://x", version: "1", pid: 1 },
    host: new Proxy({}, { get: () => async () => { throw new Error("no GitHub in this test"); } }),
    isPaused: () => world.paused === true,
    restartOwed: () => world.owed,
    log: () => {},
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10, discoveryEveryTicks: 1000 }),
  }));
  d.store.slots = 2;
  return d;
}

function run(runId: string, repo: string, phase: ActiveRun["phase"]): ActiveRun {
  return { run_id: runId, repo, issue: 1, title: "t", phase, slot: phase === "waiting" ? undefined : 0, cost_usd: 0, started_at: "2026-11-21T11:00:00Z" } as unknown as ActiveRun;
}

function status(d: Deps): { runs: Array<{ run_id: string }>; restart_owed?: string[] } {
  return JSON.parse(readFileSync(join(d.paths.stateDir, "status.json"), "utf8"));
}

test("while a restart is owed admission queues every new run, before any other reason, and nothing starts", async (t) => {
  const world: { owed: string[] | null } = { owed: ["docker (agents)"] };
  const d = deps(t, world);
  assert.equal(admission(d, "o/a"), "restart-owed", "a free box, an agents' service owed");
  world.owed = [];
  assert.equal(admission(d, "o/a"), "restart-owed", "an owed file that names no unit is still owed");
  world.owed = SERVER;
  d.store.save(run("run-a", "o/a", "building"));
  assert.equal(admission(d, "o/a"), "restart-owed", "before the repository's own cap");
  assert.equal(QUEUE_REASONS["restart-owed"], "waiting for the harness to restart");

  // the queue walk ends at a reason of the whole box: no entry is tried
  d.state.data.mentions.pending = [{ repo: "o/b", issue: 4, ref: "40", queued_at: "2026-11-21T11:00:00Z" } as unknown as PendingMention];
  await startPending(d);
  assert.equal(d.state.data.mentions.pending.length, 1);

  // a waiting run does not start a session either
  d.store.save(run("run-w", "o/b", "waiting"));
  await reconsiderWaiting(d, true);
  assert.equal(d.store.get("run-w")?.phase, "waiting");
  assert.equal(d.steps.size, 0);

  world.owed = null;
  assert.equal(admission(d, "o/b"), "waiting", "the restarts done: the usual reasons again");
  d.store.clear("run-w");
  assert.equal(admission(d, "o/b"), null);
});

test("agentd writes idle once no run is in flight while a restart is owed, never before, with its status written first", (t) => {
  const world: { owed: string[] | null } = { owed: null };
  const d = deps(t, world);
  const idle = idlePath(d);
  assert.equal(idle, join(d.paths.stateDir, "idle"));

  d.store.save(run("run-a", "o/a", "building"));
  assert.equal(signalIdle(d), false, "nothing owed");
  world.owed = [...SERVER, "docker (agents)"];
  assert.equal(signalIdle(d), false, "a run in flight");
  assert.equal(existsSync(idle), false);

  d.store.clear("run-a");
  d.store.save(run("run-w", "o/a", "waiting"));
  assert.equal(signalIdle(d), true, "0 runs in flight: a waiting run holds no session");
  assert.ok(existsSync(idle));
  const written = status(d);
  assert.deepEqual(written.runs.map((r) => r.run_id), ["run-w"], "root reads what agentd saw");
  assert.deepEqual(written.restart_owed, ["abox-opencode.service", "docker (agents)"], "the web's status line names the units");
  assert.equal(signalIdle(d), false, "rung once: the file is there");

  world.owed = null;
  rmSync(idle);
  assert.equal(signalIdle(d), false, "the restarts done: no ring");
  writeBoxStatus(d);
  assert.equal("restart_owed" in status(d), false, "nothing owed: no line");
});

test("the tick rings at the end of a cycle with nothing in flight, not while paused", async (t) => {
  for (const paused of [false, true]) {
    const world: { owed: string[] | null; paused: boolean } = { owed: SERVER, paused };
    const d = deps(t, world);
    await startDaemon(d).run({ once: true });
    assert.equal(existsSync(idlePath(d)), !paused, paused ? "paused: its runs wait for the resume" : "idle and owed");
    const written = status(d);
    assert.deepEqual(written.restart_owed, SERVER, `the status says it, paused ${paused}`);
    world.owed = null;
  }
});

test("the owed file as agentd reads it: the units as abox says them, the server first; not abox's: still owed", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-restartowed-file-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "restart-owed");
  assert.equal(readRestartOwed(file, "abox-opencode.service"), null, "no file: nothing owed");
  writeFileSync(file, `${JSON.stringify({
    units: [
      { unit: "docker.service", as: "agents", reason: "extension docker: its unit changed", at: "2026-11-21T11:05:00Z" },
      { unit: "abox-opencode.service", reason: "config sync changed what the server runs with (opencode.jsonc)", at: "2026-11-21T11:00:00Z" },
      { unit: 7 },
    ],
  })}\n`);
  assert.deepEqual(readRestartOwed(file, "abox-opencode.service"), ["abox-opencode.service", "docker (agents)"]);
  for (const text of ["owed\n", "null\n", `{"units":{}}\n`]) {
    writeFileSync(file, text);
    assert.deepEqual(readRestartOwed(file, "abox-opencode.service"), [], text);
  }
});
