// The managed plugins (the render's managed-plugins.json). A hook runs as an SDK hook callback (the SDK drops a managed
// policy's hooks): its argv (no shell) with the input as JSON on stdin, in the session's folder, with the service's
// environment but the key; its stdout is the answer (plain text: added context). A hook that fails, times out or
// answers nothing changes nothing (a plugin never stops a turn).
import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";

import type { HookCallback, QueryOptions } from "./sdk.ts";

interface ManagedHook {
  argv: string[];
  timeout?: number;
}

export interface ManagedPlugins {
  hooks: Record<string, ManagedHook[]>;
  mcpServers: NonNullable<QueryOptions["mcpServers"]>;
}

const obj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v);

/** The file's plugins; none when it cannot be read or parsed (a box without plugins has none). */
export function readPlugins(file: string): ManagedPlugins {
  const none: ManagedPlugins = { hooks: {}, mcpServers: {} };
  let doc: unknown;
  try {
    doc = JSON.parse(readFileSync(file, "utf8"));
  } catch {
    return none;
  }
  if (!obj(doc)) return none;
  const hooks: Record<string, ManagedHook[]> = {};
  for (const [event, list] of Object.entries(obj(doc.hooks) ? doc.hooks : {})) {
    if (!Array.isArray(list)) continue;
    hooks[event] = list.filter((h): h is ManagedHook => obj(h) && Array.isArray(h.argv) && h.argv.length > 0 && h.argv.every((a) => typeof a === "string"));
  }
  return { hooks, mcpServers: (obj(doc.mcpServers) ? doc.mcpServers : {}) as ManagedPlugins["mcpServers"] };
}

/** The default timeout of a hook (seconds), Claude Code's own for a command hook. */
export const HOOK_TIMEOUT = 60;

/** The SDK callback that runs hook h; a managed hook's input is any event's, passed through. */
export function hookCallback(h: ManagedHook, cwd: string, env: Record<string, string | undefined>, log: (e: Record<string, unknown>) => void): HookCallback {
  return ((input: unknown, _id: string | undefined, { signal }: { signal: AbortSignal }) => new Promise((resolve) => {
    const [cmd, ...args] = h.argv as [string, ...string[]];
    const clean = Object.fromEntries(Object.entries(env).filter(([k, v]) => v !== undefined && k !== "ANTHROPIC_API_KEY")) as Record<string, string>;
    const child = spawn(cmd, args, { cwd, env: clean, stdio: ["pipe", "pipe", "pipe"], signal, timeout: (h.timeout ?? HOOK_TIMEOUT) * 1000 });
    let out = "";
    let err = "";
    child.stdout.on("data", (c: Buffer) => (out += c.toString("utf8")));
    child.stderr.on("data", (c: Buffer) => (err += c.toString("utf8")));
    child.on("error", (e) => {
      log({ level: "warn", msg: "a plugin's hook failed", hook: h.argv.at(-1) ?? cmd, error: e.message });
      resolve({});
    });
    child.on("close", (code) => {
      if (code !== 0) {
        log({ level: "warn", msg: "a plugin's hook failed", hook: h.argv.at(-1) ?? cmd, code, stderr: err.slice(0, 500) });
        resolve({});
        return;
      }
      resolve(answer(out, String((input as { hook_event_name?: string }).hook_event_name ?? "")));
    });
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify(input));
  })) as HookCallback;
}

// answer: a hook's stdout as the callback's answer (Claude Code's reading of a command hook's).
function answer(out: string, event: string): Record<string, unknown> {
  const text = out.trim();
  if (text === "") return {};
  try {
    const doc = JSON.parse(text) as unknown;
    if (obj(doc)) return doc;
  } catch {
    // plain text
  }
  if (event === "SessionStart" || event === "UserPromptSubmit") return { hookSpecificOutput: { hookEventName: event, additionalContext: text } };
  return {};
}
