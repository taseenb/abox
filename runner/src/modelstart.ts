/**
 * agentd's model check at its start: the default harness's health and its word on the configured models,
 * said in the log, or nothing while its service is idle. A harness's service starts on its first use and ends itself
 * when idle, so agentd asks systemd (`unitstate.ts`), never the harness, whether it runs; an idle one is checked at its
 * first run (daemon/reload.ts `modelsBeforeWork`), and the status says its models are unchecked meanwhile.
 */
import { configuredModel, modelString, type AgentdConfig } from "./config.js";
import type { HarnessClient } from "./contracts.js";
import { checkModels, modelProblemStatus, type ModelCheck } from "./modelcheck.js";
import { unitAwake } from "./unitstate.js";
import { redact } from "./util.js";

/** agentd's log line when its harness is idle at the start or at a reload (its models are checked at its first run). */
export const MODELS_DEFERRED = "the harness is idle (it starts on use): its models are checked at its first run";

interface StartCheck extends ModelCheck {
  /** The harness was idle: nothing was asked (`server` unknown, `models` and `problem` null). */
  deferred: boolean;
}

export async function startModelCheck(
  harness: Pick<HarnessClient, "health" | "models">,
  config: AgentdConfig,
  options: { unit: string; url: string; secrets: readonly string[]; log: (event: Record<string, unknown>) => void; awake?: (unit: string) => Promise<boolean> },
): Promise<StartCheck> {
  const { log } = options;
  if (!(await (options.awake ?? unitAwake)(options.unit))) {
    log({ level: "info", msg: MODELS_DEFERRED, unit: options.unit });
    return { server: { version: "unknown", pid: 0, instance: "" }, models: null, problem: null, unpriced: false, deferred: true };
  }
  // A box with no usable model stays up (static reply to a mention); only a down or wrong-version server is fatal.
  const check = await checkModels(harness, config);
  if (check.problem) {
    log({ level: "warn", msg: "the box cannot start model work", problem: redact(modelProblemStatus(check.problem), options.secrets) });
  }
  const expected = configuredModel(config);
  log({
    level: "info",
    msg: "harness server ready",
    url: options.url,
    version: check.server.version,
    pid: check.server.pid,
    model: check.models && expected ? modelString(expected) : null,
  });
  return { ...check, deferred: false };
}
