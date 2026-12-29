import { chmodSync, renameSync, unlinkSync, writeFileSync } from "node:fs";

// What agentd shares with the web server's account through its group: the state and trails directories (0750),
// `status.json`, `runs.jsonl` and each trail (0640), set with chmod (the unit's `UMask=0077` does not mask it).
// Everything else stays private.
export const SHARED_DIR_MODE = 0o750;
export const SHARED_FILE_MODE = 0o640;

export function share(path: string, mode: number): void {
  try {
    chmodSync(path, mode);
  } catch {
    // private stays private: the web page misses it, the doctor names it
  }
}

/**
 * Replace `file` whole or not at all: write a sibling (`mode`, 0600 by default), then rename it over `file` (atomic).
 * Not fsynced (slow): a power cut may lose the last writes, and a torn state falls back to
 * `state.json.prev`. On an error the sibling is removed and the error thrown.
 */
export function atomicWrite(file: string, text: string, options: { mode?: number; share?: number } = {}): void {
  const tmp = `${file}.${process.pid}.tmp`;
  try {
    writeFileSync(tmp, text, { mode: options.mode ?? 0o600 });
    if (options.share !== undefined) share(tmp, options.share);
    renameSync(tmp, file);
  } catch (error) {
    try {
      unlinkSync(tmp);
    } catch {
      // never written, or already renamed
    }
    throw error;
  }
}

/** Keys said once each, bounded: past `limit` the oldest is dropped (met again, said once more: harmless). */
export class OnceSet {
  private readonly keys = new Set<string>();
  private readonly limit: number;

  constructor(limit = 1_000) {
    this.limit = limit;
  }

  first(key: string): boolean {
    if (this.keys.has(key)) return false;
    this.keys.add(key);
    if (this.keys.size > this.limit) this.keys.delete(this.keys.values().next().value as string);
    return true;
  }
}
