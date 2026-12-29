import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  readJson,
  writeJson,
  startFakeServer,
  harness,
  setPullState,
  labelSet,
  mention,
  issueComments,
  currentState,
  followedThread,
  threadRecord,
  runAgentd,
  deliverInitialBuild,
  connect,
  runUntil,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("T7: a draft PR created before a failed response is reused, not duplicated", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  writeFileSync(join(h.dir, "create-pr-then-fail"), "1");

  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return (
        state.active === null &&
        readJson<unknown[]>(join(h.dir, "prs.json"), []).length === 1 &&
        existsSync(join(h.dir, "comments.txt"))
      );
    },
    18,
  );

  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.equal((comments.match(/Draft PR \[/g) ?? []).length, 1);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:review"), true);
  assert.equal(labels.has("agent:blocked"), false);
});
test("T8: a merged agent PR is announced and cleaned up once", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  await deliverInitialBuild(h);

  setPullState(h, 101, "MERGED", "2026-11-01T12:00:00Z");
  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return followedThread(h, "o/r#1") === undefined && state.threads?.["github:o/r#1"]?.completed?.state === "merged";
    },
    4,
  );

  const state = currentState(h);
  assert.equal(state.active, null);
  assert.equal(threadRecord(h, "o/r#1")?.completed?.change, "o/r#101");
  // the end posts nothing: GitHub shows the merge
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*|was merged/);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:working"), false);
  assert.equal(labels.has("agent:review"), false);

  const sessionsBefore = server.sessions.size;
  for (let i = 0; i < 2; i += 1) {
    const tick = await runAgentd(h.env, ["--once"]);
    assert.equal(tick.code, 0, tick.err || tick.out);
  }
  assert.equal(server.sessions.size, sessionsBefore);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);

  // the issue is still open: a new `/abox` there is a new task, never the merged one resurrected
  mention(h, 1, "/abox do it again");
  await runAgentd(h.env, ["--once"]);
  assert.equal(server.sessions.size, sessionsBefore + 1);
  assert.doesNotMatch(issueComments(h), /so nothing will happen/);
});
test("T7: a build whose prompt was never admitted is reset and re-prompted", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(
    h,
    () => currentState(h).active?.phase === "building",
    10,
  );

  // A crash between persisting `phase=building` and admitting the lead prompt: no turn, no outcome, no busy time.
  const statePath = join(h.state, "state.json");
  const state = readJson<Record<string, any>>(statePath, {});
  const lead = server.sessions.get(state.runs[0].session_id);
  assert.ok(lead, "lead session must exist");
  lead.turn = null;
  lead.promptCount = 0;
  lead.steps = [];
  delete lead.outcome;
  delete lead.time.busy;
  state.runs[0].prompt_queued = false;
  writeJson(statePath, state);

  const promptsBefore = server.prompts.filter((prompt) => prompt.agent === "lead").length;
  const tick = await runAgentd(h.env, ["--once"]);
  assert.equal(tick.code, 0, tick.err || tick.out);

  const prompts = server.prompts.filter((prompt) => prompt.agent === "lead");
  assert.equal(prompts.length, promptsBefore + 1);
  assert.equal(prompts.at(-1)?.sessionID, lead.id);
  assert.equal(prompts.at(-1)?.delivery, "steer");
  assert.ok(lead.steps[0]?.includes("user"), `the re-prompted lead's first model step has no task: ${JSON.stringify(lead.steps)}`);
  const after = currentState(h);
  assert.equal(after.active?.phase, "building");
  assert.equal(after.active?.prompt_queued, true);

  const ledger = readFileSync(join(h.state, "runs.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line) as Record<string, any>);
  assert.equal(ledger.filter((entry) => entry.stage === "build_resumed").length, 1);
});
