/**
 * run-state@1 end to end: agentd as a daemon serves the contract on ABOX_RUN_STATE_SOCKET (where systemd's handed
 * socket stands on a box), over the fake OpenCode server. A run is read through it while it builds, then its moments
 * from its start to its end; the epoch is agentd's start throughout. Served while agentd waits too (paused, for its
 * harness): systemd queues a consumer's connection, and nothing answered it. One tick (`--once`) serves nothing.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";

import type { EventsAnswer, HealthAnswer, RunsAnswer } from "../../contracts/run-state@1/types.js";
import { noGoldens, startFakeServer, harness, mention, ledgerEvents, connect, spawnAgentd, runAgentd, waitFor, stopAll, deliveredPrs, readJson, writeJson, type Harness } from "./e2e-harness.js";

noGoldens();

function get<T>(socket: string, path: string): Promise<{ status: number; body: T }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, method: "GET" }, (res) => {
      let text = "";
      res.on("data", (chunk: Buffer) => (text += chunk.toString("utf8")));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: JSON.parse(text) as T }));
    });
    req.on("error", reject);
    req.end();
  });
}

/** A harness whose agentd serves run-state@1 on a short path (macOS allows 104 bytes a socket path). */
function served(t: { after: (fn: () => void | Promise<void>) => void }): { h: Harness; socket: string; procs: ChildProcess[] } {
  const h = harness();
  const dir = mkdtempSync("/tmp/abox-rs-");
  const socket = join(dir, "core.sock");
  h.env.ABOX_RUN_STATE_SOCKET = socket;
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    h.dispose();
    rmSync(dir, { recursive: true, force: true });
  });
  return { h, socket, procs };
}

test("RS1: agentd serves run-state@1 while it runs: a building run in runs, then its moments from started to ended", async (t) => {
  const { h, socket, procs } = served(t);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 6 });
  t.after(() => server.close());
  connect(h, server);
  mention(h, 1, "/abox");

  const spawned = Date.now();
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  // the socket exists before the log line has come through the pipe: wait for both
  await waitFor(() => (existsSync(socket) && output.includes('"msg":"run-state@1 served"')) || child.exitCode !== null, 20_000);
  assert.ok(existsSync(socket), `agentd made no socket:\n${output}`);
  assert.match(output, /"msg":"run-state@1 served"/);

  const health = await get<HealthAnswer>(socket, "/health");
  assert.equal(health.status, 200);
  assert.equal(health.body.status, "ok");
  const epoch = health.body.epoch;
  // the epoch is agentd's start: after the spawn, before the first answer
  assert.ok(Date.parse(epoch) >= spawned - 1000 && Date.parse(epoch) <= Date.now(), `epoch ${epoch}`);

  // the run in flight, read while it builds (each read a fresh connection, as a consumer's poll)
  let building: RunsAnswer | undefined;
  const deadline = Date.now() + 30_000;
  while (building === undefined && Date.now() < deadline) {
    const runs = await get<RunsAnswer>(socket, "/runs");
    if (runs.body.runs.some((run) => run.phase === "building")) building = runs.body;
    else await new Promise((resolve) => setTimeout(resolve, 25));
  }
  assert.ok(building, `no building run was read:\n${output}`);
  assert.equal(building.epoch, epoch);
  const [run] = building.runs;
  assert.equal(building.runs.length, 1);
  assert.equal(run?.thread, "o/r#1");
  assert.equal(run?.repo, "o/r");
  assert.ok(run?.started_at);

  await waitFor(() => ledgerEvents(h).some((event) => event.stage === "run_finished"), 30_000);
  assert.equal(deliveredPrs(h), 1);
  const runId = String(ledgerEvents(h).find((event) => event.stage === "run_started")?.run_id);
  assert.equal(run?.run_id, runId);

  const events = await get<EventsAnswer>(socket, "/events");
  assert.equal(events.status, 200);
  assert.equal(events.body.epoch, epoch);
  assert.equal(events.body.gap, false);
  const moments = events.body.events;
  assert.deepEqual(moments.map((m) => m.seq), moments.map((_, i) => i + 1), "seq rises by one from 1");
  assert.equal(events.body.next, moments.length);
  assert.ok(moments.every((m) => m.run_id === runId && m.thread === "o/r#1" && m.repo === "o/r"));
  const said = moments.map((m) => [m.kind, m.phase ?? m.outcome ?? `${m.from}>${m.state}`].join(" "));
  // each phase said once, when the run entered it (a phase has no line of its own: the next line of the run says it);
  // the task's states as it entered them: claimed before its run started, in review once delivered
  assert.deepEqual(said, ["task idle>working", "started triaging", "phase building", "phase delivering", "task working>review", "ended delivered"]);
  // nothing a run or a task says beyond its ids, phase, state and times
  assert.ok(moments.every((m) => Object.keys(m).every((k) => ["seq", "at", "kind", "run_id", "source", "thread", "repo", "phase", "outcome", "state", "from"].includes(k))));

  // the run ended: none in flight; a cursor at the end has nothing new
  let inFlight = (await get<RunsAnswer>(socket, "/runs")).body.runs;
  for (let i = 0; i < 400 && inFlight.length > 0; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 25));
    inFlight = (await get<RunsAnswer>(socket, "/runs")).body.runs;
  }
  assert.deepEqual(inFlight, []);
  const none = await get<EventsAnswer>(socket, `/events?after=${events.body.next}`);
  assert.deepEqual(none.body.events, []);
  assert.equal(none.body.next, events.body.next);
});

test("RS2: one tick (--once) serves nothing, the path set or not", async (t) => {
  const { h, socket } = served(t);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(() => server.close());
  connect(h, server);
  const result = await runAgentd(h.env, ["--once"]);
  assert.equal(result.code, 0, result.err);
  assert.equal(existsSync(socket), false);
  assert.doesNotMatch(result.out + result.err, /run-state@1/);
});

/** agentd spawned with its output kept; resolves once its socket is there and it said so (or it exited). */
async function spawned(h: Harness, socket: string, procs: ChildProcess[]): Promise<{ child: ChildProcess; output: () => string }> {
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (output += chunk.toString("utf8")));
  await waitFor(() => (existsSync(socket) && output.includes('"msg":"run-state@1 served"')) || child.exitCode !== null, 20_000);
  assert.ok(existsSync(socket), `agentd made no socket:\n${output}`);
  return { child, output: () => output };
}

function statusOf(h: Harness): Record<string, unknown> {
  try {
    return readJson<Record<string, unknown>>(join(h.state, "status.json"), {});
  } catch {
    return {};
  }
}

test("RS3: agentd started paused answers run-state@1 while paused, then serves on resumed, its epoch the start's", async (t) => {
  const { h, socket, procs } = served(t);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 2 });
  t.after(() => server.close());
  connect(h, server);
  mention(h, 1, "/abox");
  const paused = join(h.dir, "STANDBY");
  writeFileSync(paused, "");

  const { child, output } = await spawned(h, socket, procs);
  await waitFor(() => statusOf(h).state === "paused", 20_000);
  const health = await get<HealthAnswer>(socket, "/health");
  assert.equal(health.status, 200, output());
  assert.equal(health.body.status, "ok");
  const epoch = health.body.epoch;
  assert.deepEqual((await get<RunsAnswer>(socket, "/runs")).body, { epoch, runs: [] });
  assert.deepEqual((await get<EventsAnswer>(socket, "/events")).body, { epoch, events: [], next: 0, gap: false });
  assert.equal(statusOf(h).state, "paused", "answering changed nothing");

  // resumed: the daemon's run answers on the same socket, its moments on the start's epoch
  rmSync(paused, { force: true });
  await waitFor(() => ledgerEvents(h).some((event) => event.stage === "run_finished"), 30_000);
  assert.equal(deliveredPrs(h), 1);
  const events = await get<EventsAnswer>(socket, "/events");
  assert.equal(events.body.epoch, epoch);
  assert.deepEqual(events.body.events.map((m) => m.kind).slice(0, 2), ["task", "started"], "the claim's task moment, then the run's start");
  assert.equal(events.body.events.at(-1)?.kind, "ended");
  assert.equal(child.exitCode, null, output());
  assert.equal((output().match(/"msg":"run-state@1 served"/g) ?? []).length, 1, "served once, from the start");
});

test("RS4: agentd waiting for its harness answers run-state@1 with the state file's runs", async (t) => {
  const { h, socket, procs } = served(t);
  rmSync(join(h.svc, "agent-harness-1"), { recursive: true, force: true }); // no harness installed
  writeJson(join(h.state, "state.json"), {
    schema_version: 1, updated_at: new Date().toISOString(), last_repo: null, server_instances: {},
    runs: [{
      run_id: "r1", source: "github", thread: "o/r#1", repo: "o/r", number: 1, title: "#1", branch: "agent/issue-1", base: "main",
      change: null, phase: "building", session_id: "ses_1", started_at: "2026-12-10T01:00:00.000Z", timeout_at: "2026-12-10T03:00:00.000Z",
      last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null,
      resume_sent: false, wake_at: null,
    }],
    mentions: { processed: {}, pending: [], throttle: {} }, spend: {},
  });

  const { output } = await spawned(h, socket, procs);
  await waitFor(() => statusOf(h).waiting === "agent-harness@1", 20_000);
  const runs = await get<RunsAnswer>(socket, "/runs");
  assert.equal(runs.status, 200, output());
  assert.deepEqual(runs.body.runs.map((run) => [run.run_id, run.thread, run.phase, run.started_at]), [["r1", "o/r#1", "building", "2026-12-10T01:00:00.000Z"]]);
  assert.equal((await get<HealthAnswer>(socket, "/health")).body.epoch, runs.body.epoch);
});
