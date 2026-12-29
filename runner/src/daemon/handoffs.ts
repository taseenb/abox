/**
 * The handoffs a task's lead sessions wrote, kept for its next sessions and the views: each field masked,
 * `handoffs/<task id>/<N>.json` in agentd's state folder (`0600`), the last 20 kept, the folder gone with the record.
 */
import { mkdirSync, readdirSync, readFileSync, renameSync, rmSync } from "node:fs";
import { join } from "node:path";
import type { Handoff } from "../../../contracts/agent-harness@1/types.js";
import { redact } from "../util.js";
import type { Deps } from "./deps.js";
import { sweepTasks, taskPath, writeTaskFile, type StateDirOf, type TaskRef } from "./taskfile.js";

/** The handoffs a task keeps. */
export const HANDOFFS_KEPT = 20;

/** Why the session handed off: past its point, or the core asked, or none known. */
type HandoffReason = "point" | "pause" | "budget" | "limit" | "answers" | "confirm" | "push" | "none";

interface StoredHandoff {
  /** The task's session number that wrote it. */
  session: number;
  at: string;
  run: string;
  reason: HandoffReason;
  fields: Handoff;
}

function rootOf(d: StateDirOf): string {
  return join(d.paths.stateDir, "handoffs");
}

export function handoffsDir(d: StateDirOf, at: TaskRef): string {
  return taskPath(rootOf(d), at);
}

/** Every field masked with the run's secret values (as a trail is). */
function maskHandoff(handoff: Handoff, values: readonly string[]): Handoff {
  const out: Record<string, unknown> = {};
  for (const [field, value] of Object.entries(handoff)) {
    out[field] = Array.isArray(value) ? value.map((item) => redact(String(item), values)) : redact(String(value), values);
  }
  return out as unknown as Handoff;
}

/**
 * Writes the handoff masked with `values` (the run's secrets, `context.ts`'s `secrets`; `0600`, replaced whole), keeps
 * the newest 20 and drops the folders of ended records.
 */
export function storeHandoff(d: Pick<Deps, "paths" | "state">, at: TaskRef, entry: StoredHandoff, values: readonly string[]): void {
  const dir = handoffsDir(d, at);
  writeTaskFile(join(dir, `${entry.session}.json`), { ...entry, fields: maskHandoff(entry.fields, values) });
  pruneHandoffs(dir);
  sweepTasks(d, rootOf(d), at);
}

function numbersIn(dir: string): number[] {
  let names: string[];
  try {
    names = readdirSync(dir);
  } catch {
    return [];
  }
  return names
    .map((name) => /^(\d+)\.json$/.exec(name))
    .filter((match): match is RegExpExecArray => match !== null)
    .map((match) => Number(match[1]))
    .sort((a, b) => a - b);
}

function pruneHandoffs(dir: string): void {
  const numbers = numbersIn(dir);
  for (const n of numbers.slice(0, Math.max(0, numbers.length - HANDOFFS_KEPT))) rmSync(join(dir, `${n}.json`), { force: true });
}

/** The task's stored handoff numbered `n` (newest when none), or null. */
export function readHandoff(d: StateDirOf, at: TaskRef, n?: number): StoredHandoff | null {
  const dir = handoffsDir(d, at);
  const which = n ?? numbersIn(dir).pop();
  if (which === undefined) return null;
  try {
    return JSON.parse(readFileSync(join(dir, `${which}.json`), "utf8")) as StoredHandoff;
  } catch {
    return null;
  }
}

/** A stored handoff as the list shows it: its number, time, reason, run and the first line of its `goal`. */
interface HandoffLine {
  n: number;
  at: string;
  reason: string;
  run: string;
  goal: string;
}

/** The task's stored handoffs, oldest first (the last 20); one that cannot be read is left out. */
export function listHandoffs(d: StateDirOf, at: TaskRef): HandoffLine[] {
  const lines: HandoffLine[] = [];
  for (const n of numbersIn(handoffsDir(d, at))) {
    const stored = readHandoff(d, at, n);
    if (stored === null) continue;
    const goal = typeof stored.fields?.goal === "string" ? stored.fields.goal : "";
    lines.push({ n, at: String(stored.at ?? ""), reason: String(stored.reason ?? ""), run: String(stored.run ?? ""), goal: goal.trim().split("\n")[0] ?? "" });
  }
  return lines;
}

/** How many handoffs the task keeps. */
export function countHandoffs(d: StateDirOf, at: TaskRef): number {
  return numbersIn(handoffsDir(d, at)).length;
}

/** The earlier tasks' handoffs a thread's folder keeps aside. */
export const EARLIER_TASKS_KEPT = 3;

/**
 * A new task on the thread: the earlier task's handoffs moved aside into `earlier-<time>/` (the last 3 kept), so the
 * new task's reads (a resume, the pause's fallback, the explorer) find only its own.
 */
export function setAsideHandoffs(d: StateDirOf, at: TaskRef, now: number): void {
  const dir = handoffsDir(d, at);
  const numbers = numbersIn(dir);
  if (numbers.length === 0) return;
  const aside = join(dir, `earlier-${new Date(now).toISOString().replace(/[-:.]/g, "")}`);
  mkdirSync(aside, { recursive: true, mode: 0o700 });
  for (const n of numbers) renameSync(join(dir, `${n}.json`), join(aside, `${n}.json`));
  const earlier = readdirSync(dir).filter((name) => name.startsWith("earlier-")).sort();
  for (const name of earlier.slice(0, Math.max(0, earlier.length - EARLIER_TASKS_KEPT))) rmSync(join(dir, name), { recursive: true, force: true });
}

/** The task's folder goes with its record. */
export function removeHandoffs(d: Partial<Pick<Deps, "paths">>, at: TaskRef): void {
  // a caller with no state folder (a unit test's partial deps) has none to clean
  if (d.paths === undefined) return;
  rmSync(handoffsDir({ paths: d.paths }, at), { recursive: true, force: true });
}
