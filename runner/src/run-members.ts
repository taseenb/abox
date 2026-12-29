/**
 * A project run's members: recorded on the run at its claim, so its prepare, prompts, schedule and
 * delivery keep the list it started with whatever a reload does meanwhile.
 */
import type { AgentdConfig } from "./config.js";
import type { ActiveRun, RunMember } from "./state.js";
import { unitOfRun, type Member } from "./units.js";

type MembersConfig = Pick<AgentdConfig, "repos" | "projects">;

/** A nested run's members, each with its repository's entry (a removed one's kept by the reload while the run holds it); none for a flat run. */
export function membersOfRun(config: MembersConfig, run: Pick<ActiveRun, "repo" | "project" | "members"> & Partial<Pick<ActiveRun, "unit">>): Member[] {
  const unit = unitOfRun(config, run);
  return unit.layout === "nested" ? unit.members : [];
}

/** The members as the run records them. */
export function runMembersOf(members: readonly Member[]): RunMember[] {
  return members.map((member) => ({ repo: member.repo.slug, folder: member.folder }));
}
