// agent-harness@1's idle exit, the same for every harness. A harness's service starts on its first
// use (systemd holds its socket and starts it at a connection) and ends itself once idle: no connection open (so no
// request in flight), the last one closed a window ago (60 minutes: fixed, not a setting), and its harness reports no
// busy session. It then stops listening without cutting a connection (systemd keeps the socket, so a client that comes
// meanwhile waits in its queue and starts the service again) and calls `onIdle`, which stops what the service runs and
// exits 0: under `Restart=on-failure` that is no restart. Plain Node, no dependency; a harness carries it in its kit
// (scripts/dev/kit.mjs).
import type { Server, Socket } from "node:net";

/** The idle window, in minutes (fixed, not a setting). */
export const IDLE_MINUTES = 60;

/** The checks in a window: an idle service ends at most a sixth of the window late. */
export const CHECKS_PER_WINDOW = 6;

/**
 * The window in ms: `ABOX_IDLE_MINUTES` when it is a positive number (tests and smokes only, fractions too; never a
 * setting of the box), else `IDLE_MINUTES`.
 */
export function idleWindowMs(env: Record<string, string | undefined>): number {
  const asked = Number(env.ABOX_IDLE_MINUTES ?? "");
  const minutes = (env.ABOX_IDLE_MINUTES ?? "").trim() !== "" && Number.isFinite(asked) && asked > 0 ? asked : IDLE_MINUTES;
  return Math.round(minutes * 60_000);
}

/** The time and a repeating timer: the system's, or a test's. */
export interface IdleClock {
  now(): number;
  /** Calls `fn` every `ms` until the returned function is called; the timer keeps no process alive. */
  every(ms: number, fn: () => void): () => void;
}

export const SYSTEM_CLOCK: IdleClock = {
  now: () => Date.now(),
  every: (ms, fn) => {
    const timer = setInterval(fn, ms);
    timer.unref();
    return () => clearInterval(timer);
  },
};

export interface IdleOptions {
  /** The window, in ms (`idleWindowMs`). */
  windowMs: number;
  /** Whether the harness has a session at work (a turn running): never idle while it has. A throw counts as busy. */
  busy(): boolean | Promise<boolean>;
  /** Called once, after the listener closed (no connection was open, so none is cut). */
  onIdle(): void;
  clock?: IdleClock;
}

export interface IdleWatch {
  /** One check now; true when it found the service idle (the listener is closing, `onIdle` follows). */
  check(): Promise<boolean>;
  /** Ends the checks (the service stops for another reason). */
  stop(): void;
}

/** Watches `server`'s connections from now: the window starts at the call (a service started by a connection). */
export function watchIdle(server: Server, options: IdleOptions): IdleWatch {
  const clock = options.clock ?? SYSTEM_CLOCK;
  let open = 0;
  let last = clock.now();
  let done = false;
  let checking = false;
  const onConnection = (socket: Socket): void => {
    open += 1;
    last = clock.now();
    socket.once("close", () => {
      open -= 1;
      last = clock.now();
    });
  };
  server.on("connection", onConnection);
  const quiet = (): boolean => !done && open === 0 && clock.now() - last >= options.windowMs;
  let cancel = (): void => {};
  const stop = (): void => {
    done = true;
    cancel();
    server.off("connection", onConnection);
  };
  const check = async (): Promise<boolean> => {
    if (checking || !quiet()) return false;
    checking = true;
    let busy: boolean;
    try {
      busy = await options.busy();
    } catch {
      busy = true;
    } finally {
      checking = false;
    }
    // a client may have come while the harness answered
    if (busy || !quiet()) return false;
    stop();
    // no connection is open: close() cuts none, and stops taking new ones (systemd queues them for the next start)
    server.close(() => options.onIdle());
    return true;
  };
  cancel = clock.every(Math.max(1, Math.floor(options.windowMs / CHECKS_PER_WINDOW)), () => void check());
  return { check, stop };
}
