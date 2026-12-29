// The opencode extension's session config against the pinned OpenCode v2 schema (the case of
// extensions/opencode/test/session.test.ts that needs the core's checkConfig, runner/src/configcheck.ts, the ajv the
// runner ships): every render case's session config (cli/testdata/render) passes it.
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { test } from "node:test";

import { SESSION_FILE } from "../../extensions/opencode/src/session.ts";
import { checkConfig } from "../src/configcheck.ts";

const REPO = join(import.meta.dirname, "..", "..");
const SCHEMA = readFileSync(join(REPO, "extensions", "opencode", "config", "opencode.schema.json"), "utf8");
// a case holds the files that differ from plain's
const CASES = join(REPO, "cli", "testdata", "render");
const DIR = "/etc/abox/opencode";

function walk(dir: string, out: Record<string, string> = {}, top = dir): Record<string, string> {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out, top);
    else out[relative(top, p)] = readFileSync(p, "utf8");
  }
  return out;
}

for (const name of readdirSync(CASES).sort()) {
  const files = walk(join(CASES, name), walk(join(CASES, "plain")));
  test(`session: case ${name}: the session config passes the pinned OpenCode v2 schema`, () => {
    assert.deepEqual(checkConfig(`${DIR}/${SESSION_FILE}`, files[SESSION_FILE] as string, SCHEMA), []);
  });
}
