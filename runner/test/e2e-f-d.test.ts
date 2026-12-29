import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  readJson,
  startFakeServer,
  harness,
  leadSessionCount,
  mention,
  commentsOn,
  currentState,
  cleanup,
  connect,
  runUntil,
  blockedComment,
  ledgerEvents,
  startBuilding,
  CORRECTION_TURNS,
  deliverViaMention,
} from "./e2e-harness.js";
import { progressAfter } from "./e2e-f-rig.js";

goldens();

test("F2: a correction refused for lack of balance warns the issue and the pull request, with what to do", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 2,
      leadTurns: CORRECTION_TURNS,
      fail: { type: "provider.quota", message: "Insufficient balance or no resource package. Please recharge.", status: 429, agent: "lead", fromLead: 1 },
    },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverViaMention(h);
  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => (existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "").includes("agent:blocked"), 16);

  // asked on the pull request: the block is posted there once, not again on the issue; the
  // steps are on the box
  const blockedOn = (text: string): number => text.split("abox cannot continue:").length - 1;
  assert.equal(blockedOn(commentsOn(h, 101)), 1, "one block, on the pull request");
  assert.equal(blockedOn(commentsOn(h, 1)), 0, "no second post on the issue");
  assert.match(commentsOn(h, 101), /abox cannot continue: session failed: provider\.quota \(HTTP 429\): Insufficient balance or no resource package/);
  const blocked = ledgerEvents(h).filter((event) => event.stage === "blocked").at(-1);
  assert.equal(blocked?.class, "provider-quota");
  assert.match(String(blocked?.recover), /out of balance or quota/);
  assert.match(String(blocked?.recover), /add credit/i);
});
test("F2: a failed triage names the triage stage and only its model", async (t) => {
  const { comment, server, h } = await blockedComment(t, {
    fail: { type: "APIError", message: "Rate Limit Reached", status: 429, agent: "triage" },
  });

  assert.match(comment, /abox cannot continue: session failed: APIError \(HTTP 429\): Rate Limit Reached\. Reply to try again\./);
  assert.match(String(ledgerEvents(h).find((event) => event.stage === "blocked")?.recover), /limiting how fast it answers/);
  assert.equal(leadSessionCount(server), 0);
});
test("F3: a run whose cost and output do not move keeps its first progress stamp", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 1000 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);

  const first = await progressAfter(h, 2);
  const later = await progressAfter(h, 3);

  assert.equal(later, first, "nothing was produced, so the stamp must not move");
  assert.ok(Date.parse(first) >= Date.parse(String(currentState(h).active?.started_at)), "stamped after the run started");
  // the agents' last activity is kept apart from progress: at or after the run's start, never past the last look
  const activity = Date.parse(String(currentState(h).active?.last_activity_at));
  assert.ok(activity >= Date.parse(String(currentState(h).active?.started_at)) && activity <= Date.now(), "the run's last activity is kept");
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "running");
  assert.equal(status.runs?.[0]?.last_progress_at, first);
  assert.ok(Date.parse(String(status.runs?.[0]?.last_activity_at)) >= Date.parse(String(currentState(h).active?.started_at)),
    "status.json says the run's last activity");
});
