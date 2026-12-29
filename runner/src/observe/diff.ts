import { closeSync, constants, fstatSync, openSync, readSync } from "node:fs";
import { join } from "node:path";

import { maskDiff } from "../mask.js";
import { SAFE_NAME } from "../util.js";

import { isChangeLine, isObj, type LedgerLine } from "./runs.js";
import { trailsDir } from "./trail.js";
import type { DiffView } from "./types.js";

/**
 * Untrusted input: never through a link, never past the writer's cap, masked again as the ledger's fields are. Pure.
 */

/** The writer's cap (`DIFF_KEEP_MAX_BYTES`). */
const DIFF_SERVE_MAX_BYTES = 256 * 1024;

function diffPath(stateDir: string, runId: string): string | null {
  return SAFE_NAME.test(runId) ? join(trailsDir(stateDir), `${runId}.diff`) : null;
}

function recordOf(events: readonly LedgerLine[]): Record<string, unknown> | null {
  for (const event of [...events].reverse()) {
    if (isChangeLine(event) && isObj(event.diff)) return event.diff;
  }
  return null;
}

const count = (value: unknown): number | null => (typeof value === "number" && Number.isInteger(value) && value >= 0 ? value : null);

function readText(path: string): { text: string; cut: boolean } | null {
  let fd: number;
  try {
    fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW);
  } catch {
    return null;
  }
  try {
    if (!fstatSync(fd).isFile()) return null;
    const buffer = Buffer.alloc(DIFF_SERVE_MAX_BYTES + 1);
    let read = 0;
    for (let n = 1; n > 0 && read < buffer.length; read += n) n = readSync(fd, buffer, read, buffer.length - read, read);
    if (read <= DIFF_SERVE_MAX_BYTES) return { text: buffer.subarray(0, read).toString("utf8"), cut: false };
    const end = buffer.lastIndexOf("\n", DIFF_SERVE_MAX_BYTES - 1) + 1;
    return { text: buffer.subarray(0, end > 0 ? end : DIFF_SERVE_MAX_BYTES).toString("utf8"), cut: true };
  } finally {
    closeSync(fd);
  }
}

export function readDiff(stateDir: string, runId: string, events: readonly LedgerLine[]): DiffView {
  const record = recordOf(events);
  const path = diffPath(stateDir, runId);
  const file = path === null ? null : readText(path);
  const said = typeof record?.reason === "string" ? record.reason.slice(0, 80) : null;
  return {
    run_id: runId,
    stored: file !== null,
    truncated: file?.cut === true || record?.truncated === true,
    // a diff the ledger says was stored and is gone went with the trail
    reason: file !== null ? null : (said ?? (record?.stored === true ? "pruned" : null)),
    files: count(record?.files),
    added: count(record?.added),
    removed: count(record?.removed),
    text: file === null ? "" : maskDiff(file.text, []),
  };
}
