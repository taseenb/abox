/**
 * The opencode extension's service: agent-harness@1 over HTTP/1.1 on a Unix socket (systemd's agent-harness-1, else its
 * argument), and `opencode serve` on the loopback as its child (one unit):
 *
 *   node src/server.ts SOCKET
 *
 * The child is OPENCODE_SERVER_COMMAND (default bin/opencode-server-wrapper; "none": a server already running, tests),
 * reached at ABOX_HARNESS_URL with the password `opencode_server_password`. The child ending ends the service (systemd
 * restarts it: a new `instance`); SIGTERM and SIGINT stop the child, then close the socket. It takes its socket's
 * connections once the child answers (`untilAnswers`, within READY_WAIT_MS): systemd holds the one that started it
 * meanwhile, so a first use meets a ready server, not `unavailable`. Idle (the kit's idle.ts: no
 * request for the window, no session it prompted at work) it stops taking requests, stops the child and exits 0. A HarnessError keeps its
 * kind and status, anything else is `unavailable` (503). The log is the journal: one JSON line per failed request, the
 * password never in it.
 *
 * The ask has a server of its own, bare (askserver.ts): a second child, the same command with the ask's
 * environment (`askEnv`: port ASK_PORT, the configuration folder's `ask/`, its own database), reached at ABOX_ASK_URL
 * (default the loopback's ASK_PORT), started on the first ask, stopped when idle and with the service. Its end never
 * ends the service. With no child ("none") the one server answers the ask too.
 */
import { type ChildProcess, spawn } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { idleWindowMs } from "../contracts/agent-harness@1/idle.ts";
import { type Log, serve, type Serving } from "../contracts/agent-harness@1/serve.ts";
import { exitAfterFlush, isMain } from "../contracts/lib/serve.ts";
import { inprocOpenCode } from "./adapter.ts";
import { ASK_DIR } from "./askconfig.ts";
import { ASK_IDLE_MS, askServer } from "./askserver.ts";
import { eventFeed } from "./events.ts";
import { loadClient, makeClient } from "./opencode.ts";
import { runModelsFile } from "./runmodels.ts";
import { handoffsFile } from "./handoff.ts";

const DEFAULT_PORT = "49380";
/** The ask's server's loopback port (the box's block, cli/internal/box/ports.go). */
const ASK_PORT = "49385";
/** The service's configuration folder when its unit names none (extension.json's OPENCODE_CONFIG_DIR). */
const CONFIG_DIR = "/etc/abox/opencode";
const CHILD_STOP_MS = 20_000;
/** How long the service waits for its child to answer before it serves anyway (each request then `unavailable`). */
const READY_WAIT_MS = 30_000;
const READY_POLL_MS = 100;
/** An error's text: its name before its message. */
export function errorMessage(error: unknown): string {
  if (error instanceof Error) {
    const name = error.name && error.name !== "Error" ? error.name : "";
    const message = error.message || "";
    if (message) return name && !message.startsWith(name) ? `${name}: ${message}` : message;
    return name || String(error);
  }
  if (error && typeof error === "object") {
    const tagged = error as { _tag?: unknown; message?: unknown };
    if (typeof tagged._tag === "string" && tagged._tag) return tagged._tag;
    if (typeof tagged.message === "string" && tagged.message) return tagged.message;
  }
  return String(error);
}

/**
 * Whether `probe` answers within `withinMs`: asked again every `pollMs` while it throws, each try bounded by the time
 * left; false once the time is up or `gone` says to stop waiting (the child ended, the service is stopping).
 */
export async function untilAnswers(
  probe: () => Promise<unknown>,
  options: { withinMs: number; pollMs: number; gone?: () => boolean; now?: () => number; sleep?: (ms: number) => Promise<void> },
): Promise<boolean> {
  const now = options.now ?? Date.now;
  const sleep = options.sleep ?? ((ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms).unref()));
  const end = now() + options.withinMs;
  for (;;) {
    if (options.gone?.()) return false;
    const left = end - now();
    if (left <= 0) return false;
    const late = Symbol("late");
    const answer = await Promise.race([probe().then(() => true, () => false), sleep(left).then(() => late)]);
    if (answer === true) return true;
    if (answer === late || now() >= end) return false;
    await sleep(Math.min(options.pollMs, Math.max(0, end - now())));
  }
}

/**
 * Where the ask's private folder is (ask.ts askFolder): beside the harness's database (the service's OPENCODE_DB, in its
 * data folder under the agents' home, never under a repository), else the same place in HOME, else the temporary folder.
 */
export function askRoot(env: NodeJS.ProcessEnv): string {
  if (env.OPENCODE_DB) return join(dirname(env.OPENCODE_DB), "ask");
  if (env.HOME) return join(env.HOME, ".local", "share", "abox", "opencode", "ask");
  return join(tmpdir(), "abox-opencode-ask");
}

/**
 * The ask's server's environment: the service's (the unit's credentials folder with it: the wrapper reads the provider
 * keys and the password there), its port, the configuration folder's `ask/` (askconfig.ts), a database of its own beside
 * the shared one's, and no ~/.claude/CLAUDE.md (OpenCode reads it unless told not to).
 */
export function askEnv(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  return {
    ...env,
    ABOX_HARNESS_PORT: ASK_PORT,
    OPENCODE_CONFIG_DIR: join(env.OPENCODE_CONFIG_DIR || CONFIG_DIR, ASK_DIR),
    ...(env.OPENCODE_DB ? { OPENCODE_DB: join(dirname(env.OPENCODE_DB), "ask.db") } : {}),
    OPENCODE_DISABLE_CLAUDE_CODE: "1",
  };
}

/** The server password: the unit's credential, else the environment's (a run by hand); taken out of the environment. */
function passwordOf(env: NodeJS.ProcessEnv): string {
  const dir = env.CREDENTIALS_DIRECTORY;
  const file = dir ? join(dir, "opencode_server_password") : "";
  const value = file !== "" && existsSync(file) ? readFileSync(file, "utf8").trim() : (env.OPENCODE_SERVER_PASSWORD ?? "").trim();
  delete env.OPENCODE_SERVER_PASSWORD;
  if (value === "") throw new Error("missing opencode_server_password credential");
  return value;
}

async function main(argv: readonly string[], env: NodeJS.ProcessEnv): Promise<void> {
  const [socket, ...rest] = argv;
  if (!socket || rest.length > 0) {
    process.stderr.write("usage: node src/server.ts SOCKET\n", () => process.exit(2));
    return;
  }
  const log: Log = (event) => void process.stdout.write(`${JSON.stringify(event)}\n`);
  const password = passwordOf(env);
  const url = env.ABOX_HARNESS_URL || `http://127.0.0.1:${env.ABOX_HARNESS_PORT || DEFAULT_PORT}`;
  const wrapper = fileURLToPath(new URL("../bin/opencode-server-wrapper", import.meta.url));
  const command = env.OPENCODE_SERVER_COMMAND || wrapper;
  let stopping = false;
  let child: ChildProcess | null = null;
  // the wrapper is the extension's shell script, run by sh whatever its mode in the installed folder
  const run = (childEnv: NodeJS.ProcessEnv): ChildProcess => command === wrapper
    ? spawn("/bin/sh", [wrapper], { stdio: ["ignore", "inherit", "inherit"], env: childEnv })
    : spawn(command, [], { stdio: ["ignore", "inherit", "inherit"], env: childEnv });
  // the children read the unit's credentials themselves (the wrapper: the provider keys and the password)
  const spawnEnv = { ...env };
  if (command !== "none") {
    child = run(spawnEnv);
    child.once("error", (error) => {
      log({ level: "error", msg: "the OpenCode server did not start", command, error: errorMessage(error) });
      exitAfterFlush(1);
    });
  }
  delete env.CREDENTIALS_DIRECTORY;
  const lib = await loadClient();
  const askUrl = env.ABOX_ASK_URL || `http://127.0.0.1:${ASK_PORT}`;
  const ask = command === "none" ? undefined : askServer({
    spawn: () => run(askEnv(spawnEnv)),
    client: () => makeClient(lib, askUrl, password),
    ready: (client, gone) => untilAnswers(() => client.server.info(), { withinMs: READY_WAIT_MS, pollMs: READY_POLL_MS,
      gone: () => gone() || stopping }),
    idleMs: ASK_IDLE_MS,
    log,
  });
  const harness = inprocOpenCode(makeClient(lib, url, password), { log, runModels: runModelsFile(env), handoffs: handoffsFile(env), askDir: askRoot(env),
    ...(ask === undefined ? {} : { askServer: ask, askEvents: eventFeed(askUrl, password) }) });
  const stopShared = async (): Promise<void> => {
    if (child !== null && child.exitCode === null && child.signalCode === null) {
      const exited = new Promise<void>((resolve) => child?.once("exit", () => resolve()));
      child.kill("SIGTERM");
      await Promise.race([exited, new Promise((resolve) => setTimeout(resolve, CHILD_STOP_MS).unref())]);
    }
  };
  const stopChild = async (): Promise<void> => {
    await Promise.all([stopShared(), ask?.stop()]);
  };
  let serving: Serving | null = null;
  const stop = async (code: number): Promise<void> => {
    await stopChild();
    await serving?.close();
    exitAfterFlush(code);
  };
  child?.once("exit", (code, signal) => {
    if (stopping) return;
    stopping = true;
    log({ level: "error", msg: "the OpenCode server ended: the service stops", code, signal });
    void stop(1);
  });
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      if (stopping) return;
      stopping = true;
      log({ level: "info", msg: "stopping", signal });
      void stop(0);
    });
  }
  // the socket's connections wait in its backlog (systemd's) until the child answers
  const started = Date.now();
  if (child !== null && !(await untilAnswers(() => harness.health(), { withinMs: READY_WAIT_MS, pollMs: READY_POLL_MS, gone: () => stopping }))) {
    if (stopping) return;
    log({ level: "warn", msg: "the OpenCode server did not answer: the service serves anyway", seconds: READY_WAIT_MS / 1000 });
  }
  const windowMs = idleWindowMs(env);
  serving = await serve({ socket, harness, log, secrets: [password], errorText: errorMessage, idle: { windowMs, busy: () => harness.busy(), onIdle: () => {
    if (stopping) return;
    stopping = true;
    log({ level: "info", msg: "idle: the service stops (its socket starts it again)", minutes: windowMs / 60_000 });
    void stopChild().then(() => exitAfterFlush(0));
  } } });
  log({ level: "info", msg: "listening", socket: serving.at, opencode: url, child: command === "none" ? null : command, readyMs: Date.now() - started });
}

if (isMain(import.meta.url)) {
  main(process.argv.slice(2), process.env).catch((error: unknown) => {
    process.stdout.write(`${JSON.stringify({ level: "error", msg: "the opencode extension stopped", error: errorMessage(error) })}\n`);
    exitAfterFlush(1);
  });
}
