// A provider's listener. On a box systemd hands each contract's socket in (LISTEN_PID, LISTEN_FDS from fd 3,
// LISTEN_FDNAMES = the contract's slug: trigger-1, repo-host-1, memory-1); `listen(server, name, path)` serves the one
// named `name`, else makes `path` beside it and renames it over, mode 0666, so a client never meets it half made. The
// three variables are read once and removed from the environment, so a child never takes them for its own.
import { chmodSync, lstatSync, renameSync, rmSync, unlinkSync } from "node:fs";
import type { Server } from "node:net";

export interface Listening {
  /** Where it listens: `fd N (NAME)` or the path. */
  at: string;
  /** Removes the path while it is still this listener's (nothing for systemd's socket); after the server closed. */
  release(): void;
}

let passed: ReadonlyMap<string, number> | undefined;
let made = 0;

function passedFds(): ReadonlyMap<string, number> {
  if (passed !== undefined) return passed;
  const { LISTEN_FDS: count, LISTEN_PID: pid, LISTEN_FDNAMES: names } = process.env;
  delete process.env.LISTEN_FDS;
  delete process.env.LISTEN_PID;
  delete process.env.LISTEN_FDNAMES;
  const fds = new Map<string, number>();
  if (pid === String(process.pid)) {
    const list = (names ?? "").split(":");
    for (let i = 0; i < Number(count ?? 0); i++) fds.set(list[i] ?? "", 3 + i);
  }
  passed = fds;
  return fds;
}

function bind(server: Server, at: { fd: number } | { path: string }): Promise<void> {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(at, () => {
      server.off("error", reject);
      resolve();
    });
  });
}

export async function listen(server: Server, name: string, path: string): Promise<Listening> {
  const fd = passedFds().get(name);
  if (fd !== undefined) {
    await bind(server, { fd });
    return { at: `fd ${fd} (${name})`, release: () => {} };
  }
  // a name of this process's and this call's: Node unlinks the name a server was bound to when it closes, so a name
  // used twice in one process (the e2e suite serves one after another) would remove a newer socket being made
  made += 1;
  const fresh = `${path}.${process.pid}.${made}.new`;
  rmSync(fresh, { force: true });
  await bind(server, { path: fresh });
  chmodSync(fresh, 0o666);
  renameSync(fresh, path);
  const { dev, ino } = lstatSync(path);
  return {
    at: path,
    release: () => {
      try {
        const now = lstatSync(path);
        if (now.dev === dev && now.ino === ino) unlinkSync(path);
      } catch {
        // gone already
      }
    },
  };
}
