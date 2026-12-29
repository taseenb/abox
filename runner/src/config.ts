import { readFileSync } from "node:fs";

import { installedHarnessesOf, namedHarnessOf, otherHarnesses, type HarnessOptions } from "./config-harnesses.js";
import { handoffTokensOf, limitsFrom, type Limits } from "./config-limits.js";
import { repoPlanKeys, type RepoPlanKeys } from "./config-plan.js";
import { projectsFrom, type ProjectConfig } from "./config-projects.js";
import { peopleFrom, type Person } from "./config-people.js";
import { bindingsFrom, type Binding } from "./config-bindings.js";
import { isBranchName } from "./workspace-proto.js";

export { MAX_PARALLEL_RUNS, type Limits } from "./config-limits.js";
export type { ProjectConfig } from "./config-projects.js";
export type { Person } from "./config-people.js";
export type { Binding } from "./config-bindings.js";

/** The only config schema read (the CLI's strict twin: cli/internal/box/config.go). */
const CONFIG_SCHEMA_VERSION = 4;

export const DEFAULT_PREFIX = "/abox";
export const PREFIX_PATTERN = /^\/[a-z][a-z0-9_-]*$/;

export function isValidPrefix(prefix: string): boolean {
  return PREFIX_PATTERN.test(prefix);
}

export interface RepoConfig extends RepoPlanKeys {
  slug: string;
  base: string;
  setup: string[];
  test: string[];
  timeout_min: number;
  enabled: boolean;
  max_parallel_runs: number;
  /** A removed repository's entry a reload keeps while a run holds it: not disabled by the person. */
  draining?: true;
  /** The harness its runs start on when the task names none (else its project's, else the default). */
  harness?: string;
  /** False: a new thread with no command gets no hint (default true). */
  new_thread_hint?: false;
  /** The lead's context (tokens) at which it hands off to a fresh session; absent: the default. */
  handoff_tokens?: number;
}

/** Mirrors `box.MaxRepoSlots` (CLI): slots 0 to 3. */
const MAX_REPO_SLOTS = 4;

const ROLES = ["triage", "lead", "builder", "reviewer", "explorer"] as const;
export type Role = (typeof ROLES)[number];
/** A task's run's roles: a run's model line names these; the explorer answers beside the runs. */
const RUN_ROLES: readonly Role[] = ["triage", "lead", "builder", "reviewer"];
export type Roles = Partial<Record<Role, string>>;

export interface AgentdConfig {
  repos: RepoConfig[];
  /** Repositories worked on together (`config-projects.ts`); `[]` when absent. */
  projects: ProjectConfig[];
  /** Who may act on the box (`config-people.ts`): a project's own list replaces it there; `[]` when absent. */
  people: Person[];
  /** A source's channels linked to a repository or a project (`config-bindings.ts`); `[]` when absent. */
  bindings: Binding[];
  limits: Limits;
  mentions: { prefix: string };
  model: string;
  small_model: string;
  /** The abox agent's model (models.abox, `abox ask`'s); absent: the default model answers. */
  abox_model?: string;
  roles: Roles;
  /** Every env name a provider declares, deduplicated: the credential names scrubbed from child environments. */
  providerEnv: string[];
  /** Every other installed harness's options the configuration holds (`config-harnesses.ts`), by id. */
  harnesses?: Record<string, HarnessOptions>;
}

export interface ModelRef {
  providerID: string;
  id: string;
  variant?: string;
}

const refRule = (value: string): string =>
  value.includes("#") ? "must be provider/model or provider/model#variant" : "must be provider/model";

/**
 * Only the first slash separates the provider (model ids contain slashes); a variant follows one `#`. Fail closed: a
 * malformed value must not resolve to a server default.
 */
export function parseModelRef(model: string): ModelRef {
  const value = model.trim();
  const match = /^([^/#\s]+)\/([^/#\s][^#\s]*)(?:#([A-Za-z0-9._-]+))?$/.exec(value);
  if (!match || !match[1] || !match[2]) {
    throw new Error(`${MODELS_KEY}.default ${refRule(value)}, got "${model}"`);
  }
  return match[3] ? { providerID: match[1], id: match[2], variant: match[3] } : { providerID: match[1], id: match[2] };
}

/** Null when the box has none (valid: it answers a mention with a static reply). Roles alone make no default. */
export function configuredModel(config: Pick<AgentdConfig, "model">): ModelRef | null {
  return config.model.trim() === "" ? null : parseModelRef(config.model);
}

/** The role's model, else the default. The runner creates sessions only for `triage` and `lead`. */
export function roleModel(config: Pick<AgentdConfig, "model" | "roles">, role: Role): string {
  return config.roles[role] ?? config.model;
}

export type RoleModels = Record<Role, ModelRef>;

export function resolveRoleModels(config: Pick<AgentdConfig, "model" | "roles">): RoleModels {
  if (!config.model) throw new Error(`${MODELS_KEY}.default is missing from the deployed config`);
  const models = {} as RoleModels;
  for (const role of ROLES) models[role] = parseModelRef(roleModel(config, role));
  return models;
}

export const modelString = (ref: ModelRef): string =>
  ref.variant === undefined ? `${ref.providerID}/${ref.id}` : `${ref.providerID}/${ref.id}#${ref.variant}`;

export function modelStrings(models: RoleModels): Record<Role, string> {
  const out = {} as Record<Role, string>;
  for (const role of ROLES) out[role] = modelString(models[role]);
  return out;
}

export function baseModelStrings(models: RoleModels): Record<Role, string> {
  const out = {} as Record<Role, string>;
  for (const role of ROLES) out[role] = `${models[role].providerID}/${models[role].id}`;
  return out;
}

export function describeModels(
  models: RoleModels,
  wrap: (ref: string) => string = (ref) => ref,
  roles: readonly Role[] = RUN_ROLES,
): { label: "Model" | "Models"; value: string } {
  const refs = modelStrings(models);
  const first = refs[roles[0] ?? "triage"];
  if (roles.every((role) => refs[role] === first)) return { label: "Model", value: wrap(first) };
  return { label: "Models", value: roles.map((role) => `${role} ${wrap(refs[role])}`).join(", ") };
}

/**
 * The repo host's slug limits (owner ≤ 39, letters, digits, single hyphens; name ≤ 100, not "."/"..", no ".git"
 * suffix). Same rule as the CLI's `ValidRepoSlug`; cli/testdata/config-vectors.json keeps them in step.
 */
const REPO_OWNER = /^[A-Za-z0-9]+(?:-[A-Za-z0-9]+)*$/;
const REPO_NAME = /^[A-Za-z0-9._-]+$/;

function isRepoSlug(slug: string): boolean {
  const parts = slug.split("/");
  if (parts.length !== 2) return false;
  const [owner, name] = parts as [string, string];
  return (
    owner.length <= 39 &&
    REPO_OWNER.test(owner) &&
    name.length <= 100 &&
    REPO_NAME.test(name) &&
    name !== "." &&
    name !== ".." &&
    !name.toLowerCase().endsWith(".git")
  );
}

function strArray(value: unknown, field: string): string[] {
  if (value === undefined) return [];
  if (!Array.isArray(value) || value.some((item) => typeof item !== "string")) {
    throw new Error(`${field} must be an array of strings`);
  }
  return value as string[];
}

function repoFrom(raw: unknown, index: number): RepoConfig {
  if (!raw || typeof raw !== "object") throw new Error(`repos[${index}] must be an object`);
  const entry = raw as Record<string, unknown>;
  const slug = entry.slug;
  if (typeof slug !== "string" || !isRepoSlug(slug)) {
    throw new Error(`repos[${index}].slug must look like owner/repo`);
  }
  const base = entry.base;
  if (typeof base !== "string" || !isBranchName(base)) {
    throw new Error(`repos[${index}].base must be a branch name`);
  }
  const timeout = entry.timeout_min === undefined ? 60 : entry.timeout_min;
  if (typeof timeout !== "number" || !Number.isFinite(timeout) || timeout <= 0) {
    throw new Error(`repos[${index}].timeout_min must be a positive number`);
  }
  return {
    slug,
    base,
    setup: strArray(entry.setup, `repos[${index}].setup`),
    test: strArray(entry.test, `repos[${index}].test`),
    timeout_min: timeout,
    enabled: entry.enabled === undefined ? true : entry.enabled === true,
    max_parallel_runs: repoParallel(entry.max_parallel_runs, index),
    ...namedHarnessOf(entry.harness, `repos[${index}]`),
    ...newThreadHintOf(entry.new_thread_hint, index),
    ...handoffTokensOf(entry.handoff_tokens, `repos[${index}].handoff_tokens`),
    ...repoPlanKeys(entry, `repos[${index}]`),
  };
}

function newThreadHintOf(value: unknown, index: number): { new_thread_hint?: false } {
  if (value === undefined || value === true) return {};
  if (value === false) return { new_thread_hint: false };
  throw new Error(`repos[${index}].new_thread_hint must be a boolean`);
}

function repoParallel(value: unknown, index: number): number {
  if (value === undefined) return 1;
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > MAX_REPO_SLOTS) {
    throw new Error(`repos[${index}].max_parallel_runs must be a whole number from 1 to ${MAX_REPO_SLOTS}`);
  }
  return value;
}

function mentionsFrom(raw: unknown): { prefix: string } {
  if (raw === undefined) return { prefix: DEFAULT_PREFIX };
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error("mentions must be an object");
  const prefix = (raw as Record<string, unknown>).prefix ?? DEFAULT_PREFIX;
  if (typeof prefix !== "string" || !isValidPrefix(prefix)) {
    throw new Error(`mentions.prefix must be a slash word such as /abox, got ${JSON.stringify(prefix)}`);
  }
  return { prefix };
}

const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);

/** The box's harness unit (ABOX_HARNESS_UNIT, rendered by the apply); "" when none or not an abox unit. */
export function harnessUnitOf(env: Record<string, string | undefined>): string {
  const unit = env.ABOX_HARNESS_UNIT ?? "";
  return /^abox-[a-z0-9]+(-[a-z0-9]+)*\.service$/.test(unit) ? unit : "";
}

/** The box's harness id (ABOX_HARNESS, rendered by the apply); "" when none or not an extension id. */
export function harnessOf(env: Record<string, string | undefined>): string {
  const id = env.ABOX_HARNESS ?? "";
  return /^[a-z0-9]+(-[a-z0-9]+)*$/.test(id) ? id : "";
}

let MODELS_KEY = `extensions.${harnessOf(process.env) || "HARNESS"}.models`;

function modelsOf(extensions: unknown, id: string): Record<string, unknown> {
  MODELS_KEY = `extensions.${id}.models`;
  const harness = isRecord(extensions) ? extensions[id] : undefined;
  const models = isRecord(harness) ? harness.models : undefined;
  if (models === undefined || models === null) return {};
  if (!isRecord(models)) throw new Error(`${MODELS_KEY} must be an object`);
  return models;
}

function rolesFrom(raw: unknown): Roles {
  if (raw === undefined) return {};
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error(`${MODELS_KEY}.roles must be an object`);
  const roles: Roles = {};
  for (const [name, value] of Object.entries(raw as Record<string, unknown>)) {
    if (!(ROLES as readonly string[]).includes(name)) {
      throw new Error(`${MODELS_KEY}.roles.${name} is not a role (expected ${ROLES.join(", ")})`);
    }
    if (typeof value !== "string") throw new Error(`${MODELS_KEY}.roles.${name} must be provider/model`);
    try {
      parseModelRef(value);
    } catch {
      throw new Error(`${MODELS_KEY}.roles.${name} ${refRule(value)}, got "${value}"`);
    }
    roles[name as Role] = value.trim();
  }
  return roles;
}

function optionalModel(value: unknown, field: string): string {
  if (value === undefined || value === null || value === "") return "";
  if (typeof value !== "string") throw new Error(`${field} must be provider/model, got ${JSON.stringify(value)}`);
  try {
    parseModelRef(value);
  } catch {
    throw new Error(`${field} ${refRule(value)}, got "${value}"`);
  }
  return value.trim();
}

const ENV_NAME = /^[A-Z_][A-Z0-9_]*$/;

/**
 * Names a provider may not claim as its credential variable: the wrapper exports the key under each and the runner
 * strips each from child environments. Mirrors `isReservedEnv` (cli/internal/box/config.go).
 */
const RESERVED_PREFIXES = ["LD_", "ABOX_", "NODE_", "XDG_"];
const RESERVED_ENV = new Set([
  "PATH", "HOME", "SHELL", "USER", "LOGNAME", "PWD", "TMPDIR", "LANG", "TERM",
  "CREDENTIALS_DIRECTORY", "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN",
]);

/** The core's own names and prefixes; a harness's (its manifest's env_prefixes) are harnessEnvReserved's. */
export function isReservedEnv(name: string): boolean {
  return RESERVED_ENV.has(name) || RESERVED_PREFIXES.some((prefix) => name.startsWith(prefix));
}

/** A harness's env prefix (its manifest's env_prefixes): capital letters, digits and _, ending in _. */
const HARNESS_ENV_PREFIX = /^[A-Z][A-Z0-9_]*_$/;

/** The harnesses' env_prefixes (ABOX_HARNESS_ENV_PREFIXES, from trusted manifests); non-prefix values are left out. */
export function harnessEnvPrefixesOf(env: Record<string, string | undefined>): string[] {
  return (env.ABOX_HARNESS_ENV_PREFIXES ?? "").split(",").filter((p) => HARNESS_ENV_PREFIX.test(p));
}

/** The repo hosts' env_prefixes (ABOX_REPO_HOST_ENV_PREFIXES, from trusted manifests); non-prefix values are left out. */
export function repoHostEnvPrefixesOf(env: Record<string, string | undefined>): string[] {
  return (env.ABOX_REPO_HOST_ENV_PREFIXES ?? "").split(",").filter((p) => HARNESS_ENV_PREFIX.test(p));
}

/** Whether name is under a repo host's env prefix, with no exception. Mirrors box.RepoHostEnvReserved. */
export function repoHostEnvReserved(name: string, prefixes: string[] = repoHostEnvPrefixesOf(process.env)): boolean {
  return prefixes.some((p) => name.startsWith(p));
}

/** The secrets catalog's keys under the prefixes a repository value may use: ABOX_HARNESS_ENV_KEYS (box.HarnessEnvKeys). */
export function harnessEnvKeysOf(env: Record<string, string | undefined>): string[] {
  return (env.ABOX_HARNESS_ENV_KEYS ?? "").split(",").filter((k) => ENV_NAME.test(k));
}

/** A provider's own key variable: ID_API_KEY (upper case, - as _). Mirrors box.ProviderKeyVar. */
function providerKeyVar(id: string): string {
  return `${id.replaceAll("-", "_").toUpperCase()}_API_KEY`;
}

/**
 * Whether name is under a harness's env prefix and is not a key variable (the provider's own, or for a repository value
 * PREFIX_API_KEY or a catalog key). Mirrors box.HarnessEnvReserved (cli/testdata/env-name-vectors.json).
 */
export function harnessEnvReserved(name: string, provider: string, prefixes: string[], keys: string[] = []): boolean {
  if (!prefixes.some((p) => name.startsWith(p))) return false;
  if (provider !== "") return name !== providerKeyVar(provider);
  return !prefixes.some((p) => name === `${p}API_KEY`) && !keys.includes(name);
}

/** Names in the root-owned provider-env file; reserved or malformed names ignored, a missing file is none. */
export function readProviderEnvFile(path: string, prefixes: string[] = harnessEnvPrefixesOf(process.env)): string[] {
  let text: string;
  try {
    text = readFileSync(path, "utf8");
  } catch {
    return [];
  }
  return parseProviderEnv(text, prefixes);
}

/** The provider-env file's names (NAME provider_ID lines; under a harness's prefix, ID's own key only), from its text. */
export function parseProviderEnv(text: string, prefixes: string[] = harnessEnvPrefixesOf(process.env)): string[] {
  const names = new Set<string>();
  for (const line of text.split("\n")) {
    const [name = "", credential = ""] = line.trim().split(/\s+/);
    const provider = credential.startsWith("provider_") ? credential.slice("provider_".length) : "";
    if (ENV_NAME.test(name) && !isReservedEnv(name) && !repoHostEnvReserved(name) &&
      !harnessEnvReserved(name, provider, prefixes)) names.add(name);
  }
  return [...names];
}

function providerEnvFrom(raw: unknown, prefixes: string[] = harnessEnvPrefixesOf(process.env)): string[] {
  if (raw === undefined) return [];
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
    throw new Error("providers must be an object");
  }
  const names = new Set<string>();
  for (const [id, provider] of Object.entries(raw as Record<string, unknown>)) {
    const env = (provider as Record<string, unknown> | null)?.env;
    if (env === undefined) continue;
    if (!Array.isArray(env) || env.some((name) => typeof name !== "string" || !ENV_NAME.test(name))) {
      throw new Error(`providers.${id}.env must be an array of environment variable names`);
    }
    for (const name of env as string[]) {
      if (isReservedEnv(name) || repoHostEnvReserved(name) || harnessEnvReserved(name, id, prefixes)) {
        throw new Error(`providers.${id}.env: ${name} is a reserved variable name`);
      }
      names.add(name);
    }
  }
  return [...names];
}

/** The box's harness and its option `models`, and every other installed harness's. */
export function parseConfig(
  raw: unknown,
  harness: string = harnessOf(process.env),
  installed: readonly string[] = installedHarnessesOf(process.env).map((h) => h.id),
): AgentdConfig {
  if (!raw || typeof raw !== "object") throw new Error("config root must be an object");
  const root = raw as Record<string, unknown>;
  if (root.schema_version !== CONFIG_SCHEMA_VERSION) {
    throw new Error(`config schema_version must be ${CONFIG_SCHEMA_VERSION}, got ${JSON.stringify(root.schema_version)}`);
  }
  if (!Array.isArray(root.repos)) throw new Error("repos must be an array (it may be empty)");

  const repos = root.repos.map(repoFrom);
  const seen = new Set<string>();
  for (const repo of repos) {
    if (seen.has(repo.slug.toLowerCase())) throw new Error(`duplicate repo ${repo.slug}`);
    seen.add(repo.slug.toLowerCase());
  }

  const projects = projectsFrom(root.projects, repos);
  const people = peopleFrom(root.people, "people");
  const bindings = bindingsFrom(root.bindings, isRepoSlug);
  const limits = limitsFrom(root.limits);
  const mentions = mentionsFrom(root.mentions);

  // the other harnesses first: the default's model key is the one a later error names (MODELS_KEY)
  const others = otherHarnesses(root.extensions, harness, installed, (id) => harnessOptions(root.extensions, id));
  return {
    repos,
    projects,
    people,
    bindings,
    limits,
    mentions,
    ...harnessOptions(root.extensions, harness),
    providerEnv: providerEnvFrom(root.providers),
    ...others,
  };
}

/** Harness `id`'s option `models` (parseConfig: the default's, and each other installed harness's). */
function harnessOptions(extensions: unknown, id: string): HarnessOptions {
  const models = modelsOf(extensions, id);
  const aboxModel = optionalModel(models.abox, `${MODELS_KEY}.abox`);
  return {
    model: optionalModel(models.default, `${MODELS_KEY}.default`),
    small_model: optionalModel(models.small, `${MODELS_KEY}.small`),
    ...(aboxModel ? { abox_model: aboxModel } : {}),
    roles: rolesFrom(models.roles),
  };
}

export function loadConfig(path: string, harness: string = harnessOf(process.env)): AgentdConfig {
  return parseConfig(JSON.parse(readFileSync(path, "utf8")), harness);
}
