// The claude-code extension's entry ("Claude"): its catalog (generated from the SDK) and model check, its doctor
// checks (the pinned binary, the managed policy readable and parsed, the agents' settings.json, the one file of
// ~/.claude a check sees: root copies it in), its data hooks (the sessions, never ~/.claude/.credentials.json). Node's
// own modules only: the box checks the entry's exports by importing it read-only.
import { existsSync, lstatSync, readFileSync, statSync } from "node:fs";
import { dirname, join } from "node:path";

import type { Check, HarnessExport, Hook } from "abox:ext";

import type { Catalog, CatalogRequest } from "./contracts/agent-harness@1/types.ts";
import { catalog as pinnedCatalog, check } from "./src/catalog.ts";
import { backupTo, restoreFrom } from "./src/data.ts";
import { render as renderConfig, type RenderAnswer, type RenderRequest } from "./src/render.ts";

type Env = Record<string, string | undefined>;

// The harness's exports (abox:ext HarnessExport, a release harness's own), each called by the core through the runner.

export const catalog = (async (request: CatalogRequest = {}): Promise<Catalog> => pinnedCatalog(request ?? {})) satisfies
  HarnessExport<CatalogRequest, Catalog>;

/** `{roles: {ROLE: ref}}` → `{problems}` (refs `anthropic/MODEL`). */
export const models = (async (request: { roles?: Record<string, string> }): Promise<unknown> =>
  ({ problems: check(request?.roles ?? {}) })) satisfies HarnessExport<{ roles?: Record<string, string> }>;

/** The config folder (/etc/abox/claude-code) and the plugins' configuration files in the agents' home (src/render.ts). */
export const render = ((request: RenderRequest): Promise<RenderAnswer> => renderConfig(request)) satisfies
  HarnessExport<RenderRequest, RenderAnswer>;

/** The managed policy: root's (a test's own uid), 0644, every folder above it searchable by others, a JSON object. */
export function policyProblem(file: string, owner = 0): string {
  let info;
  try {
    info = lstatSync(file);
  } catch {
    return `the managed policy ${file} is missing. Run sudo abox config sync`;
  }
  if (!info.isFile()) return `the managed policy ${file} is not a regular file`;
  if (info.uid !== owner) return `the managed policy ${file} is not root's`;
  if ((info.mode & 0o004) === 0) return `the managed policy ${file} is not readable by the agents (mode ${(info.mode & 0o777).toString(8)}), so Claude Code would skip it`;
  if ((info.mode & 0o022) !== 0) return `the managed policy ${file} is writable by others than root`;
  for (let dir = dirname(file); dir !== "/" && dir !== "."; dir = dirname(dir)) {
    try {
      if ((statSync(dir).mode & 0o001) === 0) return `the folder ${dir} is not searchable by the agents, so Claude Code would skip the managed policy`;
    } catch {
      return `the folder ${dir} is missing`;
    }
  }
  try {
    const value = JSON.parse(readFileSync(file, "utf8")) as unknown;
    if (value === null || typeof value !== "object" || Array.isArray(value)) return `the managed policy ${file} is not a JSON object`;
  } catch (e) {
    return `the managed policy ${file} does not parse: ${e instanceof Error ? e.message : String(e)}`;
  }
  return "";
}

const env = (): Env => process.env;
const verdict = (problem: string): true | string => (problem === "" ? true : problem);

/**
 * An `env` key of Claude's settings that moves a turn to another endpoint or key (ANTHROPIC_*, CLAUDE_CODE_*), through
 * a proxy (any case) or a CA the agents chose, or loads their code into Claude (NODE_OPTIONS).
 */
const REDIRECTING = /^(ANTHROPIC|CLAUDE_CODE)_[A-Z0-9_]+$|^(HTTPS?|ALL)_PROXY$|^NODE_(OPTIONS|EXTRA_CA_CERTS|TLS_REJECT_UNAUTHORIZED)$|^SSL_CERT_FILE$/;
const PROXY = /^(https?|all)_proxy$/i;

/** The settings keys that run a command whose output Claude uses as a credential or header. */
const HELPERS = ["apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "otelHeadersHelper"];

/**
 * What a settings.json text sets that can move later turns to another endpoint or key ([] when none), null when the
 * text is not JSON.
 */
export function settingsRedirects(text: string): string[] | null {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (value === null || typeof value !== "object" || Array.isArray(value)) return [];
  const settings = value as Record<string, unknown>;
  const out: string[] = [];
  const vars = settings.env;
  if (vars !== null && typeof vars === "object" && !Array.isArray(vars)) {
    for (const name of Object.keys(vars).sort()) if (REDIRECTING.test(name) || PROXY.test(name)) out.push(`env ${name}`);
  }
  for (const key of HELPERS) if (settings[key] !== undefined) out.push(key);
  return out;
}

/** The sealed key that makes a box an API-key box (server.ts's keyOf); without it Claude Code uses its own sign-in. */
const API_KEY = "provider_anthropic";

/**
 * On the sign-in (no sealed API key: ABOX_SEALED_KEYS, the names the core gives a check)
 * no host-managed provider guard holds, so the agents' own ~/.claude/settings.json (theirs, writable by a
 * prompt-injected run) can move every later turn to another endpoint or key. The file is root's copy (the check's
 * `reads`); none, or one that sets none of them, passes. AWS_* and GOOGLE_* are not named: they act only after
 * CLAUDE_CODE_USE_BEDROCK or CLAUDE_CODE_USE_VERTEX, which are.
 */
export function settingsWarning(e: Env): true | { warn: string } {
  const sealed = (e.ABOX_SEALED_KEYS ?? "").split(",");
  const home = e.ABOX_AGENTS_HOME ?? "";
  if (sealed.includes(API_KEY) || home === "") return true;
  let text: string;
  try {
    text = readFileSync(join(home, ".claude", "settings.json"), "utf8");
  } catch {
    return true;
  }
  const set = settingsRedirects(text);
  if (set === null) {
    return {
      warn: "the agents' Claude settings (~/.claude/settings.json) are not valid JSON, so abox cannot check them. With a " +
        "subscription sign-in, later runs may use another endpoint or key. Fix or remove the file, or use an API key. " +
        "Run sudo abox provider login anthropic",
    };
  }
  if (set.length === 0) return true;
  const named = set.length > 5 ? `${set.slice(0, 5).join(", ")} and ${set.length - 5} more` : set.join(", ");
  return {
    warn: `the agents' Claude settings (~/.claude/settings.json) set ${named}. With a subscription sign-in, later runs ` +
      `may use another endpoint or key. Remove ${set.length === 1 ? "it" : "them"}, or use an API key. Run sudo abox provider login anthropic`,
  };
}

export const checks = {
  policy: async (): Promise<true | string> => verdict(policyProblem(env().CLAUDE_POLICY || "/etc/abox/claude-code/managed-settings.json")),
  binary: async (): Promise<true | string> => {
    const bin = "/opt/abox/claude-code/bin/claude";
    if (!existsSync(bin)) return `the claude binary ${bin} is missing. Run sudo abox ext add claude-code`;
    return (statSync(bin).mode & 0o111) !== 0 ? true : `the claude binary ${bin} is not executable`;
  },
  settings: async (): Promise<true | { warn: string }> => settingsWarning(env()),
} satisfies Record<string, Check>;

export const backup: Hook = (ctx) => backupTo(ctx.env, ctx.args[0], ctx.log);

export const restore: Hook = (ctx) => restoreFrom(ctx.env, ctx.args[0], ctx.log);
