import { spawn, type ChildProcess } from "node:child_process";
import { join, resolve } from "node:path";

/**
 * Development and tests only: how `src/webd.ts` is started on a seeded state directory. The environment is the unit's
 * (`systemd/abox-web.service`), with the fake `systemctl` of `dev/bin` first on PATH.
 */

export const RUNNER = resolve(import.meta.dirname, "..");

export function webdEnv(dir: string, options: { port: number | string; staticDir: string; env?: NodeJS.ProcessEnv }): NodeJS.ProcessEnv {
  const state = join(dir, "state");
  return {
    ...(options.env ?? process.env),
    PATH: `${join(RUNNER, "dev", "bin")}:${(options.env ?? process.env).PATH ?? ""}`,
    ABOX_WEB_PORT: String(options.port),
    ABOX_WEB_STATE: state,
    ABOX_WEB_INDEX_DIR: join(state, "web"),
    ABOX_WEB_GRANTS: join(dir, "grants"),
    ABOX_WEB_STATIC: options.staticDir,
    ABOX_AGENTD_CONFIG: join(dir, "config.json"),
    ABOX_AGENTD_STANDBY: join(dir, "STANDBY"),
    ABOX_INSTANCE: join(dir, "instance.json"),
    ABOX_WEB_REQUESTS: join(dir, "requests.json"),
    ABOX_WEB_SESSIONS: join(dir, "sessions"),
    ABOX_TREE: resolve(RUNNER, ".."),
  };
}

export function spawnWebd(env: NodeJS.ProcessEnv, options: { detached?: boolean; stdio?: "inherit" | "pipe"; stdin?: number } = {}): ChildProcess {
  const out = options.stdio === "pipe" ? "pipe" : "inherit";
  return spawn(process.execPath, ["--import", "tsx", join(RUNNER, "src", "webd.ts")], {
    cwd: RUNNER,
    env,
    detached: options.detached ?? false,
    stdio: [options.stdin ?? (options.stdio === "pipe" ? "ignore" : "inherit"), out, out],
  });
}
