import { appendFileSync, closeSync, constants, fstatSync, mkdirSync, openSync, readSync } from "node:fs";
import { dirname } from "node:path";
import { randomUUID } from "node:crypto";
import type { LedgerEvent } from "./contracts.js";
import { SHARED_FILE_MODE, share } from "./shared.js";
import { nowIso, redact } from "./util.js";

export const RECONCILE_RUN_ID = "reconcile";

/**
 * The ledger's stages that are no stage of a run (cli/testdata/ledger-ids.json holds them for `abox history` too): the
 * runs' readers leave these lines out. `control`: the answer to a control call names a run, but it comes after the run
 * and would stretch its duration. `interpret`: the interpreter reads a task's messages; a task with no run writes run id
 * `""`, and a line after a run's end would stretch it. `explore_started` and `explore_finished`: the explorer is a lane
 * beside the runs, each question under its own id, with no run's end.
 */
export const NO_RUN_STAGES: readonly string[] = ["control", "interpret", "explore_started", "explore_finished"];

export type { LedgerEvent } from "./contracts.js";

/** The ledger grows for the box's life: a read back for a run is bounded (as `abox history`'s, `cli/internal/box`). */
const LEDGER_BLOCK = 1 << 20;
const LEDGER_LIMIT = 64 << 20;

function keysOf(line: string, runId: string): { source: string; thread: string; repo: string } | null {
  try {
    const event = JSON.parse(line) as Record<string, unknown>;
    if (event.run_id === runId && typeof event.source === "string" && typeof event.thread === "string" && typeof event.repo === "string") {
      return { source: event.source, thread: event.thread, repo: event.repo };
    }
  } catch {
    // a torn line
  }
  return null;
}

/** Append-only `runs.jsonl`; every line is redacted before it reaches disk. */
export class Ledger {
  private readonly file: string;
  private readonly secrets: readonly string[];
  private shared = false;

  constructor(
    file: string,
    secrets: readonly string[] = [],
  ) {
    this.file = file;
    this.secrets = secrets;
    mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
  }

  newRunID(): string {
    return `${nowIso().replace(/[-:.TZ]/g, "")}-${randomUUID().slice(0, 8)}`;
  }

  /**
   * The source, thread and repository of a run, from the last line naming it with them (every line of a run carries its
   * keys): the ledger is read from its end, `LEDGER_BLOCK` bytes at a time, up to `LEDGER_LIMIT`; null past it or when no
   * line names the run (a stop or retry concerns a recent run).
   */
  runKeys(runId: string, block = LEDGER_BLOCK, limit = LEDGER_LIMIT): { source: string; thread: string; repo: string } | null {
    let fd: number;
    try {
      fd = openSync(this.file, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
    } catch {
      return null;
    }
    try {
      const info = fstatSync(fd);
      if (!info.isFile()) return null; // a FIFO or a device is no ledger
      const quoted = Buffer.from(JSON.stringify(runId));
      let pos = info.size;
      let read = 0;
      let carry = Buffer.alloc(0); // the start of the line the newer block began in
      while (pos > 0 && read < limit) {
        const n = Math.min(block, pos, limit - read);
        const chunk = Buffer.alloc(n);
        readSync(fd, chunk, 0, n, pos - n);
        pos -= n;
        read += n;
        const text = Buffer.concat([chunk, carry]);
        const newline = (before: number): number => (before > 0 ? text.lastIndexOf(10, before - 1) : -1);
        let end = text.length;
        // whole lines from the newest; the first piece may continue in the older block, unless the file starts here
        for (let at = newline(end); ; at = newline(end)) {
          if (at < 0 && pos > 0) break;
          const line = text.subarray(at + 1, end);
          if (line.includes(quoted)) {
            const keys = keysOf(line.toString("utf8"), runId);
            if (keys) return keys;
          }
          if (at < 0) break;
          end = at;
        }
        carry = text.subarray(0, end);
      }
      return null;
    } catch {
      return null;
    } finally {
      closeSync(fd);
    }
  }

  appendEvent(event: LedgerEvent): void {
    const line = redact(JSON.stringify({ ts: nowIso(), ...event }), this.secrets);
    appendFileSync(this.file, `${line}\n`, { mode: 0o600 });
    if (!this.shared) {
      // the web server reads the ledger through the group: once per process, which also covers a file written before
      share(this.file, SHARED_FILE_MODE);
      this.shared = true;
    }
  }
}
