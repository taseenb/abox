/**
 * The web's live streams: `GET /api/stream/<op>` serves a streaming operation of the admin helper's as server-sent
 * events (caps: four in all, two per session; cursors as ids, beats as comments, the final answer as `end` or `error`).
 */
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { request, type IncomingHttpHeaders, type IncomingMessage } from "node:http";
import { connect, type Socket } from "node:net";
import { join } from "node:path";
import { test } from "node:test";

import { startFakeAdmin } from "../dev/fake-admin.js";
import { askHelper, MAX_STREAMS, MAX_STREAMS_PER_SESSION, streamHelper, type HelperRequest } from "../src/web/admin.js";
import { sessionDigest } from "../src/web/auth.js";
import { OPS } from "../src/web/ops.js";
import { startWeb, type Harness } from "./web-server.js";

async function withWeb(work: (h: Harness) => Promise<void>, options: { requestTimeoutMs?: number } = {}): Promise<void> {
  const h = await startWeb(options);
  try {
    await work(h);
  } finally {
    await h.stop();
  }
}

interface SseEvent {
  id?: string;
  event: string;
  data: unknown;
}

/** A stream as the page reads it. */
interface Stream {
  status: number;
  headers: IncomingHttpHeaders;
  events: SseEvent[];
  comments: string[];
  retry: number | null;
  text: string;
  ended: Promise<void>;
  until(match: (s: Stream) => boolean, ms?: number): Promise<void>;
  pause(): void;
  resume(): void;
  close(): void;
}

/** A stream opened as a browser opens it: a GET, or a POST with a JSON body (`body`). */
function open(h: Harness, path: string, options: { cookie?: string; headers?: Record<string, string>; body?: unknown } = {}): Promise<Stream> {
  return new Promise((resolve, reject) => {
    const method = options.body === undefined ? "GET" : "POST";
    const body = options.body === undefined ? undefined : JSON.stringify(options.body);
    const headers = h.signed(method, path, {
      ...(options.cookie !== undefined ? { cookie: options.cookie } : {}),
      headers: { accept: "text/event-stream", ...(method === "POST" ? { "content-type": "application/json" } : {}), ...(options.headers ?? {}) },
      ...(body !== undefined ? { body } : {}),
    });
    const req = request({ host: "127.0.0.1", port: h.port, method, path, headers, setHost: false, agent: false }, (res: IncomingMessage) => {
      let buffer = "";
      let done = false;
      const waiters: Array<() => void> = [];
      const wake = (): void => {
        for (const waiter of waiters.splice(0)) waiter();
      };
      let ended: () => void = () => {};
      const stream: Stream = {
        status: res.statusCode ?? 0,
        headers: res.headers,
        events: [],
        comments: [],
        retry: null,
        text: "",
        ended: new Promise<void>((r) => (ended = r)),
        until(match, ms = 3_000) {
          return new Promise<void>((ok, fail) => {
            const timer = setTimeout(() => fail(new Error(`no such event in ${ms} ms: ${JSON.stringify(stream.text.slice(-600))}`)), ms);
            const check = (): void => {
              if (match(stream)) {
                clearTimeout(timer);
                ok();
              } else if (done) {
                clearTimeout(timer);
                fail(new Error(`the stream ended first: ${JSON.stringify(stream.text.slice(-600))}`));
              } else waiters.push(check);
            };
            check();
          });
        },
        pause: () => res.pause(),
        resume: () => res.resume(),
        close: () => req.destroy(),
      };
      res.setEncoding("utf8");
      res.on("data", (chunk: string) => {
        stream.text += chunk;
        buffer += chunk;
        let at: number;
        while ((at = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, at);
          buffer = buffer.slice(at + 2);
          const fields: Record<string, string> = {};
          for (const row of block.split("\n")) {
            if (row.startsWith(":")) stream.comments.push(row.slice(1).trim());
            else {
              const colon = row.indexOf(":");
              fields[row.slice(0, colon)] = row.slice(colon + 1).replace(/^ /, "");
            }
          }
          if (fields.retry !== undefined) stream.retry = Number(fields.retry);
          if (fields.data !== undefined) {
            stream.events.push({ ...(fields.id !== undefined ? { id: fields.id } : {}), event: fields.event ?? "message", data: JSON.parse(fields.data) });
          }
        }
        wake();
      });
      const finish = (): void => {
        done = true;
        wake();
        ended();
      };
      res.on("end", finish);
      res.on("close", finish);
      res.on("error", finish);
      resolve(stream);
    });
    req.on("error", reject);
    if (body !== undefined) req.write(body);
    req.end();
  });
}

const login = (h: Harness): Promise<string> => h.login();

async function signedIn(h: Harness): Promise<{ cookie: string }> {
  const cookie = await login(h);
  return { cookie };
}

const line = (value: unknown): string => `${JSON.stringify(value)}\n`;
const entry = (n: number): Record<string, unknown> => ({ cursor: `s=abc;i=${n.toString(16)}`, time: "2026-11-18T10:00:00.000000Z", unit: "agentd", ident: "agentd-wrapper", pid: 42, priority: 6, message: `line ${n}` });

interface HelperSide {
  request: HelperRequest;
  socket: Socket;
  closed: Promise<void>;
  halfClosed: boolean;
  write(value: unknown): void;
}

function holdStreams(h: Harness): HelperSide[] {
  const sides: HelperSide[] = [];
  h.helper.answer = (req) => (socket: Socket) => {
    let closed: () => void = () => {};
    const side: HelperSide = {
      request: req,
      socket,
      closed: new Promise<void>((resolve) => (closed = resolve)),
      halfClosed: false,
      write: (value) => void socket.write(line(value)),
    };
    socket.on("end", () => (side.halfClosed = true));
    socket.on("close", () => closed());
    sides.push(side);
  };
  return sides;
}

async function waitFor(check: () => boolean, ms = 3_000): Promise<void> {
  const until = Date.now() + ms;
  while (!check()) {
    if (Date.now() > until) throw new Error("timed out");
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
}

test("the route: a session, the page's own site, a streaming operation, arguments as one JSON object; only GET", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    const path = "/api/stream/journal.follow";
    assert.equal((await h.get(path)).status, 401, "no session");
    assert.equal((await h.get(path, { cookie: "abox_web=nope" })).status, 401, "a lost session");
    for (const site of ["cross-site", "same-site", "none"]) {
      const res = await h.get(path, { cookie, headers: { "sec-fetch-site": site } });
      assert.equal(res.status, 403, site);
    }
    assert.equal(OPS["journal.follow"]?.stream, true);
    for (const op of ["standby.on", "journal.read", "doctor.report", "format.disk", "constructor", "__proto__"]) {
      assert.equal((await h.get(`/api/stream/${op}`, { cookie })).status, 404, op);
    }
    const bad: Array<[string, number]> = [
      [`${path}?args=${encodeURIComponent("{nope")}`, 400],
      [`${path}?args=${encodeURIComponent("[1]")}`, 400],
      [`${path}?args=${encodeURIComponent("null")}`, 400],
      [`${path}?args=${encodeURIComponent(JSON.stringify({ units: ["agentd"], pad: "x".repeat(4 * 1024) }))}`, 400],
    ];
    for (const [target, status] of bad) assert.equal((await h.get(target, { cookie })).status, status, target.slice(0, 80));
    const long = await h.get(path, { cookie, headers: { "last-event-id": "x".repeat(2_000) } });
    assert.equal(long.status, 400, "a Last-Event-ID longer than any cursor");
    for (const method of ["HEAD", "PUT", "DELETE"]) assert.equal((await h.send(method, path, { cookie })).status, 405, method);
    assert.equal((await h.post(path, {}, { cookie })).status, 405, "POST");
    assert.equal((await h.post("/api/ops/journal.follow", {}, { cookie })).status, 404);
    assert.deepEqual(h.helper.requests, [], "nothing refused reached the helper");
  }));

test("a stream: the helper's request, its events with their cursors, the beats as comments, then the end", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    const sides = holdStreams(h);
    const args = { units: ["agentd", "web"], after: "s=abc;i=1" };
    const s = await open(h, `/api/stream/journal.follow?args=${encodeURIComponent(JSON.stringify(args))}`, { cookie, headers: { "sec-fetch-site": "same-origin" } });
    assert.equal(s.status, 200);
    assert.equal(s.headers["content-type"], "text/event-stream; charset=utf-8");
    assert.equal(s.headers["cache-control"], "no-store");
    assert.equal(s.headers["x-content-type-options"], "nosniff");
    assert.equal(s.headers["x-frame-options"], "DENY");
    assert.ok(s.headers["content-security-policy"]);
    assert.equal(s.headers["content-length"], undefined);
    await s.until((x) => x.retry !== null);
    assert.equal(s.retry, 3000);
    assert.ok(s.text.startsWith("retry: 3000\n\n"), "the retry comes first");
    await waitFor(() => sides.length === 1);
    const side = sides[0] as HelperSide;
    const req = side.request;
    assert.match(req.id, /^[0-9a-f]{16}$/);
    assert.deepEqual({ ...req, id: "" }, { v: 1, id: "", op: "journal.follow", args, actor: { session: req.actor.session, login_at: new Date(h.clock.now).toISOString() } });
    assert.match(req.actor.session, /^[0-9a-f]{8}$/);
    side.write({ id: req.id, event: { entry: entry(2) } });
    side.write({ id: req.id, beat: true });
    side.write({ id: req.id, event: { gap: true } });
    side.write({ id: req.id, event: { entry: entry(3) } });
    await s.until((x) => x.events.length === 3);
    assert.deepEqual(s.events, [
      { id: "s=abc;i=2", event: "entry", data: entry(2) },
      { event: "gap", data: true },
      { id: "s=abc;i=3", event: "entry", data: entry(3) },
    ]);
    assert.deepEqual(s.comments, ["beat"]);
    assert.equal(side.halfClosed, false, "the web server never half-closes its side while it streams");
    side.socket.end(line({ id: req.id, ok: true, result: { end: "timeout" } }));
    await s.ended;
    assert.deepEqual(s.events.at(-1), { event: "end", data: { reason: "timeout" } });
    assert.ok(!JSON.stringify(h.logs).includes("s=abc;i=1"), "no argument is logged");
    assert.ok(h.logs.some((e) => e.msg === "stream" && e.op === "journal.follow" && e.id === req.id));
  }));

test("Last-Event-ID (the browser's reconnection) replaces the arguments' after", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    const sides = holdStreams(h);
    const args = encodeURIComponent(JSON.stringify({ units: ["opencode"], after: "s=abc;i=1" }));
    const s = await open(h, `/api/stream/journal.follow?args=${args}`, { cookie, headers: { "last-event-id": "s=abc;i=9" } });
    await waitFor(() => sides.length === 1);
    assert.deepEqual(sides[0]?.request.args, { units: ["opencode"], after: "s=abc;i=9" });
    const t = await open(h, "/api/stream/journal.follow", { cookie });
    await waitFor(() => sides.length === 2);
    assert.deepEqual(sides[1]?.request.args, {}, "no arguments: an empty object");
    s.close();
    t.close();
  }));

test("the helper's refusal or failure ends the stream with an error event; so does a helper that is not there", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    h.helper.answer = (req) => ({ id: req.id, ok: false, error: { kind: "bad-cursor", detail: "the journal cannot start after that cursor" } });
    const bad = await open(h, "/api/stream/journal.follow", { cookie });
    await bad.ended;
    assert.deepEqual(bad.events, [{ event: "error", data: { kind: "bad-cursor", detail: "the journal cannot start after that cursor" } }]);
    h.helper.answer = () => "close";
    const gone = await open(h, "/api/stream/journal.follow", { cookie });
    await gone.ended;
    assert.deepEqual(gone.events, [{ event: "error", data: { kind: "failed", detail: "the admin helper ended without an answer" } }]);
  }));

test("the caps: two streams per session, four in all; past them one busy event, and the helper is not asked", () =>
  withWeb(async (h) => {
    assert.deepEqual([MAX_STREAMS, MAX_STREAMS_PER_SESSION], [4, 2]);
    const a = await login(h);
    const b = await login(h);
    const c = await login(h);
    const sides = holdStreams(h);
    const path = "/api/stream/journal.follow";
    const held = [await open(h, path, { cookie: a }), await open(h, path, { cookie: a })];
    await waitFor(() => sides.length === 2);
    const third = await open(h, path, { cookie: a });
    await third.ended;
    assert.equal(third.status, 200, "a refusal is an event of the stream");
    assert.equal(third.retry, 3000);
    assert.deepEqual(third.events.map((e) => [e.event, (e.data as { kind: string }).kind]), [["error", "busy"]]);
    held.push(await open(h, path, { cookie: b }), await open(h, path, { cookie: b }));
    await waitFor(() => sides.length === 4);
    const fifth = await open(h, path, { cookie: c });
    await fifth.ended;
    assert.deepEqual(fifth.events.map((e) => [e.event, (e.data as { kind: string }).kind]), [["error", "busy"]]);
    // a stream the page plays says "press play again"; a question's (a body stream) says "ask again"
    assert.match((fifth.events[0]?.data as { detail: string }).detail, /close one on another page and press play again$/);
    const { cookie } = await signedIn(h);
    const asked = await open(h, "/api/stream/abox.ask_stream", { cookie, headers: { "sec-fetch-site": "same-origin" }, body: { question: "q" } });
    await asked.ended;
    assert.deepEqual(asked.events, [{ event: "error", data: { kind: "busy", detail: "too many live streams: close one on another page, then ask again" } }]);
    assert.equal(sides.length, 4, "the busy streams never reached the helper");
    held[0]?.close();
    await sides[0]?.closed;
    await waitFor(() => h.logs.some((e) => e.msg === "stream ended"));
    const again = await open(h, path, { cookie: c });
    await waitFor(() => sides.length === 5);
    for (const s of [...held, again]) s.close();
  }));

test("logout ends that session's streams, and only its; an expired session ends at the next beat or event", () =>
  withWeb(async (h) => {
    const a = await login(h);
    const b = await login(h);
    const sides = holdStreams(h);
    const path = "/api/stream/journal.follow";
    const mine = await open(h, path, { cookie: a });
    const theirs = await open(h, path, { cookie: b });
    await waitFor(() => sides.length === 2);
    const sideOf = (cookie: string): HelperSide => sides.find((s) => s.request.actor.session === sessionDigest(cookie.split("=")[1] ?? "")) as HelperSide;
    const gone = sideOf(a);
    const live = sideOf(b);
    assert.notEqual(gone, live);
    assert.equal((await h.post("/api/logout", {}, { cookie: a })).status, 200);
    await mine.ended;
    assert.deepEqual(mine.events.map((e) => [e.event, (e.data as { kind: string }).kind]), [["error", "session"]]);
    await gone.closed;
    live.write({ id: live.request.id, event: { entry: entry(5) } });
    await theirs.until((x) => x.events.length === 1);
    assert.equal(theirs.events[0]?.event, "entry");

    h.clock.now += 9 * 3600_000;
    live.write({ id: live.request.id, beat: true });
    await theirs.ended;
    assert.deepEqual(theirs.events.map((e) => [e.event, (e.data as { kind: string }).kind]), [["entry", undefined], ["error", "session"]]);
    await live.closed;
  }));

test("a browser that goes closes the helper's side; stop() ends every stream", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    const sides = holdStreams(h);
    // at once, not when the helper's silence ends the stream (STREAM_QUIET_MS, 45 s)
    const closes = (side: HelperSide | undefined): (() => boolean) => {
      let gone = false;
      void side?.closed.then(() => (gone = true));
      return () => gone;
    };
    const s = await open(h, "/api/stream/journal.follow", { cookie });
    await waitFor(() => sides.length === 1);
    const first = closes(sides[0]);
    s.close();
    await waitFor(first, 2_000);
    const t = await open(h, "/api/stream/journal.follow", { cookie });
    await waitFor(() => sides.length === 2);
    const second = closes(sides[1]);
    await h.web.stop();
    await t.ended;
    await waitFor(second, 2_000);
  }));

test("backpressure: a browser that does not read holds the helper back, and nothing is lost", () =>
  withWeb(async (h) => {
    const cookie = await login(h);
    const N = 1_000;
    const big = "x".repeat(32 * 1024);
    let written = 0;
    let done: () => void = () => {};
    const finished = new Promise<void>((resolve) => (done = resolve));
    h.helper.answer = (req) => (socket: Socket) => {
      const pump = (): void => {
        while (written < N) {
          written += 1;
          const ok = socket.write(line({ id: req.id, event: { entry: { ...entry(written), message: big } } }));
          if (!ok) return void socket.once("drain", pump);
        }
        socket.end(line({ id: req.id, ok: true, result: { end: "done" } }));
        done();
      };
      socket.on("error", () => {});
      pump();
    };
    const s = await open(h, "/api/stream/journal.follow", { cookie });
    s.pause();
    await new Promise((resolve) => setTimeout(resolve, 1_500));
    assert.ok(written < N / 2, `the helper wrote ${written} of ${N} lines to a browser that read none`);
    s.resume();
    await finished;
    await s.ended;
    assert.equal(s.events.length, N + 1);
    assert.deepEqual(
      s.events.slice(0, -1).map((e) => e.id),
      Array.from({ length: N }, (_, i) => `s=abc;i=${(i + 1).toString(16)}`),
    );
    assert.deepEqual(s.events.at(-1), { event: "end", data: { reason: "done" } });
  }));

test("a stream outlives a short request timeout, which still cuts a request whose headers never end", () =>
  withWeb(
    async (h) => {
      const cookie = await login(h);
      h.helper.answer = (req) => (socket: Socket) => {
        let n = 0;
        const timer = setInterval(() => {
          n += 1;
          if (n <= 6) socket.write(line({ id: req.id, event: { entry: entry(n) } }));
          else {
            clearInterval(timer);
            socket.end(line({ id: req.id, ok: true, result: { end: "done" } }));
          }
        }, 200);
        socket.on("close", () => clearInterval(timer));
      };
      const started = performance.now(); // monotonic, as the timers are: a VM's clock may be slewed
      const s = await open(h, "/api/stream/journal.follow", { cookie });
      await s.ended;
      assert.ok(performance.now() - started >= 1_200, "held past the timeout");
      assert.deepEqual(s.events.map((e) => e.event), ["entry", "entry", "entry", "entry", "entry", "entry", "end"]);

      const cut = await new Promise<number>((resolve, reject) => {
        const at = Date.now();
        const socket = connect(h.port, "127.0.0.1", () => socket.write(`GET /healthz HTTP/1.1\r\nHost: 127.0.0.1:${h.port}\r\n`));
        socket.on("data", () => {});
        socket.on("close", () => resolve(Date.now() - at));
        socket.on("error", reject);
      });
      assert.ok(cut < 3_000, `cut after ${cut} ms`);
    },
    { requestTimeoutMs: 300 },
  ));

test("the fixture's helper (runner/dev) answers journal.read and streams journal.follow after a cursor", async (t) => {
  const dir = mkdtempSync("/tmp/abox-fa-");
  const socketPath = join(dir, "s");
  const server = startFakeAdmin(socketPath, join(dir, "PAUSED"), { journalEveryMs: 20 });
  t.after(async () => {
    await new Promise<void>((resolve) => server.close(() => resolve()));
    rmSync(dir, { recursive: true, force: true });
  });
  await new Promise((resolve) => server.once("listening", resolve));
  const actor = { session: "abcd0123", login_at: "2026-11-18T10:00:00.000Z" };
  const read = await askHelper(socketPath, { v: 1, id: "0123456789abcdef", op: "journal.read", args: { lines: 5 }, actor }, 2_000);
  assert.ok(read.ok, JSON.stringify(read));
  const snapshot = read.result as { entries: Array<{ cursor: string; unit: string }>; cursor: string };
  assert.equal(snapshot.entries.length, 5);
  assert.equal(snapshot.cursor, snapshot.entries.at(-1)?.cursor);
  const controller = new AbortController();
  const got: Array<{ entry?: { cursor: string } }> = [];
  const answer = await streamHelper(
    socketPath,
    { v: 1, id: "0123456789abcdee", op: "journal.follow", args: { after: snapshot.cursor }, actor },
    {
      signal: controller.signal,
      onEvent: (event) => {
        got.push(event as { entry?: { cursor: string } });
        if (got.length === 3) controller.abort();
      },
    },
  );
  assert.equal(answer.ok, false, "closed by its signal");
  const cursors = got.map((e) => e.entry?.cursor ?? "");
  const seq = (cursor: string): number => Number.parseInt(cursor.split("i=")[1] ?? "", 16);
  assert.deepEqual(
    cursors.map(seq),
    [1, 2, 3].map((n) => seq(snapshot.cursor) + n),
    "right after the snapshot's last line, with no gap",
  );
});

test("the fixture's helper streams abox.ask_stream: pieces that make up the answer, the answer, its end; 'error' fails after a piece", async (t) => {
  const dir = mkdtempSync("/tmp/abox-fa-");
  const socketPath = join(dir, "s");
  const server = startFakeAdmin(socketPath, join(dir, "PAUSED"));
  t.after(async () => {
    await new Promise<void>((resolve) => server.close(() => resolve()));
    rmSync(dir, { recursive: true, force: true });
  });
  await new Promise((resolve) => server.once("listening", resolve));
  const actor = { session: "abcd0123", login_at: "2026-11-18T10:00:00.000Z" };
  const ask = async (question: string) => {
    const events: Array<{ delta?: string; answer?: { text: string } }> = [];
    const answer = await streamHelper(socketPath, { v: 1, id: "0123456789abcdef", op: "abox.ask_stream", args: { question }, actor }, { onEvent: (event) => void events.push(event as never) });
    return { events, answer };
  };
  const { events, answer } = await ask("How do I add a repository?");
  assert.ok(answer.ok, JSON.stringify(answer));
  const pieces = events.filter((e) => e.delta !== undefined).map((e) => e.delta ?? "");
  assert.ok(pieces.length > 3, `pieces: ${pieces.length}`);
  assert.equal(events.at(-1)?.answer?.text, pieces.join(""));
  const failed = await ask("error");
  assert.deepEqual(failed.events, [{ delta: "Checking the provider's answer" }]);
  assert.equal(failed.answer.ok, false);
});

test("the POST route (a body stream, abox.ask_stream): JSON, the page's origin, a session, the page's own site, abox's own UI, a JSON object of at most 64 KiB", () =>
  withWeb(async (h) => {
    const { cookie } = await signedIn(h);
    const path = "/api/stream/abox.ask_stream";
    assert.equal(OPS["abox.ask_stream"]?.stream, true);
    assert.equal(OPS["abox.ask_stream"]?.body, true);
    const asked = { question: "how do I add a repository?" };
    const auth = { cookie };
    assert.equal((await h.send("POST", path, { ...auth, body: JSON.stringify(asked) })).status, 415, "no JSON content type");
    assert.equal((await h.post(path, asked, { ...auth, headers: { origin: "http://evil.example" } })).status, 403, "a foreign origin");
    assert.equal((await h.post(path, asked)).status, 401, "no session");
    assert.equal((await h.post(path, asked, { cookie, headers: { "x-abox-proof": "nope" } })).status, 401, "a cookie without its proof");
    for (const site of ["cross-site", "same-site", "none"]) {
      assert.equal((await h.post(path, asked, { ...auth, headers: { "sec-fetch-site": site } })).status, 403, site);
    }
    assert.equal((await h.post(path, asked, { ...auth, headers: { "x-abox-page": "acme" } })).status, 403, "an extension's page");
    for (const op of ["abox.ask", "standby.on", "doctor.report", "format.disk", "constructor", "__proto__"]) {
      assert.equal((await h.post(`/api/stream/${op}`, asked, auth)).status, 404, op);
    }
    assert.equal((await h.post("/api/stream/journal.follow", {}, auth)).status, 405, "a GET stream by POST");
    const got = await h.get(path, { cookie });
    assert.equal(got.status, 405, "a body stream by GET");
    assert.equal(got.headers.allow, "POST");
    for (const body of [[1], null, "q", 3]) assert.equal((await h.post(path, body, auth)).status, 400, JSON.stringify(body));
    assert.equal((await h.send("POST", path, { ...auth, headers: { "content-type": "application/json" }, body: "{nope" })).status, 400, "not JSON");
    // a browser's fetch says its body's length: past 64 KiB it is refused before it is read
    const long = JSON.stringify({ question: "x".repeat(64 * 1024) });
    const declared = { "content-length": String(Buffer.byteLength(long)) };
    assert.equal((await h.post(path, JSON.parse(long), { ...auth, headers: declared })).status, 413, "past 64 KiB");
    assert.equal((await h.post("/api/ops/abox.ask_stream", asked, auth)).status, 404, "never by POST /api/ops");
    assert.deepEqual(h.helper.requests, [], "nothing refused reached the helper");
  }));

test("a POST stream: the helper gets the body's arguments; the answer's deltas, then its answer, then the end; a refusal's hint in its error event", () =>
  withWeb(async (h) => {
    const { cookie } = await signedIn(h);
    const sides = holdStreams(h);
    const asked = { question: "how do I add a repository?", ext: true };
    const s = await open(h, "/api/stream/abox.ask_stream", { cookie, headers: { "sec-fetch-site": "same-origin" }, body: asked });
    assert.equal(s.status, 200);
    assert.match(String(s.headers["content-type"]), /^text\/event-stream/);
    await waitFor(() => sides.length === 1);
    const side = sides[0] as HelperSide;
    assert.equal(side.request.op, "abox.ask_stream");
    assert.deepEqual(side.request.args, asked);
    assert.equal(side.request.actor.session, sessionDigest(cookie.split("=")[1] as string));
    side.write({ id: side.request.id, event: { delta: "Run **abox " } });
    side.write({ id: side.request.id, beat: true });
    side.write({ id: side.request.id, event: { delta: "repos add**." } });
    const answer = { text: "Run **abox repos add**.", model: "acme/big", costUSD: 0.0123, unpriced: false, masked: 0 };
    side.write({ id: side.request.id, event: { answer } });
    side.write({ id: side.request.id, ok: true, result: { end: "done" } });
    await s.ended;
    assert.deepEqual(s.events, [
      { event: "delta", data: "Run **abox " },
      { event: "delta", data: "repos add**." },
      { event: "answer", data: answer },
      { event: "end", data: { reason: "done" } },
    ]);
    assert.deepEqual(s.comments, ["beat"]);
    h.helper.answer = (req) => ({ id: req.id, ok: false, error: { kind: "refused", detail: "no model answers questions", hint: "Choose one on the Models page" } });
    const refused = await open(h, "/api/stream/abox.ask_stream", { cookie, body: asked });
    await refused.ended;
    assert.deepEqual(refused.events, [{ event: "error", data: { kind: "refused", detail: "no model answers questions", hint: "Choose one on the Models page" } }]);
  }));

test("a POST stream's browser that goes (Stop) closes the helper's side, so the question is cancelled", () =>
  withWeb(async (h) => {
    const { cookie } = await signedIn(h);
    const sides = holdStreams(h);
    const s = await open(h, "/api/stream/abox.ask_stream", { cookie, body: { question: "q" } });
    await waitFor(() => sides.length === 1);
    const side = sides[0] as HelperSide;
    side.write({ id: side.request.id, event: { delta: "Part" } });
    await s.until((x) => x.events.length === 1);
    s.close();
    await side.closed;
  }));
