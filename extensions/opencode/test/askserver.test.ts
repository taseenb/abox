// The ask's own OpenCode server (extensions/opencode/src/askserver.ts): a second `opencode serve` that
// answers `abox ask` alone, started on the first ask, waited for until it answers, reused while it runs, stopped after
// its idle window with no ask and with the service, started again on the next ask once it ended; each ask told whether
// it found the server cold, warm only once an ask read its model list whole. Over a fake child
// (an EventEmitter with `kill`) and a fake client: no process, no clock but the timers the tests set short.
import assert from "node:assert/strict";
import type { ChildProcess } from "node:child_process";
import { EventEmitter } from "node:events";
import { test } from "node:test";

import { askServer } from "../src/askserver.ts";
import { isHarnessError } from "../contracts/agent-harness@1/types.ts";
import type { OpenCodeClient } from "../src/opencode.ts";

/**
 * A child that ends on any signal (`stubborn`: only on SIGKILL), as `spawn` gives it; `unspawned`: as a spawn that failed
 * gives it (no PID, an "error", never an "exit").
 */
function fakeChild(stubborn = false, unspawned = false): ChildProcess & { signals: string[]; end(code?: number): void } {
  const child = new EventEmitter() as ChildProcess & { signals: string[]; end(code?: number): void };
  const state = child as unknown as { exitCode: number | null; signalCode: string | null; pid: number };
  state.exitCode = null;
  state.signalCode = null;
  state.pid = 4242;
  child.signals = [];
  if (unspawned) {
    (state as { pid?: number }).pid = undefined;
    queueMicrotask(() => child.emit("error", new Error("spawn opencode ENOENT")));
  }
  child.end = (code = 0) => {
    if (state.exitCode !== null || state.signalCode !== null) return;
    state.exitCode = code;
    child.emit("exit", code, null);
  };
  child.kill = ((signal: NodeJS.Signals = "SIGTERM") => {
    child.signals.push(signal);
    if (!stubborn || signal === "SIGKILL") {
      state.signalCode = signal;
      queueMicrotask(() => child.emit("exit", null, signal));
    }
    return true;
  }) as ChildProcess["kill"];
  return child;
}

const CLIENT = { tag: "the ask's client" } as unknown as OpenCodeClient;
const until = async (ok: () => boolean, what: string): Promise<void> => {
  const deadline = Date.now() + 5_000;
  while (!ok()) {
    if (Date.now() > deadline) throw new Error(`waited for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
};

test("askServer: started on the first ask, waited for until it answers, then reused while it runs", async () => {
  const spawned: ReturnType<typeof fakeChild>[] = [];
  let probes = 0;
  const server = askServer({
    spawn: () => {
      const child = fakeChild();
      spawned.push(child);
      return child;
    },
    client: () => CLIENT,
    ready: async (_client, gone) => {
      probes += 1;
      return !gone();
    },
    idleMs: 60_000,
    log: () => {},
  });
  assert.equal(spawned.length, 0, "nothing runs before the first ask");
  assert.deepEqual(await server.client(), { client: CLIENT, cold: true }, "the first ask starts it: cold");
  assert.equal(spawned.length, 1);
  assert.equal(probes, 1, "waited for once");
  server.release();
  // an ask that never read its model list whole (cancelled during its wait) leaves it cold
  assert.deepEqual(await server.client(), { client: CLIENT, cold: true }, "no list read whole yet: still cold");
  server.release(true);
  assert.deepEqual(await server.client(), { client: CLIENT, cold: false }, "an ask read its list whole: warm");
  assert.equal(spawned.length, 1, "the same server for the next asks");
  assert.equal(probes, 1);
  server.release();
  assert.equal((await server.client()).cold, false, "warm until it ends");
  server.release();
  await server.stop();
});

/** An ask server over fake children; `answers`: whether each start's server answers (default: yes); `unspawned`: whether
 * each start's spawn fails (default: no). */
function harnessOf(o: { idleMs?: number; answers?: boolean[]; unspawned?: boolean[]; stubborn?: boolean; stopMs?: number } = {}) {
  const spawned: ReturnType<typeof fakeChild>[] = [];
  const logs: Array<Record<string, unknown>> = [];
  const server = askServer({
    spawn: () => {
      const child = fakeChild(o.stubborn, o.unspawned?.[spawned.length] ?? false);
      spawned.push(child);
      return child;
    },
    client: () => CLIENT,
    ready: async (_client, gone) => !gone() && (o.answers?.[spawned.length - 1] ?? true),
    idleMs: o.idleMs ?? 60_000,
    log: (event) => logs.push(event),
    ...(o.stopMs === undefined ? {} : { stopMs: o.stopMs }),
  });
  return { server, spawned, logs };
}

test("askServer: stopped after its idle window with no ask; an ask in the window keeps it; the next ask starts it again", async () => {
  const h = harnessOf({ idleMs: 30 });
  await h.server.client();
  h.server.release();
  // an ask within the window: the wait starts again at its end
  await new Promise((resolve) => setTimeout(resolve, 10));
  await h.server.client();
  await new Promise((resolve) => setTimeout(resolve, 60));
  assert.deepEqual(h.spawned[0]!.signals, [], "never stopped under an ask");
  h.server.release(true);
  await until(() => h.spawned[0]!.signals.length > 0, "the idle stop");
  assert.deepEqual(h.spawned[0]!.signals, ["SIGTERM"]);
  await until(() => h.logs.some((e) => e.msg === "the ask's OpenCode server ended"), "its end");
  assert.ok(h.logs.some((e) => e.msg === "the ask's OpenCode server stops: no ask within its idle window" && e.minutes === 0.0005), JSON.stringify(h.logs));
  assert.deepEqual(await h.server.client(), { client: CLIENT, cold: true }, "started again: cold");
  assert.equal(h.spawned.length, 2, "started again");
  h.server.release();
  await h.server.stop();
});

test("askServer: its end (a crash) never ends the service; the next ask starts it again", async () => {
  const h = harnessOf();
  await h.server.client();
  h.server.release(true);
  h.spawned[0]!.end(1);
  assert.equal((await h.server.client()).cold, true, "after a crash: cold");
  assert.equal(h.spawned.length, 2);
  h.server.release();
  await h.server.stop();
  assert.deepEqual(h.spawned[1]!.signals, ["SIGTERM"], "stopped with the service");
  await h.server.stop();
  assert.deepEqual(h.spawned[1]!.signals, ["SIGTERM"], "a second stop sends nothing");
});

test("askServer: a server that does not answer is stopped and the ask failed (Ask again); the next ask tries again", async () => {
  const h = harnessOf({ answers: [false, true] });
  await assert.rejects(h.server.client(), (e: unknown) => isHarnessError(e) && e.kind === "failed" && /did not start: ask again/.test(e.message));
  assert.deepEqual(h.spawned[0]!.signals, ["SIGTERM"]);
  assert.deepEqual(await h.server.client(), { client: CLIENT, cold: true });
  assert.equal(h.spawned.length, 2);
  h.server.release();
  await h.server.stop();
});

test("askServer: a spawn that fails (no PID, no exit) fails the ask; the next ask spawns again", async () => {
  const h = harnessOf({ unspawned: [true, false] });
  await assert.rejects(h.server.client(), (e: unknown) => isHarnessError(e) && e.kind === "failed" && /did not start: ask again/.test(e.message));
  await until(() => h.logs.some((e) => e.msg === "the ask's OpenCode server did not start" && e.error === "spawn opencode ENOENT"), "the spawn's error");
  assert.deepEqual(await h.server.client(), { client: CLIENT, cold: true });
  assert.equal(h.spawned.length, 2, "spawned again, not the failed start kept");
  h.server.release();
  await h.server.stop();
});

test("askServer: two asks at once share one start; one that does not end on SIGTERM is killed", async () => {
  const h = harnessOf({ stubborn: true, stopMs: 20 });
  const [a, b] = await Promise.all([h.server.client(), h.server.client()]);
  assert.deepEqual([a, b], [{ client: CLIENT, cold: true }, { client: CLIENT, cold: true }], "both waited for the start: cold");
  assert.equal(h.spawned.length, 1);
  h.server.release();
  h.server.release();
  await h.server.stop();
  assert.deepEqual(h.spawned[0]!.signals, ["SIGTERM", "SIGKILL"]);
  assert.ok(h.logs.some((e) => e.msg === "the ask's OpenCode server did not stop: it is killed"));
});

test("askServer: an ask while the idle stop waits for the server's end gets a new server, once the old one ended", async () => {
  const h = harnessOf({ idleMs: 10, stubborn: true, stopMs: 40 });
  await h.server.client();
  h.server.release();
  await until(() => h.spawned[0]!.signals.length > 0, "the idle stop");
  assert.deepEqual(await h.server.client(), { client: CLIENT, cold: true });
  assert.deepEqual(h.spawned[0]!.signals, ["SIGTERM", "SIGKILL"], "the old one ended first (one port)");
  assert.equal(h.spawned.length, 2, "a new server, not the one stopping");
  h.server.release();
  await h.server.stop();
});
