/**
 * The workspace helper's project slots: `project.NAME@k/DIR` is a worktree of the member's clone,
 * `scratch/` beside the members is the slot's own. A member folder goes through the clone its `.git` file names.
 */
import { lstatSync, mkdirSync, readdirSync, readFileSync, realpathSync, rmSync } from "node:fs";
import type { Writable } from "node:stream";
import { join } from "node:path";

import { keepWork } from "./workspaced-branch.js";
import { Context, HelperError, usable, usableWorktree } from "./workspaced-context.js";
import {
  COMMIT_ID,
  isProjectName,
  projectSlotTree,
  SLOT_MAX,
  validMemberDir,
  validProjectTarget,
  validSlot,
  writeMessage,
  type ProjectFoldersRequest,
  type ProjectResetRequest,
  type ProjectReleaseRequest,
  type ProjectSlotsRequest,
  type ProjectTarget,
  type KeptMember,
} from "./workspace-proto.js";

/** A request's optional `project` target, checked by pattern as a slug is. */
export function projectTargetOf(value: unknown): ProjectTarget | undefined {
  if (value === undefined) return undefined;
  if (!validProjectTarget(value)) throw new HelperError("the request names no valid project");
  return { name: value.name, dir: value.dir };
}

function projectOf(value: unknown): string {
  if (!isProjectName(value)) throw new HelperError("the request names no valid project");
  return value;
}

function slotOf(value: unknown): number {
  if (!validSlot(value)) throw new HelperError("the request names no valid slot");
  return value;
}

export function projectResetRequest(request: Record<string, unknown>): ProjectResetRequest {
  const keep = request.keep;
  if (!Array.isArray(keep) || !keep.every((dir) => validMemberDir(dir))) throw new HelperError("the request's keep is not a list of folders");
  return { op: "project-reset", project: projectOf(request.project), slot: slotOf(request.slot), keep: keep as string[] };
}

export function projectReleaseRequest(request: Record<string, unknown>): ProjectReleaseRequest {
  const bases = basesOf(request.bases, request.keep === true);
  return { op: "project-release", project: projectOf(request.project), slot: slotOf(request.slot), ...(request.keep === true ? { keep: true } : {}), ...bases };
}

/** `bases`, with `keep` only: member folder to the commit it was prepared on. */
function basesOf(value: unknown, keep: boolean): { bases?: Record<string, string> } {
  if (value === undefined) return {};
  const entries = value !== null && typeof value === "object" && !Array.isArray(value) ? Object.entries(value) : null;
  if (!keep || entries === null || !entries.every(([dir, base]) => validMemberDir(dir) && typeof base === "string" && COMMIT_ID.test(base))) {
    throw new HelperError("the request's bases need keep, and member folders' commit ids");
  }
  return { bases: Object.fromEntries(entries) as Record<string, string> };
}

/** The listing takes nothing: a request with any other field is refused. */
export function projectFoldersRequest(request: Record<string, unknown>): ProjectFoldersRequest {
  if (Object.keys(request).some((key) => key !== "op")) throw new HelperError("the request carries fields the listing does not take");
  return { op: "project-folders" };
}

export function projectSlotsRequest(request: Record<string, unknown>): ProjectSlotsRequest {
  const members = request.members;
  if (members === undefined) return { op: "project-slots", project: projectOf(request.project) };
  if (!Array.isArray(members) || !members.every((dir) => validMemberDir(dir))) throw new HelperError("the request's members is not a list of folders");
  return { op: "project-slots", project: projectOf(request.project), members: members as string[] };
}

export function projectSlotDir(ctx: Context, name: string, slot: number): string {
  return join(ctx.root, projectSlotTree(name, slot));
}

function realRoot(root: string): string {
  try {
    return realpathSync(root);
  } catch {
    return root;
  }
}

/** A slug tree's clone directly under the root (`OWNER__REPO`, no slot suffix). */
const CLONE_TREE = /^[A-Za-z0-9_.-]+__[A-Za-z0-9_.-]+$/;

/** The clone a member folder's `.git` file names (`gitdir: <root>/<TREE>/.git/worktrees/<id>`), or null. */
function cloneOf(ctx: Context, dir: string): string | null {
  let text: string;
  try {
    // a symlink is never followed out of the slot's folder
    if (!lstatSync(dir).isDirectory() || !lstatSync(join(dir, ".git")).isFile()) return null;
    text = readFileSync(join(dir, ".git"), "utf8");
  } catch {
    return null;
  }
  const match = /^gitdir: (.+)\n?$/.exec(text);
  if (!match) return null;
  const gitdir = match[1] as string;
  // git writes the clone's real path (the root may sit behind a symlink, as macOS's /var does)
  const prefix = [ctx.root, realRoot(ctx.root)].map((root) => `${root.replace(/\/+$/, "")}/`).find((root) => gitdir.startsWith(root));
  if (prefix === undefined) return null;
  const parts = gitdir.slice(prefix.length).split("/");
  if (parts.length !== 4 || parts[1] !== ".git" || parts[2] !== "worktrees" || !/^[A-Za-z0-9_.-]+$/.test(parts[3] as string)) return null;
  const tree = parts[0] as string;
  if (!CLONE_TREE.test(tree) || tree.split("__").some((part) => part === "." || part === "..")) return null;
  return join(ctx.root, tree);
}

/** A member folder removed: through its clone when its `.git` names one, then the folder itself (never followed out). */
async function removeMember(ctx: Context, dir: string): Promise<void> {
  const main = cloneOf(ctx, dir);
  const clone = main !== null && (await usable(ctx, main));
  if (clone) await ctx.git(main, ["worktree", "remove", "--force", dir]);
  rmSync(dir, { recursive: true, force: true });
  if (clone) await ctx.git(main, ["worktree", "prune"]);
}

function entries(dir: string): string[] {
  try {
    return readdirSync(dir);
  } catch {
    return [];
  }
}

function isDirectory(path: string): boolean {
  try {
    return lstatSync(path).isDirectory();
  } catch {
    return false;
  }
}

export async function projectReset(ctx: Context, request: ProjectResetRequest, output: Writable): Promise<void> {
  const slotDir = projectSlotDir(ctx, request.project, request.slot);
  if (!isDirectory(slotDir)) {
    rmSync(slotDir, { force: true });
    mkdirSync(slotDir, { recursive: true, mode: 0o750 });
  }
  const scratch = join(slotDir, "scratch");
  rmSync(scratch, { recursive: true, force: true });
  for (const entry of entries(slotDir)) {
    if (entry === "scratch" || request.keep.includes(entry)) continue;
    await removeMember(ctx, join(slotDir, entry));
  }
  mkdirSync(scratch, { mode: 0o750 });
  await writeMessage(output, { ok: true });
}

export async function projectRelease(ctx: Context, request: ProjectReleaseRequest, output: Writable): Promise<void> {
  const slotDir = projectSlotDir(ctx, request.project, request.slot);
  const members = isDirectory(slotDir) ? entries(slotDir).filter((entry) => entry !== "scratch").sort() : [];
  // `keep`: every member's work is kept before any folder goes, so a failed commit removes nothing
  const kept: KeptMember[] = [];
  for (const dir of request.keep ? members : []) {
    const main = cloneOf(ctx, join(slotDir, dir));
    const base = request.bases !== undefined && Object.hasOwn(request.bases, dir) ? request.bases[dir] : undefined;
    if (main !== null && validMemberDir(dir)) kept.push({ dir, kept: await keepWork(ctx, main, join(slotDir, dir), base) });
  }
  for (const entry of members) await removeMember(ctx, join(slotDir, entry));
  rmSync(slotDir, { recursive: true, force: true });
  await writeMessage(output, { ok: true, ...(request.keep ? { kept } : {}) });
}

/**
 * The projects that have a slot's folder `project.NAME@k` under the root, by NAME (a removed project's too), never a
 * link; a valid project name and slot only, each name once.
 */
export async function projectFolders(ctx: Context, _request: ProjectFoldersRequest, output: Writable): Promise<void> {
  const names = new Set<string>();
  for (const entry of entries(ctx.root)) {
    if (!entry.startsWith("project.") || !isDirectory(join(ctx.root, entry))) continue;
    const [name, slot, ...rest] = entry.slice(8).split("@");
    if (rest.length > 0 || !isProjectName(name)) continue;
    if (slot === undefined || !/^\d$/.test(slot) || !validSlot(Number(slot))) continue;
    names.add(name);
  }
  await writeMessage(output, { names: [...names].sort() });
}

/** A member folder that is a usable worktree of the clone its `.git` names. */
async function usableMember(ctx: Context, dir: string): Promise<boolean> {
  const main = cloneOf(ctx, dir);
  return main !== null && (await usable(ctx, main)) && (await usableWorktree(ctx, main, dir));
}

export async function projectSlots(ctx: Context, request: ProjectSlotsRequest, output: Writable): Promise<void> {
  const present: number[] = [];
  const usableSlots: number[] = [];
  for (let slot = 0; slot <= SLOT_MAX; slot++) {
    const slotDir = projectSlotDir(ctx, request.project, slot);
    if (!isDirectory(slotDir)) continue;
    present.push(slot);
    // with the members named, only their folders count: another entry at the root (a file, a node_modules, a .git) is
    // cleared by the next reset and never makes a live run's slot prepared again
    const checked = request.members ?? entries(slotDir).filter((entry) => entry !== "scratch");
    let ok = true;
    for (const entry of checked) {
      if (!(await usableMember(ctx, join(slotDir, entry)))) ok = false;
    }
    if (ok) usableSlots.push(slot);
  }
  await writeMessage(output, { present, usable: usableSlots });
}

/** A clone with any worktree (a repository's slot or a project's member) is never deleted. */
async function hasWorktrees(ctx: Context, main: string): Promise<boolean> {
  if (!(await usable(ctx, main))) return false;
  await ctx.git(main, ["worktree", "prune"]);
  const listed = await ctx.git(main, ["worktree", "list", "--porcelain"]);
  if (listed.code !== 0) return true;
  return listed.stdout.split("\n").filter((line) => line.startsWith("worktree ")).length > 1;
}

/** A fresh try removes the slot's worktree, and the clone too only when no other slot's worktree lives on it. */
export async function freshTry(ctx: Context, main: string, dir: string): Promise<void> {
  rmSync(dir, { recursive: true, force: true });
  // else only what an interrupted git command left goes: that run's work stays
  if (await hasWorktrees(ctx, main)) for (const lock of ["index.lock", "HEAD.lock"]) rmSync(join(main, ".git", lock), { force: true });
  else rmSync(main, { recursive: true, force: true });
}
