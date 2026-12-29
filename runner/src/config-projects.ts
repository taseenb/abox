/** `projects[]`: repositories worked on together. The rules are box.Validate's (`configprojects.go`). */
import { namedHarnessOf } from "./config-harnesses.js";
import { handoffTokensOf } from "./config-limits.js";
import { planFirstKey } from "./config-plan.js";
import { peopleFrom, type Person } from "./config-people.js";
import { isProjectName } from "./workspace-proto.js";

/** Mirrors `box.MaxRepoSlots` (CLI): a project's cap is a repository's. */
const MAX_PROJECT_SLOTS = 4;

export interface ProjectConfig {
  name: string;
  /** The members' slugs as `repos[]` writes them, in the project's order. */
  repos: string[];
  max_parallel_runs: number;
  /** The project's own time limit, else the largest of its members'. */
  timeout_min: number;
  /** Kept by a reload that removed it while a run of it is in flight (agentd's own): no new task starts in it. */
  draining?: true;
  /** The harness its runs start on when neither the task nor the member's repository names one. */
  harness?: string;
  /** Its own people list: it replaces the box's for its repositories (absent: the box's applies). */
  people?: Person[];
  /** The lead's context (tokens) at which it hands off, for the project's tasks; absent: the default. */
  handoff_tokens?: number;
  /** A bare command starting the project's task plans first; set, it wins over the repository's. */
  plan_first?: boolean;
}

interface MemberRepo {
  slug: string;
  timeout_min: number;
}

/**
 * The projects of a config, `[]` when absent. The reserved command words are the CLI's alone, and an entry's other keys
 * are the CLI's schema's (agentd reads only its eight, as a repository's): the runner accepts both (the vectors' "CLI
 * refuses, runner accepts").
 */
export function projectsFrom(raw: unknown, repos: readonly MemberRepo[]): ProjectConfig[] {
  if (raw === undefined) return [];
  if (!Array.isArray(raw)) throw new Error("projects must be an array");
  const bySlug = new Map(repos.map((repo) => [repo.slug.toLowerCase(), repo]));
  const names = new Map<string, string>();
  const members = new Map<string, string>();
  return raw.map((item, index) => projectFrom(item, `projects[${index}]`, { bySlug, names, members }));
}

interface Seen {
  bySlug: Map<string, MemberRepo>;
  /** Each name to where it was listed. */
  names: Map<string, string>;
  /** Each member, lower case, to its project's path and name. */
  members: Map<string, string>;
}

function projectFrom(raw: unknown, at: string, seen: Seen): ProjectConfig {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error(`${at} must be an object`);
  const entry = raw as Record<string, unknown>;
  const name = projectName(entry.name, at, seen);
  const repos = projectRepos(entry.repos, at, name, seen);
  return {
    name,
    repos: repos.map((repo) => repo.slug),
    max_parallel_runs: projectParallel(entry.max_parallel_runs, at),
    timeout_min: projectTimeout(entry.timeout_min, at, repos),
    ...namedHarnessOf(entry.harness, at),
    ...(entry.people !== undefined ? { people: peopleFrom(entry.people, `${at}.people`) } : {}),
    ...handoffTokensOf(entry.handoff_tokens, `${at}.handoff_tokens`),
    ...planFirstKey(entry.plan_first, `${at}.plan_first`),
  };
}

function projectName(name: unknown, at: string, seen: Seen): string {
  if (!isProjectName(name)) throw new Error(`${at}.name must be 2 to 32 of a-z, 0-9 and -, starting with a letter`);
  const first = seen.names.get(name);
  if (first !== undefined) throw new Error(`${at}.name repeats ${first}`);
  seen.names.set(name, at);
  return name;
}

function projectRepos(raw: unknown, at: string, name: string, seen: Seen): MemberRepo[] {
  if (!Array.isArray(raw) || raw.length === 0) throw new Error(`${at}.repos must be a list of one or more repositories`);
  const mine = new Map<string, string>();
  const out: MemberRepo[] = [];
  raw.forEach((member, index) => {
    const path = `${at}.repos[${index}]`;
    if (typeof member !== "string") throw new Error(`${path} must be a repository (owner/repo)`);
    const key = member.toLowerCase();
    const repo = seen.bySlug.get(key);
    if (!repo) throw new Error(`${path} is not in repos`);
    const repeated = mine.get(key);
    if (repeated !== undefined) throw new Error(`${path} repeats ${repeated}`);
    const other = seen.members.get(key);
    if (other !== undefined) throw new Error(`${path} is already in ${other}`);
    mine.set(key, path);
    out.push(repo);
  });
  for (const key of mine.keys()) seen.members.set(key, `${at} (${name})`);
  return out;
}

function projectParallel(value: unknown, at: string): number {
  if (value === undefined) return 1;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > MAX_PROJECT_SLOTS) {
    throw new Error(`${at}.max_parallel_runs must be a whole number from 1 to ${MAX_PROJECT_SLOTS}`);
  }
  return value;
}

function projectTimeout(value: unknown, at: string, members: readonly MemberRepo[]): number {
  if (value === undefined) return Math.max(...members.map((repo) => repo.timeout_min));
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    throw new Error(`${at}.timeout_min must be a positive number`);
  }
  return value;
}
