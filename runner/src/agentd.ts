#!/usr/bin/env tsx
import { existsSync, mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { parseArgs } from "node:util";

import { envOptions, type EnvOptions } from "./agentd-env.js";
import { dayCapReached, spendOn, utcDay } from "./budgets.js";
import {
  configuredModel,
  loadConfig,
  modelString,
  modelStrings,
  readProviderEnvFile,
  resolveRoleModels,
  type AgentdConfig,
  type RoleModels,
} from "./config.js";
import { isHostError, type CommitAuthor, type HarnessClient, type TriggerSource, type HostHealth, type RepoHost, type SourceHealth, type ThreadContext } from "./contracts.js";
import { httpTriggerSource, httpHarness, httpRepoHost } from "./contracts-http.js";
import { Git, localTestRemote } from "./git.js";
import { Ledger } from "./ledger.js";
import { checkModels, modelProblemStatus, type ModelCheck, type ModelProblem } from "./modelcheck.js";
import { startModelCheck } from "./modelstart.js";
import { unitAwake } from "./unitstate.js";
import { NO_HARNESS, agentdProviders, awaitHarness, defaultHarness, harnessSocket, harnessUrl, type AgentdProviders } from "./providers.js";
import { harnessClients } from "./harness-clients.js";
import { installedHarnessesOf } from "./config-harnesses.js";
import { harnessStatus } from "./daemon/harnesses.js";
import { readReload, type ReloadPaths } from "./reloadinputs.js";
import { agentsOf, runTimes, StateStore, writeStatus, type ReloadStatus, type RunStatus, type StatusDoc } from "./state.js";
import { TrailWriter } from "./run/trail.js";
import { promptDir, promptOverride, promptOverrideDir } from "./run/prompts.js";
import { RepoValues, repoCommandEnv } from "./repoenv.js";
import { SHARED_DIR_MODE, share } from "./shared.js";
import { errorMessage, nowIso, readProviderKeys, redact, sanitizeProcessEnv, setScrubbedEnv, sleep } from "./util.js";
import { WorkspaceClient } from "./workspace.js";
import { CREDENTIAL_REJECTED, failureStatus, hostIsAway } from "./daemon/backoff.js";
import { boundOf, boundWarnings, hostSource, providersSay, type Bound } from "./daemon/bound.js";
import { incomingOf, ledgerKeys, threadOf, type Incoming } from "./daemon/items.js";
import { cursorOf } from "./daemon/cursor.js";
import { admit, targetOf } from "./daemon/admit.js";
import { processedKey } from "./daemon/mentions.js";
import { makeTuning, makeDeps, type Deps, type External, type Tuning } from "./daemon/deps.js";
import { HeldSecrets, holding } from "./daemon/held.js";
import { type Daemon, serveFromStart, startDaemon } from "./daemon/loop.js";
import { RELOAD_REFUSED } from "./daemon/reload.js";
import { namedView, serveControl, startViews, type ControlServer } from "./daemon/controlsock.js";
import { readProjectRenames } from "./daemon/renames.js";
import { readRestartOwed } from "./daemon/restartowed.js";
import { RunStore } from "./daemon/runstore.js";
import { verbOf } from "./daemon/control.js";
import { readCapacity, systemHeadroom, unreadableProbes, type BoxCapacity, type CapacityInfo, type Headroom } from "./capacity.js";
import { mergeRestore } from "./restore.js";

/** agentd's process state: what it read from its environment and what it holds while it runs. */
class Agentd {
  readonly env: EnvOptions;
  /** Redacted from log and status lines. */
  readonly secrets: string[] = [];
  /**
   * The credentials the repo host hands git (agentd holds none of its own): kept in `secrets`, out of what agentd
   * posts, until an hour past expiry (no expiry: while agentd runs).
   */
  readonly held: HeldSecrets;
  /** The providers (sockets in /run/abox-svc) by id: listed at start and at each applied reload, held between. */
  providers: AgentdProviders = { host: null, sources: [] };
  /** Each trigger@1 provider's client, by its id, made once: its socket is read at each request (a reload may move it). */
  private readonly sourceClients = new Map<string, TriggerSource>();
  /** Repository env values of 8+ characters join `secrets` while set (re-read on change). */
  private readonly repoValues: RepoValues;
  private readonly plain = new Set<string>();
  /**
   * SIGHUP asks for a reload (daemon/reload.ts), answered at the next tick. Handled first: Node exits on an unhandled
   * SIGHUP, and systemd counts that exit as clean (no restart).
   */
  hangupAsked = false;
  daemon: Daemon | null = null;
  stopping = false;
  /** A reload answered while agentd waits, paused, to start: the paused view reads every file again anyway. */
  pausedReload: ReloadStatus | null = null;
  /** The model check while agentd waits, paused, to start (checkWhilePaused): owed at the start and after a reload. */
  pausedCheck: ModelCheck | null = null;
  pausedCheckOwed = true;
  pausedCheckFailed = false;
  readonly reloadPaths: ReloadPaths;

  constructor(env: EnvOptions) {
    this.env = env;
    this.held = new HeldSecrets(this.secrets);
    this.repoValues = new RepoValues(env.files.repoEnv);
    this.reloadPaths = { config: env.paths.config, capacity: env.files.capacity, providerEnv: env.files.providerEnv };
  }

  hangUp(): void {
    if (this.daemon) this.daemon.reload();
    else this.hangupAsked = true;
  }

  stop(signal: string): void {
    if (this.stopping) return;
    this.stopping = true;
    this.log({ level: "info", msg: "shutting down; the active session is not interrupted", signal });
    this.daemon?.stop();
  }

  readonly log = (event: Record<string, unknown>): void => {
    process.stdout.write(`${redact(JSON.stringify({ ts: nowIso(), ...event }), this.secrets)}\n`);
  };

  readonly boundNow = (): Bound => boundOf(this.providers);

  /** The event sources found, by provider id, held until a reload; a source no longer found has no client. */
  readonly sourcesNow = (): ReadonlyMap<string, TriggerSource> => {
    const found = new Map<string, TriggerSource>();
    for (const { provider } of this.providers.sources) {
      let client = this.sourceClients.get(provider);
      if (!client) {
        client = httpTriggerSource({ name: provider, socket: () => this.providers.sources.find((source) => source.provider === provider)?.socket ?? null });
        this.sourceClients.set(provider, client);
      }
      found.set(provider, client);
    }
    return found;
  };

  /** agent-harness@1 through its provider's socket, found again at each request (its unit may come and go). */
  readonly harness: HarnessClient = httpHarness({ socket: () => harnessSocket() });

  /** repo-host@1 through its provider's socket, which each request reads (a reload may change it); its errors name it. */
  hostNow(): RepoHost {
    return httpRepoHost({ socket: () => this.providers.host?.socket ?? null, provider: () => this.providers.host?.provider ?? null });
  }

  readonly plainValues = (): string[] => {
    const now = this.repoValues.plain();
    const current = new Set(now);
    for (const old of this.plain) {
      if (current.has(old)) continue;
      this.plain.delete(old);
      const index = this.secrets.lastIndexOf(old);
      if (index >= 0) this.secrets.splice(index, 1);
    }
    for (const value of now) {
      if (this.plain.has(value)) continue;
      this.plain.add(value);
      this.secrets.push(value);
    }
    return now;
  };

  writeStatus(view: StatusDoc): void {
    writeStatus(this.env.paths.stateDir, view, this.env.paths.status);
  }

  stateStore(): StateStore {
    return new StateStore(join(this.env.paths.stateDir, "state.json"));
  }
}

/** The commits' author: the repo host's, as its last health said (re-read before each status line). */
function hostAuthor(health: () => HostHealth | null): CommitAuthor {
  return {
    get name(): string {
      return health()?.author.name ?? "abox";
    },
    get email(): string {
      return health()?.author.email ?? "abox@localhost";
    },
  };
}

/** A reload while paused: reads the files, says whether they parse, and writes the digest abox waits for. */
function answerPausedReload(box: Agentd): ReloadStatus {
  const read = readReload(box.reloadPaths);
  const at = nowIso();
  if ("error" in read) {
    const error = redact(read.error, box.secrets);
    box.log({ level: "error", msg: "reload refused: the values in force stay", error, digest: read.digest });
    return { at, digest: read.digest, error: `${RELOAD_REFUSED}: ${error}` };
  }
  box.log({ level: "info", msg: "reloaded", digest: read.digest, paused: true });
  return { at, digest: read.digest };
}

function usage(): string {
  return [
    "usage: agentd [--check] [--once] [--dry-run] [--ignore-pause] [--repo SLUG] [--thread THREAD]",
    "",
    "  (no flags)     run the long-lived daemon",
    "  --check        validate config and prompt files, then exit",
    "  --once         run a single tick (discovery or active polling), then exit",
    "  --dry-run      list the mentions that would be handled and what each would do;",
    "                 make no writes to a source or the repo host, and no state changes",
    "  --ignore-pause run even when the STANDBY file exists",
    "  --repo SLUG    limit a dry run to one configured repository",
    "  --thread THREAD dry run: simulate a bare mention on that thread (its id whole, owner/name#7) instead of polling",
  ].join("\n");
}

/**
 * Read-only: each source's items from the core's cursor, never acknowledged or prepared; no writes, no session, never
 * takes the claim. `--thread` simulates a bare mention in the repo host's source (else the first found).
 */
async function dryRun(
  box: Agentd,
  sources: ReadonlyMap<string, TriggerSource>,
  host: RepoHost,
  config: AgentdConfig,
  repoFilter: string | undefined,
  threadFilter: string | undefined,
): Promise<number> {
  const bound = box.boundNow();
  if (bound.host === null) throw new Error("no repo host is found (repo-host@1): agentd waits for one, and a dry run has nothing to read");
  if (bound.sources.length === 0) throw new Error("no event source is found (trigger@1): a dry run has no work items to read");
  const botLogin = (await host.health()).login;
  const repos = config.repos.filter(
    (repo) => repo.enabled && (!repoFilter || repo.slug === repoFilter),
  );
  if (repoFilter && repos.length === 0) {
    throw new Error(`repository ${repoFilter} is not configured (or is disabled)`);
  }
  if (threadFilter !== undefined && (threadFilter === "" || threadFilter.length > 300 || /[\x00-\x1f\x7f]/.test(threadFilter))) {
    throw new Error(`--thread takes a thread id as its source names it (owner/name#7), got "${threadFilter.slice(0, 80)}"`);
  }
  if (threadFilter !== undefined && repos.length !== 1) {
    throw new Error("--thread needs exactly one repository: add --repo SLUG when several are configured");
  }
  const state = box.stateStore().load();
  const runs = new RunStore({ data: state, save: () => undefined });

  let candidates = 0;
  const describe = async (source: TriggerSource, incoming: Incoming, known?: ThreadContext): Promise<void> => {
    const context = known ?? (await source.context({ thread: incoming.item.thread, comments: false }));
    const canonical = context.thread ?? incoming.item.thread;
    const own = state.threads[`${source.name}:${canonical}`]?.state ?? "idle";
    const runHere = runs.forThread(source.name, canonical) !== null;
    const thread = threadOf(incoming.item, context, own, runHere);
    const verb = verbOf(incoming.reserved, thread.state);
    candidates += 1;
    const startsWork = !runHere && (verb === "start" || verb === "answer" || verb === "retry" || verb === "steer");
    const noModel = startsWork && configuredModel(config) === null;
    const refused = startsWork && dayCapReached(config.limits, state.spend, Date.now()) !== null;
    box.log({
      level: "info",
      msg: noModel
        ? "dry run: would refuse (no model is configured)"
        : refused
          ? "dry run: would refuse (daily budget reached)"
          : `dry run: would ${verb === "start" ? "claim" : verb}`,
      repo: incoming.comment.repo,
      thread: thread.thread,
      title: thread.title,
      state: thread.state,
      subject: thread.subject,
      author: incoming.comment.person.name,
      message: incoming.message.slice(0, 120),
    });
  };

  if (threadFilter !== undefined) {
    const repo = repos[0]?.slug ?? "";
    const source = sources.get(hostSource(bound) ?? bound.sources[0] ?? "");
    const context = source && (await source.context({ thread: threadFilter, comments: false }));
    const thread = context?.thread ?? threadFilter;
    const short = context?.thread_short ?? thread.replace(/[^A-Za-z0-9._-]+/g, "-").slice(0, 60);
    const person = { id: botLogin, name: botLogin };
    const bare = source && incomingOf({ id: `dry-run:${threadFilter}`, source: source.name, thread, thread_short: short, kind: "command", text: "", person, reply_to: context?.reply_to ?? "", repo, at: nowIso() });
    if (source && bare) await describe(source, bare, context);
  } else {
    for (const source of sources.values()) {
      const kept = cursorOf(state, source.name);
      if (!kept) box.log({ level: "info", msg: `dry run: ${source.name} has no mention cursor yet; the first poll starts from now` });
      const page = await source.items({
        ...(kept !== undefined ? { after: kept } : {}),
        wait: 0,
        repos: repos.map((repo) => repo.slug),
        prefix: config.mentions.prefix,
      });
      // an item's source is its provider's id, never the item's own word
      for (const item of page.items.map((found) => ({ ...found, source: source.name }))) {
        // settled (given again at its repository's `since`), a plain message, a new thread: dropped, as the pass does;
        // then the target, the people list, the box's repositories: refused as the pass refuses
        if (state.mentions.processed[processedKey(item)] !== undefined || item.kind !== "command") continue;
        const target = targetOf(config, item);
        const incoming = target !== null && "repo" in target ? incomingOf({ ...item, repo: target.repo }) : null;
        const refused = !incoming
          ? `would ${target === null ? "tell the thread it is not linked to a repository" : "refuse a mention for a project the box does not have"}`
          : admit(config, incoming.item) !== "route" ? "would refuse a mention from a person not on the people list"
            : !config.repos.some((entry) => entry.slug === incoming.item.repo && entry.enabled) ? "would refuse a mention for a repository the box does not have" : null;
        if (refused !== null || !incoming) {
          box.log({ level: "info", msg: `dry run: ${refused}`, repo: incoming?.item.repo, thread: item.thread, author: item.person.name });
          continue;
        }
        await describe(source, incoming);
      }
    }
  }
  for (const entry of state.mentions.pending) {
    if (repoFilter && entry.repo !== repoFilter) continue;
    box.log({
      level: "info",
      msg: "dry run: queued mention",
      repo: entry.repo,
      thread: entry.thread,
      author: entry.author,
      queued_at: entry.queued_at,
    });
  }
  // No status is written: the service's status.json would be replaced.
  box.log({ level: "info", msg: "cycle complete", dry_run: true, repos: repos.length, candidates });
  return 0;
}

function check(box: Agentd): number {
  const config = loadConfig(box.env.paths.config);
  const model = configuredModel(config);
  const prompts = ["triage.md", "build.md", "correct.md", "plan.md", "phase.md"];
  const overrides: string[] = [];
  for (const name of prompts) {
    readFileSync(join(promptDir(), name), "utf8");
    let file: string | undefined;
    try {
      file = promptOverride(name);
      if (file) readFileSync(file, "utf8");
    } catch (error) {
      throw new Error(`the admin's prompt override ${join(promptOverrideDir() ?? "", name)} cannot be read: ${errorMessage(error)}`);
    }
    if (file) overrides.push(`run/${name.replace(/\.md$/, "")}`);
  }
  process.stdout.write(
    `${JSON.stringify(
      {
        ok: true,
        config: box.env.paths.config,
        prompts: promptDir(),
        prompt_overrides: { dir: promptOverrideDir() ?? null, in_force: overrides },
        mention_prefix: config.mentions.prefix,
        limits: {
          max_cost_per_run_usd: config.limits.max_cost_per_run_usd,
          max_cost_per_day_usd: config.limits.max_cost_per_day_usd,
          max_builders_per_run: config.limits.max_builders_per_run,
        },
        capacity: { max_parallel_runs: config.limits.max_parallel_runs, ...readCapacity(box.env.files.capacity) },
        model: model ? modelString(model) : null,
        models: model ? modelStrings(resolveRoleModels(config)) : null,
        repos: config.repos.map((repo) => ({
          slug: repo.slug,
          base: repo.base,
          enabled: repo.enabled,
          setup: repo.setup.length,
          tests: repo.test.length,
          timeout_min: repo.timeout_min,
        })),
      },
      null,
      2,
    )}\n`,
  );
  return 0;
}

/** Paused: the runs in flight, queue, capacity and spend from status.json (no budget check). */
function pausedView(box: Agentd): Partial<StatusDoc> {
  let state;
  try {
    state = box.stateStore().load();
  } catch {
    return { runs: [] };
  }
  const capacity = readCapacity(box.env.files.capacity);
  let limits: AgentdConfig["limits"] | null = null;
  try {
    limits = loadConfig(box.env.paths.config).limits;
  } catch {
  }
  const now = Date.now();
  const inFlight = new RunStore({ data: state, save: () => undefined }).list();
  const runs: RunStatus[] = inFlight.map((run) => ({
    ...ledgerKeys(run), ...(run.project !== undefined ? { project: run.project } : {}), title: run.title, phase: run.phase,
    slot: run.phase === "waiting" ? null : (run.slot ?? 0),
    ...(run.waiting ? { waiting: { reason: run.waiting.reason, since: run.waiting.since, blocker: run.waiting.blocker ?? null } } : {}),
    session_id: run.session_id && run.session_id !== "pending" ? run.session_id : null, ...harnessStatus({ defaultHarness: defaultHarness() }, run), change: run.change,
    ...runTimes(run), cost_usd: run.cost_usd ?? 0,
    cost_unpriced: false, review_rounds: 0, last_review_verdict: null, step: null,
    ...agentsOf((run.cost_prior_sessions ?? []).map((session) => ({ ...session, state: "done" as const }))),
  }));
  const runCap = limits?.max_cost_per_run_usd ?? 0;
  return {
    runs,
    queue: state.mentions.pending.map((entry) => ({ source: entry.source, thread: entry.thread, repo: entry.repo, queued_at: entry.queued_at })),
    queue_len: state.mentions.pending.length,
    capacity: {
      slots: capacity.slots, computed: capacity.computed, limited_by: capacity.limited_by, override: capacity.override,
      ...(capacity.problem ? { problem: capacity.problem } : {}), headroom_refusal: null,
    },
    spend_today_usd: spendOn(state.spend, now),
    spend_day: utcDay(now),
    ...(limits
      ? {
          budget_run_usd: runCap,
          budget_day_usd: limits.max_cost_per_day_usd,
          reserved_usd: runCap > 0 ? inFlight.reduce((sum, run) => sum + Math.max(0, runCap - (run.cost_usd ?? 0)), 0) : 0,
        }
      : {}),
  };
}

/**
 * The kill file is polled each tick while the daemon stays alive: a clean exit would stop systemd's on-failure restart
 * and `abox resume` would never reach the agent. False: agentd ends here (`--once`, or a stop).
 */
async function waitWhilePaused(box: Agentd, options: { once: boolean; dryRun: boolean; tickMs: number; control: ControlServer | null }): Promise<boolean> {
  const { paused } = box.env.files;
  // a stop, a status or a skip from the control socket starts the daemon, still paused, to act on it; the rest are refused
  const stopWaits = (): boolean => !options.dryRun && options.control !== null && options.control.inbox.takenWhilePaused(namedView);
  const writePaused = (): void => {
    if (box.hangupAsked) {
      box.hangupAsked = false;
      box.pausedReload = answerPausedReload(box);
      box.pausedCheckOwed = true;
    }
    const check = box.pausedCheck;
    box.writeStatus({
      state: "paused",
      heartbeat: nowIso(),
      server: { url: harnessUrl(), version: check?.server.version ?? "unknown", pid: check?.server.pid ?? 0 },
      ...pausedView(box),
      ...providersSay(),
      ...(check ? { ...(check.models ? { models: modelStrings(check.models) } : {}), model_problem: check.problem ? modelProblemStatus(check.problem) : null } : {}),
      ...(box.pausedReload ? { reload: box.pausedReload } : {}),
    });
  };
  // the status line first (abox waits for a reload's), then the check owed, said in a second line
  const checkPaused = async (): Promise<void> => {
    if (box.pausedCheckOwed && !options.dryRun && !box.stopping && (await checkWhilePaused(box))) writePaused();
  };
  if (!stopWaits()) {
    writePaused();
    box.log({ level: "info", msg: "paused", file: paused });
    await checkPaused();
    if (options.once) return false;
    while (!box.stopping && existsSync(paused) && !stopWaits()) {
      await Promise.race([sleep(options.tickMs), ...(options.control ? [options.control.inbox.arrived()] : [])]);
      if (box.stopping) break;
      writePaused();
      await checkPaused();
    }
    if (box.stopping) return false;
  }
  if (existsSync(paused)) box.log({ level: "info", msg: "an admin stop waits: starting, still paused, to act on it", file: paused });
  else box.log({ level: "info", msg: "resumed", file: paused });
  return true;
}

/**
 * The model check while agentd waits, paused, to start, as the started daemon's at its start and at each reload
 * (daemon/reload.ts): the harness's health and its word on the configured models, from its catalog (no model turn: it
 * spends nothing), so status shows the server and the models. True once checked; a harness that does not answer is asked
 * again at the next tick (said once), a configuration that does not load keeps the last check (the reload's line says
 * why).
 */
async function checkWhilePaused(box: Agentd): Promise<boolean> {
  let config: AgentdConfig;
  try {
    config = loadConfig(box.env.paths.config);
  } catch {
    box.pausedCheckOwed = false;
    return false;
  }
  // an idle harness is not started for it (it starts on use): systemd is asked again each tick
  if (!(await unitAwake(box.env.harnessUnit))) return false;
  try {
    box.pausedCheck = await checkModels(box.harness, config);
  } catch (error) {
    if (!box.pausedCheckFailed) {
      box.log({ level: "warn", msg: "the harness server did not answer the model check while paused: it is asked again each tick", error: redact(errorMessage(error), box.secrets) });
    }
    box.pausedCheckFailed = true;
    return false;
  }
  box.pausedCheckOwed = false;
  box.pausedCheckFailed = false;
  return true;
}

/** Waits for the repo host's first health (who it acts as; daemon/bound.ts). "stopped": a stop ended the wait. */
async function hostHealthAtStart(
  box: Agentd,
  host: RepoHost,
  bound: Bound,
  server: { version: string; pid: number },
  authBackoffMs: number,
): Promise<HostHealth | null | "stopped"> {
  try {
    return bound.host !== null ? await host.health() : null;
  } catch (error) {
    // A rejected credential, or a host that is away: the unit restarts a failed daemon after 5 s with no start limit, so
    // exiting at once would retry a rejected token for ever. Wait out the back-off, then fail.
    const rejected = isHostError(error) && error.kind === "auth";
    if (rejected || hostIsAway(error)) {
      box.writeStatus({
        state: "error",
        heartbeat: nowIso(),
        server: { url: harnessUrl(), version: server.version, pid: server.pid },
        ...failureStatus(error, rejected ? CREDENTIAL_REJECTED : redact(errorMessage(error), box.secrets)),
      });
      box.log({
        level: "error",
        msg: rejected
          ? "the repo host rejected its credential at startup; waiting before the service restarts"
          : "the repo host does not answer at startup; waiting before the service restarts",
        provider: bound.host,
        retry_after_ms: authBackoffMs,
        error: redact(errorMessage(error), box.secrets),
      });
      const until = performance.now() + authBackoffMs; // monotonic: a wall clock's step does not change the wait
      while (!box.stopping && performance.now() < until) await sleep(Math.max(1, Math.min(250, until - performance.now())));
      if (box.stopping) return "stopped";
    }
    throw error;
  }
}

/**
 * The core names each pass's repositories (round-robin) and the mention prefix, and keeps each source's cursor
 * (state.json): a source keeps nothing.
 */
async function sourceHealthAtStart(box: Agentd, hostFound: boolean): Promise<Record<string, SourceHealth>> {
  const health: Record<string, SourceHealth> = {};
  for (const [name, source] of hostFound ? box.sourcesNow() : []) {
    try {
      health[name] = await source.health();
    } catch (error) {
      box.log({ level: "warn", msg: "an event source did not say who it acts as at startup; it is asked again", provider: name, error: redact(errorMessage(error), box.secrets) });
    }
  }
  return health;
}

/** The box's capacity, and the live headroom check when it is known. */
function capacityAtStart(box: Agentd): { info: CapacityInfo; headroom: Headroom | null } {
  const { files, paths, headroom: need } = box.env;
  const info = readCapacity(files.capacity);
  if (info.problem) box.log({ level: "warn", msg: "running one job at a time: the box's capacity is unknown", reason: info.problem });
  else box.log({ level: "info", msg: "capacity", slots: info.slots, computed: info.computed, limited_by: info.limited_by, override: info.override });
  // Under its unit the agents' workspace is out of sight: agentd's repositories directory stands in.
  const headroom = info.problem ? null : systemHeadroom(files.meminfo, [paths.workspace, paths.repos], need);
  const unreadable = headroom ? unreadableProbes(headroom) : [];
  if (unreadable.length > 0) {
    box.log({ level: "warn", msg: "the live headroom check cannot read every figure; those are not checked", unreadable, meminfo: files.meminfo, disk: [paths.workspace, paths.repos] });
  }
  return { info, headroom };
}

function externalOf(
  box: Agentd,
  given: {
    config: AgentdConfig;
    server: { version: string; pid: number; instance: string };
    models: RoleModels | null;
    modelProblem: ModelProblem | null;
    modelsUnpriced: boolean;
    deferred: boolean;
    modelKeys: string[];
    host: RepoHost;
    git: Git;
    hostHealth: HostHealth | null;
    sourceHealth: Record<string, SourceHealth>;
    capacity: BoxCapacity;
    ignorePause: boolean;
    tuning: Tuning;
  },
): External {
  const { env } = box;
  const { harness } = box;
  const disk = [env.paths.workspace, env.paths.repos];
  return {
    config: given.config,
    paths: {
      stateDir: env.paths.stateDir,
      workspaceRoot: env.paths.workspace,
      reposRoot: env.paths.repos,
      statusPath: env.paths.status,
    },
    sources: box.sourcesNow,
    host: given.host,
    bound: box.boundNow,
    git: given.git,
    runtime: harness,
    defaultHarness: defaultHarness(),
    runtimeOf: harnessClients(defaultHarness(), harness),
    installed: installedHarnessesOf(process.env),
    workspace: new WorkspaceClient(env.paths.workspaceSocket),
    ledger: new Ledger(join(env.paths.stateDir, "runs.jsonl"), box.secrets),
    trailWriter: new TrailWriter({ dir: join(env.paths.stateDir, "trails"), secrets: () => box.secrets, log: box.log }),
    server: { url: harnessUrl(), version: given.server.version, pid: given.server.pid },
    harness: { instance: given.server.instance },
    health: { sources: given.sourceHealth, host: given.hostHealth },
    models: given.models,
    modelProblem: given.modelProblem,
    modelsUnpriced: given.modelsUnpriced,
    modelCheckDeferred: given.deferred,
    modelKeys: given.modelKeys,
    daemonSecrets: [],
    held: box.held,
    values: {
      env: (slug: string) => repoCommandEnv(env.files.repoEnv, env.files.proxyEnv, slug),
      plain: box.plainValues,
    },
    capacity: given.capacity,
    isPaused: given.ignorePause ? () => false : () => existsSync(env.files.paused),
    restartOwed: () => readRestartOwed(env.files.restartOwed, env.harnessUnit),
    projectRenames: () => readProjectRenames(env.files.projectRenames),
    reloader: {
      paths: box.reloadPaths,
      checkModels: (next) => checkModels(harness, next),
      awake: () => unitAwake(env.harnessUnit),
      headroom: () => systemHeadroom(env.files.meminfo, disk, env.headroom),
      hold: (providers) => {
        box.providers = providers;
      },
    },
    reloaded: box.pausedReload,
    log: box.log,
    now: () => Date.now(),
    tuning: given.tuning,
    // the watchdog's (daemon/watchdog.ts): the unit restarts agentd 5 s later
    exit: (code) => process.exit(code),
  };
}

async function main(box: Agentd): Promise<number> {
  // the test remote and the workspace socket are agentd's alone: removed from the children's environment
  delete process.env.ABOX_AGENTD_GIT_REMOTE;
  delete process.env.ABOX_AGENTD_WORKSPACE_SOCKET;
  const { values } = parseArgs({
    options: {
      check: { type: "boolean", default: false },
      once: { type: "boolean", default: false },
      "dry-run": { type: "boolean", default: false },
      "ignore-pause": { type: "boolean", default: false },
      repo: { type: "string" },
      thread: { type: "string" },
      help: { type: "boolean", default: false },
    },
    allowPositionals: false,
  });

  if (values.help) {
    process.stdout.write(`${usage()}\n`);
    return 0;
  }
  const { env, log } = box;
  const remote = env.testRemote === undefined ? undefined : localTestRemote(env.testRemote);
  if (values.check) return check(box);
  if (!values["dry-run"] && (values.repo || values.thread)) {
    throw new Error("--repo and --thread are only supported with --dry-run");
  }

  if (!env.paths.home) throw new Error("HOME is not set; run under the abox agentd unit");
  if (!values["dry-run"]) {
    mergeRestore(env.paths.stateDir, env.paths.repos, log); // before the pause: `abox restore` starts agentd paused
  }
  for (const signal of ["SIGTERM", "SIGINT"]) process.once(signal, () => box.stop(signal));
  const tuning = makeTuning(env.tuning);
  // both read systemd's handed sockets: the first to listen takes the variables from the environment
  const handed = { ...process.env };
  const runState = values.once || values["dry-run"] ? null : await serveFromStart(() => box.stateStore().load(), log, handed);
  const control = values.once || values["dry-run"] ? null : await serveControl(startViews(() => box.stateStore().load(), env.paths.stateDir), log, handed);
  if (!values["ignore-pause"] && existsSync(env.files.paused)) {
    if (!(await waitWhilePaused(box, { once: values.once, dryRun: values["dry-run"], tickMs: tuning.tickMs, control }))) return 0;
  }

  const config = loadConfig(env.paths.config);
  box.providers = agentdProviders();
  const modelKeys = readProviderKeys();
  setScrubbedEnv([...new Set([...config.providerEnv, ...readProviderEnvFile(env.files.providerEnv)])]);
  sanitizeProcessEnv();
  for (const secret of modelKeys) {
    if (secret) box.secrets.push(secret);
  }
  box.plainValues();
  const host = box.hostNow();

  if (values["dry-run"]) {
    return await dryRun(box, box.sourcesNow(), host, config, values.repo, values.thread);
  }

  if (modelKeys.length === 0) log({ level: "warn", msg: "no provider key credential; exact-value redaction is limited" });

  mkdirSync(env.paths.stateDir, { recursive: true, mode: 0o700 });
  share(env.paths.stateDir, SHARED_DIR_MODE); // the web server reads it through the group
  const waiting = { state: "waiting", waiting: "agent-harness@1", server: { url: harnessUrl(), version: "unknown", pid: 0 }, warnings: [NO_HARNESS] };
  if (!(await awaitHarness(() => box.stopping, () => box.writeStatus({ ...waiting, heartbeat: nowIso() }), log, tuning.tickMs))) return 0;
  // its models, or none while its service is idle (modelstart.ts)
  const { server, models, problem: modelProblem, unpriced: modelsUnpriced, deferred } =
    await startModelCheck(box.harness, config, { unit: env.harnessUnit, url: harnessUrl(), secrets: box.secrets, log });

  const bound = box.boundNow();
  const hostHealth = await hostHealthAtStart(box, host, bound, server, tuning.authBackoffMs);
  if (hostHealth === "stopped") return 0;
  if (hostHealth !== null) log({ level: "info", msg: "the repo host authenticated", provider: bound.host, login: hostHealth.login, auth: hostHealth.auth });
  for (const warning of boundWarnings(bound)) log({ level: "warn", msg: warning });
  const sourceHealth = await sourceHealthAtStart(box, hostHealth !== null);
  // git asks the repo host each remote and a per-operation credential; the test remote wins over the host's.
  let deps: Deps | undefined;
  const author = hostAuthor(() => deps?.health.host ?? hostHealth);
  const git = new Git({ host: holding(host, box.held), author, ...(remote ? { testRemote: remote } : {}) });
  const { info, headroom } = capacityAtStart(box);
  deps = makeDeps({ runState, controlServer: control, ...externalOf(box, {
    config, server, models, modelProblem: modelProblem ?? null, modelsUnpriced, deferred, modelKeys, host, git, hostHealth,
    sourceHealth, capacity: { info, headroom, refusal: null }, ignorePause: values["ignore-pause"], tuning,
  }) });
  const daemon = startDaemon(deps);
  box.daemon = daemon;
  if (box.hangupAsked) {
    box.hangupAsked = false;
    daemon.reload();
  }
  await daemon.run({ once: values.once });
  return 0;
}

const box = new Agentd(envOptions(process.env));
process.on("SIGHUP", () => box.hangUp());

main(box)
  .then((code) => process.exit(code))
  .catch((error) => {
    const message = redact(errorMessage(error), box.secrets);
    box.writeStatus({
      state: "error",
      heartbeat: nowIso(),
      server: { url: harnessUrl(), version: "unknown", pid: 0 },
      ...failureStatus(error, message), // the log keeps the host's own words
    });
    box.log({ level: "error", msg: "fatal", error: message });
    process.exit(1);
  });
