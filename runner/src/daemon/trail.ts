/**
 * The per-run trail, pumped each tick, drained when a session or run ends, pruned once a day (with the threads' ended
 * changes past `COMPLETED_KEEP_DAYS`). A trail failure is counted and logged, never a reason to fail a run.
 */
import { sessionCost } from "../harness/neutral.js";
import type { Session } from "../contracts.js";
import { pruneTrails } from "../retention.js";
import type { TrailedRun, TrailSession } from "../run/trail.js";
import { unitOfRun } from "../units.js";
import { ageCompleted, type ActiveRun, type StatusDoc } from "../state.js";
import { workspaceOfRun } from "./context.js";
import type { Deps } from "./deps.js";
import { runtimeFor } from "./harnesses.js";

const TRAIL_PRUNE_EVERY_MS = 24 * 60 * 60 * 1000;

export class TrailPump {
  /** The daemon's deps, read when used: `makeDeps` builds them with this part in them. */
  private readonly deps: () => Deps;

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  private lastTrailPruneAt = 0;

  /**
   * A final pass also reads every session the trail file already knows, so a process that never measured the tree still
   * covers the children.
   */
  private trailSessions(active: ActiveRun, info?: Session): TrailSession[] {
    const tree = this.d.costs.liveTree(active.run_id);
    // the polled session's own `updated` is this tick's; the children's are the tree's, measured this tick too
    const updatedOf = (id: string): number | null =>
      info?.id === id ? info.updated : (tree?.updated?.[id] ?? null);
    const sessions: TrailSession[] = (tree?.sessions ?? []).map((entry) => ({
      ...entry,
      ...(info?.title && entry.id === info.id ? { title: info.title } : {}),
      updated: updatedOf(entry.id),
    }));
    if (active.session_id && active.session_id !== "pending" && !sessions.some((entry) => entry.id === active.session_id)) {
      sessions.unshift(
        info
          ? { ...sessionCost(info), title: info.title, updated: updatedOf(info.id) }
          : { id: active.session_id, agent: null, parent: null, model: null },
      );
    }
    return sessions;
  }

  /** The run with where it works, which is what its tool calls' files are told from. */
  private trailed({ run_id, thread, repo, ...run }: ActiveRun): TrailedRun {
    const members = unitOfRun(this.d.config, { repo, ...run }).members.map((member) => ({ repo: member.repo.slug, folder: member.folder }));
    return { run_id, thread, repo, tree: { dir: workspaceOfRun(this.d, { repo, ...run }), members } };
  }

  async pumpTrail(active: ActiveRun, info: Session): Promise<void> {
    await this.d.trailWriter.pump(this.trailed(active), this.trailSessions(active, info), runtimeFor(this.d, active));
  }

  async drainTrail(active: ActiveRun, info?: Session): Promise<void> {
    await this.d.trailWriter.pump(this.trailed(active), this.trailSessions(active, info), runtimeFor(this.d, active), true);
  }

  trailStatus(): Pick<StatusDoc, "trail_errors"> {
    return { trail_errors: this.d.trailWriter.errors };
  }

  pruneTrailsIfDue(): void {
    const now = this.d.now();
    if (now - this.lastTrailPruneAt < TRAIL_PRUNE_EVERY_MS) return;
    this.lastTrailPruneAt = now;
    const { limits } = this.d.config;
    if (ageCompleted(this.d.state.data.threads, now) > 0) this.d.state.save();
    const result = pruneTrails(this.d.trailWriter.dir, {
      retentionDays: limits.trail_retention_days,
      maxMb: limits.trail_max_mb,
      keep: this.d.store.list().map((run) => run.run_id),
      now,
    });
    if (result.removed.length > 0) {
      this.d.log({ level: "info", msg: "pruned old trails", removed: result.removed.length, kept: result.kept, bytes: result.bytes });
    }
  }
}
