/**
 * A unit is what a task runs in, and what holds slots and has a cap: a lone repository
 * is a flat unit of one, a project a nested unit of its members. Pure functions over the config: an issue on a
 * project's member is the project's task.
 */
import type { AgentdConfig, ProjectConfig, RepoConfig } from "./config.js";
import type { ActiveRun } from "./state.js";

/** A unit's member and its folder in the unit's slot: "" in a flat unit (the slot is the repository). */
export interface Member {
  repo: RepoConfig;
  folder: string;
}

/** Where a unit's members sit: `flat`, the slot is the one repository; `nested`, each member in its folder. */
export type Layout = "flat" | "nested";

/** The unit as a claim records it on the thread's record and the run: its name and layout. */
export interface UnitRef {
  /** The repository's slug (flat), or the project's name (nested). */
  name: string;
  layout: Layout;
}

export interface Unit extends UnitRef {
  /** The key its runs hold slots under: the slug, or `project:NAME` (`projectKey`). */
  key: string;
  members: Member[];
  /** How many of its runs may hold a slot at once. */
  cap: number;
  timeout_min: number;
}

/** A project's unit key: no slug has a colon, so it never meets a repository's (its slug). */
export function projectKey(name: string): string {
  return `project:${name}`;
}

/**
 * The project the repository (any case) is a member of, null when none; one a reload removed (draining) is none. A
 * config built without `projects` (parseConfig always gives one) has none.
 */
export function projectOf(config: Partial<Pick<AgentdConfig, "projects">>, slug: string): ProjectConfig | null {
  const key = slug.toLowerCase();
  return (config.projects ?? []).find((project) => !project.draining && project.repos.some((member) => member.toLowerCase() === key)) ?? null;
}

export function projectNamed(config: Pick<AgentdConfig, "projects">, name: string): ProjectConfig | null {
  return config.projects.find((project) => project.name === name) ?? null;
}

/**
 * The project's members in its own order, each with its folder: the repository's short name, or `OWNER__REPO` for every
 * member whose short name (any case) another member shares. The Go reader's rule is the same (`box.Config.MembersOf`):
 * both read the cases of `cli/testdata/member-folders.json`.
 */
export function membersOf(config: Pick<AgentdConfig, "repos">, project: ProjectConfig): Member[] {
  const repos = project.repos
    .map((slug) => config.repos.find((repo) => repo.slug.toLowerCase() === slug.toLowerCase()))
    .filter((repo): repo is RepoConfig => repo !== undefined);
  const count = new Map<string, number>();
  for (const repo of repos) count.set(shortKey(repo.slug), (count.get(shortKey(repo.slug)) ?? 0) + 1);
  // a shared short name, or `scratch` (the slot's own folder for anything untracked), takes the OWNER__REPO form
  const long = (slug: string): boolean => count.get(shortKey(slug))! > 1 || shortKey(slug) === "scratch";
  return repos.map((repo) => ({ repo, folder: long(repo.slug) ? repo.slug.replace("/", "__") : shortName(repo.slug) }));
}

function shortName(slug: string): string {
  return slug.slice(slug.indexOf("/") + 1);
}

function shortKey(slug: string): string {
  return shortName(slug).toLowerCase();
}

type UnitConfig = Pick<AgentdConfig, "repos" | "projects">;

/** The one constructor: a unit of its name, layout and members, under its configuration's cap and timeout. */
function unitOfRef(ref: UnitRef, members: Member[], limits: { max_parallel_runs: number; timeout_min: number }): Unit {
  return {
    name: ref.name,
    layout: ref.layout,
    key: ref.layout === "nested" ? projectKey(ref.name) : ref.name,
    members,
    cap: limits.max_parallel_runs,
    timeout_min: limits.timeout_min,
  };
}

/** A repository's unit, keyed by the slug as given (as runs carry it): its runs are those whose `repo` is that slug. */
export function repoUnit(config: Pick<AgentdConfig, "repos">, slug: string): Unit {
  const repo = config.repos.find((entry) => entry.slug === slug) ?? orphanRepo(slug);
  return unitOfRef({ name: slug, layout: "flat" }, [{ repo, folder: "" }], repo);
}

/** A repository no longer configured (a run left by a reload): its own unit, cap 1. */
function orphanRepo(slug: string): RepoConfig {
  return { slug, base: "", setup: [], test: [], timeout_min: 60, enabled: false, max_parallel_runs: 1 };
}

export function projectUnit(config: UnitConfig, project: ProjectConfig, members = membersOf(config, project)): Unit {
  return unitOfRef({ name: project.name, layout: "nested" }, members, project);
}

/** The unit a new issue on the repository starts in: its project's, else its own. */
export function unitOf(config: UnitConfig, slug: string): Unit {
  const project = projectOf(config, slug);
  return project ? projectUnit(config, project) : repoUnit(config, slug);
}

/**
 * The unit a run or a thread's record names: the one its claim recorded, else as its `project` says.
 * Undefined for a record with neither a project nor a repository.
 */
export function recordedUnit(at: { repo?: string; project?: string; unit?: UnitRef }): UnitRef | undefined {
  if (at.unit !== undefined) return at.unit;
  if (at.project !== undefined) return { name: at.project, layout: "nested" };
  return at.repo !== undefined ? { name: at.repo, layout: "flat" } : undefined;
}

type RunUnitKeys = Pick<ActiveRun, "repo" | "project"> & Partial<Pick<ActiveRun, "unit" | "members">>;

/** The key of the unit a run holds a slot of (`unitOfRun`'s), with no config. */
export function unitKeyOfRun(run: RunUnitKeys): string {
  const unit = recordedUnit(run)!;
  return unit.layout === "nested" ? projectKey(unit.name) : unit.name;
}

/**
 * The unit a run holds a slot of: a nested run's project (its members as the claim recorded them, else the
 * project's as configured now; a project no longer configured keeps a unit of its own name, cap 1),
 * a flat run's repository.
 */
export function unitOfRun(config: UnitConfig, run: RunUnitKeys): Unit {
  const unit = recordedUnit(run)!;
  if (unit.layout === "flat") return repoUnit(config, unit.name);
  const project = projectNamed(config, unit.name) ?? { name: unit.name, repos: [], max_parallel_runs: 1, timeout_min: 60 };
  if (run.members === undefined) return projectUnit(config, project);
  const members: Member[] = [];
  for (const entry of run.members) {
    const repo = config.repos.find((candidate) => candidate.slug.toLowerCase() === entry.repo.toLowerCase());
    if (repo) members.push({ repo, folder: entry.folder });
  }
  return projectUnit(config, project, members);
}

/** How many runs of the unit may hold a slot at once. */
export function unitCap(unit: Unit): number {
  return unit.cap;
}

export function unitTimeoutMin(unit: Unit): number {
  return unit.timeout_min;
}

/**
 * A run's own keys on its `run_started` line: a nested unit's name and every member's slug, the origin
 * first. A flat unit's has none.
 */
export function unitLedgerKeys(config: UnitConfig, run: RunUnitKeys): { project: string; repos: string[] } | Record<string, never> {
  const unit = unitOfRun(config, run);
  if (unit.layout === "flat") return {};
  const origin = run.repo.toLowerCase();
  const members = unit.members.map((member) => member.repo.slug).filter((slug) => slug.toLowerCase() !== origin);
  return { project: unit.name, repos: [run.repo, ...members] };
}
