import { randomBytes } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { request, type IncomingHttpHeaders } from "node:http";
import { createServer, type Server, type Socket } from "node:net";
import { join } from "node:path";
import { gunzipSync } from "node:zlib";

import { mintGrant } from "../dev/mint-grant.js";
import { Index } from "../src/observe/index.js";
import { Operations, type HelperRequest } from "../src/web/admin.js";
import { Auth, proofOf } from "../src/web/auth.js";
import { Handoffs } from "../src/web/handoff.js";
import { OPS, type OpSpec } from "../src/web/ops.js";
import type { BoxIdentity } from "../src/observe/types.js";
import type { ApiDeps } from "../src/web/api.js";
import { createWebServer, type WebServer } from "../src/web/server.js";
import { sampleState, type TestState } from "./observe-state.js";

export interface Harness {
  state: TestState;
  web: WebServer;
  port: number;
  staticDir: string;
  /** `{Etc}/pages` and the extensions' summary: a page `hello` (index.html, app.js) is placed and listed. */
  pagesDir: string;
  extensionsPath: string;
  extOpsPath: string;
  grantsDir: string;
  secretFile: string;
  secret: string;
  logs: Array<Record<string, unknown>>;
  clock: { now: number };
  helper: FakeHelper;
  login(): Promise<string>;
  /** The headers of a request as the page sends it: with the proof for a cookie that a login gave, unless one is named. */
  signed(method: string, path: string, options?: Req & { body?: string }): Record<string, string>;
  get(path: string, options?: Req): Promise<Res>;
  post(path: string, body: unknown, options?: Req): Promise<Res>;
  send(method: string, path: string, options?: Req & { body?: string }): Promise<Res>;
  stop(): Promise<void>;
}

/**
 * A fake admin helper on a socket in a short temporary directory (macOS limits a Unix socket's path): one request line
 * per connection, recorded.
 */
export interface FakeHelper {
  path: string;
  requests: HelperRequest[];
  answer: (request: HelperRequest) => HelperReply | Promise<HelperReply>;
}

export type HelperReply = Record<string, unknown> | "silent" | "close" | ((socket: Socket) => void);

export const TEST_ALLOW: Readonly<Record<string, OpSpec>> = {
  ...OPS,
  "test.sensitive": { write: false, sensitive: true, timeout_s: 10 },
  // a hand-off and its callback, as an extension's ops declare them (the github extension's app_begin, app_convert)
  "test.begin": { write: true, sensitive: true, timeout_s: 120, handoff: "test.finish" },
  "test.finish": { write: true, sensitive: false, timeout_s: 660, callback: true },
};

async function startHelper(): Promise<{ helper: FakeHelper; server: Server; dir: string; sockets: Set<Socket> }> {
  const dir = mkdtempSync("/tmp/abox-wh-");
  const helper: FakeHelper = { path: join(dir, "s"), requests: [], answer: (req) => ({ id: req.id, ok: true, result: { op: req.op } }) };
  const sockets = new Set<Socket>();
  const server = createServer((socket) => {
    sockets.add(socket);
    socket.on("close", () => sockets.delete(socket));
    let buffer = "";
    let read = false;
    socket.on("data", async (chunk: Buffer) => {
      if (read) return;
      buffer += chunk.toString("utf8");
      const end = buffer.indexOf("\n");
      if (end < 0) return;
      read = true;
      const req = JSON.parse(buffer.slice(0, end)) as HelperRequest;
      helper.requests.push(req);
      const answer = await helper.answer(req);
      if (typeof answer === "function") answer(socket);
      else if (answer === "silent") return;
      else if (answer === "close") socket.end();
      else socket.end(`${JSON.stringify(answer)}\n`);
    });
    socket.on("error", () => {});
  });
  await new Promise<void>((resolve) => server.listen(helper.path, resolve));
  return { helper, server, dir, sockets };
}

export interface Req {
  headers?: Record<string, string | undefined>;
  cookie?: string;
}

export interface Res {
  status: number;
  headers: IncomingHttpHeaders;
  text: string;
  bytes: number;
  json(): any;
}

/** `socketPath`: the admin helper the web's writes go to (default the fake). `requestTimeoutMs`: short for streams. */
/** `extOps`: the allow-list is the server's own (OPS and `extOpsPath`'s rows), not TEST_ALLOW. */
export async function startWeb(options: { socketPath?: string; box?: BoxIdentity; requestTimeoutMs?: number; extOps?: boolean } = {}): Promise<Harness> {
  const state = await sampleState();
  const clock = { now: Date.parse("2026-11-03T12:00:00Z") };
  const root = state.root;
  const staticDir = join(root, "ui");
  mkdirSync(join(staticDir, "assets"), { recursive: true });
  writeFileSync(join(staticDir, "index.html"), "<!doctype html><title>abox web</title><div id=root></div>");
  writeFileSync(join(staticDir, "assets", "app-abc123.js"), "console.log('app');");
  writeFileSync(join(staticDir, "assets", "app-abc123.css"), "body{}");
  writeFileSync(join(staticDir, "assets", "app.js.map"), "{}");
  writeFileSync(join(staticDir, ".hidden.json"), "{}");
  const secret = "THE-SECRET-OUTSIDE-THE-UI-DIRECTORY";
  const secretFile = join(root, "secret.txt");
  writeFileSync(secretFile, secret);
  symlinkSync(secretFile, join(staticDir, "assets", "link.txt"));
  const pagesDir = join(root, "pages");
  mkdirSync(join(pagesDir, "hello"), { recursive: true });
  writeFileSync(join(pagesDir, "hello", "index.html"), '<!doctype html><title>hello</title><script src="/kit/abox.js"></script><script src="app.js" defer></script>');
  writeFileSync(join(pagesDir, "hello", "app.js"), "console.log('hello');");
  writeFileSync(join(pagesDir, "hello", ".hidden.txt"), "not served");
  symlinkSync(secretFile, join(pagesDir, "hello", "link.txt"));
  const extensionsPath = join(root, "extensions.json");
  writeFileSync(
    extensionsPath,
    JSON.stringify({ extensions: { hello: { version: "1.0.0", options: {}, page: { title: "Hello", ops: ["ext.status"] } }, mise: { version: "1.0.0", options: {} } }, memory: false }),
  );
  const extOpsPath = join(root, "ext-ops.json");
  const grantsDir = join(root, "grants");
  mkdirSync(grantsDir);
  const configPath = join(root, "config.json");
  writeFileSync(
    configPath,
    JSON.stringify({ schema_version: 4, admin_user: "admin", repos: [], mentions: { prefix: "/abox" }, limits: { max_fix_loops: 2, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15 } }),
  );
  writeFileSync(join(root, "instance.json"), JSON.stringify({ units: ["abox-agentd.service", "abox-web.service"], hindsight: { enabled: false } }));
  const logs: Array<Record<string, unknown>> = [];
  const log = (event: Record<string, unknown>): void => void logs.push(event);
  const index = new Index({ stateDir: state.stateDir, dir: state.own, now: () => clock.now, minSyncMs: 0 });
  const auth = new Auth({ grantsDir, own: state.own, now: () => clock.now, log });
  const fake = await startHelper();
  const ops = new Operations({ socketPath: options.socketPath ?? fake.helper.path, log, now: () => clock.now, answerWaitMs: options.socketPath ? 5_000 : 200 });
  const api: ApiDeps = {
      index,
      stateDir: state.stateDir,
      configPath,
      extensionsPath,
      now: () => clock.now,
      around: { requests: join(root, "requests.json"), sessions: join(root, "sessions") },
      healthDeps: {
        pausedPath: join(root, "PAUSED"),
        instancePath: join(root, "instance.json"),
        systemctl: async () => "ActiveState=active\nSubState=running\nActiveEnterTimestamp=Tue 2026-11-03 09:00:00 UTC\n",
        now: () => clock.now,
      },
  };
  const flows = new Handoffs(() => clock.now);
  const web = createWebServer({
    port: 0,
    staticDir,
    pagesDir,
    version: "0.4.0-test",
    auth,
    ops,
    flows,
    ...(options.extOps === true ? { extOpsPath } : { allow: TEST_ALLOW }),
    log,
    api,
    ...(options.box ? { box: options.box } : {}),
    ...(options.requestTimeoutMs !== undefined ? { requestTimeoutMs: options.requestTimeoutMs } : {}),
  });
  const port = await web.start();

  const secrets = new Map<string, string>();
  const signed: Harness["signed"] = (method, path, options = {}) => {
    const headers: Record<string, string> = { host: `127.0.0.1:${port}` };
    const secret = (options.cookie ?? "").split("; ").map((cookie) => secrets.get(cookie)).find((known) => known !== undefined);
    for (const [name, value] of Object.entries(options.headers ?? {})) {
      if (value === undefined) delete headers[name];
      else headers[name] = value;
    }
    if (options.cookie) headers.cookie = options.cookie;
    if (secret !== undefined && !Object.hasOwn(options.headers ?? {}, "x-abox-proof")) {
      const asked = { method, host: headers.host ?? "", target: path, page: headers["x-abox-page"] ?? "", via: headers["x-abox-via"] ?? "", body: options.body ?? "" };
      headers["x-abox-proof"] = proofOf(secret, randomBytes(16).toString("base64url"), asked);
    }
    return headers;
  };
  const send: Harness["send"] = (method, path, options = {}) =>
    new Promise<Res>((resolve, reject) => {
      const headers = signed(method, path, options);
      const req = request({ host: "127.0.0.1", port, method, path, headers, setHost: false, agent: false }, (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (chunk: Buffer) => chunks.push(chunk));
        res.on("end", () => {
          const raw = Buffer.concat(chunks);
          const text = (res.headers["content-encoding"] === "gzip" ? gunzipSync(raw) : raw).toString("utf8");
          if (path === "/api/login" && res.statusCode === 200) secrets.set(String(res.headers["set-cookie"]?.[0]).split(";")[0] as string, String(JSON.parse(text).secret));
          resolve({ status: res.statusCode ?? 0, headers: res.headers, text, bytes: raw.length, json: () => JSON.parse(text) });
        });
      });
      req.on("error", reject);
      if (options.body !== undefined) req.write(options.body);
      req.end();
    });

  const harness: Harness = {
    state,
    web,
    port,
    staticDir,
    pagesDir,
    extensionsPath,
    extOpsPath,
    grantsDir,
    secretFile,
    secret,
    logs,
    clock,
    helper: fake.helper,
    get: (path, options) => send("GET", path, options),
    post: (path, body, options = {}) =>
      send("POST", path, { ...options, headers: { "content-type": "application/json", ...(options.headers ?? {}) }, body: JSON.stringify(body) }),
    send,
    signed,
    async login() {
      const grant = mintGrant(grantsDir, { now: clock.now });
      const res = await harness.post("/api/login", { grant: grant.token });
      if (res.status !== 200) throw new Error(`login failed: ${res.status} ${res.text}`);
      return String(res.headers["set-cookie"]?.[0] ?? "").split(";")[0] as string;
    },
    async stop() {
      await web.stop();
      for (const socket of fake.sockets) socket.destroy();
      await new Promise<void>((resolve) => fake.server.close(() => resolve()));
      rmSync(fake.dir, { recursive: true, force: true });
      index.close();
      state.cleanup();
      rmSync(root, { recursive: true, force: true });
    },
  };
  return harness;
}
