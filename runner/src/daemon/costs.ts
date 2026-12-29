/** What runs cost: the session tree measured each tick, spend, the caps, and the cost views. */
import { sessionCost } from "../harness/neutral.js";
import type { Session } from "../contracts.js";
import {
  accrueCost,
  budgetHit,
  dailyRefusal,
  dayCapReached,
  ledgerSessionFields,
  noteActivity,
  noteProgress,
  noteUnpriced,
  outputTokens,
  pricedUSD,
  spendOn,
  unpricedModels,
  utcDay,
  type BudgetHit,
  type RunCost,
  type SessionCost,
} from "../budgets.js";
import type { ActiveRun, StatusDoc } from "../state.js";
import { errorMessage } from "../util.js";
import type { Deps } from "./deps.js";
import { harnessOfRun, runtimeFor } from "./harnesses.js";
import { recordOf } from "./threads.js";

/** The run's model is one its harness gives no precise cost for (its override's answer, else its harness's): unlimited. */
export function runUnpriced(d: Pick<Deps, "modelsUnpriced" | "defaultHarness">, run: Pick<ActiveRun, "trigger" | "harness" | "models_unpriced">): boolean {
  if (run.trigger?.override !== undefined) return run.trigger.unpriced === true;
  // the default's runs follow its model check; a run on another harness keeps its harness's word from its start
  return harnessOfRun(d, run) === (d.defaultHarness ?? "") ? d.modelsUnpriced === true : run.models_unpriced === true;
}

export class CostMeter {
  private readonly deps: () => Deps;

  constructor(deps: () => Deps) {
    this.deps = deps;
  }

  private get d(): Deps {
    return this.deps();
  }

  /** Newest measurement per in-flight run (this process only; `cost_usd` is the durable total). */
  private readonly lives = new Map<string, { sessionID: string; cost: RunCost }>();

  liveTree(runId: string): RunCost | null {
    return this.lives.get(runId)?.cost ?? null;
  }

  live(active: ActiveRun): RunCost | null {
    const live = this.lives.get(active.run_id);
    return live && live.sessionID === active.session_id ? live.cost : null;
  }

  /**
   * A failed child listing must not hide what the lead spent, and the total never goes down. True when the tree was
   * read: a tick whose read failed judges no stall (the lead's own `updated` may not move during a long tool call).
   */
  async measureRun(active: ActiveRun, info: Session): Promise<boolean> {
    let live: RunCost;
    let read = true;
    try {
      live = await runtimeFor(this.d, active).cost({ root: info.id });
    } catch (error) {
      read = false;
      this.d.log({
        level: "warn",
        msg: "could not read the child sessions; counting the lead only",
        session_id: info.id,
        error: errorMessage(error),
      });
      live = this.rootCost(info);
    }
    this.lives.set(active.run_id, { sessionID: info.id, cost: live });
    for (const runId of this.lives.keys()) if (!this.d.store.get(runId)) this.lives.delete(runId);
    await this.d.review.refreshReview(active, info, live);
    const now = this.d.now();
    // an unpriced session counts as unlimited: no estimate a harness gives for it is charged
    const added = accrueCost(this.d.state.data.spend, active, pricedUSD(live), now);
    // The watchdog: a run that produced neither cost nor output tokens for a while shows without another server call.
    noteProgress(active, added, outputTokens(active.cost_prior_sessions ?? [], live.sessions), now);
    noteActivity(active, live, info.updated, now);
    const unpriced = live.sessions.filter((entry) => entry.unpriced).map((entry) => entry.model ?? "unknown model");
    if (unpriced.length > 0) noteUnpriced(this.d.state.data.unpriced_models, unpriced, now);
    return read;
  }

  private rootCost(info: Session): RunCost {
    const session = sessionCost(info);
    return { totalUSD: session.costUSD, sessions: [session], unpriced: session.unpriced };
  }

  measuredCost(active: ActiveRun, info: Session): RunCost {
    return this.live(active) ?? this.rootCost(info);
  }

  /** `totalUSD` is the durable total and never sits below the listed rows. */
  runCostOf(active: ActiveRun, info: Session): RunCost {
    const sessions = [...(active.cost_prior_sessions ?? []), ...this.measuredCost(active, info).sessions];
    const listed = sessions.reduce((sum, entry) => sum + entry.costUSD, 0);
    return {
      totalUSD: Math.max(active.cost_usd ?? 0, listed),
      sessions,
      unpriced: sessions.some((entry) => entry.unpriced),
    };
  }

  ledgerCost(active: ActiveRun, info: Session): Record<string, unknown> {
    const cost = this.runCostOf(active, info);
    return {
      cost_total_usd: cost.totalUSD,
      ...this.ledgerSessionsOf(active, cost.sessions),
      ...(cost.unpriced ? { cost_unpriced: true } : {}),
      ...this.d.review.ledgerReview(active),
    };
  }

  /**
   * At most 64 sessions, then `sessions_more`. Without `sessions`: the settled ones plus the newest measurement
   * (`blocked` has no session row).
   */
  ledgerSessionsOf(active: ActiveRun, sessions?: readonly SessionCost[]): Record<string, unknown> {
    const listed = sessions ?? [...(active.cost_prior_sessions ?? []), ...(this.live(active)?.sessions ?? [])];
    return {
      ...ledgerSessionFields(listed),
      ...(active.builders ? { builder_sessions: listed.filter((entry) => entry.agent === "builder").length } : {}),
    };
  }

  /** Works without a session row (a blocked run has none). */
  costView(active: ActiveRun): { runUSD: number; unpriced: boolean; limitUSD: number; unpricedModels: string[]; override?: string } {
    const live = this.live(active);
    const sessions = [...(active.cost_prior_sessions ?? []), ...(live?.sessions ?? [])];
    const unpriced = sessions.some((entry) => entry.unpriced) || (live?.unpriced ?? false);
    return {
      runUSD: active.cost_usd ?? 0,
      unpriced,
      limitUSD: recordOf(this.d, active)?.budget?.limit_usd ?? this.d.config.limits.max_cost_per_run_usd,
      unpricedModels: unpricedModels({ sessions }),
      ...(active.trigger?.override ? { override: active.trigger.override } : {}),
    };
  }

  budgetStatus(): Pick<
    StatusDoc,
    "budget_run_usd" | "spend_today_usd" | "spend_day" | "budget_day_usd" | "reserved_usd" | "unpriced_models"
  > {
    const { limits } = this.d.config;
    const now = this.d.now();
    const runCap = limits.max_cost_per_run_usd;
    return {
      budget_run_usd: runCap,
      spend_today_usd: spendOn(this.d.state.data.spend, now),
      spend_day: utcDay(now),
      budget_day_usd: limits.max_cost_per_day_usd,
      reserved_usd: runCap > 0 ? this.d.store.list().reduce((sum, run) => sum + Math.max(0, runCap - (run.cost_usd ?? 0)), 0) : 0,
      unpriced_models: Object.keys(this.d.state.data.unpriced_models).sort(),
    };
  }

  /** An unpriced run is never refused for the day. */
  dailyBudgetRefusal(unpriced = false): string | null {
    if (unpriced) return null;
    const { limits, mentions } = this.d.config;
    const spent = dayCapReached(limits, this.d.state.data.spend, this.d.now());
    return spent === null ? null : dailyRefusal(spent, limits.max_cost_per_day_usd, mentions.prefix);
  }

  /**
   * The run's cap is the task's budget: what the task spent before this run plus the run's cost, against its limit (a
   * record with none: the run's cap, the run's cost); then the day's cap.
   */
  budgetHitFor(active: ActiveRun): BudgetHit | null {
    if (runUnpriced(this.d, active)) return null;
    const budget = recordOf(this.d, active)?.budget;
    const limits = budget ? { ...this.d.config.limits, max_cost_per_run_usd: budget.limit_usd } : this.d.config.limits;
    return budgetHit(limits, (budget?.spent_usd ?? 0) + (active.cost_usd ?? 0), spendOn(this.d.state.data.spend, this.d.now()));
  }
}
