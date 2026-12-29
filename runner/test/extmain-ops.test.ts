// The github extension's ops run by abox's runner (runner/src/extmain.ts) as their own process, as the engine runs an op
// with no run: the request on stdin, one answer on stdout. A core test, because the runner's op entry is its subject; the
// extension's own op tests are extensions/github/test/ops.test.ts.
// app_convert runs with no root and no credential of the core's: it turns a code into the App's sealed key.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { test, type TestContext } from "node:test";

import { APP_KEY, TOKEN } from "../../extensions/github/src/ops/ops.ts";

const pem = generateKeyPairSync("rsa", { modulusLength: 2048 }).privateKey.export({ type: "pkcs1", format: "pem" }).toString();
const GOOD_TOKEN = "ghp_" + "a".repeat(36);
const PERMS = { metadata: "read", contents: "write", issues: "write", pull_requests: "write" };

interface Fake {
  url: string;
  asked: string[];
}

/** GitHub's API: the token's user, the App (id 42) and one installation of acme with acme/web, a manifest code `c0de`. */
const DOWN_TOKEN = "ghp_" + "5".repeat(36);
const LIMITED_TOKEN = "ghp_" + "4".repeat(36);

async function fakeGitHub(t: TestContext, options: { owner?: string; perms?: Record<string, string>; rejectKey?: boolean } = {}): Promise<Fake> {
  const asked: string[] = [];
  const server = createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      const at = `${req.method} ${req.url}`;
      asked.push(at);
      const auth = String(req.headers.authorization ?? "");
      const send = (code: number, body: unknown, headers: Record<string, string> = {}): void => {
        res.writeHead(code, { "Content-Type": "application/json", ...headers });
        res.end(JSON.stringify(body));
      };
      if (at === "GET /user") {
        // GitHub's outage and its rate limit, by the token asked with
        if (auth === `Bearer ${DOWN_TOKEN}`) return send(503, { message: "Service Unavailable" });
        if (auth === `Bearer ${LIMITED_TOKEN}`) return send(403, { message: "API rate limit exceeded for user ID 1." }, { "x-ratelimit-remaining": "0" });
        return auth === `Bearer ${GOOD_TOKEN}` ? send(200, { login: "octo" }, { "X-OAuth-Scopes": "repo, workflow" }) : send(401, { message: "Bad credentials" });
      }
      if (at === "GET /app") return auth.split(".").length === 3 && options.rejectKey !== true ? send(200, { id: 42, slug: "abox-box", name: "abox-box", permissions: options.perms ?? PERMS }) : send(401, {});
      if (at.startsWith("GET /app/installations")) return send(200, [{ id: 7, account: { login: "acme", type: "Organization" }, permissions: PERMS }]);
      if (at === "POST /app/installations/7/access_tokens") return send(201, { token: "ghs_" + "b".repeat(36), expires_at: "2030-01-01T00:00:00Z" });
      if (at.startsWith("GET /installation/repositories")) return send(200, { repositories: [{ full_name: "acme/web", default_branch: "main", private: false }] });
      if (at === "POST /app-manifests/c0de/conversions") {
        return send(201, { id: 42, slug: "abox-box", html_url: "https://github.com/apps/abox-box", owner: { login: options.owner ?? "acme" }, pem });
      }
      send(404, { message: "Not Found" });
    });
  });
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, asked };
}


const appKey = `app_id=42\n${pem.trim()}\n`;

const github = join(import.meta.dirname, "..", "..", "extensions", "github");
const runner = join(import.meta.dirname, "..", "src", "extmain.ts");

/** The op NAME through abox's runner, as the engine runs an op with no run: the request on stdin, one answer on stdout. */
function runOp(name: string, request: unknown, env: NodeJS.ProcessEnv): Promise<{ status: number | null; stdout: string; stderr: string }> {
  return new Promise((resolve) => {
    // spawned, not spawnSync: the fake answers from this process's event loop
    const p = spawn(process.execPath, [runner, "op", name, join(github, "main.ts")], { env, stdio: ["pipe", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    p.stdout.on("data", (d: Buffer) => (stdout += d));
    p.stderr.on("data", (d: Buffer) => (stderr += d));
    p.on("close", (status) => resolve({ status, stdout, stderr }));
    p.stdin.end(JSON.stringify(request));
  });
}

test("every op is the entry's export: no run, no ops/ folder, main.ts's ops src/ops/ops.ts' table, one per declared op", async () => {
  const manifest = JSON.parse(readFileSync(join(github, "extension.json"), "utf8")) as { ops: Record<string, { run?: unknown }> };
  for (const [name, op] of Object.entries(manifest.ops)) {
    assert.equal(op.run, undefined, name);
  }
  assert.equal(existsSync(join(github, "ops")), false);
  const entry = (await import(join(github, "main.ts"))) as { ops: Record<string, unknown> };
  assert.deepEqual(Object.keys(entry.ops).sort(), Object.keys(manifest.ops).sort());
  const { ops } = await import(join(github, "src", "ops", "ops.ts"));
  assert.deepEqual(Object.keys(ops).sort(), Object.keys(manifest.ops).sort());
  // the entry exports the table itself: no list of names by hand to keep in step
  assert.equal(entry.ops, ops);
  // status with nothing sealed asks GitHub nothing
  const run = await runOp("status", { args: {}, options: { auth: "app" }, box: {} }, { PATH: process.env.PATH });
  assert.equal(run.status, 0, run.stderr);
  assert.deepEqual(JSON.parse(run.stdout), { result: { mode: "app", sealed: { [TOKEN]: false, [APP_KEY]: false }, login: null,
    permissions: { required: PERMS, optional: { workflows: "write" } } } });
});

test("app_convert as its own process, no root and no core credential: the answer seals the App's key", async (t) => {
  const gh = await fakeGitHub(t);
  const env: NodeJS.ProcessEnv = { PATH: process.env.PATH, ABOX_GITHUB_API: gh.url };
  const run = await runOp("app_convert", { args: { code: "c0de", kept: { owner: "acme" } }, options: { auth: "token" }, box: {} }, env);
  assert.equal(run.status, 0, run.stderr);
  const answer = JSON.parse(run.stdout) as { seal: Record<string, string>; set: Record<string, string>; result: Record<string, unknown> };
  assert.deepEqual(Object.keys(answer).sort(), ["result", "seal", "set"]);
  assert.equal(answer.seal[APP_KEY], appKey);
  assert.deepEqual(answer.set, { auth: "app" });
  assert.deepEqual(gh.asked, ["POST /app-manifests/c0de/conversions"]);
});
