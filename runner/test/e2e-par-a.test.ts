/** e2e family PAR: runs in several repositories at once. The rig: `e2e-par-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";

import {
  goldens,
  issueComments,
  ledgerEvents,
  mention,
  seedSpend,
  setLimits,
  utcToday,
  waitFor,
  shownOn,
  currentState,
} from "./e2e-harness.js";
import {
  HELD_TEST,
  par,
  setMemAvailable,
  running,
  tick,
  ticksUntil,
  daemon,
  fake,
  boxStatus,
  prsOf,
  finished,
} from "./e2e-par-rig.js";

goldens({ byRepository: true });

test("PAR1: two repositories run at once: both claimed in one tick, both delivered, two run stories", async (t) => {
  const p = await par(t, 2);
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });

  assert.deepEqual((await tick(p)).sort(), ["o/r#1", "o/s#2"], "both claimed in the same tick");
  const seen = [await tick(p)];
  const busy = boxStatus(p.h);
  assert.equal(busy.state, "running");
  assert.deepEqual(busy.runs.map((run: Record<string, any>) => run?.thread).sort(), ["o/r#1", "o/s#2"]);
  assert.deepEqual(busy.runs.map((run: Record<string, any>) => run.slot), [0, 0]);
  assert.equal(busy.capacity?.slots, 2);
  seen.push(...(await ticksUntil(p, () => finished(p.h, "o/r", 1)() && finished(p.h, "o/s", 2)())));
  assert.ok(seen.some((runs) => runs.length === 2), "both were in flight together");
  await tick(p);
  const after = boxStatus(p.h);
  assert.equal(after.state, "idle");
  assert.deepEqual(after.runs, []);

  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.equal(prsOf(p.h, "prs-o_s.json"), 1);
  assert.deepEqual(running(p.h), []);
  const events = ledgerEvents(p.h).filter((event) => typeof event.run_id === "string");
  const ids = [...new Set(events.map((event) => event.run_id as string))];
  assert.equal(ids.length, 2);
  const [a, b] = ids;
  const lastA = events.map((event) => event.run_id).lastIndexOf(a);
  const firstB = events.findIndex((event) => event.run_id === b);
  assert.ok(firstB < lastA, "the second run's story starts before the first one's ends");
  assert.doesNotMatch(issueComments(p.h), /Queued/);
});
test("PAR5b: with two runs in flight, the day reaching its cap blocks both", async (t) => {
  // no per-run cap: both start below the day's cap and each one's triage alone reaches it. Each run's check sees its
  // own triage, or both (the two runs' polls interleave in a pass): $2.996 or $3.003, one text either way ("$3.00")
  const p = await par(t, 2, { cost: { base: 0.007 }, leadPolls: 6 });
  setLimits(p.h, { max_cost_per_run_usd: 0, max_cost_per_day_usd: 2.99 });
  seedSpend(p.h, { [utcToday()]: 2.989 });
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });
  assert.deepEqual((await tick(p)).sort(), ["o/r#1", "o/s#2"]);
  await ticksUntil(p, () => running(p.h).length === 0);
  const blocked = ledgerEvents(p.h).filter((event) => event.stage === "blocked");
  assert.deepEqual(blocked.map((event) => event?.thread).sort(), ["o/r#1", "o/s#2"]);
  for (const event of blocked) assert.match(String(event.reason), /^daily budget reached/);
  // the last to end is either of the two
  const last = boxStatus(p.h).last_outcome;
  assert.equal(last?.outcome, "blocked");
  assert.ok(["o/r#1", "o/s#2"].includes(last?.thread), JSON.stringify(last));
  assert.equal(prsOf(p.h, "prs.json") + prsOf(p.h, "prs-o_s.json"), 0);
});
test("PAR9: too little memory keeps a request queued; it starts on the next discovery once there is enough", async (t) => {
  const p = await par(t, 4);
  setMemAvailable(p.h, 2);
  mention(p.h, 1, "/abox");
  assert.deepEqual(await tick(p), []);
  assert.ok(currentState(p.h).mentions.pending.some((entry: { thread: string }) => entry.thread.endsWith("#1")), "queued");
  assert.doesNotMatch(shownOn(p.h, 1), /Queued: /, "the queue posts no note");
  assert.deepEqual(await tick(p), [], "still short of memory");
  setMemAvailable(p.h, 8);
  assert.deepEqual(await tick(p), ["o/r#1"]);
  await ticksUntil(p, finished(p.h, "o/r", 1));
  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.doesNotMatch(shownOn(p.h), /🤖 \*\*abox\*\*/, "no status comment");
});
test("PAR4: /abox stop while a run's step runs its tests ends it as stopped at the step's boundary, with no push", async (t) => {
  for (const slots of [2, 1]) {
    const p = await par(t, slots, { leadPolls: 2, test: [HELD_TEST] });
    mention(p.h, 1, "/abox");
    daemon(p);
    await waitFor(() => existsSync(fake(p, "held")), 30_000);
    mention(p.h, 1, "/abox stop");
    // the stop aborts the step's helper connection, so the held command stops: nothing releases it
    // the stop's reply is posted once the run has ended (under load, after agentd shows idle)
    await waitFor(() => running(p.h).length === 0 && boxStatus(p.h).state === "idle" && /@alice Stopped\./.test(shownOn(p.h, 1)), 30_000);
    assert.equal(prsOf(p.h, "prs.json"), 0, `slots ${slots}`);
    assert.equal(ledgerEvents(p.h).some((event) => event.stage === "run_finished"), false, `slots ${slots}`);
    assert.equal(ledgerEvents(p.h).some((event) => event.stage === "pushed" || event.stage === "push"), false, `slots ${slots}`);
  }
});
