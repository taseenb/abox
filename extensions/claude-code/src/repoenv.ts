// The repo-env hook (abox-repo-env.js's equivalent): a PreToolUse hook rewrites a Bash command to unset the provider
// keys and the credentials directory, then export the repository's environment (`abox secret` values, the proxy's
// variables, ABOX_SLOT). A command outside a repository's tree gets none. The files are read at each command.
// A project's member folder (`project.NAME[@k]/DIR`) is a worktree of its repository's clone: its `.git` file names it.
import { readFileSync, realpathSync } from "node:fs";
import { isAbsolute, join, relative, resolve, sep } from "node:path";

import type { HookCallback, PreToolUseInput } from "./sdk.ts";

export interface RepoEnvPaths {
  /** The agents' workspace (~/workspace), the repository env files' folder (/etc/abox/repo-env), the proxy's env file. */
  workspace: string;
  repoEnvDir: string;
  proxyEnvFile: string;
}

/** What no agent's command keeps, whatever it is given. */
const SERVICE_ONLY = ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CREDENTIALS_DIRECTORY"];

const NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;
// slot k is `OWNER__REPO@k`; a bare `OWNER__REPO` is the repository's clone, read as slot 0
const TREE = /^([A-Za-z0-9.-]+__[A-Za-z0-9._-]+)(?:@([0-3]))?$/;
const PROJECT_SLOT = /^project\.[a-z][a-z0-9-]{1,31}(?:@([0-3]))?$/;
const MEMBER = /^[A-Za-z0-9_.-]+$/;
const GITDIR = /^gitdir: (.+)\n?$/;

function readEnv(file: string): Record<string, string> {
  let text: string;
  try {
    text = readFileSync(file, "utf8");
  } catch {
    return {};
  }
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (line === "" || line.startsWith("#")) continue;
    const at = line.indexOf("=");
    if (at <= 0) continue;
    const name = line.slice(0, at);
    if (NAME.test(name)) out[name] = line.slice(at + 1);
  }
  return out;
}

function treeOf(workspace: string, cwd: string | undefined): { tree: string; slot: string } | null {
  if (typeof cwd !== "string" || cwd === "") return null;
  const rel = relative(workspace, resolve(cwd));
  if (rel === "" || isAbsolute(rel) || rel === ".." || rel.startsWith(`..${sep}`)) return null;
  const [first = "", dir] = rel.split(sep);
  const project = PROJECT_SLOT.exec(first);
  if (project) return memberOf(workspace, first, dir, project[1]);
  const match = TREE.exec(first);
  return match ? { tree: match[1]!, slot: match[2] ?? "0" } : null;
}

/** A member folder's repository (the clone its `.git` names, directly under the workspace) and ABOX_SLOT 4 + k. */
function memberOf(workspace: string, slotDir: string, dir: string | undefined, k: string | undefined): { tree: string; slot: string } | null {
  if (!dir || !MEMBER.test(dir) || dir === "." || dir === ".." || dir.toLowerCase() === "scratch") return null;
  let gitdir: string;
  try {
    gitdir = GITDIR.exec(readFileSync(join(workspace, slotDir, dir, ".git"), "utf8"))?.[1] ?? "";
  } catch {
    return null;
  }
  for (const root of new Set([resolve(workspace), realpathSync(workspace)])) {
    if (!gitdir.startsWith(`${root}/`)) continue;
    const parts = gitdir.slice(root.length + 1).split("/");
    const tree = TREE.exec(parts[0] ?? "");
    if (parts.length !== 4 || parts[1] !== ".git" || parts[2] !== "worktrees" || !tree || tree[2] !== undefined) return null;
    return { tree: tree[1]!, slot: String(4 + Number(k ?? "0")) };
  }
  return null;
}

function repoEnvFor(paths: RepoEnvPaths, cwd: string | undefined): Record<string, string> {
  const found = treeOf(paths.workspace, cwd);
  if (found === null) return {};
  return { ...readEnv(`${paths.repoEnvDir}/${found.tree}.env`), ...readEnv(paths.proxyEnvFile), ABOX_SLOT: found.slot };
}

const quote = (value: string): string => `'${value.split("'").join(`'\\''`)}'`;

/** The command a Bash call runs: the unsets, the repository's exports, then the agent's command as it was. */
export function wrapCommand(paths: RepoEnvPaths, cwd: string | undefined, command: string): string {
  let env: Record<string, string> = {};
  try {
    env = repoEnvFor(paths, cwd);
  } catch {
    // the command runs without the repository's values: a client that needs one fails closed
  }
  const lines = [`unset ${SERVICE_ONLY.join(" ")}`];
  for (const [name, value] of Object.entries(env)) lines.push(`export ${name}=${quote(value)}`);
  return `${lines.join("; ")}\n${command}`;
}

/** The PreToolUse hook for Bash; `cwd` is the session's directory when the input names none. */
export function repoEnvHook(paths: RepoEnvPaths, sessionCwd: string): HookCallback {
  return async (input: PreToolUseInput) => {
    if (input.tool_name !== "Bash" || input.tool_input === null || typeof input.tool_input !== "object") return {};
    const toolInput = input.tool_input as Record<string, unknown>;
    if (typeof toolInput.command !== "string") return {};
    const command = wrapCommand(paths, input.cwd || sessionCwd, toolInput.command);
    return { hookSpecificOutput: { hookEventName: "PreToolUse", updatedInput: { ...toolInput, command } } };
  };
}
