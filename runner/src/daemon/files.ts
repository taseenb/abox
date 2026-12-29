import { runTimes, type ActiveRun } from "../state.js";
import { unitOfRun } from "../units.js";
import { errorMessage } from "../util.js";

import type { Deps } from "./deps.js";
import { ledgerKeys } from "./items.js";
import { preparedBase } from "./schedule.js";

/**
 * The files of the runs in flight, for the drawing: read on a tick when the run's agents did something since the last
 * read, and never waited for. Evidence only: what cannot be read is left out, and said once a run.
 */
export class RunFiles {
  private readonly deps: () => Deps;
  private readonly read = new Map<string, { at: string; busy: boolean; failed: boolean }>();

  private readonly baseOf: typeof preparedBase;

  constructor(deps: () => Deps, baseOf: typeof preparedBase = preparedBase) {
    this.deps = deps;
    this.baseOf = baseOf;
  }

  note(run: ActiveRun): void {
    const d = this.deps();
    for (const id of this.read.keys()) if (id !== run.run_id && d.store.get(id) === null) this.read.delete(id);
    if (run.phase !== "building" && run.phase !== "correcting") return;
    const { last_activity_at: at } = runTimes(run);
    const mine = this.read.get(run.run_id) ?? { at: "", busy: false, failed: false };
    if (mine.busy || mine.at === at) return;
    this.read.set(run.run_id, Object.assign(mine, { at, busy: true }));
    void this.see(d, run).then(
      () => (mine.busy = false),
      (error: unknown) => {
        if (!mine.failed) d.log({ level: "info", msg: "could not read the files that the run changes; its drawing goes without them", ...ledgerKeys(run), error: errorMessage(error) });
        Object.assign(mine, { busy: false, failed: true });
      },
    );
  }

  private async see(d: Deps, run: ActiveRun): Promise<void> {
    const unit = unitOfRun(d.config, run);
    const slot = run.slot ?? 0;
    for (const { repo, folder } of unit.members) {
      const base = await this.baseOf(d, repo.slug, run.branch);
      if (typeof base !== "string") continue;
      const areas = (run.areas ?? []).flatMap((area) => (folder === "" ? [area] : area.startsWith(`${folder}/`) ? [area.slice(folder.length + 1)] : []));
      const found = await d.workspace.files({
        repo: repo.slug, slot, base,
        ...(folder === "" ? {} : { project: { name: unit.name, dir: folder } }),
        ...(d.trailWriter.wantsTree(run, repo.slug) ? { near: areas } : {}),
      });
      // the run may have ended meanwhile, its slot another's
      if (d.store.get(run.run_id) === null) return;
      d.trailWriter.noteFiles({ run_id: run.run_id, thread: run.thread, repo: run.repo }, repo.slug, found);
    }
  }
}
