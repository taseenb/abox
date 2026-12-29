/** What every part of the daemon is given: `agentd.ts` builds `External`, `makeDeps` adds the process state. */
import type { ProjectRename } from "./renames.js";
import type { WorkspaceAccess } from "../run/build.js";
import type { WorkspaceClient } from "../workspace.js";
import type { BoxCapacity, Headroom } from "../capacity.js";
import type { AgentdConfig, RoleModels } from "../config.js";
import type { InstalledHarness } from "../config-harnesses.js";
import type { AgentRuntime, TriggerSource, HostHealth, RepoHost, SourceHealth } from "../contracts.js";
import type { Git } from "../git.js";
import type { Verb } from "../grammar.js";
import { RECONCILE_RUN_ID, type Ledger, type LedgerEvent } from "../ledger.js";
import type { ModelProblem } from "../modelcheck.js";
import { HARNESS_CALL_MS } from "../harness/neutral.js";
import type { ModelCheck } from "../modelcheck.js";
import type { AgentdProviders } from "../providers.js";
import type { ReloadPaths } from "../reloadinputs.js";
import { OnceSet } from "../shared.js";
import type { LastOutcome, ReloadStatus, StatusServer } from "../state.js";
import { unitCap, unitOf, type Unit } from "../units.js";
import { nowIso } from "../util.js";
import type { TrailWriter } from "../run/trail.js";
import { Backoff } from "./backoff.js";
import { newPolling, type Polling } from "./polling.js";
import type { Bound } from "./bound.js";
import { CostMeter } from "./costs.js";
import { ReviewTracker } from "./review.js";
import { StateDoc, RunStore } from "./runstore.js";
import { SteerBatch } from "./steer.js";
import { Steps } from "./steps.js";
import { RunFiles } from "./files.js";
import { TrailPump } from "./trail.js";
import { Watchdog } from "./watchdog.js";
import { RunMoments, type RunStateStart } from "./runstate.js";
import { ControlInbox, type ControlServer } from "./controlsock.js";
import type { Unreachable } from "./reach.js";

export interface Tuning {
  tickMs: number;
  discoveryEveryTicks: number;
  triageTimeoutMs: number;
  recoveryGraceMs: number;
  reviewSteerTicks: number;
  rateLimitBaseMs: number;
  rateLimitMaxMs: number;
  authBackoffMs: number;
  harnessCallMs: number;
  /** No progress for this long and agentd exits (`watchdog.ts`): past every bound a tick awaits outside a step. */
  stallMs: number;
  /** A thread's plain messages go on after this long with no new one, or this long after the first. */
  debounceMs: number;
  debounceMaxMs: number;
  /** The explorer's time bound; its stall is the lower of 5 minutes and this. */
  exploreMs: number;
}

export function makeTuning(given: Partial<Tuning> = {}): Tuning {
  const rateLimitBaseMs = Math.max(1, given.rateLimitBaseMs ?? 60_000);
  return {
    tickMs: given.tickMs ?? 15_000,
    discoveryEveryTicks: Math.max(1, given.discoveryEveryTicks ?? 4),
    triageTimeoutMs: given.triageTimeoutMs ?? 5 * 60_000,
    recoveryGraceMs: given.recoveryGraceMs ?? 5 * 60_000,
    reviewSteerTicks: Math.max(1, given.reviewSteerTicks ?? 6),
    rateLimitBaseMs,
    rateLimitMaxMs: Math.max(rateLimitBaseMs, given.rateLimitMaxMs ?? 30 * 60_000),
    authBackoffMs: Math.max(1, given.authBackoffMs ?? 5 * 60_000),
    harnessCallMs: Math.max(1, given.harnessCallMs ?? HARNESS_CALL_MS),
    stallMs: Math.max(1, given.stallMs ?? 15 * 60_000),
    debounceMs: Math.max(0, given.debounceMs ?? 60_000),
    debounceMaxMs: Math.max(0, given.debounceMaxMs ?? 5 * 60_000),
    exploreMs: Math.max(1, given.exploreMs ?? 10 * 60_000),
  };
}

export interface External {
  config: AgentdConfig;
  paths: {
    stateDir: string;
    /** Only the sessions' directory: never read or written by agentd. */
    workspaceRoot: string;
    reposRoot: string;
    statusPath?: string;
  };
  /** The event sources (trigger@1) by provider id, in id order, held until a reload; reached via `eventsOf`. */
  sources: () => ReadonlyMap<string, TriggerSource>;
  host: RepoHost;
  /** The providers found (`bound.ts`): no repo host and agentd waits, no event source and it discovers nothing. */
  bound: () => Bound;
  git: Git;
  runtime: AgentRuntime;
  /** The default harness's id (ABOX_HARNESS; none: unnamed): a new run starts on it (`harnesses.ts`). */
  defaultHarness?: string;
  /** An installed harness's client by its id: a run in flight talks to the harness it started on. */
  runtimeOf?: (id: string) => AgentRuntime;
  /** The installed harnesses, each with its alias (ABOX_HARNESSES); none: the default alone. */
  installed?: InstalledHarness[];
  /** A nested unit's slot ops: its prepare's reset, its release, its slots (`unit-workspace.ts`, `context.ts`). */
  workspace: WorkspaceAccess["helper"] & Pick<WorkspaceClient, "projectFolders" | "projectReset" | "projectRelease" | "projectSlots">;
  ledger: Ledger;
  /** Evidence for the web profile, never part of a run. */
  trailWriter: TrailWriter;
  server: StatusServer;
  /** The harness's instance now (agent-harness@1's health): recovery wakes the runs' sessions once when it changes. */
  harness: { instance: string };
  health: { sources: Record<string, SourceHealth>; host: HostHealth | null };
  /** Null exactly when `modelProblem` is set (no model work starts). */
  models: RoleModels | null;
  modelProblem: ModelProblem | null;
  /** The harness cannot give a precise cost for the box's lead model (`models`' `unpriced`): its runs are unlimited. */
  modelsUnpriced?: boolean;
  /** The start's model check waited: the default harness was idle (modelstart.ts); its first run checks them. */
  modelCheckDeferred?: boolean;
  modelKeys: string[];
  /** agentd's own credentials: text that holds one is not posted and a change that adds one is not delivered. */
  daemonSecrets: string[];
  /** The credentials the hosts handed agentd, while they last (`held.ts`): treated as agentd's own. */
  held: { current(): string[] };
  values: {
    env(slug: string): Record<string, string>;
    plain(): string[];
  };
  capacity: BoxCapacity;
  isPaused: () => boolean;
  /** Units owed a restart after the runs in flight (null: none): new runs wait (`restartowed.ts`). */
  restartOwed: () => string[] | null;
  /** The projects' renames in order (`renames.ts`, root's file); none when unset. */
  projectRenames?: () => ProjectRename[];
  /** What a reload reads and checks (`reload.ts`); null: a reload does nothing. */
  reloader: Reloader | null;
  reloaded: ReloadStatus | null;
  log: (event: Record<string, unknown>) => void;
  now: () => number;
  tuning: Tuning;
  /** Called when agentd stalled; null: no watchdog. */
  exit: ((code: number) => void) | null;
  /** run-state@1 as served since agentd's start (`runstate.ts`), its epoch the moments'; none: the daemon's run serves. */
  runState?: RunStateStart | null;
  /** The control socket as served since agentd's start (`controlsock.ts`); none: requests come from no socket. */
  controlServer?: ControlServer | null;
}

/** agentd.ts's side of a reload: the paths it reads, the server's model check, the live headroom check, the providers. */
interface Reloader {
  paths: ReloadPaths;
  hold(providers: AgentdProviders): void;
  /** The start's model check (`checkModels`); throws when the server does not answer. */
  checkModels(config: AgentdConfig): Promise<ModelCheck>;
  /** Whether the default harness's service runs, systemd's word (`unitstate.ts`: never asked of it); none: it does. */
  awake?(): Promise<boolean>;
  headroom(): Headroom | null;
}

export interface Deps extends Omit<External, "health"> {
  state: StateDoc;
  store: RunStore;
  steps: Steps;
  backoff: Backoff;
  costs: CostMeter;
  review: ReviewTracker;
  steer: SteerBatch;
  trails: TrailPump;
  files: RunFiles;
  watchdog: Watchdog;
  /** run-state@1's moments, from each ledger line as it is written (`runstate.ts`); its ring's epoch is agentd's start. */
  moments: RunMoments;
  lastPoll: { at: string | null };
  /** Sources' and host's `health` (`health.ts`); `failing` while the last read failed; `dropped`: words warned of. */
  health: { sources: Record<string, SourceHealth>; host: HostHealth | null; failing?: boolean; dropped?: Set<string> };
  refused: Map<string, { until: number; text: string }>;
  /** Each repository's access verdict and when it was read (`reach.ts`; null: the box can push and open changes). */
  reach: Map<string, { at: number; verdict: Unreachable | null }>;
  lastOutcome: LastOutcome | null;
  /**
   * `left`: ended changes of no recorded thread, said once each (bounded); `refusedOnce`: a refusal for good (a source's
   * `prepare`, a mention's handling), named once; `pumped`: the sources a pump reads (pump.ts), which the loop's
   * discovery skips; `polling`: the asks' schedule (polling.ts); `held`: a pass's commands still to handle, by thread
   * key (their reserved verbs), which `post`'s check reads (`stale.ts`).
   */
  discovery: { left: OnceSet; refusedOnce: OnceSet; pumped: Set<string>; polling: Polling; held?: Map<string, Array<Verb | null>> };
  /** The control socket's requests, which only the loop carries out (`controlsock.ts`). */
  control: ControlInbox;
  /** The turns whose "session finished" was logged (`finish.ts`), by run and session (bounded). */
  finished: OnceSet;
  /**
   * `checkOwed`: the model check is still owed (new runs wait); `checkDeferred`: it waits for the default harness's first
   * use, its service idle (`reload.ts` `modelsBeforeWork`); `runModels`: what each run in flight keeps.
   */
  reload: { last: ReloadStatus | null; checkOwed: boolean; checkDeferred: boolean; runModels: Map<string, RoleModels> };
  /**
   * `checked`: the harnesses whose instance the last check asked (`instances.ts`): a change on another is no restart;
   * `steer`: each harness's `health.steer`, kept from its last health read (steerqueue.ts).
   */
  instances: { checked: Set<string>; steer?: Map<string, "now" | "turn"> };
  /** Another harness's last model check at an admission (`runharness.ts`): whether its lead's model is priced. */
  harnessChecks: Map<string, { unpriced: boolean }>;
}

function closingOutcome(event: LedgerEvent): LastOutcome | null {
  const line = event as Record<string, unknown>;
  if (line.run_id === RECONCILE_RUN_ID || typeof line.repo !== "string" || typeof line.source !== "string" || typeof line.thread !== "string") return null;
  const base = { run_id: String(line.run_id), source: line.source, thread: line.thread, repo: line.repo, at: nowIso() };
  if (line.stage === "blocked") return { ...base, outcome: "blocked", ...(typeof line.reason === "string" ? { reason: line.reason } : {}) };
  if (line.stage === "run_finished") return { ...base, outcome: typeof line.verdict === "string" ? line.verdict : "finished" };
  // a stop: the task cancelled, not a failure
  if (line.stage === "cancelled") return { ...base, outcome: "cancelled" };
  return null;
}

export function makeDeps(external: External): Deps {
  const state = new StateDoc(external.paths.stateDir, external.log, external.now);
  const d: Deps = {
    ...external,
    state,
    store: runStore(state, external.capacity.info.slots, unitCap, (slug) => unitOf(d.config, slug)),
    // every closing line of a run is also the box's last outcome; every line of a run is seen by run-state@1
    ledger: closingLedger(
      external.ledger,
      (outcome) => {
        const project = d.store.get(outcome.run_id)?.project;
        d.lastOutcome = project === undefined ? outcome : { ...outcome, project };
      },
      (event) => d.moments.see(event),
    ),
    moments: new RunMoments(external.runState?.epoch ?? new Date(external.now()).toISOString(), (runId) => d.store.get(runId)?.phase),
    lastPoll: { at: null },
    health: { sources: { ...external.health.sources }, host: external.health.host },
    refused: new Map<string, { until: number; text: string }>(),
    reach: new Map<string, { at: number; verdict: Unreachable | null }>(),
    lastOutcome: null,
    discovery: {
      left: new OnceSet(), refusedOnce: new OnceSet(), pumped: new Set<string>(), polling: newPolling(),
    },
    control: external.controlServer?.inbox ?? new ControlInbox(external.now),
    finished: new OnceSet(),
    reload: { last: external.reloaded, checkOwed: false, checkDeferred: external.modelCheckDeferred === true, runModels: new Map<string, RoleModels>() },
    instances: { checked: new Set<string>(), steer: new Map<string, "now" | "turn">() },
    harnessChecks: new Map<string, { unpriced: boolean }>(),
    backoff: new Backoff(() => d),
    costs: new CostMeter(() => d),
    review: new ReviewTracker(() => d),
    steer: new SteerBatch(() => d),
    trails: new TrailPump(() => d),
    files: new RunFiles(() => d),
    steps: new Steps(() => d),
    watchdog: new Watchdog(external.tuning.stallMs, (event) => d.log(event), external.exit),
  };
  return d;
}

function runStore(state: StateDoc, slots: number, caps: (unit: Unit) => number, unitOfSlug: (slug: string) => Unit): RunStore {
  const store = new RunStore(state);
  store.slots = slots;
  store.caps = caps;
  store.unitOf = unitOfSlug;
  return store;
}

function closingLedger(ledger: Ledger, closed: (outcome: LastOutcome) => void, seen: (event: LedgerEvent) => void): Ledger {
  return Object.assign(Object.create(ledger) as Ledger, {
    appendEvent(event: LedgerEvent): void {
      ledger.appendEvent(event);
      const outcome = closingOutcome(event);
      if (outcome) closed(outcome);
      try {
        seen(event);
      } catch {
        // run-state@1's moments never stop a run's step
      }
    },
  });
}
