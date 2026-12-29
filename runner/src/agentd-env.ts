/**
 * What agentd reads from its environment, in one place: its paths, the root-owned files it reads, the harness server,
 * the live headroom check's needs and the tuning the environment sets (`makeTuning` holds every default).
 */
import { join } from "node:path";

import type { Tuning } from "./daemon/deps.js";
import { harnessUnitOf } from "./config.js";
import { DEFAULT_WORKSPACE_SOCKET } from "./workspace.js";

export interface EnvOptions {
  /** The box's harness's unit (ABOX_HARNESS_UNIT, its manifest's: harnessUnitOf); "" none. */
  harnessUnit: string;
  paths: {
    home: string;
    stateDir: string;
    config: string;
    workspace: string;
    /** agentd's own bare repositories: the only place its git runs. */
    repos: string;
    status: string;
    workspaceSocket: string;
  };
  files: {
    /** Root-owned, non-secret: variable names only. */
    providerEnv: string;
    paused: string;
    /** Root's: the units whose restart waits for the runs in flight while it exists (daemon/restartowed.ts). */
    restartOwed: string;
    /** Root's: the projects' renames, which the thread records follow (daemon/renames.ts). */
    projectRenames: string;
    capacity: string;
    meminfo: string;
    repoEnv: string;
    proxyEnv: string;
  };
  /** What the live headroom check needs free, in bytes. */
  headroom: { memory: number; disk: number };
  tuning: Partial<Tuning>;
  /** Tests only: a local git remote template (`{owner}`, `{name}`); anything else and agentd does not start. */
  testRemote: string | undefined;
}

/** The tuning each variable sets, when set. */
const TUNING_VARS: ReadonlyArray<[string, keyof Tuning]> = [
  ["ABOX_AGENTD_TICK_MS", "tickMs"],
  ["ABOX_AGENTD_DISCOVERY_EVERY_TICKS", "discoveryEveryTicks"],
  ["ABOX_AGENTD_TRIAGE_TIMEOUT_MS", "triageTimeoutMs"],
  ["ABOX_AGENTD_RECOVERY_GRACE_MS", "recoveryGraceMs"],
  // ticks after the review-limit steer before the lead is interrupted
  ["ABOX_AGENTD_REVIEW_STEER_TICKS", "reviewSteerTicks"],
  ["ABOX_AGENTD_RATE_LIMIT_BASE_MS", "rateLimitBaseMs"],
  ["ABOX_AGENTD_RATE_LIMIT_MAX_MS", "rateLimitMaxMs"],
  ["ABOX_AGENTD_AUTH_BACKOFF_MS", "authBackoffMs"],
  ["ABOX_AGENTD_DEBOUNCE_MS", "debounceMs"],
  ["ABOX_AGENTD_DEBOUNCE_MAX_MS", "debounceMaxMs"],
  ["ABOX_AGENTD_EXPLORE_MS", "exploreMs"],
];

const GIB = 1024 ** 3;

export function envOptions(env: NodeJS.ProcessEnv): EnvOptions {
  const home = env.HOME ?? "";
  const stateDir = env.ABOX_AGENTD_STATE ?? join(home, ".local/state/abox");
  const tuning: Partial<Tuning> = {};
  for (const [name, key] of TUNING_VARS) {
    const value = env[name];
    if (value !== undefined) tuning[key] = Number(value);
  }
  return {
    harnessUnit: harnessUnitOf(env),
    paths: {
      home,
      stateDir,
      config: env.ABOX_AGENTD_CONFIG ?? "/etc/abox/config.json",
      workspace: env.ABOX_AGENTD_WORKSPACE ?? join(home, "workspace"),
      repos: env.ABOX_AGENTD_REPOS ?? join(home, "repos"),
      status: env.ABOX_AGENTD_STATUS ?? join(stateDir, "status.json"),
      workspaceSocket: (env.ABOX_AGENTD_WORKSPACE_SOCKET ?? "").trim() || DEFAULT_WORKSPACE_SOCKET,
    },
    files: {
      providerEnv: env.ABOX_PROVIDER_ENV ?? "/etc/abox/provider-env",
      paused: env.ABOX_AGENTD_STANDBY ?? "/etc/abox/STANDBY",
      restartOwed: env.ABOX_AGENTD_RESTART_OWED ?? "/etc/abox/restart-owed",
      projectRenames: env.ABOX_AGENTD_PROJECT_RENAMES ?? "/etc/abox/project-renames.json",
      capacity: env.ABOX_CAPACITY_FILE ?? "/etc/abox/capacity.json",
      meminfo: env.ABOX_MEMINFO ?? "/proc/meminfo",
      repoEnv: env.ABOX_REPO_ENV_DIR ?? "/etc/abox/repo-env",
      proxyEnv: env.ABOX_PROXY_ENV ?? "/etc/abox/proxy/env",
    },
    headroom: {
      memory: Number(env.ABOX_AGENTD_HEADROOM_MEM_GIB ?? 3) * GIB,
      disk: Number(env.ABOX_AGENTD_HEADROOM_DISK_GIB ?? 10) * GIB,
    },
    tuning,
    testRemote: env.ABOX_AGENTD_GIT_REMOTE,
  };
}
