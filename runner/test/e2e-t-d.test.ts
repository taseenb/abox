import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  PASSWORD,
  readJson,
  writeJson,
  startFakeServer,
  git,
  harness,
  setPullState,
  labelSet,
  mention,
  reactions,
  currentState,
  followedThread,
  ledgerEvents,
  runAgentd,
  spawnAgentd,
  waitFor,
  stopAll,
  streamFile,
  deliverInitialBuild,
  connect,
  runUntil,
  assertTaskInFirstStep,
  shownOn,
} from "./e2e-harness.js";

goldens();

test("T6/T9: a GitHub rate limit backs off discovery without blocking the issue", async (t) => {
  const h = harness();
  // The claim's tick is held at the triage session's creation until agentd has its SIGTERM: it ends that tick and stops
  // before the next one, so the recording is always the claim's tick (no later heartbeat, poll or read; ticks are 25 ms).
  let held = false;
  let release = (): void => {};
  const go = new Promise<void>((resolve) => {
    release = resolve;
  });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      beforeCreate: async () => {
        held = true;
        await go;
      },
    },
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    release();
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  h.env.ABOX_AGENTD_RATE_LIMIT_BASE_MS = "1500";
  h.env.ABOX_AGENTD_RATE_LIMIT_MAX_MS = "1500";
  writeJson(join(h.dir, "rate-limit.json"), {
    match: "issues/comments",
    message: "API rate limit exceeded for test",
  });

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

  await waitFor(() => typeof readJson<Record<string, any>>(statusFile, {}).rate_limited_until === "string");
  const during = readJson<Record<string, any>>(statusFile, {});
  assert.equal(during.rate_limit_scope, "mention discovery");
  assert.match(String(during.rate_limited_until), /T/);
  assert.equal(during.state, "idle");

  await new Promise((resolve) => setTimeout(resolve, 300));
  const calls = readFileSync(join(h.dir, "gh-calls.txt"), "utf8").split("\n").filter(Boolean).length;
  await new Promise((resolve) => setTimeout(resolve, 400));
  const later = readFileSync(join(h.dir, "gh-calls.txt"), "utf8").split("\n").filter(Boolean).length;
  assert.equal(later, calls, "discovery called GitHub during the rate-limit backoff");
  assert.match(output, /the repo host rate limited; backing off discovery/);
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.equal(existsSync(join(h.dir, "labels.txt")), false);

  // The recorded status is the claim's tick's heartbeat, written before that tick's discovery: a back-off that expired
  // between the two would record rate-limited. So the mention is hidden until a heartbeat says the back-off is over
  // (ticks go on meanwhile, nothing to claim; the cursor stays where it was), then shown again for the claim.
  const issues = streamFile(h, "o/r", "issues");
  const stream = readFileSync(issues, "utf8");
  writeJson(issues, []);
  rmSync(join(h.dir, "rate-limit.json"), { force: true });
  await waitFor(() => readJson<Record<string, any>>(statusFile, {}).sources?.github?.state === "ok");
  writeFileSync(issues, stream);
  await waitFor(() => currentState(h).active !== null);
  // the log line comes through the child's stdout pipe, which can arrive after state.json shows the claim
  await waitFor(() => /claiming thread/.test(output));
  const state = currentState(h);
  assert.equal(state.active?.repo, "o/r");
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.doesNotMatch(readFileSync(join(h.dir, "labels.txt"), "utf8"), /agent:blocked/);

  // stop inside the claim's tick: SIGTERM while it is held, the stop logged, then the tick goes on to its end
  await waitFor(() => held);
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  child.kill("SIGTERM");
  await waitFor(() => /shutting down/.test(output));
  release();
  await exited;
  assert.match(output, /triage prompt queued/);
});
test("T1: a bare /abox becomes a tested draft PR, acknowledged, idempotently", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  const trigger = mention(h, 1, "/abox");

  const check = await runAgentd(h.env, ["--check"]);
  assert.equal(check.code, 0, check.err || check.out);
  assert.match(check.out, /deepseek\/deepseek-flash/);
  assert.deepEqual(JSON.parse(check.out).limits, { max_cost_per_run_usd: 1, max_cost_per_day_usd: 15, max_builders_per_run: 1 });

  let last = { code: 0, out: "", err: "" };
  for (let i = 0; i < 12; i += 1) {
    last = await runAgentd(h.env, ["--once"]);
    assert.equal(last.code, 0, `${last.err}\n${last.out}`);
    const state = currentState(h);
    if (state.active === null && readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0) break;
  }

  const state = currentState(h);
  assert.equal(state.active, null);
  assert.equal(state.schema_version, 1);
  assert.deepEqual(state.server_instances, { opencode: String(process.pid) });

  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  assert.equal(prs.length, 1);
  assert.equal(prs[0]?.isDraft, true);
  assert.equal(prs[0]?.headRefName, "agent/issue-1-add-a-feature");
  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(body, /Closes #1/);
  assert.match(body, /## Validation/);
  assert.match(body, /test -f feature\.txt.*→ exit 0/);
  assert.match(body, /Model: `deepseek\/deepseek-flash`/);
  assert.match(body, /Implemented feature\.txt/);

  const labels = readFileSync(join(h.dir, "labels.txt"), "utf8");
  assert.match(labels, /--add-label agent:working/);
  assert.match(labels, /--add-label agent:review/);
  assert.match(labels, /--remove-label agent:working/);
  assert.match(readFileSync(join(h.dir, "comments.txt"), "utf8"), /Draft PR \[#101\]\(https:\/\/github\.com\/o\/r\/pull\/101\)/);

  assert.equal(existsSync(join(h.dir, "setup-ran")), true);
  assert.equal(existsSync(join(h.dir, "test-ran")), true);

  const branches = git(["branch", "--list"], h.origin).toString();
  assert.match(branches, /agent\/issue-1-add-a-feature/);
  const main = git(["rev-parse", "main"], h.origin).trim();
  const seedMain = git(["rev-parse", "main"], join(h.dir, "seed")).trim();
  assert.equal(main, seedMain);

  const ledger = readFileSync(join(h.state, "runs.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line) as Record<string, any>);
  const stages = ledger.map((entry) => entry.stage);
  for (const stage of ["run_started", "triage_started", "triage_verdict", "build_started", "tests", "delivery", "run_finished"]) {
    assert.ok(stages.includes(stage), `missing ledger stage ${stage}: ${stages.join(",")}`);
  }

  const testsEvent = ledger.find((entry) => entry.stage === "tests");
  assert.equal(testsEvent?.status, "passed");
  const validation = testsEvent?.validation as Array<{ command: string; code: number }>;
  assert.ok(
    validation.some((entry) => entry.command === 'test -f feature.txt && touch "$FAKE_GH_DIR/test-ran"'),
    `the gate command is missing from the ledger: ${JSON.stringify(validation)}`,
  );
  assert.ok(validation.every((entry) => entry.code === 0), "a validation command did not pass");

  assert.equal(server.prompts.length >= 2, true);
  assert.ok(server.prompts.every((prompt) => prompt.kind === "start" && prompt.delivery === "steer"));
  assertTaskInFirstStep(server);
  assert.deepEqual(
    [...server.sessions.values()].map((session) => session.model),
    [
      { providerID: "deepseek", id: "deepseek-flash" },
      { providerID: "deepseek", id: "deepseek-flash" },
    ],
  );

  assert.deepEqual(reactions(h), [`repos/o/r/issues/comments/${trigger.id}/reactions content=eyes`]);
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${trigger.id}`], "the mention was not recorded");
  const started = ledgerEvents(h).find((event) => event.stage === "run_started");
  assert.equal(started?.trigger?.ref, String(trigger.id));
  assert.equal(started?.trigger?.author, "alice");

  const after = await runAgentd(h.env, ["--once"]);
  assert.equal(after.code, 0, after.err || after.out);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1);
});
test("a not-actionable triage asks questions and stops without a build", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      verdict: JSON.stringify({
        actionable: false,
        confidence: 0.95,
        summary: "This is a question, not a code task",
        reason: "There are no acceptance criteria",
        questions: [{ topic: "Flag", question: "What should the new flag do?", recommended: "Print the version" }],
        plan: [],
        risk: "low",
      }),
    },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => {
    const state = currentState(h);
    return state.active === null && existsSync(join(h.dir, "labels.txt"));
  }, 6);

  const comments = readFileSync(join(h.dir, "comments.txt"), "utf8");
  assert.match(comments, /<sub>abox · questions · round 1 of 5<\/sub>/);
  assert.match(comments, /1\. \*\*Flag\*\*: What should the new flag do\? → \*Recommended: Print the version\*/);
  const labels = readFileSync(join(h.dir, "labels.txt"), "utf8");
  assert.match(labels, /--add-label agent:waiting/);
  assert.match(labels, /--remove-label agent:working/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  assert.equal([...server.sessions.values()].some((session) => session.agent === "lead"), false);
  const state = currentState(h);
  assert.equal(state.active, null);
});
test("T8: a closed agent PR blocks the issue and cleans up labels", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  await deliverInitialBuild(h);

  setPullState(h, 101, "CLOSED");
  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return followedThread(h, "o/r#1") === undefined && state.threads?.["github:o/r#1"]?.completed?.state === "closed";
    },
    4,
  );

  const state = currentState(h);
  assert.equal(state.active, null);
  // the end posts nothing: GitHub shows the close
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*|closed without merging/);
  const labels = labelSet(h);
  assert.equal(labels.has("agent:blocked"), true);
  assert.equal(labels.has("agent:working"), false);
  assert.equal(labels.has("agent:review"), false);

  const sessionsBefore = server.sessions.size;
  const after = await runAgentd(h.env, ["--once"]);
  assert.equal(after.code, 0, after.err || after.out);
  assert.equal(server.sessions.size, sessionsBefore);
});
