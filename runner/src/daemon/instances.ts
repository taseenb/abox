/**
 * Each harness's instance its runs are on (`state.server_instances`, written here only). A harness restart orphans an
 * in-flight turn: a new `instance` of a harness the polled runs are on wakes each of its runs' sessions once (poll.ts
 * wakes only a turn not complete).
 *
 * A harness's service starts on its first use and ends itself when idle, so only a harness a run holds a session on is
 * asked (never one whose runs all wait: a waiting run holds none), and a new instance is a restart only when the check
 * before asked it too. Otherwise the harness may have ended idle and started again with no run on it: the instance is
 * recorded, said at `info`, and no session is woken.
 */
import type { ActiveRun } from "../state.js";
import { errorMessage } from "../util.js";
import type { Deps } from "./deps.js";
import { harnessOfRun, runtimeFor } from "./harnesses.js";
import { noteSteerOf } from "./steerqueue.js";

/** Harness `id`'s instance its runs are on now. */
export function recordServerInstance(d: Deps, id: string, instance: string): void {
  d.state.data.server_instances[id] = instance;
}

/** The status' process id: the harness's instance when it is one (a PID), else 0. */
function pidOf(instance: string): number {
  return /^[1-9][0-9]*$/.test(instance) ? Number(instance) : 0;
}

/** The harnesses the runs hold a session on: those of the runs not waiting (`runs`: the store's by default). */
export function heldHarnesses(d: Deps, runs: readonly ActiveRun[] = d.store.list()): Set<string> {
  return new Set(runs.filter((run) => run.phase !== "waiting" && run.push === undefined).map((run) => harnessOfRun(d, run)));
}

/**
 * The polled runs' harnesses' instances, asked once a tick (each harness a polled run holds a session on). Gives the
 * harnesses that restarted under a run. A harness asked last time and now only by runs inside a step (not polled) is
 * still taken as asked: a restart during the step is one under its run.
 */
export async function checkServerInstances(d: Deps, polled: readonly ActiveRun[]): Promise<Set<string>> {
  const own = d.defaultHarness ?? "";
  const changed = new Set<string>();
  const before = d.instances.checked;
  const asked = heldHarnesses(d, polled);
  const inSteps = heldHarnesses(d, d.store.list().filter((run) => d.steps.has(run.run_id)));
  d.instances.checked = new Set([...asked, ...[...before].filter((id) => inSteps.has(id))]);
  for (const id of asked) {
    const previous = d.state.data.server_instances[id] ?? "";
    try {
      const health = await runtimeFor(d, { harness: id }).health();
      noteSteerOf(d, id, health);
      if (health.instance === previous) continue;
      recordServerInstance(d, id, health.instance);
      if (id === own) d.server.pid = pidOf(health.instance);
      d.state.save();
      const named = id === own ? {} : { harness: id };
      if (!before.has(id)) {
        d.log({ level: "info", msg: "server pid recorded", ...named, previous_instance: previous, instance: health.instance });
        continue;
      }
      d.log({
        level: "warn",
        msg: "server restarted while a run was active",
        ...named,
        previous_instance: previous,
        instance: health.instance,
        session_ids: d.store.list().filter((run) => harnessOfRun(d, run) === id).map((run) => run.session_id),
      });
      changed.add(id);
    } catch (error) {
      d.log({ level: "warn", msg: "could not read the server PID", ...(id === own ? {} : { harness: id }), error: errorMessage(error) });
    }
  }
  return changed;
}
