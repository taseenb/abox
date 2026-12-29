// The opencode extension's entry: OpenCode's own catalog, asked before any service runs. The core calls `catalog` and
// `models` through abox's runner (`extmain.ts export NAME main.ts`, the request on stdin) and caches the answers per
// this folder's digest and the request.
// Each question starts one private `opencode serve` on the loopback in an isolated home: OpenCode 2.4 lists a
// provider's models only while the server's own environment holds one of the provider's key variables, and names those
// variables only once it runs (`integration.list`; no route lists the other models; a key connected through its API
// lists another catalog), so the server starts with every variable the pinned binary names (src/generated-keys.ts) set
// to a placeholder, listing every model. A server naming another variable (a binary the table was not made from) is
// asked twice more: a second server with no key set names them, a third lists with them (the core runs one
// question at a time on a box: cli/internal/ext/hostcall/catalog.go). No network unless the current catalog is asked
// for; each server's HTTP API is asked once its plugins have settled, the socket bound to the call's loopback address
// (a networked call's sandbox allows that one address; a kernel-chosen 127.0.0.1 source would be dropped). Nothing of
// the caller's environment reaches it. The request's `config` is not read: the admin tree refuses `provider`. Node's
// own modules only: the box checks the entry's exports by importing it with its folder read-only.
import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { mkdtemp, rm } from "node:fs/promises";
import { request as httpRequest } from "node:http";
import { createServer } from "node:net";
import { join } from "node:path";

import type { HarnessExport, Hook } from "abox:ext";

import { answerCatalog } from "./contracts/agent-harness@1/catalog.ts";
import type { Catalog, CatalogModel, CatalogProvider, CatalogRequest as Request } from "./contracts/agent-harness@1/types.ts";
import { backupTo, restoreFrom } from "./data.ts";

import { allEnvNames, checkRoles, condense, withForms } from "./src/catalog.ts";
import { KEY_FORMS, KEY_VARIABLES } from "./src/generated-keys.ts";

import { type RenderAnswer, renderAll, type RenderRequest } from "./src/render.ts";
import { type SmokeAnswer, smokeAll, type SmokeRequest } from "./src/smoke.ts";

export interface CatalogRequest extends Request {
  // bin: the OpenCode binary (a test's); else OPENCODE_BIN_PATH (the test build's), else the pinned package's
  bin?: string;
  tmp?: string;
}

// The harness's exports (abox:ext HarnessExport, a release harness's own), each called by the core through the runner.

// render: the whole managed OpenCode configuration (src/render.ts).
export const render = ((request: RenderRequest): Promise<RenderAnswer> => renderAll(request)) satisfies
  HarnessExport<RenderRequest, RenderAnswer>;

// smoke: the candidate configuration checked before the core swaps it in (src/smoke.ts): its problems refuse it.
export const smoke = ((request: SmokeRequest): Promise<SmokeAnswer> => smokeAll(request)) satisfies
  HarnessExport<SmokeRequest, SmokeAnswer>;

export const catalog = (async (request: CatalogRequest = {}): Promise<Catalog | null> => {
  const lists = await listed(request ?? {});
  return lists === null ? null : answerCatalog(lists.providers, lists.models, request ?? {});
}) satisfies HarnessExport<CatalogRequest, Catalog | null>;

/** `{roles: {ROLE: ref}}` → `{problems}`: each reference against the offline catalog. */
export const models = (async (request: CatalogRequest & { roles?: Record<string, string> } = {}): Promise<unknown> => {
  const lists = await listed({ ...request, online: false });
  if (lists === null) return null;
  return { problems: checkRoles(request?.roles ?? {}, lists.providers, lists.models) };
}) satisfies HarnessExport<CatalogRequest & { roles?: Record<string, string> }>;

function binary(request: CatalogRequest): string {
  if (typeof request.bin === "string" && request.bin !== "") return request.bin;
  if (process.env.OPENCODE_BIN_PATH) return process.env.OPENCODE_BIN_PATH;
  const manifest = JSON.parse(readFileSync(join(import.meta.dirname, "extension.json"), "utf8")) as { packages?: { npm?: { to?: string }[] } };
  return join(manifest.packages?.npm?.[0]?.to ?? "/opt/abox/opencode/", "bin", "opencode");
}

// listed: the neutral lists from one private server with the table's variables set (its key forms restored from the
// table: the server drops a form its environment answers), or, when it names a variable the table lacks, from two more;
// null when OpenCode did not answer.
async function listed(request: CatalogRequest): Promise<{ providers: CatalogProvider[]; models: CatalogModel[] } | null> {
  const bin = binary(request);
  const online = request.online === true;
  const [integrations, providers, models] = await ask(bin, request.tmp, placeholders(KEY_VARIABLES), online, ["integration.list", "provider.list", "model.list"]);
  if (!listsSome(integrations)) return null;
  const known = new Set(KEY_VARIABLES);
  if (keyVariables(integrations).every((n) => known.has(n))) {
    return providers === null || models === null ? null : condense(withForms(integrations, KEY_FORMS), providers, models);
  }
  const [own] = await ask(bin, request.tmp, [], false, ["integration.list"]);
  if (!listsSome(own)) return null;
  const [p, m] = await ask(bin, request.tmp, placeholders(keyVariables(own)), online, ["provider.list", "model.list"]);
  return p === null || m === null ? null : condense(own, p, m);
}

const listsSome = (answer: unknown): boolean => Array.isArray((answer as { data?: unknown } | null)?.data) && (answer as { data: unknown[] }).data.length > 0;

// usable: a key variable the private server may hold (never one of its own or the core's)
const usable = (name: string): boolean => /^[A-Z][A-Z0-9_]*$/.test(name) && !RESERVED.test(name);
const keyVariables = (integrations: unknown): string[] => allEnvNames(integrations).filter(usable);
const placeholders = (names: readonly string[]): string[] => names.filter(usable).map((name) => `${name}=placeholder-not-a-key`);

// RESERVED: the variables the private server's own environment sets, and the core's (never a placeholder's).
const RESERVED = /^(PATH|HOME|SHELL|USER|LOGNAME|PWD|TMPDIR|LANG|TERM|NO_COLOR|DO_NOT_TRACK|CREDENTIALS_DIRECTORY|GH_TOKEN|GITHUB_TOKEN|GH_ENTERPRISE_TOKEN|DISABLE_.*|OTEL_.*|OPENCODE_.*|ABOX_.*|LD_.*|NODE_.*|XDG_.*)$/;

// LOOPBACK: where the private server listens; a networked call's sandbox names the one loopback address it may reach
// (ABOX_CALL_LOOPBACK: abox's own services stay on 127.0.0.1, closed to it).
const LOOPBACK = process.env.ABOX_CALL_LOOPBACK || "127.0.0.1";

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(0, LOOPBACK, () => {
      const address = server.address();
      server.close(() => (address && typeof address === "object" ? resolve(address.port) : reject(new Error("no port"))));
    });
  });
}

// PATHS: OpenCode's HTTP routes for the operations `opencode api` names.
const PATHS: Record<string, string> = {
  "plugin.list": "/api/plugin", "model.list": "/api/model", "provider.list": "/api/provider", "integration.list": "/api/integration",
};

// get: one GET of the private server from LOOPBACK; undefined unless it answers 200 (not up yet, refused, failed).
function get(port: string, password: string, op: string, signal: AbortSignal): Promise<string | undefined> {
  return new Promise((resolve) => {
    const req = httpRequest({
      host: LOOPBACK, port: Number(port), path: PATHS[op], method: "GET", localAddress: LOOPBACK, signal,
      auth: `opencode:${password}`, headers: { accept: "application/json" },
    }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (chunk: Buffer) => chunks.push(chunk));
      res.on("end", () => resolve(res.statusCode === 200 ? Buffer.concat(chunks).toString("utf8") : undefined));
      res.on("error", () => resolve(undefined));
    });
    req.on("error", () => resolve(undefined));
    req.end();
  });
}

function hasData(text: string | undefined): boolean {
  try {
    const data = (JSON.parse(text ?? "") as { data?: unknown }).data;
    return Array.isArray(data) && data.length > 0;
  } catch {
    return false;
  }
}

async function ask(bin: string, tmp: string | undefined, placeholders: string[], online: boolean, ops: string[]): Promise<unknown[]> {
  const none = ops.map(() => null);
  if (!bin) return none;
  const home = await mkdtemp(join(tmp || "/tmp", "abox-opencode-home."));
  const stop = new AbortController();
  const limit = setTimeout(() => stop.abort(), online ? 25_000 : 60_000);
  try {
    const port = String(await freePort());
    const env: NodeJS.ProcessEnv = {
      PATH: "/usr/local/bin:/usr/bin:/bin", HOME: home, XDG_CONFIG_HOME: `${home}/c`, XDG_DATA_HOME: `${home}/d`,
      XDG_STATE_HOME: `${home}/s`, XDG_CACHE_HOME: `${home}/k`, OPENCODE_DB: `${home}/db.sqlite`, OPENCODE_CONFIG_DIR: `${home}/cfg`,
      ...(online ? {} : { OPENCODE_DISABLE_MODELS_FETCH: "1" }),
      OPENCODE_DISABLE_AUTOUPDATE: "1", OPENCODE_DISABLE_PROJECT_CONFIG: "1", DO_NOT_TRACK: "1", DISABLE_TELEMETRY: "1",
      DISABLE_ERROR_REPORTING: "1", OTEL_SDK_DISABLED: "true", NO_COLOR: "1",
    };
    // the test stub's settings (the test build passes them; a box's call has none)
    for (const [k, v] of Object.entries(process.env)) if (k.startsWith("OPENCODE_STUB_") && v !== undefined) env[k] = v;
    for (const line of placeholders) {
      const at = line.indexOf("=");
      if (at > 0) env[line.slice(0, at)] = line.slice(at + 1);
    }
    env.OPENCODE_SERVER_PASSWORD = randomBytes(24).toString("hex");
    const server = spawn(bin, ["serve", "--hostname", LOOPBACK, "--port", port],
      { env, cwd: home, stdio: "ignore", detached: true });
    let exited = false;
    const gone = new Promise<void>((resolve) => server.once("exit", () => { exited = true; resolve(); }));
    server.once("error", () => { exited = true; });
    try {
      const password = env.OPENCODE_SERVER_PASSWORD;
      const api = (what: string) => get(port, password, what, stop.signal);
      for (;;) {
        if (hasData(await api("plugin.list"))) break;
        if (exited || stop.signal.aborted) return none;
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      const out: unknown[] = [];
      for (const op of ops) {
        const body = await api(op);
        try {
          out.push(body === undefined ? null : JSON.parse(body) as unknown);
        } catch {
          out.push(null);
        }
      }
      return out;
    } finally {
      if (!exited && server.pid !== undefined) {
        try {
          process.kill(-server.pid, "SIGTERM");
        } catch {
        }
        await gone;
      }
    }
  } catch {
    return none;
  } finally {
    clearTimeout(limit);
    await rm(home, { recursive: true, force: true });
  }
}

export const backup: Hook = (ctx) => backupTo(ctx.env, ctx.args[0], ctx.log);

export const restore: Hook = (ctx) => restoreFrom(ctx.env, ctx.args[0], ctx.log);
