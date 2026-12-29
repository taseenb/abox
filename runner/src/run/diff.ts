/**
 * The delivered diff, masked and kept beside the run's trail (`trails/<run_id>.diff`). Nothing here fails a delivery.
 */
import type { Git } from "../git.js";
import { maskDiff } from "../mask.js";
import { errorMessage } from "../util.js";

/** At most this much of git's output is read: a larger change is cut, never refused. */
const DIFF_READ_MAX_BYTES = 1024 * 1024;

/**
 * At most this much of the masked diff is kept, cut at a file's boundary (at a line's when the first file is larger).
 */
const DIFF_KEEP_MAX_BYTES = 256 * 1024;

export interface DiffRecord {
  files?: number;
  added?: number;
  removed?: number;
  stored: boolean;
  truncated?: boolean;
  reason?: "existing change" | "failed";
}

export type StoreDiff = (text: string) => boolean;

export const EXISTING_CHANGE_DIFF: DiffRecord = { stored: false, reason: "existing change" };

const DIFF = ["-c", "core.quotePath=false", "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--text"];

function counts(numstat: string): Required<Pick<DiffRecord, "files" | "added" | "removed">> {
  let files = 0;
  let added = 0;
  let removed = 0;
  for (const line of numstat.split("\n")) {
    const found = /^(\d+|-)\t(\d+|-)\t/.exec(line);
    if (!found) continue;
    files += 1;
    added += Number(found[1]) || 0;
    removed += Number(found[2]) || 0;
  }
  return { files, added, removed };
}

/**
 * Masked and cut to `DIFF_KEEP_MAX_BYTES` after the last whole file that fits; a line the read cut short is left out (a
 * half token escapes the rules).
 */
function keptDiff(raw: string, cut: boolean, secrets: readonly string[]): { text: string; truncated: boolean } {
  const read = cut ? raw.slice(0, raw.lastIndexOf("\n") + 1) : raw;
  const masked = Buffer.from(maskDiff(read, secrets), "utf8");
  if (masked.length <= DIFF_KEEP_MAX_BYTES) return { text: masked.toString("utf8"), truncated: cut };
  let end = masked.lastIndexOf("\ndiff --git ", DIFF_KEEP_MAX_BYTES - 1) + 1;
  if (end <= 0) end = masked.lastIndexOf("\n", DIFF_KEEP_MAX_BYTES - 1) + 1;
  if (end <= 0) end = DIFF_KEEP_MAX_BYTES;
  return { text: masked.subarray(0, end).toString("utf8"), truncated: true };
}

export async function deliveredDiff(options: {
  git: Git;
  cwd: string;
  base: string;
  commit: string;
  secrets: readonly string[];
  store: StoreDiff;
  log: (event: Record<string, unknown>) => void;
  /** Text kept before the diff: a project's other repositories' security-sensitive files, masked. */
  before?: string;
}): Promise<DiffRecord> {
  const { git, cwd, base, commit } = options;
  let numbers: Pick<DiffRecord, "files" | "added" | "removed"> = {};
  try {
    const listed = await git.tryRun([...DIFF, "--numstat", base, commit], { cwd, untrusted: true });
    if (listed.code === 0 && !listed.truncated) numbers = counts(listed.stdout);
    const diff = await git.tryRun([...DIFF, "--unified=3", base, commit], { cwd, maxBuffer: DIFF_READ_MAX_BYTES, untrusted: true });
    if (diff.code !== 0) throw new Error(`git diff failed (exit ${diff.code})`);
    const { text, truncated } = keptDiff(`${options.before ?? ""}${diff.stdout}`, diff.truncated === true, options.secrets);
    if (!options.store(text)) return { ...numbers, stored: false, reason: "failed" };
    return { ...numbers, stored: true, ...(truncated ? { truncated } : {}) };
  } catch (error) {
    options.log({ level: "warn", msg: "could not keep the delivered diff; the delivery goes on", error: errorMessage(error) });
    return { ...numbers, stored: false, reason: "failed" };
  }
}
