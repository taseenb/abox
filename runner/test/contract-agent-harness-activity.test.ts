// agent-harness@1's activity rule (contracts/agent-harness@1/activity.ts), every harness's: a session's
// activity is its last update, a call still running counting as now until its start plus the bound, then as that;
// never past now. The bound on a call is 10 minutes.
import assert from "node:assert/strict";
import { test } from "node:test";

import { activityOf, CALL_BOUND_MS } from "../../contracts/agent-harness@1/activity.ts";

const NOW = 50_000_000;

test("activityOf: the last update alone, never past now", () => {
  assert.equal(CALL_BOUND_MS, 600_000);
  assert.equal(activityOf(NOW - 5_000, [], NOW), NOW - 5_000);
  assert.equal(activityOf(NOW + 5_000, [], NOW), NOW, "a clock ahead of ours counts as now");
});

test("activityOf: a running call is now until its start plus the bound, then its start plus the bound", () => {
  const start = NOW - 60_000;
  assert.equal(activityOf(NOW - 120_000, [start], NOW), NOW);
  assert.equal(activityOf(NOW - 120_000, [start], start + CALL_BOUND_MS), start + CALL_BOUND_MS);
  assert.equal(activityOf(NOW - 120_000, [start], start + CALL_BOUND_MS + 1), start + CALL_BOUND_MS);
  assert.equal(activityOf(start + CALL_BOUND_MS + 5, [start], NOW + CALL_BOUND_MS), start + CALL_BOUND_MS + 5, "a later update wins");
});

test("activityOf: the newest of several running calls; an unknown start is no call; a bound of its own", () => {
  assert.equal(activityOf(0, [NOW - CALL_BOUND_MS - 10_000, NOW - CALL_BOUND_MS + 30_000], NOW + 60_000), NOW + 30_000);
  assert.equal(activityOf(7, [null, Number.NaN], NOW), 7);
  assert.equal(activityOf(0, [NOW - 2_000], NOW, 1_000), NOW - 1_000);
});
