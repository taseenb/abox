/** The workspace helper's context and git basics (`workspaced.ts`, `workspaced-project.ts`). */
import { lstatSync, mkdirSync, mkdtempSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { LOCAL_ARGS } from "./git.js";
import { runOnce, type SpawnResult } from "../../contracts/lib/run.js";
import { verifyEnv } from "./util.js";
import { cloneTree, slotTree } from "./workspace-proto.js";

export interface HelperOptions {
  root: string;
  gitBin?: string;
  env?: NodeJS.ProcessEnv;
  tmp?: string;
  /** Tests only (agentd's ABOX_AGENTD_GIT_REMOTE): a prepare's remote may be a local repository too. */
  localRemotes?: boolean;
  log?: (text: string) => void;
}

const GIT_TIMEOUT_MS = 15 * 60_000;

export class HelperError extends Error {}

/**
 * `bash -lc COMMAND` with the unit's PATH first again: a login shell's /etc/profile sets PATH outright on Debian
 * (abox's Node and mise would be gone); what it adds (Ubuntu's /snap/bin) is kept after.
 */
export function loginShell(command: string, path: string | undefined): [string, string[]] {
  if (!path) return ["bash", ["-lc", command]];
  return ["bash", ["-lc", 'PATH="$1${PATH:+:$PATH}"; export PATH; shift; eval "$1"', "bash", path, command]];
}

export class Context {
  readonly signal: AbortSignal;
  readonly root: string;
  readonly gitBin: string;
  readonly env: NodeJS.ProcessEnv;
  readonly tmpRoot: string;
  readonly localRemotes: boolean;
  readonly log: (text: string) => void;
  private dirs: string[] = [];

  constructor(
    options: HelperOptions,
    signal: AbortSignal,
  ) {
    this.signal = signal;
    this.root = options.root;
    this.gitBin = options.gitBin ?? "git";
    this.env = verifyEnv(options.env ?? process.env);
    this.tmpRoot = options.tmp ?? tmpdir();
    this.localRemotes = options.localRemotes === true;
    this.log = options.log ?? ((text) => process.stderr.write(`${text}\n`));
  }

  /** The repository's clone: every slot's objects and refs, never a slot itself. */
  cloneDir(slug: string): string {
    return join(this.root, cloneTree(slug));
  }

  dirFor(slug: string, slot: number): string {
    return join(this.root, slotTree(slug, slot));
  }

  scratch(): string {
    const dir = mkdtempSync(join(this.tmpRoot, "abox-workspace-"));
    this.dirs.push(dir);
    return dir;
  }

  cleanup(): void {
    for (const dir of this.dirs) rmSync(dir, { recursive: true, force: true });
    this.dirs = [];
  }

  git(cwd: string, args: string[], extra: NodeJS.ProcessEnv = {}): Promise<SpawnResult> {
    return runOnce(this.gitBin, [...LOCAL_ARGS, ...args], {
      cwd,
      env: { ...this.env, GIT_TERMINAL_PROMPT: "0", GIT_CONFIG_GLOBAL: "/dev/null", ...extra },
      timeoutMs: GIT_TIMEOUT_MS,
      maxBuffer: 32 * 1024 * 1024,
      signal: this.signal,
    });
  }

  async mustGit(cwd: string, args: string[], extra: NodeJS.ProcessEnv = {}): Promise<string> {
    const result = await this.git(cwd, args, extra);
    if (result.code !== 0) throw gitFailed(args, result);
    return result.stdout;
  }
}

export function gitFailed(args: string[], result: SpawnResult): HelperError {
  return new HelperError(`git ${args.slice(0, 3).join(" ")} failed (exit ${result.code}): ${result.stderr.trim() || result.stdout.trim()}`);
}

export async function usable(ctx: Context, dir: string): Promise<boolean> {
  try {
    if (!lstatSync(join(dir, ".git")).isDirectory()) return false;
  } catch {
    return false;
  }
  const result = await ctx.git(dir, ["rev-parse", "--git-dir"]);
  return result.code === 0 && result.stdout.trim() === ".git";
}

/** A slot's `.git` is its own file pointing at the clone's `.git`; a leftover directory or old worktree is unusable. */
export async function usableWorktree(ctx: Context, main: string, dir: string): Promise<boolean> {
  try {
    if (!lstatSync(join(dir, ".git")).isFile()) return false;
  } catch {
    return false;
  }
  const result = await ctx.git(dir, ["rev-parse", "--path-format=absolute", "--git-common-dir"]);
  if (result.code !== 0) return false;
  try {
    return realpathSync(result.stdout.trim()) === realpathSync(join(main, ".git"));
  } catch {
    return false;
  }
}

export async function ensureWorktree(ctx: Context, main: string, dir: string, commit: string): Promise<void> {
  if (await usableWorktree(ctx, main, dir)) return;
  rmSync(dir, { recursive: true, force: true });
  await ctx.mustGit(main, ["worktree", "prune"]);
  await ctx.mustGit(main, ["worktree", "add", "-q", "--force", "--detach", dir, commit]);
}

export async function freshClone(ctx: Context, dir: string, remote: string): Promise<void> {
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true, mode: 0o750 });
  await ctx.mustGit(dir, ["init", "-q"]);
  await ctx.mustGit(dir, ["config", "remote.origin.url", remote]);
  await ctx.mustGit(dir, ["config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*"]);
}
