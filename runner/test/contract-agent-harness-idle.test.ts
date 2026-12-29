// agent-harness@1's idle exit (contracts/agent-harness@1/idle.ts), on a fake clock over a real
// server on a socket: idle is no connection open, none closed for the window and no busy session (a throw counts as
// busy); it is checked a sixth of the window apart; the listener then closes, cutting no connection, and `onIdle` runs
// once. The window is 60 minutes; ABOX_IDLE_MINUTES (tests only) shortens it.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createConnection, createServer, type Server, type Socket } from "node:net";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { CHECKS_PER_WINDOW, IDLE_MINUTES, type IdleClock, idleWindowMs, watchIdle } from "../../contracts/agent-harness@1/idle.ts";

const WINDOW = 60_000;

function fakeClock(): IdleClock & { at: number; every_ms: number; fire: () => void } {
  let fn: (() => void) | null = null;
  const clock = {
    at: 1_000_000,
    every_ms: 0,
    now: () => clock.at,
    every: (ms: number, f: () => void) => {
      clock.every_ms = ms;
      fn = f;
      return () => {
        fn = null;
      };
    },
    fire: () => fn?.(),
  };
  return clock;
}

async function listening(t: TestContext): Promise<{ server: Server; path: string; closed: () => boolean }> {
  const dir = mkdtempSync("/tmp/abox-idle-");
  const path = join(dir, "s.sock");
  const server = createServer((socket) => socket.on("data", () => socket.write("ok")));
  await new Promise<void>((resolve) => server.listen(path, resolve));
  let closed = false;
  server.once("close", () => (closed = true));
  t.after(async () => {
    if (server.listening) await new Promise<void>((resolve) => server.close(() => resolve()));
    rmSync(dir, { recursive: true, force: true });
  });
  return { server, path, closed: () => closed };
}

async function connect(path: string): Promise<Socket> {
  const socket = createConnection(path);
  await new Promise<void>((resolve, reject) => {
    socket.once("connect", resolve);
    socket.once("error", reject);
  });
  return socket;
}

async function end(socket: Socket): Promise<void> {
  const gone = new Promise<void>((resolve) => socket.once("close", () => resolve()));
  socket.end();
  await gone;
  // the server's side closes on its own turn of the loop
  await new Promise((resolve) => setTimeout(resolve, 20));
}

test("the window: 60 minutes, ABOX_IDLE_MINUTES (a positive number) shortens it, anything else is ignored", () => {
  assert.equal(IDLE_MINUTES, 60);
  assert.equal(idleWindowMs({}), 3_600_000);
  assert.equal(idleWindowMs({ ABOX_IDLE_MINUTES: "1" }), 60_000);
  assert.equal(idleWindowMs({ ABOX_IDLE_MINUTES: "0.05" }), 3_000);
  for (const bad of ["", " ", "0", "-1", "soon", "Infinity"]) assert.equal(idleWindowMs({ ABOX_IDLE_MINUTES: bad }), 3_600_000, bad);
});

test("idle after the window with no connection and no busy session: the listener closes, onIdle runs once", async (t) => {
  const { server, path, closed } = await listening(t);
  const clock = fakeClock();
  let idle = 0;
  const watch = watchIdle(server, { windowMs: WINDOW, busy: () => false, onIdle: () => (idle += 1), clock });
  assert.equal(clock.every_ms, WINDOW / CHECKS_PER_WINDOW, "checked a sixth of the window apart");
  clock.at += WINDOW - 1;
  assert.equal(await watch.check(), false, "not before the window");
  clock.at += 1;
  assert.equal(await watch.check(), true);
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(idle, 1);
  assert.ok(closed(), "the listener closed");
  await assert.rejects(connect(path), "a client meets no listener (on a box, systemd queues it for the next start)");
  assert.equal(await watch.check(), false, "once");
  clock.fire();
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(idle, 1);
});

test("an open connection keeps it up, and the window starts again when it closes", async (t) => {
  const { server, path } = await listening(t);
  const clock = fakeClock();
  let idle = 0;
  const watch = watchIdle(server, { windowMs: WINDOW, busy: () => false, onIdle: () => (idle += 1), clock });
  const socket = await connect(path);
  await new Promise((resolve) => setTimeout(resolve, 20));
  clock.at += 2 * WINDOW;
  assert.equal(await watch.check(), false, "a request in flight (an ask) is never cut");
  await end(socket);
  assert.equal(await watch.check(), false, "the window starts when the last connection closed");
  clock.at += WINDOW;
  assert.equal(await watch.check(), true);
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(idle, 1);
});

test("a busy session keeps it up; a busy check that throws counts as busy", async (t) => {
  const { server } = await listening(t);
  const clock = fakeClock();
  let busy: boolean | Error = true;
  let asked = 0;
  const watch = watchIdle(server, {
    windowMs: WINDOW,
    busy: async () => {
      asked += 1;
      if (busy instanceof Error) throw busy;
      return busy;
    },
    onIdle: () => {},
    clock,
  });
  assert.equal(await watch.check(), false);
  assert.equal(asked, 0, "the harness is asked only once the window passed");
  clock.at += WINDOW;
  assert.equal(await watch.check(), false);
  busy = new Error("the server did not answer");
  assert.equal(await watch.check(), false);
  busy = false;
  assert.equal(await watch.check(), true);
  assert.equal(asked, 3);
});

test("a client that comes while the harness is asked keeps it up", async (t) => {
  const { server, path } = await listening(t);
  const clock = fakeClock();
  const held: { socket?: Socket } = {};
  const watch = watchIdle(server, {
    windowMs: WINDOW,
    busy: async () => {
      held.socket = await connect(path);
      await new Promise((resolve) => setTimeout(resolve, 20));
      return false;
    },
    onIdle: () => assert.fail("not idle"),
    clock,
  });
  clock.at += WINDOW;
  assert.equal(await watch.check(), false);
  assert.ok(server.listening);
  if (held.socket !== undefined) await end(held.socket);
});

test("stop ends the checks: a service stopped for another reason never runs onIdle", async (t) => {
  const { server } = await listening(t);
  const clock = fakeClock();
  const watch = watchIdle(server, { windowMs: WINDOW, busy: () => false, onIdle: () => assert.fail("stopped"), clock });
  watch.stop();
  clock.at += WINDOW;
  clock.fire();
  assert.equal(await watch.check(), false);
  assert.ok(server.listening);
});
