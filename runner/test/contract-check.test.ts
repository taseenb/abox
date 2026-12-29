// Each contract's conformance check (contracts/NAME/check.ts), run as an author runs it (node check.ts SOCKET, memory@1's
// node check.ts URL): it passes its fake, and fails a provider that answers the wrong shape or the wrong status, naming
// the operation.
import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { type ServerResponse, createServer, request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";

const REGISTRY = join(import.meta.dirname, "..", "..", "contracts", "memory@1");
const CHECK = join(REGISTRY, "check.ts");
const FAKE = join(REGISTRY, "fake.ts");
// the child's own environment: no tsx loader, nothing of the host's abox
const ENV = { PATH: process.env.PATH ?? "", HOME: process.env.HOME ?? "" };

/** A short folder for sockets (macOS allows 104 bytes a socket path), removed after the test. */
function socketIn(t: TestContext): string {
  const dir = mkdtempSync("/tmp/abox-cc-");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return join(dir, "memory-1.sock");
}

function check(...args: string[]): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [CHECK, ...args], { env: ENV, timeout: 20_000 }, (e, out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
  });
}

/** A provider that answers with answer, on socket, else on a free port of the loopback; its address (the socket, the URL). */
async function serve(t: TestContext, socket: string | null, answer: (url: string, res: ServerResponse, body: string) => void): Promise<string> {
  const server = createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => (body += String(chunk)));
    req.on("end", () => answer(req.url ?? "", res, body));
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    if (socket) server.listen(socket, resolve);
    else server.listen(0, "127.0.0.1", resolve);
  });
  const at = server.address();
  return typeof at === "object" && at ? `http://127.0.0.1:${at.port}` : socket ?? "";
}

const json = (res: ServerResponse, status: number, body: unknown) => {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(body));
};

/** `node FAKE AT` (a socket, memory@1's a port), listening within 5 s, killed after the test; where it listens. */
async function startFake(t: TestContext, fakeFile: string, at: string): Promise<string> {
  const fake = spawn(process.execPath, [fakeFile, at], { env: ENV, stdio: ["ignore", "pipe", "pipe"] });
  t.after(() => void fake.kill("SIGKILL"));
  return await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("the fake did not listen within 5 s")), 5000);
    fake.stdout.on("data", (c: Buffer) => {
      const m = /listening (\S+)/.exec(c.toString());
      if (m) {
        clearTimeout(timer);
        resolve(m[1] ?? "");
      }
    });
  });
}

test("check.ts passes memory@1's fake, over its URL", async (t) => {
  const url = await startFake(t, FAKE, "0");
  assert.match(url, /^http:\/\/127\.0\.0\.1:[1-9][0-9]*$/);
  const r = await check(url);
  assert.equal(r.code, 0, r.err);
  assert.equal(r.out, "ok memory@1: 5 operations\n");
});

// trigger@1 and repo-host@1: every route asked, its argument in the query (a list its name repeated) or the
// body; health's answer is checked field by field.
for (const [name, operations, health, first, unhealthy] of [
  ["trigger@1", 10, { status: "ok", login: "bot" },
    "items: GET /items?wait=0&repos=acme%2Fweb&prefix=%2Fabox: the answer's items is missing, want an array",
    [[{ status: "ok" }, "the answer's login is missing, want a string"],
      [{ status: "ok", login: "bot", marks: { working: "w", review: "r", blocked: "b" } },
        "the answer's marks has no text for waiting, want one for each of working, waiting, paused, review, blocked"],
      [{ status: "ok", login: "bot", words: { thread: "*ticket*", threads: "tickets" } },
        `the answer's words.thread is "*ticket*", want 1-32 printable characters, no Markdown metacharacter`],
      // a source that pushes says true
      [{ status: "ok", login: "bot", push: "yes" }, `the answer's push is "yes", want true or none`]]],
  // any lowercase auth word: a host's own, not GitHub's two
  ["repo-host@1", 11, { status: "ok", auth: "oauth", login: "bot", author: { name: "abox", email: "a@b.c" }, unavailable: {},
    words: { change: "merge request", changes: "merge requests", short: "MR" }, protected: [".gitlab-ci.yml"] },
    "repo: GET /repos: the answer's repos is missing, want an array",
    [[{ status: "ok" }, "the answer's login is missing, want a string"],
      [{ status: "ok", auth: "OAuth", login: "bot", author: { name: "abox", email: "a@b.c" }, unavailable: {} },
        `the answer's auth is "OAuth", want one lowercase word (a-z, 0-9, -; at most 32)`],
      [{ status: "ok", auth: "pat", login: "bot", author: { name: "abox", email: "a@b.c" }, unavailable: {}, words: { change: "MR", changes: "`MRs`" } },
        `the answer's words.changes is "\`MRs\`", want 1-32 printable characters, no Markdown metacharacter`],
      [{ status: "ok", auth: "pat", login: "bot", author: { name: "abox", email: "a@b.c" }, unavailable: {}, hosts: ["github.com"] },
        "the answer's hosts is not a field of health"]]],
] as const) {
  const dir = join(REGISTRY, "..", name);
  const run = (...args: string[]) =>
    new Promise<{ code: number; out: string; err: string }>((resolve) => {
      execFile(process.execPath, [join(dir, "check.ts"), ...args], { env: ENV, timeout: 20_000 }, (e, out, err) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
    });

  test(`check.ts passes ${name}'s fake, and names the first route whose answer is not the contract's`, async (t) => {
    const socket = socketIn(t);
    await startFake(t, join(dir, "fake.ts"), socket);
    const r = await run(socket);
    assert.equal(r.code, 0, r.err);
    assert.equal(r.out, `ok ${name}: ${operations} operations\n`);
    const wrong = socketIn(t);
    await serve(t, wrong, (url, res) => json(res, 200, url === "/health" ? health : { status: "ok" }));
    const w = await run(wrong);
    assert.equal(w.code, 1);
    assert.equal(w.err, `${name} check: ${first}\n`);
    for (const [answer, why] of unhealthy) {
      const sick = socketIn(t);
      await serve(t, sick, (_url, res) => json(res, 200, answer));
      const h = await run(sick);
      assert.equal(h.err, `${name} check: health: GET /health: ${why}\n`);
    }
  });
}

// items' signals and next_ms, as a chat-style source gives them (a channel, no repository)
test("trigger@1's check.ts checks items' signals (kind, person, target, closed) and next_ms", async (t) => {
  const check = join(REGISTRY, "..", "trigger@1", "check.ts");
  const signal = { id: "1", source: "chat", thread: "C1/1", thread_short: "c1-1", kind: "command", text: "go", person: { id: "u1", name: "Al" }, reply_to: "C1/1", at: "2026-12-17T00:00:00Z", channel: "C1" };
  const asked = async (items: Record<string, unknown>) => {
    const socket = socketIn(t);
    await serve(t, socket, (url, res) => json(res, 200, url === "/health" ? { status: "ok", login: "bot", push: true } : url.startsWith("/items?") ? items : { ok: true }));
    return await new Promise<string>((resolve) => {
      execFile(process.execPath, [check, socket], { env: ENV, timeout: 20_000 }, (_e, _out, err) => resolve(err));
    });
  };
  const at = "trigger@1 check: items: GET /items?wait=0&repos=acme%2Fweb&prefix=%2Fabox: ";
  assert.equal(await asked({ items: [{ ...signal, kind: "said" }], cursor: "1" }), `${at}a signal's kind is "said", want one of command, message, opened\n`);
  assert.equal(await asked({ items: [{ ...signal, person: { id: "u1" } }], cursor: "1" }), `${at}a signal's person is {"id":"u1"}, want {id, name} (strings)\n`);
  assert.equal(await asked({ items: [{ ...signal, channel: "" }], cursor: "1" }), `${at}a signal's channel is "", want a text\n`);
  assert.equal(await asked({ items: [{ ...signal, closed: false }], cursor: "1" }), `${at}a signal's closed is false, want true or none\n`);
  assert.equal(await asked({ items: [signal], cursor: "1", next_ms: 1.5 }), `${at}the answer's next_ms is 1.5, want a whole number of milliseconds, 0 or more\n`);
  assert.doesNotMatch(await asked({ items: [signal], cursor: "1", next_ms: 30_000 }), /items:/, "a chat's signal and a floor pass items");
  assert.doesNotMatch(await asked({ items: [{ ...signal, closed: true }], cursor: "1" }), /items:/, "a closed thread's signal passes");
});

// a reply is never edited: the check asks reply once, with no `edit`, and a source posting anew passes
test("trigger@1's check.ts asks reply once, never with edit, and a source that posts each reply anew passes", async (t) => {
  const check = join(REGISTRY, "..", "trigger@1", "check.ts");
  const socket = socketIn(t);
  const replies: string[] = [];
  await serve(t, socket, (url, res, body) => {
    if (url === "/health") return json(res, 200, { status: "ok", login: "bot" });
    if (url.startsWith("/items?")) return json(res, 200, { items: [], cursor: "0" });
    if (url === "/threads/replies") return replies.push(body), json(res, 200, { id: String(replies.length) });
    if (url.startsWith("/threads/context")) return json(res, 200, { title: "", body: "", url: "", labels: [], comments: [], open: true });
    return json(res, 200, { ok: true, threads: [], closed: [] });
  });
  const err = await new Promise<string>((resolve) => {
    execFile(process.execPath, [check, socket], { env: ENV, timeout: 20_000 }, (_e, _out, out) => resolve(out));
  });
  assert.equal(err, "");
  assert.equal(replies.length, 1);
  assert.equal("edit" in JSON.parse(replies[0] ?? "{}"), false);
});

// the fake never edits: an `edit` in a reply's body is ignored like any field the operation does not name
test("trigger@1's fake: a reply with an edit field posts anew, the earlier reply untouched", async () => {
  const fake = fakeEvents();
  const first = await fake.reply({ thread: "acme/web#1", text: "🤖 **Status**\n\nworking", reply_to: "issue:1" });
  const stray = { thread: "acme/web#1", text: "in review", reply_to: "issue:1", mention: "alice", edit: first.id };
  const second = await fake.reply(stray);
  assert.notEqual(second.id, first.id);
  assert.deepEqual(fake.replies.map((r) => [r.id, r.text]), [[first.id, "🤖 **Status**\n\nworking"], [second.id, "@alice in review"]]);
});

// repo-host@1's reads for the chassis: each repository of repos, each entry of files' root, each row of checks
test("repo-host@1's check.ts checks each entry of repos, files and checks", async (t) => {
  const host = join(REGISTRY, "..", "repo-host@1");
  const fake = socketIn(t);
  await startFake(t, join(host, "fake.ts"), fake);
  for (const [path, answer, why] of [
    ["/repos", { repos: [{ slug: "a/b", default_branch: "main", can_push: true }] },
      "repo: GET /repos: the answer's repos[0] (a repository): private is missing, want a boolean"],
    ["/repo/files", { empty: false, root: [{ name: "x", type: "blob" }], files: [] },
      `repo: GET /repo/files?slug=acme%2Fweb&names=package.json: the answer's root[0] (an entry): type is "blob", want one of file, dir, symlink, submodule`],
    ["/checks", { checks: [{ name: "x", level: "error", text: "t" }] },
      `checks: GET /checks?repos=acme%2Fweb&managed=acme%2Fweb: the answer's checks[0] (a row): level is "error", want one of ok, warn, fail`],
    // revision 2: a row's about and repo, access' credential
    ["/checks", { checks: [{ name: "x", level: "ok", text: "t", about: "repo" }] },
      `checks: GET /checks?repos=acme%2Fweb&managed=acme%2Fweb: the answer's checks[0] (a row): about is "repo", want credential, access or none`],
    ["/checks", { checks: [{ name: "x", level: "ok", text: "t", about: "credential", repo: "acme/web" }] },
      `checks: GET /checks?repos=acme%2Fweb&managed=acme%2Fweb: the answer's checks[0] (a row): repo is on a row about "credential", want it only on an access row`],
    ["/repo/access", { push: { ok: true }, change: { ok: true }, login: "bot", kind: "classic" },
      "access: GET /repo/access?slug=acme%2Fweb&change=1: the answer's credential is missing, want the credential as a sentence's subject (1-64 characters, one line)"],
    // revision 3: paths' verdict, when it is there
    ["/repo/access", { push: { ok: true }, change: { ok: true }, paths: { ok: false }, login: "bot", kind: "classic", credential: "The box's token" },
      "access: GET /repo/access?slug=acme%2Fweb&paths=.ci%2Fbuild.yml: the answer's paths is not ok and has no why"],
  ] as const) {
    // the fake answers every other route
    const socket = socketIn(t);
    const server = createServer((req, res) => {
      if (new URL(req.url ?? "/", "http://host").pathname === path) {
        req.resume();
        return void req.on("end", () => json(res, 200, answer));
      }
      req.pipe(request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (upstream) => {
        res.writeHead(upstream.statusCode ?? 502, upstream.headers);
        upstream.pipe(res);
      }));
    });
    t.after(() => {
      server.closeAllConnections();
      server.close();
    });
    await new Promise<void>((resolve) => server.listen(socket, resolve));
    const r = await new Promise<{ code: number; err: string }>((resolve) => {
      execFile(process.execPath, [join(host, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, _out, err) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, err }));
    });
    assert.deepEqual(r, { code: 1, err: `repo-host@1 check: ${why}\n` }, path);
  }
});

// access' kind is any lowercase word; a host with the read never answers it 404
test("repo-host@1's check.ts takes any lowercase access kind, and fails a 404 to access on a repository the host does not hold", async (t) => {
  const host = join(REGISTRY, "..", "repo-host@1");
  const fake = socketIn(t);
  await startFake(t, join(host, "fake.ts"), fake);
  const checked = async (kind: string, unseen: [number, unknown]) => {
    const socket = socketIn(t);
    const server = createServer((req, res) => {
      const url = new URL(req.url ?? "/", "http://host");
      if (url.pathname === "/repo/access") {
        req.resume();
        return void req.on("end", () => url.searchParams.get("slug") === "acme/web"
          ? json(res, 200, { push: { ok: true }, change: { ok: true }, login: "bot", kind, credential: "The box's token" })
          : json(res, unseen[0], unseen[1]));
      }
      req.pipe(request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (upstream) => {
        res.writeHead(upstream.statusCode ?? 502, upstream.headers);
        upstream.pipe(res);
      }));
    });
    t.after(() => {
      server.closeAllConnections();
      server.close();
    });
    await new Promise<void>((resolve) => server.listen(socket, resolve));
    return new Promise<{ code: number; err: string }>((resolve) => {
      execFile(process.execPath, [join(host, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, _out, err) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, err }));
    });
  };
  const seenNot = { push: { ok: false, why: "The host cannot see it." }, login: "bot", kind: "oauth-pat", credential: "The box's token" };
  assert.deepEqual(await checked("oauth-pat", [200, seenNot]), { code: 0, err: "" }, "a host's own kind, and one of revision 2, which ignores paths");
  assert.deepEqual(await checked("oauth-pat", [403, { error: "not yours", kind: "refused" }]), { code: 0, err: "" }, "a 403 refusal passes");
  assert.deepEqual(await checked("Classic!", [200, seenNot]), { code: 1, err: "repo-host@1 check: access: GET /repo/access?slug=acme%2Fweb&change=1: " +
    "the answer's kind is \"Classic!\", want one lowercase word (a-z, 0-9, -; at most 32)\n" });
  const missing = await checked("app", [404, { error: "no such repository", kind: "refused" }]);
  assert.equal(missing.code, 1);
  assert.match(missing.err, /^repo-host@1 check: access: GET \/repo\/access\?slug=abox-check%2Fno-such-repository: 404, which access, an optional operation, keeps for a provider without it/);
});

// access is an optional operation of repo-host@1 (contract.json's optional): a provider without it (404 to
// its first question) passes, and the ok line names what it lacks; no other operation's 404 passes
test("repo-host@1's check.ts passes a provider without the optional access and names it; a 404 to another operation fails", async (t) => {
  const host = join(REGISTRY, "..", "repo-host@1");
  const fake = socketIn(t);
  await startFake(t, join(host, "fake.ts"), fake);
  const checked = async (missing: string) => {
    const socket = socketIn(t);
    const server = createServer((req, res) => {
      const url = new URL(req.url ?? "/", "http://host");
      if (url.pathname === missing) {
        req.resume();
        return void req.on("end", () => json(res, 404, { error: `no route ${missing}`, kind: "refused" }));
      }
      req.pipe(request({ socketPath: fake, method: req.method, path: req.url, headers: req.headers }, (upstream) => {
        res.writeHead(upstream.statusCode ?? 502, upstream.headers);
        upstream.pipe(res);
      }));
    });
    t.after(() => {
      server.closeAllConnections();
      server.close();
    });
    await new Promise<void>((resolve) => server.listen(socket, resolve));
    return new Promise<{ code: number; out: string; err: string }>((resolve) => {
      execFile(process.execPath, [join(host, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, out, err) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
    });
  };
  assert.deepEqual(await checked("/repo/access"), { code: 0, out: "ok repo-host@1: 10 operations, without the optional access\n", err: "" });
  const remote = await checked("/repo/remote");
  assert.equal(remote.code, 1);
  assert.match(remote.err, /^repo-host@1 check: remote: GET \/repo\/remote\?slug=acme%2Fweb: 404, want 2xx/);
});

test("check.ts names the first operation whose answer is not the contract's", async (t) => {
  // healthy, and nothing else: recall's answer has no results
  const url = await serve(t, null, (_url, res) => json(res, 200, { status: "healthy" }));
  const r = await check(url);
  assert.equal(r.code, 1);
  assert.equal(r.err, "memory@1 check: recall: POST /v1/default/banks/abox-check/memories/recall: " +
    "the answer's results is missing, want an array\n");
});

test("check.ts fails a status other than 2xx and a URL nothing serves; a socket path or no URL is a usage error", async (t) => {
  const url = await serve(t, null, (path, res) => (path === "/health" ? json(res, 503, { detail: "starting" }) : json(res, 200, {})));
  let r = await check(url);
  assert.equal(r.code, 1);
  assert.equal(r.err, `memory@1 check: health: GET /health: 503, want 2xx: {"detail":"starting"}\n`);
  // a port nothing listens on: tcpmux's (1), privileged, so no test or user service takes it, as a freed ephemeral
  // port can be taken by a parallel test on a busy box
  r = await check("http://127.0.0.1:1");
  assert.equal(r.code, 1);
  assert.match(r.err, /^memory@1 check: health: GET \/health: connect ECONNREFUSED /);
  for (const bad of [[], [socketIn(t)], ["http://127.0.0.1:8888/v1"], ["https://127.0.0.1:8888"], [url, "extra"]]) {
    r = await check(...bad);
    assert.deepEqual([r.code, r.err], [2, "usage: node check.ts URL (the provider's: http://127.0.0.1:PORT)\n"], bad.join(" "));
  }
});

// run-state@1: the core's contract. Its check passes its fake (agentd's own server: runstate.test.ts) and
// names the first answer that is not the contract's: a run's phase, a moment's kind, a cursor's type, a task's `on`
// (`budget` and `approval` beside `answers`), the `planning` phase and a plan's summary.
test("check.ts passes run-state@1's fake, and names the first answer that is not the contract's", async (t) => {
  const dir = join(REGISTRY, "..", "run-state@1");
  const run = (socket: string) =>
    new Promise<{ code: number; out: string; err: string }>((resolve) => {
      execFile(process.execPath, [join(dir, "check.ts"), socket], { env: ENV, timeout: 20_000 }, (e, out, err) =>
        resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
    });
  const socket = socketIn(t);
  await startFake(t, join(dir, "fake.ts"), socket);
  const r = await run(socket);
  assert.equal(r.code, 0, r.err);
  assert.equal(r.out, "ok run-state@1: 4 operations\n");
  const runAt = { run_id: "r1", source: "s", thread: "t", repo: "o/r", phase: "building", started_at: "2026-12-10T12:00:00.000Z" };
  const moment = { seq: 1, at: "2026-12-10T12:00:00.000Z", kind: "started", run_id: "r1", source: "s", thread: "t", repo: "o/r" };
  const taskAt = { source: "s", thread: "t", repo: "o/r", state: "working", since: "2026-12-10T12:00:00.000Z" };
  for (const [answers, why] of [
    [{ runs: { epoch: "e", runs: [{ ...runAt, phase: "testing" }] } },
      `runs: GET /runs: the answer's runs[0].phase "testing" is not one of triaging, planning, building, delivering, correcting, waiting`],
    [{ events: { epoch: "e", events: [{ ...moment, kind: "paused" }], next: 1, gap: false } },
      `events: GET /events?after=0: the answer's events[0].kind "paused" is not one of started, phase, stalled, ended, task`],
    [{ tasks: { epoch: "e", tasks: [{ ...taskAt, state: "failed" }] } },
      `tasks: GET /tasks: the answer's tasks[0].state "failed" is not one of queued, working, waiting, paused, review, blocked, cancelled`],
    [{ tasks: { epoch: "e", tasks: [{ ...taskAt, state: "waiting", on: "money" }] } },
      `tasks: GET /tasks: the answer's tasks[0].on "money" is not one of answers, budget, confirm, approval, push`],
    [{ tasks: { epoch: "e", tasks: [{ ...taskAt, state: "waiting", on: "approval", plan: { stage: "drafted", phases: 2, done: 0, total: 4 } }] } },
      `tasks: GET /tasks: the answer's tasks[0].plan.stage "drafted" is not one of planning, approval, phases, done`],
    [{ tasks: { epoch: "e", tasks: [{ ...taskAt, plan: { stage: "phases", phases: 2, done: "1", total: 4 } }] } },
      `tasks: GET /tasks: the answer's tasks[0].plan.done is "1", want a number`],
    [{ tasks: { epoch: "e", tasks: [{ ...taskAt, plan: { stage: "phases", phase: 1, phases: 2, done: 1, total: 4, gates: "step" } }] } },
      `tasks: GET /tasks: the answer's tasks[0].plan.gates "step" is not phase`],
    [{ events: { epoch: "e", events: [{ ...moment, kind: "task", state: "working" }], next: 1, gap: false } },
      `events: GET /events?after=0: the answer's events[0].from is missing, want a string`],
    [{ events: { epoch: "e", events: [], next: "1", gap: false } }, `events: GET /events?after=0: the answer's next is "1", want a number`],
    [{ health: { status: "ok" } }, "health: GET /health: the answer's epoch is missing, want a string"],
  ] as const) {
    const wrong = socketIn(t);
    const good: Record<string, unknown> = { health: { status: "ok", epoch: "e" }, runs: { epoch: "e", runs: [runAt] },
      tasks: { epoch: "e", tasks: [taskAt, { ...taskAt, thread: "t2", state: "waiting", on: "budget" },
        { ...taskAt, thread: "t3", state: "working", phase: "planning", plan: { stage: "phases", phase: 2, phases: 3, done: 4, total: 9, gates: "phase" } }] }, events: { epoch: "e", events: [moment], next: 1, gap: false } };
    await serve(t, wrong, (url, res) => {
      const op = new URL(url, "http://x").pathname.slice(1);
      json(res, 200, (answers as Record<string, unknown>)[op] ?? good[op]);
    });
    const w = await run(wrong);
    assert.equal(w.code, 1, why);
    assert.equal(w.err, `run-state@1 check: ${why}\n`);
  }
});
