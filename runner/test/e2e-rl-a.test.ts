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
  startFakeServer,
  harness,
  mention,
  pullComments,
  currentState,
  cleanup,
  deliverInitialBuild,
  connect,
  CORRECTION_TURNS,
} from "./e2e-harness.js";
import { limitSteers, prBody } from "./e2e-rl-rig.js";

goldens();

test("RL1: at the limit the lead is steered once, obeys, and the draft PR says the review was cut short", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")]);

  await runUntil(h, finishedOrBlocked(h), 14);

  const steers = limitSteers(server);
  assert.equal(steers.length, 1, "one steer, however many ticks pass");
  assert.match(String(steers[0]?.text), /reviewed 2 times and still asks for changes/);
  assert.match(String(steers[0]?.text), /Do not call the builder or the reviewer again/);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "succeeded", "the lead ended its own turn");

  assert.equal(deliveredPrs(h), 1);
  const body = prBody(h);
  assert.match(body, /> \[!WARNING\]/);
  assert.match(body, /Review limit reached\.\*\* The review loop ended after 2 review rounds with the reviewer still asking for changes/);
  assert.match(body, /`b` \(`feature\.txt:1`\): fix b/);
  assert.doesNotMatch(body, /fix a/, "only the last round's findings");
  assert.match(body, /- Review: 2 rounds, last: changes requested/);
  assert.match(issueComments(h), /Review limit reached:\*\* the review loop ended after 2 review rounds with the reviewer still asking for changes/);
  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  assert.equal(finished?.review_limit, "steered");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false);
});
test("RL5: the same blocking findings twice in a row trigger it before the round limit", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("a")], { limit: 5 });
  await runUntil(h, finishedOrBlocked(h), 14);
  assert.equal(limitSteers(server).length, 1);
  assert.match(String(limitSteers(server)[0]?.text), /same blocking findings twice/);
  assert.match(prBody(h), /The reviewer sent back the same blocking findings twice in a row/);
});
test("RL13: a correction that ends at the limit says so on the pull request", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 1,
      leadTurns: CORRECTION_TURNS,
      reviewsByLead: [[APPROVED], [CHANGES("a"), CHANGES("b")]],
      cost: { children: REVIEW_CHILDREN },
    },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);
  assert.doesNotMatch(prBody(h), /Review limit/, "the first run was approved");

  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 16);

  assert.match(pullComments(h), /Tests passed: /);
  assert.match(pullComments(h), /Review limit reached:\*\* the review loop ended after 2 review rounds with the reviewer still asking for changes/);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "run_finished").at(-1)?.review_limit, "reached");
});
