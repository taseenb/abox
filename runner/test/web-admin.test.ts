/**
 * The admin helper's client: one line out, one line in, never a rejection. web-server.test.ts drives it through
 * `/api/ops`; these tests take it alone.
 */
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type Socket } from "node:net";
import { join } from "node:path";
import { test } from "node:test";

import { ANSWER_MAX_BYTES, askHelper, MAX_FINISHED, MAX_IN_FLIGHT, Operations, parseAnswer, replyOf, STREAM_LINE_MAX_BYTES, streamHelper, type HelperRequest } from "../src/web/admin.js";
import type { Session } from "../src/web/auth.js";
import type { OpSpec } from "../src/web/ops.js";

const ID = "0123456789abcdef";
const REQUEST: HelperRequest = { v: 1, id: ID, op: "standby.on", args: {}, actor: { session: "abcd0123", login_at: "2026-11-17T12:00:00.000Z" } };

async function helper(t: { after: (fn: () => Promise<void> | void) => void }, serve: (socket: Socket, line: string) => void): Promise<string> {
  const dir = mkdtempSync("/tmp/abox-wa-");
  const path = join(dir, "s");
  const sockets = new Set<Socket>();
  const server = createServer((socket) => {
    sockets.add(socket);
    let buffer = "";
    socket.on("data", (chunk: Buffer) => {
      buffer += chunk.toString("utf8");
      const end = buffer.indexOf("\n");
      if (end >= 0) serve(socket, buffer.slice(0, end));
    });
    socket.on("error", () => {});
  });
  await new Promise<void>((resolve) => server.listen(path, resolve));
  t.after(async () => {
    for (const socket of sockets) socket.destroy();
    await new Promise<void>((resolve) => server.close(() => resolve()));
    rmSync(dir, { recursive: true, force: true });
  });
  return path;
}

test("the request is one JSON line; the answer line is read and checked", async (t) => {
  let seen = "";
  const path = await helper(t, (socket, line) => {
    seen = line;
    socket.end(`${JSON.stringify({ id: ID, ok: true, result: { paused: true } })}\n`);
  });
  assert.deepEqual(await askHelper(path, REQUEST, 2_000), { id: ID, ok: true, result: { paused: true } });
  assert.deepEqual(JSON.parse(seen), REQUEST);
});

test("no socket, no answer in time, no line, a line too long: a failed answer, never a rejection", async (t) => {
  const missing = await askHelper("/tmp/abox-wa-nowhere/s", REQUEST, 2_000);
  assert.equal(missing.ok, false);
  assert.match(!missing.ok ? missing.error.detail : "", /^the admin helper cannot be reached \(ENOENT\)$/);

  const silent = await helper(t, () => {});
  const started = Date.now();
  const late = await askHelper(silent, REQUEST, 150);
  assert.deepEqual(late, { id: ID, ok: false, error: { kind: "failed", detail: "the admin helper did not answer in time" } });
  assert.ok(Date.now() - started < 1_000);

  const mute = await helper(t, (socket) => socket.end());
  assert.deepEqual(await askHelper(mute, REQUEST, 2_000), { id: ID, ok: false, error: { kind: "failed", detail: "the admin helper ended without an answer" } });

  const flood = await helper(t, (socket) => socket.write("x".repeat(ANSWER_MAX_BYTES + 10)));
  assert.deepEqual(await askHelper(flood, REQUEST, 5_000), { id: ID, ok: false, error: { kind: "failed", detail: "the admin helper's answer is too long" } });
});

test("an operation's own answer limit: a long answer in many chunks is read whole; past the limit it is too long", async (t) => {
  // about 3 MiB: the whole model catalog's size class (catalog.models' answer_max_bytes is 16 MiB)
  const big = { models: Array.from({ length: 30_000 }, (_, i) => ({ ref: `p/m-${i}`, name: "x".repeat(80) })) };
  const line = `${JSON.stringify({ id: ID, ok: true, result: big })}\n`;
  assert.ok(line.length > ANSWER_MAX_BYTES);
  const path = await helper(t, (socket) => {
    for (let i = 0; i < line.length; i += 65_536) socket.write(line.slice(i, i + 65_536));
    socket.end();
  });
  const answer = await askHelper(path, REQUEST, 5_000, 16 * 1024 * 1024);
  assert.ok(answer.ok && (answer.result as typeof big).models.length === 30_000);
  assert.deepEqual(await askHelper(path, REQUEST, 5_000), { id: ID, ok: false, error: { kind: "failed", detail: "the admin helper's answer is too long" } });
});

test("the store keeps at most 64 finished operations, the oldest dropped first; four in flight, then 429", async (t) => {
  const held: Array<() => void> = [];
  let hold = false;
  const path = await helper(t, (socket, line) => {
    const answer = `${JSON.stringify({ id: (JSON.parse(line) as { id: string }).id, ok: true, result: null })}\n`;
    if (hold) held.push(() => socket.end(answer));
    else socket.end(answer);
  });
  let now = 1_000_000;
  const ops = new Operations({ socketPath: path, log: () => {}, now: () => now, answerWaitMs: 200 });
  const session: Session = { expires: now + 3_600_000, secret: "c", used: new Set(), loginAt: now };
  const spec: OpSpec = { write: false, sensitive: false, timeout_s: 5 };
  const idOf = (reply: { body: unknown }): string => String((reply.body as { id: string }).id);
  const ids: string[] = [];
  for (let i = 0; i < MAX_FINISHED + 6; i++) {
    now += 1;
    const reply = await ops.run("box.status", spec, null, "token", session);
    assert.equal(reply.status, 200);
    ids.push(idOf(reply));
  }
  const kept = (list: string[]): boolean[] => list.map((id) => ops.poll(id, "token") !== null);
  assert.deepEqual(kept(ids), [...Array<boolean>(6).fill(false), ...Array<boolean>(MAX_FINISHED).fill(true)], "the six oldest went first");
  hold = true;
  const running = await Promise.all(Array.from({ length: MAX_IN_FLIGHT }, () => ops.run("box.status", spec, null, "token", session)));
  assert.deepEqual(running.map((reply) => reply.status), Array<number>(MAX_IN_FLIGHT).fill(202));
  assert.equal((await ops.run("box.status", spec, null, "token", session)).status, 429);
  assert.deepEqual(kept(running.map(idOf)), Array<boolean>(MAX_IN_FLIGHT).fill(true));
  for (const release of held) release();
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.deepEqual(kept(running.map(idOf)), Array<boolean>(MAX_IN_FLIGHT).fill(true));
  assert.equal(kept(ids).filter(Boolean).length, MAX_FINISHED - MAX_IN_FLIGHT);
});

test("an answer is one of the two shapes for this request; a refusal before the request was read has no id", () => {
  const cases: Array<[string, unknown]> = [
    ["{nope", { kind: "failed", detail: "the admin helper's answer is not JSON" }],
    ["[]", { kind: "failed", detail: "the admin helper's answer is not an object" }],
    [JSON.stringify({ id: "ffffffffffffffff", ok: true }), { kind: "failed", detail: "the admin helper answered another request" }],
    [JSON.stringify({ id: ID, ok: "yes" }), { kind: "failed", detail: "the admin helper's answer is not one" }],
    [JSON.stringify({ id: ID, ok: false, error: { kind: "explode" } }), { kind: "failed", detail: "the admin helper's answer is not one" }],
    [JSON.stringify({ id: "", ok: false, error: { kind: "refused", detail: "only the web server may ask" } }), { kind: "refused", detail: "only the web server may ask" }],
    [JSON.stringify({ ok: false, error: { kind: "bad-request", detail: "the request is longer than 1 MiB" } }), { kind: "bad-request", detail: "the request is longer than 1 MiB" }],
  ];
  for (const [line, error] of cases) assert.deepEqual(parseAnswer(line, ID), { id: ID, ok: false, error }, line);
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: true }), ID), { id: ID, ok: true });
  const plan = { valid: true, diff: ["+x"] };
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "conflict", detail: "plan it again", plan, digest: "d1" } }), ID), {
    id: ID,
    ok: false,
    error: { kind: "conflict", detail: "plan it again", plan, digest: "d1" },
  });
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "refused", detail: "no", plan, digest: "d1" } }), ID), {
    id: ID,
    ok: false,
    error: { kind: "refused", detail: "no" },
  });
});

test("answers map to HTTP: 200, 400, 403 (refused, fresh login), 409 (conflict, cancelled), 502", () => {
  const fail = (kind: string, detail = "d") => replyOf({ id: ID, ok: false, error: { kind: kind as "failed", detail } });
  assert.deepEqual(replyOf({ id: ID, ok: true }), { status: 200, body: { id: ID, ok: true, result: null } });
  assert.deepEqual(
    ["bad-request", "refused", "fresh-login", "conflict", "failed", "bad-cursor", "cancelled"].map((kind) => fail(kind).status),
    [400, 403, 403, 409, 502, 400, 409],
  );
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "cancelled", detail: "cancelled" } }), ID),
    { id: ID, ok: false, error: { kind: "cancelled", detail: "cancelled" } }, "the helper's own cancelled answer reads");
  assert.deepEqual(fail("fresh-login", "too old").body, { id: ID, error: "fresh_login", detail: "too old" });
  assert.deepEqual(fail("refused", "").body, { id: ID, error: "refused", kind: "refused" }, "no detail: the kind says it");
  const stale = replyOf({ id: ID, ok: false, error: { kind: "conflict", detail: "plan it again", plan: { valid: true }, digest: "d2" } });
  assert.deepEqual(stale, { status: 409, body: { id: ID, error: "plan it again", kind: "conflict", plan: { valid: true }, digest: "d2" } });
  // a refusal's next step for the web UI goes with it, so the page never reads the detail's words
  const hinted = parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "refused", detail: "no model", hint: "Choose one." } }), ID);
  assert.deepEqual(replyOf(hinted), { status: 403, body: { id: ID, error: "no model", kind: "refused", hint: "Choose one." } });
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "refused", detail: "no", hint: 7 } }), ID),
    { id: ID, ok: false, error: { kind: "refused", detail: "no" } }, "a hint that is not text is dropped");
  const extFailed = parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "failed", detail: "extension hello: down", extensions_failed: ["hello"] } }), ID);
  assert.deepEqual(replyOf(extFailed), { status: 502, body: { id: ID, error: "extension hello: down", kind: "failed", extensions_failed: ["hello"] } },
    "an apply that failed only in extensions keeps their ids");
  assert.deepEqual(parseAnswer(JSON.stringify({ id: ID, ok: false, error: { kind: "failed", detail: "no", extensions_failed: [7] } }), ID),
    { id: ID, ok: false, error: { kind: "failed", detail: "no" } }, "ids that are not text are dropped");
});

// The streaming operations: event and beat lines after the request, then the final answer, the only line with `ok`.

const STREAM: HelperRequest = { ...REQUEST, op: "journal.follow", args: { after: "c1" } };
const line = (value: unknown): string => `${JSON.stringify(value)}\n`;
const entry = (n: number): unknown => ({ entry: { cursor: `c${n}`, message: `line ${n}` } });

test("a stream: its events and beats as they come, in order, then the final line; its side is never half-closed", async (t) => {
  let seen = "";
  let halfClosed = false;
  let halfClosedAtEnd: boolean | null = null;
  const path = await helper(t, (socket, request) => {
    seen = request;
    socket.on("end", () => (halfClosed = true));
    socket.write(line({ id: ID, event: entry(2) }) + line({ id: ID, beat: true }));
    setTimeout(() => {
      socket.write(line({ id: ID, event: { gap: true } }) + line({ id: ID, event: entry(3) }).slice(0, 10));
      setTimeout(() => {
        halfClosedAtEnd = halfClosed;
        socket.end(line({ id: ID, event: entry(3) }).slice(10) + line({ id: ID, ok: true, result: { end: "timeout" } }));
      }, 20);
    }, 20);
  });
  const got: unknown[] = [];
  const answer = await streamHelper(path, STREAM, { onEvent: (event) => void got.push(event), onBeat: () => void got.push("beat") });
  assert.deepEqual(answer, { id: ID, ok: true, result: { end: "timeout" } });
  assert.deepEqual(got, [entry(2), "beat", { gap: true }, entry(3)]);
  assert.deepEqual(JSON.parse(seen), STREAM);
  assert.equal(halfClosedAtEnd, false, "the helper takes the end of its input for the peer gone");
});

test("a stream's refusal is its final line: a bad cursor is its own kind, a refusal before the request has no id", async (t) => {
  const bad = await helper(t, (socket) => socket.end(line({ id: ID, ok: false, error: { kind: "bad-cursor", detail: "read its last lines again" } })));
  assert.deepEqual(await streamHelper(bad, STREAM, { onEvent: () => {} }), { id: ID, ok: false, error: { kind: "bad-cursor", detail: "read its last lines again" } });
  const early = await helper(t, (socket) => socket.end(line({ ok: false, error: { kind: "refused", detail: "only the web server may ask" } })));
  assert.deepEqual(await streamHelper(early, STREAM, { onEvent: () => {} }), { id: ID, ok: false, error: { kind: "refused", detail: "only the web server may ask" } });
});

test("a stream fails, never rejects: no socket, another request's line, a line that is none, too long, no final line, silence", async (t) => {
  const fails = async (path: string, detail: RegExp | string, options: { maxLineBytes?: number; quietMs?: number } = {}): Promise<void> => {
    const answer = await streamHelper(path, STREAM, { onEvent: () => {}, ...options });
    assert.equal(answer.ok, false);
    const got = answer.ok ? "" : answer.error.detail;
    if (typeof detail === "string") assert.equal(got, detail);
    else assert.match(got, detail);
    assert.equal(answer.ok ? "" : answer.error.kind, "failed");
  };
  await fails("/tmp/abox-wa-nowhere/s", /^the admin helper cannot be reached \(ENOENT\)$/);
  await fails(await helper(t, (socket) => socket.write(line({ id: "ffffffffffffffff", event: entry(1) }))), "the admin helper answered another request");
  await fails(await helper(t, (socket) => socket.write(line({ id: ID, nothing: 1 }))), "the admin helper's answer is not one");
  await fails(await helper(t, (socket) => socket.write("{nope\n")), "the admin helper's answer is not JSON");
  await fails(await helper(t, (socket) => socket.write("x".repeat(300))), "the admin helper's answer is too long", { maxLineBytes: 256 });
  await fails(await helper(t, (socket) => socket.write(`${line({ id: ID, event: entry(1) }).slice(0, -1)}${"x".repeat(300)}\n`)), "the admin helper's answer is too long", { maxLineBytes: 256 });
  await fails(await helper(t, (socket) => socket.end(line({ id: ID, event: entry(1) }))), "the admin helper ended without an answer");
  const started = Date.now();
  await fails(await helper(t, (socket) => socket.write(line({ id: ID, beat: true }))), "the admin helper went silent", { quietMs: 150 });
  assert.ok(Date.now() - started < 1_000);
  assert.ok(STREAM_LINE_MAX_BYTES >= 64 * 1024, "an entry's line: a message of 4096 bytes, each escaped in six");
});

test("an ask's last event holds the whole answer: 64 KiB of text cut with its note, and a skill's files in base64", async (t) => {
  // the answer event of a cut answer is a line of more than 64 KiB
  const text = `${"\"quoted\" text\n".repeat(4096)}`.slice(0, 65536 - 31) + "\n\n(the answer was cut at 64 KiB)";
  const skill = Buffer.from("# A skill\n".repeat(3000)).toString("base64");
  const answer = { text, model: "acme/acme-chat", costUSD: 0, proposals: [{ op: "skills.write", args: { put: [{ name: "SKILL.md", data: skill }] } }] };
  const path = await helper(t, (socket) => {
    socket.write(line({ id: ID, event: { delta: "first" } }));
    socket.end(`${line({ id: ID, event: { answer } })}${line({ id: ID, ok: true, result: { end: "done" } })}`);
  });
  const events: unknown[] = [];
  const got = await streamHelper(path, STREAM, { onEvent: (event) => void events.push(event) });
  assert.deepEqual(got, { id: ID, ok: true, result: { end: "done" } });
  assert.ok(line({ id: ID, event: { answer } }).length > 100 * 1024, "the line is longer than 64 KiB");
  assert.deepEqual(events, [{ delta: "first" }, { answer }]);
});

test("a line keeps a stream alive: beats closer together than its silence never end it", async (t) => {
  const path = await helper(t, (socket) => {
    let n = 0;
    const beat = setInterval(() => {
      if (++n < 16) socket.write(line({ id: ID, beat: true })); // 800 ms in all: more than one silence, beats 6x closer
      else {
        clearInterval(beat);
        socket.end(line({ id: ID, ok: true, result: { end: "done" } }));
      }
    }, 50);
    socket.on("close", () => clearInterval(beat));
  });
  let beats = 0;
  const answer = await streamHelper(path, STREAM, { onEvent: () => {}, onBeat: () => void beats++, quietMs: 300 });
  assert.deepEqual(answer, { id: ID, ok: true, result: { end: "done" } });
  assert.equal(beats, 15);
});

test("a stream's signal closes its socket, and the helper sees its peer go", async (t) => {
  let closed: () => void = () => {};
  const gone = new Promise<void>((resolve) => (closed = resolve));
  const path = await helper(t, (socket) => {
    socket.on("close", () => closed());
    socket.write(line({ id: ID, event: entry(1) }));
  });
  const controller = new AbortController();
  const answer = await streamHelper(path, STREAM, { onEvent: () => controller.abort(), signal: controller.signal });
  assert.deepEqual(answer, { id: ID, ok: false, error: { kind: "failed", detail: "the stream was closed" } });
  await gone;
  const before = new AbortController();
  before.abort();
  assert.deepEqual(await streamHelper(path, STREAM, { onEvent: () => {}, signal: before.signal }), { id: ID, ok: false, error: { kind: "failed", detail: "the stream was closed" } });
});

test("a hold longer than the silence is not the helper's silence: the clock stops while held, re-armed after", async (t) => {
  const path = await helper(t, (socket) => {
    socket.write(line({ id: ID, event: entry(1) }));
    let n = 0;
    const beat = setInterval(() => {
      if (++n < 12) socket.write(line({ id: ID, beat: true }));
      else {
        clearInterval(beat);
        socket.end(line({ id: ID, ok: true, result: { end: "done" } }));
      }
    }, 50);
    socket.on("close", () => clearInterval(beat));
  });
  let beats = 0;
  const answer = await streamHelper(path, STREAM, {
    onEvent: () => new Promise<void>((resolve) => setTimeout(resolve, 400)),
    onBeat: () => void beats++,
    quietMs: 150,
  });
  assert.deepEqual(answer, { id: ID, ok: true, result: { end: "done" } });
  assert.equal(beats, 11);
});

test("after a hold, a helper that stays silent is still found: the re-armed clock ends the stream", async (t) => {
  const path = await helper(t, (socket) => {
    socket.write(line({ id: ID, event: entry(1) }));
  });
  const started = performance.now(); // monotonic, as the timers are: a VM's clock may be slewed
  const answer = await streamHelper(path, STREAM, { onEvent: () => new Promise<void>((resolve) => setTimeout(resolve, 300)), quietMs: 100 });
  assert.equal(answer.ok, false);
  assert.match(answer.ok ? "" : answer.error.detail, /went silent/);
  assert.ok(performance.now() - started >= 380, "the silence is counted from the hold's end");
});

test("backpressure: an event handler's promise holds the next lines until it settles, and their order stays", async (t) => {
  const path = await helper(t, (socket) => {
    socket.end(line({ id: ID, event: entry(1) }) + line({ id: ID, event: entry(2) }) + line({ id: ID, beat: true }) + line({ id: ID, event: entry(3) }) + line({ id: ID, ok: true, result: { end: "done" } }));
  });
  const got: unknown[] = [];
  let release: () => void = () => {};
  const answer = streamHelper(path, STREAM, {
    onEvent: (event) => {
      got.push(event);
      if (got.length === 1) return new Promise<void>((resolve) => (release = resolve));
      return undefined;
    },
    onBeat: () => void got.push("beat"),
  });
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert.deepEqual(got, [entry(1)], "held at the first");
  release();
  assert.deepEqual(await answer, { id: ID, ok: true, result: { end: "done" } });
  assert.deepEqual(got, [entry(1), entry(2), "beat", entry(3)]);
});
