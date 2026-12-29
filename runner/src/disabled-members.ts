/**
 * A project's disabled member: a repository the configuration itself disables is left out of a project task, as `/abox` in it is not served. A removed repository's entry that a reload keeps while a run
 * holds it (`draining`) is not disabled so: that run delivers it.
 */
import type { AgentdConfig, RepoConfig } from "./config.js";
import { projectNamed } from "./units.js";

const same = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

/** Whether the configuration itself disables the repository (a draining entry is a run's, not the person's). */
export function disabledHere(repo: Pick<RepoConfig, "enabled" | "draining">): boolean {
  return !repo.enabled && repo.draining !== true;
}

/** The project's members the configuration disables, in the project's order, each as its entry spells it. */
export function disabledMembersOf(config: Pick<AgentdConfig, "repos" | "projects">, project: string): string[] {
  const named = projectNamed(config, project);
  if (!named) return [];
  const out: string[] = [];
  for (const slug of named.repos) {
    const repo = config.repos.find((entry) => same(entry.slug, slug));
    if (repo && disabledHere(repo)) out.push(repo.slug);
  }
  return out;
}

/** The prompt's line for a disabled member: why its folder is absent. */
export function disabledMemberLine(slug: string): string {
  return `${slug} is disabled on this box, so this task does not change it.`;
}

/** The public line that blocks a correction holding a change of a disabled member (the doctor's words). */
export function disabledChangeText(slug: string): string {
  return `${slug} is disabled on this box, so this task cannot change it. Run sudo abox repos set ${slug} --enabled true to enable it.`;
}
