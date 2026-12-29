/**
 * Run-state@1, agentd's own contract (`contracts/run-state@1/`): the runs in flight from the store, and their moments
 * from the ledger's lines as agentd writes them (`deps.ts` feeds each line to `RunMoments.see`). Served read-only on
 * the socket systemd holds for it (`abox-agentd.socket`, handed as `run-state-1`): an answer never changes agentd's
 * state. The tasks are the thread records; `setState` writes a `task` moment. With no socket handed (a run by hand,
 * `--once`) nothing is served; `ABOX_RUN_STATE_SOCKET` names a path to listen on instead (the tests). Served from
 * agentd's start (`serveFromStart`), before it waits (paused, for a harness, for the repo host): systemd queues a
 * connection to the socket, and nothing would answer it.
 */
import { createServer, type Server } from "node:http";

import { listen, type Listening } from "../../../contracts/lib/listen.js";
import { send } from "../../../contracts/lib/serve.js";
import { answerOf, MomentRing, type Facts, type NewMoment } from "../../../contracts/run-state@1/ring.js";
import type { PlanSummary, RunInFlight, RunPhase, StallAction, Task, TaskState } from "../../../contracts/run-state@1/types.js";
import type { LedgerEvent } from "../contracts.js";
import { RECONCILE_RUN_ID } from "../ledger.js";
import { classifyBlock } from "../run/blockclass.js";
import type { ActiveRun, DaemonState } from "../state.js";
import type { TaskPlan } from "../state-plan.js";
import { errorMessage, nowIso } from "../util.js";
import type { Deps } from "./deps.js";
import { RunStore } from "./runstore.js";
import { refOfKey } from "./threads.js";

/** The handed socket's name (the socket unit's FileDescriptorName=, the contract's slug). */
const RUN_STATE_FD = "run-state-1";

const STALL_ACTIONS: readonly string[] = ["interrupted", "nudged", "blocked"] satisfies StallAction[];

/** A run in flight as the contract shows it: ids, its phase and its times; never its cost, prompts or words. */
export function runInFlight(run: ActiveRun): RunInFlight {
  return {
    run_id: run.run_id,
    source: run.source,
    thread: run.thread,
    repo: run.repo,
    ...(run.project !== undefined ? { project: run.project } : {}),
    ...(run.harness !== undefined ? { harness: run.harness } : {}),
    phase: run.phase,
    started_at: run.started_at,
    ...(run.last_activity_at !== undefined ? { last_activity_at: run.last_activity_at } : {}),
    ...(run.stall !== undefined
      ? { stalled: { at: run.stall.at, ...(run.stall.nudged_at !== undefined ? { nudged_at: run.stall.nudged_at } : {}) } }
      : {}),
  };
}

/** A task's plan as the contract shows it: where it is and its numbers; never a title, a folder or a text. */
function planSummaryOf(plan: TaskPlan): PlanSummary {
  const phases = plan.phases ?? [];
  const sum = (of: "done" | "total"): number => phases.reduce((all, phase) => all + phase[of], 0);
  return {
    stage: plan.stage,
    ...(plan.phase !== undefined ? { phase: plan.phase } : {}),
    phases: phases.length,
    done: sum("done"),
    total: sum("total"),
    ...(plan.gates !== undefined ? { gates: plan.gates } : {}),
  };
}

/**
 * The tasks as the contract shows them: each thread's record not `idle` or `done`, with its run's phase and id; a
 * working task whose run waits for a slot shows `queued`. `since` the record's, else agentd's start (`epoch`). Never a
 * cost or a text.
 */
export function tasksOf(state: Pick<DaemonState, "threads">, runs: readonly ActiveRun[], epoch: string): Task[] {
  const tasks: Task[] = [];
  for (const [key, record] of Object.entries(state.threads)) {
    if (record.state === "idle" || record.state === "done") continue;
    const { source, thread } = refOfKey(key);
    const run = runs.find((entry) => entry.source === source && entry.thread === thread);
    const runId = run?.run_id ?? record.run_id;
    tasks.push({
      source,
      thread,
      repo: run?.repo ?? record.repo ?? "",
      ...(record.project !== undefined ? { project: record.project } : {}),
      state: record.state === "working" && run?.phase === "waiting" ? "queued" : record.state,
      ...(record.on !== undefined ? { on: record.on } : {}),
      ...(record.state === "working" && run !== undefined && run.phase !== "waiting" ? { phase: run.phase } : {}),
      ...(runId !== undefined ? { run_id: runId } : {}),
      ...(record.plan !== undefined ? { plan: planSummaryOf(record.plan) } : {}),
      since: record.since ?? epoch,
    });
  }
  return tasks;
}

/**
 * The moments of agentd's runs, read from its ledger's lines: `run_started` is `started` (the run's phase); `stalled`
 * is `stalled` (what the check did); `run_finished` (its verdict), `blocked` (the reason's class, never its text),
 * `cancelled` (a stop) and `claim_released` are `ended`. Any other line of a run whose phase changed since the last
 * moment said it is `phase` (a phase has no line of its own: a delivery starts with its steps).
 */
export class RunMoments {
  readonly ring: MomentRing;
  private readonly phaseOf: (runId: string) => RunPhase | undefined;
  /** The phase each run's last moment said. */
  private readonly said = new Map<string, RunPhase>();

  constructor(epoch: string, phaseOf: (runId: string) => RunPhase | undefined) {
    this.ring = new MomentRing(epoch);
    this.phaseOf = phaseOf;
  }

  /** A task's state changed (`setState`, `adopt`): its `task` moment, its run's id when one holds it. */
  task(at: { source: string; thread: string; repo: string }, state: TaskState, from: TaskState, runId?: string): void {
    this.ring.add({ at: nowIso(), kind: "task", ...at, state, from, ...(runId !== undefined ? { run_id: runId } : {}) });
  }

  see(event: LedgerEvent): void {
    if (typeof event.run_id !== "string" || event.run_id === "" || event.run_id === RECONCILE_RUN_ID) return;
    const base = { at: typeof event.ts === "string" ? event.ts : nowIso(), run_id: event.run_id, source: event.source,
      thread: event.thread, repo: event.repo };
    const add = (moment: Omit<NewMoment, keyof typeof base>): void => void this.ring.add({ ...base, ...moment });
    const ended = (outcome: string, cls?: string): void => {
      this.said.delete(event.run_id);
      add({ kind: "ended", outcome, ...(cls !== undefined ? { class: cls } : {}) });
    };
    switch (event.stage) {
      case "run_started": {
        const phase = this.phaseOf(event.run_id) ?? (event.correction === true ? "correcting" : "triaging");
        this.said.set(event.run_id, phase);
        add({ kind: "started", phase });
        return;
      }
      case "stalled":
        if (typeof event.action === "string" && STALL_ACTIONS.includes(event.action)) add({ kind: "stalled", action: event.action as StallAction });
        return;
      case "run_finished":
        ended(typeof event.verdict === "string" ? event.verdict : "finished");
        return;
      case "blocked":
        ended("blocked", classifyBlock(typeof event.reason === "string" ? event.reason : ""));
        return;
      case "cancelled":
      case "paused":
        ended(event.stage);
        return;
      case "claim_released":
        ended("released");
        return;
    }
    const phase = this.phaseOf(event.run_id);
    if (phase === undefined || this.said.get(event.run_id) === phase) return;
    this.said.set(event.run_id, phase);
    add({ kind: "phase", phase });
  }
}

interface RunStateServer {
  at: string;
  close(): Promise<void>;
}

type Log = Deps["log"];

/** run-state@1 served from agentd's start (`serveFromStart`), which the daemon's run takes over (`serveRunState`). */
export interface RunStateStart {
  /** agentd's start: the daemon's moments' epoch too (`deps.ts`), so a consumer sees one epoch across the takeover. */
  epoch: string;
  facts: Facts;
  served: RunStateServer;
}

/** How long a waiting agentd keeps the runs it read: a consumer looping on `/runs` makes one read a second at most. */
const START_RUNS_KEEP_MS = 1_000;

/**
 * agentd's start (`--once` and a dry run excepted): served before agentd waits. Until the daemon runs, the runs are the
 * state file's, read as the paused status reads them (none when it cannot be read) and kept `START_RUNS_KEEP_MS`, and
 * no moment happens. Null when nothing is served.
 */
export async function serveFromStart(
  load: () => DaemonState,
  log: Log,
  env: NodeJS.ProcessEnv = process.env,
  now: () => number = Date.now,
): Promise<RunStateStart | null> {
  const epoch = nowIso();
  let kept: { at: number; runs: RunInFlight[]; tasks: Task[] } | null = null;
  const read = (): { runs: RunInFlight[]; tasks: Task[] } => {
    const at = now();
    if (kept !== null && at >= kept.at && at - kept.at < START_RUNS_KEEP_MS) return kept;
    let runs: RunInFlight[];
    let tasks: Task[];
    try {
      const data = load();
      const active = new RunStore({ data, save: () => undefined }).list();
      runs = active.map(runInFlight);
      tasks = tasksOf(data, active, epoch);
    } catch {
      runs = [];
      tasks = [];
    }
    kept = { at, runs, tasks };
    return kept;
  };
  const facts: Facts = { ring: new MomentRing(epoch), runs: () => read().runs, tasks: () => read().tasks };
  const served = await serveFacts(facts, log, env);
  return served === null ? null : { epoch, facts, served };
}

/**
 * The daemon's run: the server from agentd's start (`d.runState`) answers from the daemon's store and moments from now
 * on; without one, serves on the handed socket (or ABOX_RUN_STATE_SOCKET's path). Null when there is neither.
 */
export async function serveRunState(d: Deps, env: NodeJS.ProcessEnv = process.env): Promise<RunStateServer | null> {
  const facts: Facts = {
    ring: d.moments.ring,
    runs: () => d.store.list().map(runInFlight),
    tasks: () => tasksOf(d.state.data, d.store.list(), d.moments.ring.epoch),
  };
  if (d.runState) {
    Object.assign(d.runState.facts, facts);
    return d.runState.served;
  }
  return serveFacts(facts, d.log, env);
}

async function serveFacts(facts: Facts, log: Log, env: NodeJS.ProcessEnv): Promise<RunStateServer | null> {
  const handed = env.LISTEN_PID === String(process.pid) && (env.LISTEN_FDNAMES ?? "").split(":").includes(RUN_STATE_FD);
  const path = env.ABOX_RUN_STATE_SOCKET ?? "";
  if (!handed && path === "") return null;
  const server: Server = createServer((req, res) => {
    const answer = answerOf(req.method ?? "", req.url ?? "/", facts);
    send(res, answer.status, answer.body);
  });
  let listening: Listening;
  try {
    listening = await listen(server, RUN_STATE_FD, path);
  } catch (error) {
    log({ level: "warn", msg: "run-state@1 is not served", error: errorMessage(error) });
    return null;
  }
  log({ level: "info", msg: "run-state@1 served", at: listening.at });
  return {
    at: listening.at,
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections();
        server.close(() => {
          listening.release();
          resolve();
        });
      }),
  };
}
