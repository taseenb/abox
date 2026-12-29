/**
 * While root's `restart-owed` lists a unit the runs use, admission queues new runs. Once none is in flight agentd
 * writes `idle`: root's `abox-restart-owed.path` starts the restarts, which trust neither file and read status.json
 * themselves, so the status is written first.
 */
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { errorMessage, nowIso } from "../util.js";
import { restartOwed } from "./admission.js";
import type { Deps } from "./deps.js";
import { holdsSlot } from "./runstore.js";
import { writeBoxStatus } from "./status.js";
import { harnessOfRun } from "./harnesses.js";

const IDLE = "idle";

export function idlePath(d: Pick<Deps, "paths">): string {
  return join(d.paths.stateDir, IDLE);
}

/** The units the owed file lists; null when none is owed. A file that is not abox's JSON is still owed, unnamed. */
export function readRestartOwed(file: string, harness: string): string[] | null {
  let text: string;
  try {
    text = readFileSync(file, "utf8");
  } catch {
    return existsSync(file) ? [] : null;
  }
  let units: unknown;
  try {
    units = (JSON.parse(text) as { units?: unknown } | null)?.units;
  } catch {
    return [];
  }
  if (!Array.isArray(units)) return [];
  type Owed = { unit: string; as?: unknown };
  const rank = (unit: Owed): number => (unit.as === "agents" ? 2 : harness !== "" && unit.unit === harness ? 0 : 1);
  return (units as unknown[])
    .filter((unit): unit is Owed => typeof (unit as { unit?: unknown } | null)?.unit === "string" && (unit as Owed).unit !== "")
    .map((unit, n) => ({ unit, n }))
    .sort((a, b) => rank(a.unit) - rank(b.unit) || a.n - b.n)
    .map(({ unit }) => (unit.as === "agents" ? `${unit.unit.replace(/\.service$/, "")} (agents)` : unit.unit).slice(0, 200));
}

/**
 * The runs that hold a session on the server: every one but a waiting run (root counts the same in status.json); with
 * `harness`, those on that harness only.
 */
export function runsOnTheServer(d: Deps, harness?: string): number {
  return d.store.list().filter((run) => holdsSlot(run) && (harness === undefined || harnessOfRun(d, run) === harness)).length;
}

/** At an unpaused tick's end: rings once while a restart is owed and nothing is in flight. True when it rang. */
export function signalIdle(d: Deps): boolean {
  if (!restartOwed(d) || runsOnTheServer(d) > 0 || d.steps.size > 0) return false;
  const file = idlePath(d);
  if (existsSync(file)) return false;
  writeBoxStatus(d);
  try {
    writeFileSync(file, `${nowIso()}\n`, { mode: 0o600 });
  } catch (error) {
    d.log({ level: "warn", msg: "could not write the idle signal for the owed restarts", file, error: errorMessage(error) });
    return false;
  }
  d.log({ level: "info", msg: "no run in flight: the owed restarts may go", file });
  return true;
}
