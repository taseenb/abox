/**
 * `StateDoc` holds the one in-memory `DaemonState`; each field has one owner module that writes it. `RunStore` is the
 * only code that reads or writes `runs`.
 */
import { join } from "node:path";

import type { WaitReason } from "../route.js";
import { ageCompleted, StateStore, type ActiveRun, type DaemonState } from "../state.js";
import { repoUnit, unitKeyOfRun, type Unit } from "../units.js";

export class StateDoc {
  readonly data: DaemonState;
  private readonly store: StateStore;

  /** The daemon's state, its ended changes past `COMPLETED_KEEP_DAYS` forgotten at load (by `now`). */
  constructor(stateDir: string, log: (entry: Record<string, unknown>) => void, now: () => number) {
    this.store = new StateStore(join(stateDir, "state.json"), log);
    this.data = this.store.load();
    ageCompleted(this.data.threads, now());
  }

  save(): void {
    this.store.save(this.data);
  }
}

/**
 * The runs, and the slots they hold: each run holds a slot of its unit (`units.ts`), a repository or a project, up to the
 * unit's cap, and every run counts against the box's `slots`. A unit given as a slug is the unit an issue on that
 * repository starts in (`unitOf`, set by `deps.ts`).
 */
export class RunStore {
  private readonly state: { readonly data: DaemonState; save(): void };
  slots = 1;
  caps: (unit: Unit) => number = () => 1;
  unitOf: (slug: string) => Unit = (slug) => repoUnit({ repos: [] }, slug);

  constructor(state: { readonly data: DaemonState; save(): void }) {
    this.state = state;
  }

  list(): readonly ActiveRun[] {
    return this.state.data.runs;
  }

  get(runId: string): ActiveRun | null {
    return this.state.data.runs.find((run) => run.run_id === runId) ?? null;
  }

  /** The run on a thread (its source's name and canonical thread). */
  forThread(source: string, thread: string): ActiveRun | null {
    return this.state.data.runs.find((run) => run.source === source && run.thread === thread) ?? null;
  }

  /** Every run on the repository, a project's runs on it too. */
  inRepo(repo: string): ActiveRun[] {
    return this.state.data.runs.filter((run) => run.repo === repo);
  }

  /** The unit's runs: a project's, or a repository's runs that are not a project's. */
  inUnit(unit: Unit | string): ActiveRun[] {
    const key = this.unit(unit).key;
    return this.state.data.runs.filter((run) => unitKeyOfRun(run) === key);
  }

  cap(unit: Unit | string): number {
    return this.caps(this.unit(unit));
  }

  freeSlot(unit: Unit | string): number | null {
    const held = new Set(this.inUnit(unit).filter(holdsSlot).map((run) => run.slot ?? 0));
    for (let slot = 0; slot < this.cap(unit); slot++) if (!held.has(slot)) return slot;
    return null;
  }

  /**
   * Null when no run of the unit waits to start (it goes first), its runs are under its cap and a slot of the box is
   * free, else why not. The daemon adds the day's reservation and headroom (`admission.ts`).
   */
  admission(unit: Unit | string): WaitReason | null {
    const runs = this.inUnit(unit).filter((run) => run.push === undefined);
    if (runs.some((run) => run.phase === "waiting")) return "waiting";
    if (runs.length >= this.cap(unit)) return "repo";
    return this.room(unit);
  }

  room(unit: Unit | string): WaitReason | null {
    if (this.inUnit(unit).filter(holdsSlot).length >= this.cap(unit)) return "repo";
    if (this.state.data.runs.filter(holdsSlot).length >= this.slots) return "slots";
    return null;
  }

  admits(unit: Unit | string): boolean {
    return this.admission(unit) === null;
  }

  private unit(unit: Unit | string): Unit {
    return typeof unit === "string" ? this.unitOf(unit) : unit;
  }

  save(run: ActiveRun): void {
    const runs = this.state.data.runs;
    const at = runs.findIndex((entry) => entry.run_id === run.run_id);
    if (at >= 0) runs[at] = run;
    else runs.push(run);
    this.state.save();
  }

  clear(runId: string): void {
    const runs = this.state.data.runs;
    const at = runs.findIndex((entry) => entry.run_id === runId);
    if (at < 0) return;
    runs.splice(at, 1);
    this.state.save();
  }
}

/** A run waiting for its turn holds no slot, nor one that pushes an approved change: it needs no tree. */
export function holdsSlot(run: ActiveRun): boolean {
  return run.phase !== "waiting" && run.push === undefined;
}
