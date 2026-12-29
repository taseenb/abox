// OpenCode's server events for the ask (extensions/opencode/src/events.ts): the feed is a plain fetch of
// `/api/event` with the server's Basic auth and no body bound, its `data:` lines parsed into events, ended by its signal;
// one session's `session.text.delta` events build its text as `liveText` reads it. `askStream` with a feed sends each
// text as the events bring it, before the turn ends; the polls stay for the end, and a feed that fails, ends or never
// connects leaves the polls alone (the answer the same). The feed is closed at the end and on a cancel.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { test } from "node:test";

import { inprocOpenCode } from "../src/adapter.ts";
import { askWith, CANCELLED } from "../src/ask.ts";
import { type EventSource, eventFeed, type OpenCodeEvent, openFeed, textOf } from "../src/events.ts";
import type { OpenCodeClient } from "../src/opencode.ts";
import { isHarnessError } from "../contracts/agent-harness@1/types.ts";

const MODEL = { providerID: "deepseek", id: "deepseek-flash" };
const ASKED = { question: "How do I add a repository?", context: "CONTEXT", model: `${MODEL.providerID}/${MODEL.id}` };
const PASSWORD = "secret-password";
const tick = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

/** A server answering `/api/event` with `write`'s lines (after the auth is checked); `closed` once its client went. */
async function sse(write: (res: ServerResponse) => void): Promise<{ url: string; asked: IncomingMessage[]; closed: Promise<void>; stop(): Promise<void> }> {
  const asked: IncomingMessage[] = [];
  let gone: () => void = () => {};
  const closed = new Promise<void>((resolve) => {
    gone = resolve;
  });
  const server = createServer((req, res) => {
    asked.push(req);
    if (req.headers.authorization !== `Basic ${Buffer.from(`opencode:${PASSWORD}`).toString("base64")}`) {
      res.writeHead(401).end();
      return;
    }
    res.writeHead(200, { "content-type": "text/event-stream" });
    res.on("close", () => gone());
    write(res);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    asked,
    closed,
    stop: () =>
      new Promise((resolve) => {
        server.closeAllConnections();
        server.close(() => resolve());
      }),
  };
}

const delta = (sessionID: string, text: string, ordinal = 1, assistantMessageID = "msg_a"): OpenCodeEvent => ({
  type: "session.text.delta",
  data: { sessionID, assistantMessageID, ordinal, delta: text },
});

test("eventFeed: the server's events from /api/event, with its Basic auth, lines split anywhere, CRLF too; the signal ends it", { timeout: 10_000 }, async (t) => {
  const s = await sse((res) => {
    const one = `data: ${JSON.stringify({ type: "server.connected", data: {} })}\n\n`;
    const two = `id: 2\r\ndata: ${JSON.stringify(delta("ses_1", "Run `abox"))}\r\n\r\n`;
    // a chunk boundary inside an event, and a line that is not data
    res.write(one + two.slice(0, 17));
    // no LF blank line after it: the CRLF one ends the event
    setTimeout(() => res.write(two.slice(17) + ": a comment\r\n"), 5);
  });
  t.after(() => s.stop());
  const stop = new AbortController();
  const got: OpenCodeEvent[] = [];
  for await (const event of eventFeed(s.url, PASSWORD)(stop.signal)) {
    got.push(event);
    if (got.length === 2) stop.abort();
  }
  assert.deepEqual(got.map((e) => e.type), ["server.connected", "session.text.delta"]);
  assert.deepEqual(got[1]?.data, delta("ses_1", "Run `abox").data);
  assert.equal(s.asked[0]?.url, "/api/event");
  assert.equal(s.asked[0]?.headers.accept, "text/event-stream");
  await s.closed;
});

test("eventFeed: two events with a multibyte character and CRLF ends, split at every byte, come whole", async (t) => {
  const one = delta("ses_1", "Run — `abox` 🚀");
  const two = delta("ses_1", "naïve", 2);
  const bytes = new TextEncoder().encode(`data: ${JSON.stringify(one)}\r\n\r\ndata: ${JSON.stringify(two)}\r\n\r\n`);
  for (let at = 1; at < bytes.length; at += 1) {
    t.mock.method(globalThis, "fetch", async () => new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(bytes.slice(0, at));
        controller.enqueue(bytes.slice(at));
        controller.close();
      },
    })));
    const got: OpenCodeEvent[] = [];
    for await (const event of eventFeed("http://127.0.0.1:1", PASSWORD)(new AbortController().signal)) got.push(event);
    assert.deepEqual(got, [one, two], `split at byte ${at}`);
    t.mock.restoreAll();
  }
});

test("eventFeed: a refused connection is an error, and the password never shows in it", async (t) => {
  const s = await sse(() => {});
  t.after(() => s.stop());
  const feed = eventFeed(s.url, "wrong-password");
  await assert.rejects(async () => {
    for await (const _ of feed(new AbortController().signal)) void _;
  }, (e: unknown) => e instanceof Error && /HTTP 401/.test(e.message) && !e.message.includes("wrong-password"));
});

/** `eventFeed` over a stubbed fetch whose body is `chunks`, each as one read: the feed's events, or its error. */
async function feedOf(t: { mock: { method: (o: object, name: string, fn: () => unknown) => unknown } }, chunks: string[]): Promise<OpenCodeEvent[] | Error> {
  t.mock.method(globalThis, "fetch", async () => new Response(new ReadableStream({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(new TextEncoder().encode(chunk));
      controller.close();
    },
  })));
  const got: OpenCodeEvent[] = [];
  try {
    for await (const event of eventFeed("http://127.0.0.1:1", PASSWORD)(new AbortController().signal)) got.push(event);
  } catch (error) {
    return error as Error;
  }
  return got;
}

test("eventFeed: an event past 16 MiB ends the feed, its data lines or its line not ended, however the chunks fall", async (t) => {
  const MiB = 1024 * 1024;
  const line = `data: ${"x".repeat(MiB)}\n`;
  const event = `data: ${JSON.stringify(delta("ses_1", "ok"))}\n\n`;
  assert.deepEqual(await feedOf(t, [event, event]), [delta("ses_1", "ok"), delta("ses_1", "ok")], "the stub's events pass");
  const bound = (got: OpenCodeEvent[] | Error): boolean => got instanceof Error && /passed its bound/.test(got.message);
  // 17 data lines of 1 MiB and never a blank line, a line a chunk
  assert.ok(bound(await feedOf(t, Array.from({ length: 17 }, () => line))));
  // the same and its blank line in one chunk: refused before the event ends
  assert.ok(bound(await feedOf(t, [line.repeat(17) + "\n", event])));
  // one line past 16 MiB that never ends, in 1 MiB chunks
  assert.ok(bound(await feedOf(t, Array.from({ length: 17 }, () => "data: " + "x".repeat(MiB)))));
  // 15 data lines of 1 MiB and a line of 2 MiB not ended: the two count together
  assert.ok(bound(await feedOf(t, [line.repeat(15), "data: " + "x".repeat(2 * MiB)])));
  // 15 lines of 1 MiB fit; so do 17 events of 1 MiB, each counted alone
  assert.deepEqual(await feedOf(t, [line.repeat(15) + "\n", event]), [delta("ses_1", "ok")]);
  const big = delta("ses_1", "x".repeat(MiB));
  const many = await feedOf(t, Array.from({ length: 17 }, () => `data: ${JSON.stringify(big)}\n\n`));
  assert.ok(Array.isArray(many) && many.length === 17, String(many));
});

test("textOf: one session's text parts by their ordinal, joined by a line break, leading spaces left out; a new message starts again", () => {
  const text = textOf("ses_1");
  assert.equal(text.add({ type: "session.reasoning.delta", data: { sessionID: "ses_1", assistantMessageID: "msg_a", ordinal: 0, delta: "thinking" } }), null);
  assert.equal(text.add(delta("ses_2", "another session's")), null);
  assert.equal(text.add(delta("ses_1", "  Run")), "Run");
  assert.equal(text.add(delta("ses_1", " `abox`.")), "Run `abox`.");
  assert.equal(text.add(delta("ses_1", "More.", 3)), "Run `abox`.\nMore.");
  assert.equal(text.add(delta("ses_1", "Again.", 1, "msg_b")), "Again.");
  assert.equal(text.add(delta("ses_1", "B", 2, "msg_c")), "B");
  assert.equal(text.add(delta("ses_1", "A", 1, "msg_c")), "A\nB", "by ordinal, not as they came");
  assert.equal(text.add({ type: "session.text.delta", data: { sessionID: "ses_1" } }), null, "no delta: nothing");
});

test("openFeed: no event reaches each after close, even from a source that does not heed its signal", async () => {
  let ended: () => void = () => {};
  const finished = new Promise<void>((resolve) => {
    ended = resolve;
  });
  const deaf: EventSource = async function* () {
    try {
      yield { type: "server.connected" };
      yield { type: "a" };
      yield { type: "b" };
    } finally {
      ended();
    }
  };
  const got: string[] = [];
  const feed = openFeed(deaf, (event) => {
    got.push(event.type);
    feed.close();
  }, () => {});
  assert.equal(await feed.connected, true);
  await finished;
  assert.deepEqual(got, ["a"]);
  assert.equal(feed.live(), false);
});

/**
 * A fake client whose session stays busy until `done()`; its stored text is `final` only once idle (OpenCode keeps a
 * text part when it ends). `events`: a feed the test drives (`push`), its signal recorded.
 */
function fakeAsk(final = "Run `abox repos add`.") {
  const calls: string[] = [];
  const reads = { messages: 0 };
  let idle = false;
  const session = { id: "ses_ev", cost: 0.002, tokens: { input: 1, output: 1, reasoning: 0, cache: { read: 0, write: 0 } }, time: { created: 1, updated: 1 } as Record<string, number> };
  const client = {
    model: { list: async () => ({ data: [{ ...MODEL, enabled: true, variants: [] }] }) },
    plugin: { list: async () => ({ data: [{ id: "fake" }] }) },
    session: {
      create: async () => {
        calls.push("create");
        return structuredClone(session);
      },
      get: async () => structuredClone(idle ? { ...session, outcome: "succeeded", time: { ...session.time, busy: 5, idle: 10 } } : { ...session, time: { ...session.time, busy: 5 } }),
      prompt: async () => {
        calls.push("prompt");
        return {};
      },
      interrupt: async () => {
        calls.push("interrupt");
        return { interrupted: true };
      },
      remove: async () => {
        calls.push("remove");
      },
    },
    message: {
      list: async (input: Record<string, unknown>) => {
        reads.messages += 1;
        return { cursor: { next: null }, data: input.cursor ? [] : [
          { id: "m1", type: "user", text: "q", time: { created: 1 } },
          ...(idle ? [{ id: "m2", type: "assistant", content: [{ type: "text", text: final }], time: { created: 6 } },
            { id: "m3", type: "idle", outcome: "succeeded", time: { created: 10 } }] : []),
        ] };
      },
    },
  };
  const queue: OpenCodeEvent[] = [];
  let wake: () => void = () => {};
  const signals: AbortSignal[] = [];
  let failWith: Error | null = null;
  const events: EventSource = async function* (signal) {
    signals.push(signal);
    while (!signal.aborted) {
      if (failWith !== null) throw failWith;
      const next = queue.shift();
      if (next !== undefined) yield next;
      else await new Promise<void>((resolve) => {
        wake = resolve;
        signal.addEventListener("abort", () => resolve(), { once: true });
      });
    }
  };
  return {
    client: client as unknown as OpenCodeClient,
    calls,
    reads,
    events,
    signals,
    push: (...more: OpenCodeEvent[]) => {
      queue.push(...more);
      wake();
    },
    fail: (error: Error) => {
      failWith = error;
      wake();
    },
    done: () => {
      idle = true;
    },
  };
}

const harnessOf = (f: ReturnType<typeof fakeAsk>, dir: string, events?: EventSource) =>
  inprocOpenCode(f.client, { log: () => {}, pluginWaitMs: 0, askDir: join(dir, "ask"), askPollMs: 5, ...(events ? { askEvents: events } : {}) });

test("askStream with events: each text as its deltas come, before the turn ends; the final text's rest; the feed closed", async (t) => {
  const dir = mkdtempSync("/tmp/abox-oc-ev-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const f = fakeAsk();
  const pieces: string[] = [];
  const streaming = harnessOf(f, dir, f.events).askStream!(ASKED, { delta: (text) => pieces.push(text) });
  while (f.signals.length === 0) await tick();
  assert.deepEqual(f.calls, ["create"], "the feed opens before the prompt");
  f.push({ type: "server.connected", data: {} });
  while (!f.calls.includes("prompt")) await tick();
  f.push(delta("ses_other", "not ours"), delta("ses_ev", "Run `abox"), delta("ses_ev", " repos"));
  while (pieces.length < 2) await tick();
  assert.deepEqual(pieces, ["Run `abox", " repos"], "sent while the turn runs");
  await new Promise((resolve) => setTimeout(resolve, 40)); // polls every 5 ms
  assert.equal(f.reads.messages, 0, "no poll reads the messages while the feed is live");
  f.done();
  assert.deepEqual(await streaming, { model: ASKED.model, costUSD: 0.002, unpriced: false });
  assert.deepEqual(pieces, ["Run `abox", " repos", " add`."], "the final text's rest from the session");
  assert.equal(f.signals[0]?.aborted, true, "the feed is closed");
});

test("askStream with events: a feed that fails or never connects leaves the polls; the answer is the same", async (t) => {
  const dir = mkdtempSync("/tmp/abox-oc-ev-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const failing = fakeAsk();
  const pieces: string[] = [];
  const asked = harnessOf(failing, dir, failing.events).askStream!(ASKED, { delta: (text) => pieces.push(text) });
  while (failing.signals.length === 0) await tick();
  failing.push({ type: "server.connected", data: {} }, delta("ses_ev", "Run"));
  while (pieces.length < 1) await tick();
  failing.fail(new Error("the connection reset"));
  failing.done();
  await asked;
  assert.deepEqual(pieces, ["Run", " `abox repos add`."], "the polls bring the rest");
  // a feed that never says it is connected: closed, and the ask goes on without it
  const silent = fakeAsk();
  const quiet: string[] = [];
  const started = Date.now();
  const going = harnessOf(silent, dir, silent.events).askStream!(ASKED, { delta: (text) => quiet.push(text) });
  while (!silent.calls.includes("prompt")) await tick();
  assert.equal(silent.signals[0]?.aborted, true, "closed before the prompt");
  silent.done();
  await going;
  assert.deepEqual(quiet, ["Run `abox repos add`."]);
  assert.ok(Date.now() - started < 10_000, "within the connect bound");
});

test("askStream with events: a Stop while the feed connects sends no prompt", async (t) => {
  const dir = mkdtempSync("/tmp/abox-oc-ev-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const f = fakeAsk();
  const closed = new AbortController();
  const { askStream } = askWith(f.client, { dir, pluginWaitMs: 0, pollMs: 5, log: () => {}, events: f.events, connectMs: 50 });
  const asked = askStream(ASKED, { delta: () => {}, signal: closed.signal });
  while (f.signals.length === 0) await tick();
  closed.abort(); // the feed never says it is connected
  await assert.rejects(asked, (e: unknown) => isHarnessError(e) && e.kind === "unavailable" && e.message.includes(CANCELLED));
  assert.deepEqual(f.calls, ["create", "remove"], "no prompt, so no turn billed");
});

test("askStream with events: a closed request (the 64 KiB cut, a Stop) interrupts the turn and closes the feed", async (t) => {
  const dir = mkdtempSync("/tmp/abox-oc-ev-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const f = fakeAsk();
  const closed = new AbortController();
  const pieces: string[] = [];
  const asked = harnessOf(f, dir, f.events).askStream!(ASKED, { delta: (text) => pieces.push(text), signal: closed.signal });
  while (f.signals.length === 0) await tick();
  f.push({ type: "server.connected", data: {} });
  while (!f.calls.includes("prompt")) await tick();
  f.push(delta("ses_ev", "x".repeat(70_000)));
  while (pieces.length < 1) await tick();
  closed.abort();
  await assert.rejects(asked, (e: unknown) => isHarnessError(e) && e.kind === "unavailable" && e.message.includes(CANCELLED));
  assert.deepEqual(f.calls, ["create", "prompt", "interrupt", "remove"]);
  assert.equal(f.signals[0]?.aborted, true);
  f.push(delta("ses_ev", "late"));
  await tick();
  assert.equal(pieces.length, 1, "nothing after the close");
});
