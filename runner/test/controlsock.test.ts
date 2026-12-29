/**
 * The control socket: a request is handed to the loop, which alone carries it out; the answer waits for
 * the loop, else says it is queued; a paused agentd takes stops; a bad body is refused; the reads answer from memory;
 * `skip` drops every source's cursor on standby, while agentd waits and at the tick, never beside a step;
 * each source is owed an ask at once, and one held back says from when.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { request as httpRequest } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { BUSY_WHY, ControlInbox, namedView, PAUSED_WHY, parseControl, passControl, serveControl, viewsOf, type ControlServer } from "../src/daemon/controlsock.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { HANDOFFS_KEPT, storeHandoff } from "../src/daemon/handoffs.js";
import { answer, openRound } from "../src/daemon/decisions.js";
import type { ActiveRun } from "../src/state.js";
import { ports, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const RUN = "20261122110000000-0a1b2c3d";
const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

async function rig(
  t: { after: (fn: () => void | Promise<void>) => void },
  waitMs = 10_000,
): Promise<{ d: Deps; served: ControlServer; sock: string; ledger: Array<Record<string, unknown>> }> {
  const dir = mkdtempSync(join(tmpdir(), "abox-csock-"));
  const sock = join(dir, "c.sock");
  const served = await serveControl(viewsOf(() => ({ state: { threads: {}, mentions: { pending: [] } } as never, runs: [] }), dir), () => {}, { ABOX_CONTROL_SOCKET: sock }, waitMs);
  assert.ok(served);
  t.after(async () => {
    await served.close();
    rmSync(dir, { recursive: true, force: true });
  });
  const ledger: Array<Record<string, unknown>> = [];
  const io = ports({ host: { access: { "o/a": { push: { ok: true }, change: { ok: true } } } } });
  const git = { forRepo: () => git, run: async () => "0".repeat(40), tryRun: async () => ({ code: 1, stdout: "", stderr: "" }), fetch: async () => {} };
  const d = makeDeps(
    testExternal({
      config: {
        repos: [REPO],
        limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1 },
        mentions: { prefix: "/abox" }, people: [], model: "p/m", roles: {}, providerEnv: [],
      } as unknown as AgentdConfig,
      paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
      ...io,
      git,
      workspace: { prepare: async () => ({}), release: async () => ({}) },
      runtime: {
        create: async () => sessionAt("ses_1", { created: 1, updated: 2 }),
        prompt: async () => ({}),
        interrupt: async () => ({ interrupted: true }),
        session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
      },
      ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => RUN, runKeys: () => null },
      trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
      server: { url: "http://x", version: "1", pid: 1 },
      models: resolveRoleModels({ model: "p/m", roles: {} } as unknown as AgentdConfig),
      modelProblem: null,
      modelKeys: [],
      isPaused: () => false,
      log: () => {},
      now: () => NOW,
      tuning: makeTuning({ tickMs: 10 }),
      controlServer: served,
    }),
  );
  served.views = viewsOf(() => ({ state: d.state.data, runs: d.store.list() }), dir);
  return { d, served, sock, ledger };
}

function running(d: Deps): ActiveRun {
  const run = {
    run_id: RUN, source: "fake", thread: "o/a#1", repo: "o/a", number: 1, title: "t", phase: "building",
    session_id: "ses_run", branch: "agent/issue-1", base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0, cost_usd: 0.5,
  } as ActiveRun;
  d.store.save(run);
  d.state.data.threads["fake:o/a#1"] = { state: "working", rounds: 1, repo: "o/a", cost_usd: 1, runs: ["20261122100000000-00000001"] };
  return run;
}

function call(sock: string, method: string, path: string, body?: string): Promise<{ status: number; body: Record<string, any> }> {
  return new Promise((resolve, reject) => {
    const req = httpRequest({ socketPath: sock, path, method }, (res) => {
      let data = "";
      res.setEncoding("utf8");
      res.on("data", (chunk: string) => (data += chunk));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: JSON.parse(data) as Record<string, any> }));
    });
    req.on("error", reject);
    req.end(body);
  });
}

const post = (sock: string, body: unknown) => call(sock, "POST", "/control", typeof body === "string" ? body : JSON.stringify(body));
/** Waits until the inbox holds `n` requests: how long a post takes to arrive depends on the computer's load. */
const holds = async (d: Deps, n: number): Promise<void> => {
  for (let i = 0; i < 1000 && d.control.held.length < n; i++) await new Promise((resolve) => setTimeout(resolve, 5));
  assert.equal(d.control.held.length, n, "the requests reached the inbox");
};
const lines = (ledger: Array<Record<string, unknown>>) => ledger.filter((event) => event.stage === "control").map((event) => [event.verb, event.via, event.answer]);

test("a request waits for the loop: the server carries nothing out, the loop's pass answers it", async (t) => {
  const { d, sock, ledger } = await rig(t);
  running(d);
  const answer = post(sock, { verb: "stop", task: { run: RUN }, via: "web" });
  await holds(d, 1);
  assert.ok(d.store.get(RUN), "the server did not stop the run");
  assert.equal(d.control.held.length, 1);
  assert.equal(await Promise.race([d.control.arrived(), Promise.resolve("none")]), "control");
  await passControl(d, "all");
  const { status, body } = await answer;
  assert.equal(status, 200);
  assert.deepEqual([body.answer, body.why, body.task.key], ["accepted", "The run was stopped.", "fake:o/a#1"]);
  assert.equal(d.control.held.length, 0);
  assert.deepEqual(lines(ledger), [["stop", "web", "accepted"]]);
});

test("past the wait the answer is queued and the request still runs, answered once", async (t) => {
  const { d, sock, ledger } = await rig(t, 50);
  running(d);
  const { body } = await post(sock, { verb: "stop", task: { run: RUN }, via: "cli" });
  assert.deepEqual([body.answer, body.why, body.task.key], ["queued", BUSY_WHY, "fake:o/a#1"]);
  // the request is held in memory only: the answer says a restart drops it
  assert.equal(body.why, "agentd is busy. It acts on this at its next tick, unless it restarts first.");
  // the task's view only: none of the detail's extras (`message`, `verbs`, `cost_usd`, `runs`, `steers`, `since`, `kept`)
  assert.deepEqual(body.task, { key: "fake:o/a#1", source: "fake", thread: "o/a#1", repo: "o/a", state: "working", phase: "building", run_id: RUN });
  assert.ok(d.store.get(RUN));
  await passControl(d, "all");
  assert.equal(d.store.get(RUN), null);
  assert.deepEqual(lines(ledger), [["stop", "cli", "accepted"]]);
});

test("a steer's queued answer is final: answered once, never passed again", async (t) => {
  const { d, sock, ledger } = await rig(t);
  running(d);
  const steer = post(sock, { verb: "steer", task: { source: "fake", thread: "o/a#1" }, via: "cli", text: "use the flag" });
  await holds(d, 1);
  await passControl(d, "all");
  assert.deepEqual([(await steer).body.answer, (await steer).body.applied], ["queued", "after-step"]);
  assert.equal(d.control.held.length, 0, "dropped once answered");
  await passControl(d, "all");
  assert.deepEqual(lines(ledger), [["steer", "cli", "queued"]]);
});

test("paused: a stop is answered, a steer or a retry refused; beside a step only a stop is passed", async (t) => {
  const { d, sock } = await rig(t);
  running(d);
  const steer = post(sock, { verb: "steer", task: { source: "fake", thread: "o/a#1" }, via: "cli", text: "use the flag" });
  const retry = post(sock, { verb: "retry", task: { run: RUN }, via: "cli" });
  await holds(d, 2);
  await passControl(d, "step");
  assert.equal(d.control.held.length, 2, "beside a step the others wait for the tick");
  assert.equal(await Promise.race([d.control.arrived(), new Promise((resolve) => setTimeout(() => resolve("none"), 20))]), "none", "seen: no wake again");
  const stop = post(sock, { verb: "stop", task: { run: RUN }, via: "cli" });
  await holds(d, 3);
  await passControl(d, "paused");
  assert.deepEqual([(await steer).body.answer, (await steer).body.why], ["refused", PAUSED_WHY]);
  assert.deepEqual([(await retry).body.answer, (await retry).body.why], ["refused", PAUSED_WHY]);
  assert.equal((await stop).body.answer, "accepted");
  assert.equal(d.control.held.length, 0);
});

test("a paused agentd's start: a retry is refused at once, a stop or a skip waits for the daemon", () => {
  const inbox = new ControlInbox();
  const retry = inbox.hand({ verb: "retry", task: { run: RUN }, by: { via: "cli" } });
  assert.equal(inbox.takenWhilePaused(namedView), false);
  void inbox.hand({ verb: "stop", task: { run: RUN }, by: { via: "cli" } });
  assert.equal(inbox.takenWhilePaused(namedView), true);
  // a skip waits too: the daemon starts, still paused, to carry it out
  const skips = new ControlInbox();
  void skips.hand({ verb: "skip", by: { via: "cli" } });
  assert.equal(skips.takenWhilePaused(namedView), true);
  assert.equal(skips.held.length, 1);
  return retry.then((answer) => assert.deepEqual([answer.answer, answer.why, answer.task.run_id], ["refused", PAUSED_WHY, RUN]));
});

const AT = "2026-11-22T11:00:00.000Z";
const kept = (d: Deps): void => {
  d.state.data.sources = { fake: { cursor: "3", at: AT }, older: { cursor: "x" } };
  d.state.save();
};
const saved = (d: Deps): unknown => (JSON.parse(readFileSync(join(d.paths.stateDir, "state.json"), "utf8")) as { sources?: unknown }).sources;

test("skip: beside a step it waits for the tick; on standby every cursor is dropped, saved, logged, answered", async (t) => {
  const { d, sock, ledger } = await rig(t);
  const logs: Array<Record<string, unknown>> = [];
  d.log = (event) => void logs.push(event);
  running(d);
  kept(d);
  const skip = post(sock, { verb: "skip", via: "cli" });
  await holds(d, 1);
  await passControl(d, "step");
  assert.equal(d.control.held.length, 1, "beside a step a source's pass may be in flight: it waits for the tick");
  assert.equal(await Promise.race([d.control.arrived(), new Promise((resolve) => setTimeout(() => resolve("none"), 20))]), "none", "seen: no wake again");
  assert.equal(d.state.data.sources?.fake?.cursor, "3", "kept beside the step");
  assert.deepEqual(saved(d), { fake: { cursor: "3", at: AT }, older: { cursor: "x" } }, "as state.json holds them");
  await passControl(d, "paused");
  const { status, body } = await skip;
  assert.equal(status, 200);
  assert.deepEqual(body, { answer: "done", skipped: [{ source: "fake", at: AT }, { source: "older" }] });
  const since = { since: new Date(NOW).toISOString() };
  assert.deepEqual(d.state.data.sources, { fake: since, older: since }, "every cursor dropped: each source starts from the skip's time");
  assert.deepEqual(saved(d), { fake: since, older: since }, "saved");
  assert.deepEqual(logs.filter((event) => event.msg === "skipped the backlog"), [
    { level: "info", msg: "skipped the backlog", source: "fake", at: AT },
    { level: "info", msg: "skipped the backlog", source: "older" },
  ]);
  assert.ok(d.store.get(RUN), "the run goes on");
  assert.equal(d.control.held.length, 0);
  assert.deepEqual(lines(ledger), [], "no task's ledger line");
});

test("skip: each source owed an ask at once; one its floor or a back-off holds says from when, in the answer and the log", async (t) => {
  const { d, sock } = await rig(t);
  const logs: Array<Record<string, unknown>> = [];
  d.log = (event) => void logs.push(event);
  kept(d);
  d.discovery.polling.floor.set("fake", NOW + 30_000);
  const skip = post(sock, { verb: "skip", via: "cli" });
  await holds(d, 1);
  await passControl(d, "paused");
  const FROM = "2026-11-22T12:00:30.000Z";
  assert.deepEqual((await skip).body, { answer: "done", skipped: [{ source: "fake", at: AT, from: FROM }, { source: "older" }] });
  assert.deepEqual([...d.discovery.polling.owed].sort(), ["fake", "older"], "each owed its ask: not at the cadence");
  assert.deepEqual(logs.filter((event) => event.msg === "skipped the backlog")[0], { level: "info", msg: "skipped the backlog", source: "fake", at: AT, from: FROM });
  assert.equal(d.discovery.polling.floor.get("fake"), NOW + 30_000, "the floor holds");
});

test("skip at the tick and while agentd waits for a repo host; past the wait queued with no task, then carried out", async (t) => {
  const { d, sock } = await rig(t);
  kept(d);
  const tick = post(sock, { verb: "skip", via: "web" });
  await holds(d, 1);
  await passControl(d, "all");
  assert.deepEqual((await tick).body.skipped, [{ source: "fake", at: AT }, { source: "older" }]);
  kept(d);
  const waiting = post(sock, { verb: "skip", via: "cli" });
  await holds(d, 1);
  await passControl(d, "waiting");
  assert.equal((await waiting).body.answer, "done");
  assert.equal(d.state.data.sources?.fake?.cursor, undefined);
  // nothing kept: nothing skipped
  const none = post(sock, { verb: "skip", via: "cli" });
  await holds(d, 1);
  await passControl(d, "all");
  assert.deepEqual((await none).body, { answer: "done", skipped: [] });

  const busy = await rig(t, 50);
  kept(busy.d);
  assert.deepEqual((await post(busy.sock, { verb: "skip", via: "cli" })).body, { answer: "queued", why: BUSY_WHY });
  await passControl(busy.d, "all");
  assert.equal(busy.d.state.data.sources?.fake?.cursor, undefined, "the request still runs");
});

const ONLY_OPTIONS = "Only a resume and a go take options: a resume's {budget}, a go's {budget, gates, change}.";

test("a bad body is refused with why; nothing reaches the loop", async (t) => {
  const { d, sock } = await rig(t);
  const cases: Array<[unknown, string]> = [
    ["{", "The body is not a JSON object."],
    [{ verb: "stop", task: { run: RUN }, via: "cli", incoming: {} }, "Unknown fields: incoming."],
    [{ verb: "start", task: { run: RUN }, via: "cli" }, "The verb must be one of stop, retry, steer, status, pause, resume, go, skip."],
    // the box's skip names no task; every other verb still needs one
    [{ verb: "skip", task: { run: RUN }, via: "cli" }, "A skip takes no task, text or options."],
    [{ verb: "skip", via: "cli", text: "now" }, "A skip takes no task, text or options."],
    [{ verb: "skip", via: "cli", options: { budget: 5 } }, "A skip takes no task, text or options."],
    [{ verb: "skip", via: "source" }, "The via must be cli or web."],
    [{ verb: "stop", via: "cli" }, "The task must be {source, thread} or {run} with a run id."],
    [{ verb: "stop", task: { run: RUN }, via: "source" }, "The via must be cli or web."],
    [{ verb: "stop", task: { run: "../x" }, via: "cli" }, "The task must be {source, thread} or {run} with a run id."],
    [{ verb: "stop", task: { source: "fake", thread: "o/a#1", run: RUN }, via: "cli" }, "The task must be {source, thread} or {run} with a run id."],
    [{ verb: "stop", task: { source: "fake", thread: "o/a#1", x: "1" }, via: "cli" }, "The task must be {source, thread} or {run} with a run id."],
    [{ verb: "steer", task: { run: RUN }, via: "cli" }, "A steer needs its text."],
    [{ verb: "stop", task: { run: RUN }, via: "cli", text: "now" }, "Only a retry, a steer or a resume takes a text, and it must not be empty."],
    [{ verb: "pause", task: { run: RUN }, via: "cli", text: "now" }, "Only a retry, a steer or a resume takes a text, and it must not be empty."],
    [{ verb: "pause", task: { run: RUN }, via: "cli", options: { budget: 5 } }, ONLY_OPTIONS],
    [{ verb: "resume", task: { run: RUN }, via: "cli", options: { budget: 5, more: 1 } }, ONLY_OPTIONS],
    // a go's options: budget 1 to 500, gates phase, nothing else; no text
    [{ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli", options: { budget: 0 } }, "A go's budget is a whole number of dollars from 1 to 500."],
    [{ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli", options: { budget: 501 } }, "A go's budget is a whole number of dollars from 1 to 500."],
    [{ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli", options: { gates: "all" } }, "A go's gates is phase."],
    [{ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli", options: { budget: 5, more: 1 } }, "A go takes options: {budget, gates, change}."],
    [{ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli", text: "now" }, "Only a retry, a steer or a resume takes a text, and it must not be empty."],
    [{ verb: "resume", task: { run: RUN }, via: "cli", options: { budget: 0 } }, "A resume's budget is a whole number of dollars from 1 to 100."],
    [{ verb: "resume", task: { run: RUN }, via: "cli", options: { budget: 1.5 } }, "A resume's budget is a whole number of dollars from 1 to 100."],
    [{ verb: "resume", task: { run: RUN }, via: "cli", options: { budget: 101 } }, "A resume's budget is a whole number of dollars from 1 to 100."],
  ];
  for (const [body, why] of cases) assert.deepEqual(await post(sock, body), { status: 400, body: { error: why } }, why);
  // a body one byte past the bound, valid but for its size (a steer with a long text), is refused before it is read
  const head = JSON.stringify({ verb: "steer", task: { source: "fake", thread: "o/a#1" }, via: "cli", text: "" }).slice(0, -2);
  const big = `${head}${"x".repeat(16 * 1024 + 1 - head.length - 2)}"}`;
  assert.equal(Buffer.byteLength(big), 16 * 1024 + 1);
  assert.deepEqual(await post(sock, big), { status: 400, body: { error: "The body is larger than 16384 bytes." } });
  assert.equal(d.control.held.length, 0);
  assert.deepEqual(parseControl({ verb: "retry", task: { source: "fake", thread: "o/a#1" }, via: "web", text: "again" }), {
    verb: "retry", task: { source: "fake", thread: "o/a#1" }, by: { via: "web" }, text: "again",
  });
  assert.deepEqual(parseControl({ verb: "resume", task: { source: "fake", thread: "o/a#1" }, via: "cli", text: "add a test", options: { budget: 10 } }), {
    verb: "resume", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, text: "add a test", options: { budget: 10 },
  });
  assert.deepEqual(parseControl({ verb: "pause", task: { run: RUN }, via: "web" }), { verb: "pause", task: { run: RUN }, by: { via: "web" } });
  assert.deepEqual(parseControl({ verb: "skip", via: "web" }), { verb: "skip", by: { via: "web" } });
  assert.deepEqual(parseControl({ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "web", options: { budget: 300, gates: "phase" } }), {
    verb: "go", task: { source: "fake", thread: "o/a#1" }, by: { via: "web" }, options: { budget: 300, gates: "phase" },
  });
  assert.deepEqual(parseControl({ verb: "go", task: { source: "fake", thread: "o/a#1" }, via: "cli" }), { verb: "go", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" } });
  assert.equal((await call(sock, "GET", "/nothing")).status, 404);
});

test("the reads answer from memory: the tasks, one task with its cost, runs, steers, kept work and verbs", async (t) => {
  const { d, sock } = await rig(t);
  running(d);
  d.state.data.threads["fake:o/a#2"] = { state: "done", rounds: 1, repo: "o/a" };
  d.state.data.threads["fake:o/a#3"] = { state: "cancelled", rounds: 1, repo: "o/a", kept: [{ repo: "o/a", branch: "agent/3", base: "abc" }] };
  const list = await call(sock, "GET", "/tasks");
  assert.deepEqual(list.body.tasks.map((task: Record<string, unknown>) => task.key), ["fake:o/a#1", "fake:o/a#3"]);
  const one = await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#1")}`);
  assert.equal(one.status, 200);
  assert.deepEqual(
    [one.body.state, one.body.phase, one.body.run_id, one.body.cost_usd, one.body.runs, one.body.steers],
    ["working", "building", RUN, 1.5, ["20261122100000000-00000001", RUN], 0],
  );
  assert.deepEqual([one.body.verbs, one.body.message], [["message", "stop", "status"], "steer"], "the verbs its state allows");
  const stopped = (await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#3")}`)).body;
  assert.deepEqual([stopped.kept, stopped.verbs, stopped.message], [[{ repo: "o/a", branch: "agent/3", base: "abc" }], ["message"], "start"]);
  assert.equal((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#2")}`)).body.state, "done");
  for (const key of ["fake:o/a#9", "__proto__", "constructor"]) {
    assert.deepEqual(await call(sock, "GET", `/tasks/${encodeURIComponent(key)}`), { status: 404, body: { error: "no such task" } }, key);
  }
  assert.equal(d.control.held.length, 0, "a read reaches no loop");
});

test("the view carries the lead's session, the budget with the live run's cost, the pause and the handoffs kept", async (t) => {
  const { d, sock } = await rig(t);
  const run = running(d);
  run.rotation = { session: run.session_id, n: 3, point: 300_000, tokens: 182_000 };
  d.store.save(run);
  d.state.data.threads["fake:o/a#1"]!.budget = { limit_usd: 12, spent_usd: 1.54 };
  d.state.data.threads["fake:o/a#4"] = { state: "paused", rounds: 1, repo: "o/a", paused: { by: "admin", at: "2026-11-22T11:30:00.000Z", reason: "person" } };
  storeHandoff(d, { source: "fake", thread: "o/a#4" }, { session: 1, at: "2026-11-22T11:00:00.000Z", run: RUN, reason: "pause", fields: { goal: "g", done: [], next: ["n"] } }, []);
  const one = (await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#1")}`)).body;
  assert.deepEqual([one.session, one.budget, one.paused, one.handoffs], [{ n: 3, tokens: 182_000, point: 300_000 }, { limit_usd: 12, spent_usd: 2.04 }, undefined, undefined]);
  const paused = (await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#4")}`)).body;
  assert.deepEqual([paused.session, paused.paused, paused.handoffs], [undefined, { by: "admin", at: "2026-11-22T11:30:00.000Z", reason: "person" }, 1]);
  // a task past its run shows no budget: the delivered run's cost is in cost_usd
  d.state.data.threads["fake:o/a#6"] = { state: "review", rounds: 1, repo: "o/a", cost_usd: 0.06, budget: { limit_usd: 2, spent_usd: 0 } } as never;
  const review = (await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#6")}`)).body;
  assert.deepEqual([review.state, review.budget, review.cost_usd], ["review", undefined, 0.06]);
});

test("a planned task's view carries its plan: stage, phases (titles as stored, counts), gates, approval", async (t) => {
  const { d, sock } = await rig(t);
  d.state.data.threads["fake:o/a#7"] = { state: "waiting", on: "approval", rounds: 1, repo: "o/a", plan: {
    stage: "approval", dir: "plans/7-x", url: "https://example.test/pull/8", phase: 2, gates: "phase", estimate: 12,
    phases: [{ file: "phase-1-a.md", title: "Schema", done: 2, total: 2 }, { file: "phase-2-b.md", title: "API", done: 0, total: 3 }],
    approved: { by: "alice", at: "2026-11-22T11:30:00.000Z", budget: 12 },
  } } as never;
  const one = (await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#7")}`)).body;
  assert.deepEqual(one.plan, {
    stage: "approval", dir: "plans/7-x", url: "https://example.test/pull/8", phase: 2, gates: "phase", estimate: 12,
    phases: [{ title: "Schema", done: 2, total: 2 }, { title: "API", done: 0, total: 3 }],
    approved: { by: "alice", at: "2026-11-22T11:30:00.000Z", budget: 12 },
  });
  d.state.data.threads["fake:o/a#8"] = { state: "waiting", on: "approval", rounds: 1, repo: "o/a", plan: { stage: "approval", dir: "plans/8-x", invalid: "No phase file." } } as never;
  assert.deepEqual((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#8")}`)).body.plan, { stage: "approval", dir: "plans/8-x", phases: [], invalid: "No phase file." });
  d.state.data.threads["fake:o/a#9"] = { state: "review", rounds: 1, repo: "o/a" } as never;
  assert.equal((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#9")}`)).body.plan, undefined);
});

test("the handoff reads: the list (the last 20, the goal's first line), one with every field, a missing task or number", async (t) => {
  const { d, sock } = await rig(t);
  running(d);
  const at = { source: "fake", thread: "o/a#1" };
  for (let n = 1; n <= HANDOFFS_KEPT + 2; n += 1) {
    storeHandoff(d, at, { session: n, at: `2026-11-22T11:${String(n).padStart(2, "0")}:00.000Z`, run: RUN, reason: n === 22 ? "pause" : "point",
      fields: { goal: `goal ${n}\nthe rules`, done: [`done ${n}`], next: ["next"], pitfalls: ["a pit"] } }, ["secret-value"]);
  }
  const path = `/tasks/${encodeURIComponent("fake:o/a#1")}/handoffs`;
  const list = await call(sock, "GET", path);
  assert.equal(list.status, 200);
  assert.deepEqual(list.body.handoffs.map((line: { n: number }) => line.n), Array.from({ length: 20 }, (_, i) => i + 3), "the last 20, oldest first");
  assert.deepEqual(list.body.handoffs.at(-1), { n: 22, at: "2026-11-22T11:22:00.000Z", reason: "pause", run: RUN, goal: "goal 22" });
  const one = await call(sock, "GET", `${path}/22`);
  assert.deepEqual(one, { status: 200, body: { handoff: { n: 22, session: 22, at: "2026-11-22T11:22:00.000Z", run: RUN, reason: "pause",
    fields: { goal: "goal 22\nthe rules", done: ["done 22"], next: ["next"], pitfalls: ["a pit"] } } } });
  assert.deepEqual(await call(sock, "GET", `${path}/2`), { status: 404, body: { error: "The task has no handoff 2." } }, "pruned");
  assert.deepEqual(await call(sock, "GET", `${path}/0`), { status: 400, body: { error: "A handoff's number is a whole number from 1." } });
  assert.equal((await call(sock, "GET", `${path}/22/x`)).status, 404);
  assert.equal((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#1")}/other`)).status, 404);
  for (const key of ["fake:o/a#9", "__proto__"]) {
    assert.deepEqual(await call(sock, "GET", `/tasks/${encodeURIComponent(key)}/handoffs`), { status: 404, body: { error: "no such task" } }, key);
    assert.deepEqual(await call(sock, "GET", `/tasks/${encodeURIComponent(key)}/handoffs/1`), { status: 404, body: { error: "no such task" } }, key);
  }
  const none = { source: "fake", thread: "o/a#5" };
  d.state.data.threads["fake:o/a#5"] = { state: "blocked", rounds: 1, repo: "o/a" };
  assert.deepEqual((await call(sock, "GET", `/tasks/${encodeURIComponent(`${none.source}:${none.thread}`)}/handoffs`)).body, { handoffs: [] });
  assert.equal(d.control.held.length, 0, "a read reaches no loop");
});

test("the decisions read: the log masked as stored, the open round, a change to confirm; a task with none or no task is a 404", async (t) => {
  const { d, sock } = await rig(t);
  running(d);
  const at = { source: "fake", thread: "o/a#1" };
  const path = `/tasks/${encodeURIComponent("fake:o/a#1")}`;
  assert.deepEqual(await call(sock, "GET", `${path}/decisions`), { status: 404, body: { error: "The task has no decisions." } });
  const ask = (topic: string) => ({ topic, question: `Which ${topic}? key secret-value`, recommended: "the usual" });
  openRound(d, at, "triage", [ask("Database"), ask("Cache")], ["secret-value"]);
  answer(d, at, 1, "Postgres", "reply", "alice", []);
  openRound(d, at, "lead", [ask("Queue")], []);
  const record = d.state.data.threads["fake:o/a#1"]!;
  record.confirm = { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: "2026-11-22T11:50:00.000Z", from: "working", text: "use sqlite" };
  record.explore = { state: "running", repo: "o/a", asked: [], at: "2026-11-22T11:55:00.000Z", attempts: 1, capped: true } as never;
  record.chatter = [{ by: "bob", at: "2026-11-22T11:40:00.000Z", item: "c1" }];
  const log = await call(sock, "GET", `${path}/decisions`);
  assert.equal(log.status, 200);
  assert.deepEqual(log.body.decisions.map((entry: { n: number; round: number; answer?: string }) => [entry.n, entry.round, entry.answer]), [[1, 1, "Postgres"], [2, 1, undefined], [3, 2, undefined]]);
  assert.equal(log.body.decisions[0].question, "Which Database? key [REDACTED]", "masked as stored");
  assert.deepEqual([log.body.round, log.body.confirm], [{ n: 2, open: [3], by: "lead" }, [{ n: 1, now: "SQLite" }]]);
  const view = (await call(sock, "GET", path)).body;
  assert.deepEqual([view.decisions, view.round, view.explore, view.chatter, view.followed],
    [3, { n: 2, open: [3] }, { state: "running", at: "2026-11-22T11:55:00.000Z", capped: true }, [{ by: "bob", at: "2026-11-22T11:40:00.000Z" }], undefined]);
  assert.equal((await call(sock, "GET", `${path}/decisions/1`)).status, 404);
  for (const key of ["fake:o/a#9", "__proto__"]) {
    assert.deepEqual(await call(sock, "GET", `/tasks/${encodeURIComponent(key)}/decisions`), { status: 404, body: { error: "no such task" } }, key);
  }
  d.state.data.threads["fake:o/a#7"] = { state: "done", rounds: 1, repo: "o/a" };
  assert.equal((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#7")}`)).body.followed, true, "a done task followed until it closes");
  d.state.data.threads["fake:o/a#7"]!.closed = "2026-11-22T11:59:00.000Z";
  assert.equal((await call(sock, "GET", `/tasks/${encodeURIComponent("fake:o/a#7")}`)).body.followed, undefined);
  assert.equal(d.control.held.length, 0, "a read reaches no loop");
});
