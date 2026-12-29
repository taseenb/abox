/**
 * The core's first gate on a work item, whatever its source: only a person on the people list that applies to the
 * item's repository (its project's own list, else the box's; `config-people.ts`) starts, steers, stops or asks the
 * status of a run. The id `<source>:<person id>` is compared without case, and the account too when the entry is fixed
 * to one. Anyone else is refused (mentions.ts `refuseMention`: answered once per person per thread, never acted on).
 * The source's own word on its author's trust is not read. An empty list admits nobody. The core's own queued items
 * (`fromQueue`, admin requests) are not admitted again.
 */
import type { Signal } from "../contracts.js";
import { entryOf, peopleFor, type Person } from "../config-people.js";
import type { Binding } from "../config-bindings.js";

/** `other-account`: the login is listed, but its entry is fixed to an account that the item's is not (or does not say). */
type Admission = "route" | "unlisted" | "other-account";

interface PeopleConfig {
  people: readonly Person[];
  projects: ReadonlyArray<{ repos: readonly string[]; people?: readonly Person[] }>;
}

export function admit(config: PeopleConfig, item: Pick<Signal, "person" | "repo"> & { source: string }): Admission {
  const people = peopleFor(config, item.repo ?? "");
  const entry = entryOf(people, item.source, item.person.id);
  if (entry === undefined) return "unlisted";
  return entry.account === undefined || entry.account === item.person.account ? "route" : "other-account";
}

/**
 * A signal's target: its repository; else its project's home, the project's first repository (a new task there starts
 * in the project's unit, `thread-unit.ts`); else what the config's `bindings` link its source's channel to, a
 * repository or a project's home; else none. A project the box does not have (or one a reload is draining) is named as
 * one, and refused as an unconfigured repository is. The people list that applies is the resolved repository's
 * (`admit`); with no repository, the box's.
 */
type Target = { repo: string } | { project: string } | null;

interface TargetConfig {
  repos: ReadonlyArray<{ slug: string }>;
  projects: ReadonlyArray<{ name: string; repos: readonly string[]; draining?: true }>;
  bindings: readonly Binding[];
}

export function targetOf(
  config: TargetConfig,
  item: { source: string; repo?: string; project?: string; channel?: string },
): Target {
  if (item.repo) return { repo: item.repo };
  if (item.project) return projectHome(config, item.project);
  if (!item.channel) return null;
  const binding = (config.bindings ?? []).find((entry) => entry.source === item.source && entry.channel === item.channel);
  if (binding === undefined) return null;
  if (binding.repo === undefined) return projectHome(config, binding.project);
  // the slug as repos[] writes it (the binding's case may differ)
  const wanted = binding.repo.toLowerCase();
  return { repo: config.repos.find((repo) => repo.slug.toLowerCase() === wanted)?.slug ?? binding.repo };
}

/**
 * `admit` against the item's target (`targetOf`), as a command is: a project-bound or a channel's item without its own
 * `repo` gets its target repository's list (a project's people), not the box's.
 */
export function admitTarget(
  config: PeopleConfig & TargetConfig,
  item: Pick<Signal, "person"> & { source: string; repo?: string; project?: string; channel?: string },
): Admission {
  const target = targetOf(config, item);
  return admit(config, { ...item, repo: target !== null && "repo" in target ? target.repo : undefined });
}

function projectHome(config: TargetConfig, name: string): Target {
  const project = (config.projects ?? []).find((entry) => entry.name === name.toLowerCase() && entry.draining !== true);
  const home = project?.repos[0];
  return home !== undefined ? { repo: home } : { project: name };
}
