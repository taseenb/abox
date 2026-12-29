/**
 * Whether systemd runs a unit, asked of systemd and never of the unit: a harness's service starts on its
 * first use and ends when idle, so asking it anything (its health, its models) would start it. agentd's model check of
 * the default harness waits while its unit is idle; the web's health view reads the same `systemctl show`.
 */
import { execFile } from "node:child_process";

/** The `ActiveState`s of a unit that runs or is starting: asking it then wakes nothing. */
const AWAKE: ReadonlySet<string> = new Set(["active", "activating", "reloading"]);

/** `systemctl show -p ActiveState --value UNIT` (it starts nothing). */
function activeStateOf(unit: string): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile("systemctl", ["show", "-p", "ActiveState", "--value", "--", unit], { timeout: 2000, maxBuffer: 16 * 1024 }, (error, stdout) => {
      if (error) reject(error);
      else resolve(stdout.trim());
    });
  });
}

/**
 * Whether `unit` runs now or is starting. A unit "" (none known: no harness unit rendered, a test) or a systemctl that
 * does not answer is taken as running: the caller asks it.
 */
export async function unitAwake(unit: string, activeState: (unit: string) => Promise<string> = activeStateOf): Promise<boolean> {
  if (unit === "") return true;
  try {
    return AWAKE.has(await activeState(unit));
  } catch {
    return true;
  }
}
