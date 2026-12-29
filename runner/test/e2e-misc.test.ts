import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, answerRounds, PASSWORD, VERDICT, NEEDS_INFO, readJson, writeJson, startFakeServer, harness, triageSessionCount, leadSessionCount, mention, reactions, issueComments, pullComments, currentState, followedThread, ledgerEvents, cleanup, runAgentd, spawnAgentd, waitFor, stopAll, connect, runUntil, deliveredPrs, labelsOf, ANSWER, CORRECTION_TURNS, deliverViaMention, assertTaskInFirstStep } from "./e2e-harness.js";

goldens();

test("P1b: an agentd started paused writes the whole status: its runs (a waiting one in no slot), queue, slots and spend", async (t) => {
  const h = harness();
  t.after(() => h.dispose());
  writeFileSync(join(h.dir, "STANDBY"), "");
  rmSync(join(h.svc, "agent-harness-1"), { recursive: true, force: true }); // no harness installed
  writeJson(join(h.dir, "capacity.json"), { slots: 2, computed: 3, limited_by: "cpu", override: 2 });
  const run = (issue: number, extra: Record<string, unknown>) => ({
    run_id: `r${issue}`, source: "github", thread: `o/r#${issue}`, repo: "o/r", number: issue, title: `#${issue}`, branch: `agent/issue-${issue}`, base: "main", change: null,
    started_at: "2026-11-17T01:00:00.000Z", timeout_at: "2026-11-17T03:00:00.000Z", last_idle_ms: 0,
    baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null, resume_sent: false, wake_at: null,
    ...extra,
  });
  writeJson(join(h.state, "state.json"), {
    schema_version: 1,
    updated_at: new Date().toISOString(),
    last_repo: null,
    server_instances: {},
    runs: [
      run(1, { phase: "building", session_id: "ses_1", slot: 1, cost_usd: 0.25, last_activity_at: "2026-11-17T01:20:00.000Z" }),
      run(2, { phase: "waiting", session_id: "pending", waiting: { reason: "run #1 is changing `src`", since: "2026-11-17T01:05:00.000Z", blocker: 1 } }),
    ],
    mentions: { processed: {}, pending: [{ source: "github", thread: "o/s#5", repo: "o/s", item: "o/s#issue:7", item_thread: "o/s#5", author: "alice", ref: "7", message: "", reply_to: "issue:5", queued_at: "2026-11-17T01:06:00.000Z" }], throttle: {} },
    spend: { [new Date().toISOString().slice(0, 10)]: 0.5 },
  });
  const result = await runAgentd(h.env, ["--once"]);
  assert.equal(result.code, 0, result.err);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "paused");
  // paused, it still says what it waits for, as a running agentd does
  assert.equal(status.waiting, "agent-harness@1");
  assert.equal(status.warnings.length, 1);
  assert.match(status.warnings[0], /^no harness is installed \(agent-harness@1\), so agentd starts no work\. Add one in Configuration > Extensions/);
  assert.deepEqual(
    status.runs.map((entry: Record<string, any>) => [entry.source, entry.thread, entry.slot, entry.phase, entry.waiting?.reason ?? null]),
    [
      ["github", "o/r#1", 1, "building", null],
      ["github", "o/r#2", null, "waiting", "run #1 is changing `src`"],
    ],
  );
  // each run's agents' last activity: the kept one, else the run's start
  assert.deepEqual(status.runs.map((entry: Record<string, any>) => entry.last_activity_at), ["2026-11-17T01:20:00.000Z", "2026-11-17T01:00:00.000Z"]);
  assert.deepEqual(status.queue, [{ source: "github", thread: "o/s#5", repo: "o/s", queued_at: "2026-11-17T01:06:00.000Z" }]);
  assert.equal(status.queue_len, 1);
  assert.deepEqual(status.capacity, { slots: 2, computed: 3, limited_by: "cpu", override: 2, headroom_refusal: null });
  assert.equal(status.spend_today_usd, 0.5);
  assert.equal(typeof status.budget_day_usd, "number");
});

test("P1c: an agentd started paused checks the models from the harness's catalog (no session, no turn) and says them and the server", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  writeFileSync(join(h.dir, "STANDBY"), "");
  const result = await runAgentd(h.env, ["--once"]);
  assert.equal(result.code, 0, result.err);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "paused");
  assert.notEqual(status.server.version, "unknown");
  assert.ok(status.server.pid > 0, JSON.stringify(status.server));
  assert.equal(status.models?.lead, "deepseek/deepseek-flash");
  assert.equal(status.model_problem, null);
  assert.equal(server.sessions.size, 0, "the check opens no session");
});

test("P1: the daemon stays alive while paused and resumes without a restart", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  const pausedFile = join(h.dir, "STANDBY");
  writeFileSync(pausedFile, "");
  const statusFile = join(h.state, "status.json");

  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });
  child.stderr?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });

  await waitFor(() => {
    try {
      return readJson<Record<string, unknown>>(statusFile, {}).state === "paused";
    } catch {
      return false;
    }
  });
  assert.equal(child.exitCode, null, "the daemon exited while paused");

  rmSync(pausedFile, { force: true });
  await waitFor(() => {
    try {
      const state = readJson<Record<string, unknown>>(statusFile, {}).state;
      return state === "idle" || state === "running";
    } catch {
      return false;
    }
  });

  writeFileSync(pausedFile, "");
  await waitFor(() => {
    try {
      return readJson<Record<string, unknown>>(statusFile, {}).state === "paused";
    } catch {
      return false;
    }
  });
  assert.equal(child.exitCode, null, "the daemon exited after a mid-run pause");
  rmSync(pausedFile, { force: true });
  await waitFor(() => {
    try {
      return readJson<Record<string, unknown>>(statusFile, {}).state === "idle";
    } catch {
      return false;
    }
  });

  const exited = new Promise<number | null>((resolve) => child.once("exit", resolve));
  child.kill("SIGTERM");
  const code = await exited;
  assert.equal(code, 0, output);
  assert.match(output, /"msg":"resumed"/);
});

test("G1: the task is in the first model step of triage, the lead and a correction, behind the plugin's synthetic block", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 2, leadTurns: CORRECTION_TURNS },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverViaMention(h);
  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 16);

  const sessions = [...server.sessions.values()];
  assert.deepEqual(
    sessions.map((session) => session.agent),
    ["triage", "lead", "lead"],
    "a triage, the build lead and the correction lead",
  );
  for (const session of sessions) {
    // The plugin's block and the task reach the model in one step.
    assert.deepEqual(session.steps, [["synthetic", "user"]], `${session.agent} ${session.id}`);
  }
  assertTaskInFirstStep(server);
});

test("N1: a plain reply waits for its debounce and a command goes at once: the command answers the round and the task builds; a stranger does nothing", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { verdicts: [NEEDS_INFO, VERDICT] },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 8);
  assert.equal(triageSessionCount(server), 1);
  assert.match(issueComments(h), /1\. \*\*Content\*\*: What should the new file contain\? → \*Recommended: The word implemented\*[\s\S]*\n\nReply here to answer, or `\/abox go` to accept the recommendations for the rest\.\n\n<sub>abox · questions · round 1 of 5<\/sub>/);

  mention(h, 1, "Use feature.txt containing the word implemented.", { author: "bob", association: "MEMBER" });
  mention(h, 1, "/abox sure, do whatever", { author: "mallory", association: "NONE" });
  for (let i = 0; i < 2; i += 1) await runAgentd(h.env, ["--once"]);
  assert.equal(triageSessionCount(server), 1, "a plain reply waits in the inbox (60 s), and a stranger re-triages nothing");
  assert.equal(labelsOf(h, 1).has("agent:waiting"), true);

  // the exact form: free text with one question open goes to the interpreter first
  mention(h, 1, "/abox 1: use feature.txt containing the word implemented");
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);

  assert.equal(triageSessionCount(server), 2);
  assert.equal(leadSessionCount(server), 1);
  assert.equal(labelsOf(h, 1).has("agent:waiting"), false);
  assert.equal(labelsOf(h, 1).has("agent:review"), true);
  assert.equal(followedThread(h, "o/r#1")?.rounds, 2);
  const secondTriage = server.prompts.filter((prompt) => prompt.agent === "triage")[1];
  // a command goes at once, never delayed: its words are the answer; the plain reply is read after it
  assert.match(String(secondTriage?.text), /## Decisions[\s\S]*\n1\. Content: use feature\.txt containing the word implemented\n/);
});

test("N2: five rounds of questions end in agent:blocked", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [NEEDS_INFO] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await answerRounds(h, server, 6);
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked"), 12);

  assert.equal(triageSessionCount(server), 6);
  assert.equal(labelsOf(h, 1).has("agent:waiting"), false);
  assert.match(issueComments(h), /<sub>abox · questions · round 5 of 5<\/sub>/);
  assert.match(issueComments(h), /triage still had questions after 5 rounds; no further automatic triage will run\. Reply with the answers, and abox tries again\.\n\n- /);
  assert.equal(followedThread(h, "o/r#1")?.round?.n, 5);
  assert.equal(leadSessionCount(server), 0);
});

test("R1: /abox on a blocked issue retries with the message as guidance", async (t) => {
  const h = harness({ test: ['test -f "$FAKE_GH_DIR/tests-ok"'] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked"), 14);
  assert.equal(deliveredPrs(h), 0);
  assert.match(issueComments(h), /tests failed/);
  assert.match(issueComments(h), /Reply with the fix or a decision, and abox tries again\./);

  writeFileSync(join(h.dir, "tests-ok"), "");
  mention(h, 1, "/abox the test command passes now");
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);

  assert.equal(deliveredPrs(h), 1);
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  assert.equal(labelsOf(h, 1).has("agent:review"), true);
  const secondLead = server.prompts.filter((prompt) => prompt.agent === "lead")[1];
  assert.match(String(secondLead?.text), /the test command passes now/);
});

test("A1: a question goes from triage to the explorer, answered with no questions, no label and no build", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { verdicts: [ANSWER, VERDICT] });
  cleanup(t, h, server);
  connect(h, server);
  const ask = mention(h, 1, "/abox what does feature.txt need to say?");

  await runUntil(h, () => currentState(h).active === null && issueComments(h).includes("nothing needs to change"), 12);

  assert.match(issueComments(h), /feature\.txt holds the word implemented/);
  assert.match(issueComments(h), /<sub>abox · answer · \$[0-9.]+ · run [0-9a-f]{8}<\/sub>/);
  assert.doesNotMatch(issueComments(h), /not actionable|Questions/);
  assert.equal(labelsOf(h, 1).has("agent:waiting"), false);
  assert.equal(labelsOf(h, 1).has("agent:working"), false);
  assert.equal(leadSessionCount(server), 0);
  assert.equal(deliveredPrs(h), 0);
  assert.equal(
    ledgerEvents(h).find((event) => event.stage === "run_finished")?.verdict,
    "question",
  );
  assert.match(reactions(h).join("\n"), new RegExp(`comments/${ask.id}/reactions`));

  mention(h, 1, "/abox ok, create it");
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);
  assert.equal(deliveredPrs(h), 1);
});

test("R2: a retry that cannot look up the pull request yet leaves the block in place and tries again", async (t) => {
  const h = harness({ test: ['test -f "$FAKE_GH_DIR/tests-ok"'] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked"), 14);

  writeFileSync(join(h.dir, "tests-ok"), "");
  writeJson(join(h.dir, "rate-limit.json"), { match: "GET /repos/o/r/pulls?state=open", message: "API rate limit exceeded for test" });
  const retry = mention(h, 1, "/abox try again");
  const limited = await runAgentd(h.env, ["--once"]);
  assert.equal(limited.code, 0, limited.err || limited.out);

  assert.equal(labelsOf(h, 1).has("agent:blocked"), true, "the block stays until the retry actually starts");
  assert.equal(currentState(h).active, null);
  assert.equal(currentState(h).mentions.processed[`github:o/r#issue:${retry.id}`], undefined);

  rmSync(join(h.dir, "rate-limit.json"), { force: true });
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);
  assert.equal(deliveredPrs(h), 1);
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  assert.equal(labelsOf(h, 1).has("agent:review"), true);
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${retry.id}`]);
});

test("GR1: agentd does not start with an ABOX_AGENTD_GIT_REMOTE that is not a local repository, and never falls back to GitHub", async (t) => {
  const refused =
    "ABOX_AGENTD_GIT_REMOTE is a test setting for local repositories only (an absolute path, file:///… or http:// on 127.0.0.1, localhost or [::1]): agentd does not start with it set to anything else";
  for (const value of ["https://github.com/{owner}/{name}.git", "http://example.com/{owner}/{name}.git", "relative/{owner}__{name}.git", ""]) {
    const h = harness();
    const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
    cleanup(t, h, server);
    connect(h, server);
    mention(h, 1, "/abox");
    h.env.ABOX_AGENTD_GIT_REMOTE = value;

    const result = await runAgentd(h.env, ["--once"]);

    assert.equal(result.code, 1, value);
    const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
    assert.equal(status.error, refused, value);
    assert.match(result.out, /"msg":"fatal","error":"ABOX_AGENTD_GIT_REMOTE is a test setting for local repositories only/, value);
    assert.ok(!existsSync(join(h.dir, "gh-calls.txt")), `${value}: GitHub was asked`);
    assert.equal(currentState(h).active ?? null, null, `${value}: work started`);
  }
});

test("U13: a repository the box cannot push to: no run, one reply with the fix; push given, the next /abox runs", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  writeJson(join(h.dir, "gh-repos.json"), [{ full_name: "o/r", permissions: { push: false } }]);
  mention(h, 1, "/abox");
  await runUntil(h, () => /cannot push/.test(issueComments(h)), 4);
  assert.match(issueComments(h), /The box cannot push to o\/r\. Give bot write access to o\/r on GitHub, then comment `\/abox` again\./);
  assert.equal(triageSessionCount(server), 0, "no run");
  assert.equal(labelsOf(h, 1).has("agent:working"), false, "never claimed");

  mention(h, 1, "/abox please");
  const again = await runAgentd(h.env, ["--once"]);
  assert.equal(again.code, 0, again.err || again.out);
  assert.equal(issueComments(h).match(/cannot push/g)?.length, 1, "said once on the thread");
  assert.equal(triageSessionCount(server), 0);

  writeJson(join(h.dir, "gh-repos.json"), [{ full_name: "o/r", permissions: { push: true } }]);
  mention(h, 1, "/abox now");
  await runUntil(h, () => deliveredPrs(h) > 0 && currentState(h).active === null, 16);
  assert.equal(deliveredPrs(h), 1);
});

test("H1: a new issue and its /abox read in one poll get no hint: the task starts, and the thread holds no hint", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  const ask = mention(h, 1, "/abox");
  // the new issue, its body with no command (the source's `opened`), listed in the same page as the command
  const opened = new Date(Date.parse(ask.at) - 1_000).toISOString();
  writeJson(join(h.dir, "stream-bodies.json"), [
    { id: 1, number: 1, title: "Add a feature", body: "Please add a feature.", user: { login: "alice" }, created_at: opened, updated_at: opened },
  ]);
  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 12);
  assert.doesNotMatch(issueComments(h), /to start, or/, "no hint under the person's /abox");
  assert.equal(deliveredPrs(h), 1);
});
