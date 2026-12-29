#!/usr/bin/env tsx
/**
 * The harness probe of `sudo abox doctor`: agent-harness@1 on its provider's socket (`/run/abox-svc/agent-harness-1/`,
 * `ABOX_SVC_DIR` another folder), `health`, then `models` with the deployed configuration's models, as agentd checks them
 * (modelcheck.ts). The core holds no harness credential and no harness client of its own. `--no-model-check` asks
 * `health` only. Output is exactly one JSON object, `{"ok":true,"version","pid","instance","model"[,"models"]}` or
 * `{"ok":false,"error",...}`; `problem` only for states the CLI words itself (`modelcheck.ts`).
 */
import { parseArgs } from "node:util";

import { configuredModel, loadConfig, modelString, modelStrings } from "./config.js";
import { httpHarness } from "./contracts-http.js";
import { checkModels, modelProblemStatus } from "./modelcheck.js";
import { harnessSocket, NO_HARNESS } from "./providers.js";
import { errorMessage } from "./util.js";

const CONFIG_PATH = process.env.ABOX_AGENTD_CONFIG ?? "/etc/abox/config.json";

const say = (doc: Record<string, unknown>): void => void process.stdout.write(`${JSON.stringify(doc)}\n`);

async function main(): Promise<number> {
  const { values } = parseArgs({ options: { "no-model-check": { type: "boolean", default: false } }, allowPositionals: false });
  const noModelCheck = values["no-model-check"] === true;
  const config = loadConfig(CONFIG_PATH);
  const expected = configuredModel(config);
  if (!expected && !noModelCheck) {
    say({ ok: false, error: modelProblemStatus({ kind: "no-model" }), problem: "no-model" });
    return 1;
  }
  const socket = harnessSocket();
  if (socket === null) throw new Error(NO_HARNESS);
  const harness = httpHarness({ socket });
  if (noModelCheck) {
    const health = await harness.health();
    if (!health.ready) throw new Error(health.problems.join("; ") || `the harness ${health.harness} is not ready`);
    const pid = /^[1-9][0-9]*$/.test(health.instance) ? Number(health.instance) : 0;
    say({ ok: true, version: health.version, pid, instance: health.instance, model: null });
    return 0;
  }
  const checked = await checkModels(harness, config);
  const { server, models, problem } = checked;
  if (problem !== null || models === null || !expected) {
    const model = expected ? modelString(expected) : "";
    const error = problem?.kind === "unusable" ? problem.detail : problem ? modelProblemStatus(problem) : "no model";
    say({ ok: false, error, problem: problem?.kind ?? "no-model", model, provider: expected?.providerID ?? "" });
    return 1;
  }
  say({ ok: true, version: server.version, pid: server.pid, instance: server.instance,
    model: `${expected.providerID}/${expected.id}`, models: modelStrings(models) });
  return 0;
}

main()
  .then((code) => process.exit(code))
  .catch((error) => {
    say({ ok: false, error: errorMessage(error) });
    process.exit(1);
  });
