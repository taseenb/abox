import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, PASSWORD, readJson, startFakeServer, harness, mention, issueComments, lastStatusReply, currentState, ledgerEvents, cleanup, runAgentd, deliverInitialBuild, setRoles, sessionModels, connect, runUntil, startBuilding } from "./e2e-harness.js";

goldens();

const SPLIT_MODELS = {
  triage: "deepseek/deepseek-pro",
  lead: "deepseek/deepseek-flash",
  builder: "deepseek/deepseek-flash",
  reviewer: "deepseek/deepseek-flash",
  explorer: "deepseek/deepseek-flash",
};

test("a model that the server does not resolve claims no work, and the daemon stays up", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "opencode", id: "big-pickle" });
  cleanup(t, h, server);
  connect(h, server);

  // The server resolves a free model instead of the configured one: the daemon stays up, claims nothing and creates no
  // session.
  const result = await runAgentd(h.env, ["--once"]);
  assert.equal(result.code, 0, `${result.err}${result.out}`);
  assert.match(`${result.err}${result.out}`, /model mismatch/);
  assert.equal(server.sessions.size, 0);
  assert.equal(currentState(h).active, null);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.match(String(status.model_problem), /^model deepseek\/deepseek-flash cannot be used \(model mismatch/);
});

test("per-role models are reported in the PR body, the ledger and status.json", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { extraModels: [{ providerID: "deepseek", id: "deepseek-pro" }] },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  setRoles(h, { triage: "deepseek/deepseek-pro" });

  await deliverInitialBuild(h);

  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(
    body,
    /- Models: triage `deepseek\/deepseek-pro`, lead `deepseek\/deepseek-flash`, builder `deepseek\/deepseek-flash`, reviewer `deepseek\/deepseek-flash`/,
  );
  assert.doesNotMatch(body, /- Model: /);

  const events = ledgerEvents(h);
  assert.equal(events.find((event) => event.stage === "triage_started")?.model, "deepseek/deepseek-pro");
  assert.equal(events.find((event) => event.stage === "build_started")?.model, "deepseek/deepseek-flash");

  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.deepEqual(status.models, SPLIT_MODELS);
});

test("with one model for every role, status.json lists it per role and the PR body keeps `Model:`", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;

  await deliverInitialBuild(h);

  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- Model: `deepseek\/deepseek-flash`/);
  const flash = "deepseek/deepseek-flash";
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.deepEqual(status.models, { triage: flash, lead: flash, builder: flash, reviewer: flash, explorer: flash });
  assert.equal("model" in status, false);
});

test("/abox status names no model while a run is active", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 8, extraModels: [{ providerID: "deepseek", id: "deepseek-pro" }] },
  );
  cleanup(t, h, server);
  connect(h, server);
  setRoles(h, { triage: "deepseek/deepseek-pro" });
  mention(h, 1, "/abox");
  await startBuilding(h);
  mention(h, 1, "/abox status");
  // one line, no models: `abox tasks` and the web show them
  await runUntil(h, () => /Working · building · /.test(issueComments(h)), 6);
  assert.doesNotMatch(lastStatusReply(h), /deepseek/);
});

test("without roles every session runs on the default model", async (t) => {
  const h = harness();
  const defaultModel = { providerID: "deepseek", id: "deepseek-flash" };
  const server = await startFakeServer(defaultModel);
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;

  await deliverInitialBuild(h);

  assert.deepEqual(sessionModels(server), { triage: [defaultModel], lead: [defaultModel] });
});
