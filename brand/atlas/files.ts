// What a box says of a run's files: the ones that its repositories have (`tree`), and the ones that it changes, each time
// some do (`files`). They are lines of the run's trail, with names and numbers of lines (runner/src/run/trail-files.ts).
import type { File, Known, Repo } from "./data.ts";

export interface FileFacts {
  ts: string;
  run_id: string;
  kind: string;
  /** The repository that the line is about. */
  member?: unknown;
  /** Of `tree`: names, and how many others there are. */
  paths?: unknown;
  more?: unknown;
  /** Of `files`: those that are new or not as before, and those that are again as they were. */
  files?: unknown;
  gone?: unknown;
}

export type Sized = Pick<File, "path" | "how" | "added" | "removed">;
export interface Change {
  ts: string;
  repo: string;
  files: Sized[];
  gone: string[];
  /** How many more are changed by then, that the line has no room for. */
  more: number;
}

const list = (value: unknown): unknown[] => (Array.isArray(value) ? (value as unknown[]) : []);
const texts = (value: unknown): string[] => list(value).filter((one): one is string => typeof one === "string" && one !== "");
const lines = (value: unknown): Known<number> => (typeof value === "number" && value >= 0 ? value : null);

/** The changes of a run's files, one after another. */
export function changesIn(records: readonly FileFacts[], run: string): Change[] {
  return records.flatMap(({ ts, run_id, kind, member, files, gone, more }) => {
    if (kind !== "files" || run_id !== run || typeof member !== "string") return [];
    const sized = list(files).flatMap((one): Sized[] => {
      const { path, how, added, removed } = (one ?? {}) as Record<string, unknown>;
      return typeof path === "string" && path !== "" ? [{ path, how: how === "added" || how === "deleted" ? how : "edited", added: lines(added), removed: lines(removed) }] : [];
    });
    return [{ ts, repo: member, files: sized, gone: texts(gone), more: lines(more) ?? 0 }];
  });
}

/** The repositories as the runs found them. One list of lines gives one answer, so where a file stands is worked out once. */
export function treesIn(records: readonly FileFacts[]): Readonly<Record<string, Repo>> {
  const known = trees.get(records);
  if (known) return known;
  // by names from outside, and `constructor` is one
  const found = Object.create(null) as Record<string, Repo>;
  const from: Record<string, string> = {};
  for (const { run_id, kind, member, paths, more } of records) {
    if (kind !== "tree" || typeof member !== "string") continue;
    // the last run's: the list of one may be several lines
    const before = from[member] === run_id ? (found[member]?.paths ?? []) : [];
    found[member] = { name: member, paths: [...new Set([...before, ...texts(paths)])], more: lines(more) ?? 0 };
    from[member] = run_id;
  }
  const all = { ...found };
  trees.set(records, all);
  return all;
}
const trees = new WeakMap<readonly FileFacts[], Readonly<Record<string, Repo>>>();

/** The most moments at which files change in a replay: of a long run's, what changes between two of them comes with the later one. */
const MOMENTS = 12;
/** The changes for a replay: at not too many moments, and with none of a file that is as it was in the end. */
export function momentsOf(changes: readonly Change[]): Omit<Change, "gone">[] {
  const key = (repo: string, path: string): string => `${repo} ${path}`;
  const stays = new Map<string, boolean>();
  for (const { repo, files, gone } of changes) {
    for (const { path } of files) stays.set(key(repo, path), true);
    for (const path of gone) stays.set(key(repo, path), false);
  }
  const step = Math.max(changes.length / MOMENTS, 1);
  const moments = new Map<string, { ts: string; repo: string; files: Map<string, Sized>; more: number }>();
  changes.forEach(({ repo, files, more }, n) => {
    const last = changes[Math.min(Math.ceil((Math.floor(n / step) + 1) * step), changes.length) - 1] as Change;
    const at = key(last.ts, repo);
    const moment = moments.get(at) ?? { ts: last.ts, repo, files: new Map<string, Sized>(), more };
    moment.more = more;
    for (const file of files) if (stays.get(key(repo, file.path))) moment.files.set(file.path, file);
    moments.set(at, moment);
  });
  return [...moments.values()].map(({ ts, repo, files, more }) => ({ ts, repo, files: [...files.values()], more }));
}

const sizeOf = ({ added, removed }: Sized): number | undefined => (added === null || removed === null ? undefined : added + removed);

/** A repository's changed files after some of its changes; null where nobody said any. `ago`: the seconds since one was seen. */
export function filesAfter(changes: readonly Change[], repo: string, ago: (ts: string) => number): Known<File[]> {
  const mine = changes.filter((change) => change.repo.toLowerCase() === repo.toLowerCase());
  if (!mine.length) return null;
  const files = new Map<string, File>();
  for (const { ts, files: some, gone } of mine) {
    for (const one of some) {
      const was = files.get(one.path);
      const before = was && sizeOf(was);
      files.set(one.path, { ...one, ago: ago(ts), first: was?.first ?? ago(ts), marked: false, ...(before === undefined ? {} : { before }) });
    }
    for (const path of gone) files.delete(path);
  }
  return [...files.values()];
}

/** How long a file that is as it was before the run takes to go back to its place. */
const SINKS = 0.5;
/** Between two answers: what is new rises, what grew grows and what is undone sinks, all from the moment they are seen. */
export function glideFiles(was: Known<File[]>, now: Known<File[]>, ago: number): Known<File[]> {
  if (now === null) return now;
  const before = new Map((was ?? []).map((file) => [file.path, file]));
  const moved = now.map((file): File => {
    const old = before.get(file.path);
    before.delete(file.path);
    if (!old) return { ...file, first: ago, ago };
    const size = sizeOf(old);
    return old.added === file.added && old.removed === file.removed && old.how === file.how ? { ...file, first: 9 + ago, ago: Math.max(file.ago ?? 9, 9) } : { ...file, first: 9 + ago, ago, ...(size === undefined ? {} : { before: size }) };
  });
  const sinking = ago < SINKS ? [...before.values()].map((file): File => ({ ...file, ago: 9, first: SINKS - ago })) : [];
  return [...moved, ...sinking];
}
