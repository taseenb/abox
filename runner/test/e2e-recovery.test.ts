import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, PASSWORD, type FakeServer, readJson, writeJson, startFakeServer, git, harness, labelSet, mention, currentState, runAgentd, deliverInitialBuild, connect, runUntil, commentsOn } from "./e2e-harness.js";

goldens();

test("server auth is required", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = "wrong-password";

  const result = await runAgentd(h.env, ["--once"]);
  assert.notEqual(result.code, 0);
  assert.match(`${result.err}${result.out}`, /401|Unauthorized/i);
});

test("a permission request is rejected with a message and blocks the run", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { permission: true },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  mention(h, 1, "/abox");

  let last = { code: 0, out: "", err: "" };
  for (let i = 0; i < 8; i += 1) {
    last = await runAgentd(h.env, ["--once"]);
    assert.equal(last.code, 0, `${last.err}\n${last.out}`);
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    if (labels.includes("agent:blocked")) break;
  }
  assert.match(last.out + last.err, /rejected a pending permission/);
  assert.equal(server.permissionReplies.length, 1);
  assert.equal(server.permissionReplies[0]?.decision, "reject");
  assert.equal(typeof server.permissionReplies[0]?.message, "string");
  assert.ok((server.permissionReplies[0]?.message as string).length > 0);
  const labels = readFileSync(join(h.dir, "labels.txt"), "utf8");
  assert.match(labels, /--add-label agent:blocked/);
  assert.match(readFileSync(join(h.dir, "comments.txt"), "utf8"), /permission request rejected/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  const state = currentState(h);
  assert.equal(state.active, null);
});

test("corrupt state exits non-zero instead of discarding the claim", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  writeFileSync(join(h.state, "state.json"), "{not json\n");

  const result = await runAgentd(h.env, ["--once"]);
  assert.notEqual(result.code, 0);
  assert.match(`${result.err}${result.out}`, /state\.json is corrupt/);
});

test("a server PID change wakes an orphaned turn exactly once and finishes", async (t) => {  const h = harness();
  const first = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  let second: FakeServer | undefined;
  t.after(async () => {
    await first.close();
    if (second) await second.close();
    h.dispose();
  });
  connect(h, first);
  mention(h, 1, "/abox");

  const start = await runAgentd(h.env, ["--once"]);
  assert.equal(start.code, 0, start.err || start.out);
  const started = currentState(h);
  assert.equal(started.active?.phase, "triaging");

  await first.close();
  second = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { sessions: first.sessions, pid: process.pid + 1 },
  );
  connect(h, second);

  await runUntil(h, () => readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0, 12);

  assert.equal(second.synthetics.length, 1);
  assert.equal(second.synthetics[0]?.resume, true);
  assert.match(String(second.synthetics[0]?.text), /server restarted/i);
  const state = currentState(h);
  assert.equal(state.active, null);
  assert.deepEqual(state.server_instances, { opencode: String(process.pid + 1) });
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
});

test("a stale agent:working label is removed when no run is active", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);

  const issues = readJson<Array<Record<string, any>>>(join(h.dir, "issues.json"), []);
  if (issues[0]) {
    issues[0].labels = [{ name: "agent:review" }, { name: "agent:working" }];
  }
  writeJson(join(h.dir, "issues.json"), issues);

  const tick = await runAgentd(h.env, ["--once"]);
  assert.equal(tick.code, 0, tick.err || tick.out);
  assert.match(readFileSync(join(h.dir, "labels.txt"), "utf8"), /--remove-label agent:working/);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:working"), false);
  assert.equal(labels.has("agent:review"), true);
  assert.equal(server.sessions.size, 0);
});

test("a correction timeout interrupts and blocks without a push", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 2,
      leadTurns: [
        { file: "feature.txt", content: "implemented\n", polls: 2 },
        { file: "feature.txt", content: "implemented\ncorrected\n", polls: 30 },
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
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.repos[0].timeout_min = 0.01;
  writeJson(join(h.dir, "config.json"), config);
  mention(h, 101, "/abox please correct this");

  await runUntil(
    h,
    () => currentState(h).active?.phase === "correcting",
    4,
  );

  execFileSync("sleep", ["1"]);

  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  }, 4);

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /timed out after 0 minutes/);
  const state = currentState(h);
  assert.equal(state.active, null);
  assert.equal(git(["rev-parse", branch], h.origin).trim(), headBefore);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
  // the notice on the pull request's conversation too
  assert.match(commentsOn(h, 101), /timed out after 0 minutes/);
});
