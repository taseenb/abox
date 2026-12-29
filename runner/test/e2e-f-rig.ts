/** The rig of the e2e family F (e2e-f-*): a daemon whose output is kept, the run's progress stamp. */
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";

import { type Harness, currentState, spawnAgentd, runUntil } from "./e2e-harness.js";

export const TOKEN_HINT = "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.";

export function startDaemon(h: Harness, procs: ChildProcess[]): { output: () => string } {
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });
  child.stderr?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });
  return { output: () => output };
}

export async function progressAfter(h: Harness, ticks: number): Promise<string> {
  await runUntil(h, () => false, ticks);
  const stamp = currentState(h).active?.last_progress_at;
  assert.equal(typeof stamp, "string", "the active run has no progress stamp");
  return String(stamp);
}
