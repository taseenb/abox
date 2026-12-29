/**
 * The run's harness: the task's `harness=` (an installed harness's id or alias, on the command's own line), else its
 * repository's `harness`, else its project's, else the box's default. It is resolved before anything is admitted: one
 * that is not installed, or that has no usable model, is refused (nothing started) with the command that fixes it.
 * Another harness's models are checked on its own server (agent-harness@1 `models`) at each admission; the default's
 * are agentd's own check, made first when it waited for the harness's first use (one that does not answer throws, and
 * the work is asked again). Every role of the run then uses that harness and its models.
 */
import { harnessByWord, optionsOf, type InstalledHarness } from "../config-harnesses.js";
import type { ModelRef, RepoConfig } from "../config.js";
import type { AgentRuntime } from "../contracts.js";
import { checkModels, modelRefusal, type ModelProblem } from "../modelcheck.js";
import { harnessRefusalText } from "../override.js";
import { parseHarness } from "../grammar.js";
import { inlineCode } from "../safetext.js";
import type { ActiveRun, RunTrigger } from "../state.js";
import { projectNamed } from "../units.js";
import type { Deps } from "./deps.js";
import { modelsBeforeWork } from "./modelsowed.js";
import { threadUnitOf } from "./thread-unit.js";
import { ensure, recordOf, type ThreadRef } from "./threads.js";
import { harnessOfRun } from "./harnesses.js";

/** The harness the work runs on: its id ("" for an unnamed default), its client, and its lead's model when it has one. */
export interface ChosenHarness {
  kind: "ok";
  id: string;
  client: AgentRuntime;
  lead?: ModelRef;
}

/** `text`: the thread's reply; `reason`: an admin's retry's answer. */
interface HarnessRefusal {
  kind: "refused";
  text: string;
  reason: string;
}

/** The installed harnesses (ABOX_HARNESSES), the default always among them. */
export function installedHarnesses(d: Pick<Deps, "defaultHarness" | "installed">): InstalledHarness[] {
  const installed = d.installed ?? [];
  const own = d.defaultHarness ?? "";
  return own === "" || installed.some((h) => h.id === own) ? installed : [{ id: own, alias: own }, ...installed];
}

/** The trigger's word on the harness: the chosen one when it is not the default (none otherwise). */
export function triggerHarness(d: Pick<Deps, "defaultHarness">, chosen: ChosenHarness): Pick<RunTrigger, "harness"> {
  return chosen.id !== (d.defaultHarness ?? "") ? { harness: chosen.id } : {};
}

/**
 * The harness for work on `at` (an item of `repo`); `message` is the item's text (null: an admin's retry, which names
 * none). A model problem refuses only a run on the harness that has it.
 */
export async function harnessOfWork(d: Deps, repo: RepoConfig, at: ThreadRef, message: string | null): Promise<ChosenHarness | HarnessRefusal> {
  const prefix = d.config.mentions.prefix;
  const parsed = message === null ? ({ kind: "none" } as const) : parseHarness(message);
  if (parsed.kind === "refused") return { kind: "refused", text: harnessRefusalText(parsed.text, prefix), reason: parsed.text };
  const own = d.defaultHarness ?? "";
  let id: string;
  if (parsed.kind === "set") {
    const found = harnessByWord(installedHarnesses(d), parsed.word);
    if (found === null) return notInstalled(parsed.word, prefix, null);
    id = found;
  } else {
    const named = configuredHarness(d, repo, at);
    id = named?.id ?? own;
    if (named && id !== own && !installedHarnesses(d).some((h) => h.id === id)) return notInstalled(id, prefix, named.by);
  }
  if (id === own) {
    if (!(await modelsBeforeWork(d, own))) throw new Error("the harness server did not answer the model check");
    if (d.modelProblem) return problemRefusal(d.modelProblem, prefix);
    return { kind: "ok", id, client: d.runtime, ...(d.models ? { lead: d.models.lead } : {}) };
  }
  const options = optionsOf(d.config, own, id);
  if (!options?.model) return problemRefusal({ kind: "no-model" }, prefix, id);
  if (!d.runtimeOf) return notInstalled(id, prefix, null);
  const client = d.runtimeOf(id);
  // its own models on its own server: the default's abox model is not its (`abox_model` only when it sets one)
  const { abox_model: _default, ...config } = d.config;
  const check = await checkModels(client, { ...config, ...options });
  d.harnessChecks.set(id, { unpriced: check.unpriced });
  if (check.problem) return problemRefusal(check.problem, prefix, id);
  return { kind: "ok", id, client, ...(check.models ? { lead: check.models.lead } : {}) };
}

/**
 * The task's harness, for a session outside a run's (the explorer, the interpreter): its run's, else the one its last
 * run started on (the record's), else its project's or its repository's, else the box's default.
 */
export function taskHarness(d: Deps, at: ThreadRef, repo: RepoConfig | undefined): string {
  const run = d.store.forThread(at.source, at.thread);
  if (run) return harnessOfRun(d, run);
  const recorded = recordOf(d, at)?.harness;
  if (recorded !== undefined) return recorded;
  return (repo ? configuredHarness(d, repo, at)?.id : undefined) ?? d.defaultHarness ?? "";
}

/** A run of the task started: the record keeps its harness. */
export function noteTaskHarness(d: Deps, run: ActiveRun): void {
  const id = harnessOfRun(d, run);
  if (id !== "") ensure(d, { source: run.source, thread: run.thread }).harness = id;
}

/**
 * The harness the repository names, else its project (the thread's unit: a followed thread's record, else the
 * configuration's); null: neither does.
 */
function configuredHarness(d: Deps, repo: RepoConfig, at: ThreadRef): { id: string; by: "repo" | "project" } | null {
  if (repo.harness !== undefined) return { id: repo.harness, by: "repo" };
  const unit = threadUnitOf(d, at, repo.slug);
  const named = unit.kind === "project" ? projectNamed(d.config, unit.start.name)?.harness : undefined;
  return named !== undefined ? { id: named, by: "project" } : null;
}

/** `by`: who named it (null: the task's `harness=`). */
function notInstalled(id: string, prefix: string, by: "repo" | "project" | null): HarnessRefusal {
  const fix =
    by === null
      ? `\`abox ext list\` on the box shows its harnesses; comment \`${prefix}\` again with another, or without \`harness=\` for the box's harness.`
      : `The person who runs abox adds it with ${inlineCode(`sudo abox ext add ${id}`)}, or names another for the ${by === "repo" ? "repository" : "project"} (\`--harness\`). Then comment \`${prefix}\` again.`;
  return {
    kind: "refused",
    text: `The harness ${inlineCode(id)} is not installed on this box, so nothing was started. ${fix}`,
    reason: `the harness ${id} is not installed (sudo abox ext add ${id})`,
  };
}

/** `harness`: the run's when it is not the default, named in the fix. */
function problemRefusal(problem: ModelProblem, prefix: string, harness?: string): HarnessRefusal {
  const on = harness ? ` for the harness ${harness}` : "";
  const reason = problem.kind === "no-model" ? `no model is configured${on}` : `the model ${problem.model} cannot be used${on} (abox doctor)`;
  return { kind: "refused", text: modelRefusal(problem, prefix, harness), reason };
}
