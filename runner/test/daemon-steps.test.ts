/** Run steps and what several runs in flight need of the daemon. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Session } from "../src/contracts.js";
import { sessionAt } from "./harness-fixtures.js";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { stopFromMention } from "../src/daemon/control-stop.js";
import { block, endIfStopped } from "../src/daemon/outcome.js";
import { runStatus } from "../src/daemon/status.js";
import { stepLedger } from "../src/daemon/context.js";
import { turnEndStage } from "../src/daemon/steps.js";
import { finishTriage } from "../src/daemon/triage.js";
import { pollRun } from "../src/daemon/poll.js";
import { DELIVERY_STEPS } from "../src/run/verify.js";
import type { RunCost, SessionCost } from "../src/budgets.js";
import { incomingOf, type Incoming } from "../src/daemon/items.js";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { Git } from "../src/git.js";
import { RepoLocks } from "../src/gitlock.js";
import type { ResolvedThread } from "../src/route.js";
import { agentsOf, type ActiveRun } from "../src/state.js";
import { STOPPED_BY_USER } from "../src/run/blockclass.js";
import { item, ports, type Ports, testExternal } from "./fake-ports.js";

const tick = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

test("a step runs off the tick: tracked while in flight, its abort signalled, its failure logged, drained", async (t) => {
  const { d } = rig(t);
  let release!: () => void;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  let aborted = false;
  d.steps.start("run-a", async (signal) => {
    signal.addEventListener("abort", () => {
      aborted = true;
    });
    await held;
  }, "verifying");
  d.steps.start("run-b", async () => {
    throw new Error("boom");
  }, "verifying");
  assert.throws(() => d.steps.start("run-a", async () => {}, "verifying"), /already has a step/);
  assert.equal(d.steps.has("run-a"), true);
  assert.equal(d.steps.abort("run-a"), true);
  assert.equal(aborted, true);
  assert.equal(d.steps.abort("run-z"), false);
  let drained = false;
  const draining = d.steps.drain().then(() => {
    drained = true;
  });
  await tick();
  assert.equal(drained, false, "drain waits for the step in flight");
  d.steps.start("run-c", async () => {
    await tick();
  }, "verifying");
  release();
  await draining;
  assert.equal(d.steps.size, 0);
  assert.equal(d.steps.has("run-a"), false);
  assert.ok(logs(d).some((event) => event.msg === "a run's step failed" && event.run_id === "run-b" && event.error === "boom"));
});

test("status.json names the step in flight: the next phase's start, the checks, the delivery", async (t) => {
  const { d } = rig(t);
  const run = claim(d, "o/a", 1, "delivering");
  assert.equal(runStatus(d, run).step, null, "no step in flight");
  assert.deepEqual(
    (["triaging", "building", "correcting", "delivering"] as const).map((phase) => turnEndStage(phase)),
    ["starting building", "verifying", "verifying", "delivering"],
  );
  let release!: () => void;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  d.steps.start(run.run_id, () => held, "starting building");
  assert.equal(runStatus(d, run).step, "starting building");
  const { onStep } = stepLedger(d, run);
  const named: Array<[string, string | null]> = [];
  for (const step of DELIVERY_STEPS) {
    onStep({ step, phase: "start" });
    named.push([step, runStatus(d, run).step]);
    onStep({ step, phase: "end", outcome: "ok" });
  }
  // the run's phase is `delivering` from the checks' start: the stage names them
  assert.deepEqual(named, [
    ["export", "verifying"],
    ["tests", "verifying"],
    ["scan", "verifying"],
    ["push", "delivering"],
    ["change", "delivering"],
  ]);
  release();
  await d.steps.drain();
  assert.equal(runStatus(d, run).step, null, "the step is over");
  d.steps.setStage(run.run_id, "verifying");
  assert.equal(d.steps.stage(run.run_id), null, "no stage without a step in flight");
});

test("git commands in one repository run one at a time; other repositories and a failure do not wait", async () => {
  const locks = new RepoLocks();
  const events: string[] = [];
  const job = (repo: string | null, name: string, fail = false) =>
    locks.run(repo, async () => {
      events.push(`${name}+`);
      await new Promise((resolve) => setTimeout(resolve, 20));
      events.push(`${name}-`);
      if (fail) throw new Error(name);
    });
  await Promise.allSettled([job("o/a", "a1", true), job("o/a", "a2"), job("o/b", "b1"), job(null, "n1")]);
  const a = events.filter((event) => event.startsWith("a"));
  assert.deepEqual(a, ["a1+", "a1-", "a2+", "a2-"], "a2 waits for a1, which failed");
  assert.ok(events.indexOf("b1+") < events.indexOf("a1-"), "another repository runs alongside");
  assert.ok(events.indexOf("n1+") < events.indexOf("a1-"), "a command with no repository runs at once");
});

test("the Gits made for one repository share its lock: their git processes never overlap", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-gitlock-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const log = join(dir, "log");
  const fake = join(dir, "git");
  writeFileSync(fake, `#!/bin/sh\necho "+ $$" >> ${log}\nsleep 0.2\necho "- $$" >> ${log}\n`);
  chmodSync(fake, 0o755);
  const root = new Git({ host: fakeRepoHost(), author: { name: "abox", email: "abox@example.com" }, gitBin: fake });
  await Promise.all([root.forRepo("o/a").tryRun(["status"]), root.forRepo("o/a").withAuthor({ name: "x", email: "x@y" }).tryRun(["status"])]);
  const lines = readFileSync(log, "utf8").trim().split("\n");
  assert.equal(lines.length, 4);
  assert.deepEqual(lines.map((line) => line[0]), ["+", "-", "+", "-"], lines.join(" | "));
  assert.equal(lines[0]?.slice(2), lines[1]?.slice(2), "the first process ended before the second began");
});

test("/abox stop during a run's step asks the step to end, aborts its helper call and settles the mention", async (t) => {
  const { d, gh } = rig(t);
  const run = claim(d, "o/a", 1);
  let aborted = false;
  let release!: () => void;
  d.steps.start(run.run_id, async (signal) => {
    signal.addEventListener("abort", () => {
      aborted = true;
    });
    await new Promise<void>((resolve) => {
      release = resolve;
    });
  }, "delivering");
  const result = await stopFromMention(d, run, incoming("o/a", 1, 501), { source: run.source, thread: run.thread } as Parameters<typeof stopFromMention>[3]);
  assert.equal(result.result, "done");
  assert.equal(result.answer, "accepted");
  assert.equal(aborted, true);
  assert.equal(d.store.get(run.run_id)?.stop_requested, true, "the run is still in flight: its step ends it");
  assert.equal(gh.events.replies.length, 0, "nothing posted yet");
  assert.deepEqual(gh.events.acks, ["o/a#issue:501"]);
  release();
  await d.steps.drain();
});

test("a stop the step saw ends the run as stopped; a run already delivered is not stopped", async (t) => {
  const { d, gh } = rig(t);
  const run = claim(d, "o/a", 1);
  assert.equal(await endIfStopped(d, run), false, "no stop asked");
  run.stop_requested = true;
  d.store.save(run);
  assert.equal(await endIfStopped(d, run), true);
  assert.equal(d.store.get(run.run_id), null);
  assert.equal(gh.events.replies.length, 1, "the stop's reply (no status comment)");
  // a person's stop is its reply, not a block comment
  assert.doesNotMatch(gh.events.replies.map((reply) => reply.text).join("\n"), new RegExp(STOPPED_BY_USER));
  assert.match(gh.events.replies[0]?.text ?? "", /^Stopped by an admin\. `\/abox retry` runs it again, `\/abox` starts over\.\n\n<sub>abox · reply · /);
  // a stop cancels the task: no `blocked` line, a `cancelled` one naming what it kept (nothing here)
  assert.ok(ledger(d).some((event) => event.stage === "cancelled" && event.reason === STOPPED_BY_USER && Array.isArray(event.kept)));
  assert.ok(!ledger(d).some((event) => event.stage === "blocked"));

  const pushed = claim(d, "o/b", 2);
  pushed.stop_requested = true;
  pushed.delivery = {
    status: "delivered",
    change: "o/b#9",
    change_url: "u",
    change_number: 9,
    validation: [],
    high_risk: [],
    paths: [],
    thread_commented: false,
    change_commented: true,
    logged: false,
  };
  d.store.save(pushed);
  assert.equal(await endIfStopped(d, pushed), false, "its code is pushed: the delivery finishes");
  assert.notEqual(d.store.get(pushed.run_id), null);
});

test("blocking a run that is no longer in flight does nothing and says so (the slot checks)", async (t) => {
  const { d, gh } = rig(t);
  const run = claim(d, "o/a", 1);
  d.store.clear(run.run_id);
  await block(d, run, "late");
  assert.equal(gh.events.replies.length, 0);
  assert.equal(ledger(d).filter((event) => event.stage === "blocked").length, 0);
  assert.ok(logs(d).some((event) => event.msg === "block: the run is no longer in flight; nothing to do"));
});

test("a triage that is not a verdict blocks; the reason says when the triage prompt is the admin's", async (t) => {
  const { d } = rig(t);
  const dir = mkdtempSync(join(tmpdir(), "abox-overrides-"));
  const saved = process.env.ABOX_AGENTD_PROMPT_OVERRIDES;
  t.after(() => {
    if (saved === undefined) delete process.env.ABOX_AGENTD_PROMPT_OVERRIDES;
    else process.env.ABOX_AGENTD_PROMPT_OVERRIDES = saved;
    rmSync(dir, { recursive: true, force: true });
  });
  process.env.ABOX_AGENTD_PROMPT_OVERRIDES = dir;
  const reasons = (): unknown[] => ledger(d).filter((event) => event.stage === "blocked").map((event) => event.reason);

  const ours = claim(d, "o/a", 1, "triaging");
  await finishTriage(d, ours, session(ours.session_id, 0), "not a verdict");
  assert.equal(reasons().length, 1);
  assert.match(String(reasons()[0]), /^triage output was not a valid verdict: /);
  assert.doesNotMatch(String(reasons()[0]), /prompt is yours/);

  writeFileSync(join(dir, "triage.md"), "the admin's triage\n");
  const theirs = claim(d, "o/b", 2, "triaging");
  await finishTriage(d, theirs, session(theirs.session_id, 0), "not a verdict");
  assert.equal(reasons().length, 2);
  assert.match(String(reasons()[1]), /; the triage prompt is yours \(`abox prompts diff run\/triage`\)$/);
});

test("each run's cost measurement is its own; one that ended is dropped", async (t) => {
  const { d } = rig(t);
  const a = claim(d, "o/a", 1);
  const b = claim(d, "o/b", 2);
  await d.costs.measureRun(a, session(a.session_id, 0.4));
  await d.costs.measureRun(b, session(b.session_id, 0.1));
  assert.equal(d.costs.live(a)?.totalUSD, 0.4);
  assert.equal(d.costs.live(b)?.totalUSD, 0.1);
  assert.equal(d.costs.costView(a).runUSD, 0.4);
  assert.equal(d.costs.liveTree(b.run_id)?.sessions.length, 1);
  d.store.clear(a.run_id);
  await d.costs.measureRun(b, session(b.session_id, 0.2));
  assert.equal(d.costs.liveTree(a.run_id), null);
  assert.equal(d.costs.live(b)?.totalUSD, 0.2);
});

test("status.json lists a run's agents: what it settled (done), then its tree as last measured, 16 at most", async (t) => {
  const { d } = rig(t);
  const run = claim(d, "o/a", 1, "building");
  assert.deepEqual(runStatus(d, run).agents, [], "nothing settled, nothing measured");
  const triage: SessionCost = { id: "ses_triage", agent: "triage", parent: null, model: "p/m", startedAt: "2026-11-16T11:00:00.000Z", costUSD: 0.01, tokens: { input: 1, output: 1 }, unpriced: false };
  run.cost_prior_sessions = [triage];
  assert.deepEqual(runStatus(d, run).agents.map((a) => [a.session, a.state]), [["ses_triage", "done"]], "a run not measured yet lists what it settled");
  const tree: SessionCost[] = Array.from({ length: 20 }, (_, i) => ({
    id: i === 0 ? run.session_id : `ses_child${i}`,
    agent: i === 0 ? "lead" : "builder",
    parent: i === 0 ? null : run.session_id,
    model: "p/m",
    costUSD: 0.01,
    tokens: { input: 1, output: 1 },
    unpriced: false,
    ...(i === 0 ? { state: "active" as const } : i % 2 === 1 ? { state: "done" as const } : {}),
  }));
  (d.runtime as unknown as { cost: () => Promise<RunCost> }).cost = async () => ({ totalUSD: 0.2, sessions: [...tree, { ...triage, state: "idle" }], unpriced: false });
  await d.costs.measureRun(run, session(run.session_id, 0.2));
  const status = runStatus(d, run);
  assert.equal(status.agents.length, 16);
  assert.equal(status.agents_more, 5, "1 settled and 20 measured: 16 listed, 5 more");
  assert.deepEqual(status.agents[0], { session: "ses_triage", agent: "triage", parent: null, model: "p/m", state: "done", started_at: "2026-11-16T11:00:00.000Z", cost_usd: 0.01 });
  assert.deepEqual(status.agents.slice(1, 4).map((a) => [a.agent, a.state]), [["lead", "active"], ["builder", "done"], ["builder", "idle"]], "a session measured with no state is idle");
  // a run that writes a plan says so whatever its phase; a phase's build does not
  const record = d.state.data.threads[`${run.source}:${run.thread}`] ??= {} as never;
  record.plan = { stage: "planning", dir: "plans/1-a" };
  assert.equal(runStatus(d, { ...run, phase: "delivering" }).plan, true);
  record.plan.stage = "phases";
  assert.equal(runStatus(d, run).plan, undefined);
  // past the most listed, the agents at work stay: a lane and a list say who works now
  const long = agentsOf([...Array.from({ length: 30 }, (_, i) => ({ ...tree[1]!, id: `old${i}`, state: "done" as const })), { ...tree[1]!, id: "now", state: "active" as const }]);
  assert.deepEqual([long.agents?.length, long.agents?.at(-1)?.session, long.agents_more], [16, "now", 15]);
});

test("steers go to their own run's session; a stop settles only its run's steers; a run in its step queues them", async (t) => {
  const { d, runtime } = rig(t);
  const a = claim(d, "o/a", 1, "building");
  const b = claim(d, "o/b", 2, "building");
  assert.equal((await d.steer.batchSteer(a, incoming("o/a", 1, 601, "use tabs"), thread("o/a", 1))).result, "done");
  assert.equal((await d.steer.batchSteer(b, incoming("o/b", 2, 602, "use spaces"), thread("o/b", 2))).result, "done");
  assert.equal((await d.steer.batchSteer(a, incoming("o/a", 1, 603, "and docs"), thread("o/a", 1))).result, "done");
  await d.steer.flushSteers();
  assert.deepEqual(
    runtime.steers.map((entry) => [entry.session, entry.text.includes("use tabs") && entry.text.includes("and docs"), entry.text.includes("use spaces")]),
    [
      [a.session_id, true, false],
      [b.session_id, false, true],
    ],
  );

  assert.equal((await d.steer.batchSteer(a, incoming("o/a", 1, 604, "more"), thread("o/a", 1))).result, "done");
  assert.equal((await d.steer.batchSteer(b, incoming("o/b", 2, 605, "more"), thread("o/b", 2))).result, "done");
  await d.steer.settleSteers(a.run_id);
  await d.steer.flushSteers();
  assert.deepEqual(runtime.steers.slice(2).map((entry) => entry.session), [b.session_id], "a's steer was settled, b's sent");

  d.steps.start(a.run_id, () => new Promise(() => {}), "verifying");
  const held = await d.steer.batchSteer(a, incoming("o/a", 1, 606, "now"), thread("o/a", 1));
  assert.deepEqual([held.result, held.answer, held.applied], ["done", "queued", "after-step"], "settled at once, queued");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((steer) => steer.text), ["now"], "kept for the next session");
});

test("a lead idle while a session under it works does not end the phase; once they finish it is prompted once to report", async (t) => {
  const { d, runtime } = rig(t);
  const run = claim(d, "o/a", 1, "building");
  run.baseline_idle = 5;
  let leadIdle = 10;
  let childBusy = true;
  const rt = d.runtime as unknown as { session: (q: { id: string }) => Promise<Session>; cost: (q: { root: string }) => Promise<RunCost> };
  rt.session = async ({ id }) => sessionAt(id, { created: 1, updated: 2, busy: 3, idle: leadIdle }, { outcome: "completed" });
  rt.cost = async ({ root }) => ({
    totalUSD: 0,
    unpriced: false,
    sessions: [
      { id: root, agent: "lead", parent: null, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "done" },
      { id: "ses_builder", agent: "builder", parent: root, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: childBusy ? "active" : "done" },
    ],
  });

  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), false, "the builder still works: the build is not over");
  assert.deepEqual(run.children, { held: true, nudged: false, idle: 10 });
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), false);
  assert.equal(runtime.steers.length, 0);

  childBusy = false;
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), false, "the lead is prompted to report, not delivered yet");
  assert.equal(runtime.steers.length, 1);
  assert.equal(runtime.steers[0]!.session, run.session_id);
  assert.equal(run.baseline_idle, 10, "the lead's next idle ends the phase");
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), false, "still the lead's old idle");

  leadIdle = 20;
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), true, "the lead reported: the phase ends");
  assert.equal(runtime.steers.length, 1, "prompted once");
  d.steps.abort(run.run_id);
  await d.steps.drain();
});

test("a lead woken again when its builder finishes is not done: the phase ends at its next idle, its last words, no prompt", async (t) => {
  const { d, runtime } = rig(t);
  const run = claim(d, "o/a", 1, "building");
  run.baseline_idle = 5;
  // the lead's interim turn ended at 10 ("I've launched the builder ... Waiting for it to finish.")
  let time = { created: 1, updated: 2, busy: 3, idle: 10 };
  let childBusy = true;
  const rt = d.runtime as unknown as { session: (q: { id: string }) => Promise<Session>; cost: (q: { root: string }) => Promise<RunCost> };
  rt.session = async ({ id }) => sessionAt(id, time, { outcome: "completed" });
  rt.cost = async ({ root }) => ({
    totalUSD: 0,
    unpriced: false,
    sessions: [
      { id: root, agent: "lead", parent: null, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "done" },
      { id: "ses_builder", agent: "builder", parent: root, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: childBusy ? "active" : "done" },
    ],
  });
  await pollRun(d, run, false, undefined);
  assert.deepEqual(run.children, { held: true, nudged: false, idle: 10 });

  // the builder ends and its end wakes the lead: busy again, its outcome and idle still the interim turn's
  childBusy = false;
  time = { created: 1, updated: 2, busy: 15, idle: 10 };
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), false, "the lead is busy: its interim text is not its last word");
  assert.equal(runtime.steers.length, 0, "nor is it prompted while it works");

  time = { created: 1, updated: 2, busy: 15, idle: 20 };
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), true, "its final turn ended: the phase ends with its last message");
  assert.equal(runtime.steers.length, 0, "it reported on its own: no prompt");
  d.steps.abort(run.run_id);
  await d.steps.drain();
});

test("a lead idle with every session under it finished ends the phase at once, with no prompt", async (t) => {
  const { d, runtime } = rig(t);
  const run = claim(d, "o/a", 1, "triaging");
  const rt = d.runtime as unknown as { session: (q: { id: string }) => Promise<Session>; cost: (q: { root: string }) => Promise<RunCost> };
  rt.session = async ({ id }) => sessionAt(id, { created: 1, updated: 2, busy: 3, idle: 10 }, { outcome: "completed" });
  rt.cost = async ({ root }) => ({
    totalUSD: 0,
    unpriced: false,
    sessions: [
      { id: root, agent: "lead", parent: null, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "done" },
      { id: "ses_explore", agent: "explore", parent: root, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "done" },
    ],
  });
  await pollRun(d, run, false, undefined);
  assert.equal(d.steps.has(run.run_id), true);
  assert.equal(runtime.steers.length, 0);
  assert.equal(run.children, undefined);
  d.steps.abort(run.run_id);
  await d.steps.drain();
});

interface FakeRuntime {
  steers: Array<{ session: string; text: string }>;
}

const REPO = (slug: string): RepoConfig => ({
  slug,
  base: "main",
  setup: [],
  test: [],
  timeout_min: 60,
  enabled: true,
  max_parallel_runs: 1,
});

function rig(t: { after: (fn: () => void) => void }): { d: Deps; gh: Ports; runtime: FakeRuntime } {
  const dir = mkdtempSync(join(tmpdir(), "abox-steps-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const events: Array<Record<string, unknown>> = [];
  const ledgerLines: Array<Record<string, unknown>> = [];
  const gh = ports();
  const runtime: FakeRuntime = { steers: [] };
  const config = {
    repos: [REPO("o/a"), REPO("o/b")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0 },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const external = testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...gh,
    runtime: {
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => session(id, 0),
      prompt: async ({ id, text }: { id: string; text: string }) => {
        runtime.steers.push({ session: id, text });
        return {};
      },
      // the root's cost is the one the run last measured (the in-process adapter answers it from its last read)
      cost: async ({ root }: { root: string }) => ({
        totalUSD: costs.get(root) ?? 0,
        sessions: [
          { id: root, agent: "lead", parent: null, model: "p/m", costUSD: costs.get(root) ?? 0, tokens: { input: 1, output: 1 }, unpriced: false },
        ],
        unpriced: false,
      }),
      messages: async () => ({ messages: [], next: null }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledgerLines.push(event), events: ledgerLines },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: null,
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: (event: Record<string, unknown>) => events.push(event),
    now: () => Date.parse("2026-11-16T12:00:00Z"),
    tuning: makeTuning({ tickMs: 10 }),
  });
  const d = makeDeps(external);
  (d as unknown as { logged: typeof events }).logged = events;
  return { d, gh, runtime };
}

function logs(d: Deps): Array<Record<string, unknown>> {
  return (d as unknown as { logged: Array<Record<string, unknown>> }).logged;
}

function ledger(d: Deps): Array<Record<string, unknown>> {
  return (d.ledger as unknown as { events: Array<Record<string, unknown>> }).events;
}

let claims = 0;

function claim(d: Deps, repo: string, issue: number, phase: ActiveRun["phase"] = "delivering"): ActiveRun {
  claims += 1;
  const run = {
    run_id: `20261116T120000000Z-run${claims}`,
    source: "fake",
    thread: `${repo}#${issue}`,
    repo,
    number: issue,
    title: "t",
    phase,
    session_id: `ses_${claims}`,
    branch: `agent/issue-${issue}`,
    base: "main",
    change: null,
    started_at: "2026-11-16T11:00:00.000Z",
    timeout_at: "2026-11-16T13:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: true,
  } as ActiveRun;
  d.store.save(run);
  return run;
}

/** The costs the sessions were last read with, by id: the rig's `cost` answers from them. */
const costs = new Map<string, number>();

function session(id: string, cost: number): Session {
  costs.set(id, cost);
  return sessionAt(id, { created: 1, updated: 2, busy: 1 }, { cost });
}

function incoming(repo: string, number: number, id: number, message = ""): Incoming {
  return incomingOf(item(repo, number, id, message)) as Incoming;
}

function thread(repo: string, issue: number): ResolvedThread {
  return { source: "fake", repo, thread: `${repo}#${issue}`, number: issue, title: "t", subject: "thread", replyTo: `issue:${issue}` } as unknown as ResolvedThread;
}
