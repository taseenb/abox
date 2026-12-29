/** agentd's own files of a task (its handoffs, its decisions), each named after the task's key in a folder of the state's. */
import { chmodSync, mkdirSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import type { Deps } from "./deps.js";

/** A task: its source and thread (`threads.ts` removes a task's files with its record, so they do not import it). */
export interface TaskRef {
  source: string;
  thread: string;
}

/** What a read needs of the deps: agentd's state folder (the control socket has no more). */
export type StateDirOf = { paths: Pick<Deps["paths"], "stateDir"> };

export const taskKey = (at: TaskRef): string => `${at.source}:${at.thread}`;

/** The task's file (or folder, with no `suffix`) in `root`: its key as one path segment. */
export const taskPath = (root: string, at: TaskRef, suffix = ""): string => join(root, `${encodeURIComponent(taskKey(at))}${suffix}`);

/** `value` as JSON at `path`, replaced whole (`0600`, its folder `0700`). */
export function writeTaskFile(path: string, value: unknown): void {
  mkdirSync(dirname(path), { recursive: true, mode: 0o700 });
  const tmp = `${path}.tmp`;
  writeFileSync(tmp, `${JSON.stringify(value, null, 2)}\n`, { mode: 0o600 });
  chmodSync(tmp, 0o600);
  renameSync(tmp, path);
}

/** Removes the entries of `root` whose task has no record left (it aged out), but `keep`'s. */
export function sweepTasks(d: Pick<Deps, "state">, root: string, keep: TaskRef, suffix = ""): void {
  let names: string[];
  try {
    names = readdirSync(root);
  } catch {
    return;
  }
  for (const name of names) {
    if (!name.endsWith(suffix)) continue;
    let key: string;
    try {
      key = decodeURIComponent(name.slice(0, name.length - suffix.length));
    } catch {
      continue;
    }
    if (key !== taskKey(keep) && d.state.data.threads[key] === undefined) rmSync(join(root, name), { recursive: true, force: true });
  }
}
