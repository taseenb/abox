import type { RunRow, RunsQuery } from "@api/types";

import { parseDay } from "./format";

/** The server is strict (a bad sort or kind is a 400) and a link can carry anything: a value it would refuse is
 * read as "not set". */

export interface RunFilters {
  repo: string;
  project: string;
  thread: string;
  outcome: string;
  kind: string;
  from: string;
  to: string;
  q: string;
  sort: string;
}
export const RUN_FILTERS: RunFilters = { repo: "", project: "", thread: "", outcome: "", kind: "", from: "", to: "", q: "", sort: "-started" };

const SORTS = new Set<string>(["started", "cost", "duration"].flatMap((key) => [key, `-${key}`]));

/** The page's "to" is a day that is still in, the server's is the first one that is out. */
export function nextDay(day: string): string {
  return new Date(Date.parse(`${day}T00:00:00Z`) + 86_400_000).toISOString().slice(0, 10);
}

export const sortOf = (filters: RunFilters): string => (SORTS.has(filters.sort) ? filters.sort : RUN_FILTERS.sort);

export function runsQuery(filters: RunFilters): RunsQuery {
  const query: RunsQuery = { sort: sortOf(filters) as NonNullable<RunsQuery["sort"]> };
  const repo = filters.repo.trim();
  if (repo !== "") query.repo = repo;
  const project = filters.project.trim();
  if (project !== "") query.project = project;
  const thread = filters.thread.trim();
  if (thread !== "") query.thread = thread;
  if (filters.outcome !== "") query.outcome = filters.outcome;
  if (filters.kind === "run" || filters.kind === "correction") query.kind = filters.kind;
  if (parseDay(filters.from) !== null) query.from = filters.from;
  if (parseDay(filters.to) !== null) query.to = nextDay(filters.to);
  const q = filters.q.trim();
  if (q !== "") query.q = q;
  return query;
}

export function activeFilters(filters: RunFilters): number {
  return Object.keys(runsQuery(filters)).filter((key) => key !== "sort").length;
}

export const NO_FILTERS: Partial<RunFilters> = { repo: "", project: "", thread: "", outcome: "", kind: "", from: "", to: "", q: "" };

/** A run's repositories, its origin first (`repos ?? [repo]`): the one reader for the run pages. */
export function runRepos(run: Pick<RunRow, "repo" | "repos">): string[] {
  return [...new Set([run.repo, ...(run.repos ?? [])])];
}
