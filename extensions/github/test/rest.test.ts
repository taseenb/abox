// The github extension's one HTTP layer (extensions/github/src/http/rest.ts): the headers it always sets, a redirect
// never followed, the body's cap, a timeout as no answer, and the App's retry policy (a fake sleep).
import { test } from "node:test";
import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { type Fetch, type RetryPolicy, rest } from "../src/http/rest.ts";

async function listening(server: Server): Promise<string> {
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

async function closed(server: Server): Promise<void> {
  server.closeAllConnections();
  await new Promise<void>((resolve) => server.close(() => resolve()));
}

/** A fetch that answers `answers` in turn and keeps each call's init. */
function scripted(answers: Array<() => Response>): { fetch: Fetch; calls: RequestInit[] } {
  const calls: RequestInit[] = [];
  return {
    calls,
    fetch: async (_url, init) => {
      calls.push(init);
      const next = answers[calls.length - 1];
      if (next === undefined) throw new Error("asked once too often");
      return next();
    },
  };
}

function policy(sleeps: number[], statuses = [408, 429, 500, 502, 503, 504]): RetryPolicy {
  return { retries: 2, statuses: new Set(statuses), delayMs: 1000, sleep: async (ms) => void sleeps.push(ms) };
}

test("rest sets GitHub's headers, the bearer, a JSON body, and never follows a redirect", async () => {
  const { fetch, calls } = scripted([() => new Response('{"ok":true}', { status: 201 })]);
  const answer = await rest({ url: "https://api.example/x", method: "POST", bearer: "t0k3n", body: { a: 1 }, timeoutMs: 1000 }, { fetch });
  assert.deepEqual(answer.answered && { status: answer.status, text: answer.text }, { status: 201, text: '{"ok":true}' });
  const init = calls[0]!;
  assert.equal(init.method, "POST");
  assert.equal(init.redirect, "manual");
  assert.equal(init.body, '{"a":1}');
  assert.deepEqual(init.headers, {
    Accept: "application/vnd.github+json",
    "X-GitHub-Api-Version": "2022-11-28",
    "User-Agent": "abox-github",
    Authorization: "Bearer t0k3n",
    "Content-Type": "application/json",
  });
});

test("rest's accept replaces the media type; no bearer, no body: neither header", async () => {
  const { fetch, calls } = scripted([() => new Response("diff")]);
  await rest({ url: "https://api.example/x", accept: "application/vnd.github.diff", timeoutMs: 1000 }, { fetch });
  assert.equal(calls[0]!.method, "GET");
  assert.deepEqual(calls[0]!.headers, { Accept: "application/vnd.github.diff", "X-GitHub-Api-Version": "2022-11-28", "User-Agent": "abox-github" });
});

test("rest answers a redirect as it came, the Location not asked", async () => {
  let followed = 0;
  const server = createServer((req, res) => {
    if (req.url === "/moved") {
      res.writeHead(301, { Location: "/there" }).end();
      return;
    }
    followed += 1;
    res.end("{}");
  });
  const base = await listening(server);
  try {
    const answer = await rest({ url: `${base}/moved`, bearer: "t0k3n", timeoutMs: 5000 });
    assert.equal(answer.answered && answer.status, 301);
    assert.equal(followed, 0);
  } finally {
    await closed(server);
  }
});

test("rest cuts a body over its cap: text null, the status kept", async () => {
  const { fetch } = scripted([() => new Response("x".repeat(11), { status: 200 }), () => new Response("x".repeat(10), { status: 404 })]);
  const over = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch, maxBytes: 10 });
  assert.deepEqual(over.answered && { status: over.status, text: over.text }, { status: 200, text: null });
  const at = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch, maxBytes: 10 });
  assert.deepEqual(at.answered && { status: at.status, text: at.text }, { status: 404, text: "x".repeat(10) });
});

test("rest answers a timeout as no answer (timed out), a refused connection as no answer (other)", async () => {
  const server = createServer(() => {
    // never answers
  });
  const base = await listening(server);
  try {
    const answer = await rest({ url: `${base}/slow`, timeoutMs: 100 });
    assert.equal(!answer.answered && answer.why, "timed out");
  } finally {
    await closed(server);
  }
  const refused = await rest({ url: `${base}/gone`, timeoutMs: 2000 });
  assert.equal(!refused.answered && refused.why, "other");
});

test("rest's retry policy: a 502 then a 200 answers the 200, the waits doubling", async () => {
  const sleeps: number[] = [];
  const { fetch, calls } = scripted([() => new Response("", { status: 502 }), () => new Response("", { status: 503 }), () => new Response("{}", { status: 200 })]);
  const answer = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch, retry: policy(sleeps) });
  assert.equal(answer.answered && answer.status, 200);
  assert.equal(calls.length, 3);
  assert.deepEqual(sleeps, [1000, 2000]);
});

test("rest's retry policy honours retry-after, stops after its retries, and leaves other statuses alone", async () => {
  const sleeps: number[] = [];
  const later = scripted([() => new Response("", { status: 429, headers: { "retry-after": "3" } }), () => new Response("{}")]);
  const answer = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch: later.fetch, retry: policy(sleeps) });
  assert.equal(answer.answered && answer.status, 200);
  assert.deepEqual(sleeps, [3000]);

  sleeps.length = 0;
  const down = scripted([0, 1, 2].map(() => () => new Response("", { status: 502 })));
  const last = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch: down.fetch, retry: policy(sleeps) });
  assert.equal(last.answered && last.status, 502);
  assert.equal(down.calls.length, 3);
  assert.deepEqual(sleeps, [1000, 2000]);

  sleeps.length = 0;
  const missing = scripted([() => new Response("", { status: 404 })]);
  const once = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch: missing.fetch, retry: policy(sleeps) });
  assert.equal(once.answered && once.status, 404);
  assert.deepEqual(sleeps, []);
});

test("rest's retry policy answers a 429 that names no wait at once, and waits out a short one", async () => {
  const sleeps: number[] = [];
  const plain = scripted([() => new Response("", { status: 429 })]);
  const answer = await rest({ url: "http://github", timeoutMs: 1000 }, { fetch: plain.fetch, retry: policy(sleeps) });
  assert.deepEqual([answer.answered && answer.status, sleeps], [429, []]);
  const asked = scripted([() => new Response("", { status: 429, headers: { "Retry-After": "2" } }), () => new Response("{}", { status: 200 })]);
  const again = await rest({ url: "http://github", timeoutMs: 1000 }, { fetch: asked.fetch, retry: policy(sleeps) });
  assert.deepEqual([again.answered && again.status, sleeps], [200, [2000]]);
});

test("rest's retry policy asks again after an unresolved name, not after another failure", async () => {
  const sleeps: number[] = [];
  const unresolved = (): Response => {
    throw new TypeError("fetch failed", { cause: new Error("getaddrinfo ENOTFOUND api.example") });
  };
  const name = scripted([unresolved, () => new Response("{}")]);
  const answer = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch: name.fetch, retry: policy(sleeps) });
  assert.equal(answer.answered && answer.status, 200);
  assert.deepEqual(sleeps, [1000]);

  sleeps.length = 0;
  const broken = scripted([() => {
    throw new TypeError("fetch failed", { cause: new Error("ECONNRESET") });
  }]);
  const failed = await rest({ url: "https://api.example/x", timeoutMs: 1000 }, { fetch: broken.fetch, retry: policy(sleeps) });
  assert.equal(!failed.answered && failed.why, "other");
  assert.deepEqual(sleeps, []);
});
