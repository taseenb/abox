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
  labelSet,
  mention,
  issueComments,
  currentState,
  followedThread,
  cleanup,
  addRepo,
  runAgentd,
  connect,
  runUntil,
  addIssue,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("T6: a secret-looking summary is blocked and redacted", async (t) => {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt", finalText: "Use sk-test-model-key-1234567890 for inference" }] },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /credential-looking value/);
  assert.doesNotMatch(comments, /sk-test-model-key-1234567890/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
});
test("T7: a pushed branch without a PR is retried into exactly one draft PR", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  writeFileSync(join(h.dir, "fail-pr-create"), "1");

  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return state.active === null && readJson<unknown[]>(join(h.dir, "prs.json"), []).length === 1;
    },
    18,
  );

  const state = currentState(h);
  assert.equal(state.active, null);
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  assert.equal(prs.length, 1);
  assert.equal(prs[0]?.number, 101);
  assert.equal(prs[0]?.headRefName, "agent/issue-1-add-a-feature");

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.equal((comments.match(/Draft PR \[/g) ?? []).length, 1);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:review"), true);
  assert.equal(labels.has("agent:working"), false);
  assert.equal(labels.has("agent:blocked"), false);

  const ledger = readFileSync(join(h.state, "runs.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line) as Record<string, any>);
  assert.equal(ledger.filter((entry) => entry.stage === "delivery" && entry.status === "delivered").length, 1);
  assert.equal(ledger.filter((entry) => entry.stage === "run_finished").length, 1);
  assert.equal(ledger.some((entry) => entry.stage === "delivery_pending"), true);
});
test("T8: a merged agent PR without a cursor is not resurrected", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);

  // Cursor lost (state rebuilt), merged PR kept, an open unlabelled issue now mentioned.
  writeJson(join(h.dir, "prs.json"), [
    {
      number: 101,
      url: "https://github.com/o/r/pull/101",
      headRefName: "agent/issue-1-add-a-feature",
      baseRefName: "main",
      isDraft: true,
      state: "MERGED",
      mergedAt: "2026-11-01T12:00:00Z",
    },
  ]);

  // the mention said before the merge, given again (one said after it is a new request)
  mention(h, 1, "/abox", { at: "2026-10-31T12:00:00Z" });
  const tick = await runAgentd(h.env, ["--once"]);
  assert.equal(tick.code, 0, tick.err || tick.out);
  assert.equal(server.sessions.size, 0);
  assert.match(issueComments(h), /closed \(or its pull request was merged\), so nothing will happen/);
  const state = currentState(h);
  assert.equal(state.active, null);
  assert.deepEqual(Object.keys(state.threads).filter((key) => followedThread(h, key.slice("github:".length))), []);
});
test("T9: two repos share one job slot, first mention first, across repos", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Add another feature");
  const issueB = {
    number: 3,
    title: "Add the same feature",
    labels: [],
    state: "OPEN",
    updatedAt: "now",
    url: "https://github.com/o/s/issues/3",
  };
  addRepo(h, "o/s", [issueB], {
    3: { ...issueB, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });

  mention(h, 1, "/abox");
  mention(h, 3, "/abox", { repo: "o/s" });
  mention(h, 2, "/abox");

  const claimed: string[] = [];
  let lastRunID: string | null = null;
  let idleAfterLastClaim = false;
  for (let i = 0; i < 80; i += 1) {
    const result = await runAgentd(h.env, ["--once"]);
    assert.equal(result.code, 0, `${result.err}\n${result.out}`);
    const active = currentState(h).active as Record<string, any> | null;
    if (active && active.run_id !== lastRunID) {
      claimed.push(active.thread);
      lastRunID = active.run_id;
      idleAfterLastClaim = false;
    } else if (!active && claimed.length > 0) {
      idleAfterLastClaim = true;
    }
    if (claimed.length === 3 && idleAfterLastClaim) break;
  }

  assert.deepEqual(claimed, ["o/r#1", "o/s#3", "o/r#2"]);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 2);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs-o_s.json"), []).length, 1);
  assert.doesNotMatch(readFileSync(join(h.dir, "labels.txt"), "utf8"), /agent:blocked/);
  assert.equal(currentState(h).active, null);
  assert.deepEqual(currentState(h).mentions.pending, []);
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*/, "no status comment");
});
