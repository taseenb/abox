/**
 * A local stand-in for abox-workspace.socket: a UNIX socket that serves each connection with the workspace helper, in
 * this process or by starting the real entry as systemd's Accept=yes does.
 */
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type Server, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { serve, type HelperOptions } from "../src/workspaced.js";

const here = dirname(fileURLToPath(import.meta.url));
const runnerRoot = join(here, "..");

export interface HelperServer {
  socket: string;
  served(): number;
  close(): Promise<void>;
}

export function listenHelper(socket: string, options: HelperOptions): { close(): void } {
  const open = new Set<Socket>();
  const server = createServer((conn) => {
    open.add(conn);
    conn.on("close", () => open.delete(conn));
    conn.on("error", () => undefined);
    void serve(conn, conn, { log: () => undefined, ...options });
  });
  server.listen(socket);
  server.unref();
  return {
    close: () => {
      for (const conn of open) conn.destroy();
      server.close();
    },
  };
}

export async function startHelper(
  options: HelperOptions & { spawnEntry?: boolean; env?: NodeJS.ProcessEnv },
): Promise<HelperServer> {
  const dir = mkdtempSync(join(tmpdir(), "abox-wsock-"));
  const socket = join(dir, "s");
  let count = 0;
  const open = new Set<Socket>();
  const server: Server = createServer((conn) => {
    count += 1;
    open.add(conn);
    conn.on("close", () => open.delete(conn));
    if (options.spawnEntry) {
      const child = spawn(join(runnerRoot, "node_modules", ".bin", "tsx"), [join(runnerRoot, "src", "workspaced.ts")], {
        stdio: [conn, conn, "inherit"],
        env: { ...(options.env ?? process.env), ABOX_WORKSPACE_ROOT: options.root },
      });
      child.on("exit", () => conn.destroy());
      return;
    }
    conn.on("error", () => undefined);
    void serve(conn, conn, { log: () => undefined, ...options });
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  return {
    socket,
    served: () => count,
    close: async () => {
      for (const conn of open) conn.destroy();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      rmSync(dir, { recursive: true, force: true });
    },
  };
}
