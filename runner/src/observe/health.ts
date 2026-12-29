import { execFile } from "node:child_process";
import { existsSync, readdirSync, readFileSync, statfsSync, statSync } from "node:fs";
import { join } from "node:path";

import { configuredModel, loadConfig, modelStrings, resolveRoleModels, type Limits } from "../config.js";
import { readStatus, type StatusDoc } from "../state.js";
import type { HealthView, RefusalView, UnitState } from "./types.js";
import { trailsDir } from "./trail.js";

/** What the box looks like right now. Read-only; `systemctl show` is injected so tests run on fakes. */

export function readLimits(configPath: string): Limits | null {
  try {
    return loadConfig(configPath).limits;
  } catch {
    return null;
  }
}

/** The configured models, each role's (as agentd's check names them); null without a default model or a readable config. */
function configuredModels(configPath: string): Record<string, string> | null {
  try {
    const config = loadConfig(configPath);
    return configuredModel(config) ? modelStrings(resolveRoleModels(config)) : null;
  } catch {
    return null;
  }
}

export function parseUnitShow(name: string, text: string): UnitState {
  const fields = new Map<string, string>();
  for (const line of text.split("\n")) {
    const at = line.indexOf("=");
    if (at > 0) fields.set(line.slice(0, at), line.slice(at + 1).trim());
  }
  const since = fields.get("ActiveEnterTimestamp") ?? "";
  return { name, active_state: fields.get("ActiveState") || "unknown", sub_state: fields.get("SubState") || "unknown", since: since === "" || since === "n/a" ? null : since };
}

function systemctlShow(unit: string): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile("systemctl", ["show", "-p", "ActiveState,SubState,ActiveEnterTimestamp,TriggeredBy", "--", unit], { timeout: 2000, maxBuffer: 16 * 1024 }, (error, stdout) => {
      if (error) reject(error);
      else resolve(stdout);
    });
  });
}

export interface HealthDeps {
  stateDir: string;
  configPath: string;
  pausedPath: string;
  instancePath: string;
  harnessUnit?: string;
  /** The default harness's id (ABOX_HARNESS): the server agentd's runs connect to is its; "" or absent: none. */
  harness?: string;
  systemctl?: (unit: string) => Promise<string>;
  now?: () => number;
}

const DEFAULT_UNITS = ["abox-agentd.service", "abox-web.service"];

/**
 * The core's units the instance manifest lists, the harness's first. A service started by its own timer or path unit
 * rests `inactive (dead)` by design, so it is left out.
 */
function manifestUnits(path: string, harness: string): string[] {
  let units = DEFAULT_UNITS;
  try {
    const parsed = JSON.parse(readFileSync(path, "utf8")) as { units?: unknown };
    const listed = Array.isArray(parsed.units) ? parsed.units.filter((unit): unit is string => typeof unit === "string") : [];
    const timed = new Set(listed.flatMap((unit) => /\.(timer|path)$/.test(unit) ? [unit.slice(0, unit.lastIndexOf("."))] : []));
    const found = listed.filter((unit) => /^abox-[a-z0-9-]+\.service$/.test(unit) && !timed.has(unit.slice(0, -".service".length)));
    if (found.length > 0) units = found;
  } catch {
    // no manifest: the core's
  }
  return harness === "" ? units : [harness, ...units.filter((unit) => unit !== harness)];
}

/** A run's `.jsonl` and `.diff` count as one, aged by the newer (as `retention.ts`). Other names are not counted. */
export function trailSize(stateDir: string): { files: number; bytes: number; oldest: string | null } {
  let files = 0;
  let bytes = 0;
  const newest = new Map<string, number>();
  try {
    for (const name of readdirSync(trailsDir(stateDir))) {
      const kind = name.endsWith(".jsonl") ? "trail" : name.endsWith(".diff") ? "diff" : null;
      if (kind === null || name === "runs.jsonl") continue;
      try {
        const info = statSync(join(trailsDir(stateDir), name));
        if (!info.isFile()) continue;
        bytes += info.size;
        if (kind === "trail") files += 1;
        const run = name.slice(0, name.lastIndexOf("."));
        newest.set(run, Math.max(newest.get(run) ?? 0, info.mtimeMs));
      } catch {
        // pruned while listing
      }
    }
  } catch {
    // no trails directory yet
  }
  const oldest = newest.size === 0 ? null : Math.min(...newest.values());
  return { files, bytes, oldest: oldest === null ? null : new Date(oldest).toISOString() };
}

function disk(stateDir: string): HealthView["disk"] {
  try {
    const fs = statfsSync(stateDir);
    return { free_bytes: Number(fs.bavail) * Number(fs.bsize), total_bytes: Number(fs.blocks) * Number(fs.bsize) };
  } catch {
    return { free_bytes: null, total_bytes: null };
  }
}

function modelsOf(value: unknown): Record<string, string> | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return null;
  const out: Record<string, string> = {};
  for (const [role, model] of Object.entries(value).slice(0, 8)) if (typeof model === "string") out[role.slice(0, 40)] = model.slice(0, 120);
  return out;
}

/**
 * A service at rest that a socket starts on use (a harness's): `inactive` while a socket among its
 * `TriggeredBy` listens. systemd alone is asked, never the service (its socket would start it).
 */
async function idleOf(unit: UnitState, text: string, show: (unit: string) => Promise<string>): Promise<boolean> {
  if (unit.active_state !== "inactive") return false;
  const line = text.split("\n").find((l) => l.startsWith("TriggeredBy=")) ?? "";
  for (const socket of line.slice("TriggeredBy=".length).split(/\s+/).filter((name) => /^[\w@.-]+\.socket$/.test(name))) {
    try {
      if (parseUnitShow(socket, await show(socket)).active_state === "active") return true;
    } catch {
      // no answer: not idle
    }
  }
  return false;
}

/** The standby file's time (ISO), or null when it cannot be read. */
function standbySince(path: string): string | null {
  try {
    return statSync(path).mtime.toISOString();
  } catch {
    return null;
  }
}

export async function health(deps: HealthDeps): Promise<HealthView> {
  const now = deps.now?.() ?? Date.now();
  const status = readStatus(deps.stateDir);
  const limits = readLimits(deps.configPath);
  const show = deps.systemctl ?? systemctlShow;

  const units = await Promise.all(
    manifestUnits(deps.instancePath, deps.harnessUnit ?? "").map(async (name): Promise<UnitState> => {
      try {
        const text = await show(name);
        const unit = parseUnitShow(name, text);
        return (await idleOf(unit, text, show)) ? { ...unit, idle: true } : unit;
      } catch {
        return { name, active_state: "unknown", sub_state: "unknown", since: null };
      }
    }),
  );
  const heartbeat = typeof status?.heartbeat === "string" ? status.heartbeat : null;
  const heartbeatAge = heartbeat === null || Number.isNaN(Date.parse(heartbeat)) ? null : Math.max(0, Math.round((now - Date.parse(heartbeat)) / 1000));
  const paused = existsSync(deps.pausedPath);
  // When the standby began: the file's time (`standby on` keeps a file already there)
  const since = paused ? standbySince(deps.pausedPath) : null;
  const trails = trailSize(deps.stateDir);
  const space = disk(deps.stateDir);
  const rateUntil = typeof status?.rate_limited_until === "string" ? status.rate_limited_until : null;
  const rate_limit = rateUntil !== null && Date.parse(rateUntil) > now ? { until: rateUntil, attempts: status?.rate_limit_attempts ?? 0, scope: status?.rate_limit_scope ?? null } : null;
  const unpriced = Array.isArray(status?.unpriced_models) ? status.unpriced_models.filter((model): model is string => typeof model === "string") : [];
  const checked = modelsOf(status?.models);
  const problem = typeof status?.model_problem === "string" ? status.model_problem.slice(0, 500) : null;
  // agentd has not checked the models: paused before its start when its harness does not answer, or its harness idle
  // (it starts on use; agentd checks them at its first run): the configuration's models
  const unchecked = status?.models_unchecked === true || (paused && checked === null && problem === null);
  const configured = unchecked ? configuredModels(deps.configPath) : null;

  const view: HealthView = {
    generated_at: new Date(now).toISOString(),
    units,
    paused,
    ...(since !== null ? { standby_since: since } : {}),
    agentd: {
      state: typeof status?.state === "string" ? status.state.slice(0, 40) : "unknown",
      heartbeat,
      heartbeat_age_s: heartbeatAge,
      runs: (Array.isArray(status?.runs) ? status.runs.slice(0, 16) : []).flatMap((run) =>
        typeof run?.repo === "string" && typeof run.source === "string" && typeof run.thread === "string" && typeof run.phase === "string"
          ? [{ source: run.source.slice(0, 80), thread: run.thread.slice(0, 300), repo: run.repo.slice(0, 200), phase: run.phase.slice(0, 40) }]
          : [],
      ),
      error: typeof status?.error === "string" ? status.error.slice(0, 500) : null,
    },
    queue_len: typeof status?.queue_len === "number" ? status.queue_len : null,
    rate_limit,
    server: {
      url: typeof status?.server?.url === "string" ? status.server.url.slice(0, 200) : null,
      version: typeof status?.server?.version === "string" ? status.server.version.slice(0, 40) : null,
      pid: typeof status?.server?.pid === "number" ? status.server.pid : null,
      ...(deps.harness ? { harness: deps.harness } : {}),
    },
    disk: space,
    trails: {
      files: trails.files,
      bytes: trails.bytes,
      oldest: trails.oldest,
      errors: typeof status?.trail_errors === "number" ? status.trail_errors : null,
      max_bytes: limits && limits.trail_max_mb > 0 ? limits.trail_max_mb * 1024 * 1024 : null,
    },
    models: configured ?? checked,
    ...(configured !== null ? { models_unchecked: true } : {}),
    model_problem: problem,
    unpriced_models: unpriced,
    ...owedOf(status),
    ...refusalsOf(status),
    warnings: [],
  };
  view.warnings = warningsOf(view);
  return view;
}

export function warningsOf(view: HealthView): string[] {
  const warnings: string[] = [];
  for (const unit of view.units) {
    if (unit.active_state !== "active" && unit.idle !== true) warnings.push(`${unit.name} is ${unit.active_state} (${unit.sub_state}).`);
  }
  if (view.agentd.state === "error" && view.agentd.error) warnings.push(`agentd reports an error: ${view.agentd.error}`);
  if (view.agentd.heartbeat_age_s !== null && view.agentd.heartbeat_age_s > 90 && !view.paused) {
    warnings.push(`agentd has not written a heartbeat for ${view.agentd.heartbeat_age_s} seconds.`);
  }
  if (view.model_problem) warnings.push(`No usable model: ${view.model_problem}`);
  if (view.rate_limit) warnings.push(`A rate limit: discovery is waiting until ${view.rate_limit.until}.`);
  if (view.trails.errors) warnings.push(`${view.trails.errors} trail write ${view.trails.errors === 1 ? "error" : "errors"} since agentd started: the web UI may miss steps of a run.`);
  if (view.unpriced_models.length > 0) warnings.push(`No price for ${view.unpriced_models.join(", ")}: its cost shows as $0 and no cost limit applies to it.`);
  if (view.trails.max_bytes !== null && view.trails.bytes > view.trails.max_bytes) warnings.push("The trails directory is over its size cap; the next daily prune shrinks it.");
  const { free_bytes, total_bytes } = view.disk;
  if (free_bytes !== null && total_bytes !== null && total_bytes > 0 && (free_bytes < 1024 ** 3 || free_bytes / total_bytes < 0.05)) {
    warnings.push(`The state directory's disk has ${(free_bytes / 1024 ** 3).toFixed(1)} GiB free.`);
  }
  if (view.restart_owed) warnings.push(`${restartOwedLine(view.restart_owed, view.agentd.runs)}: new runs wait.`);
  if (view.reload_refused) warnings.push(`agentd: ${view.reload_refused}; it keeps the values it had.`);
  if (view.paused) warnings.push("The box is on standby (sudo abox standby off ends it).");
  return warnings;
}

/** As `abox status` says it: the units, then the runs they wait for (a waiting run holds no session). */
function restartOwedLine(units: string[], runs: Array<{ phase: string | null }>): string {
  const n = runs.filter((run) => run.phase !== "waiting").length;
  return `restart owed${units.length > 0 ? `: ${units.join(", ")}` : ""} (${n} ${n === 1 ? "run" : "runs"} running)`;
}

/** The restarts owed (bounded) and the refused reload's words, each only while there is one. */
export function owedOf(status: StatusDoc | null): { restart_owed?: string[]; reload_refused?: string } {
  const out: { restart_owed?: string[]; reload_refused?: string } = {};
  const owed = status?.restart_owed;
  if (Array.isArray(owed)) out.restart_owed = owed.filter((unit): unit is string => typeof unit === "string").slice(0, 16).map((unit) => unit.slice(0, 200));
  const refused = status?.reload?.error;
  if (typeof refused === "string" && refused !== "") out.reload_refused = refused.slice(0, 500);
  return out;
}

/** agentd's refusals of people not on the people list, each checked and cut; present only when any. */
export function refusalsOf(status: StatusDoc | null): Pick<HealthView, "refusals"> {
  const text = (value: unknown, max: number): string | null => (typeof value === "string" && value !== "" ? value.slice(0, max) : null);
  const refusals: RefusalView[] = [];
  for (const entry of Array.isArray(status?.refusals) ? status.refusals.slice(0, 20) : []) {
    const at = text(entry?.at, 40);
    const person = text(entry?.person, 200);
    const thread = text(entry?.thread, 300);
    if (at === null || person === null || thread === null) continue;
    const repo = text(entry.repo, 200);
    refusals.push({ at, person, name: text(entry.name, 200) ?? "", thread, ...(repo !== null ? { repo } : {}) });
  }
  return refusals.length > 0 ? { refusals } : {};
}
