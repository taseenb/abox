// The claude-code extension's service (extensions/claude-code/src/server.ts) is agent-harness@1 on the
// Claude Agent SDK: run as the box runs it (the box's Node, its own type stripping) over a fake SDK (its
// test/start.ts gives test/claude-sdk-fake.ts, the messages one turn streams), the contract's own check passes every operation. A turn is
// one query() with the session's role and the policy (settingSources user and project, dontAsk, the managed policy as
// its managed settings), a second resumes the SDK's session; a subagent's messages make a child session; the cost is
// the latest result's; an interrupt ends a held turn `interrupted`; a policy that cannot be read runs no turn. The ask's
// tests are ask.test.ts'; the cases through agentd's client are runner/test/harness-client-claude-code.test.ts'. Idle
// (no request for the window, no turn running: the kit's idle.ts, its window shortened by ABOX_IDLE_MINUTES) it exits 0.
// Each query's Claude Code has the bounds on a call in its env.
import assert from "node:assert/strict";
import { type ChildProcess, execFile, spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { main } from "../src/server.ts";

const ROOT = join(import.meta.dirname, "..", "..", "..");
const CHECK = join(import.meta.dirname, "..", "..", "..", "contracts", "agent-harness@1", "check.ts");
const START = join(ROOT, "extensions", "claude-code", "test", "start.ts");
const FAKE = join(import.meta.dirname, "claude-sdk-fake.ts");
const POLICY = join(ROOT, "extensions", "claude-code", "config", "managed-settings.json");
const MODEL = "anthropic/claude-sonnet-5-5";

interface Service {
  socket: string;
  directory: string;
  log: string;
  child: ChildProcess;
  out: () => string;
}

async function service(t: TestContext, env: Record<string, string> = {}): Promise<Service> {
  const dir = mkdtempSync("/tmp/abox-cc-");
  const directory = mkdtempSync("/tmp/abox-cc-w-");
  const socket = join(dir, "claude-code.sock");
  const log = join(dir, "sdk.log");
  const child = spawn(process.execPath, ["--import", "tsx", START, socket, FAKE, join(dir, "claude")], {
    cwd: join(ROOT, "runner"),
    env: { PATH: process.env.PATH ?? "", HOME: dir, CLAUDE_POLICY: POLICY,
      ABOX_TREE: ROOT, HARNESS_STATE_DIR: join(dir, "state"), FAKE_SDK_LOG: log, ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let out = "";
  child.stdout?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  child.stderr?.on("data", (c: Buffer) => (out += c.toString("utf8")));
  const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGTERM");
    await exited;
    rmSync(dir, { recursive: true, force: true });
    rmSync(directory, { recursive: true, force: true });
  });
  const deadline = Date.now() + 15_000;
  while (!out.includes('"msg":"listening"')) {
    if (Date.now() > deadline || child.exitCode !== null) throw new Error(`the service did not listen: ${out}`);
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  return { socket, directory, log, child, out: () => out };
}

test("the contract's check passes against the service on the fake SDK", async (t) => {
  const s = await service(t);
  const result = await new Promise<{ code: number; out: string }>((resolve) => {
    execFile(process.execPath, [CHECK, s.socket, s.directory, MODEL], (error, stdout, stderr) =>
      resolve({ code: error ? Number(error.code ?? 1) : 0, out: stdout + stderr }));
  });
  assert.equal(result.code, 0, `${result.out}\n${s.out()}`);
  assert.match(result.out, /ok agent-harness@1: 14 operations\n/);
  // each query's Claude Code runs with the bounds on a call: a bash command's default and longest, an MCP
  // server's start and an MCP tool's call, the longest agent-harness@1's bound (10 minutes)
  const queries = readFileSync(s.log, "utf8").trim().split("\n").map((l) => JSON.parse(l) as { options?: { env?: Record<string, string> } })
    .filter((l) => l.options !== undefined);
  assert.ok(queries.length > 0);
  for (const q of queries) {
    assert.deepEqual([q.options?.env?.BASH_DEFAULT_TIMEOUT_MS, q.options?.env?.BASH_MAX_TIMEOUT_MS, q.options?.env?.MCP_TIMEOUT,
      q.options?.env?.MCP_TOOL_TIMEOUT], ["120000", "600000", "60000", "600000"]);
  }
});

test("the policy locks the settings sources: no repository or user hook, the endpoint pinned", () => {
  const policy = JSON.parse(readFileSync(POLICY, "utf8")) as Record<string, unknown>;
  assert.equal(policy.disableAllHooks, true, "user, project and local hooks stop; the SDK's own hook callbacks run");
  assert.equal(policy.allowManagedHooksOnly, true);
  assert.equal((policy.env as Record<string, string>).ANTHROPIC_BASE_URL, "https://api.anthropic.com");
  assert.equal(policy.hooks, undefined, "a hooks key in managedSettings is ignored: never rely on one");
});

/** One request on its own connection, as agentd sends it (`agent: false`). */
function call(socket: string, method: string, path: string, body?: unknown): Promise<{ status: number; json: Record<string, unknown> }> {
  const data = body === undefined ? "" : JSON.stringify(body);
  return new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, method, agent: false,
      headers: data === "" ? {} : { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) } }, (res) => {
      let text = "";
      res.on("data", (c: Buffer) => (text += c.toString("utf8")));
      res.on("end", () => resolve({ status: res.statusCode ?? 0, json: JSON.parse(text || "{}") as Record<string, unknown> }));
    });
    req.on("error", reject);
    req.end(data);
  });
}

function exitOf(child: ChildProcess): Promise<number | null> {
  if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve(child.exitCode);
  return new Promise((resolve) => child.once("exit", (code) => resolve(code)));
}

test("the service's SDK is the pinned one, whatever its environment names", async () => {
  await assert.rejects(main(["/nonexistent/s.sock"], { CLAUDE_SDK_MODULE: FAKE, CLAUDE_ROOT: import.meta.dirname }, { sdk: "/nonexistent/sdk.mjs", bin: "/n" }), /\/nonexistent\/sdk\.mjs/);
});

test("idle: no request for the window and no turn running, the service exits 0 (systemd restarts nothing)", async (t) => {
  const s = await service(t, { ABOX_IDLE_MINUTES: "0.01" });
  assert.equal(await exitOf(s.child), 0, s.out());
  assert.match(s.out(), /"msg":"idle: the service stops \(its socket starts it again\)","minutes":0\.01/);
});

test("idle: a running turn keeps the service up past the window; once it ends, the service exits 0", async (t) => {
  const s = await service(t, { ABOX_IDLE_MINUTES: "0.005", FAKE_SDK_HOLD: "1" });
  const created = await call(s.socket, "POST", "/sessions", { role: "lead", directory: s.directory, title: "t", model: MODEL });
  assert.equal(created.status, 200, JSON.stringify(created.json));
  const id = String(created.json.id);
  assert.equal((await call(s.socket, "POST", "/session/prompt", { id, text: "go", first: true })).status, 200);
  await new Promise((resolve) => setTimeout(resolve, 1500));
  assert.equal(s.child.exitCode, null, `five windows with a turn running: ${s.out()}`);
  assert.equal((await call(s.socket, "POST", "/session/interrupt", { id })).status, 200);
  assert.equal(await exitOf(s.child), 0, s.out());
  assert.match(s.out(), /"msg":"idle: the service stops/);
});
