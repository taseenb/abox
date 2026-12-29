/**
 * What a task's view adds from its record for `abox tasks TASK` and the task page: the decision log's count and open
 * round, the explorer's state, the chatter read (who and when, the newest 20, never the text), and a `done` task still
 * followed until its thread closes. `GET /tasks/KEY/decisions` reads the log, masked as stored, with the changes a task
 * waits to have confirmed; never through the loop.
 */
import type { DecisionEntry } from "../run/decisions-prompt.js";
import type { ThreadRecord } from "../state.js";
import type { PlanStage, TaskPlan } from "../state-plan.js";
import { changeId, type PendingPush } from "../state-push.js";
import { MAX_CHATTER } from "../state-interpret.js";
import { redact } from "../util.js";
import { readDecisions } from "./decisions.js";
import { engaged } from "./engaged.js";
import { refOfKey } from "./threads.js";

export interface TaskExtras {
  decisions?: number;
  round?: { n: number; open: number[] };
  explore?: { state: "queued" | "running"; at: string; capped?: true };
  chatter?: Array<{ by: string; at: string }>;
  /** A `done` task whose thread abox still follows (until it closes). */
  followed?: true;
  /** A planned task's plan: its stage, phases (masked titles, counts), gates, approval, why not valid. */
  plan?: PlanDetail;
  /** The change waiting for a person's approval before its push: its security-sensitive files, masked. */
  push?: PushDetail;
}

interface PushDetail {
  /** The change's id: the box's approval names it. */
  id: string;
  at: string;
  files: Array<{ repo: string; paths: string[]; more?: number }>;
  note?: string;
}

/** At most this many files of each repository are shown. */
const PUSH_FILES = 20;

function pushDetailOf(push: PendingPush): PushDetail {
  const guarded = push.members.filter((member) => member.guarded.length > 0);
  return {
    id: changeId(push),
    at: push.at,
    files: guarded.map(({ repo, guarded: paths }) => ({
      repo,
      paths: paths.slice(0, PUSH_FILES).map((path) => redact(path)),
      ...(paths.length > PUSH_FILES ? { more: paths.length - PUSH_FILES } : {}),
    })),
    ...(push.note !== undefined ? { note: redact(push.note) } : {}),
  };
}

interface PlanDetail {
  stage: PlanStage;
  dir: string;
  url?: string;
  phase?: number;
  phases: Array<{ title: string; done: number; total: number }>;
  gates?: "phase";
  approved?: { by: string; at: string; budget: number };
  invalid?: string;
  estimate?: number;
}

/** The record's plan as the views show it: the titles and the reason as stored (masked, `postable`), no file text. */
function planDetailOf(plan: TaskPlan): PlanDetail {
  return {
    stage: plan.stage, dir: plan.dir,
    ...(plan.url !== undefined ? { url: plan.url } : {}),
    ...(plan.phase !== undefined ? { phase: plan.phase } : {}),
    phases: (plan.phases ?? []).map((phase) => ({ title: phase.title, done: phase.done, total: phase.total })),
    ...(plan.gates ? { gates: plan.gates } : {}),
    ...(plan.approved ? { approved: { ...plan.approved } } : {}),
    ...(plan.invalid !== undefined ? { invalid: plan.invalid } : {}),
    ...(plan.estimate !== undefined ? { estimate: plan.estimate } : {}),
  };
}

/** The task's log, its open round and the changes it waits to have confirmed (yes or no). */
export interface DecisionsView {
  decisions: DecisionEntry[];
  round?: { n: number; open: number[]; by: "triage" | "lead" };
  confirm?: Array<{ n: number; now: string }>;
}

export function extrasOf(record: ThreadRecord): TaskExtras {
  const { round, explore, chatter } = record;
  return {
    ...(record.decisions !== undefined && record.decisions > 0 ? { decisions: record.decisions } : {}),
    ...(round && round.open.length > 0 ? { round: { n: round.n, open: [...round.open] } } : {}),
    ...(explore ? { explore: { state: explore.state, at: explore.at, ...(explore.capped ? { capped: true as const } : {}) } } : {}),
    ...(chatter && chatter.length > 0 ? { chatter: chatter.slice(-MAX_CHATTER).map((entry) => ({ by: entry.by, at: entry.at })) } : {}),
    ...(record.state === "done" && engaged(record) ? { followed: true as const } : {}),
    ...(record.plan ? { plan: planDetailOf(record.plan) } : {}),
    ...(record.on === "push" && record.push ? { push: pushDetailOf(record.push) } : {}),
  };
}

/** The decisions answer for the task `key` (`SOURCE:THREAD`): null when it has no record or no log. */
export function decisionsViewOf(stateDir: string, key: string, threads: Readonly<Record<string, ThreadRecord>>): DecisionsView | null {
  const record = Object.hasOwn(threads, key) ? threads[key] : undefined;
  if (!record) return null;
  const decisions = readDecisions({ paths: { stateDir } }, refOfKey(key));
  if (decisions.length === 0) return null;
  const { round } = record;
  const confirm = record.confirm?.changes;
  return {
    decisions,
    ...(round && round.open.length > 0 ? { round: { n: round.n, open: [...round.open], by: round.by } } : {}),
    ...(confirm && confirm.length > 0 ? { confirm: confirm.map((change) => ({ n: change.n, now: change.now })) } : {}),
  };
}
