/**
 * OpenCode calls bounded, agentd's own watchdog: a server that accepts and never answers is an error naming the call,
 * and the next tick runs; a tick that makes no progress for `stallMs` logs its phase and exits once; a step longer than
 * `stallMs` is progress at each round of its wait. Fakes that never answer and bounds in milliseconds; no delay in a
 * fake.
 */
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer, type Server, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import type { AgentdConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps, type Tuning } from "../src/daemon/deps.js";
import { testExternal } from "./fake-ports.js";
import { startDaemon } from "../src/daemon/loop.js";
import { loadClient, makeClient } from "../../extensions/opencode/src/opencode.ts";

const CLIENT = await loadClient();
import { inprocOpenCode } from "../../extensions/opencode/src/adapter.ts";
import type { ActiveRun } from "../src/state.js";
import { sleep } from "../src/util.js";

/** A server that accepts every connection and never writes a byte; `close` drops them (the pending calls fail). */
async function silentServer(t: { after: (fn: () => Promise<void>) => void }): Promise<{ url: string; accepted: () => number; close: () => Promise<void> }> {
  const sockets = new Set<Socket>();
  let accepted = 0;
  const server: Server = createServer((socket) => {
    accepted += 1;
    sockets.add(socket);
    socket.on("close", () => sockets.delete(socket));
    socket.on("error", () => {});
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (address === null || typeof address === "string") throw new Error("no port");
  let closed = false;
  const close = async (): Promise<void> => {
    if (closed) return;
    closed = true;
    for (const socket of sockets) socket.destroy();
    await new Promise<void>((resolve) => server.close(() => resolve()));
  };
  t.after(close);
  return { url: `http://127.0.0.1:${address.port}`, accepted: () => accepted, close };
}

async function until(what: string, ok: () => boolean, withinMs = 5000): Promise<void> {
  const end = Date.now() + withinMs;
  while (!ok()) {
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await sleep(5);
  }
}

function daemonDeps(
  t: { after: (fn: () => void) => void },
  url: string,
  tuning: Partial<Tuning>,
  exit?: (code: number) => void,
): { d: Deps; logged: Record<string, unknown>[] } {
  const dir = mkdtempSync(join(tmpdir(), "abox-oc-bounds-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const logged: Record<string, unknown>[] = [];
  const log = (event: Record<string, unknown>): void => {
    logged.push(event);
  };
  const config = {
    repos: [],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_parallel_runs: "auto" },
    mentions: { prefix: "/abox" },
  } as unknown as AgentdConfig;
  const full = makeTuning({ tickMs: 5, discoveryEveryTicks: 1000, ...tuning });
  const d = makeDeps(testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    ledger: { appendEvent: () => {} },
    server: { url, version: "2.4.1", pid: 1 },
    host: new Proxy({}, { get: () => async () => { throw new Error("no repo host in this test"); } }),
    runtime: inprocOpenCode(makeClient(CLIENT, url, "pw", { timeoutMs: full.harnessCallMs }), { log }),
    isPaused: () => false,
    // a restart owed: no new work starts, so the run added is the only one each tick polls
    restartOwed: () => ["abox-opencode.service"],
    log,
    now: () => Date.now(),
    tuning: full,
    ...(exit ? { exit } : {}),
  }));
  return { d, logged };
}

/**
 * A run holding a session, added once the start's reconciliation is done (the first heartbeat): each tick asks the
 * server its pid before polling it (a waiting run holds none, and its harness is not asked).
 */
async function heldRun(d: Deps): Promise<void> {
  await until("the first tick", () => existsSync(join(d.paths.stateDir, "status.json")));
  d.store.save({ run_id: "run-a", repo: "o/a", source: "github", thread: "o/a#1", issue: 1, title: "t", phase: "building", change: null, session_id: "ses_a", cost_usd: 0, started_at: "2026-11-23T12:00:00Z" } as unknown as ActiveRun);
}

const heartbeat = (d: Deps): string => (JSON.parse(readFileSync(join(d.paths.stateDir, "status.json"), "utf8")) as { heartbeat: string }).heartbeat;

test("a call the server never answers rejects within its bound, naming the call", async (t) => {
  const server = await silentServer(t);
  const client = makeClient(CLIENT, server.url, "pw", { timeoutMs: 50 });
  const started = Date.now();
  await assert.rejects(client.server.info(), (error: Error) => {
    assert.match(error.message, /OpenCode did not answer GET \/\S+ within 50 ms/);
    return true;
  });
  assert.ok(Date.now() - started < 2000, "the bound, not the server, ended the call");
  assert.equal(server.accepted(), 1);
});

test("a call that never answers is an error the tick logs; the next tick runs and the heartbeat moves", async (t) => {
  const server = await silentServer(t);
  const exits: number[] = [];
  const { d, logged } = daemonDeps(t, server.url, { harnessCallMs: 50 }, (code) => exits.push(code));
  const daemon = startDaemon(d);
  const running = daemon.run();
  await heldRun(d);
  const unanswered = (): Record<string, unknown>[] => logged.filter((event) => event.msg === "could not read the server PID");
  await until("the first unanswered call", () => unanswered().length >= 1);
  const first = heartbeat(d);
  await until("a second unanswered call, a tick later", () => unanswered().length >= 2);
  assert.match(String(unanswered()[0]?.error), /OpenCode did not answer GET \/\S+ within 50 ms/);
  await until("the heartbeat to move", () => heartbeat(d) !== first);
  daemon.stop();
  await server.close();
  await running;
  assert.deepEqual(exits, [], "the default watchdog (15 min) never fired");
});

test("no progress for stallMs: the phase is logged and the exit called once", async (t) => {
  const server = await silentServer(t);
  const exits: number[] = [];
  const { d, logged } = daemonDeps(t, server.url, { harnessCallMs: 60_000, stallMs: 50 }, (code) => exits.push(code));
  const daemon = startDaemon(d);
  const running = daemon.run();
  await heldRun(d);
  await until("the watchdog", () => exits.length > 0);
  const stalled = logged.filter((event) => event.level === "error" && String(event.msg).startsWith("agentd made no progress"));
  assert.equal(stalled.length, 1);
  assert.equal(stalled[0]?.phase, "reading the server's pid");
  assert.match(String(stalled[0]?.msg), /for 50 ms/);
  // the stalled call ends (the server goes): the loop marks progress again, the watchdog stays fired
  daemon.stop();
  await server.close();
  await running;
  assert.deepEqual(exits, [70]);
});

test("a step longer than stallMs is progress at each round of its wait: no exit", async (t) => {
  const server = await silentServer(t);
  const exits: number[] = [];
  // rounds every 10 ms (tick 5 ms x 2), the watchdog at 100 ms, the step held until the test ends it
  const { d } = daemonDeps(t, server.url, { stallMs: 100, discoveryEveryTicks: 2 }, (code) => exits.push(code));
  let release = (): void => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  let rounds = 0;
  const mark = d.watchdog.mark.bind(d.watchdog);
  d.watchdog.mark = (phase: string) => {
    if (phase === "waiting for a run's step") rounds += 1;
    mark(phase);
  };
  d.steps.start("run-s", () => held, "verifying");
  const daemon = startDaemon(d);
  const running = daemon.run();
  const since = Date.now();
  await until("three times stallMs of rounds", () => Date.now() - since > 300 && rounds > 10);
  assert.deepEqual(exits, []);
  daemon.stop();
  release();
  await running;
  assert.deepEqual(exits, []);
  assert.equal(server.accepted(), 0, "no run polled: nothing asked the server");
});
