// The harness's unit in the runner: agentd and the web read it from their unit's environment
// (ABOX_HARNESS_UNIT, which the apply renders from the active harness's manifest: __ABOX_HARNESS_UNIT__), never a name
// the runner holds. The web's health shows it; the owed file's order puts it first.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { envOptions } from "../src/agentd-env.js";
import { readRestartOwed } from "../src/daemon/restartowed.js";
import { harnessUnitOf } from "../src/config.js";
import { health } from "../src/observe/health.js";

const SHOW = "ActiveState=active\nSubState=running\nActiveEnterTimestamp=n/a\n";

test("the harness's unit is the environment's, a unit name or none", () => {
  assert.equal(harnessUnitOf({ ABOX_HARNESS_UNIT: "abox-claude-code.service" }), "abox-claude-code.service");
  assert.equal(harnessUnitOf({ ABOX_HARNESS_UNIT: "abox-stubharness-agent.service" }), "abox-stubharness-agent.service");
  for (const junk of [undefined, "", "sshd.service", "abox-x.service; rm -rf /", "abox-../x.service", "abox-claude-code.socket"]) {
    assert.equal(harnessUnitOf({ ABOX_HARNESS_UNIT: junk }), "", String(junk));
  }
  assert.equal(envOptions({ ABOX_HARNESS_UNIT: "abox-claude-code.service" }).harnessUnit, "abox-claude-code.service");
  assert.equal(envOptions({}).harnessUnit, "");
});

test("the web's health shows the harness's unit, its manifest's, first", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-health-unit-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const instance = join(dir, "instance.json");
  const shown: string[] = [];
  const deps = (harnessUnit: string) => ({ stateDir: dir, configPath: join(dir, "config.json"), pausedPath: join(dir, "STANDBY"), instancePath: instance,
    harnessUnit, systemctl: async (unit: string) => { shown.push(unit); return SHOW; } });
  for (const unit of ["abox-claude-code.service", "abox-stubharness-agent.service"]) {
    // the core's units, as the instance manifest lists them (the harness's unit is its extension's record's)
    writeFileSync(instance, JSON.stringify({ units: ["abox-agentd.service", "abox-web.service"] }));
    const view = await health(deps(unit));
    assert.deepEqual(view.units.map((u) => u.name), [unit, "abox-agentd.service", "abox-web.service"]);
    // no instance manifest: the harness's, agentd's and the web's
    rmSync(instance);
    assert.deepEqual((await health(deps(unit))).units.map((u) => u.name), [unit, "abox-agentd.service", "abox-web.service"]);
  }
  assert.ok(!shown.includes("abox-opencode.service"), shown.join(" "));
  // a box with no harness shows the core's
  assert.deepEqual((await health(deps(""))).units.map((u) => u.name), ["abox-agentd.service", "abox-web.service"]);
  // the server agentd's runs connect to is the default harness's: the view names it (none: absent)
  assert.equal((await health({ ...deps("abox-claude-code.service"), harness: "claude-code" })).server.harness, "claude-code");
  assert.ok(!("harness" in (await health(deps(""))).server));
});

test("the owed file says the harness's unit first", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-owed-unit-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "restart-owed");
  writeFileSync(file, JSON.stringify({ units: [{ unit: "abox-agentd.service" }, { unit: "docker.service", as: "agents" }, { unit: "abox-claude-code.service" }] }));
  assert.deepEqual(readRestartOwed(file, "abox-claude-code.service"), ["abox-claude-code.service", "abox-agentd.service", "docker (agents)"]);
});
