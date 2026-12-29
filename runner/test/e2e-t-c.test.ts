import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  readJson,
  writeJson,
  startFakeServer,
  git,
  harness,
  setIssueState,
  labelSet,
  mention,
  pullComments,
  currentState,
  followedThread,
  cleanup,
  runAgentd,
  deliverInitialBuild,
  connect,
  runUntil,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("T6/T9: a rate limit during triage releases the claim without blocking", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  h.env.ABOX_AGENTD_RATE_LIMIT_BASE_MS = "200";
  h.env.ABOX_AGENTD_RATE_LIMIT_MAX_MS = "200";
  writeJson(join(h.dir, "rate-limit.json"), {
    match: "issue(number: $number)",
    message: "API rate limit exceeded for test",
  });

  const first = await runAgentd(h.env, ["--once"]);
  assert.equal(first.code, 0, first.err || first.out);
  assert.match(first.out, /claiming thread/);
  assert.match(first.out, /claim released/);
  const after = currentState(h);
  assert.equal(after.active, null);
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.doesNotMatch(readFileSync(join(h.dir, "labels.txt"), "utf8"), /agent:blocked/);

  rmSync(join(h.dir, "rate-limit.json"), { force: true });
  await runUntil(h, () => readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
});
test("T7: a failed correction PR comment is retried without a second commit", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 2,
      leadTurns: [
        { file: "feature.txt", content: "implemented\n" },
        {
          file: "feature.txt",
          content: "implemented\ncorrected\n",
          finalText: "Applied the retried correction.",
        },
      ],
    },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  await deliverInitialBuild(h);

  const branch = "agent/issue-1-add-a-feature";
  const headBefore = git(["rev-parse", branch], h.origin).trim();
  mention(h, 101, "/abox please append a corrected line");
  writeFileSync(join(h.dir, "fail-pr-comment"), "1");

  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return state.active === null && existsSync(join(h.dir, "pr-comments.txt"));
    },
    16,
  );

  const comments = readFileSync(join(h.dir, "pr-comments.txt"), "utf8");
  assert.equal((comments.match(/abox · correction/g) ?? []).length, 1);
  assert.equal(git(["rev-list", "--count", `${headBefore}..refs/heads/${branch}`], h.repo).trim(), "1");
  assert.equal(git(["rev-list", "--count", `${headBefore}..${branch}`], h.origin).trim(), "1");
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:review"), true);
  assert.equal(labels.has("agent:blocked"), false);
});
test("T8: closing the issue during a build interrupts and never pushes", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 30 },
  );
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
  setIssueState(h, "CLOSED");

  const tick = await runAgentd(h.env, ["--once"]);
  assert.equal(tick.code, 0, tick.err || tick.out);
  const state = currentState(h);
  assert.equal(state.active, null);
  assert.equal(followedThread(h, "o/r#1"), undefined);
  assert.doesNotMatch(shownOn(h), /Issue closed; stopping/, "the close posts no note");
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  assert.doesNotMatch(git(["branch", "--list"], h.origin).toString(), /agent\/issue-1/);
  assert.equal(existsSync(join(h.dir, "test-ran")), false);

  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted");
  const labels = labelSet(h);
  assert.equal(labels.has("agent:working"), false);
  assert.equal(labels.has("agent:blocked"), false);
});
test("T8: a closed issue prunes its state and a mention on its pull request is answered, not run", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);
  assert.equal(followedThread(h, "o/r#1")?.changes?.[0]?.change, "o/r#101", "delivery remembers the pull request");

  setIssueState(h, "CLOSED");
  mention(h, 101, "/abox this must not start a correction after close");
  const sessionsBefore = server.sessions.size;
  const tick = await runAgentd(h.env, ["--once"]);

  assert.equal(tick.code, 0, tick.err || tick.out);
  assert.equal(currentState(h).active, null);
  assert.equal(followedThread(h, "o/r#1"), undefined);
  assert.equal(server.sessions.size, sessionsBefore);
  assert.match(pullComments(h), /closed \(or its pull request was merged\), so nothing will happen/);
});
