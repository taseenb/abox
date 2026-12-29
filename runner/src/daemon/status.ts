
import { modelStrings } from "../config.js";
import { modelProblemStatus } from "../modelcheck.js";

import type { SessionCost } from "../budgets.js";
import { agentsOf, runTimes, writeStatus, type ActiveRun } from "../state.js";
import type { CapacityStatus, RunStatus, SourceStatus, StatusDoc } from "../status-types.js";
import { renderStatusLine } from "../run/comments.js";
import { stateWords, type TaskState } from "../task.js";
import { isQueued, recordOf, type ThreadRef } from "./threads.js";
import { writesPlan } from "../state-plan.js";
import { maskPreview } from "../mask.js";
import { nowIso } from "../util.js";

import { secrets } from "./context.js";
import { ledgerKeys } from "./items.js";

import { slotUnitOf } from "./thread-unit.js";
import { recordedUnit, type UnitRef } from "../units.js";
import { boundWarnings, hostSource, waitingFor } from "./bound.js";
import type { Deps } from "./deps.js";
import { readHealth } from "./health.js";
import { rotationOf } from "./handoffpoint.js";

import { harnessStatus } from "./harnesses.js";

export async function heartbeat(d: Deps): Promise<void> {
  d.lastPoll.at = nowIso();
  await readHealth(d);
  writeBoxStatus(d);
}

export function writeBoxStatus(d: Deps): void {
  const waiting = waitingFor(d);
  const backoff = backoffStatus(d);
  write(d, {
    state: waiting !== null ? "waiting" : d.store.list().length > 0 ? "running" : backoff.error !== null ? "error" : "idle",
    heartbeat: d.lastPoll.at ?? nowIso(),
    ...backoff,
    ...sourcesStatus(d),
    ...(waiting !== null ? { waiting } : {}),
    ...providersStatus(d),
  });
}

export function writePausedStatus(d: Deps): void {
  d.lastPoll.at = nowIso();
  write(d, { state: "paused", heartbeat: d.lastPoll.at, error: null });
}

/** Writes the status: `own`, and what a box says in every state. */
function write(d: Deps, own: Pick<StatusDoc, "state" | "heartbeat" | "error"> & Partial<StatusDoc>): void {
  writeStatus(
    d.paths.stateDir,
    {
      ...own,
      last_poll_at: d.lastPoll.at,
      server: d.server,
      runs: d.store.list().map((run) => runStatus(d, run)),
      ...queueStatus(d),
      capacity: capacityStatus(d),
      last_outcome: d.lastOutcome,
      ...modelStatus(d),
      ...d.costs.budgetStatus(),
      ...d.trails.trailStatus(),
      ...restartOwedStatus(d),
      ...reloadStatus(d),
      ...refusalsStatus(d),
    },
    d.paths.statusPath,
  );
}

/** The repo host's window: its rejected credential (`error`, null when none), else its rate limit while active. */
function backoffStatus(d: Deps): Pick<StatusDoc, "error" | "rate_limited_until" | "rate_limit_attempts" | "rate_limit_scope"> {
  const host = d.backoff.of(d.backoff.hostProvider());
  if (host.authError !== null || !d.backoff.rateLimitActive()) return { error: host.authError };
  return {
    error: null,
    rate_limited_until: new Date(host.until).toISOString(),
    rate_limit_attempts: host.attempts,
    rate_limit_scope: host.scope ?? undefined,
  };
}

/** Only while agentd's providers need saying (`bound.ts`): no repo host, or no event source. */
function providersStatus(d: Deps): Pick<StatusDoc, "warnings"> {
  const warnings = boundWarnings(d.bound());
  return warnings.length > 0 ? { warnings } : {};
}

/** The refusals the box keeps, only when there are any. */
function refusalsStatus(d: Deps): Pick<StatusDoc, "refusals"> {
  const refusals = d.state.data.mentions.refusals ?? [];
  return refusals.length > 0 ? { refusals } : {};
}

/** After agentd's first reload: the last one's time, digest and, when refused, why. */
function reloadStatus(d: Deps): Pick<StatusDoc, "reload"> {
  return d.reload.last ? { reload: d.reload.last } : {};
}

/** Only while abox owes a restart. */
function restartOwedStatus(d: Deps): Pick<StatusDoc, "restart_owed"> {
  const owed = d.restartOwed();
  return owed !== null ? { restart_owed: owed } : {};
}

export function runStatus(d: Deps, run: ActiveRun): RunStatus {
  return {
    ...ledgerKeys(run),
    ...nestedName(recordedUnit(run)),
    ...membersStatus(run),
    title: maskPreview(run.title, secrets(d)),
    ...(run.verdict?.type !== undefined ? { type: run.verdict.type } : {}),
    phase: run.phase,
    ...(writesPlan(recordOf(d, run)?.plan) ? { plan: true as const } : {}),
    // a waiting run holds no slot: it says why it waits instead
    slot: run.phase === "waiting" ? null : (run.slot ?? 0),
    ...(run.waiting ? { waiting: { reason: run.waiting.reason, since: run.waiting.since, blocker: run.waiting.blocker ?? null } } : {}),
    session_id: run.session_id && run.session_id !== "pending" ? run.session_id : null,
    ...sessionStatus(run),
    ...harnessStatus(d, run),
    change: run.change,
    ...runTimes(run),
    cost_usd: run.cost_usd ?? 0,
    cost_unpriced: d.costs.costView(run).unpriced,
    ...d.review.reviewStatus(run),
    step: d.steps.stage(run.run_id),
    ...agentsStatus(d, run),
  };
}

/** The lead session's number, once the run has handed off: most never do. */
function sessionStatus(run: ActiveRun): Pick<RunStatus, "session"> {
  const rotation = rotationOf(run);
  return rotation?.handed ? { session: rotation.n } : {};
}

function membersStatus({ repo, members }: ActiveRun): Pick<RunStatus, "repos"> {
  const others = (members ?? []).map((member) => member.repo).filter((slug) => slug.toLowerCase() !== repo.toLowerCase());
  return others.length > 0 ? { repos: [repo, ...others] } : {};
}

function agentsStatus(d: Deps, run: ActiveRun): Pick<RunStatus, "agents" | "agents_more"> {
  const settled = (run.cost_prior_sessions ?? []).map((session) => ({ ...session, state: "done" as const }));
  const live = (d.costs.liveTree(run.run_id)?.sessions ?? []).filter((session) => !settled.some((done) => done.id === session.id));
  const sessions = [...settled, ...live];
  const [listed, numbers] = [agentsOf(sessions), leadNumbers(run, sessions)];
  return { ...listed, agents: listed.agents.map((agent) => (numbers.has(agent.session) ? { ...agent, number: numbers.get(agent.session) } : agent)) };
}

/** The leads' sessions' numbers in the task, once the run has handed off. A session that was just opened is not in the list yet. */
function leadNumbers(run: ActiveRun, sessions: readonly SessionCost[]): Map<string, number> {
  const rotation = rotationOf(run);
  if (!rotation?.handed) return new Map();
  const leads = sessions.filter((session) => session.agent === "lead" && !session.parent).map((session) => session.id);
  const first = rotation.n - (leads.includes(run.session_id) ? leads.indexOf(run.session_id) : leads.length);
  return new Map(leads.map((id, at) => [id, first + at]));
}

function capacityStatus(d: Deps): CapacityStatus {
  const { info, refusal } = d.capacity;
  return {
    slots: d.store.slots,
    computed: info.computed,
    limited_by: info.limited_by,
    override: info.override,
    ...(info.problem ? { problem: info.problem } : {}),
    headroom_refusal: refusal,
  };
}

/** `models_unchecked`: the check waits for the default harness's first use (its service idle: modelsowed.ts). */
function modelStatus(d: Deps): Pick<StatusDoc, "models" | "model_problem" | "models_unchecked"> {
  const problem = d.modelProblem ?? null;
  return {
    ...(d.models ? { models: modelStrings(d.models) } : {}),
    model_problem: problem ? modelProblemStatus(problem) : null,
    ...(d.reload.checkDeferred ? { models_unchecked: true } : {}),
  };
}

/** A nested unit's name (`project`); a flat unit gives none. */
function nestedName(unit: UnitRef | undefined): { project?: string } {
  return unit?.layout === "nested" ? { project: unit.name } : {};
}

function queueStatus(d: Deps): Pick<StatusDoc, "queue" | "queue_len"> {
  const pending = d.state.data.mentions.pending;
  return {
    queue: pending.map((entry) => {
      const unit = slotUnitOf(d, entry.repo, entry);
      return { source: entry.source, thread: entry.thread, repo: entry.repo, queued_at: entry.queued_at, ...nestedName(unit ?? undefined) };
    }),
    queue_len: pending.length,
  };
}

/**
 * `sources.NAME` and `repo_host` from their last `health`, each with its `words`. The repo host's own source also says
 * `auth` and the repositories it cannot serve (`repos`). `state`: `error` while the credential is refused (with the
 * hint), `rate-limited` in back-off, else `ok`. None before the host's health was read.
 */
export function sourcesStatus(d: Deps): Pick<StatusDoc, "sources" | "repo_host"> {
  const host = d.health.host;
  const bound = d.bound();
  const own = hostSource(bound);
  if (!host || bound.host === null || (own !== null && !d.health.sources[own])) return {};
  const sources: Record<string, SourceStatus> = {};
  for (const name of bound.sources) {
    const login = d.health.sources[name]?.login;
    const words = d.health.sources[name]?.words;
    const state = d.backoff.stateOf(name);
    // while its credential is refused, what the admin does (`abox status` prints it, the doctor warns with it)
    const hint = state === "error" ? { error: d.backoff.hintOf(name) } : {};
    sources[name] =
      name === own
        ? { state, ...hint, auth: host.auth, login, repos: { ...host.unavailable }, ...(words ? { words } : {}) }
        : { state, ...hint, ...(login !== undefined ? { login } : {}), ...(words ? { words } : {}) };
  }
  return {
    ...(bound.sources.length > 0 ? { sources } : {}),
    repo_host: { name: bound.host, auth: host.auth, state: d.backoff.stateOf(bound.host), ...(host.words ? { words: host.words } : {}) },
  };
}

/**
 * `/abox status`'s one line: the task's state in the task table's words (queued while its start waits), the run's phase
 * while it works, the task's spend so far as the footer reads it, and the follow commands.
 */
export function statusLine(d: Deps, at: ThreadRef): string {
  const record = recordOf(d, at);
  const run = d.store.forThread(at.source, at.thread) ?? undefined;
  const queued = isQueued(d, at);
  const state: TaskState = queued && (run === undefined || record?.state !== "working") ? "queued" : (record?.state ?? "idle");
  const phase = state === "working" && run !== undefined ? (run.phase === "waiting" ? "waiting for another run" : run.phase) : undefined;
  const spentUSD = record === undefined && run === undefined ? undefined
    : (record?.cost_usd ?? 0) + (run !== undefined && !(record?.runs ?? []).includes(run.run_id) ? (run.cost_usd ?? 0) : 0);
  // an idle thread is idle (the table's "stopped" is a stopped task's word to a person)
  return renderStatusLine({ state: state === "idle" ? "idle" : stateWords(state, record?.on), ...(phase ? { phase } : {}), ...(spentUSD !== undefined ? { spentUSD } : {}), source: at.source, thread: at.thread });
}
