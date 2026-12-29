/**
 * The claude-code extension's service ("Claude"): agent-harness@1 over HTTP/1.1 on systemd's agent-harness-1
 * socket, else its argument, answered by ClaudeHarness (harness.ts):
 *
 *   node src/server.ts SOCKET
 *
 * The SDK and the binary are the pinned packages in /opt/abox/claude-code/ (`PINNED`).
 * The managed policy is the root-owned CLAUDE_POLICY, the managed plugins CLAUDE_PLUGINS, read at each turn; a policy
 * that cannot be read or parsed runs no turn. Auth: the sealed `provider_anthropic` is ANTHROPIC_API_KEY; without it
 * Claude Code uses its own sign-in, whose files this service never reads. The log is the journal, the key never in it.
 * Idle (the kit's idle.ts: no request for the window, no turn running) it stops taking requests and exits 0.
 */
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { pathToFileURL } from "node:url";

import { CALL_BOUND_MS } from "../contracts/agent-harness@1/activity.ts";
import { idleWindowMs } from "../contracts/agent-harness@1/idle.ts";
import { type Log, serve } from "../contracts/agent-harness@1/serve.ts";
import { exitAfterFlush, isMain } from "../contracts/lib/serve.ts";
import { ClaudeHarness } from "./harness.ts";
import { readPlugins } from "./plugins.ts";
import { MODELS_FILE } from "./render.ts";
import type { QueryFn } from "./sdk.ts";

/** The claude binary's version: the pin's (extension.json packages.npm, the SDK's claudeCodeVersion). */
const CLAUDE_VERSION = "2.1.331";
/** Claude Code's bounds on a call (ms): a bash command's default and longest, an MCP server's start, an MCP tool's call. */
const CALL_BOUNDS = {
  BASH_DEFAULT_TIMEOUT_MS: "120000",
  BASH_MAX_TIMEOUT_MS: String(CALL_BOUND_MS),
  MCP_TIMEOUT: "60000",
  MCP_TOOL_TIMEOUT: String(CALL_BOUND_MS),
} as const;

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message || error.name : String(error);
}

/** The policy file's JSON object, null when it cannot be read or parsed (fail closed). */
function readPolicy(file: string): Record<string, unknown> | null {
  try {
    const value = JSON.parse(readFileSync(file, "utf8")) as unknown;
    return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

/** The subagent roles' configured model refs (the render's managed-models.json); none when it cannot be read. */
function readRoleModels(file: string): { builder?: string; reviewer?: string } {
  const doc = readPolicy(file) ?? {};
  const out: { builder?: string; reviewer?: string } = {};
  for (const role of ["builder", "reviewer"] as const) if (typeof doc[role] === "string") out[role] = doc[role] as string;
  return out;
}

/** The sealed key (API-key mode), "" without one (sign-in mode). */
function keyOf(env: NodeJS.ProcessEnv): string {
  const dir = env.CREDENTIALS_DIRECTORY;
  const file = dir ? join(dir, "provider_anthropic") : "";
  return file !== "" && existsSync(file) ? readFileSync(file, "utf8").trim() : "";
}

/** The pinned packages: the SDK's module and the binary. Only a test's own start (test/start.ts) gives others. */
const PINNED = { sdk: "/opt/abox/claude-code/sdk/sdk.mjs", bin: "/opt/abox/claude-code/bin/claude" };

export async function main(argv: readonly string[], env: NodeJS.ProcessEnv, pinned = PINNED): Promise<void> {
  const [socket, ...rest] = argv;
  if (!socket || rest.length > 0) {
    process.stderr.write("usage: node src/server.ts SOCKET\n", () => process.exit(2));
    return;
  }
  const log: Log = (event) => void process.stdout.write(`${JSON.stringify(event)}\n`);
  const sdk = (await import(pathToFileURL(pinned.sdk).href)) as { query?: QueryFn };
  if (typeof sdk.query !== "function") throw new Error(`${pinned.sdk} exports no query`);
  const key = keyOf(env);
  delete env.CREDENTIALS_DIRECTORY;
  delete env.ANTHROPIC_API_KEY;
  const home = env.HOME ?? "";
  const policyFile = env.CLAUDE_POLICY || "/etc/abox/claude-code/managed-settings.json";
  const pluginsFile = env.CLAUDE_PLUGINS || "/etc/abox/claude-code/managed-plugins.json";
  const harness = new ClaudeHarness({
    query: sdk.query,
    bin: pinned.bin,
    version: CLAUDE_VERSION,
    tree: env.ABOX_TREE || "/opt/abox",
    stateDir: env.HARNESS_STATE_DIR || join(home, ".local", "share", "abox", "claude-code"),
    policy: () => readPolicy(policyFile),
    plugins: () => readPlugins(pluginsFile),
    roles: () => readRoleModels(join(dirname(pluginsFile), MODELS_FILE)),
    env: {
      PATH: env.PATH, HOME: home, LANG: env.LANG ?? "C.UTF-8", TMPDIR: env.TMPDIR, USER: env.USER,
      CLAUDE_AGENT_SDK_CLIENT_APP: "abox",
      DISABLE_AUTOUPDATER: "1", DISABLE_TELEMETRY: "1", CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: "1",
      // the bounds on a call: a bash command's default and longest, an MCP server's start and an MCP tool's call;
      // activityOf counts a running call up to the longest, so a call that never ends does not keep a run looking busy
      ...CALL_BOUNDS,
      // A settings file (a repository's .claude/settings.json, the agents' ~/.claude/settings.json) can set env; with
      // CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST, Claude Code ignores the endpoint, provider and key variables in them
      // (ANTHROPIC_BASE_URL and the like) and their apiKeyHelper, so no repository can send the key elsewhere. Only with
      // a key: the variable also makes Claude Code ignore its own claude.ai sign-in ("Not logged in"), and with a sign-in
      // the agents hold the token anyway (docs/security.md). The policy's allowManagedHooksOnly stops their hooks.
      ...(key !== "" ? { ANTHROPIC_API_KEY: key, CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST: "1" } : {}),
    },
    repoEnv: {
      workspace: env.AGENT_WORKSPACE || join(home, "workspace"),
      repoEnvDir: env.ABOX_REPO_ENV_DIR || "/etc/abox/repo-env",
      proxyEnvFile: env.ABOX_PROXY_ENV_FILE || "/etc/abox/proxy/env",
    },
    log,
    secrets: key === "" ? [] : [key],
  });
  let stopping = false;
  const windowMs = idleWindowMs(env);
  const serving = await serve({ socket, harness, log, secrets: key === "" ? [] : [key], errorText: errorMessage, idle: { windowMs, busy: () => harness.busy(), onIdle: () => {
    if (stopping) return;
    stopping = true;
    log({ level: "info", msg: "idle: the service stops (its socket starts it again)", minutes: windowMs / 60_000 });
    exitAfterFlush(0);
  } } });
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      if (stopping) return;
      stopping = true;
      log({ level: "info", msg: "stopping", signal });
      void serving.close().then(() => exitAfterFlush(0));
    });
  }
  log({ level: "info", msg: "listening", socket: serving.at, auth: key !== "" ? "api-key" : "sign-in", policy: harness ? policyFile : null });
}

if (isMain(import.meta.url)) {
  main(process.argv.slice(2), process.env).catch((error: unknown) => {
    process.stdout.write(`${JSON.stringify({ level: "error", msg: "the claude-code extension stopped", error: errorMessage(error) })}\n`);
    exitAfterFlush(1);
  });
}
