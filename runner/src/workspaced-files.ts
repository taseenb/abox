/** The files of a tree for a drawing (`workspaced.ts`, op `files`): names and numbers of lines, never what is in them. */
import { closeSync, constants, fstatSync, openSync, readFileSync } from "node:fs";
import { join } from "node:path";
import type { Writable } from "node:stream";

import { HelperError, type Context } from "./workspaced-context.js";
import { FILES_MAX, TREE_MAX, writeMessage, type FilesRequest, type TreeFile } from "./workspace-proto.js";

/** A new file larger than this has no number of lines. */
const COUNTED_BYTES_MAX = 1024 * 1024;

export async function files(ctx: Context, dir: string | null, request: FilesRequest, output: Writable): Promise<void> {
  if (dir === null) throw new HelperError("the working tree is missing");
  if ((await ctx.git(dir, ["cat-file", "-e", `${request.base}^{commit}`])).code !== 0) throw new HelperError("the working tree does not hold the base commit");
  // another process works in this tree: no index refresh is written, so no index.lock stands in the way of its own `git add`
  const quiet = ["--no-optional-locks"];
  const tracked = changedOf(await ctx.mustGit(dir, [...quiet, "diff", "--raw", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", request.base]));
  const fresh = (await ctx.mustGit(dir, [...quiet, "ls-files", "--others", "--exclude-standard", "-z"])).split("\0").filter((path) => path !== "");
  // one entry for a path: git says a file that left its index and is still there twice, as deleted and as new
  const found = new Map(tracked.map((file) => [file.path, file]));
  const all = [...new Set([...found.keys(), ...fresh])].sort();
  const there = new Set(fresh);
  const changed = all.slice(0, FILES_MAX).map((path): TreeFile => {
    const file = found.get(path);
    if (!there.has(path)) return file as TreeFile;
    return file ? { ...file, how: "edited", added: null, removed: null } : { path, how: "added", added: linesOf(join(dir, path)), removed: 0 };
  });
  const tree = request.near === undefined ? {} : { tree: nearest((await ctx.mustGit(dir, ["ls-tree", "-r", "--name-only", "-z", request.base])).split("\0").filter((path) => path !== ""), request.near) };
  await writeMessage(output, { files: changed, more: all.length - changed.length, ...tree });
}

const HOW: Readonly<Record<string, TreeFile["how"]>> = { A: "added", D: "deleted" };

/** `git diff --raw --numstat -z`: first an entry `:… LETTER` and its path for each file, then `ADDED\tREMOVED\tPATH` (a `-` for a binary one). */
function changedOf(text: string): TreeFile[] {
  const fields = text.split("\0");
  const found = new Map<string, TreeFile>();
  for (let i = 0; i < fields.length; i++) {
    const field = fields[i] as string;
    if (field.startsWith(":")) {
      const path = fields[++i] ?? "";
      found.set(path, { path, how: HOW[field.slice(-1)] ?? "edited", added: null, removed: null });
      continue;
    }
    const [, added, removed, path] = /^(\d+|-)\t(\d+|-)\t([\s\S]+)$/.exec(field) ?? [];
    const file = path === undefined ? undefined : found.get(path);
    if (file && added !== "-") [file.added, file.removed] = [Number(added), Number(removed)];
  }
  return [...found.values()];
}

/** The lines of a file that git does not know yet; null for a link, a binary or a large one. */
function linesOf(path: string): number | null {
  let fd: number;
  try {
    fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  } catch {
    return null;
  }
  try {
    const stat = fstatSync(fd);
    if (!stat.isFile() || stat.size > COUNTED_BYTES_MAX) return null;
    const bytes = readFileSync(fd);
    if (bytes.includes(0)) return null;
    let lines = bytes.length > 0 && bytes[bytes.length - 1] !== 0x0a ? 1 : 0;
    for (const byte of bytes) if (byte === 0x0a) lines += 1;
    return lines;
  } catch {
    return null;
  } finally {
    closeSync(fd);
  }
}

/** At most `TREE_MAX` files of a repository: those the task is about first (`near`, its areas), then the ones nearest its root. */
export function nearest(paths: readonly string[], near: readonly string[]): { paths: string[]; more: number } {
  const about = (path: string): number => (near.some((area) => path === area || path.startsWith(`${area}/`)) ? 0 : 1);
  const deep = (path: string): number => path.split("/").length;
  const ranked = paths.map((path) => ({ path, about: about(path), deep: deep(path) }));
  ranked.sort((a, b) => a.about - b.about || a.deep - b.deep || (a.path < b.path ? -1 : 1));
  return { paths: ranked.slice(0, TREE_MAX).map(({ path }) => path).sort(), more: Math.max(paths.length - TREE_MAX, 0) };
}

/** The paths of `git status --porcelain=v1 -z`, both of a renamed one. */
export function statusPaths(text: string): string[] {
  const fields = text.split("\0");
  const paths: string[] = [];
  for (let i = 0; i < fields.length; i++) {
    const field = fields[i] as string;
    if (field.length < 4) continue;
    paths.push(field.slice(3));
    if (/[RC]/.test(field.slice(0, 2))) {
      const source = fields[++i];
      if (source) paths.push(source);
    }
  }
  return paths;
}
