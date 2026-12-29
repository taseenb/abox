/**
 * The explorer's rig: agentd's deps with the fake event source, a fake harness whose sessions the test
 * ends (`answer`), loses (`lost`) or prices (`cost`), a workspace helper and a git that record what they were asked; the
 * helper's clone holds the kept branches named in `workspace.keptHeads`.
 */
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { HarnessError } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import type { ExploreAsked } from "../src/state-explore.js";
import { ports, testExternal, type Ports } from "./fake-ports.js";

export const START = Date.parse("2026-12-18T12:00:00Z");
const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });
export const BASE_COMMIT = "a".repeat(40);
export const CHANGE_COMMIT = "b".repeat(40);
export const KEPT_COMMIT = "c".repeat(40);

interface FakeSession {
  turns: number;
  outcome: string | null;
  state: "idle" | "busy";
  cost: number;
  error: string | null;
  text: string;
  permissions: number;
  updated: number;
  lost?: boolean;
}

export interface ExploreRig {
  d: Deps;
  io: Ports;
  clock: { now: number };
  ledger: Array<Record<string, unknown>>;
  logs: Array<Record<string, unknown>>;
  harness: {
    instance: string;
    sessions: Map<string, FakeSession>;
    creates: Array<{ role: string; directory: string; model: string }>;
    prompts: Array<{ id: string; text: string; first: boolean; wake?: boolean }>;
    interrupts: string[];
  };
  workspace: { prepared: Array<{ repo: string; mode: string; target: string; kept?: string }>; released: string[]; keptHeads: Map<string, string> };
  /** The session's turn ends with this final text. */
  answer: (id: string, text: string) => void;
  restart: () => Deps;
}

export function exploreRig(t: { after: (fn: () => void) => void }, limits: Partial<AgentdConfig["limits"]> = {}): ExploreRig {
  const dir = mkdtempSync(join(tmpdir(), "abox-explore-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports();
  const clock = { now: START };
  const ledger: Array<Record<string, unknown>> = [];
  const logs: Array<Record<string, unknown>> = [];
  const harness: ExploreRig["harness"] = { instance: "i1", sessions: new Map(), creates: [], prompts: [], interrupts: [] };
  const workspace: ExploreRig["workspace"] = { prepared: [], released: [], keptHeads: new Map() };
  const config = {
    repos: [REPO("o/a"), REPO("o/b")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1, ...limits },
    mentions: { prefix: "/abox" },
    people: [{ name: "Alice", ids: ["fake:alice"] }],
    model: "p/m",
    roles: { explorer: "p/explore" },
    providerEnv: [],
  } as unknown as AgentdConfig;
  const session = (id: string): FakeSession => {
    const found = harness.sessions.get(id);
    if (found === undefined || found.lost) throw new HarnessError("not_found", "no such session");
    return found;
  };
  let runs = 0;
  const external = testExternal({
    config,
    paths: { stateDir: join(dir, "state"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...io,
    git: {
      hostRemote: async (slug: string) => `https://example.invalid/${slug}.git`,
      forRepo: () => ({
        fetch: async () => {},
        run: async () => "",
        tryRun: async (args: string[]) => {
          const ref = args.at(-1) ?? "";
          if (ref.startsWith("refs/remotes/origin/main")) return { code: 0, stdout: `${BASE_COMMIT}\n`, stderr: "" };
          if (ref.startsWith("refs/remotes/origin/agent/")) return { code: 0, stdout: `${CHANGE_COMMIT}\n`, stderr: "" };
          return { code: 1, stdout: "", stderr: "" };
        },
      }),
    },
    workspace: {
      prepare: async (options: { repo: string; mode: string; target: string; kept?: string }) => {
        workspace.prepared.push({ repo: options.repo, mode: options.mode, target: options.target, ...(options.kept !== undefined ? { kept: options.kept } : {}) });
        const head = options.kept !== undefined ? workspace.keptHeads.get(options.kept) : undefined;
        return head !== undefined ? { prepared: true, kept: head } : { prepared: true };
      },
      release: async (options: { repo: string; explore?: true }) => {
        if (options.explore) workspace.released.push(options.repo);
        return null;
      },
    },
    runtime: {
      health: async () => ({ instance: harness.instance, harness: "fake", version: "1", ready: true, problems: [], steer: "turn" }),
      create: async (body: { role: string; directory: string; model: string }) => {
        harness.creates.push({ role: body.role, directory: body.directory, model: body.model });
        const id = `ses_e${harness.creates.length}`;
        harness.sessions.set(id, { turns: 0, outcome: null, state: "busy", cost: 0, error: null, text: "", permissions: 0, updated: clock.now });
        return sessionAt(id, { created: 1, updated: 2 });
      },
      session: async ({ id }: { id: string }) => {
        const found = session(id);
        return sessionAt(id, { created: 1, updated: found.updated }, { turns: found.turns, outcome: found.outcome, state: found.state, cost: found.cost, error: found.error });
      },
      prompt: async (body: { id: string; text: string; first: boolean; wake?: boolean }) => {
        harness.prompts.push(body);
        return {};
      },
      permissions: async ({ id, reject }: { id: string; reject?: string }) => {
        const found = session(id);
        const list = Array.from({ length: found.permissions }, (_, n) => ({ id: `p${n}`, action: "bash", resource: "curl" }));
        if (reject !== undefined) found.permissions = 0;
        return { permissions: list };
      },
      cost: async ({ root }: { root: string }) => ({ totalUSD: session(root).cost, sessions: [], unpriced: false }),
      messages: async ({ id }: { id: string }) => ({
        messages: [{ id: "m1", session: id, kind: "assistant", role: "assistant", text: session(id).text, tools: [], time: { created: 1, completed: 2 } }],
      }),
      interrupt: async ({ id }: { id: string }) => {
        harness.interrupts.push(id);
        return { interrupted: true };
      },
    },
    ledger: {
      appendEvent: (event: Record<string, unknown>) => ledger.push(event),
      newRunID: () => `20261218T120000000Z-e${++runs}`,
    },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels(config),
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: (entry: Record<string, unknown>) => logs.push(entry),
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  // agentd's clones are there: the explorer fetches into them
  for (const repo of ["o__a", "o__b"]) {
    mkdirSync(join(dir, "repos", `${repo}.git`), { recursive: true });
    writeFileSync(join(dir, "repos", `${repo}.git`, "HEAD"), "ref: refs/heads/main\n");
  }
  for (const n of [1, 2, 3]) {
    for (const repo of ["o/a", "o/b"]) {
      io.events.threads.set(`${repo}#${n}`, { title: "A question", body: "What is in hello.txt?", url: `https://example.invalid/${n}`, author: "alice", labels: [], comments: [], open: true, number: n });
    }
  }
  const answer = (id: string, text: string): void => {
    const found = harness.sessions.get(id)!;
    Object.assign(found, { turns: 1, outcome: "succeeded", state: "idle", text });
  };
  return { d: makeDeps(external), io, clock, ledger, logs, harness, workspace, answer, restart: () => makeDeps(external) };
}

/** One asked message of `by`'s, its comment `id` (the 👀 goes on it) and the reply's place. */
export function asked(id: number, text: string, by = "alice"): ExploreAsked {
  return { by, at: new Date(START + id * 1000).toISOString(), text, item: `fake:c${id}`, reply_to: `issue:${id}`, ref: String(id) };
}

export const at = (thread: string, repo = thread.split("#")[0] as string) => ({ source: "fake", thread, repo });
