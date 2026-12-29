import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  goldens,
  ledgerEvents,
  runUntil,
  deliveredPrs,
  CHANGES,
  APPROVED,
  limitRun,
  finishedOrBlocked,
} from "./e2e-harness.js";
import { limitSteers, prBody } from "./e2e-rl-rig.js";

goldens();

test("RL3: a limit of 0 turns the rule off, however many rounds ask for changes", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b"), CHANGES("c")], { limit: 0 });
  await runUntil(h, finishedOrBlocked(h), 14);
  assert.equal(limitSteers(server).length, 0);
  assert.doesNotMatch(prBody(h), /Review limit/);
});
test("RL4: an approval at the limit, or a verdict nobody could read, never triggers it", async (t) => {
  for (const reviews of [[CHANGES("a"), APPROVED], [CHANGES("a"), "looks fine"]]) {
    const { h, server } = await limitRun(t, reviews);
    await runUntil(h, finishedOrBlocked(h), 14);
    assert.equal(limitSteers(server).length, 0, reviews.join(" | "));
    assert.doesNotMatch(prBody(h), /Review limit/);
  }
});
test("RL8: a steer the server rejects is retried, and the state is only set once it landed", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { failSteers: 1 });
  await runUntil(h, finishedOrBlocked(h), 16);
  const attempts = limitSteers(server);
  assert.equal(attempts.length, 2);
  assert.equal(attempts[0]?.failed, true);
  assert.equal(attempts[1]?.failed, false);
  assert.match(prBody(h), /Review limit reached/);
});
test("RL16: a steer that keeps failing is escalated to an interrupt after three tries, and the work is delivered with the caveat", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 80, failSteers: 99 });

  await runUntil(h, finishedOrBlocked(h), 24);

  const attempts = limitSteers(server);
  assert.equal(attempts.length, 3, "three failed tries, then no more");
  assert.ok(attempts.every((attempt) => attempt.failed === true));
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted");
  assert.equal(deliveredPrs(h), 1);
  assert.match(prBody(h), /Review limit reached/);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished")?.review_limit, "stopped");
});
