import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { OwnDir } from "../src/observe/own.js";

/**
 * The web profile's boundaries: the code opens the ledger, the trails and `status.json` read-only, writes only inside
 * its own directory, and asks the admin helper (`web/admin.ts` alone) for what it changes on the box. The tests read
 * the source.
 */

const SRC = join(import.meta.dirname, "..", "src");
const DIRS = [join(SRC, "web"), join(SRC, "observe")];
const FILES = [...DIRS.flatMap((dir) => readdirSync(dir).filter((f) => f.endsWith(".ts")).map((f) => join(dir, f))), join(SRC, "webd.ts")];
const read = (file: string): string => readFileSync(file, "utf8");
const rel = (file: string): string => file.slice(SRC.length + 1);

function fsImports(source: string): { names: string[]; namespace: boolean } {
  const names: string[] = [];
  let namespace = false;
  for (const match of source.matchAll(/import\s+([^;]+?)\s+from\s+["'](?:node:)?fs(?:\/promises)?["']/g)) {
    const clause = match[1] as string;
    if (/\*\s+as\s/.test(clause) || /^[A-Za-z_$][\w$]*\s*(,|$)/.test(clause)) namespace = true;
    for (const group of clause.matchAll(/\{([^}]*)\}/g)) {
      for (const part of (group[1] as string).split(",")) {
        const name = part.trim().split(/\s+as\s+/)[0]?.trim();
        if (name) names.push(name.replace(/^type\s+/, ""));
      }
    }
  }
  return { names, namespace };
}

const WRITERS = new Set([
  "writeFileSync", "writeFile", "appendFileSync", "appendFile", "mkdirSync", "mkdir", "mkdtempSync", "mkdtemp", "rmSync", "rm", "rmdirSync", "rmdir",
  "unlinkSync", "unlink", "renameSync", "rename", "copyFileSync", "copyFile", "cpSync", "cp", "truncateSync", "truncate", "ftruncateSync", "ftruncate",
  "createWriteStream", "symlinkSync", "symlink", "linkSync", "link", "chmodSync", "chmod", "fchmodSync", "chownSync", "chown", "fchownSync", "utimesSync", "utimes",
  "futimesSync", "writeSync", "write", "writev", "writevSync", "fsyncSync", "fdatasyncSync", "lchownSync", "lutimesSync", "openAsBlob",
]);

test("no module of the web profile imports a file-writing function, except the one that owns the directory", () => {
  for (const file of FILES) {
    const { names, namespace } = fsImports(read(file));
    assert.equal(namespace, false, `${rel(file)} imports fs as a namespace or default, which hides what it calls`);
    const writers = names.filter((name) => WRITERS.has(name));
    if (rel(file) === join("observe", "own.ts")) {
      assert.deepEqual(writers.sort(), ["mkdirSync", "rmSync"], "own.ts writes with these (and atomicWrite) and no more");
    } else {
      assert.deepEqual(writers, [], `${rel(file)} imports ${writers.join(", ")}`);
      assert.ok(!/\batomicWrite\b/.test(read(file)), `${rel(file)} uses atomicWrite`);
    }
  }
});

test("a file is only ever opened for reading", () => {
  const READ = ['"r"', "constants.O_RDONLY | constants.O_NOFOLLOW"];
  for (const file of FILES) {
    for (const match of read(file).matchAll(/\bopenSync\(\s*[^,)]+(?:,\s*([^,)]+))?/g)) {
      assert.ok(READ.includes((match[1] ?? '"r"').trim()), `${rel(file)}: ${match[0]}`);
    }
  }
});

test("only observe/own.ts writes, and only with paths it builds inside its one directory", () => {
  const own = read(join(SRC, "observe", "own.ts"));
  for (const call of own.matchAll(/\b(atomicWrite|rmSync|mkdirSync)\(([^)]*)\)/g)) {
    assert.match(call[2] as string, /\b(this\.dir|target|this\.path\()/, call[0]);
  }
  assert.ok(!/process\.env|homedir|tmpdir/.test(own), "own.ts decides nothing about where the directory is");
});

test("the one directory takes plain file names only", () => {
  const dir = mkdtempSync(join(tmpdir(), "abox-own-"));
  try {
    const own = new OwnDir(join(dir, "web"));
    for (const bad of ["../x", "a/b", "/etc/passwd", "", ".hidden", "x\0y", "..", "a b"]) assert.throws(() => own.path(bad), /not a plain file name/, JSON.stringify(bad));
    own.writeAtomic("consumed.json", "{}");
    assert.equal(readFileSync(own.path("consumed.json"), "utf8"), "{}");
    assert.deepEqual(readdirSync(own.dir), ["consumed.json"], "the temporary file is gone");
    own.remove("consumed.json");
    assert.deepEqual(readdirSync(own.dir), []);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("child processes, sockets and fetch: one `systemctl show` and the admin helper's socket, nothing else", () => {
  for (const file of FILES) {
    const source = read(file);
    const where = rel(file);
    const spawns = /from\s+["'](?:node:)?child_process["']/.test(source);
    assert.equal(spawns, where === join("observe", "health.ts"), `${where}: child_process`);
    if (spawns) {
      assert.deepEqual([...source.matchAll(/\b(exec|execSync|spawn|spawnSync|execFileSync|fork)\s*\(/g)].map((m) => m[1]), [], "only execFile");
      assert.equal([...source.matchAll(/execFile\(\s*"([^"]+)"/g)].map((m) => m[1]).join(","), "systemctl");
      assert.ok(/"show"/.test(source), "systemctl is only asked to show");
    }
    assert.ok(!/\bfetch\(/.test(source), `${where}: fetch`);
    if (where === join("observe", "health.ts")) {
      // the web asks Memory nothing (the doctor shows its health): no request leaves health.ts
      assert.ok(!/from "node:http"/.test(source), `${where}: no node:http`);
    }
    const modules = [...source.matchAll(/^\s*import\s+(?:type\s+)?[^;]*?from\s+"(node:[a-z_/]+)"/gm)].map((m) => m[1] as string);
    const allowed = ["node:fs", "node:path", "node:crypto", "node:http", "node:net", "node:child_process", "node:sqlite", "node:os", "node:zlib"];
    assert.deepEqual(modules.filter((name) => !allowed.includes(name)), [], `${where}: a Node module that is not on the list`);
    if (modules.includes("node:os")) {
      assert.equal(where, "webd.ts", `${where}: node:os`);
      assert.match(source, /^import \{ hostname \} from "node:os";$/m, `${where}: node:os's hostname only`);
    }
    assert.equal(modules.includes("node:zlib"), where === join("web", "http.ts"), `${where}: node:zlib`);
    if (where === join("web", "admin.ts")) {
      assert.match(source, /^import \{ connect \} from "node:net";$/m, `${where}: node:net's connect only`);
      assert.deepEqual([...source.matchAll(/\bconnect\(([^)]*)\)/g)].map((m) => m[1]), ["socketPath"], `${where}: one connect, to the configured socket`);
      assert.ok(!/\b(createServer|createConnection|listen)\b/.test(source), `${where}: no server, no other connection`);
    } else if (modules.includes("node:net")) {
      assert.ok(/import type \{[^}]*\} from "node:net"/.test(source), `${where}: node:net only for a type`);
    }
    assert.equal(/from\s+["'](?:node:)?sqlite["']/.test(source), where === join("observe", "index.ts"), `${where}: node:sqlite`);
  }
});

test("the server binds the loopback address with nothing to change it, and has no way to skip the login", () => {
  const server = read(join(SRC, "web", "server.ts"));
  assert.match(server, /const BIND_ADDRESS = "127\.0\.0\.1";/);
  assert.deepEqual(
    [...server.matchAll(/\.listen\(([^)]*\))/g)].map((m) => m[1]),
    ["{ fd: options.listenFd }, listening)", "options.port, BIND_ADDRESS, listening)"],
  );
  assert.match(server, /address\.address !== BIND_ADDRESS \|\|\s*address\.family !== "IPv4" \|\|\s*\(options\.listenFd !== undefined && address\.port !== options\.port\);/);
  assert.match(server, /if \(wrong\) \{\s*server\.close\(\);/);
  const webd = read(join(SRC, "webd.ts"));
  assert.deepEqual([...webd.matchAll(/listenFd: ([^,]*),/g)].map((m) => m[1]), ['LISTEN === "stdin" ? 0 : undefined']);
  assert.match(webd, /if \(LISTEN !== "" && LISTEN !== "stdin"\) \{\n[^\n]*\n\s*return 1;\n/);
  for (const file of FILES) {
    const source = read(file);
    assert.equal(/ABOX_WEB_LISTEN|listenFd/.test(source), [join("web", "server.ts"), "webd.ts"].includes(rel(file)), `${rel(file)}: a listening socket from elsewhere`);
    assert.ok(!/0\.0\.0\.0|"::"|'::'|ABOX_WEB_(HOST|BIND|ADDR)|process\.env\.(HOST|BIND)/.test(source), `${rel(file)}: another address`);
    assert.ok(!/no[-_]?auth|insecure|bypass|skip[-_]?auth|disable[-_]?auth|ABOX_WEB_(DEV|DEBUG|OPEN|TRUST)/i.test(source), `${rel(file)}: a switch that skips the login`);
  }
});

test("every API route is a read but three POSTs: login, logout and the admin helper's operations; a stream is a GET, or a POST when its arguments are a body", () => {
  const server = read(join(SRC, "web", "server.ts"));
  assert.deepEqual([...server.matchAll(/pathname (?:===|!==) "(\/api\/[a-z]+)"/g)].map((m) => m[1]).sort(), ["/api/login", "/api/logout", "/api/session"]);
  assert.equal([...server.matchAll(/\/\^\\\/api\\\/ops\\\/\(\[\^\/\]\+\)\$\//g)].length, 2, "the /api/ops/<op> route, twice");
  assert.match(server, /if \(op !== undefined\) return operation\(req, res, op\);/);
  // the streams' route: twice, in post() for a body stream and in the GET branch after the session check
  const streamRoute = /\/\^\\\/api\\\/stream\\\/\(\[\^\/\]\+\)\$\//g;
  const routes = [...server.matchAll(streamRoute)];
  assert.equal(routes.length, 2, "the /api/stream/<op> route, twice");
  const post = server.indexOf("async function post(");
  const handle = server.indexOf("async function handle(");
  const getOnly = server.indexOf('if (method !== "GET") return methodNotAllowed(res, "GET");', handle);
  const sessionChecked = server.indexOf('if (held === null) return sendError(res, 401, "not logged in");', handle);
  assert.ok(handle > 0 && getOnly > handle && sessionChecked > getOnly, "handle(): GET only, then the session");
  assert.ok((routes[1]?.index ?? 0) > sessionChecked, "the GET stream route comes after both");
  assert.ok(post > 0 && post < handle && (routes[0]?.index ?? 0) > post && (routes[0]?.index ?? 0) < handle, "the other is post()'s");
  assert.match(server, /if \(streamed !== undefined\) return bodyStream\(req, res, streamed\);/);
  // a body stream: a body op only, then the session (over the body as it came), the page's own site and the page's refusal, before its body is parsed
  const body = server.slice(server.indexOf("async function bodyStream("));
  const order = [
    'if (spec.body !== true) return methodNotAllowed(res, "GET");',
    'const body = await provenBody(req, STREAM_BODY_MAX_BYTES);',
    'if (body === null) return sendError(res, 401, "not logged in");',
    'if (site !== undefined && site !== "same-origin") return sendError(res, 403, "a stream is for the page\'s own site");',
    'const refused = pageRefusal(req.headers["x-abox-page"], op);',
    "const args = jsonOf(body.text);",
  ].map((line) => body.indexOf(line));
  assert.ok(order.every((at, i) => at > 0 && (i === 0 || at > (order[i - 1] ?? 0))), `bodyStream(): its checks in order (${order.join(", ")})`);
  assert.match(server, /spec === undefined \|\| spec\.callback === true \|\| spec\.stream === true\) return sendError\(res, 404, "no such operation"\)/);
  assert.ok(!/\ballow\s*:/.test(read(join(SRC, "webd.ts"))), "webd.ts sets no allow-list");
  const api = read(join(SRC, "web", "api.ts"));
  assert.ok(!/\b(POST|PUT|PATCH|DELETE)\b/.test(api.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "")), "api.ts knows no write method");
});

test("the observe core serves no HTTP, has no cookies and no login (the web's data layer)", () => {
  for (const file of readdirSync(join(SRC, "observe")).map((f) => join(SRC, "observe", f))) {
    const source = read(file);
    assert.ok(!/from\s+["'](?:node:)?https?["']/.test(source), `${rel(file)} imports http`);
    assert.ok(!/from\s+["']\.\.\/web\//.test(source), `${rel(file)} imports the HTTP adapter`);
    assert.ok(!/\b(cookie|Set-Cookie|SameSite|grant)\b/i.test(source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "")), `${rel(file)} knows about cookies or grants`);
  }
});

test("types.ts (and ops-types.ts, ops-types-prompts.ts, ops-types-sync.ts, ops-types-harness.ts and ops-types-logs.ts, which it re-exports) has no import, so the SPA can take it type-only", () => {
  for (const name of ["types.ts", "ops-types.ts", "ops-types-prompts.ts", "ops-types-sync.ts", "ops-types-harness.ts", "ops-types-logs.ts"]) {
    const source = read(join(SRC, "observe", name));
    assert.equal(/^\s*import\b/m.test(source), false, name);
    assert.equal(/^\s*export\s+(const|function|class|enum)\b/m.test(source.replace(/\/\*[\s\S]*?\*\//g, "")), false, `${name}: types only, nothing exists at run time`);
    for (const [, from] of source.matchAll(/^\s*export\b[^;]*\bfrom\s+["']([^"']+)["']/gm)) assert.match(source, new RegExp(`export type \\* from "${from}"`), `${name}: ${from}`);
  }
});
