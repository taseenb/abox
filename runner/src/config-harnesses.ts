/**
 * The box's harnesses as agentd reads them: the installed ones (ABOX_HARNESSES, rendered by the apply: each installed
 * harness's id and its alias), each one's option `models` (`AgentdConfig.harnesses`, beside the default's own fields),
 * and the harness a repository or a project names for its runs.
 */
import type { AgentdConfig, Roles } from "./config.js";

/** A harness's options agentd reads: its model choice (the default's are `AgentdConfig`'s own fields). */
export interface HarnessOptions {
  model: string;
  small_model: string;
  abox_model?: string;
  roles: Roles;
}

const ID = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/** An installed harness: its id and the word a person may use for it (its alias; the id when it has none). */
export interface InstalledHarness {
  id: string;
  alias: string;
}

/** ABOX_HARNESSES: `ID:ALIAS` pairs, comma-separated; a pair that is not two ids is left out. */
export function installedHarnessesOf(env: Record<string, string | undefined>): InstalledHarness[] {
  const out: InstalledHarness[] = [];
  for (const pair of (env.ABOX_HARNESSES ?? "").split(",")) {
    const [id = "", alias = "", ...rest] = pair.trim().split(":");
    if (rest.length === 0 && ID.test(id) && ID.test(alias) && !out.some((h) => h.id === id)) out.push({ id, alias });
  }
  return out;
}

/** The harness a person's word names among the installed (its id or its alias), else null. */
export function harnessByWord(installed: readonly InstalledHarness[], word: string): string | null {
  return installed.find((h) => h.id === word)?.id ?? installed.find((h) => h.alias === word)?.id ?? null;
}

/** A repository's or project's `harness` (at `at`): a harness's id, or none when absent or null. */
export function namedHarnessOf(value: unknown, at: string): { harness?: string } {
  if (value === undefined || value === null) return {};
  if (typeof value !== "string" || !ID.test(value)) throw new Error(`${at}.harness must be a harness's id`);
  return { harness: value };
}

/**
 * Every installed harness's options but the default's (whose are the configuration's own fields), for those the
 * configuration holds under `extensions`. `read` parses one harness's options (config.ts `harnessOptions`).
 */
export function otherHarnesses(
  extensions: unknown,
  defaultId: string,
  installed: readonly string[],
  read: (id: string) => HarnessOptions,
): { harnesses?: Record<string, HarnessOptions> } {
  const held = (id: string): boolean =>
    !!extensions && typeof extensions === "object" && !Array.isArray(extensions) && Object.hasOwn(extensions, id);
  const out: Record<string, HarnessOptions> = {};
  for (const id of installed) if (id !== defaultId && held(id)) out[id] = read(id);
  return Object.keys(out).length === 0 ? {} : { harnesses: out };
}

/** Harness `id`'s options: the default's from the configuration's own fields, another's from `harnesses`; null if none. */
export function optionsOf(config: AgentdConfig, defaultId: string, id: string): HarnessOptions | null {
  if (id === defaultId) {
    const { model, small_model, abox_model, roles } = config;
    return { model, small_model, ...(abox_model ? { abox_model } : {}), roles };
  }
  return config.harnesses?.[id] ?? null;
}

