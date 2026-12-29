/**
 * The stalled run (`daemon/stall.ts`) on a fake clock: `pollRun` over a fake harness whose session, activity
 * and tree each test sets. A silent turn is interrupted once with a flag, its interrupted outcome starts the nudge
 * through the wake path, a second silent window blocks; the nudge off blocks at once; 0 is off; `max_run_min` blocks a
 * long run; a restart keeps the flag. And the lead prompted after its sessions finished completes on a Claude-shaped
 * session (`turns` counting, `idle` a time): its baseline is `turns`.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { SessionCost } from "../src/budgets.js";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { Session } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps, type External } from "../src/daemon/deps.js";
import { pollRun } from "../src/daemon/poll.js";
import { reconsiderWaiting } from "../src/daemon/resume.js";
import { resetTurn } from "../src/daemon/session.js";
import { pastMaxRun } from "../src/daemon/stall.js";
import { STALL_NUDGE } from "../src/harness/neutral.js";
import { classifyBlock } from "../src/run/blockclass.js";
import type { ActiveRun } from "../src/state.js";
import { sessionAt } from "./harness-fixtures.js";
import { ports, type Ports, testExternal } from "./fake-ports.js";

const T = (hhmmss: string): number => Date.parse(`2026-11-22T${hhmmss}Z`);
const iso = (hhmmss: string): string => new Date(T(hhmmss)).toISOString();

const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

/** The fake harness: what `session`, `cost` and `prompt` answer, and what was sent. */
interface Harness {
  session: Session;
  /** The run's tree's activity (ms by session). */
  activity: number;
  /** The sessions under the lead, when a test gives some. */
  children: SessionCost[];
  prompts: Array<{ id: string; text: string; wake?: boolean }>;
  interrupts: string[];
  failPrompt: boolean;
  /** The tree's listing fails (the lead's own `updated` is all agentd sees). */
  failCost: boolean;
}

interface Rig {
  d: Deps;
  io: Ports;
  h: Harness;
  clock: { now: number };
  ledger: Array<Record<string, unknown>>;
  /** agentd started again: new deps over the same state folder and fakes. */
  restart: () => Deps;
}

function rig(t: { after: (fn: () => void) => void }, limits: Record<string, unknown> = {}): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-stall-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports();
  const clock = { now: T("12:00:00") };
  const ledger: Rig["ledger"] = [];
  const h: Harness = {
    session: sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }),
    activity: T("11:55:00"),
    children: [],
    prompts: [],
    interrupts: [],
    failPrompt: false,
    failCost: false,
  };
  const config = {
    repos: [REPO],
    limits: {
      max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0,
      stall_min: 10, stall_nudge: true, max_run_min: 0, max_sessions: 50, ...limits,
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
    runtime: {
      permissions: async () => ({ permissions: [] }),
      session: async () => h.session,
      cost: async ({ root }: { root: string }) => {
        if (h.failCost) throw new Error("the listing failed");
        return {
          totalUSD: 0,
          unpriced: false,
          sessions: [
            { id: root, agent: "lead", parent: null, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: h.session.state === "busy" ? "active" : "done" },
            ...h.children,
          ],
          activity: { [root]: h.activity },
        };
      },
      prompt: async (body: { id: string; text: string; wake?: boolean }) => {
        if (h.failPrompt) throw new Error("the harness refused the prompt");
        h.prompts.push({ id: body.id, text: body.text, ...(body.wake ? { wake: true } : {}) });
        return {};
      },
      interrupt: async ({ id }: { id: string }) => {
        h.interrupts.push(id);
        return { interrupted: true };
      },
      messages: async () => ({ messages: [], next: null }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event) },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: null,
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: () => {},
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), io, h, clock, ledger, restart: () => makeDeps(external) };
}

function running(d: Deps, phase: ActiveRun["phase"] = "building"): ActiveRun {
  const run = {
    run_id: "20261122T110000000Z-oa1",
    source: "fake",
    thread: "o/a#1",
    repo: "o/a",
    number: 1,
    title: "t",
    phase,
    session_id: "ses_run",
    branch: "agent/issue-1",
    base: "main",
    change: null,
    started_at: iso("11:00:00"),
    timeout_at: "2026-11-23T11:00:00.000Z",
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

const stalled = (r: Rig) => r.ledger.filter((event) => event.stage === "stalled");
const busy = (idle?: number) => sessionAt("ses_run", { created: 1, updated: 2, busy: 3, ...(idle === undefined ? {} : { idle, busy: idle + 1 }) });
const ended = (idle: number, outcome: Session["outcome"]) => sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle }, { outcome });

/** Polls once at the time given (the run as the store holds it: a restart's deps read their own). */
async function pollAt(r: Rig, at: string, d: Deps = r.d): Promise<ActiveRun | null> {
  r.clock.now = T(at);
  const run = d.store.get("20261122T110000000Z-oa1");
  if (run) await pollRun(d, run, false, undefined);
  return d.store.get("20261122T110000000Z-oa1");
}

/** The run polled silent past its window, then its turn ended interrupted: the nudge was sent. */
async function nudged(r: Rig): Promise<ActiveRun> {
  running(r.d);
  await pollAt(r, "12:00:00");
  await pollAt(r, "12:05:01");
  r.h.session = ended(50, "interrupted");
  return (await pollAt(r, "12:07:00"))!;
}

async function settle(d: Deps, run: ActiveRun): Promise<void> {
  d.steps.abort(run.run_id);
  await d.steps.drain();
}

test("a turn silent past the window is interrupted once with a flag; its interrupted outcome starts the nudge, then the turn finishes", async (t) => {
  const r = rig(t);
  running(r.d);
  let run = (await pollAt(r, "12:00:00"))!;
  assert.equal(run.last_activity_at, iso("11:55:00"));
  assert.deepEqual(r.h.interrupts, [], "within its window");

  run = (await pollAt(r, "12:05:01"))!;
  assert.deepEqual(r.h.interrupts, ["ses_run"], "interrupted");
  assert.deepEqual(run.stall, { at: iso("12:05:01"), interrupted: true });
  assert.deepEqual(stalled(r).map((e) => [e.action, e.phase, e.last_activity_at, e.stall_min]), [["interrupted", "building", iso("11:55:00"), 10]]);
  assert.deepEqual(r.h.prompts, [], "no prompt queued behind the silent turn");

  run = (await pollAt(r, "12:06:00"))!;
  assert.equal(r.h.interrupts.length, 1, "interrupted once: the flag's own window runs");

  r.h.session = ended(50, "interrupted");
  run = (await pollAt(r, "12:07:00"))!;
  assert.deepEqual(r.h.prompts, [{ id: "ses_run", text: STALL_NUDGE, wake: true }], "the nudge, through the wake path");
  assert.equal(r.d.steps.has(run.run_id), false, "the interrupted outcome never ends the phase");
  assert.equal(run.baseline_idle, 50, "the baseline is the session's turns");
  assert.deepEqual(run.stall, { at: iso("12:05:01"), nudged_at: iso("12:07:00") });
  assert.equal(run.last_activity_at, iso("12:07:00"), "the nudge starts its window");
  assert.deepEqual(stalled(r).map((e) => e.action), ["interrupted", "nudged"]);

  run = (await pollAt(r, "12:08:00"))!;
  assert.equal(r.d.steps.has(run.run_id), false, "the interrupted turn read again is not the nudged one's end");
  r.h.session = busy(50);
  r.h.activity = T("12:14:00");
  run = (await pollAt(r, "12:20:00"))!;
  assert.equal(r.h.interrupts.length, 1, "the agent works again: no second stall");

  r.h.session = ended(70, "completed");
  run = (await pollAt(r, "12:21:00"))!;
  assert.equal(r.d.steps.has(run.run_id), true, "the nudged turn finished: the phase ends as any turn's");
  assert.equal(r.h.prompts.length, 1);
  await settle(r.d, run);
});

test("nudged and silent again: a second window interrupts and blocks with a comment naming the phase, the time and the setting", async (t) => {
  const r = rig(t);
  await nudged(r);
  r.h.session = busy(50);
  assert.ok(await pollAt(r, "12:17:00"), "the nudge's window from its own time");
  assert.equal(await pollAt(r, "12:17:01"), null, "blocked");
  assert.equal(r.h.interrupts.length, 2);
  assert.equal(r.h.prompts.length, 1, "nudged once");
  assert.deepEqual(stalled(r).map((e) => e.action), ["interrupted", "nudged", "blocked"]);
  const comment = r.io.events.replies.at(-1)?.text ?? "";
  assert.match(comment, /the run stalled: no agent activity in its building turn since 2026-11-22T12:07:00\.000Z/);
  assert.match(comment, /limits\.stall_min is 10 min; the agent was nudged once and stayed silent/);
});

test("the nudge off blocks at the first window; a window of 0 never stalls", async (t) => {
  const off = rig(t, { stall_nudge: false });
  running(off.d, "triaging");
  assert.equal(await pollAt(off, "12:05:01"), null);
  assert.deepEqual(off.h.interrupts, ["ses_run"]);
  assert.deepEqual(off.h.prompts, []);
  assert.deepEqual(stalled(off).map((e) => [e.action, e.phase]), [["blocked", "triaging"]]);
  assert.match(off.io.events.replies.at(-1)?.text ?? "", /its triaging turn since 2026-11-22T11:55:00\.000Z \(limits\.stall_min is 10 min and limits\.stall_nudge is false\)/);

  const never = rig(t, { stall_min: 0 });
  running(never.d);
  assert.ok(await pollAt(never, "20:00:00"), "eight silent hours, still running");
  assert.deepEqual(never.h.interrupts, []);
  assert.deepEqual(stalled(never), []);
});

test("a fractional window, and a run with no activity yet counts from its start", async (t) => {
  const r = rig(t, { stall_min: 0.5 });
  running(r.d);
  r.h.activity = 0;
  assert.ok(await pollAt(r, "11:00:30"));
  assert.deepEqual(r.h.interrupts, []);
  await pollAt(r, "11:00:31");
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
});

test("limits.max_run_min interrupts and blocks a run past its start plus the limit; 0 or a longer limit does not", async (t) => {
  const r = rig(t, { max_run_min: 30 });
  running(r.d);
  r.h.activity = T("12:00:00");
  assert.equal(await pollAt(r, "12:00:00"), null);
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  assert.match(r.io.events.replies.at(-1)?.text ?? "", /longer than limits\.max_run_min \(30 min\) since it started at 2026-11-22T11:00:00\.000Z/);
  const reason = String(r.ledger.find((event) => event.stage === "blocked")?.reason ?? "");
  assert.equal(classifyBlock(reason), "timeout", reason);

  const long = rig(t, { max_run_min: 90 });
  running(long.d);
  long.h.activity = T("12:00:00");
  assert.ok(await pollAt(long, "12:00:00"));
  assert.deepEqual(long.h.interrupts, []);
});

test("a waiting run past limits.max_run_min is blocked, never started again; one within it is not", async (t) => {
  const r = rig(t, { max_run_min: 30 });
  const run = running(r.d, "waiting");
  run.session_id = "";
  run.waiting = { reason: "o/a#2 holds the files", since: iso("11:00:00") } as unknown as ActiveRun["waiting"];
  r.d.store.save(run);
  r.clock.now = T("11:29:00");
  assert.equal(pastMaxRun(r.d, run), null, "within the limit");
  r.clock.now = T("12:00:00");
  await reconsiderWaiting(r.d, true);
  assert.equal(r.d.steps.size, 0, "no session started");
  assert.deepEqual(r.h.prompts, []);
  assert.match(r.io.events.replies.at(-1)?.text ?? "", /longer than limits\.max_run_min \(30 min\) since it started at 2026-11-22T11:00:00\.000Z/);
  assert.equal(r.ledger.find((event) => event.stage === "blocked")?.run_id, run.run_id);
  assert.notEqual(r.d.store.get(run.run_id)?.phase, "building");
});

test("a restart between the flagged interrupt and its outcome keeps the flag: the outcome still starts the nudge", async (t) => {
  const r = rig(t);
  running(r.d);
  await pollAt(r, "12:05:01");
  assert.equal(r.h.interrupts.length, 1);
  const after = r.restart();
  assert.deepEqual(after.store.get("20261122T110000000Z-oa1")?.stall, { at: iso("12:05:01"), interrupted: true });
  r.h.session = ended(50, "interrupted");
  const run = await pollAt(r, "12:07:00", after);
  assert.deepEqual(r.h.prompts.map((p) => p.text), [STALL_NUDGE]);
  assert.equal(after.steps.has(run!.run_id), false);
});

test("a flagged interrupt the turn ended otherwise is dropped; one that never ends the turn blocks after its own window", async (t) => {
  const done = rig(t);
  running(done.d);
  await pollAt(done, "12:05:01");
  done.h.session = ended(50, "completed");
  const run = (await pollAt(done, "12:06:00"))!;
  assert.equal(run.stall, undefined, "the turn had finished on its own: no nudge");
  assert.deepEqual(done.h.prompts, []);
  assert.equal(done.d.steps.has(run.run_id), true, "the phase ends with what the agent said");
  await settle(done.d, run);

  const hung = rig(t);
  running(hung.d);
  await pollAt(hung, "12:05:01");
  assert.ok(await pollAt(hung, "12:15:01"), "the flag's window");
  assert.equal(await pollAt(hung, "12:15:02"), null, "the interrupt never took: blocked");
  assert.equal(hung.h.interrupts.length, 2);
  assert.deepEqual(stalled(hung).map((e) => e.action), ["interrupted", "blocked"]);
});

test("a lead idle while a session under it stays silent: the interrupt counts as the nudge, a second window blocks", async (t) => {
  const r = rig(t);
  r.h.session = ended(50, "completed");
  r.h.children = [{ id: "ses_b", agent: "builder", parent: "ses_run", model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "active" }];
  running(r.d);
  let run = (await pollAt(r, "12:00:00"))!;
  assert.equal(run.children?.held, true, "the lead's idle holds for the session under it");
  run = (await pollAt(r, "12:05:01"))!;
  assert.deepEqual(run.stall, { at: iso("12:05:01"), interrupted: true });
  run = (await pollAt(r, "12:05:02"))!;
  assert.deepEqual(run.stall, { at: iso("12:05:01"), nudged_at: iso("12:05:02") }, "the idle lead's interrupt counts as the nudge");
  assert.equal(r.h.interrupts.length, 1, "no interrupt at every tick");
  for (const at of ["12:06:00", "12:10:00", "12:15:02"]) assert.ok(await pollAt(r, at), `still in its window at ${at}`);
  assert.equal(r.h.interrupts.length, 1);
  assert.deepEqual(r.h.prompts, [], "nothing prompted into the idle lead");
  assert.equal(await pollAt(r, "12:15:03"), null, "the second window blocks");
  assert.deepEqual(stalled(r).map((e) => e.action), ["interrupted", "blocked"]);
  const comment = r.io.events.replies.at(-1)?.text ?? "";
  assert.match(comment, /no agent activity in its building turn since 2026-11-22T12:05:02\.000Z/);
  assert.match(comment, /its lead was idle and the sessions under it stayed silent after an interrupt/);
});

test("a nudge the harness refuses blocks the run with its reason", async (t) => {
  const r = rig(t);
  running(r.d);
  await pollAt(r, "12:05:01");
  r.h.session = ended(50, "interrupted");
  r.h.failPrompt = true;
  assert.equal(await pollAt(r, "12:07:00"), null);
  assert.match(r.io.events.replies.at(-1)?.text ?? "", /the run stalled: .*; the nudge could not be sent: the harness refused the prompt/);
});

test("a turn's start is activity and has no stall", () => {
  const run = { stall: { at: iso("12:00:00"), nudged_at: iso("12:01:00") }, last_activity_at: iso("11:00:00") } as unknown as ActiveRun;
  resetTurn(run, "ses_new", 7, 60_000, T("12:30:00"));
  assert.equal(run.last_activity_at, iso("12:30:00"));
  assert.equal(run.stall, undefined);
  assert.equal(run.baseline_idle, 7);
});

test("a Claude-shaped lead (turns counting, idle a time) prompted after its sessions finished completes at its next turn", async (t) => {
  const r = rig(t);
  const run = running(r.d);
  run.baseline_idle = 2;
  r.h.activity = T("12:00:00");
  const claude = (idle: number, turns: number) => sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: idle * 1000 }, { outcome: "completed", turns });
  const builder = (state: string): SessionCost =>
    ({ id: "ses_b", agent: "builder", parent: "ses_run", model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state }) as SessionCost;
  r.h.session = claude(100, 3);
  r.h.children = [builder("active")];
  await pollAt(r, "12:00:00");
  assert.equal(r.d.steps.has(run.run_id), false, "its builder works");
  r.h.children = [builder("done")];
  const after = (await pollAt(r, "12:00:10"))!;
  assert.equal(r.h.prompts.length, 1, "prompted to finish");
  assert.equal(after.baseline_idle, 3, "the baseline is turns, not the idle time");
  await pollAt(r, "12:00:20");
  assert.equal(r.d.steps.has(run.run_id), false, "the prompted turn has not ended");
  r.h.session = claude(200, 4);
  await pollAt(r, "12:00:30");
  assert.equal(r.d.steps.has(run.run_id), true, "its next turn ended: the phase ends");
  await settle(r.d, run);
});

test("a tick whose tree could not be read judges no stall; the next read does", async (t) => {
  const r = rig(t);
  running(r.d);
  await pollAt(r, "12:00:00");
  r.h.failCost = true;
  await pollAt(r, "12:05:01");
  await pollAt(r, "12:20:00");
  assert.deepEqual(r.h.interrupts, [], "the lead's own updated says nothing of a long tool call");
  assert.deepEqual(stalled(r), []);
  r.h.failCost = false;
  await pollAt(r, "12:21:00");
  assert.deepEqual(r.h.interrupts, ["ses_run"], "the tree read again: still silent past the window");
});

test("a flagged interrupt that never ends the turn blocks after its own window, also while the tree cannot be read", async (t) => {
  const hung = rig(t);
  running(hung.d);
  await pollAt(hung, "12:05:01");
  hung.h.failCost = true;
  assert.ok(await pollAt(hung, "12:15:01"), "the flag's window");
  assert.equal(await pollAt(hung, "12:15:02"), null, "the interrupt never took: blocked, the activity unread");
  assert.equal(hung.h.interrupts.length, 2);
  assert.deepEqual(stalled(hung).map((e) => e.action), ["interrupted", "blocked"]);
});

test("a tick whose tree could not be read still holds max_run_min", async (t) => {
  const r = rig(t, { max_run_min: 30 });
  running(r.d);
  r.h.failCost = true;
  const run = await pollAt(r, "12:00:00");
  assert.equal(run, null, "blocked: past its 30 minutes since 11:00");
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
});
