// The claude-code extension's data hooks, run as the agents: the sessions in their home, never
// ~/.claude/.credentials.json. The harness's unit is stopped around a restore and runs during a backup. Each data folder
// is a mount of its own in the hook's sandbox: its content is replaced, never the folder.
import { copyFileSync, cpSync, lstatSync, mkdirSync, readdirSync, renameSync, rmSync } from "node:fs";
import { join } from "node:path";

type Env = Record<string, string | undefined>;
type Say = (line: string) => void;

/** The service's own folder below the agents' home (the manifest's HARNESS_STATE_DIR); a restore keeps there what it replaces. */
const STATE = ".local/share/abox/claude-code";

/** The data the sessions hold, below the agents' home: the service's own and Claude Code's transcripts. */
const DATA = [STATE, ".claude/projects"];

/** KEPT.STAMP/ in STATE: what a restore replaced, by the folder it was in. No backup holds one. */
const KEPT = ".before-restore";

function agentsHome(env: Env): string {
  const home = env.ABOX_AGENTS_HOME ?? "";
  if (home === "") throw new Error("claude-code: no agents' account (ABOX_AGENTS_HOME)");
  return home;
}

const coded = (e: unknown, code: string): boolean => (e as NodeJS.ErrnoException | null)?.code === code;

/** The names in a folder but the kept copies; none for a missing folder, an error for one that cannot be read. */
function entries(dir: string): string[] {
  try {
    return readdirSync(dir).filter((name) => !name.startsWith(`${KEPT}.`));
  } catch (e) {
    if (coded(e, "ENOENT")) return [];
    throw e;
  }
}

/**
 * Copies a file or a folder; returns what it left out (links, pipes, sockets: an archive holds none). A file that goes
 * while the service runs is no error.
 */
function copy(from: string, to: string): string[] {
  const info = lstatSync(from, { throwIfNoEntry: false });
  if (info === undefined) return [];
  if (info.isDirectory()) {
    mkdirSync(to, { recursive: true, mode: 0o700 });
    return entries(from).flatMap((name) => copy(join(from, name), join(to, name)));
  }
  if (!info.isFile()) return [from];
  try {
    copyFileSync(from, to);
  } catch (e) {
    if (!coded(e, "ENOENT") || lstatSync(from, { throwIfNoEntry: false }) !== undefined) throw e;
  }
  return [];
}

export function backupTo(env: Env, dir: string | undefined, say: Say): void {
  if (!dir) throw new Error("claude-code: backup: no folder given");
  const home = agentsHome(env);
  for (const rel of DATA) {
    const from = join(home, rel);
    if (entries(from).length === 0) continue;
    const left = copy(from, join(dir, rel));
    if (left.length > 0) say(`left out of ~/${rel}: ${left.length} not a file or a folder (${left[0]})`);
    say(`backed up ~/${rel}`);
  }
}

/** Moves an entry, across mounts too. */
function move(from: string, to: string): void {
  try {
    renameSync(from, to);
  } catch (e) {
    if (!coded(e, "EXDEV")) throw e;
    cpSync(from, to, { recursive: true, verbatimSymlinks: true });
    rmSync(from, { recursive: true, force: true });
  }
}

export function restoreFrom(env: Env, dir: string | undefined, say: Say): void {
  if (!dir) throw new Error("claude-code: restore: no folder given");
  const home = agentsHome(env);
  const kept = join(home, STATE, `${KEPT}.${new Date().toISOString().replace(/[:.]/g, "-")}`);
  for (const rel of DATA) {
    const from = join(dir, rel);
    if (lstatSync(from, { throwIfNoEntry: false }) === undefined) continue;
    const to = join(home, rel);
    const now = entries(to);
    if (now.length > 0) mkdirSync(join(kept, rel), { recursive: true, mode: 0o700 });
    for (const name of now) move(join(to, name), join(kept, rel, name));
    copy(from, to);
    say(`restored ~/${rel}${now.length > 0 ? ` (what it replaced: ${join(kept, rel)})` : ""}`);
  }
}
