/**
 * A project task's wiring: a new issue on a project's member starts in the project's unit (`unitOf`); every other step
 * takes the project path only for a run that carries `project`.
 */
import type { RepoConfig } from "../config.js";
import { projectAgentsMd } from "../run/build.js";
import { renderMembersAgentsMd, type MemberAgentsMd, type ProjectContext } from "../run/project-prompt.js";
import { prepareUnit, type PreparedMember } from "../run/unit-workspace.js";
import type { ActiveRun } from "../state.js";
import { changesOf } from "../state-changes.js";
import type { KeptWork } from "../state-threads.js";
import { disabledMembersOf } from "../disabled-members.js";
import { membersOfRun } from "../run-members.js";
import { projectNamed, unitOf, unitOfRun, unitTimeoutMin, type Member, type Unit } from "../units.js";
import { accessFor } from "./context.js";
import type { Deps } from "./deps.js";
import { keptOf } from "./cancelwords.js";
import { forgetKept, recordOf } from "./threads.js";

/** The project an issue on the repository starts in, with the repository's folder in it; null outside a project task. */
export interface ProjectStart {
  name: string;
  folder: string;
}

export function projectStartOf(d: Deps, slug: string): ProjectStart | null {
  const unit = unitOf(d.config, slug);
  if (unit.layout !== "nested") return null;
  const member = unit.members.find((entry) => entry.repo.slug.toLowerCase() === slug.toLowerCase());
  return { name: unit.name, folder: member?.folder ?? slug.replace("/", "__") };
}

/** What a project run's prompts know (`ProjectContext`); undefined for a run outside a project. */
export function projectContextOf(d: Deps, run: Pick<ActiveRun, "repo" | "project" | "slot" | "members">): ProjectContext | undefined {
  if (run.project === undefined) return undefined;
  // the members the run claimed, not the configuration's now
  if (run.members !== undefined) {
    const members = membersOfRun(d.config, run);
    return { name: run.project, members, origin: run.repo, slot: run.slot ?? 0, ...disabledOf(d, run.project, members) };
  }
  const unit = unitOfRun(d.config, run);
  if (unit.layout !== "nested") return undefined;
  return { name: unit.name, members: unit.members, origin: run.repo, slot: run.slot ?? 0 };
}

/** The project's disabled members the run does not hold (a recorded member is never cut afterwards). */
function disabledOf(d: Deps, project: string, members: readonly Member[]): Pick<ProjectContext, "disabled"> {
  const held = new Set(members.map((member) => member.repo.slug.toLowerCase()));
  const disabled = disabledMembersOf(d.config, project).filter((slug) => !held.has(slug.toLowerCase()));
  return disabled.length > 0 ? { disabled } : {};
}

/** A project run whose project a reload removed for good: the reason it cannot go on; null when it can. */
export function projectGone(d: Deps, run: Pick<ActiveRun, "project">): string | null {
  if (run.project === undefined || projectNamed(d.config, run.project)) return null;
  return `project ${run.project} is no longer configured`;
}

/** A session's timeout: the project's for a project run, else the repository's. */
export function runTimeoutMs(d: Deps, run: Pick<ActiveRun, "repo" | "project">, repo: RepoConfig): number {
  return (run.project === undefined ? repo.timeout_min : unitTimeoutMin(unitOfRun(d.config, run))) * 60_000;
}

/**
 * The one prepare: the run's unit in its slot, every member on the run's branch at its base; for a correction, a member
 * whose change has the branch at the branch's head (a flat unit's one member: the run's own change; a nested unit's:
 * the thread's recorded changes, else the run's). A member whose stopped run's work was kept on the run's branch
 * resumes it on that work's base, a correction's too: a new task and a delivery forget the kept work. Kept work a
 * restore brought, whose branch the agents' clone lacks, is forgotten: the member starts without it.
 */
export async function prepareRun(d: Deps, run: ActiveRun, options: { correction?: boolean } = {}): Promise<PreparedMember[]> {
  const unit = unitOfRun(d.config, run);
  const kept = keptOnBranch(d, run);
  const lost = (slug: string): boolean => {
    if (kept.find((entry) => entry.repo === slug)?.restored !== true) return false;
    d.log({ level: "warn", msg: "the restored task's kept work is not in the agents' clone; it starts again without it", repo: slug, thread: run.thread, branch: run.branch });
    forgetKept(d, run, slug);
    return true;
  };
  return await prepareUnit({
    unit,
    slot: run.slot ?? 0,
    branch: run.branch,
    helper: d.workspace,
    gitFor: (slug: string) => d.git.forRepo(slug),
    accessFor: (slug: string) => accessFor(d, slug),
    log: d.log,
    ...(options.correction ? { corrects: correctedOf(d, run, unit) } : {}),
    ...(kept.length > 0 ? { resumes: (slug: string) => kept.find((entry) => entry.repo === slug)?.base, lost } : {}),
  });
}

/** The kept work this run continues: what the task's record names on the run's branch. */
export function keptOnBranch(d: Deps, run: ActiveRun): KeptWork[] {
  return keptOf(recordOf(d, run)).filter((entry) => entry.branch === run.branch);
}

/** The members a correction resets to its branch's head. */
function correctedOf(d: Deps, run: ActiveRun, unit: Unit): (slug: string) => boolean {
  // the session prepare's one layout read: a flat unit's correction is on its one member's change
  if (unit.layout === "flat") return () => true;
  const changes = changesOf(recordOf(d, run) ?? run).filter((entry) => entry.branch === run.branch);
  const changed = new Set(changes.map((entry) => entry.repo));
  return (slug) => changed.has(slug);
}

/**
 * The run's `AGENTS.md`, each member's as committed at its prepared commit, read in its own clone: a member at the tree
 * itself (a flat unit's, folder `""`) gives its own file; a nested unit's members give `{{PROJECT_AGENTS_MD}}`.
 */
export async function preparedAgentsMd(d: Deps, prepared: readonly PreparedMember[]): Promise<string | null> {
  const entries: MemberAgentsMd[] = [];
  for (const member of prepared) {
    const text = await projectAgentsMd(d.git.forRepo(member.repo), accessFor(d, member.repo).repoDir, member.commit);
    entries.push({ folder: member.folder, text });
  }
  const [only] = entries;
  return entries.length === 1 && only!.folder === "" ? only!.text : renderMembersAgentsMd(entries);
}

/** The folders a project run's verdict may name; undefined outside a project. */
export function verdictProjectOf(d: Deps, run: Pick<ActiveRun, "repo" | "project" | "slot" | "members">): { folders: string[] } | undefined {
  const project = projectContextOf(d, run);
  return project ? { folders: project.members.map((member) => member.folder) } : undefined;
}
