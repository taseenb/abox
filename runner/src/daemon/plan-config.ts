/** The plan settings a task reads from the configuration (`config-plan.ts` checks them). */
import type { Deps } from "./deps.js";

/**
 * Whether a bare command that starts a task plans first: a project task's project's `plan_first` when set, else its
 * repository's, else false (as `handoffTokensOf`). `at`: the task or its thread's record (`project` for a project's).
 */
export function planFirstOf(d: Pick<Deps, "config">, repo: string | undefined, at: { project?: string }): boolean {
  const project = at.project === undefined ? undefined : d.config.projects.find((entry) => entry.name === at.project);
  if (project?.plan_first !== undefined) return project.plan_first;
  return (repo === undefined ? undefined : d.config.repos.find((entry) => entry.slug === repo)?.plan_first) ?? false;
}
