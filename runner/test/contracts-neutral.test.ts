// agentd's daemon and run modules and its seams (contracts.ts) talk to the agents' harness only through agent-harness@1's
// neutral types (contracts/agent-harness@1/types.ts): none of them imports the OpenCode client or its types. The
// OpenCode mapping is the opencode extension's.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";

const SRC = join(import.meta.dirname, "..", "src");

function files(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? files(join(dir, entry.name)) : entry.name.endsWith(".ts") ? [join(dir, entry.name)] : []);
}

const NEUTRAL = [...files(join(SRC, "daemon")), ...files(join(SRC, "run")), join(SRC, "contracts.ts")];

test("no daemon or run module, nor contracts.ts, imports @opencode/client", () => {
  const offenders = NEUTRAL.filter((file) => /from\s+["']@opencode\/client["']/.test(readFileSync(file, "utf8")));
  assert.deepEqual(offenders.map((file) => relative(SRC, file)), []);
});
