/**
 * Whether a run may build now beside the other runs of its repository, or waits: a pure rule (`decide`) and a thin
 * gatherer (`schedule`) that writes the `scheduled` ledger line. Never a model call: any doubt means wait.
 */
import { existsSync } from "node:fs";
import { join } from "node:path";

import { preparedRef } from "../run/build.js";
import { normaliseAreas, WHOLE_REPOSITORY } from "../run/verdict.js";
import type { ActiveRun } from "../state.js";
import { recordedUnit, unitKeyOfRun, unitOfRun, type Member } from "../units.js";
import { errorMessage } from "../util.js";
import { accessFor } from "./context.js";
import { ledgerKeys } from "./items.js";
import type { Deps } from "./deps.js";
import { holdsSlot } from "./runstore.js";

const HOT_FILES = new Set([
  "package.json",
  "package-lock.json",
  "npm-shrinkwrap.json",
  "pnpm-lock.yaml",
  "pnpm-workspace.yaml",
  "yarn.lock",
  "bun.lock",
  "bun.lockb",
  "go.mod",
  "go.sum",
  "go.work",
  "Cargo.toml",
  "Cargo.lock",
  "pyproject.toml",
  "uv.lock",
  "poetry.lock",
  "Pipfile.lock",
  "Gemfile",
  "Gemfile.lock",
  "composer.json",
  "composer.lock",
]);

const LEDGER_PATHS_MAX = 50;

type ChangesSeen = { paths: string[] } | { tooMany: true } | { failed: string };

/** Another run of the repository: its thread and, when its channel numbers threads, its number (the reason's `#N`). */
export interface OtherRun {
  run_id: string;
  thread: string;
  number?: number;
  areas: string[];
  changes: ChangesSeen;
}

/** A run's name in a reason: `#N`, else its thread. */
const runRef = (other: Pick<OtherRun, "thread" | "number">): string => (other.number !== undefined ? `#${other.number}` : other.thread);

export interface Decision {
  decision: "run" | "wait";
  reason: string;
  blocker?: { run_id: string; thread: string; number?: number; overlap?: [string, string] };
  /** The hot file that is why: the comment spans it (never re-parsed). */
  hot?: { path: string; mine: boolean };
}

function trimmed(path: string): string {
  return path.length > 1 ? path.replace(/\/+$/, "") : path;
}

/** Equal, or one a directory prefix of the other at a `/` boundary; the whole repository overlaps everything. */
export function overlaps(a: string, b: string): boolean {
  const x = trimmed(a);
  const y = trimmed(b);
  if (x === WHOLE_REPOSITORY || y === WHOLE_REPOSITORY) return true;
  return x === y || x.startsWith(`${y}/`) || y.startsWith(`${x}/`);
}

export function isHot(path: string): boolean {
  const parts = trimmed(path).split("/");
  if (parts.includes("migrations")) return true;
  const base = parts[parts.length - 1] ?? "";
  return HOT_FILES.has(base) || /^requirements.*\.txt$/.test(base);
}

export function decide(candidate: string[], others: OtherRun[]): Decision {
  if (others.length === 0) return { decision: "run", reason: "no other run of this repository is in flight" };
  if (candidate.length === 0) return { decision: "wait", reason: "triage named no areas for this change" };
  if (candidate.includes(WHOLE_REPOSITORY)) return { decision: "wait", reason: "this change may touch the whole repository" };
  const first = others[0] as OtherRun;
  const hot = candidate.find(isHot);
  if (hot) {
    return { decision: "wait", reason: `this change touches \`${hot}\``, blocker: blockerOf(first), hot: { path: hot, mine: true } };
  }
  for (const other of others) {
    const blocker = blockerOf(other);
    const run = runRef(other);
    if (other.areas.length === 0) return { decision: "wait", reason: `run ${run} named no areas`, blocker };
    if (other.areas.includes(WHOLE_REPOSITORY)) return { decision: "wait", reason: `run ${run} may touch the whole repository`, blocker };
    if ("failed" in other.changes) return { decision: "wait", reason: `what run ${run} changed could not be read`, blocker };
    if ("tooMany" in other.changes) return { decision: "wait", reason: `run ${run} changed too many paths`, blocker };
    const theirs = [...other.areas, ...other.changes.paths];
    const hotTheirs = theirs.find(isHot);
    if (hotTheirs) {
      return { decision: "wait", reason: `run ${run} is changing \`${trimmed(hotTheirs)}\``, blocker, hot: { path: trimmed(hotTheirs), mine: false } };
    }
    for (const mine of candidate) {
      const hit = theirs.find((path) => overlaps(mine, path));
      if (hit !== undefined) {
        return { decision: "wait", reason: `run ${run} is changing \`${trimmed(hit)}\``, blocker: { ...blocker, overlap: [mine, hit] } };
      }
    }
  }
  return { decision: "run", reason: `no overlap with the ${others.length === 1 ? "run" : `${others.length} runs`} in flight` };
}

function blockerOf(other: OtherRun): NonNullable<Decision["blocker"]> {
  return { run_id: other.run_id, thread: other.thread, ...(other.number !== undefined ? { number: other.number } : {}) };
}

/**
 * The runs a run is decided against: its own unit's and another unit's that shares a repository with it, a project run
 * and its member's own run either way (`acrossUnits`). With no project run in flight, its repository's.
 */
export function othersOf(d: Deps, run: ActiveRun): ActiveRun[] {
  const unit = unitKeyOfRun(run);
  return d.store
    .list()
    .filter((other) => unitKeyOfRun(other) === unit || acrossUnits(d, run, other))
    .filter((other) => other.run_id !== run.run_id && holdsSlot(other) && !other.ending && (other.areas !== undefined || other.phase !== "triaging"));
}

/** Another unit's run sharing a repository with the run: one of them a project run (its members are its repositories). */
function acrossUnits(d: Deps, run: ActiveRun, other: ActiveRun): boolean {
  if (recordedUnit(run)?.layout === "flat" && recordedUnit(other)?.layout === "flat") return false;
  if (unitKeyOfRun(other) === unitKeyOfRun(run)) return false;
  const theirs = reposOf(d, other);
  return [...reposOf(d, run)].some((slug) => theirs.has(slug));
}

/** The repositories a run may change (any case): its own and its unit's members (a flat unit's: its own). */
function reposOf(d: Deps, run: ActiveRun): Set<string> {
  const repos = new Set([run.repo.toLowerCase()]);
  for (const member of unitOfRun(d.config, run).members) repos.add(member.repo.slug.toLowerCase());
  return repos;
}

/**
 * A correction that starts alone in a repository that may run several names its areas anyway, so a later run is decided
 * against them.
 */
export function correctionNamesAreas(d: Deps, run: ActiveRun): boolean {
  return d.store.cap(unitOfRun(d.config, run)) > 1 || othersOf(d, run).length > 0;
}

async function changesOf(d: Deps, other: ActiveRun): Promise<ChangesSeen> {
  try {
    const unit = unitOfRun(d.config, other);
    if (unit.layout === "nested") return await projectChanges(d, other, unit.name, unit.members);
    const prepared = await preparedBase(d, other.repo, other.branch);
    if (typeof prepared !== "string") return prepared;
    const seen = await d.workspace.changes({ repo: other.repo, slot: other.slot ?? 0, base: prepared });
    return "tooMany" in seen ? { tooMany: true } : { paths: seen.paths };
  } catch (error) {
    return { failed: errorMessage(error) };
  }
}

/** The commit the run's branch was prepared at in agentd's repository of `slug`. */
export async function preparedBase(d: Deps, slug: string, branch: string): Promise<string | { failed: string }> {
  const { repoDir } = accessFor(d, slug);
  if (!existsSync(join(repoDir, "HEAD"))) return { failed: "agentd has no repository" };
  const prepared = await d.git.forRepo(slug).tryRun(["rev-parse", "-q", "--verify", `${preparedRef(branch)}^{commit}`], { cwd: repoDir });
  return prepared.code !== 0 ? { failed: "the run was not prepared" } : prepared.stdout.trim();
}

/** A project run's changes: each member's, its paths under the member's folder (a project's areas start with one). */
async function projectChanges(d: Deps, other: ActiveRun, name: string, members: Member[]): Promise<ChangesSeen> {
  if (members.length === 0) return { failed: "the project is no longer configured" };
  const paths: string[] = [];
  for (const member of members) {
    const prepared = await preparedBase(d, member.repo.slug, other.branch);
    if (typeof prepared !== "string") return prepared;
    const project = { name, dir: member.folder };
    const seen = await d.workspace.changes({ repo: member.repo.slug, project, slot: other.slot ?? 0, base: prepared });
    if ("tooMany" in seen) return { tooMany: true };
    paths.push(...seen.paths.map((path) => `${member.folder}/${path}`));
  }
  return { paths };
}

export async function schedule(d: Deps, run: ActiveRun, options: { quietIf?: string } = {}): Promise<Decision> {
  const candidate = run.areas ?? [];
  const gathered: OtherRun[] = [];
  for (const other of othersOf(d, run)) {
    // another unit's run (a project's and its member's own) counts as changing the whole repository: any doubt means wait
    const across = unitKeyOfRun(other) !== unitKeyOfRun(run);
    gathered.push({
      run_id: other.run_id,
      thread: other.thread,
      ...(other.number !== undefined ? { number: other.number } : {}),
      areas: across ? [WHOLE_REPOSITORY] : (other.areas ?? []),
      changes: across ? { paths: [] } : await changesOf(d, other),
    });
  }
  const still = new Set(othersOf(d, run).map((other) => other.run_id));
  const others = gathered.filter((other) => still.has(other.run_id));
  const decision = decide(candidate, others);
  if (decision.decision === "wait" && options.quietIf === decision.reason) return decision;
  d.ledger.appendEvent({
    ...ledgerKeys(run),
    stage: "scheduled",
    decision: decision.decision,
    reason: decision.reason,
    areas: candidate.slice(0, LEDGER_PATHS_MAX),
    others: others.map((other) => ({
      run_id: other.run_id,
      thread: other.thread,
      areas: other.areas.slice(0, LEDGER_PATHS_MAX),
      changed: "paths" in other.changes ? other.changes.paths.length : "tooMany" in other.changes ? "too many" : "unreadable",
      ...(decision.blocker?.run_id === other.run_id && decision.blocker.overlap ? { overlap: decision.blocker.overlap } : {}),
    })),
  });
  return decision;
}

/** More than 40 files count as the whole repository. None when git cannot say (it waits). */
export async function pullAreas(d: Deps, slug: string, base: string, branch: string): Promise<string[]> {
  try {
    const { repoDir } = accessFor(d, slug);
    if (!existsSync(join(repoDir, "HEAD"))) return [];
    const git = d.git.forRepo(slug);
    await git.fetch(repoDir);
    const listed = await git.run(["diff", "--name-only", "-z", "--no-renames", `refs/remotes/origin/${base}...refs/remotes/origin/${branch}`], { cwd: repoDir });
    return normaliseAreas(listed.split("\0").filter((path) => path !== ""));
  } catch (error) {
    d.log({ level: "warn", msg: "could not list the change's files", repo: slug, branch, error: errorMessage(error) });
    return [];
  }
}
