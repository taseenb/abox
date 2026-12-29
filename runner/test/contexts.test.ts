/**
 * The tick's context pass (daemon/contexts.ts) and the gate before a completed turn's step (daemon/poll.ts), through
 * the daemon's own loop on the contracts' fakes: one `open` per source for every run it polls, the changes read at
 * the discovery cadence, a failure noted on the pass's scope, a completed turn not finished again while its source
 * waits, and "session finished" said once per turn.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { neutralSession } from "./harness-fixtures.js";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { HostError } from "../src/contracts.js";
import { fromProvider } from "../src/contracts-http.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { startDaemon } from "../src/daemon/loop.js";
import type { ActiveRun } from "../src/state.js";
import { sourcesOf, testExternal } from "./fake-ports.js";

const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const EVERY = 4;
/** A turn that ended: idle after its baseline, succeeded. */
const DONE = neutralSession({ id: "ses_1", created: 1, updated: 2, idle: 5, outcome: "succeeded" });

interface Rig {
  d: Deps;
  a: ReturnType<typeof fakeEvents>;
  b: ReturnType<typeof fakeEvents>;
  host: ReturnType<typeof fakeRepoHost>;
  clock: { offset: number };
  logs: Array<Record<string, unknown>>;
  transcripts: () => number;
}

/** Two sources, `a` (the repo host's) and `b`; runs in `waiting` stay so (a restart owed) unless `restartOwed` is false. */
function rig(t: { after: (fn: () => void) => void }, options: { waiting?: boolean } = {}): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-contexts-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const a = fakeEvents({ name: "a" });
  const b = fakeEvents({ name: "b" });
  const host = fakeRepoHost();
  const clock = { offset: 0 };
  const logs: Array<Record<string, unknown>> = [];
  let transcripts = 0;
  // the runs' branches are prepared (recovery.ts `isPrepared`): the clone's HEAD there, every ref found
  mkdirSync(join(dir, "repos", "o__a.git"), { recursive: true });
  writeFileSync(join(dir, "repos", "o__a.git", "HEAD"), "ref: refs/heads/main\n");
  const git = { tryRun: async () => ({ code: 0, stdout: "", stderr: "" }), run: async () => ({ code: 0, stdout: "", stderr: "" }) };
  const d = makeDeps(testExternal({
    config: {
      repos: [REPO],
      limits: { max_fix_loops: 3, max_cost_per_run_usd: 0, max_cost_per_day_usd: 0, trail_retention_days: 30, trail_max_mb: 0 },
      mentions: { prefix: "/abox" },
      model: "p/m",
      small_model: "p/m",
      roles: {},
      providerEnv: [],
    } as unknown as AgentdConfig,
    paths: { stateDir: join(dir, "state"), statusPath: join(dir, "status.json"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(a, b),
    bound: () => ({ host: "a", sources: ["a", "b"] }),
    host,
    git: { forRepo: () => git },
    workspace: null,
    server: { url: "http://127.0.0.1:1", version: "2.4.1", pid: 1 },
    runtime: {
      health: async () => ({ status: "ok", harness: "fake", version: "1", instance: "1", ready: true, problems: [] }),
      permissions: async () => ({ permissions: [] }),
      session: async () => DONE,
      cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
      messages: async () => {
        transcripts += 1;
        return { messages: [], next: null };
      },
      interrupt: async () => ({ interrupted: true }),
    },
    harness: { instance: "1" },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails"), writeDiff: () => false },
    isPaused: () => false,
    restartOwed: () => (options.waiting === false ? null : ["abox-opencode.service"]),
    log: (event: Record<string, unknown>) => void logs.push(event),
    now: () => Date.now() + clock.offset,
    tuning: makeTuning({ tickMs: 1, discoveryEveryTicks: EVERY }),
  }));
  d.state.data.server_instances = { "": "1" };
  return { d, a, b, host, clock, logs, transcripts: () => transcripts };
}

function run(n: number, fields: Partial<ActiveRun>): ActiveRun {
  return {
    run_id: `20261127T120000000Z-run${n}`, source: "a", thread: `o/a#${n}`, repo: "o/a", title: "A feature", phase: "waiting", session_id: "ses_1",
    branch: `agent/issue-${n}`, base: "main", change: null, started_at: new Date().toISOString(), timeout_at: new Date(Date.now() + 3_600_000).toISOString(),
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null, resume_sent: false,
    wake_at: null, prompt_queued: true, ...fields,
  } as ActiveRun;
}

/**
 * Runs the daemon for `ticks` ticks (after its start), calling `each(tick)` as each begins; gives, per tick, what
 * `count` read when the next began (the last: when the loop ended).
 */
async function ticks<T>(r: Rig, n: number, count: () => T, each: (tick: number) => void = () => {}): Promise<T[]> {
  const daemon = startDaemon(r.d);
  const seen: T[] = [];
  const mark = r.d.watchdog.mark.bind(r.d.watchdog);
  r.d.watchdog.mark = (phase: string) => {
    const at = /^tick (\d+)$/.exec(phase);
    if (at) {
      const tick = Number(at[1]);
      seen.push(count());
      if (tick >= n) daemon.stop();
      else each(tick);
    }
    mark(phase);
  };
  await daemon.run();
  seen.push(count());
  // per tick: the difference between its start and the next's
  return seen.slice(1).map((value, i) => diff(value, seen[i] as T));
}

function diff<T>(after: T, before: T): T {
  if (Array.isArray(after)) return after.slice((before as unknown[]).length) as T;
  if (typeof after === "number") return (after - (before as number)) as T;
  return Object.fromEntries(Object.entries(after as Record<string, unknown>).map(([k, v]) => [k, diff(v, (before as Record<string, unknown>)[k])])) as T;
}

const opens = (source: ReturnType<typeof fakeEvents>): string[][] => source.calls.filter((c) => c.op === "open").map((c) => c.arg.threads as string[]);
const changeReads = (host: ReturnType<typeof fakeRepoHost>): number => host.calls.filter((c) => c.op === "change").length;

test("three runs on one source: a tick asks one open with their three threads, their changes only on a due tick", async (t) => {
  const r = rig(t);
  for (const n of [1, 2, 3]) {
    const change = await r.host.draft({ slug: "o/a", head: `agent/issue-${n}`, base: "main", title: "A feature", body: "" });
    r.d.store.save(run(n, { change: change.id }));
  }
  const per = await ticks(r, EVERY + 1, () => ({ opens: opens(r.a), changes: changeReads(r.host) }));
  assert.deepEqual(per.map((tick) => tick.opens), Array.from({ length: EVERY + 2 }, () => [["o/a#1", "o/a#2", "o/a#3"]]), "one open a tick");
  assert.deepEqual(per.map((tick) => tick.changes), [3, 0, 0, 0, 3, 0], "the changes at the discovery cadence (ticks 0 and 4)");
  assert.equal(r.d.store.list().length, 3, "the runs go on");
});

test("a rate limit on one source's open opens its window on the pass's scope; the other source's closed thread still stops its run (1.3)", async (t) => {
  const r = rig(t);
  r.d.store.save(run(1, {}));
  r.d.store.save(run(2, {}));
  r.d.store.save(run(3, { source: "b" }));
  const open = r.b.open;
  r.b.open = async (query) => {
    await open(query);
    throw fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "b");
  };
  const per = await ticks(r, 2, () => ({ a: opens(r.a), b: opens(r.b) }), (tick) => {
    // the start's reconciliation met b's rate limit already (its window); a's thread 2 closes on tick 1
    if (tick === 1) r.a.threads.set("o/a#2", { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false });
  });
  assert.deepEqual([r.d.backoff.rateLimitActive("b"), r.d.backoff.of("b").scope, r.d.backoff.rateLimitActive()], [true, "run reconciliation", false]);
  assert.deepEqual(per.map((tick) => tick.b), [[], [], []], "b is not asked in its window");
  assert.deepEqual(per.map((tick) => tick.a), [[["o/a#1", "o/a#2"]], [["o/a#1", "o/a#2"]], [["o/a#1"]]], "a asked each tick");
  assert.equal(r.d.store.get(run(2, {}).run_id), null, "a's closed thread stopped its run behind b's window");
  assert.ok(r.d.store.get(run(3, {}).run_id), "b's run waits");

  // the window over, the tick's own pass meets the rate limit: noted on its scope
  const s = rig(t);
  s.d.store.save(run(3, { source: "b" }));
  let limited = false;
  const sOpen = s.b.open;
  s.b.open = async (query) => {
    const answer = await sOpen(query);
    if (limited) throw fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "b");
    return answer;
  };
  await ticks(s, 1, () => 0, (tick) => {
    if (tick === 0) limited = true;
  });
  assert.deepEqual([s.d.backoff.rateLimitActive("b"), s.d.backoff.of("b").scope], [true, "run context check"]);
});

test("a change merged mid-run is stopped on the next due tick, on a one-slot box with a run in flight", async (t) => {
  const r = rig(t);
  const change = await r.host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "A feature", body: "" });
  r.d.store.save(run(1, { change: change.id }));
  const read = r.host.change.bind(r.host);
  let merged = false;
  r.host.change = async (query) => ({ ...(await read(query)), ...(merged ? { state: "merged" as const } : {}) });
  const per = await ticks(r, EVERY, () => r.d.store.list().length, (tick) => {
    if (tick === 1) merged = true;
  });
  assert.deepEqual(per, [0, 0, 0, 0, -1], "stopped on tick 4, not before");
  assert.ok(r.logs.some((event) => event.msg === "stopped a run whose change ended"));
});

test("a completed build whose source waits is not finished again each tick: no transcript read, then once after the window", async (t) => {
  const r = rig(t, { waiting: false });
  r.d.store.save(run(1, { source: "b", phase: "building" }));
  r.d.backoff.noteHostFailure("source b", fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "b"));
  const finished = (): number => r.logs.filter((event) => event.msg === "session finished").length;
  const per = await ticks(r, 5, () => ({ transcripts: r.transcripts(), finished: finished() }));
  assert.deepEqual(per, Array.from({ length: 6 }, () => ({ transcripts: 0, finished: 0 })), "five ticks of the wait");
  assert.equal(r.logs.filter((event) => String(event.msg).startsWith("delivery deferred by source b's")).length, 1, "the deferral said once");

  r.clock.offset += 3_600_001;
  await ticks(r, 1, () => 0);
  assert.equal(finished(), 1, "finished once the window is over");
});

test("a turn whose step re-enters (a notification failed, no back-off) says \"session finished\" once", async (t) => {
  const r = rig(t, { waiting: false });
  const change = await r.host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "A feature", body: "" });
  const delivery: ActiveRun["delivery"] = {
    status: "delivered", change: change.id, change_url: change.url, validation: [], high_risk: [], paths: [],
    thread_commented: false, change_commented: true, logged: false,
  };
  r.d.store.save(run(1, { phase: "delivering", delivery, change: change.id }));
  r.a.reply = async () => {
    throw new Error("the comment did not go");
  };
  await ticks(r, 4, () => 0);
  assert.ok(r.transcripts() >= 4, `the step ran each tick: ${JSON.stringify(r.logs.map((e) => e.msg))}`);
  assert.equal(r.logs.filter((event) => event.msg === "session finished").length, 1);
});

test("a rate limit active at the start: two runs on the limited source ask it no open", async (t) => {
  const r = rig(t);
  r.d.store.save(run(1, { source: "b" }));
  r.d.store.save(run(2, { source: "b", thread: "o/a#2" }));
  r.d.backoff.noteHostFailure("source b", fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "b"));
  await ticks(r, 1, () => 0);
  assert.deepEqual(opens(r.b), [], "b is not asked in its window");

  // the start's reconciliation meets the limit on the first run: the second is not asked
  const s = rig(t);
  s.d.store.save(run(1, { source: "b" }));
  s.d.store.save(run(2, { source: "b", thread: "o/a#2" }));
  const open = s.b.open;
  s.b.open = async (query) => {
    await open(query);
    throw fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "b");
  };
  await ticks(s, 1, () => 0);
  assert.equal(opens(s.b).length, 1, "one open, then the window");
});
