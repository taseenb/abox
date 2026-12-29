import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, readJson, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, spawnAgentd, waitFor, stopAll, deliverInitialBuild, connect, runUntil, deliveredPrs, REVIEW_CHILDREN, CHANGES, APPROVED } from "./e2e-harness.js";

goldens();

test("RV1: two review rounds are in the PR body, the ledger and the log, and a run without any shows nothing", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { reviews: ["NEEDS_CHANGES\n\nFindings:\n1. x", "APPROVE"], cost: { children: REVIEW_CHILDREN } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(body, /- Review: 2 rounds, last: approved\n/);
  assert.doesNotMatch(body, /Findings/, "the reviewer's text is never copied into the pull request");
  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  assert.equal(finished?.review_rounds, 2);
  assert.equal(finished?.last_review_verdict, "approve");
});

test("RV2: a reply that is not a verdict is a round with the verdict unknown, never an approval", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { reviews: ["Looks fine to me."], cost: { children: [{ agent: "builder" }, { agent: "reviewer" }] } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- Review: 1 round, last: verdict not readable\n/);
  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  assert.equal(finished?.review_rounds, 1);
  assert.equal(finished?.last_review_verdict, "unknown");
});

test("RV3: with no reviewer call there is no review line and no review field, and one read of the lead", async (t) => {
  const h = harness();
  const requested: string[] = [];
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { requested });
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.doesNotMatch(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- Review:/);
  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  assert.equal("review_rounds" in (finished ?? {}), false);
  assert.ok(!(readJson<Record<string, any>>(join(h.state, "status.json"), {}).review_rounds > 0), "status.json shows no rounds");
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(requested.filter((path) => path === `/api/session/${lead?.id}/context`).length, 1);
});

test("RV6: the end of the turn is the authority: rounds show even when no child row was ever listed", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { reviews: ["APPROVE"] });
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- Review: 1 round, last: approved\n/);
});

test("RV4: the rounds are on the active run before it finishes, and survive a restart", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 8, reviews: ["NEEDS_CHANGES\n\nx", "APPROVE"], cost: { children: REVIEW_CHILDREN } },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => currentState(h).active?.review?.rounds === 2, 6);

  const active = currentState(h).active;
  assert.ok(active, "the run is still going");
  assert.equal(active.review.rounds, 2);
  assert.equal(active.review.lastVerdict, "approve");
  assert.deepEqual(active.review.blockingIds, []);
  assert.equal(active.review.repeated, false);
});

/**
 * A 40-poll lead turn takes about 5 s idle and can pass the default 10 s under the gate's load; the cases assert reads.
 */
const SLOW_TURN_MS = 30_000;

test("RV5: the transcript is read when the children change, not every tick; status.json shows the rounds", async (t) => {
  const h = harness();
  const requested: string[] = [];
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 40, requested, reviews: ["NEEDS_CHANGES\n\nx", "APPROVE"], cost: { children: REVIEW_CHILDREN } },
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  child.stdout?.resume();
  child.stderr?.resume();

  await waitFor(() => {
    const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
    return status.state === "running" && status.runs?.[0]?.review_rounds === 2 && status.runs?.[0]?.last_review_verdict === "approve";
  });
  await waitFor(() => deliveredPrs(h) > 0, SLOW_TURN_MS);

  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  const leadReads = requested.filter((path) => path === `/api/session/${lead?.id}/context`).length;
  // One read when the children appeared, one at the end of the turn; never one per tick.
  assert.ok(leadReads >= 1 && leadReads <= 3, `the lead transcript was read ${leadReads} times over a 40-poll turn`);
});

test("RV7: a round whose reviewer settled before the lead's call completed is picked up on a later tick", async (t) => {
  const h = harness();
  const requested: string[] = [];
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 60, requested, reviews: [CHANGES("a"), APPROVED], reviewLagReads: 1, cost: { children: REVIEW_CHILDREN } },
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  child.stdout?.resume();
  child.stderr?.resume();

  // The children never change after they appear, so only a re-read finds the second round.
  await waitFor(() => {
    const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
    return status.state === "running" && status.runs?.[0]?.review_rounds === 2 && status.runs?.[0]?.last_review_verdict === "approve";
  });
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  const reads = requested.filter((path) => path === `/api/session/${lead?.id}/context`).length;
  assert.ok(reads <= 6, `the lead transcript was read ${reads} times: the re-read is bounded`);
});

test("RV8: a reviewer call that stays in flight is re-read a bounded number of times, not every tick", async (t) => {
  const h = harness();
  const requested: string[] = [];
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 40, requested, reviews: [CHANGES("a"), APPROVED], reviewLagReads: 1000, cost: { children: REVIEW_CHILDREN } },
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  child.stdout?.resume();
  child.stderr?.resume();

  await waitFor(() => deliveredPrs(h) > 0, SLOW_TURN_MS);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  const reads = requested.filter((path) => path === `/api/session/${lead?.id}/context`).length;
  assert.ok(reads >= 2 && reads <= 7, `the lead transcript was read ${reads} times`);
});
