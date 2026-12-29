// The opencode extension's service (extensions/opencode/src/server.ts) is agent-harness@1: run as the box runs it (the
// box's Node, its own type stripping), over the e2e's fake OpenCode server (test/fake-opencode.ts: the OpenCode API the
// adapter calls, sessions, messages, permissions) and with the OpenCode stub (tests/stubs/opencode `serve`) as its
// child, the contract's own check (contracts/agent-harness@1/check.ts, run as an author runs it) passes every
// operation. The mapping is 1:1 (a session's turns are its idle time, the health's instance its server's PID); a model
// check of the whole configuration says what agentd's check said; the child ending ends the service; idle (no request
// for the window, no session it prompted at work: the kit's idle.ts) it stops the child and exits 0; it takes its
// socket's connections only once its child answers (a first use meets a ready server). An ask goes to the ask's own
// server, a second child started on the first ask (askserver.ts; askserver.test.ts: its idle stop and restart); an
// ask's agent is rendered beside the role agents; the ask itself is ask.test.ts'.
import assert from "node:assert/strict";
import { type ChildProcess, execFile, spawn } from "node:child_process";
import { ASK_INSTRUCTIONS } from "../contracts/agent-harness@1/ask.ts";
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { createServer } from "node:net";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { render } from "../main.ts";
import { askEnv, askRoot, untilAnswers } from "../src/server.ts";

import type { AgentHarness as HarnessClient } from "../contracts/agent-harness@1/types.ts";
import { inprocOpenCode } from "../src/adapter.ts";
import { loadClient, makeClient } from "../src/opencode.ts";
import { PASSWORD, startFakeServer, type FakeServer } from "./fake-opencode.ts";
import { PROJECT_TREES, resolve } from "./project-banks.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const CHECK = join(import.meta.dirname, "..", "..", "..", "contracts", "agent-harness@1", "check.ts");
const SERVER = join(ROOT, "extensions", "opencode", "src", "server.ts");
const STUB = join(ROOT, "tests", "stubs", "opencode");
const MODEL = { providerID: "deepseek", id: "deepseek-flash" };
const REF = `${MODEL.providerID}/${MODEL.id}`;

interface Service {
  socket: string;
  directory: string;
  child: ChildProcess;
  out: () => string;
  exited: Promise<number | null>;
}

/**
 * The service on a socket of its own, its child the stub's `serve` (a wrapper, as a box's is); `fail`: the child fails;
 * `wait: false`: not waited for until it listens; `env`: more of the service's environment.
 */
async function service(t: TestContext, server: Pick<FakeServer, "url">, options: { fail?: boolean; wait?: boolean; env?: Record<string, string> } = {}): Promise<Service> {
  const dir = mkdtempSync("/tmp/abox-oc-");
  const directory = mkdtempSync("/tmp/abox-oc-w-");
  const wrapper = join(dir, "wrapper");
  writeFileSync(wrapper, `#!/bin/sh\nexec "${STUB}" serve\n`);
  chmodSync(wrapper, 0o755);
  const socket = join(dir, "opencode.sock");
  const child = spawn(process.execPath, [SERVER, socket], {
    env: {
      PATH: process.env.PATH ?? "",
      // OpenCode's client: the runner's copy (test/isolate-host.ts), the box's pin otherwise
      OPENCODE_CLIENT_MODULE: process.env.OPENCODE_CLIENT_MODULE ?? "",
      ABOX_HARNESS_URL: server.url,
      // the ask's own server (askserver.ts): its child is the same wrapper, reached here
      ABOX_ASK_URL: server.url,
      OPENCODE_SERVER_PASSWORD: PASSWORD,
      OPENCODE_SERVER_COMMAND: wrapper,
      // the service's data folder (an ask's private folders go beside the database)
      OPENCODE_DB: join(dir, "opencode.db"),
      ...(options.fail ? { OPENCODE_STUB_FAIL: "1" } : {}),
      ...options.env,
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  const exited = new Promise<number | null>((resolve) => child.once("exit", (code) => resolve(code)));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
    rmSync(directory, { recursive: true, force: true });
  });
  if (!options.fail && options.wait !== false) {
    const deadline = Date.now() + 10_000;
    while (!out.includes('"msg":"listening"')) {
      if (Date.now() > deadline || child.exitCode !== null) throw new Error(`the service did not listen: ${out}`);
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  }
  return { socket, directory, child, out: () => out, exited };
}

async function fakeOpenCode(t: TestContext, options: Parameters<typeof startFakeServer>[1] = {}): Promise<FakeServer> {
  const server = await startFakeServer(MODEL, options);
  t.after(() => server.close());
  return server;
}

function check(socket: string, directory: string, model: string): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [CHECK, socket, directory, model], { env: { PATH: process.env.PATH ?? "" }, timeout: 30_000 }, (e, out, err) =>
      resolve({ code: e ? Number((e as { code?: number }).code ?? 1) : 0, out, err }));
  });
}

test("check.ts passes the opencode extension's service, every operation asked", async (t) => {
  const s = await service(t, await fakeOpenCode(t));
  const r = await check(s.socket, s.directory, REF);
  assert.equal(r.code, 0, `${r.err}\n${s.out()}`);
  assert.equal(r.out, "ok agent-harness@1: 14 operations\n");
});


test("the child ending ends the service (systemd restarts the unit: a new instance)", async (t) => {
  const s = await service(t, await fakeOpenCode(t), { fail: true });
  assert.equal(await s.exited, 1);
  assert.match(s.out(), /"msg":"the OpenCode server ended: the service stops"/);
});

test("idle: no request for the window and no session at work, it stops the child and exits 0", async (t) => {
  const s = await service(t, await fakeOpenCode(t), { env: { ABOX_IDLE_MINUTES: "0.01" } });
  assert.equal(await s.exited, 0, s.out());
  assert.match(s.out(), /"msg":"idle: the service stops \(its socket starts it again\)","minutes":0\.01/);
  assert.doesNotMatch(s.out(), /the OpenCode server ended/, "its child stopped by the service, not taken for a crash");
});

test("busy: a session it prompted is at work until it reads idle; then dropped; one gone is dropped too", async (t) => {
  const server = await fakeOpenCode(t);
  const directory = mkdtempSync("/tmp/abox-oc-w-");
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const client = makeClient(await loadClient(), server.url, PASSWORD);
  let reads = 0;
  const get = client.session.get.bind(client.session);
  client.session.get = (arg) => {
    reads += 1;
    return get(arg);
  };
  const harness = inprocOpenCode(client, { log: () => {}, pluginWaitMs: 0 });
  const created = await harness.create({ role: "lead", directory, title: "t", model: REF });
  reads = 0;
  assert.equal(await harness.busy(), false, "created, not prompted");
  assert.equal(reads, 0, "nothing read");
  await harness.prompt({ id: created.id, text: "go", first: true });
  assert.equal(await harness.busy(), true, "the fake's lead is busy for its first read");
  assert.equal(await harness.busy(), false, "its turn ended");
  const before = reads;
  assert.equal(await harness.busy(), false);
  assert.equal(reads, before, "dropped: not read again");
  await assert.rejects(harness.prompt({ id: "ses_gone", text: "go", first: false }));
  assert.equal(await harness.busy(), false, "a session the server does not know is dropped");
});

/** A loopback port nothing listens on (yet). */
async function freePort(): Promise<number> {
  const probe = createServer();
  await new Promise<void>((resolve) => probe.listen(0, "127.0.0.1", resolve));
  const address = probe.address();
  await new Promise<void>((resolve) => probe.close(() => resolve()));
  if (!address || typeof address === "string") throw new Error("no port");
  return address.port;
}

/** The service's /health through its socket: the status code and the answer. */
function healthOf(socket: string): Promise<{ status: number; body: Record<string, unknown> }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, method: "GET", path: "/health" }, (res) => {
      let text = "";
      res.on("data", (chunk: Buffer) => (text += chunk.toString("utf8")));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: JSON.parse(text) as Record<string, unknown> }));
    });
    req.once("error", reject);
    req.end();
  });
}

async function until(done: () => boolean, what: string, withinMs = 10_000): Promise<void> {
  const deadline = Date.now() + withinMs;
  while (!done()) {
    if (Date.now() > deadline) throw new Error(`timed out: ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
}

/**
 * A clock that moves only when untilAnswers sleeps: each turn (setImmediate, after the probes' microtasks)
 * wakes the earliest sleep and sets the time to its end, so the bounds count turns, not the machine's load.
 */
function turns() {
  let at = 0;
  const due: Array<{ at: number; wake: () => void }> = [];
  const tick = (): void => {
    due.sort((a, b) => a.at - b.at);
    const next = due.shift();
    if (next === undefined) return;
    at = Math.max(at, next.at);
    next.wake();
    if (due.length > 0) setImmediate(tick);
  };
  return {
    now: () => at,
    sleep: (ms: number) => new Promise<void>((wake) => void (due.push({ at: at + ms, wake }) === 1 && setImmediate(tick))),
  };
}

test("untilAnswers: true at the first answer, false at its bound or when told to stop; a try that hangs is bounded", async () => {
  let tries = 0;
  let clock = turns();
  assert.equal(await untilAnswers(async () => { if (++tries < 4) throw new Error("fetch failed"); }, { withinMs: 2000, pollMs: 10, ...clock }), true);
  assert.equal(tries, 4, "asked again until it answered, no more");
  assert.equal(clock.now(), 30, "a poll between tries");

  tries = 0;
  clock = turns();
  assert.equal(await untilAnswers(async () => { tries++; throw new Error("fetch failed"); }, { withinMs: 200, pollMs: 20, ...clock }), false);
  assert.equal(clock.now(), 200, "gave up at its bound");
  assert.equal(tries, 10, "asked every poll");

  tries = 0;
  assert.equal(await untilAnswers(async () => { tries++; }, { withinMs: 2000, pollMs: 10, gone: () => true, ...turns() }), false);
  assert.equal(tries, 0, "told to stop: not asked");

  clock = turns();
  assert.equal(await untilAnswers(() => new Promise(() => {}), { withinMs: 150, pollMs: 10, ...clock }), false);
  assert.equal(clock.now(), 150, "a try that never settles is cut at the bound");
  // the real clock and timers too: a try that never settles ends the wait
  assert.equal(await untilAnswers(() => new Promise(() => {}), { withinMs: 50, pollMs: 10 }), false);
});

test("a first use waits for OpenCode: no socket until its server answers, then a ready health at the first request", async (t) => {
  const port = await freePort();
  const s = await service(t, { url: `http://127.0.0.1:${port}` }, { wait: false });
  await new Promise((resolve) => setTimeout(resolve, 500));
  assert.doesNotMatch(s.out(), /"msg":"listening"/, `it took its socket before its server answered: ${s.out()}`);
  assert.equal(existsSync(s.socket), false);
  assert.equal(s.child.exitCode, null, "it waits, it does not give up");
  const server = await startFakeServer(MODEL, { port });
  t.after(() => server.close());
  await until(() => s.out().includes('"msg":"listening"'), `listening: ${s.out()}`);
  assert.match(s.out(), /"msg":"listening".*"readyMs":\d+/);
  const health = await healthOf(s.socket);
  assert.equal(health.status, 200, JSON.stringify(health.body));
  assert.equal(health.body.ready, true);
});

test("the child ending while the service waits for it ends the service", async (t) => {
  const s = await service(t, { url: `http://127.0.0.1:${await freePort()}` }, { fail: true });
  assert.equal(await s.exited, 1);
  assert.match(s.out(), /"msg":"the OpenCode server ended: the service stops"/);
  assert.doesNotMatch(s.out(), /"msg":"listening"/);
});

test("SIGTERM stops the child, then the service, cleanly", async (t) => {
  const s = await service(t, await fakeOpenCode(t));
  s.child.kill("SIGTERM");
  assert.equal(await s.exited, 0);
  assert.match(s.out(), /"msg":"stopping"/);
});


/** The service's POST of `path` through its socket: the status code and the answer. */
function postOf(socket: string, path: string, body: Record<string, unknown>): Promise<{ status: number; body: Record<string, unknown> }> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, method: "POST", path, headers: { "content-type": "application/json" } }, (res) => {
      let text = "";
      res.on("data", (chunk: Buffer) => (text += chunk.toString("utf8")));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: JSON.parse(text) as Record<string, unknown> }));
    });
    req.once("error", reject);
    req.end(JSON.stringify(body));
  });
}

/** The service's `ask_stream` through its socket: each server-sent event, its name and its data. */
function streamOf(socket: string, body: Record<string, unknown>): Promise<Array<{ event: string; data: Record<string, unknown> }>> {
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, method: "POST", path: "/ask/stream", headers: { "content-type": "application/json" } }, (res) => {
      let text = "";
      res.on("data", (chunk: Buffer) => (text += chunk.toString("utf8")));
      res.on("end", () => resolve(text.split("\n\n").filter((block) => block !== "").map((block) => {
        const event = /^event: (.*)$/m.exec(block)?.[1] ?? "";
        return { event, data: JSON.parse(/^data: (.*)$/m.exec(block)?.[1] ?? "{}") as Record<string, unknown> };
      })));
    });
    req.once("error", reject);
    req.end(JSON.stringify(body));
  });
}

const alive = (pid: number): boolean => {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
};

// an ask goes to the ask's own server, a second child started on the first ask and reused; the shared
// server is never asked; the service's stop stops it too.
test("ask: on the ask's own server, started on the first ask and reused, never the shared one; stopped with the service", async (t) => {
  const shared = await fakeOpenCode(t);
  const own = await fakeOpenCode(t);
  const s = await service(t, shared, { env: { ABOX_ASK_URL: own.url } });
  assert.doesNotMatch(s.out(), /the ask's OpenCode server started/, "not before the first ask");
  const asked = { question: "How do I add a repository?", context: "CONTEXT", model: REF };
  for (let i = 0; i < 2; i += 1) {
    const answer = await postOf(s.socket, "/ask", asked);
    assert.equal(answer.status, 200, `${JSON.stringify(answer.body)}\n${s.out()}`);
  }
  assert.equal(shared.prompts.length, 0, "the shared server is never asked");
  assert.deepEqual(own.prompts.map((p) => [p.agent, String(p.text).startsWith(ASK_INSTRUCTIONS)]), [["ask", true], ["ask", true]]);
  const starts = [...s.out().matchAll(/"msg":"the ask's OpenCode server started","pid":(\d+)/g)];
  assert.equal(starts.length, 1, "started once, then reused");
  const pid = Number(starts[0]![1]);
  assert.ok(alive(pid));
  s.child.kill("SIGTERM");
  assert.equal(await s.exited, 0);
  assert.equal(alive(pid), false, "stopped with the service");
  assert.doesNotMatch(s.out(), /the OpenCode server ended: the service stops/);
});

// the stream's text comes from the ask's server's events as the model writes it (the fake's first words at
// the turn's start, which its messages hold only at the end); the final text's rest follows.
test("ask_stream: the text as the ask's server's events bring it, then the final text's rest", async (t) => {
  const shared = await fakeOpenCode(t);
  const requested: string[] = [];
  const own = await fakeOpenCode(t, { events: true, requested });
  const s = await service(t, shared, { env: { ABOX_ASK_URL: own.url } });
  const events = await streamOf(s.socket, { question: "How do I add a repository?", context: "CONTEXT", model: REF });
  assert.deepEqual(events[0], { event: "delta", data: { text: "Implemented " } }, s.out());
  assert.equal(events.filter((e) => e.event === "delta").map((e) => e.data.text).join(""), "Implemented feature.txt and ran the tests.");
  assert.equal(events.at(-1)?.event, "answer");
  assert.ok(requested.includes("/api/event"), "the feed was opened");
});

// The ask's server's environment: the service's (the unit's credentials folder too: the wrapper reads the keys and the
// password there), its own port, configuration folder and database, and no ~/.claude/CLAUDE.md.
test("askEnv: the service's environment with the ask's port, folder, database and no Claude Code instructions", () => {
  const env = { HOME: "/home/a", CREDENTIALS_DIRECTORY: "/run/credentials/abox-opencode.service", OPENCODE_CONFIG_DIR: "/etc/abox/opencode",
    OPENCODE_DB: "/home/a/.local/share/abox/opencode/opencode.db", OPENCODE_DISABLE_PROJECT_CONFIG: "1", ABOX_HARNESS_PORT: "49380" };
  assert.deepEqual(askEnv(env), { ...env, ABOX_HARNESS_PORT: "49385", OPENCODE_CONFIG_DIR: "/etc/abox/opencode/ask",
    OPENCODE_DB: "/home/a/.local/share/abox/opencode/ask.db", OPENCODE_DISABLE_CLAUDE_CODE: "1" });
  assert.equal(env.OPENCODE_CONFIG_DIR, "/etc/abox/opencode", "the service's own untouched");
});

test("the mapping: health's instance is the server's PID; a session's turns are its idle time, a prompt makes it busy", async (t) => {
  const server = await fakeOpenCode(t);
  const directory = mkdtempSync("/tmp/abox-oc-w-");
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const harness: HarnessClient = inprocOpenCode(makeClient(await loadClient(), server.url, PASSWORD), { log: () => {}, pluginWaitMs: 0 });
  assert.equal((await harness.health()).instance, String(process.pid));
  const created = await harness.create({ role: "lead", directory, title: "t", model: REF });
  assert.deepEqual([created.role, created.agent, created.model, created.parent, created.turns, created.outcome], ["lead", "lead", "deepseek/deepseek-flash", null, 0, null]);
  await harness.prompt({ id: created.id, text: "go", first: true });
  const busy = await harness.session({ id: created.id });
  assert.equal(busy.state, "busy");
  let done = busy;
  for (let i = 0; i < 5 && done.outcome === null; i += 1) done = await harness.session({ id: created.id });
  assert.equal(done.state, "idle");
  assert.equal(done.outcome, "succeeded");
  assert.equal(done.turns, done.idle);
  assert.ok(done.turns > 0);
  const context = (await harness.messages({ id: created.id, context: true })).messages;
  assert.equal(context.at(-1)?.kind, "assistant");
  const cost = await harness.cost({ root: created.id });
  assert.equal(cost.sessions[0]?.id, created.id);
});


// ask: a session of the `ask` agent, which the render writes beside the role agents and which denies every action.
const R = "/abox-ask-root";
const PATHS = { config_dir: `${R}/etc/abox/opencode`, admin_dir: `${R}/etc/abox/opencode-admin`, skills_dir: `${R}/home/a/.agents/skills`,
  agents_home: `${R}/home/a`, workspace: `${R}/home/a/workspace`, repo_env_dir: `${R}/etc/abox/repo-env`, proxy_env_file: `${R}/etc/abox/proxy/env`,
  provider_env_file: `${R}/etc/abox/provider-env`, session_work: `${R}/home/person/work` };

test("render: the ask's agent beside the role agents, every action denied, not a role; layer A cannot take its name", async () => {
  const out = await render({ tree: ROOT, config: "{}", paths: PATHS });
  const agent = out.files["agents/ask.md"] ?? "";
  const front = agent.slice(4, agent.indexOf("\n---\n", 3)).split("\n");
  assert.deepEqual(front.filter((l) => !l.startsWith("description: ")),
    ["mode: primary", "hidden: true", "permissions:", '  - action: "*"', '    resource: "*"', "    effect: deny"], "one rule: deny everything");
  assert.ok(out.files["agents/lead.md"] && out.files["agents/triage.md"], "the role agents stay");
  assert.equal(existsSync(join(ROOT, "config", "roles", "ask.md")), false, "not a role");
  const admin = { root: `${R}/etc/abox/opencode-admin`, plugins: [],
    entries: [{ path: "agents", kind: "dir" as const }, { path: "agents/ask.md", kind: "file" as const, content: "---\ndescription: mine\n---\nAnything.\n" }] };
  const taken = await render({ tree: ROOT, config: "{}", paths: PATHS, admin });
  assert.match(taken.problems.join("\n"), /agents\/ask\.md: the agent name ask is reserved/);
  assert.equal(taken.files["agents/ask.md"], agent, "abox's, never the admin's");
});

// Memory's OpenCode plugin opts in by repository path (optInOnly, optInPaths: the enabled repositories' trees): the
// ask's folders sit beside the harness's database, under none of them, so Memory stays off for an ask.
test("an ask's folders are under the harness's data folder, outside every path Memory opts in", async () => {
  const home = `${R}/home/a`;
  const root = askRoot({ OPENCODE_DB: `${home}/.local/share/abox/opencode/opencode.db`, HOME: home });
  assert.equal(root, `${home}/.local/share/abox/opencode/ask`);
  assert.equal(askRoot({ HOME: home }), root);
  const m = JSON.parse(readFileSync(join(ROOT, "extensions", "hindsight", "extension.json"), "utf8"));
  const decl = m.harness.opencode.plugins[0];
  const trees = [`${home}/workspace/acme__web`, `${home}/workspace/acme__api`];
  const out = await render({ tree: ROOT, config: "{}", paths: PATHS, repo_trees: trees, plugin_configs: [{ ext: "hindsight", name: decl.name,
    target: decl.config.target, trees: decl.config.trees, content: JSON.stringify(decl.config.content), options: { ports: { api: 18888 } } }] });
  const memory = JSON.parse(out.home[decl.config.target.slice(2)] ?? "{}") as { optInOnly: boolean; optInPaths: string[] };
  assert.equal(memory.optInOnly, true);
  assert.deepEqual(memory.optInPaths, trees);
  for (const path of memory.optInPaths) assert.ok(!`${root}/x`.startsWith(`${path}/`) && !path.startsWith(`${root}/`), path);
  // the projects' map (each slot's root and member folder to a bank) maps no folder of an ask's either
  const projects = await render({ tree: ROOT, config: "{}", paths: PATHS, repo_trees: trees, project_trees: PROJECT_TREES,
    plugin_configs: [{ ext: "hindsight", name: decl.name, target: decl.config.target, trees: decl.config.trees,
      folders: decl.config.folders, content: JSON.stringify(decl.config.content), options: { ports: { api: 18888 } } }] });
  const mapped = JSON.parse(projects.home[decl.config.target.slice(2)] ?? "{}") as { mapPathToBank: Record<string, string> };
  assert.equal(Object.keys(mapped.mapPathToBank).length, PROJECT_TREES.length);
  assert.equal(resolve(mapped.mapPathToBank, `${root}/x`), undefined);
});

test("models: the abox slot is checked beside default and small (a ref the server cannot run is a problem of role abox)", async (t) => {
  const server = await fakeOpenCode(t);
  const harness: HarnessClient = inprocOpenCode(makeClient(await loadClient(), server.url, PASSWORD), { log: () => {}, pluginWaitMs: 0 });
  const roles = { default: REF, lead: REF, builder: REF, reviewer: REF, triage: REF };
  assert.deepEqual((await harness.models({ roles: { ...roles, abox: REF } })).problems, []);
  const bad = (await harness.models({ roles: { ...roles, abox: "deepseek/nope" } })).problems;
  assert.deepEqual(bad.map((p) => [p.role, p.ref, p.detail]), [["abox", "deepseek/nope", "deepseek/nope is not enabled on the server"]]);
  assert.deepEqual((await harness.models({ roles: { ...roles, abox: "bad" } })).problems.map((p) => p.role), ["abox"]);
});

test("models: a role's model must be on the server and each named variant one that its model has", async (t) => {
  const requested: string[] = [];
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { variants: ["max"], requested });
  t.after(() => server.close());
  const harness: HarnessClient = inprocOpenCode(makeClient(await loadClient(), server.url, PASSWORD), { log: () => {}, pluginWaitMs: 0 });
  const problems = async (roles: Record<string, string>) =>
    (await harness.models({ roles: { default: REF, triage: REF, lead: REF, builder: REF, reviewer: REF, ...roles } })).problems.map((p) => [p.role, p.ref, p.cause, p.detail]);
  assert.deepEqual(await problems({}), []);
  assert.equal(requested.includes("/api/model"), false, "one model for every role: the server's list is not read");
  const unlisted = (role: string) =>
    `model for role \`${role}\` not usable: deepseek/none is not enabled on the server (check the model id and that the credential covers it)`;
  const variant = "has no variant nope on the server (its variants: max)";
  const NOPE = `${REF}#nope`;
  assert.deepEqual(await problems({ builder: "deepseek/none", reviewer: "deepseek/none" }), [["default", REF, undefined, `${unlisted("builder")}; ${unlisted("reviewer")}`]]);
  assert.deepEqual(await problems({ default: NOPE, triage: NOPE, lead: NOPE, builder: NOPE, reviewer: NOPE }), [["default", NOPE, "variant", `model ${REF} ${variant}`]]);
  assert.deepEqual(await problems({ builder: NOPE }), [["default", REF, "variant", `model for role \`builder\` not usable: ${NOPE}: the model ${variant}`]]);
  assert.deepEqual(await problems({ small: NOPE }), [["default", REF, "variant", `the small model ${NOPE} is not usable: the model ${variant}`]]);
  assert.deepEqual(await problems({ small: `${REF}#max` }), []);
  assert.deepEqual(await problems({ small: "other/small#low" }), [], "a small model that the server does not list is not checked");
});
