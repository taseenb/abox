import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { goldens, readJson, writeJson, startFakeServer, type Harness, harness, ledgerEvents, cleanup, deliverInitialBuild, sessionModels, connect } from "./e2e-harness.js";

goldens();

function setModel(h: Harness, model: string, small?: string): void {
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  const harness = (config.extensions ??= {}).opencode ??= {};
  harness.models = { ...harness.models, default: model };
  if (small !== undefined) harness.models.small = small;
  writeJson(join(h.dir, "config.json"), config);
}

test("V1: a variant on the default runs triage and lead with it; status.json shows it, the ledger keeps the model", async (t) => {
  const h = harness();
  const base = { providerID: "deepseek", id: "deepseek-flash" };
  const server = await startFakeServer(base, { variants: ["none", "low", "high", "max"] });
  cleanup(t, h, server);
  connect(h, server);
  setModel(h, "deepseek/deepseek-flash#max");

  await deliverInitialBuild(h);

  const max = { ...base, variant: "max" };
  assert.deepEqual(sessionModels(server), { triage: [max], lead: [max] });
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.models?.lead, "deepseek/deepseek-flash#max");
  assert.equal(status.models?.reviewer, "deepseek/deepseek-flash#max");
  assert.equal(ledgerEvents(h).find((event) => event.stage === "build_started")?.model, "deepseek/deepseek-flash");
  assert.equal(ledgerEvents(h).find((event) => event.stage === "triage_started")?.model, "deepseek/deepseek-flash");
});

test("V5: a small model with a known variant, and a default without one, start work with no variant on the sessions", async (t) => {
  const h = harness();
  const base = { providerID: "deepseek", id: "deepseek-flash" };
  const server = await startFakeServer(base, { variants: ["low", "max"] });
  cleanup(t, h, server);
  connect(h, server);
  setModel(h, "deepseek/deepseek-flash", "deepseek/deepseek-flash#low");

  await deliverInitialBuild(h);

  // no variant key at all on a session whose model names none
  assert.deepEqual(sessionModels(server), { triage: [base], lead: [base] });
});
