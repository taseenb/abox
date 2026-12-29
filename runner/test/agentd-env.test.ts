/**
 * agentd's environment (`agentd-env.ts`): each variable it reads, the defaults it falls back to, and the tuning it
 * leaves to `makeTuning`. And a daemon composed by the tests' `testExternal` with none of the fields agentd always
 * gives runs a tick.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { envOptions, type EnvOptions } from "../src/agentd-env.js";
import type { AgentdConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Tuning } from "../src/daemon/deps.js";
import { startDaemon } from "../src/daemon/loop.js";
import { DEFAULT_WORKSPACE_SOCKET } from "../src/workspace.js";
import { testExternal } from "./fake-ports.js";

test("with nothing set: the box's paths under HOME and /etc/abox, and every tuning default makeTuning's", () => {
  const env = envOptions({ HOME: "/home/agentd" });
  assert.deepEqual(env, {
    paths: {
      home: "/home/agentd",
      stateDir: "/home/agentd/.local/state/abox",
      config: "/etc/abox/config.json",
      workspace: "/home/agentd/workspace",
      repos: "/home/agentd/repos",
      status: "/home/agentd/.local/state/abox/status.json",
      workspaceSocket: DEFAULT_WORKSPACE_SOCKET,
    },
    files: {
      providerEnv: "/etc/abox/provider-env",
      paused: "/etc/abox/STANDBY",
      restartOwed: "/etc/abox/restart-owed",
      projectRenames: "/etc/abox/project-renames.json",
      capacity: "/etc/abox/capacity.json",
      meminfo: "/proc/meminfo",
      repoEnv: "/etc/abox/repo-env",
      proxyEnv: "/etc/abox/proxy/env",
    },
    headroom: { memory: 3 * 1024 ** 3, disk: 10 * 1024 ** 3 },
    tuning: {},
    testRemote: undefined,
    harnessUnit: "",
  } satisfies EnvOptions);
  assert.deepEqual(makeTuning(envOptions({}).tuning), makeTuning());
  assert.equal(envOptions({}).paths.home, "");
});

test("each variable is read into its option", () => {
  const cases: Array<[string, string, (env: EnvOptions) => unknown, unknown]> = [
    ["HOME", "/h", (e) => [e.paths.home, e.paths.workspace, e.paths.repos], ["/h", "/h/workspace", "/h/repos"]],
    ["ABOX_AGENTD_STATE", "/s", (e) => [e.paths.stateDir, e.paths.status], ["/s", "/s/status.json"]],
    ["ABOX_AGENTD_CONFIG", "/c.json", (e) => e.paths.config, "/c.json"],
    ["ABOX_AGENTD_WORKSPACE", "/w", (e) => e.paths.workspace, "/w"],
    ["ABOX_AGENTD_REPOS", "/r", (e) => e.paths.repos, "/r"],
    ["ABOX_AGENTD_STATUS", "/st.json", (e) => e.paths.status, "/st.json"],
    ["ABOX_AGENTD_WORKSPACE_SOCKET", " /run/ws ", (e) => e.paths.workspaceSocket, "/run/ws"],
    ["ABOX_PROVIDER_ENV", "/pe", (e) => e.files.providerEnv, "/pe"],
    ["ABOX_AGENTD_STANDBY", "/p", (e) => e.files.paused, "/p"],
    ["ABOX_AGENTD_RESTART_OWED", "/ro", (e) => e.files.restartOwed, "/ro"],
    ["ABOX_CAPACITY_FILE", "/cap.json", (e) => e.files.capacity, "/cap.json"],
    ["ABOX_MEMINFO", "/mi", (e) => e.files.meminfo, "/mi"],
    ["ABOX_REPO_ENV_DIR", "/re", (e) => e.files.repoEnv, "/re"],
    ["ABOX_PROXY_ENV", "/px", (e) => e.files.proxyEnv, "/px"],
    ["ABOX_AGENTD_HEADROOM_MEM_GIB", "2", (e) => e.headroom.memory, 2 * 1024 ** 3],
    ["ABOX_AGENTD_HEADROOM_DISK_GIB", "5", (e) => e.headroom.disk, 5 * 1024 ** 3],
    ["ABOX_AGENTD_GIT_REMOTE", "/tmp/{owner}/{name}.git", (e) => e.testRemote, "/tmp/{owner}/{name}.git"],
  ];
  for (const [name, value, read, want] of cases) {
    assert.deepEqual(read(envOptions({ [name]: value })), want, name);
  }
  assert.equal(envOptions({ ABOX_AGENTD_WORKSPACE_SOCKET: "  " }).paths.workspaceSocket, DEFAULT_WORKSPACE_SOCKET);
});

test("each tuning variable sets its value alone; makeTuning holds the defaults of the rest", () => {
  const vars: Array<[string, keyof Tuning]> = [
    ["ABOX_AGENTD_TICK_MS", "tickMs"],
    ["ABOX_AGENTD_DISCOVERY_EVERY_TICKS", "discoveryEveryTicks"],
    ["ABOX_AGENTD_TRIAGE_TIMEOUT_MS", "triageTimeoutMs"],
    ["ABOX_AGENTD_RECOVERY_GRACE_MS", "recoveryGraceMs"],
    ["ABOX_AGENTD_REVIEW_STEER_TICKS", "reviewSteerTicks"],
    ["ABOX_AGENTD_RATE_LIMIT_BASE_MS", "rateLimitBaseMs"],
    ["ABOX_AGENTD_RATE_LIMIT_MAX_MS", "rateLimitMaxMs"],
    ["ABOX_AGENTD_AUTH_BACKOFF_MS", "authBackoffMs"],
    ["ABOX_AGENTD_EXPLORE_MS", "exploreMs"],
  ];
  for (const [name, key] of vars) {
    // above every default, so no bound of makeTuning moves it
    const tuning = envOptions({ [name]: "987654321" }).tuning;
    assert.deepEqual(tuning, { [key]: 987654321 }, name);
    assert.equal(makeTuning(tuning)[key], 987654321, name);
  }
});

/** The fields agentd always gives and a test may leave to `testExternal`. */
const DEFAULTED = ["sources", "bound", "health", "daemonSecrets", "held", "values", "capacity", "restartOwed", "reloader", "reloaded", "exit"];

test("a daemon of testExternal's defaults runs a tick", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-env-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const logs: Array<Record<string, unknown>> = [];
  const given = {
    config: {
      repos: [],
      limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_parallel_runs: "auto" },
      mentions: { prefix: "/abox" },
    } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos"), statusPath: join(dir, "status.json") },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    host: new Proxy({}, { get: () => async () => { throw new Error("no repo host in this test"); } }),
    isPaused: () => false,
    log: (event: Record<string, unknown>) => void logs.push(event),
    now: () => Date.parse("2026-11-27T12:00:00Z"),
    tuning: makeTuning({ tickMs: 10 }),
  };
  assert.deepEqual(DEFAULTED.filter((name) => name in given), []);
  const d = makeDeps(testExternal(given));
  await startDaemon(d).run({ once: true });
  assert.deepEqual(logs.filter((event) => event.level === "error"), []);
  assert.ok(existsSync(join(dir, "status.json")), "the tick wrote its status");
  assert.equal(d.bound().host, "host");
  assert.equal(d.store.slots, 1);
});
