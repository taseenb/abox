import { closeSync, constants, fstatSync, openSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

import type { LiveView } from "./types.js";

/**
 * What a drawing of the box shows next to its runs: the person's open sessions, and the requests that took a
 * secret in the proxy. Both are small files in /run, of the box's own programs, read as data from outside: names, times
 * and counts, each checked and cut, and any other field left where it is.
 */
export interface AroundPaths {
  /** The secrets proxy's counts (`requests.json`). It is there while the proxy runs. */
  requests: string;
  /** One file for each open session. */
  sessions: string;
}

export const AROUND: AroundPaths = { requests: "/run/abox-secrets-proxy/requests.json", sessions: "/run/abox-sessions" };

const FILE_MAX = 64 * 1024;
const [REQUESTS_MAX, SESSIONS_MAX] = [50, 8];

function read(path: string): Record<string, unknown> | null {
  let fd: number;
  try {
    fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW);
  } catch {
    return null;
  }
  try {
    const stat = fstatSync(fd);
    if (!stat.isFile() || stat.size > FILE_MAX) return null;
    const value: unknown = JSON.parse(readFileSync(fd, "utf8"));
    return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
  } catch {
    return null;
  } finally {
    closeSync(fd);
  }
}

const SECRET = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/;
/** As a binding has it: a name, or `*.` and a name. */
const HOST = /^(?:\*\.)?[a-z0-9.-]{1,253}$/;
const UNIT = /^[A-Za-z0-9._-]{1,100}(?:\/[A-Za-z0-9._-]{1,100})?$/;
const HARNESS = /^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$/u;
const fits = (value: unknown, form: RegExp): value is string => typeof value === "string" && form.test(value);
const timeOf = (value: unknown): string | null => {
  const at = typeof value === "string" ? Date.parse(value) : NaN;
  return Number.isNaN(at) ? null : new Date(at).toISOString();
};

function requestsIn(path: string): LiveView["requests"] {
  const rows = read(path)?.requests;
  if (!Array.isArray(rows)) return undefined;
  return rows.slice(-REQUESTS_MAX).flatMap((row) => {
    const { secret, host, minute, count } = (row ?? {}) as Record<string, unknown>;
    const at = timeOf(minute);
    return fits(secret, SECRET) && fits(host, HOST) && at !== null && typeof count === "number" && Number.isSafeInteger(count) && count > 0 ? [{ secret, host, minute: at, count }] : [];
  });
}

function sessionsIn(dir: string): NonNullable<LiveView["sessions"]> {
  let names: string[];
  try {
    names = readdirSync(dir).filter((name) => /^[\w.-]{1,120}\.json$/.test(name));
  } catch {
    return [];
  }
  const found = names.slice(0, 4 * SESSIONS_MAX).flatMap((name) => {
    const { harness, repo, project, started_at } = read(join(dir, name)) ?? {};
    const at = timeOf(started_at);
    const unit = { ...(fits(repo, UNIT) ? { repo } : {}), ...(fits(project, UNIT) ? { project } : {}) };
    return fits(harness, HARNESS) && at !== null && Object.keys(unit).length === 1 ? [{ harness, ...unit, started_at: at }] : [];
  });
  return found.sort((a, b) => (a.started_at < b.started_at ? -1 : 1)).slice(0, SESSIONS_MAX);
}

/** The two fields of the live answer. No requests: the box has no secrets proxy. */
export function around(paths: AroundPaths): Pick<LiveView, "requests" | "sessions"> {
  const requests = requestsIn(paths.requests);
  return { ...(requests ? { requests } : {}), sessions: sessionsIn(paths.sessions) };
}
