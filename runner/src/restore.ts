/** A restored state (`STATE_DIR/restore/`, written by `abox restore`) merged into the live one at agentd's start. */
import { spawnSync } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmdirSync, rmSync } from "node:fs";
import { join } from "node:path";

import { LOCAL_ARGS } from "./git.js";
import { preparedRef } from "./run/build.js";
import { SHARED_DIR_MODE, SHARED_FILE_MODE, atomicWrite, share } from "./shared.js";
import { StateStore, type DaemonState } from "./state.js";
import type { KeptWork } from "./state-threads.js";
import { errorMessage } from "./util.js";

type Log = (entry: Record<string, unknown>) => void;

const newer = (a: string | undefined, b: string): boolean => a === undefined || Date.parse(b) > Date.parse(a);

function newest(live: Record<string, string>, restored: Record<string, string>): Record<string, string> {
  const merged = { ...live };
  for (const [key, at] of Object.entries(restored)) if (newer(merged[key], at)) merged[key] = at;
  return merged;
}

/**
 * `processed` and the throttle keep the newer, the runs stay the live ones, a day's cost keeps the higher; a thread is
 * the live one's, the restored one's for a thread the live state lacks, and keeps a change's end either knew. An event
 * source's cursor (`sources`) is the live box's: at least as new as a backup's, so an older backup never makes the
 * source give old mentions again; the backup's only for a source the live state has none for (a fresh box), where it
 * is the newest known. `held`: whether this box still has a kept branch.
 */
export function mergeState(live: DaemonState, restored: DaemonState, held: (kept: KeptWork) => boolean = () => true): DaemonState {
  const spend = { ...live.spend };
  for (const [day, amount] of Object.entries(restored.spend)) spend[day] = Math.max(spend[day] ?? 0, amount);
  return {
    ...live,
    threads: mergeThreads(live.threads, restored.threads, held),
    mentions: {
      ...live.mentions,
      processed: newest(live.mentions.processed, restored.mentions.processed),
      throttle: newest(live.mentions.throttle, restored.mentions.throttle),
    },
    spend,
    unpriced_models: newest(live.unpriced_models, restored.unpriced_models),
    ...(live.sources || restored.sources ? { sources: { ...restored.sources, ...live.sources } } : {}),
  };
}

/**
 * A thread taken from the archive drops the kept work whose branch this box lacks: no archive holds it (it was never
 * pushed), and a retry or a resume that named it would fail each time.
 */
function mergeThreads(live: DaemonState["threads"], restored: DaemonState["threads"], held: (kept: KeptWork) => boolean): DaemonState["threads"] {
  const merged = { ...restored, ...live };
  for (const [key, thread] of Object.entries(restored)) {
    if (live[key] !== undefined || thread.kept === undefined) continue;
    const { kept, ...rest } = thread;
    // agentd cannot read the agents' clone, which may lack a branch its own has: the next prepare finds out
    const here = kept.filter(held).map((entry): KeptWork => ({ ...entry, restored: true }));
    merged[key] = here.length > 0 ? { ...rest, kept: here } : rest;
  }
  for (const [key, thread] of Object.entries(live)) {
    const completed = thread.completed ?? restored[key]?.completed;
    if (completed) merged[key] = { ...thread, completed };
  }
  return merged;
}

const tsOf = (line: string): string => {
  try {
    const ts = (JSON.parse(line) as { ts?: unknown }).ts;
    return typeof ts === "string" ? ts : "";
  } catch {
    return "";
  }
};

const linesOf = (file: string): string[] =>
  existsSync(file) ? readFileSync(file, "utf8").split("\n").filter((line) => line !== "") : [];

/** The ledger takes the lines it lacks, in time order. */
function mergeLedger(liveFile: string, restoredFile: string): number {
  const live = linesOf(liveFile);
  const have = new Set(live);
  const missing = linesOf(restoredFile).filter((line) => !have.has(line));
  if (missing.length > 0) {
    const all = [...missing, ...live].sort((a, b) => (tsOf(a) < tsOf(b) ? -1 : tsOf(a) > tsOf(b) ? 1 : 0));
    atomicWrite(liveFile, `${all.join("\n")}\n`, { share: SHARED_FILE_MODE });
  }
  return missing.length;
}

/** The trails take the files they lack. */
function mergeTrails(liveDir: string, restoredDir: string): number {
  let added = 0;
  for (const name of readdirSync(restoredDir)) {
    const target = join(liveDir, name);
    if (existsSync(target) || !/^[\w.-]+\.(jsonl|diff)$/.test(name)) continue;
    copyFileSync(join(restoredDir, name), target);
    share(target, SHARED_FILE_MODE);
    added += 1;
  }
  return added;
}

/** The task a handoffs' or decisions' entry is named by; null: a name abox never gives one. */
function taskOf(name: string): string | null {
  try {
    return decodeURIComponent(name.replace(/\.json$/, ""));
  } catch {
    return null;
  }
}

/**
 * The tasks' handoffs or decisions (an entry a task, named by its key) of the threads the live state lacks: a thread the
 * live box follows keeps its own, never an earlier task's.
 */
function mergeTasks(liveDir: string, restoredDir: string, live: DaemonState["threads"]): number {
  mkdirSync(liveDir, { recursive: true, mode: 0o700 });
  let added = 0;
  for (const name of readdirSync(restoredDir)) {
    const key = taskOf(name);
    if (key === null || live[key] !== undefined) continue;
    const target = join(liveDir, name);
    rmSync(target, { recursive: true, force: true });
    renameSync(join(restoredDir, name), target);
    added += 1;
  }
  return added;
}

/**
 * Whether the box still has a kept branch: agentd's own clone knows each branch it prepared (it cannot read the agents'
 * clone, which is made and lost with it).
 */
function keptHere(reposRoot: string, kept: KeptWork): boolean {
  const repoDir = join(reposRoot, `${kept.repo.replace("/", "__")}.git`);
  if (!existsSync(join(repoDir, "HEAD"))) return false;
  return spawnSync("git", [...LOCAL_ARGS, "--git-dir", repoDir, "rev-parse", "-q", "--verify", `${preparedRef(kept.branch)}^{commit}`], { stdio: "ignore" }).status === 0;
}

/** Each part merged is removed; one that cannot be read stays, logged, and keeps `restore/`. */
export function mergeRestore(stateDir: string, reposRoot: string, log: Log): void {
  const dir = join(stateDir, "restore");
  if (!existsSync(dir)) return;
  // before the state's merge: which threads the live box followed
  const tasks = (name: string): [string, () => Record<string, unknown>] => [
    name, () => ({ tasks: mergeTasks(join(stateDir, name), join(dir, name), new StateStore(join(stateDir, "state.json")).load().threads) }),
  ];
  const parts: Array<[string, () => Record<string, unknown>]> = [
    tasks("handoffs"),
    tasks("decisions"),
    ["state.json", () => {
      const store = new StateStore(join(stateDir, "state.json"), log);
      store.save(mergeState(store.load(), new StateStore(join(dir, "state.json")).load(), (kept) => keptHere(reposRoot, kept)));
      return {};
    }],
    ["runs.jsonl", () => ({ lines: mergeLedger(join(stateDir, "runs.jsonl"), join(dir, "runs.jsonl")) })],
    ["trails", () => {
      const trails = join(stateDir, "trails");
      mkdirSync(trails, { recursive: true, mode: 0o700 });
      share(trails, SHARED_DIR_MODE);
      return { files: mergeTrails(trails, join(dir, "trails")) };
    }],
  ];
  let stays = false;
  for (const [name, merge] of parts) {
    if (!existsSync(join(dir, name))) continue;
    // the state names every restored task: merged before their files, the next start would take them for the live box's
    if (stays && name === "state.json") {
      log({ level: "warn", msg: "the restored state waits for the tasks' files; it stays", part: name, dir });
      continue;
    }
    try {
      const counts = merge();
      rmSync(join(dir, name), { recursive: true, force: true });
      log({ level: "info", msg: "merged the restored state", part: name, ...counts });
    } catch (error) {
      stays = true;
      log({ level: "warn", msg: "could not merge the restored state; it stays", part: name, dir, error: errorMessage(error) });
    }
  }
  try {
    rmdirSync(dir);
  } catch {
    // something stays: named above
  }
}
