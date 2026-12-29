import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  goldens,
  NEEDS_INFO,
  startFakeServer,
  harness,
  triageSessionCount,
  mention,
  currentState,
  followedThread,
  cleanup,
  runAgentd,
  connect,
  runUntil,
  deliveredPrs,
  addIssue,
  labelsOf,
  startBuilding,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("S2: a failed steer is queued and settled at once; the delivery's end starts a correction with it", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 8, failSteers: 1 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  const steerMention = mention(h, 1, "/abox keep the public API stable");

  await runUntil(h, () => server.steerAttempts.length >= 1, 6);
  assert.equal(server.steerAttempts[0]?.failed, true);
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${steerMention.id}`], "settled at once: never given again");

  await runUntil(h, () => server.prompts.some((prompt) => prompt.kind === "start" && /keep the public API stable/.test(String(prompt.text))), 30);
  assert.equal(server.steerAttempts.length, 1, "not sent to the session again");
  assert.equal(server.prompts.filter((prompt) => /keep the public API stable/.test(String(prompt.text))).length, 1, "once, in the correction's first prompt");
});
test("S5: /abox stop on an issue waiting for answers stops waiting", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [NEEDS_INFO] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 8);
  assert.equal(currentState(h).active, null);

  mention(h, 1, "/abox stop");
  await runAgentd(h.env, ["--once"]);

  assert.equal(labelsOf(h, 1).has("agent:waiting"), false);
  assert.match(shownOn(h), /Stopped waiting for answers/);
  assert.equal(triageSessionCount(server), 1, "stopping must not triage again");
  // the task is cancelled: its record stays, so a retry can run it again
  assert.equal(followedThread(h, "o/r#1")?.state, "cancelled");
});
test("S6: a mention for a second issue queues once, keeps more guidance for its build, and starts when the slot frees", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 10 });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 1, "/abox");
  await startBuilding(h);

  mention(h, 2, "/abox do it the quick way");
  await runAgentd(h.env, ["--once"]);
  assert.equal(currentState(h).mentions.pending.length, 1);
  // a message on the queued task is kept for its build, acknowledged at once
  mention(h, 2, "/abox and add a comment");
  await runAgentd(h.env, ["--once"]);
  assert.doesNotMatch(shownOn(h), /Your message is queued/, "a steer posts no note");
  assert.equal(currentState(h).mentions.pending.length, 1);
  assert.equal(currentState(h).mentions.pending[0]?.message, "do it the quick way");

  await runUntil(h, () => deliveredPrs(h) >= 2 && currentState(h).active === null, 40);
  assert.equal(deliveredPrs(h), 2);
  assert.equal(currentState(h).mentions.pending.length, 0);
  assert.equal(triageSessionCount(server), 2);
  const secondTriage = server.prompts.filter((prompt) => prompt.agent === "triage")[1];
  assert.match(String(secondTriage?.text), /do it the quick way/);
  const secondBuild = server.prompts.filter((prompt) => prompt.agent !== "triage" && prompt.kind === "start")[1];
  assert.match(String(secondBuild?.text), /add a comment/, "the build's first prompt carries the queued message");
});
