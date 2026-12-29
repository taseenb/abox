/** The rig of the e2e family RL (e2e-rl-*): the review-limit steers and the pull request's body. */
import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { FakeServer, Harness } from "./e2e-harness.js";

/** The review-limit steers the lead received. */
export function limitSteers(server: FakeServer): Array<Record<string, any>> {
  return server.steerAttempts.filter((attempt) => /Review limit reached/.test(String(attempt.text)));
}

export function prBody(h: Harness): string {
  return readFileSync(join(h.dir, "pr-body.txt"), "utf8");
}
