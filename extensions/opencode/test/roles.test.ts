// OpenCode's reading of the core's roles: a role's `tools` is read, write or none (extensions/opencode/src/agents.ts);
// triage (`tools: none`) renders as an agent that denies every action, as Claude gives it no tool. (The run's
// override reaching the builders whole is runner/test/run-model-override.test.ts: it reads the runner's @opencode/schema.)
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { renderAgent } from "../src/agents.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const role = (tools: string) => `---\nrole: x\ndescription: d\ntools: ${tools}\n---\nthe prompt\n`;

test("renderAgent: a role's tools are read, write or none; any other value is refused", () => {
  for (const tools of ["read", "write", "none"]) assert.equal(renderAgent(role(tools), "---\nmode: primary\n---\n"), "---\ndescription: d\nmode: primary\n---\nthe prompt\n");
  assert.throws(() => renderAgent(role("maybe"), "---\n---\n"), /tools must be read, write or none/);
});

test("the triage agent (tools: none) denies every action and allows none", () => {
  const roleFile = readFileSync(join(ROOT, "config", "roles", "triage.md"), "utf8");
  assert.match(roleFile, /^tools: none$/m);
  const out = renderAgent(roleFile, readFileSync(join(ROOT, "extensions", "opencode", "config", "agents", "triage.md"), "utf8"));
  const front = out.slice(0, out.indexOf("\n---\n", 3));
  assert.match(front, /permissions:\n {2}- action: "\*"\n {4}resource: "\*"\n {4}effect: deny$/);
  assert.doesNotMatch(front, /effect: allow/);
});
