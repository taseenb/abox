/** Admission: capacity, headroom, the day's cap reserved by the runs in flight, and why a request waits. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { reservationFits } from "../src/budgets.js";
import {
  headroomShort,
  oneSlot,
  parseMemAvailable,
  readCapacity,
  systemHeadroom,
  unreadableProbes,
  type Headroom,
} from "../src/capacity.js";
import type { AgentdConfig } from "../src/config.js";
import { HostError, type TriggerSource } from "../src/contracts.js";
import { admission } from "../src/daemon/admission.js";
import { startPending } from "../src/daemon/control-source.js";
import { makeDeps, makeTuning, type Deps, type External } from "../src/daemon/deps.js";
import { testExternal } from "./fake-ports.js";
import type { ActiveRun, PendingMention } from "../src/state.js";

const GIB = 1024 ** 3;

function scratch(t: { after: (fn: () => void) => void }): string {
  const dir = mkdtempSync(join(tmpdir(), "abox-admission-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test("capacity.json gives the slots and how they were decided; without a usable file agentd runs one job and says why", (t) => {
  const dir = scratch(t);
  const file = join(dir, "capacity.json");
  const missing = readCapacity(file);
  assert.equal(missing.slots, 1);
  assert.match(missing.problem ?? "", /does not exist \(run sudo abox config sync\)/);

  writeFileSync(file, JSON.stringify({ slots: 7, computed: 7, limited_by: "cpu", override: 0, terms: { cpu: 7 } }));
  assert.deepEqual(readCapacity(file), { slots: 7, computed: 7, limited_by: "cpu", override: null });
  writeFileSync(file, JSON.stringify({ slots: 3, computed: 7, limited_by: "cpu", override: 3 }));
  assert.deepEqual(readCapacity(file), { slots: 3, computed: 7, limited_by: "cpu", override: 3 });

  for (const bad of ["not json", '{"slots": 0}', '{"slots": 17}', '{"slots": 1.5}', '{"slots": "2"}', "{}"]) {
    writeFileSync(file, bad);
    const read = readCapacity(file);
    assert.equal(read.slots, 1, bad);
    assert.ok(read.problem, bad);
  }
});

test("the headroom: MemAvailable and the free disk, each checked when it can be read", (t) => {
  assert.equal(parseMemAvailable("MemTotal: 100 kB\nMemAvailable:    2048 kB\n"), 2048 * 1024);
  assert.equal(parseMemAvailable("MemTotal: 100 kB\n"), null);
  const probe = (memory: number | null, disk: number | null): Headroom => ({ memAvailable: () => memory, diskFree: () => disk });
  assert.equal(headroomShort(probe(8 * GIB, 50 * GIB)), null);
  assert.equal(headroomShort(probe(2 * GIB, 50 * GIB)), "memory");
  assert.equal(headroomShort(probe(8 * GIB, 9 * GIB)), "disk");
  assert.equal(headroomShort(probe(2 * GIB, 9 * GIB)), "memory");
  assert.equal(headroomShort(probe(null, null)), null);

  const dir = scratch(t);
  const meminfo = join(dir, "meminfo");
  writeFileSync(meminfo, `MemAvailable: ${2 * 1024 * 1024} kB\n`);
  const system = systemHeadroom(meminfo, dir);
  assert.equal(system.memAvailable(), 2 * GIB);
  assert.ok((system.diskFree() ?? 0) > 0, "statfs of a real directory");
  const gone = systemHeadroom(join(dir, "nope"), join(dir, "nope"));
  assert.equal(gone.memAvailable(), null);
  assert.equal(gone.diskFree(), null);
  assert.deepEqual(unreadableProbes(gone), ["memory", "disk"]);
  assert.deepEqual(unreadableProbes(system), []);
  // the agents' workspace is out of agentd's sight under its unit: the next path on the same disk is measured
  const fallback = systemHeadroom(meminfo, [join(dir, "nope"), dir]);
  assert.ok((fallback.diskFree() ?? 0) > 0, "the first path that can be read");
  assert.deepEqual(unreadableProbes(fallback), []);
});

test("the day's cap is reserved by the runs in flight", () => {
  const limits = (run: number, day: number) => ({ max_cost_per_run_usd: run, max_cost_per_day_usd: day });
  const cases: Array<[string, ReturnType<typeof limits>, number, Array<{ cost_usd?: number }>, boolean]> = [
    ["nothing in flight, the day not spent", limits(2, 3), 2.5, [], true],
    ["nothing in flight, the day spent", limits(2, 3), 3, [], false],
    ["one run that may still spend its cap", limits(2, 3), 0, [{ cost_usd: 0 }], false],
    ["one run that may still spend 1", limits(2, 3), 0, [{ cost_usd: 1 }], true],
    ["one run over its cap reserves nothing more", limits(2, 5), 0, [{ cost_usd: 2.5 }], true],
    ["two runs", limits(2, 15), 11, [{ cost_usd: 0.5 }, { cost_usd: 1 }], false],
    ["two runs that fit", limits(2, 15), 5, [{ cost_usd: 0.5 }, { cost_usd: 1 }], true],
    ["no per-run cap: the old rule", limits(0, 3), 2.9, [{ cost_usd: 0 }], true],
    ["no per-run cap, the day spent", limits(0, 3), 3, [{ cost_usd: 0 }], false],
    ["no day cap", limits(2, 0), 100, [{ cost_usd: 0 }, {}], true],
  ];
  for (const [name, caps, spent, inFlight, fits] of cases) {
    assert.equal(reservationFits(caps, spent, inFlight), fits, name);
  }
});

test("admission: the repository, the slots, the day's reservation, then the headroom (recorded for status)", (t) => {
  const d = deps(t, { run: 2, day: 3 });
  let memory = 8 * GIB;
  d.capacity = { ...oneSlot(), headroom: { memAvailable: () => memory, diskFree: () => 50 * GIB } };
  d.store.slots = 2;
  assert.equal(admission(d, "o/a"), null);
  d.store.save(run("run-a", "o/a", 0));
  assert.equal(admission(d, "o/a"), "repo");
  assert.equal(admission(d, "o/b"), "budget");
  d.store.save(run("run-a", "o/a", 1.5));
  assert.equal(admission(d, "o/b"), null);
  memory = 2 * GIB;
  assert.equal(admission(d, "o/b"), "memory");
  assert.equal(d.capacity.refusal?.reason, "memory");
  memory = 8 * GIB;
  d.store.save(run("run-b", "o/b", 0));
  assert.equal(admission(d, "o/c"), "slots");
  d.store.clear("run-a");
  d.store.clear("run-b");
  d.state.data.spend = { "2026-11-16": 3 };
  assert.equal(admission(d, "o/b"), null);
});

test("a repository's own cap: up to its max_parallel_runs in flight, each in the lowest free slot", (t) => {
  const d = deps(t, { run: 2, day: 100 }, undefined, { "o/a": 3 });
  d.store.slots = 4;
  assert.equal(d.store.cap("o/a"), 3);
  assert.equal(d.store.cap("o/b"), 1, "a repository the config does not name: one");
  assert.equal(d.store.freeSlot("o/a"), 0);
  d.store.save({ ...run("run-a", "o/a", 0), slot: 0 });
  assert.equal(admission(d, "o/a"), null);
  assert.equal(d.store.freeSlot("o/a"), 1);
  d.store.save({ ...run("run-b", "o/a", 0), slot: 1 });
  d.store.save({ ...run("run-c", "o/a", 0), slot: 2 });
  assert.equal(admission(d, "o/a"), "repo");
  assert.equal(d.store.freeSlot("o/a"), null);
  d.store.clear("run-b");
  assert.equal(d.store.freeSlot("o/a"), 1);
  assert.equal(admission(d, "o/a"), null);
  d.store.clear("run-a");
  d.store.save(run("run-old", "o/a", 0));
  assert.equal(d.store.freeSlot("o/a"), 1);
  d.store.save({ ...run("run-d", "o/b", 0), slot: 0 });
  d.store.save({ ...run("run-e", "o/c", 0), slot: 0 });
  assert.equal(admission(d, "o/a"), "slots");
});

test("a waiting run goes first: it holds no slot, and no new run of its repository starts before it", (t) => {
  const d = deps(t, { run: 2, day: 100 }, undefined, { "o/a": 2 });
  d.store.slots = 2;
  d.store.save({ ...run("run-a", "o/a", 0), slot: 0 });
  d.store.save({ ...run("run-w", "o/a", 0), phase: "waiting" } as ActiveRun);
  assert.equal(d.store.freeSlot("o/a"), 1, "the waiting run holds no slot");
  assert.equal(admission(d, "o/a"), "waiting");
  assert.equal(admission(d, "o/b"), null);
  d.store.clear("run-w");
  assert.equal(admission(d, "o/a"), null);
});

test("the queue walk passes over an entry whose repository has a waiting run", async (t) => {
  for (const waiting of [false, true]) {
    const d = deps(t, { run: 2, day: 100 }, undefined, { "o/a": 2, "o/b": 1 });
    const tried: string[] = [];
    const events = new Proxy({}, {
      get: (_target, name) => name === "name" ? "fake" : async (...args: unknown[]) => {
        tried.push(`${String(name)} ${JSON.stringify(args[0])}`);
        throw new HostError("refused", "not found");
      },
    }) as TriggerSource;
    d.sources = () => new Map([["fake", events]]);
    d.store.slots = 4;
    d.store.save({ ...run("run-1", "o/a", 0), phase: "building", slot: 0 } as ActiveRun);
    d.store.save({ ...run("run-2", "o/a", 0), ...(waiting ? { phase: "waiting" } : { phase: "building", slot: 1 }) } as ActiveRun);
    d.state.data.mentions.pending = [pending("o/a", 3, 30), pending("o/b", 4, 40)];
    assert.equal(admission(d, "o/a"), waiting ? "waiting" : "repo");
    await startPending(d);
    assert.ok(tried.length > 0, `o/b's entry is tried (o/a ${waiting ? "has a waiting run" : "is at its cap"})`);
    assert.deepEqual(d.state.data.mentions.pending.map((entry) => entry.repo), ["o/a"], String(waiting));
  }
});

function pending(repo: string, issue: number, id: number): PendingMention {
  return {
    item: `${repo}#issue:${id}`,
    ref: String(id),
    author: "me",
    message: "",
    reply_to: `issue:${issue}`,
    source: "fake",
    thread: `${repo}#${issue}`,
    repo,
    item_thread: `${repo}#${issue}`,
    queued_at: "2026-11-16T11:00:00Z",
  };
}

test("makeDeps takes its slots from the capacity it is given, one without", (t) => {
  assert.equal(deps(t).store.slots, 1);
  const d = deps(t, undefined, { info: { slots: 4, computed: 7, limited_by: "cpu", override: 4 }, headroom: null, refusal: null });
  assert.equal(d.store.slots, 4);
});

function run(runId: string, repo: string, cost: number): ActiveRun {
  return { run_id: runId, source: "fake", thread: `${repo}#1`, repo, cost_usd: cost } as unknown as ActiveRun;
}

function deps(
  t: { after: (fn: () => void) => void },
  caps = { run: 2, day: 15 },
  capacity?: External["capacity"],
  parallel: Record<string, number> = {},
): Deps {
  const dir = scratch(t);
  const config = {
    repos: Object.entries(parallel).map(([slug, max]) => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: max })),
    limits: { max_fix_loops: 3, max_cost_per_run_usd: caps.run, max_cost_per_day_usd: caps.day, trail_retention_days: 30, trail_max_mb: 0, max_parallel_runs: "auto" },
    mentions: { prefix: "/abox" },
  } as unknown as AgentdConfig;
  return makeDeps(testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    capacity,
    isPaused: () => false,
    log: () => {},
    now: () => Date.parse("2026-11-16T12:00:00Z"),
    tuning: makeTuning({ tickMs: 10 }),
  }));
}
