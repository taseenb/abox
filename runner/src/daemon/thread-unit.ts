/**
 * A thread's unit: fixed when its first run claims it. Every later run of the thread (a correction, a mention on one of
 * its changes, a re-triage, a retry) reads the thread's record, never the configuration: a plain thread stays one
 * repository's task after its repository joins a project, and a project thread keeps its project.
 */
import type { ActiveRun, RunMember } from "../state.js";
import { disabledChangeText, disabledHere } from "../disabled-members.js";
import { changesOf } from "../state-changes.js";
import { runMembersOf } from "../run-members.js";
import { membersOf, projectNamed, repoUnit, unitOf, unitOfRun, type Unit, type UnitRef } from "../units.js";
import type { Words } from "../words.js";
import type { Deps } from "./deps.js";
import { projectStartOf, type ProjectStart } from "./project-run.js";
import { followed, recordOf, type ThreadRef } from "./threads.js";

export type ThreadUnit = { kind: "repo" } | { kind: "project"; start: ProjectStart } | { kind: "gone"; project: string };

const same = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

/**
 * The unit a run of the thread starts in. A thread the core follows: its record's (`gone` for a project no longer on
 * the box). Any other is a new task: the configuration decides, once (`slug`: the issue's repository).
 */
export function threadUnitOf(d: Deps, at: ThreadRef, slug: string): ThreadUnit {
  const record = recordOf(d, at);
  if (!followed(record)) {
    const start = projectStartOf(d, slug);
    return start ? { kind: "project", start } : { kind: "repo" };
  }
  if (record?.project === undefined) return { kind: "repo" };
  const project = projectNamed(d.config, record.project);
  if (!project || project.draining) return { kind: "gone", project: record.project };
  const origin = record.repo ?? slug;
  const member = membersOf(d.config, project).find((entry) => same(entry.repo.slug, origin));
  return { kind: "project", start: { name: project.name, folder: member?.folder ?? origin.replace("/", "__") } };
}

/**
 * What a run's claim takes: the thread's unit (flat, its repository alone; nested, its project), the members its run
 * records (a nested unit's only), and the folder of the thread's own repository in the unit ("" when flat), which names
 * the claim's branch (a project's never plain).
 */
interface Claim {
  unit: UnitRef;
  members: RunMember[];
  folder: string;
}

/** The claim of a run of the thread in its unit (`threadUnitOf`; a gone project's thread is refused before it). */
export function claimOf(d: Deps, at: ThreadRef & { repo: string }, unit: ThreadUnit): Claim {
  if (unit.kind !== "project") return { unit: { name: at.repo, layout: "flat" }, members: [{ repo: at.repo, folder: "" }], folder: "" };
  return { unit: { name: unit.start.name, layout: "nested" }, members: claimMembers(d, at, unit.start.name), folder: unit.start.folder };
}

/** The claim's keys on its run: its unit and, for a nested one, its project and members. */
export function claimKeys(claim: Claim): Pick<ActiveRun, "unit" | "project" | "members"> {
  return { unit: claim.unit, ...(claim.unit.layout === "nested" ? { project: claim.unit.name, members: claim.members } : {}) };
}

/** The public line that refuses a run of a thread whose project is gone. */
function projectGoneText(project: string, w: Pick<Words, "thread">): string {
  return `This task's project, ${project}, is no longer on the box, so it cannot run again. Open a new ${w.thread} for more work.`;
}

/** The thread's project when it is gone from the box; null when the thread can run. */
function goneProjectOf(d: Deps, at: ThreadRef, slug: string): string | null {
  const unit = threadUnitOf(d, at, slug);
  return unit.kind === "gone" ? unit.project : null;
}

/**
 * The public line that refuses a run of the thread before any claim; null when it can run. Its project gone from the
 * box, or a project thread whose record holds an open change of a member the configuration disables now: the correction
 * would change it, and `/abox` there is not served.
 */
export function threadRefusalOf(d: Deps, at: ThreadRef, slug: string, w: Pick<Words, "thread">): string | null {
  const gone = goneProjectOf(d, at, slug);
  if (gone !== null) return projectGoneText(gone, w);
  const record = recordOf(d, at);
  if (record?.project === undefined) return null;
  for (const entry of changesOf(record)) {
    if (entry.change === undefined || entry.ended !== undefined) continue;
    const repo = d.config.repos.find((candidate) => same(candidate.slug, entry.repo));
    if (repo && disabledHere(repo)) return disabledChangeText(repo.slug);
  }
  return null;
}

/**
 * The members a project run claims: the project's as configured now, with the thread's origin and every member whose
 * change on the thread is still open (one that left the project stays the task's until its change ends). The folders
 * are given over every configured member, so none hangs on another's enabled flag; then a member the configuration
 * disables is left out of the task.
 */
export function claimMembers(d: Deps, at: ThreadRef & { repo: string }, project: string): RunMember[] {
  const config = projectNamed(d.config, project);
  if (!config) return [];
  const record = recordOf(d, at);
  const repos = [...config.repos];
  const held = [record?.repo ?? at.repo, ...changesOf(record ?? {}).filter((entry) => entry.change !== undefined && entry.ended === undefined).map((entry) => entry.repo)];
  for (const slug of held) {
    if (!repos.some((entry) => same(entry, slug)) && d.config.repos.some((repo) => same(repo.slug, slug))) repos.push(slug);
  }
  return runMembersOf(membersOf(d.config, { ...config, repos }).filter((member) => !disabledHere(member.repo)));
}

/**
 * The unit whose slot a run of the thread waits for (admission, the queue's status): the thread's own, so a plain
 * thread whose repository joined a project waits for the repository's slot. Null for a thread whose project is gone
 * (its run is refused, so it needs none). No thread: a new task, the configuration's unit.
 */
export function slotUnitOf(d: Deps, slug: string, at?: ThreadRef): Unit | null {
  if (at === undefined) return unitOf(d.config, slug);
  const unit = threadUnitOf(d, at, slug);
  if (unit.kind === "gone") return null;
  return unit.kind === "repo" ? repoUnit(d.config, slug) : unitOfRun(d.config, { repo: slug, unit: { name: unit.start.name, layout: "nested" } });
}
