import { describe, expect, it, vi } from "vitest";

import { api, ApiFailure, OP_BUSY_TRIES, OP_POLL_LIMIT, onUnauthorized, pollLimit } from "./api";

function reply(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  return new Response(text, { status, headers: { "Content-Type": typeof body === "string" ? "text/plain" : "application/json", ...headers } });
}
const mockFetch = (impl: (url: string, init?: RequestInit) => Response | Promise<Response>) => {
  const fn = vi.fn(async (url: string | URL | Request, init?: RequestInit) => impl(String(url), init));
  vi.stubGlobal("fetch", fn);
  return fn;
};
const failure = async (promise: Promise<unknown>): Promise<ApiFailure> => {
  try {
    await promise;
  } catch (error) {
    if (error instanceof ApiFailure) return error;
    throw error;
  }
  throw new Error("expected a failure");
};

describe("requests", () => {
  it("GETs JSON from the same origin with the cookie, never cached", async () => {
    const fetchMock = mockFetch(() => reply(200, { queue_len: 0 }));
    expect(await api.health()).toEqual({ queue_len: 0 });
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/health");
    expect(init.credentials).toBe("same-origin");
    expect(init.cache).toBe("no-store");
    expect(init.method).toBe("GET");
  });

  it("builds the query from the defined, non-empty parameters only", async () => {
    const fetchMock = mockFetch(() => reply(200, { runs: [], next: null }));
    await api.runs({ repo: "acme/api", outcome: "", thread: "acme/api#7", sort: "-cost", q: undefined, limit: 50 });
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/runs?repo=acme%2Fapi&thread=acme%2Fapi%237&sort=-cost&limit=50");
    await api.overview(30);
    expect(fetchMock.mock.calls[1]?.[0]).toBe("/api/overview?days=30");
  });

  it("encodes a run id into the path", async () => {
    const fetchMock = mockFetch(() => reply(200, { records: [], next: null }));
    await api.trail("2026-11-03T10:00:00Z/7", { session: "s1", kind: "tool" });
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/runs/2026-11-03T10%3A00%3A00Z%2F7/trail?session=s1&kind=tool");
  });

  it("POSTs JSON for the login", async () => {
    const fetchMock = mockFetch(() => reply(200, { ok: true, secret: "s".repeat(43) }));
    await api.login("g".repeat(43));
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/login");
    expect(init.method).toBe("POST");
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
    expect(init.body).toBe(JSON.stringify({ grant: "g".repeat(43) }));
  });
});

describe("failures", () => {
  it("tells the session gate about a 401 on a data request", async () => {
    mockFetch(() => reply(401, { error: "login required" }));
    const listener = vi.fn();
    const off = onUnauthorized(listener);
    const error = await failure(api.runs({}));
    off();
    expect(error.kind).toBe("unauthorized");
    expect(error.status).toBe(401);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("does not call a failed login an expired session", async () => {
    mockFetch(() => reply(401, { error: "login failed" }));
    const listener = vi.fn();
    const off = onUnauthorized(listener);
    const error = await failure(api.login("x".repeat(43)));
    off();
    expect(error.kind).toBe("unauthorized");
    expect(error.message).toBe("login failed");
    expect(listener).not.toHaveBeenCalled();
  });

  it("reads Retry-After on a 429", async () => {
    mockFetch(() => reply(429, { error: "too many attempts" }, { "Retry-After": "42" }));
    const error = await failure(api.login("x".repeat(43)));
    expect(error.kind).toBe("rate-limited");
    expect(error.retryAfter).toBe(42);
  });

  it("calls a network error and a gateway error with no JSON 'unreachable'", async () => {
    mockFetch(() => {
      throw new TypeError("Failed to fetch");
    });
    expect((await failure(api.health())).kind).toBe("unreachable");
    mockFetch(() => reply(502, "Bad Gateway"));
    expect((await failure(api.health())).kind).toBe("unreachable");
    mockFetch(() => reply(500, ""));
    expect((await failure(api.health())).kind).toBe("unreachable");
  });

  it("keeps the server's own message for an error it sent", async () => {
    mockFetch(() => reply(400, { error: "bad parameter: days" }));
    const error = await failure(api.overview(1000));
    expect(error.kind).toBe("http");
    expect(error.status).toBe(400);
    expect(error.message).toBe("bad parameter: days");
    mockFetch(() => reply(404, { error: "no such run" }));
    expect((await failure(api.run("nope"))).status).toBe(404);
  });

  it("refuses a 200 that is not JSON", async () => {
    mockFetch(() => reply(200, "<html>surprise</html>"));
    expect((await failure(api.health())).kind).toBe("http");
  });
});

describe("operations", () => {
  const SESSION = { authenticated: true, expires_at: "2026-11-10T20:00:00Z", login_at: "2026-11-10T12:00:00Z", fresh_until: "2026-11-10T12:10:00Z" };
  function opServer(post: (init: RequestInit) => Response, poll?: () => Response) {
    return mockFetch((url, init) => {
      if (url === "/api/session") return reply(200, SESSION);
      if (url.startsWith("/api/ops/") && init?.method === "POST") return post(init);
      if (url.startsWith("/api/ops/") && poll !== undefined) return poll();
      return reply(404, { error: "not found" });
    });
  }
  const sent = (fetchMock: ReturnType<typeof mockFetch>) =>
    fetchMock.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${String(url)}`);

  it("POSTs the arguments", async () => {
    const posted: RequestInit[] = [];
    const fetchMock = opServer((init) => {
      posted.push(init);
      return reply(200, { id: "a".repeat(16), ok: true, result: { verb: "stop", paused: false } });
    });
    expect(await api.op("stop", { run: "20261110120000000-0a1b2c3d" })).toEqual({ verb: "stop", paused: false });
    expect(await api.op("standby.on")).toEqual({ verb: "stop", paused: false });
    expect(posted.map((init) => init.body)).toEqual([JSON.stringify({ run: "20261110120000000-0a1b2c3d" }), "{}"]);
    expect((posted[0]?.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
    expect(sent(fetchMock)).toEqual([
      "POST /api/ops/stop",
      "POST /api/ops/standby.on",
    ]);
  });

  it("asks a 202's answer every poll until it is done", async () => {
    let polls = 0;
    const fetchMock = opServer(
      () => reply(202, { id: "b".repeat(16), state: "running" }),
      () => {
        polls += 1;
        return polls < 3 ? reply(200, { id: "b".repeat(16), state: "running" }) : reply(200, { id: "b".repeat(16), state: "done", status: 200, answer: { ok: true, result: { paused: true } } });
      },
    );
    await api.session();
    expect(await api.op("standby.on", {}, { pollMs: 1 })).toEqual({ paused: true });
    expect(sent(fetchMock).filter((line) => line.startsWith("GET /api/ops/"))).toEqual(Array(3).fill(`GET /api/ops/${"b".repeat(16)}`));
  });

  it("polls for as long as the 202 says the operation may run, at least a minute", async () => {
    expect(pollLimit(undefined)).toBe(OP_POLL_LIMIT);
    expect(pollLimit(10)).toBe(OP_POLL_LIMIT);
    expect(pollLimit(660)).toBe(675);
    let polls = 0;
    opServer(
      () => reply(202, { id: "e".repeat(16), state: "running", timeout_s: 100 }),
      () => {
        polls += 1;
        return reply(200, { id: "e".repeat(16), state: "running" });
      },
    );
    await api.session();
    const error = await failure(api.op("provider.test", {}, { pollMs: 0 }));
    expect(error.message).toMatch(/did not answer in time/);
    expect(polls).toBe(115);
  });

  it("asks again while the box has too many operations in flight (the cap refuses before starting), then gives up", async () => {
    let busy = 2;
    const fetchMock = opServer(() => (busy-- > 0 ? reply(429, { error: "too many operations in flight; try again shortly" }) : reply(200, { id: "f".repeat(16), ok: true, result: { listed: true } })));
    await api.session();
    expect(await api.op("ext.list", {}, { pollMs: 0 })).toEqual({ listed: true });
    expect(sent(fetchMock).filter((line) => line.startsWith("POST /api/ops/ext.list"))).toHaveLength(3);
    busy = Number.POSITIVE_INFINITY;
    const error = await failure(api.op("ext.list", {}, { pollMs: 0 }));
    expect(error.status).toBe(429);
    expect(error.message).toMatch(/in flight/);
    expect(sent(fetchMock).filter((line) => line.startsWith("POST /api/ops/ext.list"))).toHaveLength(3 + OP_BUSY_TRIES);
  });

  it("turns a polled refusal into a failure with the server's words", async () => {
    opServer(
      () => reply(202, { id: "c".repeat(16), state: "running" }),
      () => reply(200, { id: "c".repeat(16), state: "done", status: 409, answer: { error: "another change is in progress", kind: "conflict" } }),
    );
    await api.session();
    const error = await failure(api.op("standby.on", {}, { pollMs: 1 }));
    expect(error.kind).toBe("http");
    expect(error.status).toBe(409);
    expect(error.message).toBe("another change is in progress");
  });

  it("keeps a stale plan's conflict: the plan as it is now and its digest", async () => {
    const plan = { source: "/home/admin/.abox/config.json", valid: true, diff: ["+  x"] };
    opServer(() => reply(409, { id: "d".repeat(16), error: "the configuration changed since its plan. Plan it again", kind: "conflict", plan, digest: "f".repeat(64) }));
    await api.session();
    const error = await failure(api.op("limits.set", { values: { max_fix_loops: 3 }, step: "apply", digest: "0".repeat(64) }));
    expect(error.status).toBe(409);
    expect(error.message).toMatch(/Plan it again/);
    expect(error.stale).toEqual({ plan, digest: "f".repeat(64) });
  });

  it("calls a stale login's refusal 'fresh-login', with its detail", async () => {
    opServer(() => reply(403, { error: "fresh_login", detail: "this needs a login of the last 10 minutes. Run abox web to open a fresh link" }));
    await api.session();
    const error = await failure(api.op("test.sensitive"));
    expect(error.kind).toBe("fresh-login");
    expect(error.status).toBe(403);
    expect(error.message).toMatch(/last 10 minutes/);
  });

  it("keeps a refusal's words and status, and the operation's outcome", async () => {
    opServer(() => reply(403, { id: "d".repeat(16), error: "20261110120000000-0a1b2c3d is not in flight. Run abox history to list the ended runs", kind: "refused" }));
    await api.session();
    const error = await failure(api.op("stop", { run: "20261110120000000-0a1b2c3d" }));
    expect(error.kind).toBe("http");
    expect(error.status).toBe(403);
    expect(error.message).toMatch(/is not in flight/);
    expect(error.outcome).toBe("refused");
    opServer(
      () => reply(202, { id: "c".repeat(16), state: "running" }),
      () => reply(200, { id: "c".repeat(16), state: "done", status: 502, answer: { error: "the model did not answer: overloaded", kind: "failed" } }),
    );
    const failed = await failure(api.op("abox.ask", { question: "q" }, { pollMs: 1 }));
    expect([failed.status, failed.outcome, failed.hint]).toEqual([502, "failed", undefined]);
    // a refusal's next step comes with it, from the answer or from the poll
    opServer(() => reply(403, { id: "e".repeat(16), error: "no model is set", kind: "refused", hint: "Choose a model." }));
    expect((await failure(api.op("abox.ask", { question: "q" }))).hint).toBe("Choose a model.");
    opServer(
      () => reply(202, { id: "f".repeat(16), state: "running" }),
      () => reply(200, { id: "f".repeat(16), state: "done", status: 403, answer: { error: "no model is set", kind: "refused", hint: "Choose a model." } }),
    );
    expect((await failure(api.op("abox.ask", { question: "q" }, { pollMs: 1 }))).hint).toBe("Choose a model.");
    // an apply that failed only in extensions names them (the core applied the configuration)
    opServer(
      () => reply(202, { id: "1".repeat(16), state: "running" }),
      () => reply(200, { id: "1".repeat(16), state: "done", status: 502, answer: { error: "extension hello: down", kind: "failed", extensions_failed: ["hello"] } }),
    );
    expect((await failure(api.op("config.apply", {}, { pollMs: 1 }))).extensionsFailed).toEqual(["hello"]);
  });
});

describe("body streams", () => {
  const SESSION = { authenticated: true, expires_at: "2026-11-10T20:00:00Z", login_at: "2026-11-10T12:00:00Z", fresh_until: "2026-11-10T12:10:00Z" };
  const events = (...list: [string, unknown][]): Response =>
    new Response(`retry: 3000\n\n${list.map(([name, data]) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`).join("")}`, {
      status: 200,
      headers: { "Content-Type": "text/event-stream; charset=utf-8" },
    });
  function streamServer(post: (init: RequestInit) => Response | Promise<Response>) {
    return mockFetch((url, init) => {
      if (url === "/api/session") return reply(200, SESSION);
      if (url.startsWith("/api/stream/") && init?.method === "POST") return post(init);
      return reply(404, { error: "not found" });
    });
  }
  const collect = () => {
    const seen: [string, unknown][] = [];
    return { seen, onEvent: (name: string, data: unknown) => void seen.push([name, data]) };
  };

  it("POSTs the arguments as JSON, hands each event over, and ends at the end", async () => {
    let posted: RequestInit | undefined;
    const fetchMock = streamServer((init) => {
      posted = init;
      return events(["delta", "Run "], ["delta", "it."], ["answer", { text: "Run it." }], ["end", { reason: "done" }]);
    });
    await api.session();
    const { seen, onEvent } = collect();
    await api.stream("abox.ask_stream", { question: "q" }, { onEvent });
    expect(seen).toEqual([
      ["delta", "Run "],
      ["delta", "it."],
      ["answer", { text: "Run it." }],
    ]);
    expect(fetchMock.mock.calls.at(-1)?.[0]).toBe("/api/stream/abox.ask_stream");
    expect(posted?.body).toBe(JSON.stringify({ question: "q" }));
    expect(posted?.headers).toMatchObject({ Accept: "text/event-stream", "Content-Type": "application/json" });
    expect([posted?.credentials, posted?.cache]).toEqual(["same-origin", "no-store"]);
  });

  it("fails an error event in the operation's words, with its outcome and next step", async () => {
    streamServer(() => events(["delta", "half"], ["error", { kind: "refused", detail: "no model is set for abox ask", hint: "Choose a model for abox ask on the Models page in Settings." }]));
    const error = await failure(api.stream("abox.ask_stream", { question: "q" }, collect()));
    expect([error.kind, error.message, error.outcome, error.hint]).toEqual(["http", "no model is set for abox ask", "refused", "Choose a model for abox ask on the Models page in Settings."]);
  });

  it("calls an ended session's error unauthorized and tells the session gate", async () => {
    streamServer(() => events(["error", { kind: "session", detail: "the session has ended: log in again" }]));
    await api.session();
    const listener = vi.fn();
    const off = onUnauthorized(listener);
    const error = await failure(api.stream("abox.ask_stream", { question: "q" }, collect()));
    off();
    expect([error.kind, error.status]).toEqual(["unauthorized", 401]);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("fails a refused request as an operation's refusal, a body that ends early, and the web service not reached", async () => {
    streamServer(() => reply(413, { error: "the body is longer than 64 KiB" }));
    const refused = await failure(api.stream("abox.ask_stream", { question: "q" }, collect()));
    expect([refused.kind, refused.status, refused.message]).toEqual(["http", 413, "the body is longer than 64 KiB"]);

    streamServer(() => events(["delta", "half"]));
    expect((await failure(api.stream("abox.ask_stream", { question: "q" }, collect()))).message).toBe("the box's answer ended early");

    streamServer(() => {
      throw new TypeError("Failed to fetch");
    });
    expect((await failure(api.stream("abox.ask_stream", { question: "q" }, collect()))).kind).toBe("unreachable");
  });

  it("fails 'cancelled' when its signal aborts, before it is sent and while it is read", async () => {
    const aborted = new AbortController();
    aborted.abort();
    const fetchMock = streamServer(() => events(["end", { reason: "done" }]));
    await api.session();
    fetchMock.mockClear();
    expect((await failure(api.stream("abox.ask_stream", { question: "q" }, { ...collect(), signal: aborted.signal }))).outcome).toBe("cancelled");
    expect(fetchMock).not.toHaveBeenCalled();

    // the body's reader fails as the browser lets the response go
    const controller = new AbortController();
    let fail: (error: unknown) => void = () => undefined;
    streamServer(
      () =>
        new Response(
          new ReadableStream<Uint8Array>({
            start(stream) {
              stream.enqueue(new TextEncoder().encode('event: delta\ndata: "half"\n\n'));
              fail = (error) => stream.error(error);
            },
          }),
          { status: 200, headers: { "Content-Type": "text/event-stream" } },
        ),
    );
    const { seen, onEvent } = collect();
    const asked = failure(api.stream("abox.ask_stream", { question: "q" }, { onEvent, signal: controller.signal }));
    await vi.waitFor(() => expect(seen).toEqual([["delta", "half"]]));
    controller.abort();
    fail(new DOMException("aborted", "AbortError"));
    const error = await asked;
    expect([error.status, error.outcome, error.message]).toEqual([409, "cancelled", "cancelled"]);
  });
});
