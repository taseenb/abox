/** agentd's loop: reconcile, seed the trees, then tick: poll runs, discover, read mentions, heartbeat. */
import { mkdirSync } from "node:fs";

import { seedWorkspace } from "../run/build.js";
import { sleep } from "../util.js";
import { waitingFor } from "./bound.js";
import { accessFor } from "./context.js";
import { checkContexts } from "./contexts.js";
import type { Deps } from "./deps.js";
import { discover, discoverMentions, orderedRepos } from "./discover.js";
import { flushDue } from "./inbox.js";
import { drainInterpreted, interpretArrived, settleInterpreted } from "./interpret.js";
import { Pumps } from "./pump.js";
import { FAST_MS, owesAsk } from "./polling.js";
import { pollRun } from "./poll.js";
import { checkServerInstances } from "./instances.js";
import { startup } from "./recovery.js";
import { passControl, viewsOf } from "./controlsock.js";
import { heartbeat, writePausedStatus } from "./status.js";
import { reload } from "./reload.js";
import { checkModelsAgain } from "./modelsowed.js";
import { refusedText, seedFailed } from "./refused.js";
import { askOwedPushes } from "./pushwait.js";
import { reconsiderWaiting } from "./resume.js";
import { signalIdle } from "./restartowed.js";
import { harnessOfRun } from "./harnesses.js";
import { serveRunState } from "./runstate.js";
import { pumpExplorers } from "./explore.js";
import { pollExplorers } from "./explore-run.js";
// agentd serves run-state@1 from its start (agentd.ts imports it here)
export { serveFromStart } from "./runstate.js";

/** How often a wait on standby looks whether standby ended, while a skip owes its sources an ask. */
const OWED_LOOK_MS = 1_000;

export interface Daemon {
  run(options?: { once?: boolean }): Promise<void>;
  stop(): void;
  /** SIGHUP: agentd reads its inputs again at the start of the next tick, which it starts at once (`reload.ts`). */
  reload(): void;
}

function signal(): { promise: Promise<"reload">; fire: () => void } {
  let fire = (): void => {};
  const promise = new Promise<"reload">((resolve) => {
    fire = () => resolve("reload");
  });
  return { promise, fire };
}

export function startDaemon(d: Deps): Daemon {
  mkdirSync(d.paths.reposRoot, { recursive: true, mode: 0o700 });
  let tick = 0;
  let stopping = false;
  /** The repositories seeded or tried once: one a reload adds is seeded at the next tick. */
  const seeded = new Set<string>();
  let reconciled = false;
  let reloadAsked = false;
  /** The last tick found the box on standby. */
  let standbyTick = false;
  let hangup = signal();
  /** The sources that push, each read by its own pump (`pump.ts`; not in a one-tick run). */
  const pumps = new Pumps(d);

  /** A reload asked for runs before anything else in the tick; else the model check a reload still owes. */
  async function reloadIfAsked(): Promise<void> {
    if (!reloadAsked) {
      if (d.reload.checkOwed) await checkModelsAgain(d);
      return;
    }
    reloadAsked = false;
    hangup = signal();
    await reload(d);
  }

  /** Not while paused (reconciliation can wake a session) nor while it waits for its repo host. */
  async function reconcile(): Promise<void> {
    if (reconciled || d.isPaused() || waitingFor(d) !== null) return;
    reconciled = true;
    await startup(d);
  }

  async function seedWorkspaces(): Promise<void> {
    if (d.isPaused() || waitingFor(d) !== null) return;
    for (const repo of d.config.repos) {
      if (!repo.enabled || seeded.has(repo.slug)) continue;
      seeded.add(repo.slug);
      d.watchdog.mark(`seeding ${repo.slug}`);
      if (refusedText(d, repo.slug) !== null) continue;
      try {
        const made = await seedWorkspace({
          git: d.git.forRepo(repo.slug),
          access: accessFor(d, repo.slug),
          repo,
          log: d.log,
        });
        if (made) d.log({ level: "info", msg: "workspace seeded", repo: repo.slug });
      } catch (error) {
        d.log(seedFailed(d, repo.slug, error));
      }
    }
  }

  /**
   * With one slot the step the tick started is awaited and mentions are read meanwhile, so a `/abox stop` aborts a
   * run's tests.
   */
  async function stepsReadingMentions(): Promise<void> {
    const interval = d.tuning.tickMs * d.tuning.discoveryEveryTicks;
    // it wakes at the fastest polling rate (polling.ts) and asks every repository at the discovery's cadence
    const wake = Math.min(interval, Math.max(d.tuning.tickMs, FAST_MS));
    const every = Math.max(1, Math.round(interval / wake));
    let woke = 0;
    while (d.steps.size > 0) {
      d.watchdog.mark("waiting for a run's step");
      const ended = await Promise.race([d.steps.drain().then(() => true), sleep(wake).then(() => false), hangup.promise, pumps.arrived(), d.control.arrived(), ...interpreted()]);
      if (ended === "reload") {
        // the step goes on; the reload is not left waiting for it
        await reloadIfAsked();
        continue;
      }
      if (ended === "pushed") {
        // a pushed `/abox stop` reaches the run's step as a polled one does
        await pumps.pass();
        continue;
      }
      if (ended === "interpreted") {
        // a steer the interpreter read reaches the run's step as a pushed one does
        d.watchdog.at("passing interpreted messages beside a run's step");
        await settleInterpreted(d);
        continue;
      }
      if (ended === "control") {
        // so does a stop from the control socket (a retry waits for the tick)
        d.watchdog.at("passing control requests beside a run's step");
        await passControl(d, "step");
        continue;
      }
      if (ended || d.steps.size === 0) return;
      if (stopping || d.isPaused() || d.store.list().length === 0) continue;
      // an interpreter's call refused `unavailable` is asked again at its time, a long step's wait included
      if (interpreted().length > 0) {
        d.watchdog.at("asking the interpreter again beside a run's step");
        await settleInterpreted(d);
      }
      // an answer never waits for a build's tests
      d.watchdog.at("polling the explorers beside a run's step");
      await pollExplorers(d);
      await pumpExplorers(d);
      woke += 1;
      const all = woke % every === 0;
      if ((await discoverMentions(d, orderedRepos(d), all)) || all) d.backoff.hostAnswered();
    }
  }

  /** The interpreter's settled call, raced only while its results can be taken (not paused, not waiting). */
  const interpreted = (): Array<Promise<"interpreted">> => (d.isPaused() || waitingFor(d) !== null ? [] : [interpretArrived(d)]);

  /**
   * The wait between ticks: a pushed page, a control request or the interpreter's result is passed as it comes, then
   * the wait goes on; a reload ends it. After a tick on standby, with a skip's asks owed, it looks at standby every
   * `OWED_LOOK_MS` and ends with it, so the tick asks them from the skip's moment (`standby off --skip`).
   */
  async function betweenTicks(): Promise<void> {
    const end = Date.now() + d.tuning.tickMs;
    for (let left = d.tuning.tickMs; left > 0 && !stopping; left = end - Date.now()) {
      const owed = standbyTick && owesAsk(d);
      if (owed && !d.isPaused()) return;
      const nap = owed ? Math.min(left, OWED_LOOK_MS) : left;
      const woke = await Promise.race([sleep(nap).then(() => "slept" as const), hangup.promise, pumps.arrived(), d.control.arrived(), ...interpreted()]);
      if (woke === "control") await passControl(d, d.isPaused() ? "paused" : waitingFor(d) !== null ? "waiting" : "all");
      else if (woke === "interpreted") {
        if (interpreted().length > 0) await settleInterpreted(d);
      } else if (woke === "slept" && owed) continue;
      else if (woke !== "pushed") return;
      else await pumps.pass();
    }
  }

  /** Between the discovery's passes: only the repositories an engaged thread makes due sooner (polling.ts). */
  async function discoverDue(): Promise<void> {
    if (d.bound().sources.length === 0 || d.backoff.rateLimitActive()) return;
    if (await discoverMentions(d, orderedRepos(d), false)) d.backoff.hostAnswered();
  }

  /** A paused tick: the control requests a paused agentd takes, its status; nothing claimed, polled or read. */
  async function pausedTick(): Promise<void> {
    standbyTick = true;
    await passControl(d, "paused");
    writePausedStatus(d);
    tick += 1;
  }

  /** With more slots the steps run off the tick; `once` awaits them before discovery, so a tick is deterministic. */
  async function tickRun(once: boolean): Promise<void> {
    d.watchdog.mark(`tick ${tick}`);
    // paused or not: abox waits for the reload's status line
    await reloadIfAsked();
    // Pause can be requested after startup: stop claiming and polling, but keep the daemon alive.
    if (d.isPaused()) return pausedTick();
    standbyTick = false;
    // No repo host bound: nothing is discovered, polled or started; requests are answered that agentd waits.
    if (waitingFor(d) !== null) {
      await passControl(d, "waiting");
      await heartbeat(d);
      tick += 1;
      return;
    }
    d.watchdog.at("reconciling");
    await reconcile();
    d.watchdog.at("passing control requests");
    await passControl(d, "all");
    await seedWorkspaces();
    d.trails.pruneTrailsIfDue();
    d.watchdog.at("writing the heartbeat");
    await heartbeat(d);
    // the health just read says which sources push
    if (!once) pumps.sync();
    const due = tick % d.tuning.discoveryEveryTicks === 0;
    const parallel = d.store.slots > 1;
    const hadRuns = d.store.list().length > 0;
    const polled = d.store.list().filter((run) => !d.steps.has(run.run_id));
    if (polled.length > 0) {
      // one read of every polled run's thread per source, their changes at the discovery cadence (`contexts.ts`)
      d.watchdog.at("checking the runs' contexts");
      const contexts = await checkContexts(d, polled, due, "run context check");
      d.watchdog.at("reading the server's pid");
      const restarted = await checkServerInstances(d, polled);
      for (const run of polled) {
        d.watchdog.mark(`polling ${run.run_id}`);
        if (d.store.get(run.run_id) && !d.steps.has(run.run_id)) await pollRun(d, run, restarted.has(harnessOfRun(d, run)), contexts.get(run.run_id));
      }
    } else {
      // nothing polled, nothing asked: what the next check takes for a restart (instances.ts)
      await checkServerInstances(d, polled);
    }
    // the explorers after the runs: their poll, then each free repository's next question
    d.watchdog.at("polling the explorers");
    await pollExplorers(d);
    await pumpExplorers(d);
    d.watchdog.at("reconsidering waiting runs");
    await reconsiderWaiting(d, due);
    if (due) await askOwedPushes(d);
    if (once) await d.steps.drain();
    else if (!parallel) await stepsReadingMentions();
    // standby switched on meanwhile (a step that began before it ended on it): the tick stops as a paused one, so
    // nothing is read, passed, interpreted or flushed and no cursor moves (a skip skips the whole span)
    if (d.isPaused()) return pausedTick();
    d.watchdog.at("discovering");
    if (parallel || !hadRuns) {
      if (due) await discover(d);
      else await discoverDue();
    } else if (d.store.list().length > 0) {
      // the whole pass at the cadence, as with more slots: a review task's change merged or closed, or its thread
      // closed, is seen while another task's long run holds the one slot
      if (!due) await discoverDue();
      else await discover(d);
    }
    // the pages the pumps read meanwhile (pump.ts): only the loop passes them
    await pumps.pass();
    // the interpreter's results, then the plain messages whose batch is due
    d.watchdog.at("passing plain messages");
    await settleInterpreted(d);
    await flushDue(d);
    // a `--once` tick has no next tick: the batches it sent are read now
    if (once) await drainInterpreted(d);
    // not while paused (the paused tick returns above): its runs wait for the resume
    signalIdle(d);
    tick += 1;
  }

  return {
    stop: () => {
      stopping = true;
    },
    reload: () => {
      reloadAsked = true;
      hangup.fire();
    },
    run: async (options = {}) => {
      // one tick awaits its steps whole: no watchdog
      if (options.once) d.watchdog.stop();
      d.watchdog.mark("starting");
      // run-state@1 from the daemon's facts (taken over from agentd's start, else on the socket systemd handed; none:
      // not served); one tick serves nothing
      const runState = options.once ? null : await serveRunState(d);
      // the control socket's reads from the daemon's own facts from now on
      if (d.controlServer) d.controlServer.views = viewsOf(() => ({ state: d.state.data, runs: d.store.list() }), d.paths.stateDir);
      await reconcile();
      await seedWorkspaces();
      if (options.once) {
        await tickRun(true);
        await d.steps.drain();
        return;
      }
      while (!stopping) {
        await tickRun(false);
        if (stopping) break;
        d.watchdog.mark("between ticks");
        await betweenTicks();
      }
      pumps.stop();
      d.watchdog.stop();
      await runState?.close();
      await d.controlServer?.close();
      // the unit's stop: steps in flight end (up to TimeoutStopSec); one cut short is recovered at the next start
      if (d.steps.size > 0) d.log({ level: "info", msg: "waiting for the runs' steps in flight", steps: d.steps.size });
      await d.steps.drain();
    },
  };
}
