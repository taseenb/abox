import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { OwnDir } from "../src/observe/own.js";
import { TrailWriter } from "../src/run/trail.js";
import { R_DELIVERED, R_RETRY, sampleLedger } from "./ledger-fixture.js";
import { fixtureServer } from "./trail-fake.js";
import { trailSessions } from "./transcripts.js";

/** A state directory for the observe and web tests: the sample ledger and trails written by the real `TrailWriter`. */
export interface TestState {
  root: string;
  stateDir: string;
  indexDir: string;
  own: OwnDir;
  writeTrail(runId: string, options?: { maxBytes?: number; repo?: string; issue?: number }): Promise<void>; // issue: the thread's number
  cleanup(): void;
}

export const SECRET = "ghp_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8";

export function makeState(options: { ledger?: string | null } = {}): TestState {
  const root = mkdtempSync(join(tmpdir(), "abox-web-test-"));
  const stateDir = join(root, "state");
  const indexDir = join(root, "state", "web");
  mkdirSync(stateDir, { recursive: true });
  if (options.ledger !== null) writeFileSync(join(stateDir, "runs.jsonl"), options.ledger ?? sampleLedger());
  const state: TestState = {
    root,
    stateDir,
    indexDir,
    own: new OwnDir(indexDir),
    async writeTrail(runId, opts = {}) {
      const server = fixtureServer();
      const writer = new TrailWriter({
        dir: join(stateDir, "trails"),
        secrets: () => [SECRET],
        log: () => undefined,
        ...(opts.maxBytes ? { maxBytes: opts.maxBytes } : {}),
      });
      await writer.pump(
        { run_id: runId, thread: `${opts.repo ?? "acme/web"}#${opts.issue ?? 7}`, repo: opts.repo ?? "acme/web" },
        trailSessions().map((s) => ({ id: s.id, agent: s.agent, parent: s.parent, model: s.model })),
        server.runtime,
        true,
      );
    },
    cleanup() {
      rmSync(root, { recursive: true, force: true });
    },
  };
  return state;
}

export async function sampleState(): Promise<TestState> {
  const state = makeState();
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  await state.writeTrail(R_RETRY, { issue: 8 });
  return state;
}
