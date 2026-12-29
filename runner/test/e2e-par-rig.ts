/**
 * The rig of the e2e family PAR (e2e-par-*): runs in several repositories at once. After every `--once` tick: no
 * more runs than the slots, at most one per repository.
 */
import assert from "node:assert/strict";
import type { ChildProcess } from "node:child_process";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  type FakeCost,
  type FakeServer,
  type Harness,
  addRepo,
  cleanup,
  connect,
  currentState,
  harness,
  ledgerEvents,
  readJson,
  runAgentd,
  spawnAgentd,
  startFakeServer,
  stopAll,
  writeJson,
} from "./e2e-harness.js";

export const GIB_KB = 1024 * 1024;

export interface Par {
  h: Harness;
  server: FakeServer;
  slots: number;
  procs: ChildProcess[];
}

/** o/r's test command waits for the scenario: `held` says it started, `release` lets it finish. */
export const HELD_TEST = 'touch "$FAKE_GH_DIR/held"; while [ ! -f "$FAKE_GH_DIR/release" ]; do sleep 0.05; done; test -f feature.txt';

export async function par(
  t: { after: (fn: () => void | Promise<void>) => void },
  slots: number | null,
  options: { cost?: FakeCost; leadPolls?: number; test?: string[] } = {},
): Promise<Par> {
  const h = harness(options.test ? { test: options.test } : {});
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: options.leadPolls ?? 2, ...(options.cost ? { cost: options.cost } : {}) },
  );
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  cleanup(t, h, server);
  connect(h, server);
  const issue = { number: 2, title: "Add the same feature", labels: [], state: "OPEN", updatedAt: "now", url: "https://github.com/o/s/issues/2" };
  addRepo(h, "o/s", [issue], {
    2: { ...issue, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });
  if (slots !== null) writeJson(join(h.dir, "capacity.json"), { slots, computed: slots, limited_by: "cpu", override: 0 });
  setMemAvailable(h, 8);
  h.env.ABOX_AGENTD_HEADROOM_DISK_GIB = "0";
  return { h, server, slots: slots ?? 1, procs };
}

export function setMemAvailable(h: Harness, gib: number): void {
  writeFileSync(join(h.dir, "meminfo"), `MemTotal: ${32 * GIB_KB} kB\nMemAvailable: ${gib * GIB_KB} kB\n`);
}

export function running(h: Harness): string[] {
  return ((currentState(h).runs ?? []) as Array<Record<string, any>>).map((run) => run?.thread);
}

export async function tick(p: Par): Promise<string[]> {
  const result = await runAgentd(p.h.env, ["--once"]);
  assert.equal(result.code, 0, `${result.err}\n${result.out}`);
  const runs = (currentState(p.h).runs ?? []) as Array<Record<string, any>>;
  assert.ok(runs.length <= p.slots, `${runs.length} runs in flight with ${p.slots} slots`);
  const repos = runs.map((run) => run.repo);
  assert.equal(new Set(repos).size, repos.length, `two runs in one repository (one tree): ${repos.join(", ")}`);
  return running(p.h);
}

export async function ticksUntil(p: Par, done: () => boolean, max = 40): Promise<string[][]> {
  const seen: string[][] = [];
  for (let i = 0; i < max && !done(); i += 1) seen.push(await tick(p));
  assert.ok(done(), `not done after ${max} ticks: ${JSON.stringify(seen.slice(-3))}`);
  return seen;
}

export function daemon(p: Par): ChildProcess {
  const child = spawnAgentd([], { env: p.h.env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout?.resume();
  child.stderr?.resume();
  p.procs.push(child);
  return child;
}

export const leadOf = (p: Par, repo: string) =>
  [...p.server.sessions.values()].find((session) => session.agent === "lead" && String(session.directory).endsWith(`/${repo.replace("/", "__")}@0`));
export const fake = (p: Par, name: string): string => join(p.h.dir, name);

export const boxStatus = (h: Harness): Record<string, any> => readJson<Record<string, any>>(join(h.state, "status.json"), {});
export const prsOf = (h: Harness, file: string): number => readJson<unknown[]>(join(h.dir, file), []).length;
export const finished = (h: Harness, repo: string, issue: number) => (): boolean =>
  ledgerEvents(h).some((event) => event.stage === "run_finished" && event.thread === `${repo}#${issue}`);
