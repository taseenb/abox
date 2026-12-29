/**
 * agentd wakes no idle harness: a harness's service starts on its first use and ends itself when idle, so
 * agentd asks systemd whether it runs (unitstate.ts), never the harness. While it is idle the default's model check
 * waits (at the start, a reload, while paused): the status says the models are unchecked, and the first work on it (a
 * new run, a waiting run's start, a run found at the start) checks them first, starting it. The instance check asks
 * only the harnesses a polled run holds a session on, and a new instance of one the check before did not ask is
 * recorded, not taken for a restart.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { neutralSession } from "./harness-fixtures.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import type { AgentRuntime } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { checkServerInstances } from "../src/daemon/instances.js";
import { checkModelsAgain, modelsBeforeWork } from "../src/daemon/modelsowed.js";
import { startup } from "../src/daemon/recovery.js";
import { pollRun } from "../src/daemon/poll.js";
import { harnessOfWork } from "../src/daemon/runharness.js";
import { writeBoxStatus } from "../src/daemon/status.js";
import type { ModelCheck } from "../src/modelcheck.js";
import { MODELS_DEFERRED, startModelCheck } from "../src/modelstart.js";
import type { ActiveRun } from "../src/state.js";
import { unitAwake } from "../src/unitstate.js";
import { sourcesOf, testExternal } from "./fake-ports.js";

const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const CONFIG = {
  repos: [REPO],
  limits: { max_fix_loops: 3, max_cost_per_run_usd: 0, max_cost_per_day_usd: 0, trail_retention_days: 30, trail_max_mb: 0 },
  mentions: { prefix: "/abox" },
  model: "p/m",
  small_model: "p/m",
  roles: {},
  providerEnv: [],
  projects: [],
} as unknown as AgentdConfig;

interface Rig {
  d: Deps;
  /** Every request to a harness, `NAME OP`. */
  calls: string[];
  logs: Array<Record<string, unknown>>;
  /** What systemd says of the default's unit. */
  awake: { now: boolean };
  /** Each harness's instance its health answers. */
  instance: Record<string, string>;
  /** The model check's answer: a throw is a harness that does not answer. */
  check: { fails: boolean };
}

function fakeHarness(name: string, rig: Pick<Rig, "calls" | "instance">): AgentRuntime {
  return {
    health: async () => {
      rig.calls.push(`${name} health`);
      return { status: "ok", harness: name, version: "1", instance: rig.instance[name] ?? "1", ready: true, problems: [] };
    },
    session: async ({ id }: { id: string }) => {
      rig.calls.push(`${name} session`);
      return neutralSession({ id, created: 1, updated: 2, idle: 1, state: "busy", busy: 2 });
    },
    permissions: async () => ({ permissions: [] }),
    prompt: async () => {
      rig.calls.push(`${name} prompt`);
      return {};
    },
    cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
    messages: async () => ({ messages: [], next: null }),
  } as unknown as AgentRuntime;
}

function run(fields: Partial<ActiveRun>): ActiveRun {
  return {
    run_id: "20261210T120000000Z-run1", source: "a", thread: "o/a#1", repo: "o/a", title: "A feature", phase: "building", session_id: "ses_1",
    branch: "agent/issue-1", base: "main", change: null, started_at: new Date().toISOString(), timeout_at: new Date(Date.now() + 3_600_000).toISOString(),
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null, resume_sent: false,
    wake_at: null, prompt_queued: true, harness: "opencode", ...fields,
  } as ActiveRun;
}

/** A box whose default is OpenCode beside Claude; `deferred`: agentd started with its harness idle. */
function rig(t: { after: (fn: () => void) => void }, deferred: boolean): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-idle-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, "repos", "o__a.git"), { recursive: true });
  writeFileSync(join(dir, "repos", "o__a.git", "HEAD"), "ref: refs/heads/main\n");
  const git = { tryRun: async () => ({ code: 0, stdout: "", stderr: "" }), run: async () => ({ code: 0, stdout: "", stderr: "" }) };
  const r = { calls: [], logs: [], awake: { now: !deferred }, instance: { opencode: "1", "claude-code": "1" }, check: { fails: false } } as unknown as Rig;
  const others = new Map<string, AgentRuntime>([["claude-code", fakeHarness("claude-code", r)]]);
  const own = fakeHarness("opencode", r);
  r.d = makeDeps(testExternal({
    config: CONFIG,
    paths: { stateDir: join(dir, "state"), statusPath: join(dir, "status.json"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(fakeEvents({ name: "a" })),
    bound: () => ({ host: "a", sources: ["a"] }),
    host: fakeRepoHost(),
    git: { forRepo: () => git },
    workspace: null,
    server: { url: "unix:/run/abox-svc/agent-harness-1/opencode.sock", version: deferred ? "unknown" : "1", pid: deferred ? 0 : 1 },
    harness: { instance: deferred ? "" : "1" },
    runtime: own,
    defaultHarness: "opencode",
    runtimeOf: (id: string) => others.get(id) ?? assert.fail(`no harness ${id}`),
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails"), writeDiff: () => false },
    models: deferred ? null : resolveRoleModels(CONFIG),
    modelProblem: null,
    modelCheckDeferred: deferred,
    reloader: {
      paths: { config: join(dir, "config.json"), capacity: join(dir, "capacity.json"), providerEnv: join(dir, "provider-env") },
      awake: async () => r.awake.now,
      checkModels: async (config: AgentdConfig): Promise<ModelCheck> => {
        r.calls.push("opencode models");
        if (r.check.fails) throw new Error("the harness did not answer");
        // asking the harness starts it
        r.awake.now = true;
        return { server: { version: "1", pid: 0, instance: r.instance.opencode ?? "1" }, models: resolveRoleModels(config), problem: null, unpriced: false };
      },
      headroom: () => null,
      hold: () => {},
    },
    isPaused: () => false,
    log: (event: Record<string, unknown>) => void r.logs.push(event),
    now: () => Date.now(),
    tuning: makeTuning({ tickMs: 1 }),
  }));
  r.d.state.data.server_instances = { opencode: "1" };
  return r;
}

const statusOf = (d: Deps): Record<string, unknown> => JSON.parse(readFileSync(d.paths.statusPath ?? "", "utf8")) as Record<string, unknown>;

test("systemd's word: running, starting or reloading is awake; anything else is not; no unit or no answer: awake", async () => {
  const says = (state: string) => async () => state;
  for (const state of ["active", "activating", "reloading"]) assert.equal(await unitAwake("abox-opencode.service", says(state)), true, state);
  for (const state of ["inactive", "failed", "deactivating", ""]) assert.equal(await unitAwake("abox-opencode.service", says(state)), false, state);
  assert.equal(await unitAwake("", says("inactive")), true, "no unit known: asked");
  assert.equal(await unitAwake("abox-opencode.service", async () => Promise.reject(new Error("no systemctl"))), true);
});

test("the start: an idle harness is asked nothing, its check deferred; an awake one is checked", async () => {
  const calls: string[] = [];
  const harness = {
    health: async () => (calls.push("health"), { status: "ok", harness: "h", version: "1", instance: "9", ready: true, problems: [] }),
    models: async () => (calls.push("models"), { problems: [] }),
  };
  const logs: Array<Record<string, unknown>> = [];
  const options = { unit: "abox-opencode.service", url: "unix:/s", secrets: [], log: (event: Record<string, unknown>) => void logs.push(event) };
  const idle = await startModelCheck(harness as never, CONFIG, { ...options, awake: async () => false });
  assert.deepEqual([idle.deferred, idle.models, idle.problem, idle.server.instance, calls], [true, null, null, "", []]);
  assert.equal(logs[0]?.msg, MODELS_DEFERRED);
  const awake = await startModelCheck(harness as never, CONFIG, { ...options, awake: async () => true });
  assert.deepEqual([awake.deferred, awake.server.instance, calls], [false, "9", ["health", "models"]]);
  assert.equal(logs.at(-1)?.msg, "harness server ready");
});

test("a reload while the harness is idle checks nothing: deferred, said once; the status says the models are unchecked", async (t) => {
  const r = rig(t, false);
  r.awake.now = false;
  await checkModelsAgain(r.d);
  await checkModelsAgain(r.d);
  assert.deepEqual(r.calls, [], "the harness is not started for its models");
  assert.equal(r.d.reload.checkDeferred, true);
  assert.equal(r.d.reload.checkOwed, false, "new work is not held for it: its first run checks");
  assert.equal(r.logs.filter((event) => event.msg === MODELS_DEFERRED).length, 1);
  writeBoxStatus(r.d);
  assert.equal(statusOf(r.d).models_unchecked, true);
  r.awake.now = true;
  await checkModelsAgain(r.d);
  assert.deepEqual([r.calls, r.d.reload.checkDeferred], [["opencode models"], false], "awake again: checked");
  writeBoxStatus(r.d);
  assert.equal(statusOf(r.d).models_unchecked, undefined);
});

test("work on the default checks its deferred models first (starting it); another harness's work does not", async (t) => {
  const r = rig(t, true);
  assert.equal(await modelsBeforeWork(r.d, "claude-code"), true);
  assert.deepEqual(r.calls, []);
  const chosen = await harnessOfWork(r.d, REPO, { source: "a", thread: "o/a#1" } as never, "/abox go");
  assert.equal(chosen.kind, "ok");
  assert.deepEqual(r.calls, ["opencode models"]);
  assert.equal(r.d.reload.checkDeferred, false);
  assert.ok(r.d.models !== null, "its models are known now");
  assert.equal(await modelsBeforeWork(r.d, "opencode"), true);
  assert.deepEqual(r.calls, ["opencode models"], "checked once");
});

test("work on the default whose deferred check fails waits: it throws, and the check stays owed", async (t) => {
  const r = rig(t, true);
  r.check.fails = true;
  await assert.rejects(harnessOfWork(r.d, REPO, { source: "a", thread: "o/a#1" } as never, "/abox go"), /did not answer the model check/);
  assert.deepEqual([r.d.reload.checkDeferred, r.d.reload.checkOwed], [true, true]);
});

test("the start with the default idle: a waiting run's harness and the default are asked nothing", async (t) => {
  const r = rig(t, true);
  r.d.store.save(run({ phase: "waiting", session_id: "pending", harness: "claude-code" }));
  await startup(r.d);
  assert.deepEqual(r.calls, [], "nothing woken");
  assert.deepEqual(r.d.state.data.server_instances, { opencode: "1" });
  assert.equal(r.d.reload.checkDeferred, true);
});

test("the start with the default idle and a run holding a session on it: its models are checked, its restart seen", async (t) => {
  const r = rig(t, true);
  r.instance.opencode = "2";
  r.d.store.save(run({}));
  await startup(r.d);
  assert.equal(r.calls[0], "opencode models", `its models first: ${r.calls.join(", ")}`);
  assert.equal(r.d.reload.checkDeferred, false);
  assert.equal(r.d.state.data.server_instances.opencode, "2");
  assert.ok(r.calls.includes("opencode prompt"), `its orphaned turn is woken: ${r.calls.join(", ")}`);
});

test("the instance check: waiting runs' harnesses are not asked; a new instance the last check did not ask is recorded", async (t) => {
  const r = rig(t, false);
  const waiting = run({ phase: "waiting", session_id: "pending" });
  assert.deepEqual([...(await checkServerInstances(r.d, [waiting]))], []);
  assert.deepEqual(r.calls, [], "a waiting run holds no session: its harness may sleep");
  // the harness ended idle and started again for a new run's session: no run felt it
  r.instance.opencode = "2";
  const polled = run({});
  assert.deepEqual([...(await checkServerInstances(r.d, [polled]))], [], "no restart under a run");
  assert.equal(r.d.state.data.server_instances.opencode, "2");
  assert.ok(r.logs.some((event) => event.msg === "server pid recorded" && event.instance === "2"));
  assert.ok(!r.logs.some((event) => event.msg === "server restarted while a run was active"));
  // asked the tick before: a new instance now is a restart under the run
  r.instance.opencode = "3";
  assert.deepEqual([...(await checkServerInstances(r.d, [polled]))], ["opencode"]);
  assert.ok(r.logs.some((event) => event.msg === "server restarted while a run was active" && event.instance === "3"));
});

test("the instance check: a harness asked last time whose only run is now inside a step is still taken as asked", async (t) => {
  const r = rig(t, false);
  const polled = run({});
  r.d.store.save(polled);
  await checkServerInstances(r.d, [polled]);
  r.d.steps.start(polled.run_id, () => new Promise(() => {}), "verifying");
  await checkServerInstances(r.d, []);
  assert.deepEqual([...r.d.instances.checked], ["opencode"], "carried while its run is in a step");
  r.instance.opencode = "2";
  assert.deepEqual([...(await checkServerInstances(r.d, [polled]))], ["opencode"], "a restart during the step is one under the run");
  r.d.store.save({ ...polled, phase: "waiting" });
  await checkServerInstances(r.d, []);
  assert.deepEqual([...r.d.instances.checked], [], "no run holds a session: forgotten");
});

test("a restart wakes a turn that started on an older instance only: a step's next turn on a harness that idled out is not woken", async (t) => {
  const r = rig(t, false);
  // the harness ended idle during the step; the next turn started it again and the check recorded its new instance
  r.d.state.data.server_instances.opencode = "2";
  const fresh = run({ turn_instance: "2" });
  r.d.store.save(fresh);
  await pollRun(r.d, fresh, true, undefined);
  assert.ok(!r.calls.includes("opencode prompt"), `a turn on the instance now is not woken: ${r.calls.join(", ")}`);
  assert.equal(r.d.store.get(fresh.run_id)?.resume_sent, false);
  // a turn on the instance before the restart is an orphan: woken once
  const orphan = run({ turn_instance: "1" });
  r.d.store.save(orphan);
  await pollRun(r.d, orphan, true, undefined);
  assert.deepEqual(r.calls.filter((call) => call === "opencode prompt"), ["opencode prompt"]);
  assert.equal(r.d.store.get(orphan.run_id)?.resume_sent, true);
  // a turn with no instance recorded (the harness did not say) is woken too
  const unknown = run({ run_id: "20261210T120000000Z-run2", thread: "o/a#2" });
  r.d.store.save(unknown);
  await pollRun(r.d, unknown, true, undefined);
  assert.equal(r.d.store.get(unknown.run_id)?.resume_sent, true);
});
