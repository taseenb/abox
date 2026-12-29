/**
 * agentd over several harnesses: a run records the harness it started on, and what agentd does to a run in flight (its
 * session, wake, interrupt, cost) goes to that harness's client, whatever the default is now; a run that names no
 * harness is the default's. agentd's clients by harness id: the default's own, another's made once. Each harness's
 * instance: one's restart wakes its own runs only. A run's pricing on another harness is its own. status.json's runs
 * say their harness.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { neutralSession } from "./harness-fixtures.js";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { HarnessError, type AgentRuntime, type HarnessClient } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { safeInterrupt } from "../src/daemon/context.js";
import { runUnpriced } from "../src/daemon/costs.js";
import { harnessOfRun, runtimeFor, startedOn } from "../src/daemon/harnesses.js";
import { startup } from "../src/daemon/recovery.js";
import { runStatus } from "../src/daemon/status.js";
import { harnessClients } from "../src/harness-clients.js";
import type { ActiveRun } from "../src/state.js";
import { sourcesOf, testExternal } from "./fake-ports.js";

const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

/** A fake harness whose sessions are `own`: any other is not found; every call is noted with the harness's name. */
function fakeHarness(name: string, own: string[], calls: string[]): AgentRuntime {
  const known = (id: string): void => {
    if (!own.includes(id)) throw new HarnessError("not_found", `no such session ${id}`);
  };
  return {
    health: async () => ({ status: "ok", harness: name, version: "1", instance: "1", ready: true, problems: [] }),
    permissions: async () => ({ permissions: [] }),
    session: async ({ id }: { id: string }) => {
      calls.push(`${name} session ${id}`);
      known(id);
      return neutralSession({ id, created: 1, updated: 2, idle: 1, state: "busy", busy: 2 });
    },
    prompt: async ({ id }: { id: string }) => {
      calls.push(`${name} prompt ${id}`);
      known(id);
      return {};
    },
    interrupt: async ({ id }: { id: string }) => {
      calls.push(`${name} interrupt ${id}`);
      known(id);
      return { interrupted: true };
    },
    cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
    messages: async () => ({ messages: [], next: null }),
  } as unknown as AgentRuntime;
}

function run(fields: Partial<ActiveRun>): ActiveRun {
  return {
    run_id: "20261210T120000000Z-run1", source: "a", thread: "o/a#1", repo: "o/a", title: "A feature", phase: "building", session_id: "ses_claude",
    branch: "agent/issue-1", base: "main", change: null, started_at: new Date().toISOString(), timeout_at: new Date(Date.now() + 3_600_000).toISOString(),
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null, resume_sent: false,
    wake_at: null, prompt_queued: true, ...fields,
  } as ActiveRun;
}

/** A box whose default is OpenCode (`ses_opencode` its session) beside Claude (`ses_claude`); agentd's state empty. */
function rig(t: { after: (fn: () => void) => void }): { d: Deps; calls: string[]; logs: Array<Record<string, unknown>> } {
  const dir = mkdtempSync(join(tmpdir(), "abox-harnesses-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  // the run's branch is prepared (recovery.ts `isPrepared`): the clone's HEAD there, every ref found
  mkdirSync(join(dir, "repos", "o__a.git"), { recursive: true });
  writeFileSync(join(dir, "repos", "o__a.git", "HEAD"), "ref: refs/heads/main\n");
  const git = { tryRun: async () => ({ code: 0, stdout: "", stderr: "" }), run: async () => ({ code: 0, stdout: "", stderr: "" }) };
  const calls: string[] = [];
  const logs: Array<Record<string, unknown>> = [];
  const others = new Map<string, AgentRuntime>([["claude-code", fakeHarness("claude-code", ["ses_claude"], calls)]]);
  const d = makeDeps(testExternal({
    config: {
      repos: [REPO],
      limits: { max_fix_loops: 3, max_cost_per_run_usd: 0, max_cost_per_day_usd: 0, trail_retention_days: 30, trail_max_mb: 0 },
      mentions: { prefix: "/abox" },
      model: "p/m",
      small_model: "p/m",
      roles: {},
      providerEnv: [],
    } as unknown as AgentdConfig,
    paths: { stateDir: join(dir, "state"), statusPath: join(dir, "status.json"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(fakeEvents({ name: "a" })),
    bound: () => ({ host: "a", sources: ["a"] }),
    host: fakeRepoHost(),
    git: { forRepo: () => git },
    workspace: null,
    server: { url: "unix:/run/abox-svc/agent-harness-1/opencode.sock", version: "1", pid: 1 },
    runtime: fakeHarness("opencode", ["ses_opencode"], calls),
    defaultHarness: "opencode",
    runtimeOf: (id: string) => others.get(id) ?? assert.fail(`no harness ${id}`),
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails"), writeDiff: () => false },
    isPaused: () => false,
    log: (event: Record<string, unknown>) => void logs.push(event),
    now: () => Date.now(),
    tuning: makeTuning({ tickMs: 1 }),
  }));
  d.state.data.server_instances = { opencode: "1" };
  return { d, calls, logs };
}

test("a run's harness is its record's, else the default's; its client is that harness's", () => {
  const opencode = {} as AgentRuntime;
  const claude = {} as AgentRuntime;
  const d = { runtime: opencode, defaultHarness: "opencode", runtimeOf: (id: string) => (id === "claude-code" ? claude : assert.fail(id)) };
  assert.equal(harnessOfRun(d, {}), "opencode", "a run that names none is the default's");
  assert.equal(harnessOfRun(d, { harness: "claude-code" }), "claude-code");
  assert.equal(runtimeFor(d, {}), opencode);
  assert.equal(runtimeFor(d, { harness: "opencode" }), opencode);
  assert.equal(runtimeFor(d, { harness: "claude-code" }), claude);
  assert.deepEqual(startedOn(d), { harness: "opencode" }, "a new run starts on the default");
  assert.deepEqual(startedOn({}), {}, "an unnamed default records none");
  assert.equal(runtimeFor({ runtime: opencode }, { harness: "claude-code" }), opencode, "with one client every run uses it");
});

test("agentd's clients: the default's is its own, another harness's is made once by its id", () => {
  const own = {} as HarnessClient;
  const clientOf = harnessClients("opencode", own);
  assert.equal(clientOf("opencode"), own);
  const claude = clientOf("claude-code");
  assert.notEqual(claude, own);
  assert.equal(clientOf("claude-code"), claude, "made once");
});

test("a run on another harness is interrupted there, and recovery reconciles it against its own harness", async (t) => {
  const { d, calls, logs } = rig(t);
  await safeInterrupt(d, run({ harness: "claude-code" }));
  assert.deepEqual(calls, ["claude-code interrupt ses_claude"]);

  calls.length = 0;
  d.store.save(run({ harness: "claude-code" }));
  await startup(d);
  assert.deepEqual(calls, ["claude-code session ses_claude"], "its session is asked of Claude, not of the default");
  assert.equal(d.store.get("20261210T120000000Z-run1")?.phase, "building", "not blocked as gone");
  assert.ok(!logs.some((event) => event.msg === "run blocked"), JSON.stringify(logs));
});

test("a run that names no harness is reconciled against the default", async (t) => {
  const { d, calls } = rig(t);
  d.store.save(run({ session_id: "ses_opencode" }));
  await startup(d);
  assert.deepEqual(calls, ["opencode session ses_opencode"]);
});

test("a new instance of one harness wakes its runs only; the other harness's runs are left as they are", async (t) => {
  const { d, calls } = rig(t);
  d.state.data.server_instances = { opencode: "1", "claude-code": "0" };
  d.store.save(run({ harness: "claude-code" }));
  d.store.save(run({ run_id: "20261210T120000000Z-run2", thread: "o/a#2", branch: "agent/issue-2", session_id: "ses_opencode", harness: "opencode" }));
  await startup(d);
  assert.ok(calls.includes("claude-code prompt ses_claude"), `Claude's orphaned turn is woken: ${calls.join(", ")}`);
  assert.ok(!calls.some((call) => call.startsWith("opencode prompt")), `OpenCode's is not: ${calls.join(", ")}`);
  assert.deepEqual(d.state.data.server_instances, { opencode: "1", "claude-code": "1" });
});

test("a run's pricing: the default's runs follow its model check, another harness's keep their word from their start", () => {
  const d = { defaultHarness: "opencode", modelsUnpriced: true };
  assert.deepEqual(startedOn(d), { harness: "opencode", models_unpriced: true }, "a run started while the default is unpriced says so");
  assert.equal(runUnpriced(d, {}), true, "a run that names none follows the default");
  assert.equal(runUnpriced(d, { harness: "opencode" }), true);
  assert.equal(runUnpriced({ ...d, modelsUnpriced: false }, { harness: "opencode", models_unpriced: true }), false, "the default's word now");
  assert.equal(runUnpriced(d, { harness: "claude-code" }), false, "Claude's run started priced");
  assert.equal(runUnpriced({ ...d, modelsUnpriced: false }, { harness: "claude-code", models_unpriced: true }), true, "Claude's run started unpriced");
  assert.equal(runUnpriced(d, { harness: "claude-code", trigger: { override: "p/m", unpriced: false } as ActiveRun["trigger"] }), false, "an override's own answer");
});

test("status.json's runs say their harness: the record's, else the default's", (t) => {
  const { d } = rig(t);
  assert.equal(runStatus(d, run({ harness: "claude-code" })).harness, "claude-code");
  assert.equal(runStatus(d, run({})).harness, "opencode", "a run that names none is the default's");
  d.defaultHarness = undefined;
  assert.equal("harness" in runStatus(d, run({})), false, "none while the default is unnamed");
});
