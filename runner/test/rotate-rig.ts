/**
 * The rotation tests' rig: a fake clock and a fake harness whose lead session hands off; a build run on
 * it, its lead idle with a context and a handoff, and a poll at a time. `rotate.test.ts` and `control-pause.test.ts`.
 */
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Handoff } from "../../contracts/agent-harness@1/types.js";
import type { SessionCost } from "../src/budgets.js";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { Session } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps, type External } from "../src/daemon/deps.js";
import { pollRun } from "../src/daemon/poll.js";
import type { ActiveRun, ThreadRecord } from "../src/state.js";
import { sessionAt } from "./harness-fixtures.js";
import { ports, testExternal } from "./fake-ports.js";

export const T = (hhmmss: string): number => Date.parse(`2026-12-18T${hhmmss}Z`);
export const iso = (hhmmss: string): string => new Date(T(hhmmss)).toISOString();
export const RUN = "20261218T110000000Z-oa1";
export const KEY = "fake:o/a#1";
export const SECRET = "sk-test-SECRETVALUE-123456";

export const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: ["npm test"], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

export const HANDOFF: Handoff = { goal: "Add the parser.", done: ["the lexer"], next: ["the parser", "its tests"], pitfalls: [`do not print ${SECRET}`] };

export interface Harness {
  sessions: Map<string, Session>;
  costs: Map<string, number>;
  children: SessionCost[];
  created: Array<Record<string, unknown>>;
  prompts: Array<{ id: string; text: string }>;
  interrupts: string[];
  handoffOps: Array<Record<string, unknown>>;
  validate: { results: Array<Record<string, unknown>>; timeout: "setup" | "tests" | null };
}

export interface Rig {
  d: Deps;
  h: Harness;
  dir: string;
  clock: { now: number };
  ledger: Array<Record<string, unknown>>;
  io: ReturnType<typeof ports>;
}

export const MODEL = { providerID: "p", id: "m" };

export function rig(t: { after: (fn: () => void) => void }, limits: Record<string, unknown> = {}): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-rotate-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports();
  const clock = { now: T("12:00:00") };
  const ledger: Rig["ledger"] = [];
  const h: Harness = {
    sessions: new Map(),
    costs: new Map(),
    children: [],
    created: [],
    prompts: [],
    interrupts: [],
    handoffOps: [],
    validate: { results: [{ kind: "tests", command: "npm test", code: 0, output: "ok", timedOut: false, ms: 1 }], timeout: null },
  };
  const config = {
    repos: [REPO],
    projects: [],
    limits: {
      max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0,
      max_builders_per_run: 1, stall_min: 0, stall_nudge: true, max_run_min: 0, max_sessions: 50, max_question_rounds: 5, ...limits,
    },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const external: External = testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...io,
    daemonSecrets: [SECRET],
    workspace: { validate: async () => h.validate },
    runtime: {
      permissions: async () => ({ permissions: [] }),
      session: async ({ id }: { id: string }) => h.sessions.get(id) ?? sessionAt(id, { created: 1, updated: 2 }),
      cost: async ({ root }: { root: string }) => {
        const usd = h.costs.get(root) ?? 0;
        const lead = h.sessions.get(root);
        return {
          totalUSD: usd + h.children.reduce((sum, child) => sum + child.costUSD, 0),
          unpriced: false,
          sessions: [
            { id: root, agent: "lead", parent: null, model: "p/m", costUSD: usd, tokens: { input: 1, output: 1 }, unpriced: false, state: lead?.state === "busy" ? "active" : "done" },
            ...h.children,
          ],
          activity: { [root]: clock.now },
        };
      },
      create: async (body: Record<string, unknown>) => {
        h.created.push(body);
        const id = `ses_${h.created.length + 1}`;
        h.sessions.set(id, sessionAt(id, { created: 1, updated: 2 }));
        return h.sessions.get(id);
      },
      prompt: async (body: { id: string; text: string }) => {
        h.prompts.push({ id: body.id, text: body.text });
        return {};
      },
      interrupt: async ({ id }: { id: string }) => {
        h.interrupts.push(id);
        return { interrupted: true };
      },
      handoff: async (body: Record<string, unknown>) => {
        h.handoffOps.push(body);
        return {};
      },
      health: async () => ({ contract: "agent-harness@1", ok: true, harness: "fake", version: "1", instance: "1", steer: "now", reminder: "tool" }),
      catalog: async () => ({ providers: [], models: [{ provider: "p", id: "m", name: "m", context: 1_000_000 }], next: null }),
      messages: async () => ({ messages: [], next: null }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event) },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: { triage: MODEL, lead: MODEL, builder: MODEL, reviewer: MODEL, explorer: MODEL },
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: () => {},
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), h, dir, clock, ledger, io };
}

/** A build whose lead session `ses_run` is the task's session `n`, its point 100,000. */
export function building(r: Rig, n = 1, rotation: Record<string, unknown> = {}): ActiveRun {
  r.d.state.data.threads[KEY] = { state: "working", rounds: 1, repo: "o/a", run_id: RUN, sessions: n } as ThreadRecord;
  const run = {
    run_id: RUN, source: "fake", thread: "o/a#1", repo: "o/a", number: 1, title: "t", phase: "building",
    session_id: "ses_run", branch: "agent/issue-1", base: "main", change: null, started_at: iso("11:00:00"),
    timeout_at: "2026-12-19T11:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true,
    rotation: { session: "ses_run", n, point: 100_000, ...rotation },
  } as unknown as ActiveRun;
  r.d.store.save(run);
  return run;
}

/** The lead idle after a turn, with its context and its handoff. */
export function idleLead(r: Rig, tokens: number, handoff: Handoff | null): void {
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens, window: 1_000_000 }, handoff }));
}

export async function pollAt(r: Rig, at: string): Promise<ActiveRun | null> {
  r.clock.now = T(at);
  const run = r.d.store.get(RUN);
  if (run) await pollRun(r.d, run, false, undefined);
  await r.d.steps.drain();
  return r.d.store.get(RUN) ?? null;
}
