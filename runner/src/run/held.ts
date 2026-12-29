/**
 * A change that passed its tests and its scan and touches a security-sensitive file is held: each member's
 * commit is kept under `refs/abox/held/BRANCH` in agentd's own repository, where no agent can write. A person's approval
 * pushes that commit (`verify-unit.ts`, `approved`), so what is pushed is what was tested and shown.
 */
import type { Git } from "../git.js";
import { maskDiff } from "../mask.js";
import { describeChanges, type ExportedChanges } from "./checks.js";

/** A held member: its commit on its base, its tree, its security-sensitive files, and the tests that passed on it. */
export interface HeldMember {
  repo: string;
  base: string;
  commit: string;
  tree: string;
  guarded: string[];
  validation: Array<{ command: string; code: number; ms?: number }>;
}

export const HELD_GONE = "the change that waited for approval is no longer in abox's repository, so nothing was pushed";

/** The host answered and refused the push: the same push again is refused again. Its own passing trouble is no refusal. */
export function pushRefused(reason: string | null): boolean {
  return reason !== null && /! \[(?:remote )?rejected\]/.test(reason) && !/internal (?:server )?error|cannot lock ref|failed to update ref|timed? ?out/i.test(reason);
}

/** At most this much of the files' diff is shown with the question; the run's page has the whole diff. */
const SHOWN_MAX_CHARS = 6_000;

const heldRef = (branch: string): string => `refs/abox/held/${branch}`;

/** Keeps the member's commit: nothing else refers to it once its slot is released. */
export async function keepHeld(git: Git, cwd: string, branch: string, commit: string): Promise<void> {
  await git.run(["update-ref", heldRef(branch), commit], { cwd });
}

/** The held member's change read again from its commit; null when the commit is gone or is not the one that was held. */
export async function readHeld(git: Git, cwd: string, held: HeldMember, extra: readonly string[] = []): Promise<ExportedChanges | null> {
  const tree = await git.tryRun(["rev-parse", "-q", "--verify", `${held.commit}^{tree}`], { cwd });
  const base = await git.tryRun(["rev-parse", "-q", "--verify", `${held.base}^{commit}`], { cwd });
  if (tree.code !== 0 || tree.stdout.trim() !== held.tree || base.code !== 0) return null;
  return await describeChanges(git, cwd, held, extra);
}

/** The security-sensitive files' own diff, masked and cut after a whole line; "" when git gave none. `under`: before each path. */
export async function guardedDiff(git: Git, cwd: string, changes: ExportedChanges, secrets: readonly string[], options: { under?: string } = {}): Promise<string> {
  const prefixes = options.under === undefined ? [] : [`--src-prefix=a/${options.under}/`, `--dst-prefix=b/${options.under}/`];
  const diff = await git.tryRun(
    ["--literal-pathspecs", "-c", "core.quotePath=false", "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--text", "--unified=3", ...prefixes, changes.base, changes.commit, "--", ...changes.guarded],
    { cwd, untrusted: true },
  );
  if (diff.code !== 0) return "";
  const text = maskDiff(diff.truncated === true ? diff.stdout.slice(0, diff.stdout.lastIndexOf("\n") + 1) : diff.stdout, secrets);
  if (options.under !== undefined || text.length <= SHOWN_MAX_CHARS) return text.trimEnd();
  return `${text.slice(0, text.lastIndexOf("\n", SHOWN_MAX_CHARS))}\n… cut here`;
}
