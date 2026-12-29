/**
 * The ask's own OpenCode server: a second `opencode serve`, the child of the service beside the shared
 * one, that answers `abox ask` alone. OpenCode 2.4.1 cannot drop a server's instructions, plugins, skills or MCP servers
 * for one session, so the ask goes to a server whose configuration folder has none (askconfig.ts). It is started on the
 * first ask (`client()`), waited for until it answers (`ready`; not ready: stopped, the ask `failed`, which offers
 * Ask again), reused while it runs, stopped once no ask used it for `idleMs` (`release()` arms the wait)
 * and with the service (`stop()`), and started again on the next ask once it ended. Its end never ends the service.
 * `client()` says whether the ask found it cold: only then may the ask wait for its model to be listed (ask.ts).
 * It is warm once an ask on it read its model list whole (`release(true)`: its model listed, or its wait ended); an
 * ask cancelled before leaves it cold, so the next ask may wait.
 */
import type { ChildProcess } from "node:child_process";

import { HarnessError } from "../contracts/agent-harness@1/types.ts";
import type { OpenCodeClient } from "./opencode.ts";

/** How long the ask's server may run with no ask (10 minutes). */
export const ASK_IDLE_MS = 600_000;
/** How long a stop waits for the server to end on SIGTERM before it kills it. */
const STOP_MS = 20_000;

interface AskServerOptions {
  /** Starts the server (the wrapper, with the ask's environment). */
  spawn: () => ChildProcess;
  /** The client of the server once it runs. */
  client: () => OpenCodeClient;
  /** Whether the server answers within the service's bound (server.ts: `untilAnswers`); `gone`: it ended meanwhile. */
  ready: (client: OpenCodeClient, gone: () => boolean) => Promise<boolean>;
  idleMs: number;
  log: (event: Record<string, unknown>) => void;
  /** How long `stop` waits for the server to end before it kills it (default 20 s). */
  stopMs?: number;
}

/** An ask's use of the server: its client, and `cold` when no ask read the running server's model list whole before
 * this one (it started it, waited for a start under way, or found it so). */
interface AskUse {
  client: OpenCodeClient;
  cold: boolean;
}

export interface AskServer {
  /** The client of the running server, started (and waited for) when none runs; each `client()` is one `release()`. */
  client(): Promise<AskUse>;
  /** An ask is done with the server (`read`: it read its model list whole, the server is warm): when none uses it, the
   * idle wait starts. */
  release(read?: boolean): void;
  /** Stops the server, if it runs; the next `client()` starts it again. */
  stop(): Promise<void>;
}

/** Started (a failed spawn has no PID) and not ended. */
const running = (child: ChildProcess): boolean => child.pid !== undefined && child.exitCode === null && child.signalCode === null;
/** Resolves true after `ms` (a timer that keeps no process alive). */
const after = (ms: number): Promise<boolean> => new Promise((resolve) => setTimeout(() => resolve(true), ms).unref());

export function askServer(options: AskServerOptions): AskServer {
  let child: ChildProcess | null = null;
  let started: Promise<OpenCodeClient> | null = null;
  // the server is up: started, answered, and not ended since; warm: up, and an ask read its model list whole on it
  let up = false;
  let warm = false;
  let users = 0;
  let idle: NodeJS.Timeout | null = null;
  // a stop under way: the next start waits for its end (the port is one)
  let stopping: Promise<void> | null = null;
  const unarm = (): void => {
    if (idle !== null) clearTimeout(idle);
    idle = null;
  };
  const stopChild = async (one: ChildProcess): Promise<void> => {
    if (!running(one)) return;
    const exited = new Promise<void>((resolve) => one.once("exit", () => resolve()));
    one.kill("SIGTERM");
    const bound = options.stopMs ?? STOP_MS;
    if ((await Promise.race([exited.then(() => false), after(bound)])) && running(one)) {
      options.log({ level: "warn", msg: "the ask's OpenCode server did not stop: it is killed", pid: one.pid ?? null });
      one.kill("SIGKILL");
      await Promise.race([exited, after(bound)]);
    }
  };
  /** Stops the running server; no ask gets its client meanwhile. */
  const halt = (one: ChildProcess): Promise<void> => {
    started = null;
    up = warm = false;
    const done = stopChild(one).finally(() => {
      if (stopping === done) stopping = null;
    });
    stopping = done;
    return done;
  };
  const start = async (): Promise<OpenCodeClient> => {
    const one = options.spawn();
    child = one;
    let broke = false;
    one.once("error", (error) => {
      broke = true;
      options.log({ level: "error", msg: "the ask's OpenCode server did not start", error: error.message });
    });
    one.once("exit", (code, signal) => {
      if (child !== one) return;
      child = null;
      started = null;
      up = warm = false;
      unarm();
      options.log({ level: "info", msg: "the ask's OpenCode server ended", code, signal });
    });
    const client = options.client();
    if (!(await options.ready(client, () => broke || !running(one)))) {
      await stopChild(one);
      throw new HarnessError("failed", "the ask's OpenCode server did not start: ask again");
    }
    options.log({ level: "info", msg: "the ask's OpenCode server started", pid: one.pid ?? null });
    if (child === one) up = true;
    return client;
  };
  return {
    async client() {
      unarm();
      while (stopping !== null) await stopping;
      const cold = !warm;
      started ??= start().catch((error: unknown) => {
        started = null;
        throw error;
      });
      const client = await started;
      users += 1;
      return { client, cold };
    },
    release(read = false) {
      if (read && up) warm = true;
      users = Math.max(0, users - 1);
      if (users > 0 || child === null) return;
      unarm();
      idle = setTimeout(() => {
        idle = null;
        if (users > 0 || child === null) return;
        options.log({ level: "info", msg: "the ask's OpenCode server stops: no ask within its idle window", minutes: options.idleMs / 60_000 });
        void halt(child);
      }, options.idleMs);
      idle.unref();
    },
    async stop() {
      unarm();
      if (child !== null) await halt(child);
    },
  };
}
