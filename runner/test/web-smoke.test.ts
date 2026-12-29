import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import type { ChildProcess } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { createServer, type AddressInfo, type Server } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { proofOf } from "../src/web/auth.js";
import { mintGrant } from "../dev/mint-grant.js";
import { seed } from "../dev/seed-state.js";
import { RUNNER, spawnWebd, webdEnv } from "../dev/webd-env.js";
import { CSP } from "../src/web/http.js";
import { sleep } from "../src/util.js";

/** The real entry point `src/webd.ts` as a process on a seeded state: proves the wiring of the environment. */

const freePort = (): Promise<number> =>
  new Promise((resolve, reject) => {
    const probe = createServer();
    probe.listen(0, "127.0.0.1", () => {
      const port = (probe.address() as { port: number }).port;
      probe.close(() => resolve(port));
    });
    probe.on("error", reject);
  });

interface Box {
  root: string;
  dir: string;
  env: NodeJS.ProcessEnv;
}

async function box(port: number | string): Promise<Box> {
  const root = mkdtempSync(join(tmpdir(), "abox-smoke-"));
  const dir = join(root, "dev");
  // the real entry point counts the last 14 days by the real clock: seed at now, or the runs fall out of the window
  await seed({ dir, now: Date.now() });
  const ui = join(root, "ui");
  mkdirSync(join(ui, "assets"), { recursive: true });
  writeFileSync(join(ui, "index.html"), "<!doctype html><title>abox web</title>");
  writeFileSync(join(ui, "assets", "app-1.js"), "x");
  writeFileSync(join(root, "secret.txt"), "OUTSIDE");
  return { root, dir, env: webdEnv(dir, { port, staticDir: ui }) };
}

interface Running {
  child: ChildProcess;
  exited: Promise<{ code: number | null; signal: NodeJS.Signals | null }>;
  output(): string;
  stop(): Promise<void>;
}

/** Start `webd.ts` detached (tsx may start children: the whole group is stopped) and wait for its ready line. */
async function start(env: NodeJS.ProcessEnv, stdin?: number, onReady?: (child: ChildProcess) => void): Promise<Running> {
  const child = spawnWebd(env, { detached: true, stdio: "pipe", stdin });
  const exited = new Promise<{ code: number | null; signal: NodeJS.Signals | null }>((resolve) =>
    child.once("exit", (code, signal) => resolve({ code, signal })),
  );
  let output = "";
  let ready = false;
  child.stdout?.on("data", (chunk: Buffer) => {
    output += chunk.toString();
    if (!ready && output.includes("web listening")) {
      ready = true;
      onReady?.(child);
    }
  });
  child.stderr?.on("data", (chunk: Buffer) => (output += chunk.toString()));
  const stop = async (): Promise<void> => {
    if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined) return;
    try {
      process.kill(-child.pid, "SIGTERM");
    } catch {
    }
    const timer = setTimeout(() => {
      try {
        process.kill(-(child.pid as number), "SIGKILL");
      } catch {
      }
    }, 5000);
    await exited;
    clearTimeout(timer);
  };
  const deadline = Date.now() + 20_000;
  while (!ready) {
    if (child.exitCode !== null || child.signalCode !== null) throw new Error(`webd exited early (${child.exitCode ?? child.signalCode}): ${output}`);
    if (Date.now() > deadline) {
      await stop();
      throw new Error(`webd did not start: ${output}`);
    }
    await sleep(50);
  }
  return { child, exited, output: () => output, stop };
}

function runToExit(env: NodeJS.ProcessEnv, stdin?: number): Promise<{ code: number | null; output: string }> {
  const child = spawnWebd(env, { stdio: "pipe", stdin });
  let output = "";
  child.stdout?.on("data", (c: Buffer) => (output += c.toString()));
  child.stderr?.on("data", (c: Buffer) => (output += c.toString()));
  return new Promise((resolve) => child.once("exit", (code) => resolve({ code, output })));
}

const JSON_POST = { method: "POST", headers: { "content-type": "application/json" } } as const;

test("the real entry point serves the UI and the API with every header, refuses a foreign Host, and logs in once", async () => {
  const port = await freePort();
  const { root, dir, env } = await box(port);
  const web = await start(env);
  try {
    const base = `http://127.0.0.1:${port}`;
    const headersOf = (res: Response): void => {
      assert.equal(res.headers.get("content-security-policy"), CSP);
      assert.equal(res.headers.get("x-content-type-options"), "nosniff");
      assert.equal(res.headers.get("referrer-policy"), "no-referrer");
      assert.equal(res.headers.get("x-frame-options"), "DENY");
      assert.equal(res.headers.get("access-control-allow-origin"), null);
    };

    const index = await fetch(`${base}/`);
    assert.equal(index.status, 200);
    headersOf(index);
    assert.match(await index.text(), /abox web/);

    const session = await fetch(`${base}/api/session`);
    assert.equal(session.status, 200);
    headersOf(session);
    assert.deepEqual(await session.json(), { authenticated: false, expires_at: null, login_at: null, fresh_until: null });
    assert.equal(session.headers.get("cache-control"), "no-store");

    for (const path of ["/..%2fsecret.txt", "/%2e%2e/secret.txt", "/%252e%252e/secret.txt", "/assets/..%2f..%2fsecret.txt"]) {
      const res = await fetch(`${base}${path}`);
      headersOf(res);
      assert.ok(!(await res.text()).includes("OUTSIDE"), path);
    }

    // fetch may not set Host, so this one is a raw request
    const foreign = await new Promise<number>((resolve, reject) => {
      const req = request({ host: "127.0.0.1", port, path: "/healthz", headers: { host: "evil.example" }, setHost: false, agent: false }, (res) => {
        res.resume();
        resolve(res.statusCode ?? 0);
      });
      req.on("error", reject);
      req.end();
    });
    assert.equal(foreign, 421);
    assert.equal((await fetch(`${base}/api/runs`)).status, 401);

    const grant = mintGrant(join(dir, "grants"));
    const login = () => fetch(`${base}/api/login`, { ...JSON_POST, body: JSON.stringify({ grant: grant.token }) });
    const opened = await login();
    assert.equal(opened.status, 200);
    headersOf(opened);
    const cookie = (opened.headers.get("set-cookie") ?? "").split(";")[0] as string;
    const { secret } = (await opened.json()) as { secret: string };
    const get = async (path: string): Promise<any> => {
      const proof = proofOf(secret, randomBytes(16).toString("base64url"), { method: "GET", host: `127.0.0.1:${port}`, target: path, page: "", via: "", body: "" });
      return (await fetch(`${base}${path}`, { headers: { cookie, "x-abox-proof": proof } })).json();
    };
    const overview = await get("/api/overview");
    assert.ok(overview.totals.runs > 0, "the seeded runs of the last 14 days");
    assert.equal(overview.today.budget_usd, 15);
    assert.equal((await login()).status, 401, "a grant is used once");

    const health = await get("/api/health");
    assert.equal(health.memory, undefined, "the web shows no Memory dot");
    assert.ok(health.units.every((u: { active_state: string }) => u.active_state === "active"), "the fake systemctl of dev/bin answers");

    const meta = await get("/api/meta");
    assert.equal(meta.port, port);
    assert.equal(meta.version, readFileSync(join(RUNNER, "..", "VERSION"), "utf8").trim());
    assert.ok(meta.index.runs > 100);

    assert.match(web.output(), /"msg":"web listening","address":"127\.0\.0\.1:/);
    assert.ok(!web.output().includes(grant.token), "the token is not in the log");
  } finally {
    await web.stop();
    rmSync(root, { recursive: true, force: true });
  }
});

test("the real server serves a build of the web UI: the app, hashed assets that cache for good, client routes, headers on all", async () => {
  const port = await freePort();
  const { root, env } = await box(port);
  // what Vite writes: the page, its entry and stylesheet, a chunk the entry loads, and public/ as it is
  const dist = join(root, "dist");
  cpSync(join(RUNNER, "..", "web", "public"), dist, { recursive: true });
  mkdirSync(join(dist, "assets"));
  const assets = { "index-Ab12_x.js": 'import("./view-Cd34-y.js")', "index-Ef56.css": "body{color:red}", "view-Cd34-y.js": "export {}" };
  for (const [name, text] of Object.entries(assets)) writeFileSync(join(dist, "assets", name), text);
  const html = '<!doctype html><script type="module" src="/assets/index-Ab12_x.js"></script><link rel="stylesheet" href="/assets/index-Ef56.css"><div id="root"></div>';
  writeFileSync(join(dist, "index.html"), html);
  const web = await start({ ...env, ABOX_WEB_STATIC: dist });
  try {
    const base = `http://127.0.0.1:${port}`;
    const index = await fetch(`${base}/`);
    assert.equal(index.status, 200);
    assert.equal(index.headers.get("content-type"), "text/html; charset=utf-8");
    assert.equal(index.headers.get("cache-control"), "no-cache", "the page itself is asked about every time");
    assert.equal(index.headers.get("content-security-policy"), CSP);
    assert.equal(await index.text(), html);

    for (const [name, text] of Object.entries(assets)) {
      const res = await fetch(`${base}/assets/${name}`);
      assert.equal(res.status, 200, name);
      assert.equal(res.headers.get("cache-control"), "public, max-age=31536000, immutable", `${name}: a hashed file never changes under its name`);
      assert.equal(res.headers.get("content-security-policy"), CSP, name);
      assert.match(res.headers.get("content-type") ?? "", name.endsWith(".js") ? /^text\/javascript/ : /^text\/css/, name);
      assert.equal(await res.text(), text, name);
    }

    for (const route of ["/runs", "/runs/2026-11-03T10-00Z-acme-web-7", "/health", "/search", "/config/repos", "/settings/credentials", "/settings/x/github"]) {
      const res = await fetch(`${base}${route}`);
      assert.equal(res.status, 200, route);
      assert.equal(await res.text(), html, route);
    }
    assert.equal((await fetch(`${base}/assets/missing.js`)).status, 404);
    // the page kit: public files an extension's page loads (/kit/), revalidated every time
    for (const [name, type] of [["abox.js", /^text\/javascript/], ["abox.css", /^text\/css/], ["tokens.css", /^text\/css/], ["icons.css", /^text\/css/]] as const) {
      const res = await fetch(`${base}/kit/${name}`);
      assert.equal(res.status, 200, name);
      assert.match(res.headers.get("content-type") ?? "", type, name);
      assert.equal(res.headers.get("cache-control"), "no-cache", name);
    }
    assert.equal((await fetch(`${base}/.git/config`)).status, 404);
    assert.equal((await fetch(`${base}/api/health`)).status, 401, "the API is behind the login while the app is not");
  } finally {
    await web.stop();
    rmSync(root, { recursive: true, force: true });
  }
});

test("SIGTERM stops it cleanly, even when it comes the moment the ready line does", async () => {
  const port = await freePort();
  const { root, env } = await box(port);
  // a supervisor may act on the ready line at once: the handlers must be installed by then
  const web = await start(env, undefined, (child) => process.kill(-(child.pid as number), "SIGTERM"));
  try {
    assert.deepEqual(await web.exited, { code: 0, signal: null }, web.output());
    assert.match(web.output(), /"msg":"stopping","signal":"SIGTERM"/);
    await assert.rejects(fetch(`http://127.0.0.1:${port}/healthz`));
  } finally {
    await web.stop();
    rmSync(root, { recursive: true, force: true });
  }
});

test("it will not start on a port that is not a port, and will not take a second listener on the same one", async () => {
  const port = await freePort();
  const { root, env } = await box(port);
  try {
    // an empty ABOX_WEB_PORT is set but empty: Number("") is 0
    for (const bad of ["abc", "0", "70000", "-1", "49381.5", ""]) {
      const { code, output } = await runToExit({ ...env, ABOX_WEB_PORT: bad });
      assert.equal(code, 1, `ABOX_WEB_PORT=${JSON.stringify(bad)}: ${output}`);
      assert.match(output, /not a port/);
    }
    const first = await start(env);
    try {
      const { code, output } = await runToExit(env);
      assert.equal(code, 1);
      assert.match(output, /could not start/);
    } finally {
      await first.stop();
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

/** A listening socket held here, as `abox-web.socket` holds the port for systemd: its descriptor is webd's fd 0. */
function held(host: string): Promise<{ server: Server; fd: number; port: number }> {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(0, host, () => {
      const fd = (server as unknown as { _handle: { fd: number } })._handle.fd;
      resolve({ server, fd, port: (server.address() as AddressInfo).port });
    });
  });
}

test("under systemd it serves the socket handed to it on stdin, and only one on 127.0.0.1 at its own port", async () => {
  const socket = await held("127.0.0.1");
  const { root, env } = await box(socket.port);
  const systemd = { ...env, ABOX_WEB_LISTEN: "stdin" };
  try {
    const web = await start(systemd, socket.fd);
    await new Promise<void>((resolve) => socket.server.close(() => resolve()));
    try {
      const res = await fetch(`http://127.0.0.1:${socket.port}/healthz`);
      assert.equal(res.status, 200);
      assert.equal(((await res.json()) as { ok: boolean }).ok, true);
      assert.match(web.output(), /"msg":"web listening".*"socket":"stdin"/);
    } finally {
      await web.stop();
    }

    // one at a time: they share the box's index, and two opening it at once can find it locked
    const other = await held("127.0.0.1");
    const v6 = await held("::1");
    try {
      for (const [what, run, why] of [
        ["another port", () => runToExit(systemd, other.fd), new RegExp(`not bound to 127\\.0\\.0\\.1:${socket.port}`)],
        ["::1", () => runToExit({ ...systemd, ABOX_WEB_PORT: String(v6.port) }, v6.fd), /not bound to 127\.0\.0\.1/],
        ["no socket", () => runToExit(systemd), /could not start/],
      ] as const) {
        const { code, output } = await run();
        assert.equal(code, 1, `${what}: ${output}`);
        assert.match(output, /could not start/, what);
        assert.match(output, why, `${what}: ${output}`);
      }
      const { code, output } = await runToExit({ ...env, ABOX_WEB_LISTEN: "fd3" });
      assert.equal(code, 1, output);
      assert.match(output, /ABOX_WEB_LISTEN/);
    } finally {
      other.server.close();
      v6.server.close();
    }
  } finally {
    socket.server.close();
    rmSync(root, { recursive: true, force: true });
  }
});
