import { configuredModel, modelStrings, parseModelRef, resolveRoleModels, type AgentdConfig, type RoleModels } from "./config.js";
import type { HarnessClient } from "./contracts.js";

/**
 * `no-model` (`models.default` unset; valid) and `unusable` (the server cannot use the model: key missing or rejected,
 * or a role's model not enabled). Neither pauses the daemon: a trusted mention gets one static reply with no model
 * output or server message, so it cannot carry a secret or a ping.
 */

export type ModelProblem =
  | { kind: "no-model" }
  /**
   * `detail` never reaches a public thread. `cause: "variant"`: the model does not offer the configured `#variant`; no
   * key fixes that.
   */
  | { kind: "unusable"; model: string; detail: string; cause?: "variant" };

/** The server's answer: usable `models`, or a `problem`; `server`: the harness's version, pid and instance. */
export interface ModelCheck {
  server: { version: string; pid: number; instance: string };
  models: RoleModels | null;
  problem: ModelProblem | null;
  /** The harness cannot give a precise cost for the lead's model (`models`' `unpriced`): its runs are unlimited. */
  unpriced: boolean;
}

/** The command that sets the model; `harness`: another harness's, with `--harness`. */
const setDefault = (harness?: string): string => `\`sudo abox model set ${harness ? `--harness ${harness} ` : ""}default PROVIDER/MODEL\``;
/** A variant may be the default's, the small model's or a role's. */
const setVariant = (harness?: string): string =>
  `\`sudo abox model set ${harness ? `--harness ${harness} ` : ""}default|small PROVIDER/MODEL#VARIANT\` (a role's in \`extensions.${harness ?? "HARNESS"}.models.roles\`)`;

function providerOf(model: string): string {
  const slash = model.indexOf("/");
  return slash > 0 ? model.slice(0, slash) : model;
}

/** `harness`: the run's harness when it is not the default, named in the fix. */
export function modelRefusal(problem: ModelProblem, prefix: string, harness?: string): string {
  if (problem.kind === "no-model") {
    return (
      `No model is configured${harness ? ` for the harness \`${harness}\`` : ""}, so nothing was started. ` +
      `The person who runs abox sets one with ${setDefault(harness)} and adds its API key with \`sudo abox provider login PROVIDER\`. ` +
      `Then comment \`${prefix}\` again.`
    );
  }
  if (problem.cause === "variant") {
    return (
      "The model configuration names a variant its model does not offer, so nothing was started. " +
      `The person who runs abox sees each model's variants with \`abox model show\` and fixes it with ${setVariant(harness)}. ` +
      `Then comment \`${prefix}\` again.`
    );
  }
  const provider = providerOf(problem.model);
  return (
    `The model \`${problem.model}\` cannot be used right now (its API key is missing or was rejected), so nothing was started. ` +
    `The person who runs abox fixes it with \`sudo abox provider login ${provider}\`, or picks another model with ${setDefault(harness)}. ` +
    `Then comment \`${prefix}\` again.`
  );
}

export function modelProblemStatus(problem: ModelProblem): string {
  if (problem.kind === "no-model") {
    return "no model is configured: sudo abox model set default PROVIDER/MODEL";
  }
  if (problem.cause === "variant") {
    return `model ${problem.model} cannot be used (${problem.detail}): abox model show lists each model's variants; sudo abox model set default|small PROVIDER/MODEL#VARIANT (a role's in extensions.HARNESS.models.roles)`;
  }
  return `model ${problem.model} cannot be used (${problem.detail}): sudo abox provider login ${providerOf(problem.model)}`;
}

/**
 * The model check at start and at each reload (agent-harness@1 `health`, then `models`). No or an unusable model is a
 * model problem naming the model that fails (the box stays up and says so); the abox model's problem never is (`abox
 * ask` only, the doctor reports it). A harness not answering or not ready throws, as does a bad reference.
 */
export async function checkModels(harness: Pick<HarnessClient, "health" | "models">, config: AgentdConfig): Promise<ModelCheck> {
  const expected = configuredModel(config);
  const roles = expected ? modelStrings(resolveRoleModels(config)) : null;
  if (expected && config.small_model) parseModelRef(config.small_model);
  if (expected && config.abox_model) parseModelRef(config.abox_model);
  const health = await harness.health();
  if (!health.ready) throw new Error(health.problems.join("; ") || `the harness ${health.harness} is not ready`);
  // the status' process id: the instance when it is one (a server's PID), as daemon/poll.ts `pidOf`
  const pid = /^[1-9][0-9]*$/.test(health.instance) ? Number(health.instance) : 0;
  const server = { version: health.version, pid, instance: health.instance };
  if (!expected || !roles) return { server, models: null, problem: { kind: "no-model" }, unpriced: false };
  const { problems, unpriced: refs } = await harness.models({
    roles: {
      default: config.model,
      ...(config.small_model ? { small: config.small_model } : {}),
      ...(config.abox_model ? { abox: config.abox_model } : {}),
      ...roles,
    },
  });
  // the abox slot answers `abox ask` only, never a run: its problem is the doctor's (`model abox`), not a stop
  const first = problems.find((p) => p.role !== "abox");
  const unpriced = refs?.includes(roles.lead) === true;
  if (first === undefined) return { server, models: resolveRoleModels(config), problem: null, unpriced };
  return { server, models: null, problem: { kind: "unusable", model: first.ref || config.model, detail: first.detail, ...(first.cause === "variant" ? { cause: "variant" } : {}) }, unpriced };
}
