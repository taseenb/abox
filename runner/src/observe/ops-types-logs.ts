/** The answers about the box's logs, backups, audit, journal and doctor. Types only, no import; `ops-types.ts` re-exports them. */

export interface OpLogFile {
  name: string;
  kind: "install" | "upgrade" | "doctor" | "audit" | "other";
  size: number;
  time: string;
  latest?: boolean;
}

export interface OpLogList {
  dir: string;
  files: OpLogFile[];
  total: number;
}

/** `logs.read`: its last lines (masked, each cut at 4096 bytes), and whether earlier ones are not shown. */
export interface OpLogRead extends OpLogFile {
  lines: string[];
  more: boolean;
}

/** `backup.status`: the newest whole-box archive in `dir` (null: none yet) and whether the nightly backup is on. */
export interface OpBackupStatus {
  scheduled: boolean;
  dir: string;
  last: {
    name: string;
    /** The archive's mtime; `age_h` its age in whole hours, as the doctor reads it. */
    at: string;
    age_h: number;
    bytes: number;
    parts: string[];
    /** Why its manifest could not be read (`parts` is then empty). */
    problem?: string;
  } | null;
}

export interface OpAuditEntry {
  ts: string;
  id: string;
  op: string;
  via: string;
  /** The admin behind the CLI, or the web session's 8-hex digest (never both; never its token). */
  actor: { user?: string; session?: string };
  /** Only the arguments the operation names for its line: never a value that is a secret. */
  args: Record<string, unknown>;
  outcome: "ok" | "refused" | "failed";
  detail?: string;
  ms: number;
}

export interface OpAuditList {
  file: string;
  entries: OpAuditEntry[];
}

// cli/testdata/golden/ops/*.json are these, written from the Go types: the web's tests import them typed.

export interface JournalEntry {
  cursor: string;
  time: string;
  unit: string;
  ident: string;
  pid: number;
  priority: number;
  message: string;
}

export interface JournalRead {
  entries: JournalEntry[];
  cursor: string;
}

/** A doctor's row; `harness`: the harness it is about (absent: the box's own). */
export type DoctorCheck = { status: "ok" | "warn" | "plan" | "fail"; name: string; detail: string; harness?: string };

export interface DoctorReport {
  ok: number;
  warn: number;
  plan: number;
  fail: number;
  checks: DoctorCheck[];
}
