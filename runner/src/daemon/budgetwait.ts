/**
 * A task's budget, `budget: {limit_usd, spent_usd}` in its record: a start, a retry and a correction set it afresh
 * (`threads.ts`); a pause and a resume carry it, so a resume never refills it; `resume budget=+N` raises the limit. A
 * hit in a build or a correction asks the lead to hand off, then the task waits on its budget (`pause.ts`'s
 * `budgetWaitRun`): `waiting`, `on: budget`, with a comment that says how to go on. The day's cap does the same with
 * its own words, and refuses a resume until the day's spend is under it. A hit in triage or delivery blocks (no session
 * to hand off). The handoff's grace ends at once past a quarter of the budget (at least $0.50) over the hit. An
 * approved plan has one budget for all its runs: each phase, and a revision at a gate, adds its cost at its end
 * (`carryDelivered`; `carryEnded` when it is stopped or blocked), and the next run, a retry too, goes on from there.
 * Used up, it starts no session, and a resume must add enough for the task to go on.
 *
 * What bounds a rotating task: `timeout_min` and the stall watchdog bound each session's turn; `max_run_min` counts
 * from the run's start across its sessions; the budget, the day's cap and `max_sessions` bound the task.
 */
import { dayCapReached, exampleRaise, formatUSD, leastRaise, pastRaiseText, spendOn } from "../budgets.js";
import { parseBudget } from "../grammar.js";
import type { ActiveRun, ThreadRecord } from "../state.js";
import { spendsPlanBudget, type TaskPlan } from "../state-plan.js";
import type { TaskBudget } from "../state-threads.js";
import type { Deps } from "./deps.js";
import { recordOf, type ThreadRef } from "./threads.js";

declare module "../state.js" {
  interface ActiveRun {
    /** The cap a build's or a correction's lead was asked to hand off for: the task's (`run`) or the day's. */
    budget_hit?: "run" | "day";
    /** A budget hit during a lead's handoff grace: the cap's kind, and the run's own cost at the hit (USD). */
    budget_grace?: { kind: "run" | "day"; at_usd: number };
    /**
     * What the task's budget holds of the run's cost already (USD). The run and the budget are in one state file, so
     * each save has both or neither: a restart that ends the run again adds only what is missing.
     */
    carried_usd?: number;
  }
}

/** How far a run may spend past its budget's hit while its lead hands off: a quarter of the budget, at least $0.50. */
export function graceMarginUSD(limitUSD: number): number {
  return Math.max(0.25 * limitUSD, 0.5);
}

/**
 * The handoff's grace spent: the run's cost past its cost at the hit (a task's hit), or the day's spend past the day's
 * cap (the day's hit), by more than the margin of the task's budget. Then the grace ends at once (`pause.ts`).
 */
export function graceSpent(d: Deps, active: ActiveRun): boolean {
  const grace = active.budget_grace;
  if (grace === undefined) return false;
  const { limits } = d.config;
  const margin = graceMarginUSD(recordOf(d, active)?.budget?.limit_usd ?? limits.max_cost_per_run_usd);
  const over = grace.kind === "day" ? spendOn(d.state.data.spend, d.now()) - limits.max_cost_per_day_usd : (active.cost_usd ?? 0) - grace.at_usd;
  return over > margin;
}

/** A task's record with its budget. */
type Budgeted = ThreadRecord & { budget: TaskBudget };

/** The words of the day's cap: its comment, and a resume or a go refused while the day's spend is over it. */
export function dayWaitText(capUSD: number): string {
  return (
    `The box reached its daily budget of ${formatUSD(capUSD)}. The task continues when you resume it after the day's ` +
    "spend is under the cap (UTC), or after an admin raises `limits.max_cost_per_day_usd`."
  );
}

/**
 * Those words for a task that a resume continues. With its plan's budget used up too, a plain resume would be refused
 * then: they name the one that adds enough.
 */
function dayResumeText(d: Pick<Deps, "config">, record: ThreadRecord | undefined): string {
  const { limits, mentions } = d.config;
  const day = dayWaitText(limits.max_cost_per_day_usd);
  if (!planBudgetSpent(record)) return day;
  const next = pastRaiseText(mentions.prefix, record.budget) ?? `The resume must add budget: ${budgetResume(mentions.prefix, record)}.`;
  return `${day} ${planSpentText(record.budget)} too. ${next}`;
}

/** What an approved plan spent of its budget. */
const planSpentText = (budget: TaskBudget): string => `The plan spent ${formatUSD(budget.spent_usd)} of its budget of ${formatUSD(budget.limit_usd)}`;

/** The comment a task that waits on its budget gets: what it reached, and how to go on. */
export function budgetWaitText(d: Pick<Deps, "config">, record: Budgeted): string {
  const { budget } = record;
  if (budget.hit === "day") return dayResumeText(d, record);
  const { prefix } = d.config.mentions;
  const next = pastRaiseText(prefix, budget) ?? `Reply ${budgetResume(prefix, record)} to continue with $${exampleRaise(budget)} more.`;
  return `This task reached its budget of ${formatUSD(budget.limit_usd)} (${formatUSD(budget.spent_usd)} spent). ${next}`;
}

/** Whether a task waits on its budget (its record then holds it, `budget.hit` the cap). */
export const waitsOnBudget = (record: ThreadRecord | undefined): record is Budgeted =>
  (record?.state === "waiting" || record?.state === "queued") && record.budget?.hit !== undefined;

/** Whether a resume must add budget to go on: all but one that waits on the day's cap alone. */
const needsRaise = (record: Budgeted): boolean => record.budget.hit !== "day" || planBudgetSpent(record);

/** A plain message, or a pause, on a task waiting on its budget: how to go on. */
export function budgetWaitRefusal(prefix: string, record: Budgeted): string {
  const past = needsRaise(record) ? pastRaiseText(prefix, record.budget) : null;
  return `It waits for budget. ${past ?? `${budgetResume(prefix, record)} continues it, and \`${prefix} stop\` ends it.`}`;
}

/** The resume that continues a task out of its budget (one that waits on the day's cap alone: a plain resume), as code. */
export function budgetResume(prefix: string, record: Budgeted): string {
  return needsRaise(record) ? `\`${prefix} resume budget=+${exampleRaise(record.budget)}\`` : `\`${prefix} resume\``;
}

/** The run's cost that its task's budget does not hold yet (USD). */
export const uncarriedUSD = (active: Pick<ActiveRun, "cost_usd" | "carried_usd">): number => Math.max(0, (active.cost_usd ?? 0) - (active.carried_usd ?? 0));

/**
 * A run's end that the task's budget carries over (a pause, a budget wait): its cost added to what the task spent, once
 * (`carried_usd`); `hit`: the cap it waits on. A record with no budget gets the run's cap.
 */
export function carrySpend(d: Deps, active: ActiveRun, hit?: "run" | "day"): void {
  const record = recordOf(d, active);
  if (!record) return;
  const budget: TaskBudget = record.budget ?? { limit_usd: d.config.limits.max_cost_per_run_usd, spent_usd: 0 };
  record.budget = { limit_usd: budget.limit_usd, spent_usd: budget.spent_usd + uncarriedUSD(active), ...(hit ? { hit } : {}), ...(budget.raised ? { raised: budget.raised } : {}) };
  active.carried_usd = active.cost_usd ?? 0;
}

/** A delivered run of an approved plan: its cost added to the task's budget, once (a restart delivers again). */
export function carryDelivered(d: Deps, active: ActiveRun): void {
  carrySpend(d, active);
  d.state.save();
}

/**
 * A stopped or blocked run of an approved plan that is not done: its cost added to the task's budget, so a retry goes
 * on from there. Not again for a delivery that added it.
 */
export function carryEnded(d: Deps, active: ActiveRun): void {
  if (spendsPlanBudget(recordOf(d, active)?.plan)) carrySpend(d, active);
}

/**
 * Why a resume is refused for the budget, else null: a malformed `budget=`; the day's spend over its cap (every
 * resume); an approved plan's budget used up, with none or too little added (a session would only be asked to hand
 * off); a task that reached its own budget resumed with none added. `add`: the box's option; else the text's. `runs`:
 * false for a resume that opens no session (`resumedWait`): only what it adds is checked.
 */
export function resumeBudgetRefusal(d: Deps, at: ThreadRef, text: string | undefined, add: number | undefined, runs = true): string | null {
  const parsed = add === undefined ? parseBudget(text ?? "") : Number.isInteger(add) && add >= 1 && add <= 100 ? { kind: "set" as const, usd: add } : parseBudget("budget=+0");
  if (parsed.kind === "refused") return parsed.text;
  const { limits, mentions } = d.config;
  const record = recordOf(d, at);
  if (runs && !d.modelsUnpriced && dayCapReached(limits, d.state.data.spend, d.now()) !== null) return dayResumeText(d, record);
  const adds = parsed.kind === "set" ? parsed.usd : 0;
  if (!runs && adds === 0) return null;
  if (planBudgetSpent(record) && adds < leastRaise(record.budget)) return raiseRefusal(mentions.prefix, record, adds);
  return waitsOnBudget(record) && record.budget.hit === "run" && adds === 0 ? addBudgetText(mentions.prefix, record) : null;
}

/** A resume with no budget added where only one with it goes on. */
const addBudgetText = (prefix: string, record: Budgeted): string => `Add budget to continue: ${budgetResume(prefix, record)}.`;

/** A resume that adds nothing, or too little, to an approved plan's used-up budget: the least that goes on. */
function raiseRefusal(prefix: string, record: Budgeted, adds: number): string {
  const { budget } = record;
  const spent = planSpentText(budget);
  const past = pastRaiseText(prefix, budget);
  if (past !== null) return `${spent}. ${past}`;
  if (adds === 0) return addBudgetText(prefix, record);
  const least = leastRaise(budget);
  return `${spent}, so $${adds} more does not continue it. Add at least $${least}: \`${prefix} resume budget=+${least}\`.`;
}

/**
 * Whether the approved plan's budget of the task is used up (a limit of 0 is no limit, as for a run): no session starts
 * on it, not a retry's, a plain resume's, a gate's `go`'s or the next phase's; nor one for a change to the plan at a
 * gate, an answered round or a confirmation (`plan-retry.ts` `budgetWaits`).
 */
export function planBudgetSpent(record: ThreadRecord | undefined): record is ThreadRecord & { plan: TaskPlan; budget: TaskBudget } {
  const budget = record?.budget;
  return spendsPlanBudget(record?.plan) && budget !== undefined && budget.limit_usd > 0 && budget.spent_usd >= budget.limit_usd;
}

/** The USD a resume adds: the box's option, else the text's `budget=+N`; 0 for none. */
export function addedUSD(text: string | undefined, add: number | undefined): number {
  if (add !== undefined) return add;
  const parsed = parseBudget(text ?? "");
  return parsed.kind === "set" ? parsed.usd : 0;
}

/**
 * A resume's budget applied before its start: the limit raised by `usd`. Returns the undo for a start that did not
 * begin; `done` once it began: the task no longer waits on its budget. `by`: the message that adds it, noted beside the
 * raise. A restart before the message is settled reads it again: what it added is taken back first, so the same message
 * adds once. A limit of 0 is no limit, and stays so.
 */
export function raiseBudget(d: Deps, at: ThreadRef, usd: number, by = ""): { undo: () => void; done: () => void } {
  const record = recordOf(d, at);
  let before = record?.budget;
  if (by !== "" && before?.raised?.by === by) {
    const { raised, ...rest } = before;
    before = { ...rest, limit_usd: rest.limit_usd - raised.usd };
  }
  if (record) {
    const budget = before ?? { limit_usd: d.config.limits.max_cost_per_run_usd, spent_usd: 0 };
    const adds = budget.limit_usd > 0 ? usd : 0;
    record.budget = { ...budget, limit_usd: budget.limit_usd + adds, ...(by !== "" && adds > 0 ? { raised: { by, usd: adds } } : {}) };
  }
  return {
    undo: () => {
      if (record) {
        if (before) record.budget = before;
        else delete record.budget;
      }
    },
    done: () => {
      if (record?.budget?.hit !== undefined) delete record.budget.hit;
    },
  };
}
