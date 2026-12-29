// The claude-code harness's render: its config folder (/etc/abox/claude-code, written root's and read-only by the core):
// managed-settings.json, managed-plugins.json, session/{managed-settings.json,abox-env.sh,CLAUDE.md} (session.ts), and
// each plugin's configuration file in the agents' home. Generic: the extension that gives a plugin owns what it wires.
// The SDK keeps only a managed policy's restrictive keys, so the service runs the hooks as its own callbacks and gives
// the MCP servers as mcpServers; allowManagedHooksOnly stays: a repository's or the agents' own hooks never run.
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { join as joinPosix } from "node:path/posix";

import { fillOptions, folderNames, type PluginConfigRequest, type ProjectTree } from "../contracts/agent-harness@1/pluginconfig.ts";
import { SESSION_ENV, SESSION_POLICY_FILE, SESSION_TEXT, sessionEnv, type SessionPaths, sessionPolicy } from "./session.ts";

interface PluginHook {
  run: string;
  timeout?: number;
}

interface RenderPlugin {
  name: string;
  dir: string;
  ext?: string;
  hooks?: Record<string, PluginHook[]>;
  mcp_servers?: Record<string, { run: string; env?: Record<string, string> }>;
}

// An extension's agents.mcp_servers entry: command is the box's Node and the placed script (~/.ID/mcp/NAME/…).
interface McpServerRequest {
  ext: string;
  name: string;
  command: string[];
  env?: Record<string, string> | null;
}

export interface RenderRequest {
  tree: string;
  ext?: string;
  config?: string;
  paths?: { agents_home: string; node: string } & SessionPaths;
  plugins?: RenderPlugin[];
  plugin_configs?: PluginConfigRequest[];
  repo_trees?: string[];
  // project_trees: the projects' slot roots and member folders, each with the name its bank takes (absent: no project)
  project_trees?: ProjectTree[];
  mcp_servers?: McpServerRequest[];
  // provider_keys: the provider keys' variables in the harness's environment; a plugin's MCP server and hooks start
  // with them unset
  provider_keys?: string[];
}

// bare: argv run by env with each provider key unset (the harness's environment holds them); argv itself with none.
export function bare(keys: string[] | undefined, argv: string[]): string[] {
  if (!keys?.length) return argv;
  return ["/usr/bin/env", ...keys.flatMap((k) => ["-u", k]), ...argv];
}

export interface RenderAnswer {
  files: Record<string, string>;
  home: Record<string, string>;
  problems: string[];
  notes: string[];
}

export const POLICY_FILE = "managed-settings.json";
export const PLUGINS_FILE = "managed-plugins.json";
/** The builder's and reviewer's configured models (their subagents run inside the lead's session): { builder?, reviewer? }. */
export const MODELS_FILE = "managed-models.json";

type Obj = Record<string, unknown>;

// inHome: ~/REL under the agents' home (ext.InHome).
const inHome = (home: string, t: string) => joinPosix(home, t.replace(/^~\//, ""));

export async function render(request: RenderRequest): Promise<RenderAnswer> {
  const out: RenderAnswer = { files: {}, home: {}, problems: [], notes: [] };
  const p = request.paths;
  if (!p) throw new Error("render: the request needs paths");
  const ext = request.ext ?? join(import.meta.dirname, "..");
  const policy = JSON.parse(await readFile(join(ext, "config", POLICY_FILE), "utf8")) as Obj;
  const hooks: Record<string, unknown[]> = {};
  const servers: Obj = {};
  const allow = [...((policy.permissions as Obj | undefined)?.allow as string[] | undefined ?? [])];
  const plugins = [...(request.plugins ?? [])].filter((x) => x.dir !== "").sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  for (const pl of plugins) {
    const dir = inHome(p.agents_home, pl.dir);
    for (const event of Object.keys(pl.hooks ?? {}).sort()) {
      for (const h of pl.hooks?.[event] ?? []) {
        (hooks[event] ??= []).push({ argv: bare(request.provider_keys, [p.node, joinPosix(dir, h.run)]), ...(h.timeout ? { timeout: h.timeout } : {}) });
      }
    }
    for (const name of Object.keys(pl.mcp_servers ?? {}).sort()) {
      const s = pl.mcp_servers?.[name] as { run: string; env?: Record<string, string> };
      if (name in servers) {
        out.problems.push(`plugin ${pl.name}: the MCP server ${name} is another plugin's too`);
        continue;
      }
      const [command, ...args] = bare(request.provider_keys, [p.node, joinPosix(dir, s.run)]);
      servers[name] = { type: "stdio", command, args, env: { ...(s.env ?? {}) } };
      if (!allow.includes(`mcp__${name}`)) allow.push(`mcp__${name}`);
    }
  }
  // the extensions' own servers (agents.mcp_servers) after the plugins': a name a plugin's server took stays the plugin's
  const fromPlugins = new Set(Object.keys(servers));
  for (const s of [...(request.mcp_servers ?? [])].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))) {
    if (s.name in servers) {
      out.problems.push(`the MCP server ${s.name} of extension ${s.ext} is ${fromPlugins.has(s.name) ? "a plugin's" : "another extension's"} too`);
      continue;
    }
    const [command, ...args] = s.command;
    servers[s.name] = { type: "stdio", command, args, env: { ...(s.env ?? {}) } };
    if (!allow.includes(`mcp__${s.name}`)) allow.push(`mcp__${s.name}`);
  }
  if (allow.length > 0) policy.permissions = { ...(policy.permissions as Obj), allow };
  out.files[POLICY_FILE] = JSON.stringify(policy, null, 2) + "\n";
  // the person's session TUI's policy (bound onto /etc/claude-code in its unit only)
  out.files[SESSION_POLICY_FILE] = JSON.stringify(sessionPolicy(policy), null, 2) + "\n";
  out.files[SESSION_TEXT] = await readFile(join(request.tree, "config", "session", "AGENTS.md"), "utf8");
  out.files[SESSION_ENV] = sessionEnv(await readFile(join(import.meta.dirname, "..", "config", "session-env.sh"), "utf8"), p);
  out.files[PLUGINS_FILE] = JSON.stringify({ hooks, mcpServers: servers }, null, 2) + "\n";
  out.files[MODELS_FILE] = JSON.stringify(subagentModels(request.config), null, 2) + "\n";
  for (const c of request.plugin_configs ?? []) {
    try {
      out.home[c.target.replace(/^~\//, "")] = pluginConfig(c, request.repo_trees ?? [], request.project_trees ?? []);
    } catch (e) {
      out.problems.push(`extension ${c.ext}: plugin ${c.name}: ${(e as Error).message}`);
    }
  }
  return out;
}

// subagentModels: each subagent role's model from the configuration (extensions.claude-code.models), its role's own
// else the default; a role with neither is left out (it takes the lead's).
function subagentModels(config: string | undefined): Record<string, string> {
  const field = (v: unknown, k: string): unknown => (v !== null && typeof v === "object" && !Array.isArray(v) ? (v as Obj)[k] : undefined);
  let doc: unknown = {};
  try {
    doc = JSON.parse(config ?? "{}");
  } catch {
    // the core checked the configuration: an unreadable one gives no role a model
  }
  const models = field(field(field(doc, "extensions"), "claude-code"), "models");
  const out: Record<string, string> = {};
  for (const role of ["builder", "reviewer"]) {
    const m = field(field(models, "roles"), role) ?? field(models, "default");
    if (typeof m === "string" && m !== "") out[role] = m;
  }
  return out;
}

// pluginConfig: ext.RenderPluginConfig (each string's {{options.…}} filled, the trees under the trees key, the project
// folders' names under the folders key, only when there is a project).
function pluginConfig(c: PluginConfigRequest, trees: string[], projects: ProjectTree[] = []): string {
  let doc: unknown;
  try {
    doc = JSON.parse(c.content);
  } catch {
    throw new Error(`${c.target}: not a JSON object`);
  }
  if (doc === null || typeof doc !== "object" || Array.isArray(doc)) throw new Error(`${c.target}: not a JSON object`);
  const walk = (v: unknown): unknown => {
    if (typeof v === "string") return fillOptions(v, c.options);
    if (Array.isArray(v)) return v.map(walk);
    if (v !== null && typeof v === "object") return Object.fromEntries(Object.entries(v).map(([k, e]) => [k, walk(e)]));
    return v;
  };
  const filled = walk(doc) as Obj;
  if (c.trees) filled[c.trees] = [...trees];
  if (c.folders && projects.length > 0) {
    const { key, name } = c.folders;
    filled[key] = Object.fromEntries(folderNames(name, projects));
  }
  return JSON.stringify(filled, null, 2) + "\n";
}
