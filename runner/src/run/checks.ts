/**
 * Delivery's checks before the push: export the agent's changes, run setup and tests, scan the diff and summary.
 */
import { existsSync } from "node:fs";
import { join } from "node:path";

import { addedLines, preparedRef, PREPARED_MISSING, TOO_LARGE_TO_SCAN, type CommandResult, type WorkspaceAccess } from "./build.js";
import { highRiskPaths, isGuardedPath, isProtectedLink } from "./policy.js";
import type { Steps } from "./verify.js";
import type { RepoConfig } from "../config.js";
import type { Git } from "../git.js";
import { errorMessage, hasSecret, redact } from "../util.js";
import { WorkspaceError } from "../workspace.js";

function commandFailure(kind: "setup" | "tests", result: CommandResult): string {
  const output = result.output.trim();
  const status = result.timedOut ? "timed out" : `exit ${result.code}`;
  if (!output) {
    const hint = result.code === 127 ? "; the program is not installed" : "";
    return `${kind} failed: \`${result.command}\` (${status})\n\n(no output${hint})`;
  }
  return `${kind} failed: \`${result.command}\` (${status})\n\n${output}`;
}

export interface ExportedChanges {
  base: string;
  commit: string;
  tree: string;
  paths: string[];
  added: string;
  highRisk: string[];
  /** Its security-sensitive files: CI and ownership paths, and a symbolic link where the host reads them. */
  guarded: string[];
}

/** git's own diff: no external diff program, textconv or attributes (the scans see pushed bytes). */
const PLAIN_DIFF = ["--no-ext-diff", "--no-textconv"];

/** `only`: the paths whose changes alone are exported (the planning run's plan folder); `drop`: the paths the change removes. */
export async function exportChanges(git: Git, access: WorkspaceAccess, repo: RepoConfig, branch: string, extra: readonly string[] = [], only?: readonly string[], drop?: readonly string[]): Promise<{ base: string; changes: ExportedChanges | null }> {
  const cwd = access.repoDir;
  const prepared = existsSync(join(cwd, "HEAD"))
    ? await git.tryRun(["rev-parse", "-q", "--verify", `${preparedRef(branch)}^{commit}`], { cwd })
    : { code: 1, stdout: "" };
  if (prepared.code !== 0) throw new Error(PREPARED_MISSING);
  const base = prepared.stdout.trim();
  const exported = await access.helper.export({ git, repoDir: cwd, repo: repo.slug, slot: access.slot ?? 0, base, ...(access.project ? { project: access.project } : {}), ...(only ? { only } : {}), ...(drop ? { drop } : {}) });
  if (!exported) return { base, changes: null };
  return { base, changes: await describeChanges(git, cwd, { base, commit: exported.commit, tree: exported.tree }, extra) };
}

/** A change of agentd's own repository, read by git alone: its paths, its added lines (the scan's), its flags. */
export async function describeChanges(git: Git, cwd: string, held: { base: string; commit: string; tree: string }, extra: readonly string[] = []): Promise<ExportedChanges> {
  const { base, commit, tree } = held;
  // A rename is its old and new path, unquoted (a moved workflow file is a workflow change); every added line is text
  // (a NUL byte or `-diff` attribute hides none); a diff cut short is refused, never scanned in part.
  const listed = await git.tryRun(["-c", "core.quotePath=false", "diff", ...PLAIN_DIFF, "--no-renames", "-z", "--name-only", base, commit], { cwd });
  const diff = await git.tryRun(["-c", "core.quotePath=false", "diff", ...PLAIN_DIFF, "--no-renames", "--text", "--unified=0", base, commit], { cwd, untrusted: true });
  const raw = await git.tryRun(["diff-tree", "-r", "-z", "--no-renames", "--no-commit-id", base, commit], { cwd });
  for (const result of [listed, diff, raw]) {
    if (result.code !== 0) throw new Error(`git diff failed (exit ${result.code}): ${result.stderr.trim()}`);
    if (result.truncated) throw new Error(TOO_LARGE_TO_SCAN);
  }
  const paths = listed.stdout.split("\0").filter(Boolean);
  // a symbolic link the change adds where the host reads CI or ownership (a `.github` that points elsewhere)
  const fields = raw.stdout.split("\0");
  const links: string[] = [];
  for (let i = 0; i + 1 < fields.length; i += 2) {
    const meta = /^:\d+ (\d+) /.exec(fields[i] ?? "");
    const path = fields[i + 1] ?? "";
    if (meta?.[1] === "120000" && isProtectedLink(path, extra)) links.push(path);
  }
  const guarded = [...new Set([...paths.filter((path) => isGuardedPath(path, extra)), ...links])];
  return { base, commit, tree, paths, added: addedLines(diff.stdout), highRisk: highRiskPaths(paths), guarded };
}

export function exportFailure(error: unknown, secretValues: string[]): string {
  // every reason is redacted, git's own words in a refused export's too
  return redact(errorMessage(error), secretValues);
}

/** A helper that did not answer or broke off: the delivery stays pending and the next tick tries again. */
export function transient(error: unknown): boolean {
  return error instanceof WorkspaceError && error.transient;
}

export interface ValidationOutcome {
  validation: CommandResult[];
  reason: string | null;
  transient?: boolean;
}

export async function validateChanges(options: {
  access: WorkspaceAccess;
  repo: RepoConfig;
  changes: ExportedChanges;
  summary: string;
  secretValues: string[];
  credentials: string[];
  issue: number;
  env?: Record<string, string>;
  signal?: AbortSignal;
  /** Why the tests step is skipped (a plan changes no code): said in the step's ledger line. */
  skipTests?: string;
  steps: Steps;
  log: (event: Record<string, unknown>) => void;
}): Promise<ValidationOutcome> {
  const { access, repo, changes, summary, secretValues, credentials, issue, steps, log } = options;
  if (options.skipTests !== undefined) {
    steps.skipBecause("tests", options.skipTests);
    return scan(changes, summary, credentials, [], steps);
  }
  steps.start("tests");
  let outcome: Awaited<ReturnType<WorkspaceAccess["helper"]["validate"]>>;
  try {
    outcome = await access.helper.validate({
      repo: repo.slug,
      slot: access.slot ?? 0,
      ...(access.project ? { project: access.project } : {}),
      setup: repo.setup,
      test: repo.test,
      deadlineMs: repo.timeout_min * 60_000,
      ...(options.env ? { env: options.env } : {}),
      ...(options.signal ? { signal: options.signal } : {}),
    });
  } catch (error) {
    steps.end("tests", "failed");
    throw error;
  }
  const validation: CommandResult[] = outcome.results.map(({ command, code, output, timedOut, ms }) => ({ command, code, output, timedOut, ms }));
  const failed = outcome.results.find((result) => result.code !== 0);
  const testsFailed = failed !== undefined || outcome.timeout !== null;
  steps.end("tests", testsFailed ? "failed" : repo.setup.length + repo.test.length === 0 ? "skipped" : "ok");
  if (failed) {
    const { kind, ...result } = failed;
    return { validation, reason: redact(commandFailure(kind, result), secretValues) };
  }
  if (outcome.timeout === "setup") return { validation, reason: "setup timed out" };
  if (outcome.timeout === "tests") return { validation, reason: "tests timed out" };
  if (repo.test.length === 0) {
    log({ level: "warn", msg: "no tests configured", repo: repo.slug, issue });
  }

  return scan(changes, summary, credentials, validation, steps);
}

/** The scan step: no credential-looking value in the diff or the summary. */
export function scan(changes: Pick<ExportedChanges, "added">, summary: string, credentials: string[], validation: CommandResult[], steps: Steps): ValidationOutcome {
  steps.start("scan");
  if (hasSecret(changes.added, credentials) || hasSecret(summary, credentials)) {
    steps.end("scan", "failed");
    return { validation, reason: "the diff or summary contains a credential-looking value" };
  }
  steps.end("scan", "ok");
  return { validation, reason: null };
}
