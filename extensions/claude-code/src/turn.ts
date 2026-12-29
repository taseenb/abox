// A run's turn on the Claude Agent SDK: the query options of one session's turn (its role, the managed policy and
// plugins, the subagents' models) and its hooks; harness.ts runs the turn. An ask's options are ask.ts', never these.
import type { Role } from "../contracts/agent-harness@1/types.ts";
import { modelOf } from "./catalog.ts";
import { maskLog } from "./masklog.ts";
import { HOOK_TIMEOUT, hookCallback, type ManagedPlugins } from "./plugins.ts";
import type { HandoffHooks } from "./reminder.ts";
import { repoEnvHook, type RepoEnvPaths } from "./repoenv.ts";
import { sessionSetup, type SubModel } from "./roles.ts";
import type { QueryOptions } from "./sdk.ts";

const HEADLESS_DENIAL = "abox runs headless: no tool call is approved by a person";

/** What a turn needs of the service (ClaudeHarnessOptions has it all). */
export interface TurnDeps {
  /** The claude binary (pathToClaudeCodeExecutable). */
  bin: string;
  tree: string;
  /** The managed policy (the root-owned file's JSON), null when it cannot be read: no turn runs. */
  policy: () => Record<string, unknown> | null;
  /** The builder's and reviewer's configured models (the render's managed-models.json), read at each turn; none: the lead's. */
  roles?: () => { builder?: string; reviewer?: string };
  /** The managed plugins (the render's managed-plugins.json: their hooks and MCP servers), read at each turn; none by default. */
  plugins?: () => ManagedPlugins;
  /** The Claude Code process's environment (the key in API-key mode; none in sign-in mode). */
  env: Record<string, string | undefined>;
  repoEnv: RepoEnvPaths;
  log?: (event: Record<string, unknown>) => void;
  /** Exact values never logged (the sealed key); Claude's stderr is masked with them (maskLog). */
  secrets?: readonly string[];
}

/** The session a turn runs for: its id, role, folder, model, the SDK's session and a run's override for its builders. */
interface TurnSession {
  id: string;
  role: Role;
  directory: string;
  model: string | null;
  sdk: string | null;
  sub?: string;
}

/**
 * The MCP servers with the key blanked: Claude Code starts them from its own environment (the key in API-key mode),
 * their scripts sit where the agents can write; a hook's environment drops it the same way (plugins.ts).
 */
function keyless(servers: ManagedPlugins["mcpServers"]): ManagedPlugins["mcpServers"] {
  return Object.fromEntries(Object.entries(servers).map(([name, s]) =>
    [name, { ...s, env: { ...(s.env ?? {}), ANTHROPIC_API_KEY: "" } }]));
}

/**
 * The model ref a subagent of lead session s runs on: the run's override (the builder's only), else its role's
 * configured model, else the lead's own (a configured ref Claude cannot run is skipped).
 */
export function subRef(o: TurnDeps, s: TurnSession, role: "builder" | "reviewer"): string {
  if (role === "builder" && s.sub !== undefined) return s.sub;
  const configured = o.roles?.()[role];
  return configured !== undefined && !("detail" in modelOf(configured)) ? configured : (s.model ?? "");
}

/**
 * The turn's hooks: the managed plugins' as SDK callbacks, by event; PreToolUse runs abox's own repo-env hook first,
 * then abox's handoff check (every tool: a lead that handed off calls none), and PostToolUse abox's reminder first
 * (reminder.ts).
 */
function hooks(o: TurnDeps, plugins: ManagedPlugins, cwd: string, handoff?: HandoffHooks): NonNullable<QueryOptions["hooks"]> {
  const out: NonNullable<QueryOptions["hooks"]> = {};
  const log = (e: Record<string, unknown>) => o.log?.(e);
  for (const [event, list] of Object.entries(plugins.hooks)) {
    if (list.length === 0) continue;
    out[event] = list.map((h) => ({ hooks: [hookCallback(h, cwd, o.env, log)], timeout: h.timeout ?? HOOK_TIMEOUT }));
  }
  out.PreToolUse = [{ matcher: "Bash", hooks: [repoEnvHook(o.repoEnv, cwd)] },
    ...(handoff ? [{ hooks: [handoff.pre] }] : []), ...(out.PreToolUse ?? [])];
  if (handoff) out.PostToolUse = [{ hooks: [handoff.post] }, ...(out.PostToolUse ?? [])];
  return out;
}

/** The query options of session s's turn; `handoff`: the session's handoff callbacks (reminder.ts). */
export function turnOptions(o: TurnDeps, s: TurnSession, abort: AbortController, handoff?: HandoffHooks): QueryOptions {
  const { model, effort } = modelOf(s.model ?? "") as { model: string; effort?: "low" | "medium" | "high" | "xhigh" | "max" };
  const plugins = o.plugins?.() ?? { hooks: {}, mcpServers: {} };
  const policy = o.policy();
  const listed = (policy as { permissions?: { allow?: unknown } } | null)?.permissions?.allow;
  const allow = Array.isArray(listed) && listed.every((t) => typeof t === "string") ? (listed as string[]) : undefined;
  // a run's override (`sub`) is the lead's and its builders'; the independent reviewer keeps its own model
  const setup = sessionSetup(o.tree, s.role, {
    builder: modelOf(subRef(o, s, "builder")) as SubModel,
    reviewer: modelOf(subRef(o, s, "reviewer")) as SubModel,
  });
  return {
    abortController: abort,
    cwd: s.directory,
    model,
    ...(effort !== undefined ? { effort } : {}),
    ...(s.sdk !== null ? { resume: s.sdk } : {}),
    pathToClaudeCodeExecutable: o.bin,
    // "project" stays (CLAUDE.md, the repository's skills); with an API key a repository's apiKeyHelper is not run,
    // as the service sets CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST then (runner/test/harness-client-claude-code.test.ts).
    // Never "local".
    settingSources: ["user", "project"],
    // A program that a repository's .mcp.json or the agents' own files name never starts: only `mcpServers` below do.
    strictMcpConfig: true,
    permissionMode: "dontAsk",
    // Security: managedSettings is the managed (policy) tier, filtered restrictive-only (sdk.d.ts): the
    // allowManaged*Only locks, permissions.deny and ask, sandbox restrictions and disableAllHooks are kept; env,
    // permissions.allow, model and apiKeyHelper are dropped. So the deny list and hook locks hold, and
    // permissions.allow goes in as allowedTools: under dontAsk a tool not allowed is denied, so without it the agents
    // would get no tools. No allow list, no option.
    managedSettings: policy ?? {},
    // a `tools: none` role (triage) has no tool at all, as OpenCode's triage agent: the SDK's base tool set empty, no
    // allow list, no MCP server; a `tools: read` role (lead, reviewer) has no editing tool, as its subagents and
    // OpenCode's agents, and keeps the shell; the explorer has no MCP server either (read, search, list, a shell)
    ...(setup.tools === "none" ? { tools: [] } : allow !== undefined ? { allowedTools: allow } : {}),
    ...(setup.disallowed.length > 0 ? { disallowedTools: setup.disallowed } : {}),
    ...(setup.mcp && Object.keys(plugins.mcpServers).length > 0 ? { mcpServers: keyless(plugins.mcpServers) } : {}),
    canUseTool: async () => ({ behavior: "deny", message: HEADLESS_DENIAL }),
    systemPrompt: { type: "preset", preset: "claude_code", append: setup.append },
    ...(setup.agents ? { agents: setup.agents } : {}),
    hooks: hooks(o, plugins, s.directory, handoff),
    env: { ...o.env },
    stderr: (data: string) => o.log?.({ level: "debug", msg: "claude", session: s.id, stderr: maskLog(data, o.secrets).slice(0, 2000) }),
  };
}
