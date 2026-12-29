/**
 * Results of the task operations (cli/internal/ops/task.go): agentd's control API answers, split from
 * `ops-types.ts`. Dependency-free like `types.ts`: only types.
 */

/** A task's state (runner/src/task.ts). */
export type OpTaskState = "idle" | "queued" | "working" | "waiting" | "paused" | "review" | "blocked" | "cancelled" | "done";

/** A task as agentd's control API shows it: `KEY` is `SOURCE:THREAD`. */
export interface OpTaskView {
  key: string;
  source: string;
  thread: string;
  repo: string;
  project?: string;
  state: OpTaskState;
  on?: "answers" | "budget" | "confirm" | "approval" | "push";
  phase?: string;
  run_id?: string;
  position?: number;
  /** The lead's session: its number in the task, its context's tokens and its handoff point. */
  session?: { n: number; tokens: number; point: number };
  /** The task's budget and what it spent (USD). */
  budget?: { limit_usd: number; spent_usd: number };
  /** Who paused the task, when, and why. */
  paused?: { by: string; at: string; reason: string };
  /** The handoffs the task kept. */
  handoffs?: number;
  /** The change that waits for a person's approval before its push: only when `on` is `push`. */
  push?: OpTaskPush;
}

/**
 * A change that waits for approval: its id (the approval names it), since when, its security-sensitive files per repository (at most 20 each,
 * `more` counts the rest), and a note when the box's credential cannot push them. agentd masks the texts.
 */
export interface OpTaskPush {
  id: string;
  at: string;
  files: Array<{ repo: string; paths: string[]; more?: number }>;
  note?: string;
}

/** A stopped run's work, kept on its branch for a retry. */
interface OpKeptWork {
  repo: string;
  branch: string;
  base: string;
}

/** A verb a person can use on a task now (runner/src/task.ts): `message` is a plain message, its meaning in `message`. */
type OpTaskVerb = "stop" | "status" | "retry" | "message" | "pause" | "resume" | "go";

/**
 * task.show, and each of task.list's: the task, since when it is in its state, its cost (its ended runs and the live
 * one), its last runs (up to 20), and the verbs its state allows.
 */
export interface OpTaskDetail extends OpTaskView {
  since?: string;
  verbs: OpTaskVerb[];
  message?: "start" | "steer" | "answer" | "correct" | "retry" | "change";
  cost_usd: number;
  runs: string[];
  steers: number;
  kept?: OpKeptWork[];
  /** The entries in its decision log and its round's open questions. */
  decisions?: number;
  round?: { n: number; open: number[] };
  /** The explorer's question on its thread: queued or running (`capped`: the day's budget holds it). */
  explore?: { state: "queued" | "running"; at: string; capped?: true };
  /** Messages read as talk between people: who and when, the newest 20 (no text). */
  chatter?: Array<{ by: string; at: string }>;
  /** A `done` task whose thread abox follows until it closes. */
  followed?: true;
  /** A planned task's plan. */
  plan?: OpTaskPlan;
}

/** A plan's stage: being written, waiting for approval, its phases running, all done. */
type OpPlanStage = "planning" | "approval" | "phases" | "done";

/**
 * A planned task's plan: its stage, its folder and draft, the phase running or next, each phase's title
 * (masked by agentd) and items ticked, the gates, the approval (who, when, the budget in USD), why it is not valid,
 * and its estimate (USD).
 */
export interface OpTaskPlan {
  stage: OpPlanStage;
  dir: string;
  url?: string;
  phase?: number;
  phases: Array<{ title: string; done: number; total: number }>;
  gates?: "phase";
  approved?: { by: string; at: string; budget: number };
  invalid?: string;
  estimate?: number;
}

/** task.list. */
export interface OpTaskList {
  tasks: OpTaskDetail[];
}

/** task.stop, task.retry, task.steer, task.pause, task.resume and task.go: accepted or queued, and why (a refusal is the operation's error). */
export interface OpControlAnswer {
  answer: "accepted" | "queued";
  why: string;
  task: OpTaskView;
  position?: number;
  applied?: "now" | "after-step";
  /** The change a retry corrects (the repo host's id). */
  change?: string;
}

/** sources.skip: agentd dropped every source's cursor (done), each with its last acknowledgement's time (absent: not kept), sorted by source; or it is busy (queued) and skips at its next tick. A refusal is the operation's error. `from`: the source's floor or a back-off holds its first ask until then: it is asked later and may read from then (one that takes the skip's `since` reads from the skip). */
export interface OpSourcesSkipped {
  answer: "done" | "queued";
  why?: string;
  skipped: { source: string; at?: string; from?: string }[];
}

/** A stored handoff as task.handoff lists it: its number (the session's), time, reason, run and the first line of its goal. */
export interface OpHandoffLine {
  n: number;
  at: string;
  reason: "point" | "pause" | "budget" | "limit" | "answers" | "confirm" | "push" | "none";
  run: string;
  goal: string;
}

/** A handoff's fields (agent-harness@1's `Handoff`), masked when stored: `goal` is text, the others lists of text. */
export interface OpHandoffFields {
  goal: string;
  done: string[];
  next: string[];
  decisions?: string[];
  findings?: string[];
  pitfalls?: string[];
  checks?: string[];
  questions?: string[];
  donts?: string[];
  unfinished?: string[];
}

/** One stored handoff, every field. */
export interface OpStoredHandoff {
  n: number;
  session: number;
  at: string;
  run: string;
  reason: OpHandoffLine["reason"];
  fields: OpHandoffFields;
}

/** task.handoff: the task's handoffs (the last 20, oldest first) without `n`; the one numbered `n` with it. */
export interface OpTaskHandoffs {
  handoffs?: OpHandoffLine[];
  handoff?: OpStoredHandoff;
}

/** A decision log's entry: masked when stored; `answer` absent while open; `was`: a revised answer's earlier one. */
export interface OpDecision {
  n: number;
  round: number;
  by: "triage" | "lead";
  topic: string;
  question: string;
  recommended: string;
  options?: string[];
  answer?: string;
  how?: "reply" | "yes" | "go" | "revised";
  person?: string;
  at?: string;
  was?: string;
}

/** task.decisions: the task's log (oldest first), its open round, and the changes waiting for a yes or no. */
export interface OpTaskDecisions {
  decisions: OpDecision[];
  round?: { n: number; open: number[]; by: "triage" | "lead" };
  confirm?: Array<{ n: number; now: string }>;
}
