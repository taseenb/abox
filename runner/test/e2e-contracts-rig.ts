// e2e:contracts's rig: agentd on the three contracts' own fakes, trigger@1, repo-host@1 and
// agent-harness@1 (contracts/NAME/fake.ts), served in this process on the providers' sockets (ABOX_SVC_DIR) as a box's
// socket units serve them. It imports no extension and no harness library (architecture.test.ts holds every
// e2e-contracts* file to that): what passes here is the core on the contracts alone. The shared rig (e2e-harness.ts)
// stays the one on GitHub's server and OpenCode's adapter.
import "./isolate-host.js";
import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { before } from "node:test";

import { type FakeAgentHarness, type FakeHarnessSeed, fakeAgentHarness, ROUTES as HARNESS_ROUTES } from "../../contracts/agent-harness@1/fake.ts";
import { HARNESS_ERROR_STATUS, HarnessError } from "../../contracts/agent-harness@1/types.ts";
import type { WorkHook } from "../../contracts/agent-harness@1/work.ts";
import { type FakeEventsSeed, fakeEvents, ROUTES as EVENT_ROUTES } from "../../contracts/trigger@1/fake.ts";
import { type FakeRepoHostSeed, fakeRepoHost, ROUTES as HOST_ROUTES } from "../../contracts/repo-host@1/fake.ts";
import { agentdBuild, buildAgentd, repoRoot } from "./e2e-build.js";
import { listenHelper } from "./workspace-server.js";

type Json = Record<string, unknown>;

/** The harness's id (ABOX_HARNESS, its socket `agent-harness-1/fake.sock`) and the one model its roles use. */
export const HARNESS_ID = "fake";
export const MODEL = "fake/model";
/** The repository every rig configures: its origin a local bare repository, its repo host the repo-host fake. */
export const REPO = "o/r";

/** A triage's verdict that the core plans from: actionable, one step. */
export const VERDICT = JSON.stringify({
  actionable: true,
  confidence: 0.9,
  summary: "Create feature.txt",
  reason: "",
  questions: [],
  plan: ["Create feature.txt with the requested content"],
  risk: "low",
});

/** The harness's work: the triage answers VERDICT, the lead writes `files` in its worktree (none: feature.txt). */
export function implement(files: Record<string, string> = { "feature.txt": "implemented\n" }): WorkHook {
  return (session) => (session.role === "triage" ? { text: VERDICT } : session.role === "lead" ? { files, text: "Implemented it and ran the tests." } : undefined);
}

export interface RigSeed {
  /** The provider id of the events source and the repo host (their sockets' names): "forge" unless given. */
  provider?: string;
  events: FakeEventsSeed;
  host: FakeRepoHostSeed;
  /** The harness fake's seed (its `work` defaults to `implement()`). */
  harness?: FakeHarnessSeed;
  /** The repository's test commands (default: feature.txt exists). */
  test?: string[];
  /** The repository's other fields (its `harness`). */
  repo?: Json;
  /**
   * Other installed harnesses beside the default, each its own fake on its own socket: its id, its alias, its
   * model (none: it has no models in the configuration) and its seed.
   */
  others?: Array<{ id: string; alias: string; model?: string; seed?: FakeHarnessSeed }>;
  /** The configuration's people list: alice and bob (`u-alice`, `u-bob`) on the rig's source unless given. */
  people?: Json[];
  /** The configuration's bindings: a source's channel linked to a repository or a project; none unless given. */
  bindings?: Json[];
}

export interface ContractsRig {
  dir: string;
  env: NodeJS.ProcessEnv;
  state: string;
  /** The repository's origin (bare): the core pushes its branches here. */
  origin: string;
  events: ReturnType<typeof fakeEvents>;
  host: ReturnType<typeof fakeRepoHost>;
  harness: FakeAgentHarness;
  /** The other harnesses' fakes by id. */
  others: Record<string, FakeAgentHarness>;
}

/** agentd built once for the file (test/.build/agentd.mjs, shared with the other e2e files). */
export function agentdBuilt(): void {
  before(buildAgentd);
}

function git(args: string[], cwd: string): string {
  return execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], env: { ...process.env, GIT_TERMINAL_PROMPT: "0" } });
}

function writeJson(path: string, value: unknown): void {
  writeFileSync(path, `${JSON.stringify(value, null, 2)}\n`);
}

/** A developer's ABOX_* setting never reaches agentd; ABOX_INSTANCE is isolate-host's. */
const HOST_ENV = ["PATH", "LANG", "LC_ALL", "TMPDIR", "TZ", "NODE_OPTIONS", "ABOX_INSTANCE"];

/**
 * A box's world on the contracts' fakes: a repository with one commit, its config, agentd's environment, the workspace
 * helper, and the three fakes on their sockets. Everything is closed and removed after the test.
 */
export async function contractsRig(t: { after: (fn: () => void | Promise<void>) => void }, seed: RigSeed): Promise<ContractsRig> {
  const dir = mkdtempSync(join(tmpdir(), "agentd-c-"));
  const provider = seed.provider ?? "forge";
  const [state, workspace, home, marks] = ["state", "workspace", "home", "marks"].map((name) => join(dir, name)) as [string, string, string, string];
  for (const path of [state, workspace, home, marks, join(dir, "credentials")]) mkdirSync(path, { recursive: true });

  const origin = join(dir, "o__r.git");
  git(["init", "--bare", "-b", "main", origin], dir);
  const clone = join(dir, "seed");
  git(["clone", origin, clone], dir);
  writeFileSync(join(clone, "README.md"), "# test repo\n");
  git(["add", "-A"], clone);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial"], clone);
  git(["push", "origin", "main"], clone);

  writeJson(join(dir, "config.json"), {
    schema_version: 4,
    repos: [{ slug: REPO, base: "main", setup: ['touch "$MARKS_DIR/setup-ran"'], test: seed.test ?? ["test -f feature.txt"], timeout_min: 5, enabled: true, ...seed.repo }],
    extensions: {
      [HARNESS_ID]: { models: { default: MODEL, small: MODEL } },
      ...Object.fromEntries((seed.others ?? []).flatMap((o) =>
        o.model ? [[o.id, { models: { default: o.model, small: o.model } }]] : [],
      )),
    },
    limits: { max_cost_per_run_usd: 1 },
    // who may act: the scenarios' authors on the rig's source
    people: seed.people ?? [{ name: "Alice", ids: [`${provider}:u-alice`] }, { name: "Bob", ids: [`${provider}:u-bob`] }],
    ...(seed.bindings ? { bindings: seed.bindings } : {}),
  });
  writeFileSync(join(dir, "credentials", "provider_fake"), "sk-fake-model-key-0000000000\n");

  const env: NodeJS.ProcessEnv = {
    ...Object.fromEntries(HOST_ENV.filter((name) => process.env[name] !== undefined).map((name) => [name, process.env[name]])),
    HOME: home,
    ABOX_HARNESS: HARNESS_ID,
    ABOX_AGENTD_GIT_REMOTE: join(dir, "{owner}__{name}.git"),
    ABOX_AGENTD_CONFIG: join(dir, "config.json"),
    ABOX_AGENTD_STATE: state,
    ABOX_AGENTD_WORKSPACE: workspace,
    ABOX_AGENTD_REPOS: join(dir, "repos"),
    ABOX_AGENTD_WORKSPACE_SOCKET: join(dir, "ws.sock"),
    ABOX_AGENTD_PROMPTS: join(repoRoot, "config", "prompts"),
    ABOX_AGENTD_STANDBY: join(dir, "STANDBY"),
    ABOX_AGENTD_RESTART_OWED: join(dir, "restart-owed"),
    ABOX_CONTROL_SOCKET: join(dir, "ctl.sock"),
    ABOX_REPO_ENV_DIR: join(dir, "repo-env"),
    ABOX_PROXY_ENV: join(dir, "proxy", "env"),
    ABOX_CAPACITY_FILE: join(dir, "capacity.json"),
    ABOX_MEMINFO: join(dir, "meminfo"),
    ABOX_AGENTD_TICK_MS: "25",
    ABOX_AGENTD_DISCOVERY_EVERY_TICKS: "1",
    ABOX_AGENTD_TRIAGE_TIMEOUT_MS: "5000",
    ABOX_SVC_DIR: join(dir, "svc"),
    CREDENTIALS_DIRECTORY: join(dir, "credentials"),
    ...(seed.others ? { ABOX_HARNESSES: [`${HARNESS_ID}:${HARNESS_ID}`, ...seed.others.map((o) => `${o.id}:${o.alias}`)].join(",") } : {}),
  };

  // the workspace helper's environment is its unit's, never agentd's: no ABOX_*; the setup and tests mark MARKS_DIR
  const helperEnv: NodeJS.ProcessEnv = { ...env, MARKS_DIR: marks };
  delete helperEnv.CREDENTIALS_DIRECTORY;
  for (const name of Object.keys(helperEnv)) if (name.startsWith("ABOX_")) delete helperEnv[name];
  const helper = listenHelper(join(dir, "ws.sock"), { root: workspace, env: helperEnv, localRemotes: true });

  const events = fakeEvents(seed.events);
  const host = fakeRepoHost(seed.host);
  const harness = fakeAgentHarness({ work: implement(), ...seed.harness });
  // the sockets beside ws.sock (macOS allows 104 bytes a socket path)
  const servers = [
    await serveFake(join(dir, "ev.sock"), EVENT_ROUTES, events, new Set(["retry", "repos", "threads"])),
    await serveFake(join(dir, "rh.sock"), HOST_ROUTES, host, new Set(["names", "repos", "managed"])),
    await serveFake(join(dir, "ah.sock"), HARNESS_ROUTES, harness),
  ];
  const others: Record<string, FakeAgentHarness> = {};
  const otherSockets: Record<string, string> = {};
  for (const [i, other] of (seed.others ?? []).entries()) {
    const fake = fakeAgentHarness({ work: implement(), ...other.seed });
    const socket = join(dir, `ah${i + 2}.sock`);
    others[other.id] = fake;
    otherSockets[other.id] = socket;
    servers.push(await serveFake(socket, HARNESS_ROUTES, fake));
  }
  writeProviders(env.ABOX_SVC_DIR as string, {
    "agent-harness-1": { [HARNESS_ID]: join(dir, "ah.sock"), ...otherSockets },
    "trigger-1": { [provider]: join(dir, "ev.sock") },
    "repo-host-1": { [provider]: join(dir, "rh.sock") },
  });
  t.after(() => {
    for (const server of servers) {
      server.closeAllConnections();
      server.close();
    }
    helper.close();
    rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  });
  return { dir, env, state, origin, events, host, harness, others };
}

/** The providers' folder as abox's socket units make it (`SVC/SLUG/ID.sock`), each a link to its socket. */
function writeProviders(svc: string, providers: Record<string, Record<string, string>>): void {
  const next = `${svc}.new`;
  rmSync(next, { recursive: true, force: true });
  for (const [slug, sockets] of Object.entries(providers)) {
    mkdirSync(join(next, slug), { recursive: true });
    for (const [id, socket] of Object.entries(sockets)) symlinkSync(socket, join(next, slug, `${id}.sock`));
  }
  rmSync(svc, { recursive: true, force: true });
  renameSync(next, svc);
}

/** A query as an argument: a name given more than once is a list (`lists`' names always are). */
function queryOf(params: URLSearchParams, lists: ReadonlySet<string>): Json {
  const arg: Json = {};
  for (const [name, value] of params) {
    const had = arg[name];
    arg[name] = had === undefined ? (lists.has(name) ? [value] : value) : [...(Array.isArray(had) ? had : [had]), value];
  }
  return arg;
}

async function bodyOf(req: IncomingMessage): Promise<Json> {
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  const text = Buffer.concat(chunks).toString("utf8").trim();
  return text === "" ? {} : (JSON.parse(text) as Json);
}

/** An error's status and body as the contract's provider answers it (a harness's kind, a host's `status`). */
function refusal(e: unknown): [number, Json] {
  if (e instanceof HarnessError) return [HARNESS_ERROR_STATUS[e.kind], { error: e.message, kind: e.kind }];
  const { status, kind } = e as { status?: unknown; kind?: unknown };
  return [typeof status === "number" ? status : 500, { error: String(e), kind: typeof kind === "string" ? kind : "transient" }];
}

/** A contract's fake served over HTTP on `socket`: its routes to its methods, as its own `node fake.ts SOCKET` does. */
function serveFake(socket: string, routes: Record<string, string>, fake: object, lists: ReadonlySet<string> = new Set()): Promise<Server> {
  const methods = fake as Record<string, (arg: Json) => Promise<unknown>>;
  const server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://fake");
      const method = routes[`${req.method} ${url.pathname}`];
      let answer: [number, unknown] = [404, { error: `${req.method} ${url.pathname} is not an operation` }];
      if (method) {
        try {
          answer = [200, await methods[method]?.(req.method === "GET" ? queryOf(url.searchParams, lists) : await bodyOf(req))];
        } catch (e) {
          answer = refusal(e);
        }
      }
      const data = JSON.stringify(answer[1]);
      res.writeHead(answer[0], { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) });
      res.end(data);
    })();
  });
  return new Promise((resolve) => server.listen(socket, () => resolve(server)));
}

/** One `agentd --once` (its output shown with DEBUG_E2E). */
export function runAgentd(rig: ContractsRig, args: string[] = ["--once"]): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(process.execPath, [agentdBuild, ...args], { env: rig.env, encoding: "utf8", timeout: 30_000, maxBuffer: 16 * 1024 * 1024 }, (error, stdout, stderr) => {
      const [out, err] = [stdout ?? "", stderr ?? ""];
      if (process.env.DEBUG_E2E) process.stderr.write(`--- agentd ${args.join(" ")} ---\n${out}${err}\n`);
      const code = error ? (typeof (error as { code?: unknown }).code === "number" ? (error as { code: number }).code : 1) : 0;
      resolve({ code, out, err: error ? `${err}\n${error.message}` : err });
    });
  });
}

/** `agentd --once` until `predicate` holds, at most `maxTicks` times; each run must exit 0. */
export async function runUntil(rig: ContractsRig, predicate: () => boolean, maxTicks = 12): Promise<void> {
  for (let i = 0; i < maxTicks; i += 1) {
    const run = await runAgentd(rig);
    assert.equal(run.code, 0, `${run.err}\n${run.out}`);
    if (predicate()) return;
  }
}

/** agentd's state.json; `active` (not enumerable) the oldest run in flight, or null. */
export function currentState(rig: ContractsRig): Record<string, any> {
  const file = join(rig.state, "state.json");
  const state = existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as Record<string, any>) : {};
  const active = Array.isArray(state.runs) ? (state.runs[0] ?? null) : null;
  Object.defineProperty(state, "active", { value: active, enumerable: false, configurable: true, writable: true });
  return state;
}

/** A branch's files in the origin (what the core pushed). */
export function originFile(rig: ContractsRig, branch: string, path: string): string {
  return git(["show", `${branch}:${path}`], rig.origin);
}
