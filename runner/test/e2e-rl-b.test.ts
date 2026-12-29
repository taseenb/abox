import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  issueComments,
  ledgerEvents,
  runUntil,
  deliveredPrs,
  REVIEW_CHILDREN,
  CHANGES,
  APPROVED,
  limitRun,
  finishedOrBlocked,
  readJson,
  writeJson,
  startFakeServer,
  harness,
  mention,
  cleanup,
  deliverInitialBuild,
  connect,
  CORRECTION_TURNS,
} from "./e2e-harness.js";
import { limitSteers, prBody } from "./e2e-rl-rig.js";

goldens();

test("RL2: under the limit nothing is said to the lead and the PR has no caveat", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a")]);
  await runUntil(h, finishedOrBlocked(h), 14);
  assert.equal(limitSteers(server).length, 0);
  assert.equal(deliveredPrs(h), 1);
  assert.doesNotMatch(prBody(h), /Review limit/);
  assert.equal("review_limit" in (ledgerEvents(h).find((event) => event.stage === "run_finished") ?? {}), false);
});
test("RL10: a round that approves after the steer lifts the limit: no interrupt, no caveat", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], {
    leadPolls: 6,
    ticks: 2,
    reviewsAfterSteer: [APPROVED],
  });

  await runUntil(h, finishedOrBlocked(h), 20);

  assert.equal(limitSteers(server).length, 1, "it was steered once, before the approval");
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "succeeded", "the lead was not interrupted");
  assert.equal(deliveredPrs(h), 1);
  // (The fake echoes the steer into the lead's summary, so only the caveat's own markers are checked.)
  assert.doesNotMatch(prBody(h), /\[!WARNING\]|Review limit reached\.\*\*/);
  assert.doesNotMatch(issueComments(h), /Review limit reached:\*\*/);
  assert.match(prBody(h), /- Review: 3 rounds, last: approved/);
  assert.equal("review_limit" in (ledgerEvents(h).find((event) => event.stage === "run_finished") ?? {}), false);
});
test("RL14: a correction whose checks fail at the limit is blocked as review-limit", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 1,
      leadTurns: [CORRECTION_TURNS[0]!, { file: "other.txt", content: "x\n" }],
      reviewsByLead: [[APPROVED], [CHANGES("a"), CHANGES("b")]],
      cost: { children: REVIEW_CHILDREN },
    },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.repos[0].test = ["false"];
  writeJson(join(h.dir, "config.json"), config);
  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please change something else");
  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "blocked"), 16);
  const blocked = ledgerEvents(h).find((event) => event.stage === "blocked");
  assert.ok(blocked, "the correction was blocked");
  assert.match(String(blocked?.reason), /^review limit reached after 2 review rounds/);
});
