/**
 * The default harness's model check after the start (at a reload, after a failed one, before work on an idle harness):
 * agent-harness@1's `health` and `models` through agentd's reloader (`checkModels`). Its service starts on its first
 * use and ends itself when idle, so an idle one is not started to check its models: the check waits for the harness's
 * first use (`modelsBeforeWork`), and the status says its models are unchecked meanwhile.
 */
import { modelStrings } from "../config.js";
import { modelProblemStatus, type ModelCheck } from "../modelcheck.js";
import { MODELS_DEFERRED } from "../modelstart.js";
import { errorMessage, redact } from "../util.js";
import { secrets } from "./context.js";
import type { Deps } from "./deps.js";
import { recordServerInstance } from "./instances.js";
import { runsOnTheServer } from "./restartowed.js";

/**
 * Usable models, or the model problem; a server that does not answer is asked again next tick (new runs wait). An idle
 * harness (systemd's word: its service starts on use) is not started for it unless `wake`: its check is deferred to
 * its first use (`modelsBeforeWork`), and the status says the models are unchecked meanwhile.
 */
export async function checkModelsAgain(d: Deps, options: { wake?: boolean } = {}): Promise<void> {
  const reloader = d.reloader;
  if (!reloader) return;
  if (options.wake !== true && reloader.awake !== undefined && !(await reloader.awake())) {
    if (!d.reload.checkDeferred) d.log({ level: "info", msg: MODELS_DEFERRED });
    d.reload.checkDeferred = true;
    d.reload.checkOwed = false;
    return;
  }
  let check: ModelCheck;
  try {
    check = await reloader.checkModels(d.config);
  } catch (error) {
    if (!d.reload.checkOwed) {
      d.log({
        level: "warn",
        msg: "the harness server did not answer the model check: new runs wait, and it is asked again each tick",
        error: redact(errorMessage(error), secrets(d)),
      });
    }
    d.reload.checkOwed = true;
    return;
  }
  d.reload.checkOwed = false;
  d.reload.checkDeferred = false;
  d.models = check.models;
  d.modelProblem = check.problem;
  d.modelsUnpriced = check.unpriced;
  d.server.version = check.server.version;
  d.server.pid = check.server.pid;
  d.harness.instance = check.server.instance;
  // With no session on the default harness a new instance is no restart under a run (the poll wakes those): it is
  // recorded now.
  const own = d.defaultHarness ?? "";
  if (runsOnTheServer(d, own) === 0 && d.steps.size === 0 && (d.state.data.server_instances[own] ?? "") !== check.server.instance) {
    recordServerInstance(d, own, check.server.instance);
    d.state.save();
  }
  if (check.problem) {
    d.log({ level: "warn", msg: "the box cannot start model work", problem: redact(modelProblemStatus(check.problem), secrets(d)) });
  } else if (check.models) {
    d.log({ level: "info", msg: "the harness server checked the models", version: check.server.version, pid: check.server.pid, models: modelStrings(check.models) });
  }
}

/**
 * Before work on harness `id` that needs its models (a new run, a waiting run's start, a run found at the start): the
 * default's deferred check, which starts its service. False: the harness did not answer (the work waits; new runs wait
 * on `checkOwed` as after a reload).
 */
export async function modelsBeforeWork(d: Deps, id: string): Promise<boolean> {
  if (id !== (d.defaultHarness ?? "") || !d.reload.checkDeferred) return true;
  await checkModelsAgain(d, { wake: true });
  return !d.reload.checkDeferred;
}
