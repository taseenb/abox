// The opencode extension's data hooks, run as the agents: OpenCode's two databases in their home, side by side:
// opencode.db (OPENCODE_DB: the runs' sessions) and ask.db (the sessions of `abox ask`: src/server.ts, askEnv). The
// harness's unit, whose child the ask's server is, is stopped around a restore and runs during a backup.
//
// backup: SQLite's online backup of each into the folder given, under its name; nothing for one that is missing, and an
// error when one cannot be read. restore: each database in the folder replaces the box's, the current one kept as
// NAME.before-restore (.STAMP when one exists: nothing is deleted); one that the folder lacks stays as it is.
//
// ask.db holds only questions and answers, so one that is damaged stops neither: a warning says it, a backup leaves it
// out, and a restore leaves the box's as it is.
import { backup as sqliteBackup, DatabaseSync } from "node:sqlite";
import { chmodSync, copyFileSync, existsSync, lstatSync, mkdirSync, renameSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { pathToFileURL } from "node:url";

type Env = Record<string, string | undefined>;

/** The main database below the agents' home (the manifest's data.dirs and the service's OPENCODE_DB). */
export const DB_REL = ".local/share/abox/opencode/opencode.db";
const ASK = "ask.db";
const NAMES = ["opencode.db", ASK];
const SIDES = ["", "-wal", "-shm"];

function folder(env: Env): string {
  const home = env.ABOX_AGENTS_HOME ?? "";
  if (home === "") throw new Error("opencode: no agents' account (ABOX_AGENTS_HOME)");
  return dirname(join(home, DB_REL));
}

/** Why a copy that nothing writes is not a sound database; null: it is. (`immutable`: no -wal or -shm made beside it.) */
function damageOf(file: string): string | null {
  const url = pathToFileURL(file);
  url.searchParams.set("immutable", "1");
  try {
    const db = new DatabaseSync(url, { readOnly: true });
    try {
      const { quick_check: found } = db.prepare("PRAGMA quick_check(1)").get() as { quick_check: string };
      return found === "ok" ? null : found.replace(/\s+/g, " ");
    } finally {
      db.close();
    }
  } catch (error) {
    return reasonOf(error);
  }
}

const reasonOf = (error: unknown): string => (error instanceof Error ? error.message : String(error));

/** SQLite's online backup of one database into `out`. */
async function copyOf(from: string, out: string): Promise<void> {
  if (!lstatSync(from).isFile()) throw new Error(`opencode: ${from} is not a regular file`);
  const db = new DatabaseSync(from, { readOnly: true });
  try {
    await sqliteBackup(db, out);
  } finally {
    db.close();
  }
  chmodSync(out, 0o600);
}

export async function backupTo(env: Env, dir: string | undefined, say: (line: string) => void): Promise<void> {
  if (!dir) throw new Error("opencode: backup: no folder given");
  let found = false;
  for (const name of NAMES) {
    const from = join(folder(env), name);
    // an unreadable folder throws here: only a missing database is nothing to back up
    if (lstatSync(from, { throwIfNoEntry: false }) === undefined) continue;
    found = true;
    const out = join(dir, name);
    if (name === ASK) {
      const damage = await copyOf(from, out).then(() => damageOf(out), reasonOf);
      if (damage !== null) {
        rmSync(out, { force: true });
        say(`warning: ${from} is damaged, so the backup leaves it out: ${damage}`);
        continue;
      }
    } else await copyOf(from, out);
    say(`backup ok: ${out}`);
  }
  if (!found) say("no OpenCode database: nothing to back up");
}

export function restoreFrom(env: Env, dir: string | undefined, say: (line: string) => void, now: () => Date = () => new Date()): void {
  if (!dir) throw new Error("opencode: restore: no folder given");
  const names = NAMES.filter((name) => existsSync(join(dir, name)));
  if (names.length === 0) {
    say("no OpenCode database in the backup: nothing restored");
    return;
  }
  const home = folder(env);
  mkdirSync(home, { recursive: true, mode: 0o700 });
  for (const name of names) {
    const to = join(home, name);
    const damage = name === ASK ? damageOf(join(dir, name)) : null;
    if (damage !== null) {
      say(`warning: the backup's ${name} is damaged, so it is not restored, and the box's stays as it is: ${damage}`);
      continue;
    }
    let kept = `${to}.before-restore`;
    if (existsSync(kept)) kept += `.${now().toISOString().replace(/[-:]/g, "").replace(/\.\d+Z$/, "Z")}`;
    for (const side of SIDES) if (existsSync(to + side)) renameSync(to + side, kept + side);
    copyFileSync(join(dir, name), to);
    chmodSync(to, 0o600);
    say(`restored OpenCode's ${name} (the one it replaced: ${existsSync(kept) ? kept : "none"})`);
  }
}
