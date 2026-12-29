import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  startFakeServer,
  harness,
  mention,
  ledgerEvents,
  cleanup,
  connect,
  runUntil,
  deliveredPrs,
  currentState,
  setLimits,
  startBuilding,
  finishedOrBlocked,
  APPROVED,
  CHANGES,
  REVIEW_CHILDREN,
  type FakeServer,
  type Harness,
  shownOn,
} from "./e2e-harness.js";

// With limits.max_builders_per_run above 1 the lead may run several builders at once in the run's one tree.

goldens();

const MODEL = { providerID: "deepseek", id: "deepseek-flash" };
const TEAM_LINE = /You may run up to 2 builders at once \(`limits\.max_builders_per_run`\)/;

const builders = (server: FakeServer): Array<Record<string, any>> => [...server.sessions.values()].filter((session) => session.agent === "builder");
const busyBuilders = (server: FakeServer): number => builders(server).filter((session) => session.turn).length;
const leadPrompt = (server: FakeServer): string => String(server.prompts.find((prompt) => prompt.agent === "lead" && prompt.kind === "start")?.text ?? "");
const event = (h: Harness, stage: string): Record<string, any> | undefined => ledgerEvents(h).find((line) => line.stage === stage);

async function team(
  t: { after: (fn: () => void | Promise<void>) => void },
  limit: number | null,
  fake: Parameters<typeof startFakeServer>[1],
): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness();
  if (limit !== null) setLimits(h, { max_builders_per_run: limit });
  const server = await startFakeServer(MODEL, fake);
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  return { h, server };
}

function trailSessions(h: Harness, runId: string): Set<string> {
  const file = join(h.state, "trails", `${runId}.jsonl`);
  if (!existsSync(file)) return new Set();
  return new Set(
    readFileSync(file, "utf8")
      .split("\n")
      .filter(Boolean)
      .map((line) => String((JSON.parse(line) as Record<string, unknown>).session ?? "")),
  );
}

test("TEAM1: two builders busy at once in one run, one review, delivered; the cost and the trail cover both", async (t) => {
  const { h, server } = await team(t, 2, { team: 2, reviews: [APPROVED], leadPolls: 4, cost: { children: [{ agent: "reviewer" }], perPoll: { builder: 0.01 } } });
  let most = 0;
  await runUntil(
    h,
    () => {
      most = Math.max(most, busyBuilders(server));
      return currentState(h).active === null && deliveredPrs(h) > 0;
    },
    14,
  );

  assert.equal(most, 2, "both builders were busy in the same tick");
  assert.equal(deliveredPrs(h), 1);
  assert.match(leadPrompt(server), TEAM_LINE);
  assert.equal(event(h, "build_started")?.builders, 2);
  const finished = event(h, "run_finished");
  assert.equal(finished?.builder_sessions, 2);
  assert.equal(finished?.review_rounds, 1, "one review over the whole change");
  const sessions = finished?.sessions as Array<Record<string, any>>;
  const ids = builders(server).map((session) => session.id);
  for (const id of ids) assert.ok(sessions.some((session) => session.id === id && session.agent === "builder"), `${id} is in the run's sessions`);
  const sum = sessions.reduce((total, session) => total + Number(session.cost_usd), 0);
  assert.ok(Math.abs(sum - Number(finished?.cost_total_usd)) < 1e-9, `${sum} = ${finished?.cost_total_usd}`);
  assert.ok(builders(server).every((session) => Number(session.cost) > 0.001), "the builders' own cost grew while they worked");
  const trail = trailSessions(h, String(event(h, "run_started")?.run_id));
  for (const id of ids) assert.ok(trail.has(id), `the trail lists builder ${id}: ${[...trail].join(", ")}`);
});

test("TEAM2: /abox stop while both builders are busy stops the run, and no builder keeps running", async (t) => {
  const { h, server } = await team(t, 2, { team: 2, leadPolls: 12, cost: { children: [{ agent: "reviewer" }] } });
  await startBuilding(h);
  await runUntil(h, () => busyBuilders(server) === 2, 4);
  assert.equal(busyBuilders(server), 2);

  mention(h, 1, "/abox stop");
  await runUntil(h, () => currentState(h).active === null, 6);

  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted");
  assert.equal(busyBuilders(server), 0, "no builder keeps running");
  assert.deepEqual(builders(server).map((session) => session.outcome), ["interrupted", "interrupted"]);
  assert.equal(deliveredPrs(h), 0);
  assert.match(shownOn(h), /@alice Stopped\./);
});

test("TEAM3: the review limit with two builders steers the lead once, then stops it, as with one", async (t) => {
  const { h, server } = await team(t, 2, { team: 2, reviews: [CHANGES("a"), CHANGES("b")], leadPolls: 40, cost: { children: [{ agent: "reviewer" }, { agent: "reviewer" }] } });
  setLimits(h, { max_fix_loops: 2 });
  h.env.ABOX_AGENTD_REVIEW_STEER_TICKS = "2";
  await runUntil(h, finishedOrBlocked(h), 24);

  const steers = server.steerAttempts.filter((attempt) => /Review limit reached/.test(String(attempt.text)));
  assert.equal(steers.length, 1, "steered once");
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted", "then stopped");
  assert.equal(busyBuilders(server), 0);
  assert.equal(deliveredPrs(h), 1);
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /Review limit reached/);
  const finished = event(h, "run_finished");
  assert.equal(finished?.review_limit, "stopped");
  assert.equal(finished?.builder_sessions, 2);
});

test("TEAM4: one builder (the default, or 1 set) leaves the prompt and the ledger as they were", async (t) => {
  for (const limit of [null, 1]) {
    const { h, server } = await team(t, limit, { reviews: [APPROVED], cost: { children: REVIEW_CHILDREN } });
    await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 12);
    assert.equal(deliveredPrs(h), 1);
    assert.doesNotMatch(leadPrompt(server), /builders at once|Working as a team/);
    assert.match(leadPrompt(server), /if the repository's scripts support it\.\n\n## Rules/);
    assert.equal("builders" in (event(h, "build_started") ?? {}), false);
    assert.equal("builder_sessions" in (event(h, "run_finished") ?? {}), false);
  }
});
