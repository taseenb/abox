/**
 * The one process that works in the agents' trees, started per connection on abox-workspace.socket as the agents'
 * account, with no credential. Everything it answers is data agentd checks.
 */
import { lstatSync, mkdirSync, rmSync } from "node:fs";
import { Socket } from "node:net";
import { join } from "node:path";
import type { Readable, Writable } from "node:stream";
import { pathToFileURL } from "node:url";

import { remoteProtocol } from "./git.js";
import { commandEnvRefused } from "./repoenv.js";
import { runOnce } from "../../contracts/lib/run.js";
import { tailOutput } from "./util.js";
import { checkoutRun, HELPER_IDENTITY, keepWork } from "./workspaced-branch.js";
import { prepareExploreTree, releaseExplore } from "./workspaced-explore.js";
import { writeCacheExcludes } from "./workspaced-exclude.js";
import { files, statusPaths } from "./workspaced-files.js";
import { dropOf, onlyOf, stageExport } from "./workspaced-export.js";
import { Context, ensureWorktree, freshClone, HelperError, loginShell, usable, usableWorktree, type HelperOptions } from "./workspaced-context.js";
import { detachClone } from "./workspaced-clone.js";
import {
  freshTry,
  projectFolders,
  projectFoldersRequest,
  projectRelease,
  projectReleaseRequest,
  projectReset,
  projectResetRequest,
  projectSlotDir,
  projectSlots,
  projectSlotsRequest,
  projectTargetOf,
} from "./workspaced-project.js";
import {
  aboxSlot,
  bundleSize,
  CHANGES_MAX,
  COMMIT_ID,
  FrameReader,
  exportRef,
  HAVE_MAX,
  isBranchName,
  preparableRef,
  ProtocolError,
  validSlot,
  validSlug,
  writeBundle,
  writeMessage,
  type ChangesRequest,
  type ExportRequest,
  type FilesRequest,
  type PrepareRequest,
  type ReleaseRequest,
  type SlotsRequest,
  type ProjectTarget,
  type ValidateRequest,
  SLOT_MAX,
} from "./workspace-proto.js";

export type { HelperOptions };

const PREPARE_COMMANDS_MS = 20 * 60_000;

export async function serve(input: Readable, output: Writable, options: HelperOptions): Promise<void> {
  const reader = new FrameReader(input);
  const abort = new AbortController();
  const gone = (): void => abort.abort();
  input.once("end", gone);
  input.once("close", gone);
  const ctx = new Context(options, abort.signal);
  try {
    const request = await reader.message();
    switch (request.op) {
      case "prepare":
        await prepare(ctx, prepareRequest(request, ctx.localRemotes), reader, output);
        break;
      case "export":
        await exportChange(ctx, exportRequest(request), output);
        break;
      case "validate":
        await validate(ctx, validateRequest(request), output);
        break;
      case "release":
        await release(ctx, releaseRequest(request), output);
        break;
      case "changes":
        await changes(ctx, changesRequest(request), output);
        break;
      case "files": {
        const asked = filesRequest(request);
        await files(ctx, await slotDir(ctx, asked.repo, asked.slot, asked.project), asked, output);
        break;
      }
      case "slots":
        await slots(ctx, slotsRequest(request), output);
        break;
      case "project-reset":
        await projectReset(ctx, projectResetRequest(request), output);
        break;
      case "project-release":
        await projectRelease(ctx, projectReleaseRequest(request), output);
        break;
      case "project-slots":
        await projectSlots(ctx, projectSlotsRequest(request), output);
        break;
      case "project-folders":
        await projectFolders(ctx, projectFoldersRequest(request), output);
        break;
      default:
        throw new HelperError("an unknown operation");
    }
  } catch (error) {
    const text = error instanceof HelperError || error instanceof ProtocolError ? error.message : String(error);
    ctx.log(`workspace helper: ${text}`);
    if (!abort.signal.aborted) await writeMessage(output, { error: text }).catch(() => undefined);
  } finally {
    input.off("end", gone);
    input.off("close", gone);
    ctx.cleanup();
    await new Promise<void>((resolve) => output.end(() => resolve()));
  }
}

function text(value: unknown, what: string): string {
  if (typeof value !== "string" || value === "") throw new HelperError(`the request has no ${what}`);
  return value;
}

/** A run's branch or an explore's kept one: git's ref-name shape, as a repository's base is held to. */
function branchOf(value: unknown, what: string): string {
  if (!isBranchName(text(value, what))) throw new HelperError(`the request's ${what} is not a branch name`);
  return value as string;
}

function slugOf(value: unknown): string {
  if (!validSlug(value)) throw new HelperError("the request names no valid repository");
  return value;
}

function slotOf(value: unknown): number {
  if (value === undefined) return 0;
  if (!validSlot(value)) throw new HelperError("the request names no valid slot");
  return value;
}

function commitOf(value: unknown, what: string): string {
  if (typeof value !== "string" || !COMMIT_ID.test(value)) throw new HelperError(`the request's ${what} is not a commit id`);
  return value;
}

/** agentd's remote for the agents' `origin`: an https:// URL with no user or password (or, testing, a local one). */
function remoteOf(value: unknown, local: boolean): string {
  const remote = text(value, "remote");
  if (remoteProtocol(remote, local) === null) {
    throw new HelperError(
      local
        ? "the request's remote is neither an https:// URL without a user or password nor a local repository"
        : "the request's remote is not an https:// URL without a user or password",
    );
  }
  return remote;
}

function prepareRequest(request: Record<string, unknown>, localRemotes: boolean): PrepareRequest {
  const mode = request.mode;
  if (mode !== "build" && mode !== "correction" && mode !== "seed" && mode !== "explore") throw new HelperError("the request has no valid mode");
  const target = text(request.target, "target");
  const refs = request.refs;
  if (typeof refs !== "object" || refs === null || Array.isArray(refs)) throw new HelperError("the request has no refs");
  const named: Record<string, string> = {};
  for (const [ref, id] of Object.entries(refs as Record<string, unknown>)) {
    if (!preparableRef(ref)) throw new HelperError("the request names a ref that is neither origin's nor a tag");
    named[ref] = commitOf(id, "object");
  }
  if (!target.startsWith("refs/remotes/origin/") || !(target in named)) throw new HelperError("the request's target is not one of its refs");
  const slot = slotOf(request.slot);
  const project = projectTargetOf(request.project);
  if (mode === "seed" && (slot !== 0 || project || request.resume !== undefined)) throw new HelperError("a seed is the clone's");
  // the explorer's tree: the repository's own, never a slot's or a project's; no prepare command, never fresh; its kept
  // work named by its branch (`kept`), never by a commit (`resume`)
  if (mode === "explore" && (slot !== 0 || project || request.fresh !== undefined || request.commands !== undefined || request.resume !== undefined)) throw new HelperError("an explore is the repository's tree alone");
  if (mode !== "explore" && request.kept !== undefined) throw new HelperError("only an explore names a kept branch");
  return {
    op: "prepare",
    repo: slugOf(request.repo),
    ...(project ? { project } : {}),
    remote: remoteOf(request.remote, localRemotes),
    slot,
    branch: mode === "explore" ? "" : branchOf(request.branch, "branch"),
    mode,
    target,
    refs: named,
    ...(request.fresh === true ? { fresh: true } : {}),
    ...(request.resume !== undefined ? { resume: commitOf(request.resume, "resume") } : {}),
    ...(request.kept !== undefined ? { kept: branchOf(request.kept, "kept branch") } : {}),
    ...(request.commands !== undefined ? { commands: commands(request.commands, "prepare commands") } : {}),
  };
}

function exportRequest(request: Record<string, unknown>): ExportRequest & { slot: number } {
  return { op: "export", repo: slugOf(request.repo), slot: slotOf(request.slot), base: commitOf(request.base, "base"), ...targetOf(request), ...onlyOf(request), ...dropOf(request) };
}

function releaseRequest(request: Record<string, unknown>): ReleaseRequest {
  if (request.explore === true && (request.keep !== undefined || request.project !== undefined)) throw new HelperError("the explorer's tree keeps nothing");
  if (request.base !== undefined && request.keep !== true) throw new HelperError("the request's base goes with keep");
  if (request.explore === true) return { op: "release", repo: slugOf(request.repo), slot: 0, explore: true };
  const base = request.base !== undefined ? { base: commitOf(request.base, "base") } : {};
  return { op: "release", repo: slugOf(request.repo), slot: slotOf(request.slot), ...targetOf(request), ...(request.keep === true ? { keep: true } : {}), ...base };
}

function slotsRequest(request: Record<string, unknown>): SlotsRequest {
  return { op: "slots", repo: slugOf(request.repo) };
}

function changesRequest(request: Record<string, unknown>): ChangesRequest {
  return { op: "changes", repo: slugOf(request.repo), slot: slotOf(request.slot), base: commitOf(request.base, "base"), ...targetOf(request) };
}

function filesRequest({ near, ...request }: Record<string, unknown>): FilesRequest {
  return { ...changesRequest(request), op: "files", ...(near === undefined ? {} : { near: commands(near, "near") }) };
}

function targetOf(request: Record<string, unknown>): { project?: ProjectTarget } {
  const project = projectTargetOf(request.project);
  return project ? { project } : {};
}

function commands(value: unknown, what: string): string[] {
  if (!Array.isArray(value) || !value.every((item) => typeof item === "string")) throw new HelperError(`the request's ${what} is not a list of ${what === "near" ? "paths" : "commands"}`);
  return value as string[];
}

const ENV_MAX = 256;

function envOf(value: unknown): { env: Record<string, string>; dropped: string[] } {
  const env: Record<string, string> = {};
  const dropped: string[] = [];
  if (value === undefined) return { env, dropped };
  if (typeof value !== "object" || value === null || Array.isArray(value)) throw new HelperError("the request's env is not an object");
  const entries = Object.entries(value);
  if (entries.length > ENV_MAX) throw new HelperError("the request's env has too many variables");
  for (const [name, text] of entries) {
    if (typeof text !== "string") throw new HelperError("the request's env is not an object of strings");
    if (commandEnvRefused(name, text)) dropped.push(name);
    else env[name] = text;
  }
  return { env, dropped };
}

function validateRequest(request: Record<string, unknown>): ValidateRequest & { slot: number; dropped: string[] } {
  const deadline = request.deadline_ms;
  if (typeof deadline !== "number" || !Number.isFinite(deadline)) throw new HelperError("the request has no deadline");
  const { env, dropped } = envOf(request.env);
  return {
    op: "validate",
    repo: slugOf(request.repo),
    slot: slotOf(request.slot),
    setup: commands(request.setup, "setup"),
    test: commands(request.test, "test"),
    deadline_ms: deadline,
    env,
    dropped,
    ...targetOf(request),
  };
}

/** The request's tree: the repository's slot, or its member folder in a project's slot (a worktree, slot 0's too). */
function treeDir(ctx: Context, slug: string, slot: number, project?: ProjectTarget): string {
  return project ? join(projectSlotDir(ctx, project.name, slot), project.dir) : ctx.dirFor(slug, slot);
}

async function slotDir(ctx: Context, slug: string, slot: number, project?: ProjectTarget): Promise<string | null> {
  const main = ctx.cloneDir(slug);
  const dir = treeDir(ctx, slug, slot, project);
  return (await usable(ctx, main)) && (await usableWorktree(ctx, main, dir)) ? dir : null;
}

async function haves(ctx: Context, dir: string): Promise<string[]> {
  const found = new Set<string>();
  const head = await ctx.git(dir, ["rev-parse", "-q", "--verify", "HEAD^{commit}"]);
  if (head.code === 0 && COMMIT_ID.test(head.stdout.trim())) found.add(head.stdout.trim());
  const refs = await ctx.git(dir, ["for-each-ref", "--format=%(objectname)", "refs/remotes/origin"]);
  if (refs.code === 0) {
    for (const line of refs.stdout.split("\n")) {
      const id = line.trim();
      if (COMMIT_ID.test(id)) found.add(id);
    }
  }
  return [...found].slice(0, HAVE_MAX);
}

async function prepare(ctx: Context, request: PrepareRequest, reader: FrameReader, output: Writable): Promise<void> {
  // Objects and refs live in the clone (`main`), shared by every worktree; every slot works in its own.
  const slot = request.slot ?? 0;
  const main = ctx.cloneDir(request.repo);
  const project = request.project;
  const dir = treeDir(ctx, request.repo, slot, project);
  if (request.fresh && request.mode !== "seed") await freshTry(ctx, main, dir);
  const exists = await usable(ctx, main);
  const have = exists ? await haves(ctx, main) : [];
  await writeMessage(output, { have, exists });
  if (request.mode === "seed" && exists) {
    await writeMessage(output, { ok: true, seeded: false });
    return;
  }
  const size = bundleSize(await reader.message());
  if (!exists) await freshClone(ctx, main, request.remote);
  writeCacheExcludes(main);
  if (size > 0) {
    const file = join(ctx.scratch(), "prepare.bundle");
    await reader.bytesTo(file, size);
    await ctx.mustGit(main, [
      "fetch",
      "-q",
      "--no-tags",
      "--no-write-fetch-head",
      file,
      "+refs/remotes/origin/*:refs/remotes/origin/*",
      "+refs/tags/*:refs/tags/*",
    ]);
  }
  for (const [ref, id] of Object.entries(request.refs)) {
    const present = await ctx.git(main, ["cat-file", "-e", id]);
    if (present.code !== 0) throw new HelperError(`the working tree does not hold the object agentd named for ${ref}`);
    await ctx.mustGit(main, ["update-ref", ref, id]);
  }
  const commit = request.refs[request.target] as string;
  const fetched = (await ctx.mustGit(main, ["rev-parse", "--verify", `${request.target}^{commit}`])).trim();
  if (fetched !== commit) throw new HelperError(`${request.target} is not a commit agentd named`);
  // a seed prepares the clone only
  if (request.mode === "seed") {
    await writeMessage(output, { ok: true, head: commit });
    return;
  }
  // the explorer's tree: detached at the kept branch's head or the target's commit, no branch moved
  if (request.mode === "explore") return await prepareExploreTree(ctx, main, request, commit, output);
  await detachClone(ctx, main);
  if (project) mkdirSync(projectSlotDir(ctx, project.name, slot), { recursive: true, mode: 0o750 });
  await ensureWorktree(ctx, main, dir, commit);

  await checkoutRun(ctx, main, dir, request, commit);
  // a resume's tree is on its kept work's base: the commit the delivery diffs from
  const head = request.resume ?? commit;
  const deadline = Date.now() + PREPARE_COMMANDS_MS;
  const env = { ...ctx.env, ABOX_SLOT: aboxSlot(slot, project) };
  for (const command of request.commands ?? []) {
    const result = await runOnce(...loginShell(command, ctx.env.PATH), {
      cwd: dir,
      env,
      timeoutMs: Math.max(deadline - Date.now(), 1),
      maxBuffer: 16 * 1024 * 1024,
      signal: ctx.signal,
    });
    if (ctx.signal.aborted) return;
    if (result.code !== 0 || result.timedOut) {
      const said = tailOutput(`${result.stdout}\n${result.stderr}`, 20, 2000);
      await writeMessage(output, { ok: false, head, command, code: result.code, output: said, timedOut: result.timedOut });
      return;
    }
  }
  await writeMessage(output, { ok: true, head });
}

async function exportChange(ctx: Context, request: ExportRequest & { slot: number }, output: Writable): Promise<void> {
  const dir = await slotDir(ctx, request.repo, request.slot, request.project);
  if (dir === null) throw new HelperError("the working tree is missing");
  const base = await ctx.git(dir, ["cat-file", "-e", `${request.base}^{commit}`]);
  if (base.code !== 0) throw new HelperError("the working tree does not hold the prepared commit");
  await stageExport(ctx, dir, request);
  const tree = (await ctx.mustGit(dir, ["write-tree"])).trim();
  const baseTree = (await ctx.mustGit(dir, ["rev-parse", `${request.base}^{tree}`])).trim();
  if (tree === baseTree) {
    await writeMessage(output, { changes: false });
    return;
  }
  const commit = (await ctx.mustGit(dir, ["commit-tree", tree, "-p", request.base, "-m", "abox export"], HELPER_IDENTITY)).trim();
  const ref = exportRef(request.repo, request.slot, request.project);
  await ctx.mustGit(dir, ["update-ref", ref, commit]);
  const file = join(ctx.scratch(), "export.bundle");
  await ctx.mustGit(dir, ["bundle", "create", "-q", file, ref, `^${request.base}`]);
  await writeBundle(output, file);
  await writeMessage(output, { ok: true, commit });
}

async function validate(ctx: Context, request: ValidateRequest & { slot: number; dropped: string[] }, output: Writable): Promise<void> {
  const dir = await slotDir(ctx, request.repo, request.slot, request.project);
  if (dir === null) throw new HelperError("the working tree is missing");
  if (request.dropped.length > 0) ctx.log(`workspace helper: left out of ${request.repo}'s environment: ${request.dropped.join(", ")}`);
  const env = { ...ctx.env, ...request.env, ABOX_SLOT: aboxSlot(request.slot, request.project) };
  const deadline = Date.now() + request.deadline_ms;
  const steps: Array<["setup" | "tests", string]> = [
    ...request.setup.map((command): ["setup", string] => ["setup", command]),
    ...request.test.map((command): ["tests", string] => ["tests", command]),
  ];
  for (const [kind, command] of steps) {
    const remaining = deadline - Date.now();
    if (remaining <= 0) {
      await writeMessage(output, { timeout: kind });
      break;
    }
    const result = await runOnce(...loginShell(command, ctx.env.PATH), {
      cwd: dir,
      env,
      timeoutMs: remaining,
      maxBuffer: 16 * 1024 * 1024,
      signal: ctx.signal,
    });
    if (ctx.signal.aborted) return;
    const output_ = tailOutput(`${result.stdout}\n${result.stderr}`);
    await writeMessage(output, { kind, command, code: result.code, output: output_, timedOut: result.timedOut });
    if (result.code !== 0) break;
  }
  await writeMessage(output, { done: true });
}

async function release(ctx: Context, request: ReleaseRequest, output: Writable): Promise<void> {
  if (request.explore) return await releaseExplore(ctx, request.repo, output);
  const main = ctx.cloneDir(request.repo);
  const clone = await usable(ctx, main);
  const dir = treeDir(ctx, request.repo, request.slot, request.project);
  // `keep`: the run's changes committed to its branch first; a failed commit removes nothing
  const kept = request.keep ? { kept: await keepWork(ctx, main, dir, request.base) } : {};
  if (clone) await ctx.git(main, ["worktree", "remove", "--force", dir]);
  rmSync(dir, { recursive: true, force: true });
  if (clone) {
    await ctx.mustGit(main, ["worktree", "prune"]);
    await detachClone(ctx, main);
  }
  await writeMessage(output, { ok: true, ...kept });
}

async function changes(ctx: Context, request: ChangesRequest, output: Writable): Promise<void> {
  const dir = await slotDir(ctx, request.repo, request.slot, request.project);
  if (dir === null) throw new HelperError("the working tree is missing");
  if ((await ctx.git(dir, ["cat-file", "-e", `${request.base}^{commit}`])).code !== 0) {
    throw new HelperError("the working tree does not hold the base commit");
  }
  const committed = await ctx.mustGit(dir, ["diff", "--name-only", "-z", "--no-renames", `${request.base}...HEAD`]);
  // another run's worktree, read while that run works: no index refresh, so no index.lock in the way of its own `git add`
  const status = await ctx.mustGit(dir, ["--no-optional-locks", "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=normal"]);
  const paths = new Set<string>(committed.split("\0").filter((path) => path !== ""));
  for (const path of statusPaths(status)) paths.add(path);
  await writeMessage(output, paths.size > CHANGES_MAX ? { too_many: true } : { paths: [...paths] });
}

async function slots(ctx: Context, request: SlotsRequest, output: Writable): Promise<void> {
  const present: number[] = [];
  const usableSlots: number[] = [];
  for (let slot = 0; slot <= SLOT_MAX; slot++) {
    try {
      if (!lstatSync(ctx.dirFor(request.repo, slot)).isDirectory()) continue;
    } catch {
      continue;
    }
    present.push(slot);
    if ((await slotDir(ctx, request.repo, slot)) !== null) usableSlots.push(slot);
  }
  await writeMessage(output, { present, usable: usableSlots });
}

async function main(): Promise<void> {
  const root = process.env.ABOX_WORKSPACE_ROOT ?? "";
  if (!root.startsWith("/")) {
    process.stderr.write("workspace helper: ABOX_WORKSPACE_ROOT is not an absolute path\n");
    process.exitCode = 1;
    return;
  }
  delete process.env.ABOX_WORKSPACE_ROOT;
  const connection = new Socket({ fd: 0, readable: true, writable: true });
  connection.on("error", () => undefined);
  await serve(connection, connection, { root });
  connection.destroy();
  setTimeout(() => process.exit(process.exitCode ?? 0), 5_000).unref();
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  void main();
}
