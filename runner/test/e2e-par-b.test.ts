/** e2e family PAR: runs in several repositories at once. The rig: `e2e-par-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  addIssue,
  currentState,
  goldens,
  mention,
  readJson,
  setLimits,
  utcToday,
  waitFor,
  shownOn,
} from "./e2e-harness.js";
import {
  HELD_TEST,
  par,
  running,
  tick,
  ticksUntil,
  daemon,
  leadOf,
  fake,
  boxStatus,
  prsOf,
  finished,
} from "./e2e-par-rig.js";

goldens({ byRepository: true });

test("PAR2: a request in a busy repository waits for it, not for the other one", async (t) => {
  const p = await par(t, 2, { leadPolls: 4 });
  addIssue(p.h, 3, "Add a third feature");
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });
  await tick(p);
  mention(p.h, 3, "/abox");
  assert.deepEqual((await tick(p)).sort(), ["o/r#1", "o/s#2"]);
  assert.ok(currentState(p.h).mentions.pending.some((entry: { thread: string }) => entry.thread.endsWith("#3")), "queued");
  assert.doesNotMatch(shownOn(p.h, 3), /Queued: /, "the queue posts no note");
  assert.equal(currentState(p.h).mentions.pending.length, 1);

  let endedAt = -1;
  let startedAt = -1;
  const seen: string[][] = [];
  for (let i = 0; i < 40 && startedAt < 0; i += 1) {
    const runs = await tick(p);
    seen.push(runs);
    if (endedAt < 0 && !runs.includes("o/r#1")) endedAt = i;
    if (runs.includes("o/r#3")) {
      startedAt = i;
      assert.ok(!runs.includes("o/r#1"), "never beside the run of its repository");
    }
  }
  assert.ok(endedAt >= 0 && startedAt >= endedAt && startedAt <= endedAt + 1, `o/r#1 ended at tick ${endedAt}, o/r#3 started at ${startedAt}: ${JSON.stringify(seen)}`);
  await ticksUntil(p, () => finished(p.h, "o/r", 3)() && finished(p.h, "o/s", 2)());
  assert.equal(prsOf(p.h, "prs.json"), 2);
  assert.deepEqual(currentState(p.h).mentions.pending, []);
});
test("PAR5: the day's cap is reserved: a second run waits until the first ends within it", async (t) => {
  const p = await par(t, 2, { cost: { base: 0, perPoll: { lead: 0.25 } } });
  setLimits(p.h, { max_cost_per_run_usd: 2, max_cost_per_day_usd: 3 });
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });

  assert.deepEqual(await tick(p), ["o/r#1"], "the first run reserves $2 of the day's $3");
  assert.ok(currentState(p.h).mentions.pending.some((entry: { thread: string }) => entry.thread.endsWith("#2")), "queued");
  assert.doesNotMatch(shownOn(p.h, 2), /Queued: /, "the queue posts no note");
  const seen = await ticksUntil(p, () => running(p.h).includes("o/s#2") || finished(p.h, "o/s", 2)());
  assert.ok(seen.every((runs) => runs.length <= 1), `never both: ${JSON.stringify(seen)}`);
  assert.ok(finished(p.h, "o/r", 1)(), "the second started once the first had ended");
  const spent = readJson<Record<string, any>>(join(p.h.state, "state.json"), {}).spend?.[utcToday()] ?? 0;
  assert.ok(spent <= 1, `the first run ended within its share: $${spent}`);
  await ticksUntil(p, finished(p.h, "o/s", 2));
  assert.equal(prsOf(p.h, "prs-o_s.json"), 1);
});
test("PAR3: one run's held tests stall nothing: another run is polled, steered and stopped meanwhile, then it delivers", async (t) => {
  const p = await par(t, 2, { leadPolls: 30, test: [HELD_TEST] });
  mention(p.h, 1, "/abox");
  daemon(p);
  await waitFor(() => existsSync(fake(p, "held")), 30_000);

  mention(p.h, 2, "/abox", { repo: "o/s" });
  await waitFor(() => leadOf(p, "o/s") !== undefined && running(p.h).includes("o/s#2"), 30_000);
  // agentd has read the lead's session cost (triage's $0.001 and the lead's): the steer's edit says $0.0020,
  // under load as alone
  const costOf2 = () => ((currentState(p.h).runs ?? []) as Array<Record<string, any>>).find((run) => run?.thread === "o/s#2")?.cost_usd ?? 0;
  await waitFor(() => costOf2() >= 0.002 - 1e-9, 30_000);
  mention(p.h, 2, "/abox please keep the change small", { repo: "o/s" });
  await waitFor(() => p.server.prompts.some((prompt) => prompt.kind === "steer" && prompt.sessionID === leadOf(p, "o/s")?.id), 30_000);
  mention(p.h, 2, "/abox stop", { repo: "o/s" });
  // the stop's reply is posted once the run has ended (it says what was kept)
  await waitFor(() => !running(p.h).includes("o/s#2") && /@alice Stopped\./.test(shownOn(p.h, 2)), 30_000);
  assert.equal(leadOf(p, "o/s")?.outcome, "interrupted");
  assert.deepEqual(running(p.h), ["o/r#1"], "the held run is still in its step");
  assert.equal(prsOf(p.h, "prs.json"), 0);

  writeFileSync(fake(p, "release"), "");
  await waitFor(() => finished(p.h, "o/r", 1)() && boxStatus(p.h).state === "idle", 30_000);
  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.equal(prsOf(p.h, "prs-o_s.json"), 0);
});
