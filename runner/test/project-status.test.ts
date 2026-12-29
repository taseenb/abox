/** status.json for a project run: the run, the queue and the last outcome name the project. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import { admission } from "../src/daemon/admission.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { runStatus, writeBoxStatus } from "../src/daemon/status.js";
import type { ActiveRun } from "../src/state.js";
import { ports, testExternal } from "./fake-ports.js";

const repo = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 30, enabled: true, max_parallel_runs: 1 });
const SHOP: ProjectConfig = { name: "shop", repos: ["o/a", "o/b"], max_parallel_runs: 2, timeout_min: 90 };

function rig(t: { after: (fn: () => void) => void }): Deps {
  const dir = mkdtempSync(join(tmpdir(), "abox-project-status-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const config = {
    repos: [repo("o/a"), repo("o/b"), repo("o/c")],
    projects: [SHOP],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0 },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const lines: Array<Record<string, unknown>> = [];
  return makeDeps(
    testExternal({
      config,
      paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos"), statusPath: join(dir, "status.json") },
      ...ports(),
      ledger: { appendEvent: (event: Record<string, unknown>) => lines.push(event) },
      trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
      server: { url: "http://x", version: "1", pid: 1 },
      models: null,
      modelProblem: null,
      modelKeys: [],
      isPaused: () => false,
      log: () => undefined,
      now: () => Date.parse("2026-11-16T12:00:00Z"),
      tuning: makeTuning({ tickMs: 10 }),
    }),
  );
}

function claim(d: Deps, slug: string, issue: number, project?: string): ActiveRun {
  const run = {
    run_id: `20261116T120000000Z-${slug.replace("/", "")}${issue}`,
    source: "fake",
    thread: `${slug}#${issue}`,
    repo: slug,
    number: issue,
    title: "t",
    phase: "building",
    session_id: "pending",
    branch: `agent/issue-${issue}`,
    base: "main",
    change: null,
    started_at: "2026-11-16T11:00:00.000Z",
    timeout_at: "2026-11-16T13:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: false,
    slot: 0,
    ...(project !== undefined ? { project } : {}),
  } as ActiveRun;
  d.store.save(run);
  return run;
}

test("a project run's status names its project; a plain run's has no project key", (t) => {
  const d = rig(t);
  assert.equal(runStatus(d, claim(d, "o/a", 1, "shop")).project, "shop");
  assert.equal("project" in runStatus(d, claim(d, "o/c", 2)), false);
});

test("a run's status has its task's type, its project's other repositories, and a title with no secret in it", (t) => {
  const d = rig(t);
  const run = claim(d, "o/b", 1, "shop");
  Object.assign(run, { title: "Use password=hunter2hunter2 for o/b", verdict: { type: "bug" }, members: [{ repo: "o/a", folder: "a" }, { repo: "o/b", folder: "b" }] });
  const { repos, type, title } = runStatus(d, run);
  assert.deepEqual([repos, type], [["o/b", "o/a"], "bug"]);
  assert.ok(!title.includes("hunter2") && title.endsWith("for o/b"), title);
  const plain = runStatus(d, claim(d, "o/c", 2));
  assert.deepEqual(["repos" in plain, "type" in plain], [false, false]);
});

test("the last outcome of a project run names its project; a plain run's has no project key", (t) => {
  const d = rig(t);
  const project = claim(d, "o/a", 1, "shop");
  d.ledger.appendEvent({ run_id: project.run_id, source: project.source, thread: project.thread, repo: project.repo, stage: "run_finished", verdict: "delivered" });
  assert.equal(d.lastOutcome?.project, "shop");
  const plain = claim(d, "o/c", 2);
  d.ledger.appendEvent({ run_id: plain.run_id, source: plain.source, thread: plain.thread, repo: plain.repo, stage: "blocked", reason: "r" });
  assert.equal(d.lastOutcome?.outcome, "blocked");
  assert.equal("project" in (d.lastOutcome ?? {}), false);
});

test("a queued thread names its own unit's project: a new task on a member names it; a plain thread or one outside a project, none", (t) => {
  const d = rig(t);
  // o/a#5 began as a plain task before o/a joined the project: its record has no project
  d.state.data.threads["fake:o/a#5"] = { state: "review", rounds: 1, repo: "o/a" } as never;
  for (const [slug, issue] of [["o/b", 3], ["o/c", 3], ["o/a", 5]] as const) {
    d.state.data.mentions.pending.push({ source: "fake", thread: `${slug}#${issue}`, repo: slug, item_thread: `${slug}#${issue}`, queued_at: "2026-11-16T11:30:00.000Z" } as never);
  }
  writeBoxStatus(d);
  const queue = (JSON.parse(readFileSync(d.paths.statusPath as string, "utf8")) as { queue: Array<Record<string, unknown>> }).queue;
  assert.deepEqual(queue.map((entry) => entry.project ?? null), ["shop", null, null]);
  assert.equal("project" in (queue[1] as object), false);
});

test("admission reads the thread's unit: a plain thread whose repository joined a project waits for the repository's slot, not the project's", (t) => {
  const d = rig(t);
  d.state.data.threads["fake:o/a#5"] = { state: "review", rounds: 1, repo: "o/a" } as never;
  const plain = { source: "fake", thread: "o/a#5" };
  d.store.slots = 4;
  // the project at its cap (2): a new task on o/a waits; the plain thread's own slot is free
  claim(d, "o/b", 1, "shop");
  const second = claim(d, "o/b", 2, "shop");
  d.store.save({ ...second, slot: 1 });
  assert.equal(admission(d, "o/a"), "repo");
  assert.equal(admission(d, "o/a", { source: "fake", thread: "o/a#9" }), "repo", "a thread not followed yet is a new task");
  assert.equal(admission(d, "o/a", plain), null);
  // the repository's own slot held: the plain thread waits for it
  claim(d, "o/a", 6);
  assert.equal(admission(d, "o/a", plain), "repo");
  // a project gone from the box needs no slot: its run is refused anyway
  d.state.data.threads["fake:o/a#7"] = { state: "review", rounds: 1, repo: "o/a", project: "gone" } as never;
  assert.equal(admission(d, "o/a", { source: "fake", thread: "o/a#7" }), null);
});
