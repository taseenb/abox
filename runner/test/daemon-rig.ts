/** The rig of the daemon-*.test.ts files: a daemon over fake ports, with a clock and a configuration of its own. */
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { drainInterpreted } from "../src/daemon/interpret.js";
import type { ActiveRun } from "../src/state.js";
import { ports, type Ports, testExternal } from "./fake-ports.js";

export const NOW = Date.parse("2026-11-22T12:00:00Z");
export const REFUSAL = /^@mallory is not on this box's people list\. An admin can add you\.\n\n/;

export const REPO = (slug: string): RepoConfig => ({
  slug,
  base: "main",
  setup: [],
  test: [],
  timeout_min: 60,
  enabled: true,
  max_parallel_runs: 1,
});

export interface Rig {
  d: Deps;
  io: Ports;
  prompts: Array<{ session: string; text: string }>;
  ledger: Array<Record<string, unknown>>;
  /** agentd started again: new deps over the same state folder and ports. */
  restart: () => Deps;
}

export function rig(t: { after: (fn: () => void) => void }, limits: Record<string, unknown> = {}, seed: Parameters<typeof ports>[0] = {}): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-items-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  // the host answers the box's repositories pushable (a claim reads the access first); a test's seed may say otherwise
  const pushable = { push: { ok: true }, change: { ok: true } };
  const io = ports({ ...seed, host: { access: { "o/a": pushable, "o/b": pushable }, ...seed.host } });
  const prompts: Rig["prompts"] = [];
  const ledger: Rig["ledger"] = [];
  let sessions = 0;
  const config = {
    repos: [REPO("o/a"), REPO("o/b")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1, ...limits },
    mentions: { prefix: "/abox" },
    people: [{ name: "Alice", ids: ["fake:alice"] }],
    model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  // git and the workspace helper as a claim needs them: nothing to fetch, a tree prepared at once
  const git = { forRepo: () => git, run: async () => "0".repeat(40), tryRun: async () => ({ code: 1, stdout: "", stderr: "" }), fetch: async () => {} };
  const external = testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...io,
    git,
    // a release keeps nothing (a clean tree); a test that keeps work answers its own
    workspace: { prepare: async () => ({}), release: async () => null },
    runtime: {
      create: async () => sessionAt(`ses_${++sessions}`, { created: 1, updated: 2 }),
      prompt: async ({ id, text }: { id: string; text: string }) => {
        prompts.push({ session: id, text });
        return {};
      },
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => `20261122T120000000Z-${ledger.length}` },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels({ model: "p/m", roles: {} } as unknown as AgentdConfig),
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: () => {},
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), io, prompts, ledger, restart: () => makeDeps(external) };
}

export const pass = async (d: Deps): Promise<void> => {
  await discoverMentions(d, d.config.repos);
  // an `/abox TEXT` on an engaged task is read by the interpreter: its result applied, as a `--once` tick does
  await drainInterpreted(d);
};

export function open(io: Ports, thread: string, number: number, labels: string[] = []): void {
  io.events.threads.set(thread, { title: "Add a flag", body: "Please", url: `https://example.invalid/${number}`, author: "alice", labels, comments: [], open: true, number });
}

export function running(d: Deps, repo: string, issue: number, phase: ActiveRun["phase"] = "building"): ActiveRun {
  const run = {
    run_id: `20261122T110000000Z-${repo.replace("/", "")}${issue}`,
    source: "fake",
    thread: `${repo}#${issue}`,
    repo,
    number: issue,
    title: "t",
    phase,
    session_id: "ses_run",
    branch: `agent/issue-${issue}`,
    base: "main",
    change: null,
    started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: true,
    slot: 0,
  } as ActiveRun;
  d.store.save(run);
  return run;
}

/** The statuses sent: each one's thread, state and the state it took the thread out of. */
export function transitions(io: Ports): Array<[string, string, string | undefined]> {
  return io.events.statuses.map((status) => [status.thread, status.state, status.from]);
}

/** The thread's state as the core holds it (the fake source's name keys it). */
export const stateOf = (d: Deps, thread: string): string | undefined => d.state.data.threads[`fake:${thread}`]?.state;

/** The pass's acknowledgement: the cursor of its answer, and what it gives again. */
export function acknowledged(io: Ports): Array<Record<string, unknown>> {
  return io.events.calls.filter((call) => call.op === "items" && call.arg.limit === 0).map((call) => call.arg);
}

/** The people refusal as the fake source writes it: the source's mention first (trigger@1), the reply, its footer. */
export const REFUSED = (who: string): string => `@${who} is not on this box's people list. An admin can add you.\n\n<sub>abox · refused</sub>`;

export function logs(d: Deps): Array<Record<string, unknown>> {
  const lines: Array<Record<string, unknown>> = [];
  d.log = (event) => void lines.push(event);
  return lines;
}
