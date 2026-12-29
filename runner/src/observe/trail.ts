import { closeSync, fstatSync, openSync, readSync, statSync } from "node:fs";
import { join } from "node:path";

import { SAFE_NAME } from "../util.js";

import { boundJson, isObj, scrub } from "./runs.js";
import type { TrailRecord, TrailState } from "./types.js";

/**
 * Written by agentd, masked, but its text is what agents said and did: everything read here is untrusted input. A
 * line that is not a record is skipped, a string is cut, nothing is executed.
 */

const TRAIL_LINE_MAX = 1024 * 1024;

const CHUNK_BYTES = 4 * 1024 * 1024;

/** A served string field is cut to this (a preview is 500 by design). */
const FIELD_CHARS = 1000;

export function trailsDir(stateDir: string): string {
  return join(stateDir, "trails");
}

export function trailPath(stateDir: string, runId: string): string | null {
  return SAFE_NAME.test(runId) ? join(trailsDir(stateDir), `${runId}.jsonl`) : null;
}

export function runIdOfTrailFile(name: string): string | null {
  if (!name.endsWith(".jsonl")) return null;
  const id = name.slice(0, -".jsonl".length);
  return SAFE_NAME.test(id) ? id : null;
}

interface Located<T> {
  value: T;
  off: number;
  len: number;
}

type LocatedRecord = Located<TrailRecord>;

function toRecord(value: unknown): TrailRecord | null {
  if (!isObj(value)) return null;
  const { n, kind, ts, session } = value;
  if (typeof n !== "number" || !Number.isInteger(n) || n < 0 || typeof kind !== "string" || typeof ts !== "string" || typeof session !== "string") return null;
  return value as TrailRecord;
}

/** A last line without its newline is not consumed (still being written, or torn by a crash). */
function parseChunk<T>(chunk: Buffer, base: number, parse: (line: string) => T | null): { lines: Array<Located<T>>; consumed: number } {
  const lines: Array<Located<T>> = [];
  let start = 0;
  for (;;) {
    const end = chunk.indexOf(0x0a, start);
    if (end === -1) break;
    const len = end - start;
    if (len > 0 && len <= TRAIL_LINE_MAX) {
      const value = parse(chunk.toString("utf8", start, end));
      if (value !== null) lines.push({ value, off: base + start, len });
    }
    start = end + 1;
  }
  // A chunk with no newline at all and no room to grow is one enormous line: skip it rather than stall.
  const consumed = start === 0 && chunk.length >= CHUNK_BYTES ? chunk.length : start;
  return { lines, consumed };
}

const jsonLine =
  <T>(accept: (value: unknown) => T | null) =>
  (line: string): T | null => {
    try {
      return accept(JSON.parse(line));
    } catch {
      return null;
    }
  };

export function scanLines<T>(path: string, offset: number, parse: (line: string) => T | null, each: (located: Located<T>) => void): number {
  let fd: number;
  try {
    fd = openSync(path, "r");
  } catch {
    return offset;
  }
  try {
    const size = fstatSync(fd).size;
    let at = offset;
    const buffer = Buffer.allocUnsafe(Math.min(CHUNK_BYTES, Math.max(0, size - offset)));
    while (at < size) {
      const read = readSync(fd, buffer, 0, Math.min(CHUNK_BYTES, size - at), at);
      if (read <= 0) break;
      const { lines, consumed } = parseChunk(buffer.subarray(0, read), at, parse);
      for (const line of lines) each(line);
      if (consumed === 0) break; // only a partial last line is left: wait for its newline
      at += consumed;
    }
    return at;
  } finally {
    closeSync(fd);
  }
}

export function scanFile(path: string, offset: number, each: (located: LocatedRecord) => void): number {
  return scanLines(path, offset, jsonLine(toRecord), each);
}

export function readLocated(path: string, pointers: ReadonlyArray<{ off: number; len: number }>): TrailRecord[] {
  let fd: number;
  try {
    fd = openSync(path, "r");
  } catch {
    return [];
  }
  const out: TrailRecord[] = [];
  try {
    for (const { off, len } of pointers) {
      if (len <= 0 || len > TRAIL_LINE_MAX) continue;
      const buffer = Buffer.alloc(len);
      if (readSync(fd, buffer, 0, len, off) !== len) continue;
      try {
        const record = toRecord(JSON.parse(buffer.toString("utf8")));
        if (record) out.push(record);
      } catch {
      }
    }
  } finally {
    closeSync(fd);
  }
  return out;
}

const cutText = (text: string): string => {
  const clean = scrub(text);
  return clean.length > FIELD_CHARS ? `${clean.slice(0, FIELD_CHARS)}…` : clean;
};

const RECORD_BOUNDS = { text: cutText, depth: 3 };
const RECORD_MAX_BYTES = 8192;

export function cleanRecord(record: TrailRecord): TrailRecord {
  const bounded = boundJson(record, RECORD_BOUNDS) as TrailRecord;
  if (JSON.stringify(bounded).length <= RECORD_MAX_BYTES) return bounded;
  // A written preview is at most 500 characters: a record this large was not written by agentd.
  const { v, ts, run_id, thread, repo, session, parent, agent, n, kind } = bounded;
  return { v, ts, run_id, thread, repo, session, parent, agent, n, kind, oversized: true };
}

/**
 * `reasoning` text does not exist in a trail, and a synthetic (Memory) record has no text: neither can be found by
 * search.
 */
export function searchText(record: TrailRecord): string {
  const pick = (key: string): string => (typeof record[key] === "string" ? (record[key] as string) : "");
  return [pick("preview"), pick("input_preview"), pick("output_preview"), pick("command_preview"), pick("error"), pick("title")]
    .filter((part) => part.length > 0)
    .join("\n")
    .slice(0, 3000);
}

export function recordName(record: TrailRecord): string | null {
  return record.kind === "tool" && typeof record.name === "string" ? record.name.slice(0, 80) : null;
}

export function trailState(of: {
  stateDir: string;
  runId: string;
  started: string;
  retentionDays: number | null;
  nowMs: number;
  records: number;
  truncated: boolean;
}): TrailState {
  const path = trailPath(of.stateDir, of.runId);
  let bytes = -1;
  try {
    if (path !== null) bytes = statSync(path).size;
  } catch {
    bytes = -1;
  }
  if (bytes >= 0) return { available: true, reason: null, records: of.records, bytes, truncated: of.truncated };
  const ageMs = of.nowMs - Date.parse(of.started);
  const reason = of.retentionDays !== null && of.retentionDays > 0 && ageMs > of.retentionDays * 86_400_000 ? "retention" : "missing";
  return { available: false, reason, records: 0, bytes: 0, truncated: false };
}
