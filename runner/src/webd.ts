#!/usr/bin/env tsx
import { readFileSync } from "node:fs";
import { hostname } from "node:os";
import { dirname, join } from "node:path";

import { harnessOf, harnessUnitOf } from "./config.js";
import { extOpsPath } from "./extensions.js";
import { extensionsPath } from "./notices.js";
import { AROUND } from "./observe/around.js";
import { readLimits } from "./observe/health.js";
import { Index } from "./observe/index.js";
import { OwnDir } from "./observe/own.js";
import { errorMessage, nowIso } from "./util.js";
import { Operations } from "./web/admin.js";
import { Auth } from "./web/auth.js";
import { boxIdentity } from "./web/box.js";
import { createWebServer } from "./web/server.js";

// The web server: a view of one box on `127.0.0.1`. It reads the state directory, the ledger and the trails, writes
// only inside `ABOX_WEB_INDEX_DIR`, holds no credential, and has no switch that turns the login off.

const HOME = process.env.HOME ?? "";
const TREE = process.env.ABOX_TREE ?? "/opt/abox";
const PORT = Number(process.env.ABOX_WEB_PORT ?? 49381);
const STATE_DIR = process.env.ABOX_WEB_STATE ?? join(HOME, ".local/state/abox");
const INDEX_DIR = process.env.ABOX_WEB_INDEX_DIR ?? join(STATE_DIR, "web");
const GRANTS_DIR = process.env.ABOX_WEB_GRANTS ?? "/etc/abox/web/grants";
const STATIC_DIR = process.env.ABOX_WEB_STATIC ?? join(TREE, "web");
const CONFIG_PATH = process.env.ABOX_AGENTD_CONFIG ?? "/etc/abox/config.json";
const PAUSED_PATH = process.env.ABOX_AGENTD_STANDBY ?? "/etc/abox/STANDBY";
const INSTANCE_PATH = process.env.ABOX_INSTANCE ?? "/etc/abox/instance.json";
// The extensions' pages sit beside the instance manifest (`{Etc}/pages/<id>`), as their summary does.
const PAGES_DIR = join(dirname(INSTANCE_PATH), "pages");
const ADMIN_SOCKET = process.env.ABOX_ADMIN_SOCKET ?? "/run/abox-admin/socket";
// Both are in /run, of the secrets proxy and of the person's sessions.
const AROUND_PATHS = { requests: process.env.ABOX_WEB_REQUESTS ?? AROUND.requests, sessions: process.env.ABOX_WEB_SESSIONS ?? AROUND.sessions };
// `stdin` on a box: systemd holds the port (`abox-web.socket`) and the listening socket is fd 0 (fd 3 would not survive
// tsx's child). Unset, the server binds the port itself.
const LISTEN = process.env.ABOX_WEB_LISTEN ?? "";

function log(event: Record<string, unknown>): void {
  process.stdout.write(`${JSON.stringify({ ts: nowIso(), ...event })}\n`);
}

function version(): string {
  try {
    return readFileSync(join(TREE, "VERSION"), "utf8").trim().slice(0, 40) || "unknown";
  } catch {
    return "unknown";
  }
}

async function main(): Promise<number> {
  if (!Number.isInteger(PORT) || PORT < 1 || PORT > 65535) {
    log({ level: "error", msg: "ABOX_WEB_PORT is not a port", value: process.env.ABOX_WEB_PORT });
    return 1;
  }
  if (LISTEN !== "" && LISTEN !== "stdin") {
    log({ level: "error", msg: "ABOX_WEB_LISTEN is not stdin", value: LISTEN });
    return 1;
  }
  const own = new OwnDir(INDEX_DIR);
  const index = new Index({
    stateDir: STATE_DIR,
    dir: own,
    retentionDays: () => readLimits(CONFIG_PATH)?.trail_retention_days ?? null,
  });
  if (index.rebuilt) log({ level: "info", msg: "the index was built from scratch", path: index.path });
  const auth = new Auth({ grantsDir: GRANTS_DIR, own, log });
  const abox = version();
  const web = createWebServer({
    port: PORT,
    listenFd: LISTEN === "stdin" ? 0 : undefined,
    staticDir: STATIC_DIR,
    pagesDir: PAGES_DIR,
    version: abox,
    box: boxIdentity(INSTANCE_PATH, hostname()),
    auth,
    ops: new Operations({ socketPath: ADMIN_SOCKET, log }),
    extOpsPath: extOpsPath(),
    log,
    api: { index, stateDir: STATE_DIR, configPath: CONFIG_PATH, extensionsPath: extensionsPath(), around: AROUND_PATHS, healthDeps: { pausedPath: PAUSED_PATH, instancePath: INSTANCE_PATH, harnessUnit: harnessUnitOf(process.env), harness: harnessOf(process.env) } },
  });

  try {
    await web.start();
  } catch (error) {
    log({ level: "error", msg: "could not start", error: errorMessage(error) });
    index.close();
    return 1;
  }

  // The stop is in place before the ready line: a supervisor may signal the moment it reads it, and a SIGTERM with no
  // handler yet takes its default action (killed, not stopped).
  let stopping = false;
  let stopped!: (code: number) => void;
  const done = new Promise<number>((resolve) => (stopped = resolve));
  const stop = (signal: string): void => {
    stopping = true;
    log({ level: "info", msg: "stopping", signal });
    void web.stop().then(() => {
      index.close();
      stopped(0);
    });
  };
  process.once("SIGTERM", () => stop("SIGTERM"));
  process.once("SIGINT", () => stop("SIGINT"));

  log({
    level: "info",
    msg: "web listening",
    address: `127.0.0.1:${PORT}`,
    socket: LISTEN === "stdin" ? "stdin" : "bound",
    version: abox,
    state: STATE_DIR,
    static: STATIC_DIR,
  });

  // A first start over a big trails directory reads it in short slices between requests, newest runs first.
  const catchUp = (): void => {
    if (stopping) return;
    try {
      index.sync(true);
    } catch (error) {
      log({ level: "error", msg: "the index could not catch up", error: errorMessage(error) });
      return;
    }
    if (index.catchingUp) setTimeout(catchUp, 100).unref();
  };
  setTimeout(catchUp, 0).unref();
  return done;
}

main().then(
  (code) => process.exit(code),
  (error: unknown) => {
    log({ level: "error", msg: "web server failed", error: errorMessage(error) });
    process.exit(1);
  },
);
