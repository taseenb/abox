/** The run's context: models, repository and workspace, values to redact, stop, ledger, interrupt. */
import { existsSync } from "node:fs";
import { join } from "node:path";
import { commitOf, preparedRef, type WorkspaceAccess } from "../run/build.js";
import type { StepEvent, StepStop } from "../run/verify.js";
import { parseModelRef, type RepoConfig, type RoleModels } from "../config.js";
import { holdsSlot } from "./runstore.js";
import type { ActiveRun } from "../state.js";
import type { KeptWork } from "../state-threads.js";
import { errorMessage, redact } from "../util.js";
import { recordedUnit, type UnitRef } from "../units.js";
import { projectSlotTree, slotTree, type ProjectTarget } from "../workspace-proto.js";
import type { Deps } from "./deps.js";
import { ledgerKeys } from "./items.js";
import { noteRunEnded } from "./threads.js";
import { harnessModels, harnessOfRun, runtimeFor } from "./harnesses.js";

type RunModelKeys = Pick<ActiveRun, "run_id" | "trigger"> & Partial<Pick<ActiveRun, "harness" | "push">>;

/**
 * The models kept at a reload, else those of the run's harness. Work starts only with no model problem, so null here is
 * a bug.
 */
export function models(d: Deps, run: RunModelKeys): RoleModels {
  const found = modelsOf(d, run);
  if (!found) throw new Error("no usable model: model work must not start");
  return found;
}

export function modelsOf(d: Deps, run: RunModelKeys): RoleModels | null {
  // an approved push names the models of the run that made the change
  if (run.push !== undefined) return run.push.models;
  const kept = d.reload.runModels.get(run.run_id) ?? harnessModels(d, harnessOfRun(d, run));
  const override = run.trigger?.override;
  if (!kept || override === undefined) return kept;
  // the run's override (checked by the harness before the run was admitted): its lead and builders; triage keeps its own
  const ref = parseModelRef(override);
  return { ...kept, lead: ref, builder: ref };
}

export function setBuilders(d: Deps, active: ActiveRun): void {
  const builders = d.config.limits.max_builders_per_run;
  if (builders > 1) active.builders = builders;
  else delete active.builders;
}

export function repoFor(d: Deps, slug: string): RepoConfig | undefined {
  return d.config.repos.find((repo) => repo.slug === slug);
}

export function enabledRepo(d: Deps, slug: string | null): RepoConfig | undefined {
  return d.config.repos.find((repo) => repo.slug === slug && repo.enabled);
}

/**
 * The run's tree, where its sessions work: its unit's slot k, the worktree `<owner>__<repo>@k` for a flat unit (its one
 * member at the tree itself), `project.NAME@k` for a nested one (one folder per member inside).
 */
export function workspaceOfRun(d: Deps, run: Pick<ActiveRun, "repo" | "project" | "slot"> & Partial<Pick<ActiveRun, "unit">>): string {
  const unit = recordedUnit(run)!;
  const slot = run.slot ?? 0;
  return join(d.paths.workspaceRoot, unit.layout === "nested" ? projectSlotTree(unit.name, slot) : slotTree(unit.name, slot));
}

export async function isPrepared(d: Deps, slug: string, branch: string): Promise<boolean> {
  const { repoDir } = accessFor(d, slug);
  if (!existsSync(join(repoDir, "HEAD"))) return false;
  const found = await d.git
    .forRepo(slug)
    .tryRun(["rev-parse", "-q", "--verify", `${preparedRef(branch)}^{commit}`], { cwd: repoDir });
  return found.code === 0;
}

/** `project`: a project run's member, its folder in the project's slot. */
export function accessFor(d: Deps, slug: string, slot = 0, project?: ProjectTarget): WorkspaceAccess {
  return { helper: d.workspace, repoDir: join(d.paths.reposRoot, `${slug.replace("/", "__")}.git`), slot, ...(project ? { project } : {}) };
}

/**
 * Releases the slot, then removes the run: release first so no new run gets the slot meanwhile; a failed release is
 * logged and the run ends anyway. `ending` is marked first so a restart only finishes the end. `keep` (a stopped run):
 * its tree's work is kept on its branch first; the answer is what was kept, per repository.
 */
export async function endRun(d: Deps, active: ActiveRun, options: { keep?: boolean } = {}): Promise<KeptWork[]> {
  let kept: KeptWork[] = [];
  if (holdsSlot(active)) {
    if (d.store.get(active.run_id)) {
      active.ending = true;
      d.store.save(active);
    }
    kept = await releaseRunSlot(d, active, options.keep === true);
  }
  noteRunEnded(d, active);
  d.store.clear(active.run_id);
  return kept;
}

/**
 * Lets the run's slot go; a failure is logged. `keep`: the work kept first; a keep that fails is logged and the slot
 * released as without it, so a stop never leaves a slot held.
 */
export async function releaseRunSlot(d: Deps, run: ActiveRun, keep = false): Promise<KeptWork[]> {
  const slot = run.slot ?? 0;
  const unit = recordedUnit(run)!;
  if (keep) {
    try {
      return await keepSlot(d, run, unit, slot);
    } catch (error) {
      d.log({ level: "warn", msg: "could not keep the stopped run's work; its slot is released without it", repo: run.repo, ...unitWhere(unit, false), thread: run.thread, slot, error: errorMessage(error) });
    }
  }
  try {
    await releaseSlot(d, unit, slot);
  } catch (error) {
    d.log({ level: "warn", msg: "could not release the run's slot", repo: run.repo, ...unitWhere(unit, false), thread: run.thread, slot, error: errorMessage(error) });
  }
  return [];
}

/**
 * The slot released with its work kept: each repository's kept branch (none for a clean tree on the commit its run was
 * prepared on), with that commit (agentd's prepared ref), where a retry resumes it. The helper is told that commit: a
 * clean tree past it holds the agents' own commits, and is kept. A member this run pushed keeps nothing: its change's
 * branch holds the work, and a keep on the commit from before the push could never continue.
 */
async function keepSlot(d: Deps, run: ActiveRun, unit: UnitRef, slot: number): Promise<KeptWork[]> {
  const baseOf = (repo: string): Promise<string | null> => commitOf(d.git.forRepo(repo), accessFor(d, repo).repoDir, preparedRef(run.branch)).catch(() => null);
  const entry = (repo: string, branch: string, base: string | null): KeptWork[] => {
    // the tree's branch is the agents' to move: only the run's own branch is kept
    if (branch !== run.branch) {
      d.log({ level: "warn", msg: "the stopped run's tree is on another branch: abox keeps nothing for a resume", repo, thread: run.thread, branch, expected: run.branch });
      return [];
    }
    if (base !== null) return [{ repo, branch, base }];
    d.log({ level: "warn", msg: "the stopped run's prepared commit is gone: its kept work is not resumed", repo, thread: run.thread, branch });
    return [];
  };
  if (unit.layout !== "nested") {
    const base = await baseOf(unit.name);
    const kept = await d.workspace.release({ repo: unit.name, slot, keep: true, ...(base !== null ? { base } : {}) });
    return kept ? entry(unit.name, kept.branch, base) : [];
  }
  const bases = new Map<string, string | null>();
  for (const member of run.members ?? []) bases.set(member.folder, await baseOf(member.repo));
  const named = Object.fromEntries([...bases].filter((pair): pair is [string, string] => pair[1] !== null));
  const members = await d.workspace.projectRelease({ project: unit.name, slot, keep: true, bases: named });
  const found: KeptWork[] = [];
  for (const member of members) {
    const { repo, pushed } = run.members?.find((candidate) => candidate.folder === member.dir) ?? {};
    if (member.kept && repo && pushed !== true) found.push(...entry(repo, member.kept.branch, bases.get(member.dir) ?? null));
  }
  return found;
}

/** A unit's slot let go: a flat unit's worktree with `release`, a nested unit's member worktrees and folder with `project-release`. */
export async function releaseSlot(d: Deps, unit: UnitRef, slot: number): Promise<void> {
  if (unit.layout === "nested") await d.workspace.projectRelease({ project: unit.name, slot });
  else await d.workspace.release({ repo: unit.name, slot });
}

/** A unit's slots: those present, and those usable (a nested unit's with these member folders). */
export async function slotsOf(d: Deps, unit: UnitRef, folders: string[]): Promise<{ present: number[]; usable: number[] }> {
  return unit.layout === "nested" ? await d.workspace.projectSlots({ project: unit.name, members: folders }) : await d.workspace.slots({ repo: unit.name });
}

/** A log line's unit: `project` for a nested unit, `repo` for a flat one (`repo`: false when the line names it already). */
export function unitWhere(unit: UnitRef, repo = true): { repo?: string; project?: string } {
  if (unit.layout === "nested") return { project: unit.name };
  return repo ? { repo: unit.name } : {};
}

/** Every credential agentd knows: text containing one is not posted, a change adding one is not delivered. */
export function credentials(d: Deps): string[] {
  const extra = [...d.daemonSecrets, ...d.held.current()];
  return extra.length === 0 ? d.modelKeys : [...d.modelKeys, ...extra];
}

/** Not secret, so never a reason to refuse text or a change. */
export function plainValues(d: Deps): string[] {
  return d.values.plain();
}

export function secrets(d: Deps): string[] {
  const plain = plainValues(d);
  return plain.length === 0 ? credentials(d) : [...credentials(d), ...plain];
}

/** An error's first line, masked: for the admin's answers and the log, never for a thread. */
export function maskedLine(d: Deps, error: unknown): string {
  return redact(errorMessage(error), secrets(d)).split("\n")[0]!;
}

export const hostUnread = (d: Deps, error: unknown): string => `The repo host could not be read: ${maskedLine(d, error)}`;

export function deliverySecrets(d: Deps): { modelKeys: string[]; plain?: string[] } {
  const plain = plainValues(d);
  return { modelKeys: credentials(d), ...(plain.length > 0 ? { plain } : {}) };
}

export function stepStop(d: Deps, run: ActiveRun): StepStop {
  const signal = d.steps.signal(run.run_id);
  return {
    requested: () => d.store.get(run.run_id)?.stop_requested === true,
    ...(signal ? { signal } : {}),
  };
}

export function stepLedger(d: Deps, run: ActiveRun): { onStep: (event: StepEvent) => void } {
  return {
    onStep: (event) => {
      if (event.phase === "start") d.steps.setStage(run.run_id, event.step === "push" || event.step === "change" ? "delivering" : "verifying");
      d.ledger.appendEvent({ ...ledgerKeys(run), stage: "step", ...event });
    },
  };
}

export function diffStore(d: Deps, run: ActiveRun): { storeDiff: (text: string) => boolean } {
  return { storeDiff: (text) => d.trailWriter.writeDiff(run, text) };
}

export function validationLine(entry: { command: string; code: number; ms?: number }): { command: string; code: number; ms?: number } {
  return { command: entry.command, code: entry.code, ...(entry.ms !== undefined ? { ms: entry.ms } : {}) };
}

export function repoEnv(d: Deps, slug: string): { env?: Record<string, string> } {
  const env = d.values.env(slug);
  return Object.keys(env).length > 0 ? { env } : {};
}

/** A failure is logged, never thrown. */
export async function safeInterrupt(d: Deps, run: Pick<ActiveRun, "session_id" | "harness">): Promise<void> {
  const sessionID = run.session_id;
  try {
    const { interrupted } = await runtimeFor(d, run).interrupt({ id: sessionID });
    d.log({ level: "info", msg: "interrupted session", session_id: sessionID, interrupted });
  } catch (error) {
    d.log({
      level: "warn",
      msg: "could not interrupt the session",
      session_id: sessionID,
      error: errorMessage(error),
    });
  }
}
