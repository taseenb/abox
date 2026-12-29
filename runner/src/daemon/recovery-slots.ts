/**
 * Every unit's slots at startup: a slot no run holds is released; a held one that is not usable is prepared again (not
 * in delivery: that is left to its export).
 */
import { recordedUnit, projectUnit, repoUnit, type Unit } from "../units.js";
import { errorMessage } from "../util.js";
import { releaseSlot, slotsOf, unitWhere } from "./context.js";
import type { Deps } from "./deps.js";
import { block } from "./outcome.js";
import { prepareRun } from "./project-run.js";
import { holdsSlot } from "./runstore.js";

/** Every repository's slots (a flat unit's), then every project's (a nested unit's), then a removed project's. */
export async function recoverTrees(d: Deps): Promise<void> {
  for (const repo of d.config.repos) {
    d.watchdog.mark(`recovering the slots of ${repo.slug}`);
    await recoverSlots(d, repoUnit(d.config, repo.slug));
  }
  for (const project of d.config.projects ?? []) {
    d.watchdog.mark(`recovering the slots of project ${project.name}`);
    await recoverSlots(d, projectUnit(d.config, project));
  }
  await retireRemovedFolders(d);
}

/**
 * A removed project's folders. agentd cannot read the workspace, so the helper names the projects with a folder; one
 * that no configured project names (a draining one is configured) has its slots released.
 */
async function retireRemovedFolders(d: Deps): Promise<void> {
  let names: string[];
  try {
    names = await d.workspace.projectFolders();
  } catch (error) {
    d.log({ level: "warn", msg: "could not list the projects' folders", error: errorMessage(error) });
    return;
  }
  const configured = new Set((d.config.projects ?? []).map((project) => project.name));
  await retireProjectFolders(d, names.filter((name) => !configured.has(name)));
}

/** Each slot of these projects that no recorded run holds is released. */
export async function retireProjectFolders(d: Deps, names: string[]): Promise<void> {
  for (const name of names) {
    const unit = { name, layout: "nested" } as const;
    const held = new Set(d.store.list().filter((run) => sameUnit(recordedUnit(run), unit) && holdsSlot(run)).map((run) => run.slot ?? 0));
    let present: number[];
    try {
      present = (await d.workspace.projectSlots({ project: name })).present;
    } catch (error) {
      d.log({ level: "warn", msg: "could not read a removed project's slots", project: name, error: errorMessage(error) });
      continue;
    }
    for (const slot of present) {
      if (held.has(slot)) continue;
      try {
        await releaseSlot(d, unit, slot);
        d.log({ level: "info", msg: "released a removed project's slot no run holds", project: name, slot });
      } catch (error) {
        d.log({ level: "warn", msg: "could not release a removed project's slot no run holds", project: name, slot, error: errorMessage(error) });
      }
    }
  }
}

export async function recoverSlots(d: Deps, unit: Unit): Promise<void> {
  const nested = unit.layout === "nested";
  const where = unitWhere(unit);
  const folders = unit.members.map((member) => member.folder);
  let trees: { present: number[]; usable: number[] };
  try {
    trees = await slotsOf(d, unit, folders);
  } catch (error) {
    d.log({ level: "warn", msg: `could not read the ${nested ? "project's" : "repository's"} slots`, ...where, error: errorMessage(error) });
    return;
  }
  // the unit's runs: a project's run on a member holds a slot of the project, not of the member's repository
  const runs = d.store.list().filter((run) => sameUnit(recordedUnit(run), unit) && holdsSlot(run));
  const held = new Set(runs.map((run) => run.slot ?? 0));
  const a = nested ? "a project" : "a";
  for (const slot of trees.present) {
    if (held.has(slot)) continue;
    try {
      await releaseSlot(d, unit, slot);
      d.log({ level: "info", msg: `released ${a} slot no run holds`, ...where, slot });
    } catch (error) {
      d.log({ level: "warn", msg: `could not release ${a} slot no run holds`, ...where, slot, error: errorMessage(error) });
    }
  }
  for (const run of runs) {
    const slot = run.slot ?? 0;
    // a nested run with its members recorded: its slot is usable with its own folders, whatever the project's are now
    const usable = run.members === undefined ? trees.usable : await usableWith(d, unit, run.members.map((member) => member.folder), trees.usable);
    if (usable.includes(slot) || run.phase === "delivering") continue;
    d.log({ level: "warn", msg: `${a} run's working tree was gone at startup: prepared again`, ...where, thread: run.thread, slot, phase: run.phase });
    try {
      // its members on its branch, as the run claimed them; a correction's with its branch at their change, as triage did
      await prepareRun(d, run, { correction: run.correction === true });
    } catch (error) {
      await block(d, run, `its working tree was gone after a restart and could not be prepared again: ${errorMessage(error)}`);
    }
  }
}

function sameUnit(ref: { name: string; layout: string } | undefined, unit: { name: string; layout: string }): boolean {
  return ref !== undefined && ref.layout === unit.layout && ref.name === unit.name;
}

/** The slots usable with these member folders; `fallback` when the helper cannot say. */
async function usableWith(d: Deps, unit: Unit, folders: string[], fallback: number[]): Promise<number[]> {
  try {
    return (await slotsOf(d, unit, folders)).usable;
  } catch {
    return fallback;
  }
}
