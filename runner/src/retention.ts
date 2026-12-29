import { readdirSync, statSync, unlinkSync } from "node:fs";
import { join } from "node:path";

const DAY_MS = 24 * 60 * 60 * 1000;
const MB = 1024 * 1024;

interface PruneOptions {
  /** Delete trails last written more than this many days ago; 0 keeps them forever. */
  retentionDays: number;
  /** Then delete the oldest until the total is at most this many MB; 0 is no cap. */
  maxMb: number;
  keep?: readonly string[];
  now: number;
}

interface PruneResult {
  removed: string[];
  kept: number;
  bytes: number;
}

const RUN_FILE = /^(.+)\.(jsonl|diff)$/;

const DIFF_TEMP = /^.+\.diff\.tmp$/;

/**
 * Past the age limit, then the oldest until under the size cap, never the active run's; a trail and its diff go
 * together. Never touches `runs.jsonl` (the ledger).
 */
export function pruneTrails(dir: string, options: PruneOptions): PruneResult {
  let names: string[];
  try {
    names = readdirSync(dir);
  } catch {
    return { removed: [], kept: 0, bytes: 0 };
  }
  // A diff temporary is always a leftover (a diff is written whole, then renamed): removed at every prune.
  const removed: string[] = [];
  for (const name of names) if (DIFF_TEMP.test(name) && remove(join(dir, name))) removed.push(name);
  if (options.retentionDays <= 0 && options.maxMb <= 0) return { removed, kept: 0, bytes: 0 };

  const runs = new Map<string, { run: string; files: Array<{ name: string; size: number }>; mtime: number; size: number }>();
  for (const name of names) {
    const run = RUN_FILE.exec(name)?.[1];
    if (run === undefined || name === "runs.jsonl") continue;
    try {
      const info = statSync(join(dir, name));
      if (!info.isFile()) continue;
      const known = runs.get(run) ?? { run, files: [], mtime: 0, size: 0 };
      known.files.push({ name, size: info.size });
      known.mtime = Math.max(known.mtime, info.mtimeMs);
      known.size += info.size;
      runs.set(run, known);
    } catch {
      // gone since the listing
    }
  }
  const units = [...runs.values()].sort((a, b) => a.mtime - b.mtime || a.run.localeCompare(b.run));

  const cutoff = options.retentionDays > 0 ? options.now - options.retentionDays * DAY_MS : null;
  const cap = options.maxMb > 0 ? options.maxMb * MB : null;
  let total = units.reduce((sum, unit) => sum + unit.size, 0);
  let kept = 0;
  for (const unit of units) {
    const doomed = (cutoff !== null && unit.mtime < cutoff) || (cap !== null && total > cap);
    const active = options.keep?.includes(unit.run) ?? false;
    if (!doomed || active) {
      kept += unit.files.length;
      continue;
    }
    for (const file of unit.files.sort((a, b) => a.name.localeCompare(b.name))) {
      if (remove(join(dir, file.name))) {
        removed.push(file.name);
        total -= file.size;
      } else {
        kept += 1;
      }
    }
  }
  return { removed, kept, bytes: total };
}

function remove(file: string): boolean {
  try {
    unlinkSync(file);
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === "ENOENT";
  }
  return true;
}
