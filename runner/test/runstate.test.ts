/**
 * run-state@1 as agentd serves it (`daemon/runstate.ts`): the moments read from the ledger's lines, the runs from the
 * store, and the contract's own check passing agentd's server.
 */
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { request } from "node:http";
import { createConnection } from "node:net";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { MomentRing } from "../../contracts/run-state@1/ring.js";
import type { Moment } from "../../contracts/run-state@1/types.js";
import type { LedgerEvent } from "../src/contracts.js";
import type { Deps } from "../src/daemon/deps.js";
import { RunMoments, type RunStateStart, runInFlight, serveFromStart, serveRunState, tasksOf } from "../src/daemon/runstate.js";
import { RECONCILE_RUN_ID } from "../src/ledger.js";
import { type ActiveRun, type DaemonState, emptyState, type RunPhase } from "../src/state.js";

const CHECK = join(import.meta.dirname, "..", "..", "contracts", "run-state@1", "check.ts");
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };
const KEYS = { source: "tracker", thread: "acme/web#42", repo: "acme/web" };

function line(run_id: string, stage: LedgerEvent["stage"], more: Record<string, unknown> = {}): LedgerEvent {
  return { run_id, ...KEYS, stage, ts: "2026-12-10T12:00:00.000Z", ...more };
}

/** The moments' kinds and what each says, in order. */
function said(moments: RunMoments): string[] {
  return moments.ring.events(0).events.map((m: Moment) =>
    [m.run_id, m.kind, m.phase ?? m.action ?? m.outcome, m.class].filter((x) => x !== undefined).join(" "));
}

test("the moments: started with its phase, a phase once per change, stalled with its action, ended with its outcome", () => {
  const phases = new Map<string, RunPhase>();
  const moments = new RunMoments("2026-12-10T11:59:00.000Z", (id) => phases.get(id));
  phases.set("r1", "triaging");
  moments.see(line("r1", "run_started"));
  moments.see(line("r1", "triage_started"));
  phases.set("r1", "building");
  moments.see(line("r1", "build_started"));
  moments.see(line("r1", "step", { step: "tests" }));
  moments.see(line("r1", "stalled", { action: "interrupted" }));
  moments.see(line("r1", "stalled", { action: "nudged" }));
  phases.set("r1", "delivering");
  moments.see(line("r1", "step", { step: "push" }));
  moments.see(line("r1", "delivery", { status: "delivered" }));
  moments.see(line("r1", "run_finished", { verdict: "delivered" }));
  // a correction starts correcting before the store holds it; blocked says the reason's class, never its text
  moments.see(line("r2", "run_started", { correction: true }));
  moments.see(line("r2", "stalled", { action: "blocked" }));
  moments.see(line("r2", "blocked", { reason: "the run stalled: no agent activity in its building turn since ..." }));
  moments.see(line("r3", "run_started"));
  moments.see(line("r3", "claim_released", { reason: "rate limited" }));
  moments.see(line("r4", "run_finished"));
  // the reconciliation's lines, a stall's unknown action and a line of no run are no moment
  moments.see(line(RECONCILE_RUN_ID, "run_finished", { verdict: "closed" }));
  moments.see(line("r1", "stalled", { action: "paused" }));
  moments.see({ ...line("", "step") });
  assert.deepEqual(said(moments), [
    "r1 started triaging",
    "r1 phase building",
    "r1 stalled interrupted",
    "r1 stalled nudged",
    "r1 phase delivering",
    "r1 ended delivered",
    "r2 started correcting",
    "r2 stalled blocked",
    "r2 ended blocked stalled",
    "r3 started triaging",
    "r3 ended released",
    "r4 ended finished",
  ]);
  const all = moments.ring.events(0);
  assert.equal(all.epoch, "2026-12-10T11:59:00.000Z");
  assert.deepEqual(all.events.map((m) => m.seq), [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
  assert.equal(all.events[0]?.at, "2026-12-10T12:00:00.000Z");
  assert.equal(JSON.stringify(all).includes("no agent activity"), false, "no reason's text");
});

// the ring's bound, its gap and another epoch's cursor
test("the ring keeps its newest; a cursor before the oldest is a gap; one past the newest reads from 0", () => {
  const ring = new MomentRing("e", 3);
  for (let i = 0; i < 5; i++) ring.add({ at: "2026-12-10T12:00:00.000Z", kind: "started", run_id: `r${i}`, phase: "triaging", ...KEYS });
  const seqs = (after: number): number[] => ring.events(after).events.map((m: Moment) => m.seq);
  assert.deepEqual(seqs(0), [3, 4, 5], "the newest 3 kept");
  assert.equal(ring.events(0).gap, true);
  assert.equal(ring.events(1).gap, true, "seq 2 was dropped: a gap");
  assert.equal(ring.events(2).gap, false, "nothing dropped after 2");
  assert.deepEqual(seqs(4), [5]);
  assert.deepEqual(seqs(9), [3, 4, 5], "another epoch's cursor reads as 0");
  assert.equal(ring.events(9).gap, true);
  assert.equal(ring.events(5).next, 5, "the newest: nothing new, next stays");
});

test("a run in flight: ids, phase and times; never its cost, title or session", () => {
  const run = {
    run_id: "r1", source: "tracker", thread: "acme/web#42", repo: "acme/web", title: "secret plans", phase: "building",
    session_id: "ses_1", started_at: "2026-12-10T12:00:00.000Z", last_activity_at: "2026-12-10T12:05:00.000Z",
    stall: { at: "2026-12-10T12:10:00.000Z", interrupted: true, nudged_at: "2026-12-10T12:10:01.000Z" }, cost_usd: 3,
    project: "shop", harness: "h2",
  } as unknown as ActiveRun;
  assert.deepEqual(runInFlight(run), {
    run_id: "r1", source: "tracker", thread: "acme/web#42", repo: "acme/web", project: "shop", harness: "h2",
    phase: "building", started_at: "2026-12-10T12:00:00.000Z", last_activity_at: "2026-12-10T12:05:00.000Z",
    stalled: { at: "2026-12-10T12:10:00.000Z", nudged_at: "2026-12-10T12:10:01.000Z" },
  });
  const bare = runInFlight({ ...run, project: undefined, harness: undefined, last_activity_at: undefined, stall: undefined } as ActiveRun);
  assert.deepEqual(Object.keys(bare), ["run_id", "source", "thread", "repo", "phase", "started_at"]);
});

function get(socket: string, path: string): Promise<{ status: number; body: Record<string, unknown> }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, method: "GET" }, (res) => {
      let text = "";
      res.on("data", (c: Buffer) => (text += c.toString()));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: JSON.parse(text) as Record<string, unknown> }));
    });
    req.on("error", reject);
    req.end();
  });
}

function fakeDeps(moments: RunMoments, runs: ActiveRun[], logged: Record<string, unknown>[], runState?: RunStateStart, threads: DaemonState["threads"] = {}): Deps {
  return { moments, store: { list: () => runs }, state: { data: { ...emptyState(), threads } }, log: (event: Record<string, unknown>) => logged.push(event), runState } as unknown as Deps;
}

test("(a plan's numbers) the tasks: every thread not idle or done, its state, what it waits on, its run's phase and id (a run waiting for a slot: queued), since when; never a cost or a text", () => {
  const run = { run_id: "r1", ...KEYS, phase: "building", started_at: "2026-12-10T12:00:00.000Z", cost_usd: 3, title: "secret" } as unknown as ActiveRun;
  const waits = { ...run, run_id: "r2", thread: "acme/web#43", phase: "waiting" } as unknown as ActiveRun;
  const threads: DaemonState["threads"] = {
    "tracker:acme/web#42": { state: "working", run_id: "r1", rounds: 1, repo: "acme/web", since: "2026-12-10T12:00:00.000Z" },
    "tracker:acme/web#43": { state: "working", run_id: "r2", rounds: 1, repo: "acme/web", project: "shop", since: "2026-12-10T12:01:00.000Z" },
    "tracker:acme/web#44": { state: "waiting", on: "answers", rounds: 1, repo: "acme/web" },
    "tracker:acme/web#47": {
      state: "waiting", on: "approval", rounds: 1, repo: "acme/web", since: "2026-12-10T12:02:00.000Z",
      plan: { stage: "approval", dir: "plans/secret", phase: 1, gates: "phase", estimate: 3, phases: [{ title: "secret", file: "a.md", done: 1, total: 4 }, { title: "b", file: "b.md", done: 0, total: 5 }] },
    },
    "tracker:acme/web#48": { state: "queued", rounds: 1, repo: "acme/web", since: "2026-12-10T12:03:00.000Z", plan: { stage: "planning", dir: "plans/x" } },
    "tracker:acme/web#45": { state: "idle", rounds: 0, repo: "acme/web" },
    "tracker:acme/web#46": { state: "done", rounds: 0, repo: "acme/web" },
  };
  assert.deepEqual(tasksOf({ threads }, [run, waits], "2026-12-10T11:59:00.000Z"), [
    { source: "tracker", thread: "acme/web#42", repo: "acme/web", state: "working", phase: "building", run_id: "r1", since: "2026-12-10T12:00:00.000Z" },
    { source: "tracker", thread: "acme/web#43", repo: "acme/web", project: "shop", state: "queued", run_id: "r2", since: "2026-12-10T12:01:00.000Z" },
    { source: "tracker", thread: "acme/web#44", repo: "acme/web", state: "waiting", on: "answers", since: "2026-12-10T11:59:00.000Z" },
    { source: "tracker", thread: "acme/web#47", repo: "acme/web", state: "waiting", on: "approval", plan: { stage: "approval", phase: 1, phases: 2, done: 1, total: 9, gates: "phase" }, since: "2026-12-10T12:02:00.000Z" },
    { source: "tracker", thread: "acme/web#48", repo: "acme/web", state: "queued", plan: { stage: "planning", phases: 0, done: 0, total: 0 }, since: "2026-12-10T12:03:00.000Z" },
  ]);
});

test("a task moment: the state entered and the one left, its run's id when one holds it", () => {
  const moments = new RunMoments("e", () => undefined);
  moments.task(KEYS, "working", "queued", "r1");
  moments.task(KEYS, "waiting", "working");
  assert.deepEqual(moments.ring.events(0).events.map(({ at: _at, ...m }) => m), [
    { seq: 1, kind: "task", ...KEYS, state: "working", from: "queued", run_id: "r1" },
    { seq: 2, kind: "task", ...KEYS, state: "waiting", from: "working" },
  ]);
});

test("agentd's server passes run-state@1's check, answers 404 off the contract and 400 for a bad cursor", async (t: TestContext) => {
  const dir = mkdtempSync("/tmp/abox-rs-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const socket = join(dir, "core.sock");
  const phases = new Map<string, RunPhase>([["r1", "building"]]);
  const moments = new RunMoments("2026-12-10T11:59:00.000Z", (id) => phases.get(id));
  moments.see(line("r1", "run_started"));
  moments.see(line("r0", "blocked", { reason: "tests failed: 2" }));
  const run = { run_id: "r1", ...KEYS, phase: "building", started_at: "2026-12-10T12:00:00.000Z" } as unknown as ActiveRun;
  const logged: Record<string, unknown>[] = [];
  moments.task(KEYS, "working", "idle", "r1");
  const threads = { "tracker:acme/web#42": { state: "working" as const, run_id: "r1", rounds: 1, repo: "acme/web", since: "2026-12-10T12:00:00.000Z",
    plan: { stage: "phases" as const, dir: "plans/x", phase: 1, phases: [{ title: "a", file: "a.md", done: 1, total: 2 }] } } };
  const served = await serveRunState(fakeDeps(moments, [run], logged, undefined, threads), { ABOX_RUN_STATE_SOCKET: socket });
  assert.ok(served);
  t.after(() => served.close());
  assert.equal(served.at, socket);
  assert.deepEqual(logged.map((e) => e.msg), ["run-state@1 served"]);
  const checked = await new Promise<{ code: number; out: string; err: string }>((resolve) => {
    execFile(process.execPath, [CHECK, socket], { env: ENV, timeout: 20_000 }, (e, out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
  });
  assert.equal(checked.code, 0, checked.err);
  assert.equal(checked.out, "ok run-state@1: 4 operations\n");
  assert.deepEqual((await get(socket, "/tasks")).body, {
    epoch: "2026-12-10T11:59:00.000Z",
    tasks: [{ source: "tracker", thread: "acme/web#42", repo: "acme/web", state: "working", phase: "building", run_id: "r1", plan: { stage: "phases", phase: 1, phases: 1, done: 1, total: 2 }, since: "2026-12-10T12:00:00.000Z" }],
  });
  const runs = await get(socket, "/runs");
  assert.deepEqual(runs.body, { epoch: "2026-12-10T11:59:00.000Z", runs: [runInFlight(run)] });
  const events = await get(socket, "/events?after=1");
  assert.equal(events.status, 200);
  assert.deepEqual((events.body.events as Moment[]).map((m) => [m.kind, m.outcome, m.class, m.state]), [["ended", "blocked", "tests", undefined], ["task", undefined, undefined, "working"]]);
  assert.equal(events.body.next, 3);
  assert.equal((await get(socket, "/events?after=x")).status, 400);
  assert.equal((await get(socket, "/nope")).status, 404);
  // a target that is no URL (an absolute form Node's parser lets through): a 400, and the server goes on answering
  assert.match(await raw(socket, "GET http://[ HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"), /^HTTP\/1\.1 400 /);
  assert.equal((await get(socket, "/health")).status, 200);
});

/** A request line sent as is; the answer's text. */
function raw(socket: string, text: string): Promise<string> {
  return new Promise((resolve, reject) => {
    let answer = "";
    const conn = createConnection(socket, () => conn.end(text));
    conn.on("data", (c: Buffer) => (answer += c.toString()));
    conn.on("close", () => resolve(answer));
    conn.on("error", reject);
  });
}

test("no socket handed and no path: nothing is served", async () => {
  const logged: Record<string, unknown>[] = [];
  const moments = new RunMoments("e", () => undefined);
  assert.equal(await serveFromStart(() => emptyState(), () => undefined, {}), null);
  assert.equal(await serveRunState(fakeDeps(moments, [], logged), {}), null);
  assert.equal(await serveRunState(fakeDeps(moments, [], logged), { LISTEN_PID: "1", LISTEN_FDNAMES: "run-state-1", LISTEN_FDS: "1" }), null);
  assert.deepEqual(logged, []);
});

test("served from agentd's start: the state file's runs, no moment, one epoch the daemon's run takes over", async (t: TestContext) => {
  const dir = mkdtempSync("/tmp/abox-rs-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const socket = join(dir, "core.sock");
  const run = { run_id: "r1", ...KEYS, phase: "building", started_at: "2026-12-10T12:00:00.000Z" } as unknown as ActiveRun;
  let load = (): DaemonState => ({ ...emptyState(), runs: [run] });
  let loads = 0;
  const clock = { now: 1_000_000 };
  const logged: Record<string, unknown>[] = [];
  const before = Date.now();
  const started = await serveFromStart(
    () => {
      loads += 1;
      return load();
    },
    (event) => logged.push(event),
    { ABOX_RUN_STATE_SOCKET: socket },
    () => clock.now,
  );
  assert.ok(started);
  t.after(() => started.served.close());
  assert.deepEqual(logged.map((e) => e.msg), ["run-state@1 served"]);
  const runs = await get(socket, "/runs");
  const epoch = runs.body.epoch as string;
  assert.equal(epoch, started.epoch);
  assert.ok(Date.parse(epoch) >= before && Date.parse(epoch) <= Date.now(), epoch);
  assert.deepEqual(runs.body.runs, [runInFlight(run)]);
  assert.deepEqual((await get(socket, "/tasks")).body, { epoch, tasks: [] });
  assert.deepEqual((await get(socket, "/events")).body, { epoch, events: [], next: 0, gap: false });
  load = () => {
    throw new Error("unreadable");
  };
  // kept a second : a consumer looping on /runs reads the file once a second at most
  clock.now += 999;
  assert.deepEqual((await get(socket, "/runs")).body.runs, [runInFlight(run)]);
  assert.equal(loads, 1);
  clock.now += 1;
  assert.deepEqual((await get(socket, "/runs")).body, { epoch, runs: [] });
  assert.equal(loads, 2);
  // the daemon's run: the same server, its moments (on the start's epoch, deps.ts) and its store's runs
  const moments = new RunMoments(started.epoch, () => "triaging");
  moments.see(line("r2", "run_started"));
  const r2 = { ...run, run_id: "r2", phase: "triaging" } as unknown as ActiveRun;
  assert.equal(await serveRunState(fakeDeps(moments, [r2], logged, started), {}), started.served);
  assert.equal(logged.length, 1);
  assert.deepEqual((await get(socket, "/runs")).body, { epoch, runs: [runInFlight(r2)] });
  assert.deepEqual(((await get(socket, "/events")).body.events as Moment[]).map((m) => [m.run_id, m.kind]), [["r2", "started"]]);
});
