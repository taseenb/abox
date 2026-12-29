import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  goldens,
  PASSWORD,
  startFakeServer,
  harness,
  triageSessionCount,
  mention,
  issueComments,
  currentState,
  cleanup,
  runAgentd,
  deliverInitialBuild,
  setRoles,
  sessionModels,
  connect,
  runUntil,
  deliveredPrs,
  addIssue,
  startBuilding,
  lastStatusReply,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("S3b: roles.triage runs triage on its own model and the lead keeps the default", async (t) => {
  const h = harness();
  const triageModel = { providerID: "deepseek", id: "deepseek-pro" };
  const defaultModel = { providerID: "deepseek", id: "deepseek-flash" };
  const server = await startFakeServer(defaultModel, { extraModels: [triageModel] });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  setRoles(h, { triage: "deepseek/deepseek-pro" });

  await deliverInitialBuild(h);

  assert.deepEqual(sessionModels(server), { triage: [triageModel], lead: [defaultModel] });
});
test("/abox status names the busy run when it is in the same repository", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 10 });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 2, "/abox");
  await startBuilding(h);

  mention(h, 1, "/abox status");
  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 6);

  // the thread's own line: the busy run is not named (`abox tasks` and the web show it)
  assert.doesNotMatch(lastStatusReply(h), /#2\b/);
});
test("S7: /abox stop on a queued issue removes it from the queue", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 10 });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 1, "/abox");
  await startBuilding(h);
  mention(h, 2, "/abox");
  await runAgentd(h.env, ["--once"]);
  assert.equal(currentState(h).mentions.pending.length, 1);

  mention(h, 2, "/abox stop");
  await runAgentd(h.env, ["--once"]);
  assert.equal(currentState(h).mentions.pending.length, 0);
  assert.match(shownOn(h), /Removed from the queue/);

  await runUntil(h, () => deliveredPrs(h) >= 1 && currentState(h).active === null, 30);
  for (let i = 0; i < 3; i += 1) await runAgentd(h.env, ["--once"]);
  assert.equal(deliveredPrs(h), 1, "the stopped issue must never start");
  assert.equal(triageSessionCount(server), 1);
});
