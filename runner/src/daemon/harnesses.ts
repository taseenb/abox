/**
 * A run's harness: a run records the harness it started on (`ActiveRun.harness`, the default then); a record with none
 * is the default's (the default changes only through agentd's restart, owed until the runs end). What agentd does to a
 * run in flight goes to that harness's client.
 */
import { optionsOf } from "../config-harnesses.js";
import { resolveRoleModels, type RoleModels } from "../config.js";
import type { AgentRuntime } from "../contracts.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import type { Deps } from "./deps.js";

/** The run's harness id: its record's, else the default's ("" when the default is unnamed). */
export function harnessOfRun(d: Pick<Deps, "defaultHarness">, run: Pick<ActiveRun, "harness">): string {
  return run.harness ?? d.defaultHarness ?? "";
}

/** The client of the run's harness: the default's own, or another installed harness's by its id. */
export function runtimeFor(d: Pick<Deps, "runtime" | "runtimeOf" | "defaultHarness">, run: Pick<ActiveRun, "harness">): AgentRuntime {
  const id = harnessOfRun(d, run);
  return id === (d.defaultHarness ?? "") || !d.runtimeOf ? d.runtime : d.runtimeOf(id);
}

/** status.json's word on the run's harness (`RunStatus.harness`): none while the default is unnamed. */
export function harnessStatus(d: Pick<Deps, "defaultHarness">, run: Pick<ActiveRun, "harness">): { harness?: string } {
  const id = harnessOfRun(d, run);
  return id === "" ? {} : { harness: id };
}

/**
 * A new run's harness: the one its work chose (`RunTrigger.harness`: daemon/runharness.ts), else the default's id (none
 * while it is unnamed), and whether its models are priced now (another harness's: its check at admission).
 */
export function startedOn(
  d: Pick<Deps, "defaultHarness" | "modelsUnpriced"> & Partial<Pick<Deps, "harnessChecks">>,
  trigger?: Pick<RunTrigger, "harness">,
): Pick<ActiveRun, "harness" | "models_unpriced"> {
  const id = trigger?.harness ?? d.defaultHarness ?? "";
  const unpriced = id === (d.defaultHarness ?? "") ? d.modelsUnpriced === true : d.harnessChecks?.get(id)?.unpriced === true;
  return { ...(id !== "" ? { harness: id } : {}), ...(unpriced ? { models_unpriced: true } : {}) };
}

/**
 * Harness `id`'s models for a run: the default's checked ones, another's from its options (checked when its work was
 * admitted); null when it has none (no model work starts).
 */
export function harnessModels(d: Pick<Deps, "defaultHarness" | "models" | "config">, id: string): RoleModels | null {
  if (id === (d.defaultHarness ?? "")) return d.models;
  const options = optionsOf(d.config, d.defaultHarness ?? "", id);
  return options?.model ? resolveRoleModels(options) : null;
}
