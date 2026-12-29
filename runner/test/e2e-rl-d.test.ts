import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  ledgerEvents,
  runUntil,
  deliveredPrs,
  CHANGES,
  limitRun,
  finishedOrBlocked,
} from "./e2e-harness.js";
import { limitSteers, prBody } from "./e2e-rl-rig.js";

goldens();

test("RL6: a lead that ignores the steer is interrupted after the grace ticks, and the work is delivered with the caveat", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 80, ticks: 2 });

  await runUntil(h, finishedOrBlocked(h), 24);

  assert.equal(limitSteers(server).length, 1);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted");
  assert.equal(deliveredPrs(h), 1, "the interrupted turn is delivered, not blocked");
  assert.match(prBody(h), /Review limit reached/);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished")?.review_limit, "stopped");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false);
});
test("RL7: when the repository's checks fail at the limit, the run is blocked with the review-limit class", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 80, ticks: 2, leadFile: "other.txt" });

  await runUntil(h, finishedOrBlocked(h), 24);

  assert.equal(deliveredPrs(h), 0, "no pull request");
  const blocked = ledgerEvents(h).find((event) => event.stage === "blocked");
  assert.match(String(blocked?.reason), /^review limit reached after 2 review rounds \(the last still asked for changes\) and the repository's checks fail: tests failed:/);
  assert.equal(blocked?.class, "review-limit");
  assert.match(String(blocked?.recover), /limits\.max_fix_loops/);
  assert.match(readFileSync(join(h.dir, "labels.txt"), "utf8"), /--add-label agent:blocked/);
  assert.equal(limitSteers(server).length, 1);
  assert.equal(blocked?.review_rounds, 2);
  assert.equal(blocked?.last_review_verdict, "changes_requested");
  assert.equal(blocked?.review_limit, "stopped");
});
test("RL11: a server that does not advance time.idle on an interrupt still ends the run", async (t) => {
  const { h } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 80, ticks: 2, interruptKeepsIdle: true });

  await runUntil(h, finishedOrBlocked(h), 24);

  assert.equal(deliveredPrs(h), 1, "delivered after the interrupt, not hung until a timeout");
  assert.match(prBody(h), /Review limit reached/);
});
