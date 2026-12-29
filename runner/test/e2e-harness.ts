import "./isolate-host.js";
import assert from "node:assert/strict";
import { execFile, execFileSync, spawn, type ChildProcess, type SpawnOptions } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";

import { afterEach, before, beforeEach } from "node:test";

// GitHub's server (the github extension's service, extensions/github/src/server.ts), started in this process for each
// agentd a harness runs: agentd finds its sockets in the harness's providers' folder (ABOX_SVC_DIR), as on a box
import { PatTokens } from "../../extensions/github/src/auth/token.ts";
import type { TokenSource } from "../../extensions/github/src/api/types.ts";
import { AppTokens, type AppMinter } from "../../extensions/github/src/auth/app-tokens.ts";
import { serve, type Serving } from "../../extensions/github/src/serve/serve.ts";
// OpenCode's harness (the opencode extension's service, extensions/opencode/src/server.ts): agent-harness@1 on its
// socket, over the fake OpenCode server agentd's environment names (ABOX_HARNESS_URL), started like GitHub's
import type { AgentHarness, AskRequest } from "../../contracts/agent-harness@1/types.ts";
import { inprocOpenCode } from "../../extensions/opencode/src/adapter.ts";
import { loadClient, makeClient } from "../../extensions/opencode/src/opencode.ts";
import { serve as serveHarness, type Serving as HarnessServing } from "../../contracts/agent-harness@1/serve.ts";
import { errorMessage } from "../../extensions/opencode/src/server.ts";

import { type HandoffScript, scriptHandoffs } from "./e2e-handoff.js";
import { countAgentdStart, disposeHarness, goldens as registerGoldens, registerHarness } from "./e2e-golden.js";
import { listenHelper } from "./workspace-server.js";
// Each fake lives with the extension it stands in for
import { FAKE_PAT, fakeGitHub } from "../../extensions/github/test/fake-github.ts";
import { type FakeCost, type FakeServer, PASSWORD, startFakeServer } from "../../extensions/opencode/test/fake-opencode.ts";
export {
  EXPLORE_ANSWER, type FakeCost, type FakeLeadTurn, type FakeServer, NEEDS_INFO, PASSWORD, startFakeServer, VERDICT,
} from "../../extensions/opencode/test/fake-opencode.ts";

import { agentdBuild, agentdSrc, buildAgentd, repoRoot, runnerDir, tsxBin } from "./e2e-build.js";
export { agentdSrc, repoRoot, runnerDir, tsxBin };
/** The model key agentd reads from its credentials (a provider_ID file) and masks wherever it shows. */
export const MODEL_KEY = "sk-test-model-key-1234567890";

/** Reset before every test, so goldens never depend on test order. */
export const scenario = { commentId: 1000, stampMs: Date.now() };

/** The warning `setState` logs for a change its task table does not have (`daemon/threads.ts`). */
export const TABLE_WARNING = "a task's change is not in its table";
/** agentd's log lines with it, said during the test (its `--once` runs: `execAgentd`). */
const tableWarnings: string[] = [];

/** Each e2e test fails when agentd logged a change its task table does not have. */
function watchTable(): void {
  beforeEach(() => {
    tableWarnings.length = 0;
  });
  afterEach(() => {
    const said = tableWarnings.splice(0);
    if (said.length > 0) throw new Error(`agentd logged "${TABLE_WARNING}":\n${said.join("\n")}`);
  });
}

/** An e2e file that records no goldens (what it checks is agentd's composition, not what GitHub sees): agentd built. */
export function noGoldens(): void {
  before(buildAgentd);
  watchTable();
}

export function goldens(options: { byRepository?: boolean; byRun?: boolean } = {}): void {
  before(buildAgentd);
  watchTable();
  registerGoldens(() => {
    scenario.commentId = 1000;
    scenario.stampMs = Date.now();
  }, options);
}

export function writeExecutable(path: string, body: string): void {
  writeFileSync(path, body, { mode: 0o755 });
  chmodSync(path, 0o755);
}

export function readJson<T>(path: string, fallback: T): T {
  if (!existsSync(path)) return fallback;
  return JSON.parse(readFileSync(path, "utf8")) as T;
}

export function writeJson(path: string, value: unknown): void {
  writeFileSync(path, `${JSON.stringify(value, null, 2)}\n`);
}

export function git(args: string[], cwd: string, extraEnv: NodeJS.ProcessEnv = {}): string {
  return execFileSync("git", args, {
    cwd,
    encoding: "utf8",
    env: { ...process.env, GIT_TERMINAL_PROMPT: "0", ...extraEnv },
  });
}

export interface Harness {
  dir: string;
  bin: string;
  /** agentd's environment: no GitHub token, no FAKE_GH_DIR; the gh on its PATH fails (abox runs none). */
  env: NodeJS.ProcessEnv;
  /** Slot 0's worktree `o__r@0` (every slot a worktree). */
  workspace: string;
  /** The clone every slot's worktree shares, `o__r`: never a slot. */
  clone: string;
  repo: string;
  origin: string;
  state: string;
  /**
   * agentd's providers' folder (ABOX_SVC_DIR, a box's /run/abox-svc): trigger@1 and repo-host@1 from GitHub's server,
   * provider `github` (`writeProviders`).
   */
  svc: string;
  github: GitHubSide;
  /** OpenCode's harness: its socket (agent-harness-1/opencode.sock in `svc` links to it), its server while agentd runs. */
  opencode: { socket: string; log: string[]; live: { count: number; serving: Promise<HarnessServing> } | null; steer?: "now" | "turn" } & HandoffScript & {
    /**
     * The interpreter's answers (`purpose: "interpret"`): a list taken in order (the last repeats), or a
     * function of the request; none: `{"messages":[]}` (each message a steer). Never a model. `interpreted`: each
     * request, in order.
     */
    interpret?: string[] | ((body: AskRequest) => string);
    interpreted?: AskRequest[];
  };
  dispose(): void;
}

/**
 * GitHub's server of a harness (extensions/github/src/server.ts `serve`), in this process: started with the first
 * agentd the harness runs and closed with the last one running (`runAgentd`, `spawnAgentd`), so each agentd start
 * meets a server that has asked GitHub nothing yet.
 */
export interface GitHubSide {
  /** Its two sockets (the providers' folder links to them: `writeProviders`). */
  events: string;
  repoHost: string;
  /** The fake GitHub API's fixtures and records (it answers in this process, `fakeGitHub`): the harness's folder. */
  dir: string;
  /** The personal access token the server's calls carry (PAT mode). */
  token: string;
  /** App mode (e2e-app.test.ts): the fake App (typed, in this process), and the App's refusal window (ms; its default unset). */
  app?: { app: AppMinter; repoRetryMs?: number };
  /** Every line the server logged, JSON (its requests', the App's own warnings). */
  log: string[];
  /** The server while an agentd of the harness runs, and how many do. */
  live: { count: number; serving: Promise<Serving> } | null;
}

/** The harnesses by their providers' folder: an agentd's environment names its harness's GitHub server. */
// OpenCode's client, loaded once (OPENCODE_CLIENT_MODULE: the runner's devDependency, test/isolate-host.ts)
const OPENCODE_CLIENT = await loadClient();
const HARNESSES = new Map<string, Harness>();

function serveGitHub(side: GitHubSide): Promise<Serving> {
  const log = (event: Record<string, unknown>): void => void side.log.push(JSON.stringify(event));
  const tokens: TokenSource = side.app
    ? new AppTokens({ app: side.app.app, log, ...(side.app.repoRetryMs !== undefined ? { repoRetryMs: side.app.repoRetryMs } : {}) })
    : new PatTokens(side.token);
  return serve({ events: side.events, repoHost: side.repoHost, tokens, log, fetch: fakeGitHub(side.dir) });
}

/**
 * The GitHub server of the harness `env` belongs to (its ABOX_SVC_DIR), started for one agentd: its `release` closes it
 * once no agentd of the harness runs. Null for an environment of no harness.
 */
function githubFor(env: NodeJS.ProcessEnv | undefined): { ready: Promise<unknown>; release: () => Promise<void> } | null {
  const h = env?.ABOX_SVC_DIR ? HARNESSES.get(env.ABOX_SVC_DIR) : undefined;
  if (!h) return null;
  const side = h.github;
  side.live ??= { count: 0, serving: serveGitHub(side) };
  const live = side.live;
  live.count += 1;
  let released = false;
  return {
    ready: live.serving,
    release: async () => {
      if (released) return;
      released = true;
      live.count -= 1;
      if (live.count > 0) return;
      if (side.live === live) side.live = null;
      await (await live.serving.catch(() => null))?.close();
    },
  };
}

/**
 * OpenCode's harness of the harness `env` belongs to, started for one agentd as GitHub's is: each request reaches the fake
 * OpenCode server agentd's environment names now (`connect`), with the password it holds, through the opencode
 * extension's adapter, one per server (it keeps the sessions it read).
 */
function opencodeFor(env: NodeJS.ProcessEnv | undefined): { ready: Promise<unknown>; release: () => Promise<void> } | null {
  const h = env?.ABOX_SVC_DIR ? HARNESSES.get(env.ABOX_SVC_DIR) : undefined;
  if (!h) return null;
  const side = h.opencode;
  const adapters = new Map<string, AgentHarness>();
  const harness = (): AgentHarness => {
    const url = h.env.ABOX_HARNESS_URL ?? "";
    const password = h.env.OPENCODE_SERVER_PASSWORD ?? "";
    const key = `${url} ${password}`;
    let adapter = adapters.get(key);
    if (!adapter) {
      adapter = inprocOpenCode(makeClient(OPENCODE_CLIENT, url, password), { log: (event) => void side.log.push(JSON.stringify(event)) });
      // a test may set when a steer reaches the model (health's `steer`); OpenCode's own answer is "now"
      const health = adapter.health.bind(adapter);
      adapter.health = async () => ({ ...(await health()), ...(side.steer ? { steer: side.steer } : {}),
        ...(side.reminder ? { reminder: side.reminder } : {}) });
      scriptHandoffs(adapter, side);
      // the interpreter answers as the test scripts it; abox's own ask goes to the adapter
      const ask = adapter.ask.bind(adapter);
      adapter.ask = async (body, call) => {
        if (body.purpose !== "interpret") return await ask(body, call);
        (side.interpreted ??= []).push(body);
        const script = side.interpret;
        const text = typeof script === "function" ? script(body) : script !== undefined && script.length > 0 ? (script.length > 1 ? script.shift()! : script[0]!) : '{"messages":[]}';
        return { text, model: body.model, costUSD: 0, unpriced: true };
      };
      adapters.set(key, adapter);
    }
    return adapter;
  };
  side.live ??= { count: 0, serving: serveHarness({ socket: side.socket, log: (event) => void side.log.push(JSON.stringify(event)),
    errorText: errorMessage, get harness() { return harness(); }, get secrets() { return [h.env.OPENCODE_SERVER_PASSWORD ?? ""]; } }) };
  const live = side.live;
  live.count += 1;
  let released = false;
  return {
    ready: live.serving,
    release: async () => {
      if (released) return;
      released = true;
      live.count -= 1;
      if (live.count > 0) return;
      if (side.live === live) side.live = null;
      await (await live.serving.catch(() => null))?.close();
    },
  };
}

/** Both providers of a harness for one agentd: GitHub's and OpenCode's. */
function providersFor(env: NodeJS.ProcessEnv | undefined): { ready: Promise<unknown>; release: () => Promise<void> } | null {
  const github = githubFor(env);
  const opencode = opencodeFor(env);
  if (!github && !opencode) return null;
  return {
    ready: Promise.all([github?.ready, opencode?.ready]),
    release: async () => {
      await github?.release();
      await opencode?.release();
    },
  };
}

/** What GitHub's server of `h` logged (the App's warnings are the server's, not agentd's). */
export function githubLog(h: Harness): string {
  return h.github.log.join("\n");
}

/** A developer's ABOX_* or OPENCODE_* setting must never reach agentd; ABOX_INSTANCE is isolate-host's. */
export const HOST_ENV = ["PATH", "LANG", "LC_ALL", "TMPDIR", "TZ", "NODE_OPTIONS", "ABOX_INSTANCE"];

export function hostEnv(): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {};
  for (const name of HOST_ENV) if (process.env[name] !== undefined) env[name] = process.env[name];
  return env;
}

export function harness(options: { test?: string[] } = {}): Harness {
  const dir = mkdtempSync(join(tmpdir(), "agentd-v4-"));
  const bin = join(dir, "bin");
  const state = join(dir, "state");
  const workspaceRoot = join(dir, "workspace");
  const workspace = join(workspaceRoot, "o__r@0");
  const origin = join(dir, "o__r.git");
  // the service account's home: agentd's git never sees PATH entries inside it
  const home = join(dir, "home");
  mkdirSync(home, { recursive: true });
  mkdirSync(bin, { recursive: true });
  mkdirSync(state, { recursive: true });
  mkdirSync(workspaceRoot, { recursive: true });
  const repos = join(dir, "repos");

  git(["init", "--bare", "-b", "main", origin], dir);
  const seed = join(dir, "seed");
  git(["clone", origin, seed], dir);
  writeFileSync(join(seed, "README.md"), "# test repo\n");
  git(["add", "-A"], seed);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial"], seed);
  git(["push", "origin", "main"], seed);

  // GitHub's server calls the fake API in this process (`fakeGitHub`); a gh on agentd's PATH fails, so nothing reaches a
  // real one
  writeExecutable(join(bin, "gh"), '#!/bin/sh\necho "abox runs no gh" >&2\nexit 1\n');

  writeJson(join(dir, "issues.json"), [
    {
      number: 1,
      title: "Add a feature",
      labels: [],
      state: "OPEN",
      updatedAt: "now",
      url: "https://github.com/o/r/issues/1",
    },
  ]);
  writeJson(join(dir, "view.json"), {
    number: 1,
    title: "Add a feature",
    body: "Create feature.txt containing the word implemented.",
    labels: [],
    state: "OPEN",
    updatedAt: "now",
    url: "https://github.com/o/r/issues/1",
    author: { login: "alice" },
    comments: [],
  });
  writeJson(join(dir, "prs.json"), []);
  writeJson(join(dir, "labels.json"), []);

  writeJson(join(dir, "config.json"), {
    schema_version: 4,
    repos: [
      {
        slug: "o/r",
        base: "main",
        setup: ['touch "$FAKE_GH_DIR/setup-ran"'],
        test: options.test ?? ['test -f feature.txt && touch "$FAKE_GH_DIR/test-ran"'],
        timeout_min: 5,
        enabled: true,
      },
    ],
    extensions: { opencode: { models: { default: "deepseek/deepseek-flash", small: "deepseek/deepseek-flash" } } },
    limits: { max_cost_per_run_usd: 1 },
    // who may act: the scenarios' people on GitHub, the inbox source and the chat source; mallory is not listed
    people: [
      { name: "Alice", ids: ["github:alice", "inbox:alice", "chat:u-alice"] },
      { name: "Bob", ids: ["github:bob"] },
      { name: "Carol", ids: ["github:carol"] },
    ],
  });

  const env: NodeJS.ProcessEnv = {
    ...hostEnv(),
    HOME: home,
    PATH: `${bin}:${process.env.PATH ?? ""}`,
    // a closed port: a dry run must not reach an OpenCode server
    ABOX_HARNESS_URL: "http://127.0.0.1:9",
    ABOX_AGENTD_GIT_REMOTE: join(dir, "{owner}__{name}.git"),
    ABOX_AGENTD_CONFIG: join(dir, "config.json"),
    // the box's harness, as the apply renders it into agentd's unit
    ABOX_HARNESS: "opencode",
    ABOX_AGENTD_STATE: state,
    ABOX_AGENTD_WORKSPACE: workspaceRoot,
    ABOX_AGENTD_REPOS: repos,
    ABOX_AGENTD_WORKSPACE_SOCKET: join(dir, "ws.sock"),
    ABOX_AGENTD_PROMPTS: join(repoRoot, "config", "prompts"),
    ABOX_AGENTD_STANDBY: join(dir, "STANDBY"),
    ABOX_AGENTD_RESTART_OWED: join(dir, "restart-owed"),
    ABOX_CONTROL_SOCKET: join(dir, "ctl.sock"),
    ABOX_REPO_ENV_DIR: join(dir, "repo-env"),
    ABOX_PROXY_ENV: join(dir, "proxy", "env"),
    ABOX_CAPACITY_FILE: join(dir, "capacity.json"),
    ABOX_MEMINFO: join(dir, "meminfo"),
    // one tick for every e2e agentd (at 1 ms the tests are flaky; at 10 they take as long as at 25)
    ABOX_AGENTD_TICK_MS: "25",
    ABOX_AGENTD_DISCOVERY_EVERY_TICKS: "1",
    ABOX_AGENTD_TRIAGE_TIMEOUT_MS: "5000",
    ABOX_SVC_DIR: join(dir, "svc"),
    CREDENTIALS_DIRECTORY: join(dir, "credentials"),
  };
  mkdirSync(join(dir, "credentials"), { recursive: true });
  writeFileSync(join(dir, "credentials", "provider_deepseek"), MODEL_KEY + "\n");
  // the sockets beside ws.sock (macOS allows 104 bytes a socket path)
  const github: GitHubSide = {
    events: join(dir, "ev.sock"),
    repoHost: join(dir, "rh.sock"),
    dir,
    token: FAKE_PAT,
    log: [],
    live: null,
  };
  writeProviders(env.ABOX_SVC_DIR as string, { "trigger-1": { github: github.events }, "repo-host-1": { github: github.repoHost } });
  // the workspace helper's own environment: a box's comes from its unit, never from agentd's; the repositories'
  // setup and test commands write their marks in FAKE_GH_DIR
  const helperEnv: NodeJS.ProcessEnv = { ...env, FAKE_GH_DIR: dir };
  delete helperEnv.CREDENTIALS_DIRECTORY;
  for (const name of Object.keys(helperEnv)) if (name.startsWith("ABOX_")) delete helperEnv[name];
  const helper = listenHelper(join(dir, "ws.sock"), {
    root: workspaceRoot,
    env: helperEnv,
    // agentd's remote is the test remote (ABOX_AGENTD_GIT_REMOTE): the agents' origin names that local repository
    localRemotes: true,
  });
  let disposed = false;
  const h: Harness = {
    dir,
    bin,
    env,
    workspace,
    clone: join(workspaceRoot, "o__r"),
    repo: join(repos, "o__r.git"),
    origin,
    state,
    svc: env.ABOX_SVC_DIR as string,
    github,
    opencode: { socket: join(dir, "oc.sock"), log: [], live: null },
    dispose: () => {
      if (disposed) return;
      disposed = true;
      HARNESSES.delete(h.svc);
      const live = github.live;
      github.live = null;
      void live?.serving.then((serving) => serving.close(), () => undefined);
      const harnessLive = h.opencode.live;
      h.opencode.live = null;
      void harnessLive?.serving.then((serving) => serving.close(), () => undefined);
      disposeHarness(h, () => {
        helper.close();
        rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }); // a server closing (void above) may still write a file
      });
    },
  };
  HARNESSES.set(h.svc, h);
  registerHarness(h);
  return h;
}

/**
 * agentd's providers' folder as abox's socket units make it (`/run/abox-svc/SLUG/ID.sock`), made again: each provider
 * of each contract slug a link to its socket (the GitHub server's, a test's own; a link to none is a provider that does
 * not answer). A slug with no provider is an empty folder.
 */
export function writeProviders(svc: string, given: Record<string, Record<string, string>>): void {
  // the harness is OpenCode's (beside the folder: the harness's oc.sock) unless a test names its own
  const providers = { "agent-harness-1": { opencode: join(dirname(svc), "oc.sock") }, ...given };
  // built beside and swapped in: a running agentd sees no folder or the whole set, never a harness without its repo host
  const next = `${svc}.new`;
  rmSync(next, { recursive: true, force: true });
  for (const [slug, sockets] of Object.entries(providers)) {
    mkdirSync(join(next, slug), { recursive: true });
    for (const [id, socket] of Object.entries(sockets)) symlinkSync(socket, join(next, slug, `${id}.sock`));
  }
  rmSync(svc, { recursive: true, force: true });
  renameSync(next, svc);
}

export function setIssueState(h: Harness, state: "OPEN" | "CLOSED"): void {
  const view = readJson<Record<string, any>>(join(h.dir, "view.json"), {});
  view.state = state;
  writeJson(join(h.dir, "view.json"), view);
  const issues = readJson<Array<Record<string, any>>>(join(h.dir, "issues.json"), []);
  for (const issue of issues) issue.state = state;
  writeJson(join(h.dir, "issues.json"), issues);
}

export function triageSessionCount(server: FakeServer): number {
  return [...server.sessions.values()].filter((session) => session.agent === "triage").length;
}

/**
 * Answers issue 1's triage rounds with `/abox` replies (each one question open: the reply is its answer, the
 * round closes and triage runs again) until `triages` triage sessions ran, each ended (a round, or the block).
 */
export async function answerRounds(h: Harness, server: FakeServer, triages: number): Promise<void> {
  await runUntil(h, () => triageSessionCount(server) > 0 && currentState(h).active === null, 8);
  for (let n = triageSessionCount(server); n < triages; n += 1) {
    // the exact form: free text, one question open, goes to the interpreter first
    mention(h, 1, `/abox ${followedThread(h, "o/r#1")?.round?.open?.[0] ?? 1}: answer ${n}`);
    await runUntil(h, () => triageSessionCount(server) === n + 1 && currentState(h).active === null, 12);
  }
}

export function leadSessionCount(server: FakeServer): number {
  return [...server.sessions.values()].filter((session) => session.agent === "lead").length;
}

export function setPullState(
  h: Harness,
  number: number,
  state: "OPEN" | "CLOSED" | "MERGED",
  mergedAt?: string,
): void {
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  for (const pr of prs) {
    if (pr.number !== number) continue;
    pr.state = state;
    if (mergedAt) pr.mergedAt = mergedAt;
  }
  writeJson(join(h.dir, "prs.json"), prs);
}

export function labelSet(h: Harness): Set<string> {
  const issues = readJson<Array<Record<string, any>>>(join(h.dir, "issues.json"), []);
  return new Set(
    ((issues[0]?.labels as Array<{ name: string }> | undefined) ?? []).map((label) => label.name),
  );
}

export function nextStamp(): string {
  scenario.stampMs = Math.max(Date.now(), scenario.stampMs + 1000);
  return new Date(scenario.stampMs).toISOString();
}

/**
 * Without a mention cursor the first poll only baselines to "now", so an earlier fixture comment never counts. Seeded
 * in the core's cursor for GitHub (`sources.github.cursor`, GitHub's format: github/cursor.ts); a repository it already
 * has keeps its `since`.
 */
export function seedMentionCursor(h: Harness, repo: string, sinceMs: number): void {
  const file = join(h.state, "state.json");
  const state = readJson<Record<string, any>>(file, {
    schema_version: 1,
    updated_at: new Date().toISOString(),
    last_repo: null,
    server_instances: {},
    runs: [],
  });
  state.mentions ??= { processed: {}, pending: [], throttle: {} };
  const kept = state.sources?.github?.cursor;
  const cursor = (typeof kept === "string" ? JSON.parse(kept) : { v: 1, since: {} }) as { v: 1; since: Record<string, string> };
  if (!cursor.since[repo]) cursor.since[repo] = new Date(sinceMs).toISOString();
  state.sources = { ...state.sources, github: { cursor: JSON.stringify(cursor) } };
  writeJson(file, state);
}

export interface MentionOptions {
  author?: string;
  association?: string;
  /** Who edited it since, the newest edit first (the fake GitHub's `editsOf`). */
  edits?: string[];
  repo?: string;
  inline?: { path: string; line?: number };
  at?: string;
  /** False leaves the repo without a cursor (first-sight tests). */
  seed?: boolean;
}

export function streamFile(h: Harness, repo: string, stream: "issues" | "pulls"): string {
  return join(h.dir, `stream-${stream}-${repo.replace(/[^A-Za-z0-9]+/g, "_")}.json`);
}

export function mention(
  h: Harness,
  issue: number,
  text: string,
  options: MentionOptions = {},
): { id: number; at: string } {
  const repo = options.repo ?? "o/r";
  const id = scenario.commentId++;
  const at = options.at ?? nextStamp();
  const stream = options.inline ? "pulls" : "issues";
  const comment = {
    id,
    body: text,
    author_association: options.association ?? "OWNER",
    user: { login: options.author ?? "alice" },
    created_at: at,
    updated_at: at,
    ...(options.edits ? { edits: options.edits } : {}),
    ...(options.inline
      ? {
          pull_request_url: `https://api.github.com/repos/${repo}/pulls/${issue}`,
          path: options.inline.path,
          line: options.inline.line ?? 1,
        }
      : { issue_url: `https://api.github.com/repos/${repo}/issues/${issue}` }),
  };
  const file = streamFile(h, repo, stream);
  writeJson(file, [...readJson<unknown[]>(file, []), comment]);
  if (options.seed !== false) seedMentionCursor(h, repo, Date.parse(at) - 60_000);
  return { id, at };
}

export function editMention(h: Harness, repo: string, stream: "issues" | "pulls", id: number, text: string): void {
  const file = streamFile(h, repo, stream);
  const items = readJson<Array<Record<string, any>>>(file, []);
  for (const item of items) {
    if (item.id !== id) continue;
    item.body = text;
    item.updated_at = nextStamp();
  }
  writeJson(file, items);
}

export function reactions(h: Harness): string[] {
  const file = join(h.dir, "reactions.txt");
  return existsSync(file) ? readFileSync(file, "utf8").split("\n").filter(Boolean) : [];
}

export function issueComments(h: Harness): string {
  const file = join(h.dir, "comments.txt");
  return existsSync(file) ? readFileSync(file, "utf8") : "";
}

/** Every text abox showed on issue `number` (or on any): its comments as posted. */
export function shownOn(h: Harness, number?: number): string {
  return number === undefined ? issueComments(h) : commentsOn(h, number);
}

export function commentsOn(h: Harness, number: number): string {
  const file = join(h.dir, "comment-targets.txt");
  const parts = (existsSync(file) ? readFileSync(file, "utf8") : "").split(/\u0001TARGET (\d+)\u0001\n/);
  let out = "";
  for (let i = 1; i < parts.length; i += 2) if (Number(parts[i]) === number) out += `${parts[i + 1] ?? ""}\n`;
  return out;
}

export function pullComments(h: Harness): string {
  const file = join(h.dir, "pr-comments.txt");
  return existsSync(file) ? readFileSync(file, "utf8") : "";
}

export function currentState(h: Harness): Record<string, any> {
  const state = readJson<Record<string, any>>(join(h.state, "state.json"), {});
  // `active`: the oldest run in flight, or null. Not enumerable, so writing the state back writes `runs` only.
  const active = Array.isArray(state.runs) ? (state.runs[0] ?? null) : null;
  Object.defineProperty(state, "active", { value: active, enumerable: false, configurable: true, writable: true });
  return state;
}

/** The core's record of a thread (state.json `threads`, keyed by GitHub's source name and the issue `o/r#N`). */
export function threadRecord(h: Harness, thread: string): Record<string, any> | undefined {
  return currentState(h).threads?.[`github:${thread}`];
}

/** The thread while the core follows it (it claimed it or recorded its change); undefined once it dropped it. */
export function followedThread(h: Harness, thread: string): Record<string, any> | undefined {
  const record = threadRecord(h, thread);
  return record && (record.rounds > 0 || record.change !== undefined) ? record : undefined;
}

export function currentStatus(h: Harness): Record<string, any> {
  return readJson<Record<string, any>>(join(h.state, "status.json"), {});
}

/** The ledger's complete lines: a poll while agentd appends can read a half-written line. */
export function ledgerEvents(h: Harness): Array<Record<string, any>> {
  const file = join(h.state, "runs.jsonl");
  if (!existsSync(file)) return [];
  const text = readFileSync(file, "utf8");
  return text
    .slice(0, text.lastIndexOf("\n") + 1)
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line) as Record<string, any>);
}

export function cleanup(t: { after: (fn: () => void | Promise<void>) => void }, h: Harness, server?: FakeServer): void {
  t.after(async () => {
    if (server) await server.close();
    h.dispose();
  });
}

export function addRepo(
  h: Harness,
  slug: string,
  issues: Array<Record<string, any>>,
  views: Record<number, Record<string, any>>,
): { origin: string; workspace: string; key: string } {
  const name = slug.replace("/", "__");
  const key = slug.replace(/[^A-Za-z0-9]+/g, "_");
  const origin = join(h.dir, `${name}.git`);
  const seed = join(h.dir, `seed-${name}`);
  git(["init", "--bare", "-b", "main", origin], h.dir);
  git(["clone", origin, seed], h.dir);
  writeFileSync(join(seed, "README.md"), `# ${slug}\n`);
  git(["add", "-A"], seed);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "initial"], seed);
  git(["push", "origin", "main"], seed);
  const workspace = join(h.dir, "workspace", `${name}@0`);

  writeJson(join(h.dir, `issues-${key}.json`), issues);
  writeJson(join(h.dir, `prs-${key}.json`), []);
  writeJson(join(h.dir, `labels-${key}.json`), []);
  for (const [number, view] of Object.entries(views)) {
    writeJson(join(h.dir, `view-${number}-${key}.json`), view);
  }

  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.repos = config.repos ?? [];
  config.repos.push({
    slug,
    base: "main",
    setup: [`touch "$FAKE_GH_DIR/setup-ran-${key}"`],
    test: [`test -f feature.txt && touch "$FAKE_GH_DIR/test-ran-${key}"`],
    timeout_min: 5,
    enabled: true,
  });
  writeJson(join(h.dir, "config.json"), config);
  return { origin, workspace, key };
}

export async function runAgentd(env: NodeJS.ProcessEnv, args: string[]): Promise<{ code: number; out: string; err: string }> {
  countAgentdStart();
  const github = providersFor(env);
  try {
    await github?.ready;
    return await execAgentd(env, args);
  } finally {
    await github?.release();
  }
}

function execAgentd(env: NodeJS.ProcessEnv, args: string[]): Promise<{ code: number; out: string; err: string }> {
  return new Promise((resolve) => {
    execFile(
      process.execPath,
      [agentdBuild, ...args],
      { env, encoding: "utf8", timeout: 30_000, maxBuffer: 16 * 1024 * 1024 },
      (error, stdout, stderr) => {
        const out = stdout ?? "";
        const err = stderr ?? "";
        if (out.includes(TABLE_WARNING) || err.includes(TABLE_WARNING)) tableWarnings.push(...`${out}\n${err}`.split("\n").filter((line) => line.includes(TABLE_WARNING)));
        if (process.env.DEBUG_E2E) {
          process.stderr.write(`--- agentd ${args.join(" ")} ---\n${out}${err}\n`);
        }
        if (error) {
          const code = typeof (error as { code?: unknown }).code === "number" ? (error as { code: number }).code : 1;
          resolve({ code, out, err: `${err}\n${error.message}` });
        } else {
          resolve({ code: 0, out, err });
        }
      },
    );
  });
}

/**
 * agentd as a daemon. Its GitHub server listens before agentd's first request reaches it: `serve` binds both sockets
 * within this tick, and agentd asks its repo host only after the OpenCode server (in this process) answered it.
 */
export function spawnAgentd(args: string[], options: SpawnOptions): ChildProcess {
  countAgentdStart();
  const github = providersFor(options.env);
  const child = spawn(process.execPath, [agentdBuild, ...args], options);
  child.once("exit", () => void github?.release());
  return child;
}

export async function waitFor(
  predicate: () => boolean,
  timeoutMs = 10_000,
  intervalMs = 25,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (predicate()) return;
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
  }
  throw new Error(`condition not met within ${timeoutMs}ms`);
}

/** `t.after` hooks run in registration order: a kill registered after the directory removal raced it (ENOTEMPTY). */
export async function stopAll(children: ChildProcess[]): Promise<void> {
  await Promise.all(
    children.map(async (child) => {
      if (child.exitCode !== null || child.signalCode !== null) return;
      const exited = new Promise<void>((resolve) => child.once("exit", () => resolve()));
      child.kill("SIGTERM");
      const timer = setTimeout(() => child.kill("SIGKILL"), 5_000);
      await exited;
      clearTimeout(timer);
    }),
  );
}

export async function deliverInitialBuild(h: Harness): Promise<void> {
  mention(h, 1, "/abox");
  await runUntil(
    h,
    () => {
      const state = currentState(h);
      return state.active === null && readJson<unknown[]>(join(h.dir, "prs.json"), []).length > 0;
    },
    12,
  );
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  assert.equal(prs.length, 1);
  assert.equal(prs[0]?.number, 101);
}

export function setRoles(h: Harness, roles: Record<string, string>): void {
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  const harness = (config.extensions ??= {}).opencode ??= {};
  harness.models = { ...harness.models, roles };
  writeJson(join(h.dir, "config.json"), config);
}

export function sessionModels(server: FakeServer): Record<string, Array<{ providerID: string; id: string }>> {
  const byAgent: Record<string, Array<{ providerID: string; id: string }>> = {};
  for (const session of server.sessions.values()) (byAgent[session.agent] ??= []).push(session.model);
  return byAgent;
}

export function connect(h: Harness, server: FakeServer): void {
  h.env.ABOX_HARNESS_URL = server.url;
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
}

export async function runUntil(
  h: Harness,
  predicate: () => boolean,
  maxTicks = 12,
): Promise<{ code: number; out: string; err: string }> {
  let last = { code: 0, out: "", err: "" };
  for (let i = 0; i < maxTicks; i += 1) {
    last = await runAgentd(h.env, ["--once"]);
    assert.equal(last.code, 0, `${last.err}\n${last.out}`);
    if (predicate()) break;
  }
  return last;
}

export async function blockedComment(
  t: { after: (fn: () => void | Promise<void>) => void },
  fake: Parameters<typeof startFakeServer>[1],
  options: { test?: string[]; roles?: Record<string, string> } = {},
): Promise<{ comment: string; h: Harness; server: FakeServer }> {
  const h = harness({ test: options.test ?? ["true"] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, fake);
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  if (options.roles) setRoles(h, options.roles);
  mention(h, 1, "/abox");
  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });
  return { comment: issueComments(h), h, server };
}

export function deliveredPrs(h: Harness): number {
  return readJson<unknown[]>(join(h.dir, "prs.json"), []).length;
}

export function addIssue(h: Harness, number: number, title: string): void {
  const issue = {
    number,
    title,
    labels: [],
    state: "OPEN",
    updatedAt: "now",
    url: `https://github.com/o/r/issues/${number}`,
  };
  const issues = readJson<Array<Record<string, any>>>(join(h.dir, "issues.json"), []);
  issues.push(issue);
  writeJson(join(h.dir, "issues.json"), issues);
  writeJson(join(h.dir, `view-${number}-o_r.json`), {
    ...issue,
    body: "Create feature.txt containing the word implemented.",
    author: { login: "alice" },
    comments: [],
  });
  // Generic issue 1 keeps `view.json`; a repo-specific file would shadow it.
  writeJson(join(h.dir, "view-1-o_r.json"), {
    ...readJson<Record<string, any>>(join(h.dir, "view.json"), {}),
  });
}

export function labelsOf(h: Harness, number: number): Set<string> {
  const issues = readJson<Array<Record<string, any>>>(join(h.dir, "issues.json"), []);
  const issue = issues.find((entry) => entry.number === number);
  return new Set(((issue?.labels as Array<{ name: string }> | undefined) ?? []).map((label) => label.name));
}

export async function startBuilding(h: Harness): Promise<void> {
  await runUntil(h, () => currentState(h).active?.phase === "building", 10);
  assert.equal(currentState(h).active?.phase, "building");
}

export function lastStatusReply(h: Harness): string {
  // `/abox status`'s one line, footer `status`: the comments are written one after another
  return [...issueComments(h).matchAll(/([A-Z][^\n<]*Follow it: [^\n]*)\n\n<sub>abox · status/g)].at(-1)?.[1] ?? "";
}

/** A question's verdict: triage hands it to the explorer, which answers `EXPLORE_ANSWER`. */
export const ANSWER = JSON.stringify({
  actionable: false,
  confidence: 0.9,
  summary: "A question about the project",
  reason: "",
  questions: [],
  plan: [],
  risk: "low",
  question: true,
});


export const CORRECTION_TURNS = [
  { file: "feature.txt", content: "implemented\n" },
  {
    file: "feature.txt",
    content: "implemented\ncorrected\n",
    finalText: "Added the requested correction to feature.txt and ran the tests.",
  },
];

export async function deliverViaMention(h: Harness): Promise<void> {
  await deliverInitialBuild(h);
}

/** A prompt delivered as `queue` waited behind the Hindsight plugin's synthetic block for a whole turn. */
export function assertTaskInFirstStep(server: FakeServer): void {
  const started = [...server.sessions.values()].filter((session) => Array.isArray(session.steps) && session.steps.length > 0);
  assert.ok(started.length > 0, "no session was started");
  for (const session of started) {
    assert.ok(
      session.steps[0].includes("user"),
      `the first model step of the ${session.agent} session ${session.id} has no task: ${JSON.stringify(session.steps)}`,
    );
  }
}

export function setLimits(h: Harness, limits: Record<string, number | boolean>): void {
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.limits = { ...config.limits, ...limits };
  writeJson(join(h.dir, "config.json"), config);
}

export const utcToday = (): string => new Date().toISOString().slice(0, 10);

export function seedSpend(h: Harness, spend: Record<string, number>): void {
  const file = join(h.state, "state.json");
  const state = readJson<Record<string, any>>(file, {
    schema_version: 1,
    updated_at: new Date().toISOString(),
    last_repo: null,
    server_instances: {},
    runs: [],
  });
  state.spend = { ...(state.spend ?? {}), ...spend };
  writeJson(file, state);
}


export const REVIEW_CHILDREN = [{ agent: "builder" }, { agent: "reviewer" }, { agent: "reviewer" }];

export const CHANGES = (id: string): string =>
  JSON.stringify({
    verdict: "changes_requested",
    summary: "needs work",
    findings: [{ id, severity: "blocking", file: "feature.txt", line: 1, message: `fix ${id}` }],
  });
export const APPROVED = JSON.stringify({ verdict: "approve", summary: "fine", findings: [] });

export async function limitRun(
  t: { after: (fn: () => void | Promise<void>) => void },
  reviews: string[],
  options: {
    limit?: number;
    leadPolls?: number;
    ticks?: number;
    test?: string[];
    leadFile?: string;
    failSteers?: number;
    cost?: FakeCost;
    reviewsAfterSteer?: string[];
    reviewsShrinkAfter?: number;
    interruptKeepsIdle?: boolean;
  } = {},
): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness(options.test ? { test: options.test } : {});
  setLimits(h, { max_fix_loops: options.limit ?? 2 });
  if (options.ticks !== undefined) h.env.ABOX_AGENTD_REVIEW_STEER_TICKS = String(options.ticks);
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      reviews,
      ...(options.reviewsAfterSteer ? { reviewsAfterSteer: options.reviewsAfterSteer } : {}),
      ...(options.reviewsShrinkAfter !== undefined ? { reviewsShrinkAfter: options.reviewsShrinkAfter } : {}),
      ...(options.interruptKeepsIdle ? { interruptKeepsIdle: true } : {}),
      leadPolls: options.leadPolls ?? 5,
      ...(options.leadFile ? { leadFile: options.leadFile } : {}),
      ...(options.failSteers ? { failSteers: options.failSteers } : {}),
      cost: { children: REVIEW_CHILDREN, ...(options.cost ?? {}) },
    },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  return { h, server };
}

export const finishedOrBlocked = (h: Harness) => () =>
  ledgerEvents(h).some((event) => event.stage === "run_finished" || event.stage === "blocked");

type Json = Record<string, unknown>;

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

/**
 * A contract's fake (its folder's `fake.ts`) served over HTTP on `socket`, the contract's routes to its methods, as its
 * own `node fake.ts SOCKET` does.
 */
export function serveContract(socket: string, routes: Record<string, string>, fake: object, lists: ReadonlySet<string> = new Set()): Promise<Server> {
  const methods = fake as Record<string, (arg: Json) => Promise<unknown>>;
  const server = createServer((req, res) => {
    void (async () => {
      const url = new URL(req.url ?? "/", "http://fake");
      const method = routes[`${req.method} ${url.pathname}`];
      const answer = method
        ? [200, await methods[method]?.(req.method === "GET" ? queryOf(url.searchParams, lists) : await bodyOf(req))]
        : [404, { error: `${req.method} ${url.pathname} is not an operation` }];
      const data = JSON.stringify(answer[1]);
      res.writeHead(answer[0] as number, { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) });
      res.end(data);
    })().catch((e: unknown) => {
      res.writeHead(500, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ error: String(e), kind: "transient" }));
    });
  });
  return new Promise((resolve) => server.listen(socket, () => resolve(server)));
}
