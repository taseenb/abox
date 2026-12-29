import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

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
} from "./e2e-harness.js";
import { limitSteers, prBody } from "./e2e-rl-rig.js";

goldens();

test("RL9: the run cap still wins: a runaway that crosses it waits on its budget, not a review limit", async (t) => {
  const { h } = await limitRun(t, [CHANGES("a"), CHANGES("b")], {
    leadPolls: 80,
    ticks: 50,
    cost: { perPoll: { lead: 0.4 }, children: REVIEW_CHILDREN },
  });
  h.opencode.handoff = (session, held) => (held.ask === "budget" && session.state !== "busy" ? { goal: "Build it.", done: [], next: ["finish it"] } : null);
  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "paused" || event.stage === "run_finished" || event.stage === "blocked"), 60);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "paused")?.reason, "budget");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "run_finished"), false, "not delivered with a review limit");
  assert.equal(deliveredPrs(h), 0);
});
test("RL12: a lead that ends its own turn at the limit, before any steer, is still delivered with the caveat", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 1 });

  await runUntil(h, finishedOrBlocked(h), 14);

  assert.equal(limitSteers(server).length, 0, "the turn was over before the daemon could steer");
  assert.equal(deliveredPrs(h), 1);
  assert.match(prBody(h), /Review limit reached\.\*\* The review loop ended after 2 review rounds with the reviewer still asking for changes/);
  assert.match(prBody(h), /`b` \(`feature\.txt:1`\): fix b/);
  assert.match(issueComments(h), /Review limit reached:\*\*/);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished")?.review_limit, "reached");
});
test("RL15: an approval that lands in the tick the lead ends its turn lifts the limit, whatever the turn length", async (t) => {
  // The steer's poll depends on timing: sweeping the turn length puts the turn's end right after it for one length, so
  // the final transcript must lift it.
  for (const leadPolls of [3, 4, 5, 6]) {
    const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls, reviewsAfterSteer: [APPROVED] });
    await runUntil(h, finishedOrBlocked(h), 20);
    assert.equal(deliveredPrs(h), 1, `leadPolls ${leadPolls}`);
    assert.doesNotMatch(prBody(h), /\[!WARNING\]/, `leadPolls ${leadPolls}: the approval lifted the limit`);
    assert.equal("review_limit" in (ledgerEvents(h).find((event) => event.stage === "run_finished") ?? {}), false, `leadPolls ${leadPolls}`);
    assert.ok(limitSteers(server).length <= 1);
  }
});
test("RL17: a transcript that comes back with fewer rounds never lowers what was seen", async (t) => {
  // The end-of-turn read lists only the last reply (windowed): the caveat stays, the ledger keeps the rounds.
  const { h } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 4, reviewsShrinkAfter: 1 });

  await runUntil(h, finishedOrBlocked(h), 14);

  assert.equal(deliveredPrs(h), 1);
  assert.match(prBody(h), /Review limit reached/);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished")?.review_rounds, 2);
});
