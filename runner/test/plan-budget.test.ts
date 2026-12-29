/**
 * The approved plan's budget where no session may start on it, or none was counted: a phase whose draft was
 * closed under it, a plain resume of a paused phase, a gate's `go`, the next phase after a delivery; and a limit of 0,
 * which is no limit: kept over a restart, and by a raise. `control.test.ts` has the retry's side. A
 * change at a gate, an answered round and a confirmation wait for budget with the person's words kept; a resume that adds
 * too little is refused; a run's cost is counted once over a crash.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { HostError } from "../src/contracts.js";
import { resolveRoleModels, type AgentdConfig } from "../src/config.js";
import { answersWaitRun } from "../src/daemon/answers.js";
import { approvedText } from "../src/daemon/approve.js";
import { confirmWaitRun } from "../src/daemon/confirmwait.js";
import { stopIfContextGone } from "../src/daemon/contexts.js";
import { controlBox, controlSource, type ControlRequest } from "../src/daemon/control.js";
import { startPending } from "../src/daemon/control-source.js";
import { answer, openRound, readDecisions } from "../src/daemon/decisions.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { budgetWaitRun, pauseRun } from "../src/daemon/pause.js";
import { continuePhases, holdUnbegun } from "../src/daemon/phases.js";
import { incomingOf } from "../src/daemon/items.js";
import { noteChange, resolveThread } from "../src/daemon/threads.js";
import { StateStore, type ActiveRun, type ThreadRecord } from "../src/state.js";
import type { TaskState } from "../src/task.js";
import { item, ports, testExternal, type Ports } from "./fake-ports.js";
import { sessionAt } from "./harness-fixtures.js";

const NOW = Date.parse("2026-12-22T12:00:00Z");
const AT = { source: "fake", thread: "o/a#1", repo: "o/a" };
const ADD = "Add budget to continue: `/abox resume budget=+10`.";
const PHASE = /^You are building one phase of a plan[\s\S]*Phase 2, `plans\/1-a\/phase-2-b\.md`/;

interface Rig {
  d: Deps;
  io: Ports;
  dir: string;
  record: ThreadRecord;
  prompts: string[];
  ledger: Array<Record<string, unknown>>;
  replies: () => string[];
  box: (verb: ControlRequest["verb"], extra?: Partial<ControlRequest>) => ReturnType<typeof controlBox>;
  say: (id: number, text: string) => Promise<void>;
}

/** o/a#1 in `state` with abox's draft open and an approved plan of two phases, the second next; its budget 9, `spent` used. */
async function planned(t: { after: (fn: () => void) => void }, state: TaskState, stage: "approval" | "phases", spent: number, limits: Record<string, unknown> = {}): Promise<Rig> {
  const dir = mkdtempSync(join(tmpdir(), "abox-plan-budget-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports({ host: { access: { "o/a": { push: { ok: true }, change: { ok: true } } } } });
  io.events.threads.set("o/a#1", { title: "Add a flag", body: "Please", url: "https://example.invalid/1", author: "alice", labels: [], comments: [], open: true, number: 1 });
  const prompts: string[] = [];
  const ledger: Rig["ledger"] = [];
  const config = {
    repos: [{ slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 }],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1, max_sessions: 50, ...limits },
    mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["fake:alice"] }], model: "p/m", roles: {}, providerEnv: [],
  } as unknown as AgentdConfig;
  const git = { forRepo: () => git, run: async () => "0".repeat(40), tryRun: async () => ({ code: 1, stdout: "", stderr: "" }), fetch: async () => {} };
  let sessions = 0;
  const d = makeDeps(testExternal({
    config, ...io, git,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    workspace: { prepare: async () => ({}), release: async () => ({}) },
    runtime: {
      create: async () => sessionAt(`ses_${++sessions}`, { created: 1, updated: 2 }),
      prompt: async ({ text }: { text: string }) => (prompts.push(text), {}),
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => `20261222T120000000Z-${ledger.length}`, runKeys: () => null },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels({ model: "p/m", roles: {} } as unknown as AgentdConfig),
    modelProblem: null, modelKeys: [], isPaused: () => false, log: () => {}, now: () => NOW, tuning: makeTuning({ tickMs: 10 }),
  }));
  d.state.data.threads["fake:o/a#1"] = { state, rounds: 1, repo: "o/a" } as ThreadRecord;
  const change = await io.host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "t", body: "" });
  noteChange(d, AT, change.id, "agent/issue-1");
  const record = d.state.data.threads["fake:o/a#1"]!;
  const phases = ["a", "b"].map((name, i) => ({ file: `phase-${i + 1}-${name}.md`, title: name, done: 0, total: 1 }));
  record.plan = { stage, dir: "plans/1-a", change: change.id, phase: 2, phases, approved: { by: "fake:alice", at: "2026-12-22T10:00:00.000Z", budget: 9 } };
  record.budget = { limit_usd: 9, spent_usd: spent };
  if (state === "waiting") record.on = "approval";
  return {
    d, io, dir, record, prompts, ledger,
    replies: () => io.events.replies.map((reply) => reply.text),
    box: (verb, extra = {}) => controlBox(d, { verb, task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, ...extra }),
    say: async (id, text) => {
      io.events.push(item("o/a", 1, id, text, { at: new Date(NOW).toISOString() }));
      await discoverMentions(d, d.config.repos);
    },
  };
}

/** A phase's run in flight on o/a#N, at a cost. */
function phaseRun(d: Deps, n: number, cost: number): ActiveRun {
  const run = {
    run_id: `20261222T110000000Z-oa${n}`, source: "fake", thread: `o/a#${n}`, repo: "o/a", number: n, title: "t", phase: "correcting", correction: true,
    session_id: "ses_run", branch: `agent/issue-${n}`, base: "main", change: n === 1 ? "o/a#1" : null, started_at: "2026-12-22T11:00:00.000Z",
    timeout_at: "2026-12-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, verdict: null,
    resume_sent: false, wake_at: null, prompt_queued: true, slot: 0, cost_usd: cost,
  } as unknown as ActiveRun;
  d.store.save(run);
  return run;
}


test("a phase whose draft was closed under it counts its cost once; a retry after a reopen goes on from there", async (t) => {
  const r = await planned(t, "working", "phases", 3);
  const draft = r.io.host.heldChanges.get("o/a#1")!;
  const gone = async (run: ActiveRun): Promise<void> => {
    draft.state = "closed";
    assert.equal(await stopIfContextGone(r.d, run, { change: await r.d.host.change({ id: "o/a#1" }), closed: false }), true);
    draft.state = "open";
  };
  await gone(phaseRun(r.d, 1, 5));
  assert.deepEqual([r.record.state, r.record.budget, r.d.store.list().length], ["blocked", { limit_usd: 9, spent_usd: 8 }, 0]);
  assert.equal((await r.box("retry"))?.answer, "accepted");
  assert.deepEqual([r.record.state, r.record.budget], ["working", { limit_usd: 9, spent_usd: 8 }]);
  // its delivery counted it already
  const delivered = Object.assign(r.d.store.forThread("fake", "o/a#1")!, { cost_usd: 4, carried_usd: 4, delivery: {} });
  await gone(delivered);
  assert.deepEqual(r.record.budget, { limit_usd: 9, spent_usd: 8 });
});

test("a phase paused past its plan's budget: a plain resume is refused and names the one that adds; that one goes on from the handoff", async (t) => {
  const r = await planned(t, "working", "phases", 3);
  await pauseRun(r.d, phaseRun(r.d, 1, 6.2), "person");
  assert.deepEqual([r.record.state, r.record.budget], ["paused", { limit_usd: 9, spent_usd: 9.2 }]);
  assert.match(r.replies().at(-1) ?? "", /`\/abox resume budget=\+10` continues it, `\/abox stop` ends it\./);
  assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["refused", ADD]);
  assert.deepEqual(await r.box("resume", { text: "use the other API" }).then((out) => [out?.answer, out?.why]), ["refused", ADD]);
  await r.say(11, "resume");
  assert.ok(r.replies().at(-1)?.includes(ADD));
  assert.deepEqual([r.record.state, r.prompts.length, r.d.store.list().length], ["paused", 0, 0]);
  assert.equal((await r.box("resume", { options: { budget: 10 } }))?.answer, "accepted");
  assert.deepEqual([r.record.state, r.record.budget?.limit_usd, r.prompts.length], ["working", 19, 1]);
  assert.doesNotMatch(r.prompts[0]!, PHASE);
  // with budget left, with no limit, or with no approved plan, a plain resume goes on
  for (const change of [
    (record: ThreadRecord) => (record.budget!.spent_usd = 8.9),
    (record: ThreadRecord) => (record.budget!.limit_usd = 0),
    (record: ThreadRecord) => delete record.plan!.approved,
    (record: ThreadRecord) => (record.plan!.stage = "done"),
  ]) {
    const other = await planned(t, "paused", "phases", 9.2);
    change(other.record);
    assert.equal((await other.box("resume"))?.answer, "accepted", String(change));
  }
});

test("a phase that waited for budget, its queued resume dropped by a pause, still needs budget and opens from its prompt", async (t) => {
  const r = await planned(t, "cancelled", "phases", 9.2);
  assert.equal((await r.box("retry"))?.why, "The task waits for budget. `/abox resume budget=+10` continues it.");
  const other = phaseRun(r.d, 2, 0);
  await r.say(21, "resume budget=+10");
  assert.equal(r.record.state, "queued");
  await r.say(22, "pause");
  assert.deepEqual([r.record.state, r.record.budget?.limit_usd, r.d.state.data.mentions.pending.length], ["paused", 9, 0]);
  r.d.store.clear(other.run_id);
  assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["refused", ADD]);
  // the pause survives a restart
  const store = new StateStore(join(r.dir, "again.json"));
  store.save(r.d.state.data);
  assert.equal(store.load().threads["fake:o/a#1"]?.plan?.retried, true);
  await r.say(23, "resume budget=+10 use the other API");
  assert.deepEqual([r.record.state, r.record.budget?.limit_usd, r.record.plan?.retried], ["working", 19, undefined]);
  assert.match(r.prompts.at(-1) ?? "", PHASE);
  assert.match(r.prompts.at(-1) ?? "", /## A new direction[\s\S]*use the other API/);
});

test("a gate's go on a used-up budget is refused and names go budget=N, which starts the phase", async (t) => {
  const why = "The plan spent $9.20 of its budget of $9.00. `/abox go budget=N` goes on, with N a new total above that.";
  for (const via of ["box", "source"] as const) {
    const r = await planned(t, "waiting", "approval", 9.2);
    if (via === "box") assert.deepEqual(await r.box("go").then((out) => [out?.answer, out?.why]), ["refused", why]);
    else {
      await r.say(31, "go");
      assert.ok(r.replies().at(-1)?.includes(why));
    }
    assert.deepEqual([r.record.state, r.record.budget, r.prompts.length, r.d.store.list().length], ["waiting", { limit_usd: 9, spent_usd: 9.2 }, 0, 0], via);
    if (via === "box") assert.equal((await r.box("go", { options: { budget: 12 } }))?.answer, "accepted");
    else await r.say(32, "go budget=12");
    assert.deepEqual([r.record.state, r.record.budget], ["working", { limit_usd: 12, spent_usd: 9.2 }], via);
    assert.match(r.prompts.at(-1) ?? "", PHASE);
  }
});

test("a wait for a go says to set the budget again when it is used up, the ending run's cost counted once", async (t) => {
  const said = async (spent: number, cost: number, carried = false): Promise<string> => {
    const r = await planned(t, "working", "phases", spent);
    const run = phaseRun(r.d, 1, cost);
    if (carried) run.carried_usd = cost;
    await holdUnbegun(r.d, run);
    assert.deepEqual([r.record.state, r.record.on], ["waiting", "approval"]);
    return r.replies().at(-1) ?? "";
  };
  const used = "Phase 2 could not start: its run did not begin. `/abox go budget=N` starts it. The plan spent $9.20 of its budget of $9.00, so N must be a new total above that.";
  assert.ok((await said(3, 6.2)).includes(used));
  assert.ok((await said(9.2, 6.2, true)).includes(used));
  assert.match(await said(3, 2), /`\/abox go` starts it\.(?! The plan spent)/);
});

test("the next phase with nothing left of the budget waits for it, with no session; the resume opens that phase from its prompt", async (t) => {
  const r = await planned(t, "working", "phases", 9.2);
  const ended = phaseRun(r.d, 1, 4);
  r.d.store.clear(ended.run_id);
  await continuePhases(r.d, ended);
  assert.deepEqual([r.record.state, r.record.on, r.record.plan?.stage, r.prompts.length, r.d.store.list().length], ["waiting", "budget", "phases", 0, 0]);
  assert.match(r.replies().at(-1) ?? "", /This task reached its budget of \$9\.00 \(\$9\.20 spent\)\. Reply `\/abox resume budget=\+10` to continue with \$10 more\./);
  assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["refused", ADD]);
  await r.say(41, "resume budget=+10");
  assert.deepEqual([r.record.state, r.record.budget], ["working", { limit_usd: 19, spent_usd: 9.2 }]);
  assert.match(r.prompts.at(-1) ?? "", PHASE);
  // a closed draft is said first, and with budget left the phase starts
  const closed = await planned(t, "working", "phases", 9.2);
  closed.io.host.heldChanges.get("o/a#1")!.state = "closed";
  await continuePhases(closed.d, ended);
  assert.match(closed.replies().at(-1) ?? "", /Phase 2 could not start: the plan's draft is not open\./);
  const left = await planned(t, "working", "phases", 8.9);
  await continuePhases(left.d, ended);
  assert.match(left.prompts.at(-1) ?? "", PHASE);
});

test("no limit: an approval with a budget of 0 survives a restart, so a gate's go starts the phase the record names", async (t) => {
  const r = await planned(t, "waiting", "approval", 12, { max_cost_per_run_usd: 0 });
  r.record.plan!.approved!.budget = 0;
  r.record.budget = { limit_usd: 0, spent_usd: 12 };
  const store = new StateStore(join(r.dir, "again.json"));
  store.save(r.d.state.data);
  Object.assign(r.d.state.data, store.load());
  const record = r.d.state.data.threads["fake:o/a#1"]!;
  assert.equal(record.plan?.approved?.budget, 0);
  assert.equal((await r.box("go"))?.answer, "accepted");
  assert.deepEqual([record.plan?.phase, record.budget], [2, { limit_usd: 0, spent_usd: 12 }]);
  assert.match(r.prompts.at(-1) ?? "", PHASE);
  assert.match(r.replies().at(-1) ?? "", /Approved by an admin, with no budget limit\./);
  assert.equal(approvedText(undefined, 0), "Approved, with no budget limit.");
});

test("no limit stays no limit when a resume adds budget, and the reply says so", async (t) => {
  for (const via of ["box", "source"] as const) {
    const r = await planned(t, "paused", "phases", 12, { max_cost_per_run_usd: 0 });
    r.record.budget = { limit_usd: 0, spent_usd: 12 };
    if (via === "box") await r.box("resume", { options: { budget: 10 } });
    else await r.say(51, "resume budget=+10");
    assert.deepEqual([r.record.state, r.record.budget], ["working", { limit_usd: 0, spent_usd: 12 }], via);
    assert.match(r.replies().at(-1) ?? "", /Resumed(?: by an admin)?\. The task has no budget limit, so nothing was added\./);
  }
});

/** A restart: the state as the file holds it, in the daemon; the task's record there. */
function reloaded(r: Rig): ThreadRecord {
  const store = new StateStore(join(r.dir, "restart.json"));
  store.save(r.d.state.data);
  Object.assign(r.d.state.data, store.load());
  return r.d.state.data.threads["fake:o/a#1"]!;
}

/** A change to the plan as the interpreter hands it on: a person's words, read as a steer. */
async function tell(r: Rig, id: number, text: string): Promise<{ answer: string; why: string }> {
  const incoming = incomingOf(item("o/a", 1, id, text, { at: new Date(NOW).toISOString() }))!;
  return await controlSource(r.d, r.d.config.repos[0]!, incoming, await resolveThread(r.d, incoming));
}

const WAITS = "The task waits for budget. `/abox resume budget=+10` continues it.";
const REACHED = "This task reached its budget of $9.00 ($9.20 spent). Reply `/abox resume budget=+10` to continue with $10 more.";
const PLANNING = /^You (?!are building one phase)/;
const QUESTIONS = [{ topic: "Database", question: "Postgres or SQLite?", recommended: "SQLite" }];
/** No session, and the task waits for budget. */
const waitsFor = (r: Rig, record: ThreadRecord): void =>
  assert.deepEqual([record.state, record.on, record.budget?.hit, r.prompts.length, r.d.store.list().length], ["waiting", "budget", "run", 0, 0]);

test("a change at a gate on a used-up budget starts no session: the resume with budget revises the plan with it", async (t) => {
  for (const busy of [false, true]) {
    const r = await planned(t, "waiting", "approval", 9.2);
    // it needs no slot to wait
    const other = busy ? phaseRun(r.d, 2, 0) : null;
    assert.equal((await tell(r, 61, "split phase 2 in two")).why, WAITS);
    if (other) r.d.store.clear(other.run_id);
    const record = reloaded(r);
    waitsFor(r, record);
    assert.deepEqual([record.plan?.stage, record.plan?.approved?.budget, record.steers?.map((steer) => [steer.by, steer.text])], ["planning", 9, [["alice", "split phase 2 in two"]]]);
    assert.ok(r.replies().at(-1)?.includes(`${REACHED} The change is kept, and that session revises the plan with it.`), r.replies().at(-1) ?? "");
    assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["refused", ADD]);
    await r.say(62, "resume budget=+10 keep the names");
    const run = r.d.store.forThread("fake", "o/a#1");
    assert.deepEqual([record.state, record.budget, run?.phase, run?.correction, r.prompts.length], ["working", { limit_usd: 19, spent_usd: 9.2 }, "planning", true, 1]);
    assert.match(r.prompts[0]!, PLANNING);
    assert.match(r.prompts[0]!, /split phase 2 in two/);
    assert.match(r.prompts[0]!, /keep the names/);
    assert.equal(record.steers, undefined, "the session has it");
  }
  // with budget left, or with no limit, it revises at once
  for (const budget of [{ limit_usd: 9, spent_usd: 8.9 }, { limit_usd: 0, spent_usd: 12 }]) {
    const r = await planned(t, "waiting", "approval", 0);
    r.record.budget = budget;
    await tell(r, 63, "split phase 2 in two");
    assert.deepEqual([r.record.state, r.record.budget, r.prompts.length], ["working", budget, 1]);
  }
  // a closed draft is said first, with nothing kept
  const closed = await planned(t, "waiting", "approval", 9.2);
  closed.io.host.heldChanges.get("o/a#1")!.state = "closed";
  await tell(closed, 64, "split phase 2 in two");
  assert.match(closed.replies().at(-1) ?? "", /is not open, so abox cannot change it\./);
  assert.deepEqual([closed.record.plan?.stage, closed.record.steers, closed.record.budget?.hit], ["approval", undefined, undefined]);
});

test("a round answered on a used-up budget starts no session: the resume with budget brings the answers", async (t) => {
  for (const via of ["box", "source"] as const) {
    for (const stage of ["phases", "planning"] as const) {
      const r = await planned(t, "waiting", "phases", 9.2);
      r.record.plan!.stage = stage;
      r.record.on = "answers";
      openRound(r.d, AT, "lead", QUESTIONS, []);
      // it needs no slot to wait
      const other = stage === "planning" ? phaseRun(r.d, 2, 0) : null;
      if (via === "box") assert.deepEqual(await r.box("go").then((out) => [out?.answer, out?.why]), ["accepted", WAITS]);
      else await r.say(71, "go");
      if (other) r.d.store.clear(other.run_id);
      const record = reloaded(r);
      waitsFor(r, record);
      assert.equal(readDecisions(r.d, AT)[0]?.answer, "SQLite");
      assert.ok(r.replies().at(-1)?.includes(`${REACHED} The answers are kept for that session.`), r.replies().at(-1) ?? "");
      assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["refused", ADD]);
      const text = stage === "planning" ? "keep the names" : undefined;
      assert.equal((await r.box("resume", { options: { budget: 10 }, ...(text !== undefined ? { text } : {}) }))?.answer, "accepted");
      assert.deepEqual([record.state, record.budget, record.round?.owed, r.prompts.length], ["working", { limit_usd: 19, spent_usd: 9.2 }, undefined, 1], `${via} ${stage}`);
      assert.match(r.prompts[0]!, /## Answers to your questions[\s\S]*1\. Database: Postgres or SQLite\?\n   Answer: SQLite/);
      if (text !== undefined) assert.match(r.prompts[0]!, /## A new direction[\s\S]*keep the names/);
      assert.equal(r.d.store.forThread("fake", "o/a#1")?.phase, stage === "planning" ? "planning" : "correcting");
    }
  }
  // with budget left the answers go on at once
  const left = await planned(t, "waiting", "phases", 8.9);
  left.record.on = "answers";
  openRound(left.d, AT, "lead", QUESTIONS, []);
  assert.equal((await left.box("go"))?.answer, "accepted");
  assert.deepEqual([left.record.state, left.prompts.length], ["working", 1]);
});

/** The task held for a confirmation of decision 1 (Postgres to SQLite), from `from`. */
async function confirms(t: { after: (fn: () => void) => void }, stage: "approval" | "phases", from: TaskState): Promise<Rig> {
  const r = await planned(t, "waiting", stage, 9.2);
  openRound(r.d, AT, "lead", QUESTIONS, []);
  answer(r.d, AT, 1, "Postgres", "reply", "fake:alice", []);
  delete r.record.round;
  r.record.on = "confirm";
  r.record.confirm = { changes: [{ n: 1, now: "SQLite" }], by: "fake:alice", at: "2026-12-22T11:00:00.000Z", from, text: "use SQLite after all", held: true };
  return r;
}

test("a yes or a no to a held change on a used-up budget starts no session: the resume with budget has the change", async (t) => {
  for (const reply of ["yes", "no"] as const) {
    const r = await confirms(t, "phases", "working");
    await r.say(81, reply);
    const record = reloaded(r);
    waitsFor(r, record);
    assert.deepEqual([record.confirm, readDecisions(r.d, AT)[0]?.answer], [undefined, reply === "yes" ? "SQLite" : "Postgres"]);
    const note = reply === "yes" ? "The change is confirmed, and it is kept for that session." : "The decisions stay as they are.";
    assert.ok(r.replies().at(-1)?.includes(`${REACHED} ${note}`), r.replies().at(-1) ?? "");
    await r.say(82, "resume budget=+10");
    assert.deepEqual([record.state, record.budget?.limit_usd, r.prompts.length], ["working", 19, 1]);
    const change = /Alice[\s\S]*A person changed decision 1 to SQLite: use SQLite after all/;
    if (reply === "yes") assert.match(r.prompts[0]!, change);
    else assert.doesNotMatch(r.prompts[0]!, change);
  }
  // at a gate a yes revises the plan, once there is budget
  const gate = await confirms(t, "approval", "waiting");
  await gate.say(83, "yes");
  waitsFor(gate, gate.record);
  assert.deepEqual([gate.record.plan?.stage, gate.record.steers?.map((steer) => steer.text)], ["planning", ["use SQLite after all"]]);
  await gate.say(84, "resume budget=+10");
  assert.equal(gate.d.store.forThread("fake", "o/a#1")?.phase, "planning");
  assert.match(gate.prompts[0] ?? "", /use SQLite after all/);
});

test("a resume that adds too little to a plan's budget is refused with the least that goes on, and adds nothing", async (t) => {
  const refused = async (via: "box" | "source", spent: number, usd: number, why: string): Promise<Rig> => {
    const r = await planned(t, "paused", "phases", spent);
    if (via === "box") assert.deepEqual(await r.box("resume", { options: { budget: usd } }).then((out) => [out?.answer, out?.why]), ["refused", why]);
    else {
      await r.say(91, `resume budget=+${usd}`);
      assert.ok(r.replies().at(-1)?.includes(why), r.replies().at(-1) ?? "");
    }
    assert.deepEqual([r.record.state, r.record.budget, r.prompts.length, r.d.store.list().length], ["paused", { limit_usd: 9, spent_usd: spent }, 0, 0]);
    return r;
  };
  for (const via of ["box", "source"] as const) {
    // $25 of $9: 16 more leaves nothing to spend, 17 goes on
    const r = await refused(via, 25, 16, "The plan spent $25.00 of its budget of $9.00, so $16 more does not continue it. Add at least $17: `/abox resume budget=+17`.");
    assert.equal((await r.box("resume"))?.why, "Add budget to continue: `/abox resume budget=+17`.");
    assert.equal((await r.box("resume", { options: { budget: 17 } }))?.answer, "accepted");
    assert.deepEqual([r.record.state, r.record.budget], ["working", { limit_usd: 26, spent_usd: 25 }]);
    // the most one resume adds goes on, or it is said that none can
    await refused(via, 108.5, 99, "The plan spent $108.50 of its budget of $9.00, so $99 more does not continue it. Add at least $100: `/abox resume budget=+100`.");
    await refused(via, 109, 100, "The plan spent $109.00 of its budget of $9.00. The task needs $101 more, and one resume adds at most $100, so no resume can continue it. `/abox stop` ends it.");
  }
  // the waits' words name a resume that goes on
  const next = await planned(t, "working", "phases", 25);
  const ended = phaseRun(next.d, 1, 4);
  next.d.store.clear(ended.run_id);
  await continuePhases(next.d, ended);
  assert.match(next.replies().at(-1) ?? "", /\(\$25\.00 spent\)\. Reply `\/abox resume budget=\+17` to continue with \$17 more\./);
  assert.equal((await next.box("pause"))?.why, "It waits for budget. `/abox resume budget=+17` continues it, and `/abox stop` ends it.");
  // a budget outside a plan, and no limit, take any raise
  for (const change of [(record: ThreadRecord) => delete record.plan, (record: ThreadRecord) => (record.budget!.limit_usd = 0)]) {
    const other = await planned(t, "paused", "phases", 25);
    change(other.record);
    assert.equal((await other.box("resume", { options: { budget: 1 } }))?.answer, "accepted", String(change));
  }
});

test("a crash between a run's counted cost and its end counts it once", async (t) => {
  const ends: Array<[string, (d: Deps, run: ActiveRun) => Promise<void>]> = [
    ["pause", (d, run) => pauseRun(d, run, "person")],
    ["budget", (d, run) => budgetWaitRun(d, run)],
    ["answers", (d, run) => answersWaitRun(d, run, QUESTIONS)],
    ["confirm", (d, run) => {
      d.state.data.threads["fake:o/a#1"]!.confirm ??= { changes: [{ n: 1, now: "SQLite" }], by: "fake:alice", at: "2026-12-22T11:00:00.000Z", from: "working", text: "use SQLite" };
      return confirmWaitRun(d, run);
    }],
  ];
  for (const [name, end] of ends) {
    const r = await planned(t, "working", "phases", 3);
    const run = phaseRun(r.d, 1, 1.5);
    const { drainTrail } = r.d.trails;
    // the state saved there (another task's save), then agentd dies
    r.d.trails.drainTrail = async () => {
      r.d.state.save();
      throw new Error("agentd died");
    };
    await assert.rejects(end(r.d, run), /agentd died/, name);
    r.d.trails.drainTrail = drainTrail;
    Object.assign(r.d.state.data, new StateStore(join(r.dir, "state.json")).load());
    const again = r.d.store.get(run.run_id)!;
    // what it cost since is added too
    again.cost_usd = 1.75;
    await end(r.d, again);
    const { budget } = r.d.state.data.threads["fake:o/a#1"]!;
    assert.deepEqual([budget?.limit_usd, budget?.spent_usd, r.d.store.list().length], [9, 4.75, 0], name);
  }
});

const AGAIN = "The plan waits for approval again.";
const GO = "Reply to change it, or `/abox go` to approve it.";

/** o/a#1 paused by a person while its plan waited for approval: at a gate, or (`first`) a plan nobody approved yet. */
async function pausedGate(t: { after: (fn: () => void) => void }, spent: number, first = false): Promise<Rig> {
  const r = await planned(t, "waiting", "approval", spent);
  if (first) {
    delete r.record.plan!.approved;
    delete r.record.plan!.phase;
    r.record.budget = { limit_usd: 2, spent_usd: spent };
  }
  assert.equal((await r.box("pause"))?.answer, "accepted");
  assert.deepEqual([r.record.state, r.record.plan?.stage], ["paused", "approval"]);
  assert.match(r.replies().at(-1) ?? "", /`\/abox resume` continues it, `\/abox stop` ends it\./, "a plain resume does, with the budget used up too");
  return r;
}

test("a resume of a task paused at its plan's approval puts the plan back to its wait, with no session and no slot", async (t) => {
  for (const via of ["box", "source"] as const) {
    for (const first of [false, true]) {
      const r = await pausedGate(t, 1.5, first);
      const { budget } = r.record;
      // the slot is taken, and the day's cap is reached: nothing starts, so neither holds it
      const other = phaseRun(r.d, 2, 0);
      r.d.state.data.spend = { ...r.d.state.data.spend, "2026-12-22": 99 };
      if (via === "box") assert.deepEqual(await r.box("resume").then((out) => [out?.answer, out?.why]), ["accepted", AGAIN]);
      else await r.say(101, "resume");
      const record = reloaded(r);
      assert.deepEqual([record.state, record.on, record.plan?.stage, record.paused, record.budget], ["waiting", "approval", "approval", undefined, budget], via);
      assert.deepEqual([r.prompts.length, r.d.store.list().length, r.d.state.data.mentions.pending.length], [0, 1, 0]);
      assert.equal(r.replies().length, 2, "the pause's, then one reply");
      assert.ok(r.replies().at(-1)?.includes(via === "box" ? `The plan waits for approval again, as an admin asked. ${GO}` : `@alice ${AGAIN} ${GO}`), r.replies().at(-1) ?? "");
      // the approval goes on from there
      r.d.store.clear(other.run_id);
      r.d.state.data.spend = {};
      assert.equal((await r.box("go"))?.answer, "accepted");
      assert.deepEqual([record.state, record.plan?.stage, record.plan?.phase], ["working", "phases", first ? 1 : 2]);
    }
  }
});

test("that resume with the budget used up, a budget to add or a plan that is not valid: the reply says what goes on", async (t) => {
  const said = async (r: Rig, id: number, text: string): Promise<string> => {
    await r.say(id, text);
    assert.deepEqual([r.record.state, r.record.on, r.prompts.length, r.d.store.list().length], ["waiting", "approval", 0, 0], text);
    return r.replies().at(-1) ?? "";
  };
  const spent = await pausedGate(t, 9.2);
  assert.ok((await said(spent, 111, "resume")).includes(`${AGAIN} Reply to change it, or \`/abox go budget=N\` to approve it, with N a new total above the $9.20 spent.`));
  assert.deepEqual(spent.record.budget, { limit_usd: 9, spent_usd: 9.2 });
  // an approved plan's budget takes the raise, once
  const raised = await pausedGate(t, 9.2);
  assert.ok((await said(raised, 112, "resume budget=+10")).includes(`${AGAIN} The budget is $19.00 now. ${GO}`));
  assert.deepEqual(raised.record.budget, { limit_usd: 19, spent_usd: 9.2 });
  // too little is refused, as anywhere
  const little = await pausedGate(t, 25);
  assert.match((await little.box("resume", { options: { budget: 5 } }))?.why ?? "", /Add at least \$17/);
  assert.equal(little.record.state, "paused");
  // before the approval there is no budget to add to
  const first = await pausedGate(t, 1.5, true);
  const why = `${AGAIN} The $10 was not added: \`/abox go budget=N\` sets the budget when it approves the plan.`;
  assert.equal((await first.box("resume", { options: { budget: 10 } }))?.why, why);
  assert.deepEqual([first.record.state, first.record.budget], ["waiting", { limit_usd: 2, spent_usd: 1.5 }]);
  const invalid = await pausedGate(t, 1.5, true);
  invalid.record.plan!.invalid = "The plan has no README.md";
  assert.ok((await said(invalid, 113, "resume")).includes(`${AGAIN} The plan is not valid: the plan has no README.md. Reply to change it.`));
});

test("that resume with words, its own or kept while paused, revises the plan with them", async (t) => {
  for (const via of ["box", "source", "kept"] as const) {
    for (const first of [false, true]) {
      const r = await pausedGate(t, 1.9, first);
      if (via === "box") assert.deepEqual(await r.box("resume", { text: "split phase 2 in two" }).then((out) => [out?.answer, out?.why]), ["accepted", "abox started revising the plan."]);
      else if (via === "source") await r.say(121, "resume split phase 2 in two");
      else {
        r.record.steers = [{ by: "alice", text: "split phase 2 in two", at: "2026-12-22T11:30:00.000Z" }];
        assert.equal((await r.box("resume"))?.answer, "accepted");
      }
      const run = r.d.store.forThread("fake", "o/a#1");
      // a plan not approved yet: a run's fresh budget, as any change to it
      const budget = first ? { limit_usd: 2, spent_usd: 0 } : { limit_usd: 9, spent_usd: 1.9 };
      assert.deepEqual([r.record.state, r.record.plan?.stage, r.record.budget, run?.phase, r.prompts.length], ["working", "planning", budget, "planning", 1], `${via} ${first}`);
      assert.match(r.prompts[0]!, PLANNING);
      assert.match(r.prompts[0]!, /split phase 2 in two/);
      assert.equal(r.record.steers, undefined);
    }
  }
  // a busy slot queues it with its words
  const queued = await pausedGate(t, 1.9);
  const other = phaseRun(queued.d, 2, 0);
  await queued.say(122, "resume split phase 2 in two");
  assert.deepEqual([queued.record.state, queued.record.plan?.stage, queued.prompts.length], ["queued", "approval", 0]);
  queued.d.store.clear(other.run_id);
  await startPending(queued.d);
  assert.deepEqual([queued.record.state, queued.record.plan?.stage, queued.prompts.length], ["working", "planning", 1]);
  assert.match(queued.prompts[0]!, /split phase 2 in two/);
  // a closed draft, and a budget used up, are said, and nothing starts
  const closed = await pausedGate(t, 1.9);
  closed.io.host.heldChanges.get("o/a#1")!.state = "closed";
  assert.match((await closed.box("resume", { text: "split phase 2 in two" }))?.why ?? "", /is not open, so abox cannot change it\. `\/abox stop` ends the task\./);
  const spent = await pausedGate(t, 9.2);
  assert.equal((await spent.box("resume", { text: "split phase 2 in two" }))?.why, ADD);
  for (const r of [closed, spent]) assert.deepEqual([r.record.state, r.record.plan?.stage, r.prompts.length], ["paused", "approval", 0]);
  // a start that fails leaves the pause, the plan and the budget as they were
  const failed = await pausedGate(t, 1.9, true);
  const { prompt } = failed.d.runtime;
  failed.d.runtime.prompt = async () => { throw new Error("no harness"); };
  assert.equal(await failed.box("resume", { text: "split phase 2 in two" }), null);
  assert.deepEqual([failed.record.state, failed.record.plan?.stage, failed.record.budget], ["paused", "approval", { limit_usd: 2, spent_usd: 1.9 }]);
  failed.d.runtime.prompt = prompt;
  // (the fake git leaves a repository folder that a second start refuses)
  rmSync(failed.d.paths.reposRoot, { recursive: true, force: true });
  assert.equal((await failed.box("resume", { text: "split phase 2 in two" }))?.answer, "accepted");
});

test("a retry's words on a used-up plan budget are kept: the resume's session reads them", async (t) => {
  for (const via of ["box", "source"] as const) {
    for (const stage of ["phases", "approval"] as const) {
      const r = await planned(t, "cancelled", stage, 9.2);
      const kept = stage === "phases" ? "The direction is kept, and that session builds the phase with it." : "The change is kept, and that session revises the plan with it.";
      if (via === "box") assert.equal((await r.box("retry", { text: "use the other API" }))?.why, `${WAITS} ${kept}`);
      else await r.say(131, "retry use the other API");
      const record = reloaded(r);
      waitsFor(r, record);
      assert.deepEqual(record.steers?.map((steer) => [steer.by, steer.text, steer.via]), [via === "box" ? ["admin", "use the other API", "cli"] : ["alice", "use the other API", undefined]]);
      assert.ok(r.replies().at(-1)?.includes(`${REACHED} ${kept}`), r.replies().at(-1) ?? "");
      await r.say(132, "resume budget=+10 keep the names");
      assert.deepEqual([record.state, r.prompts.length, record.steers], ["working", 1, undefined], `${via} ${stage}`);
      assert.match(r.prompts[0]!, stage === "phases" ? PHASE : PLANNING);
      assert.match(r.prompts[0]!, /use the other API/);
      assert.match(r.prompts[0]!, /keep the names/);
    }
  }
  // a retry with no words keeps nothing and says nothing of it
  const bare = await planned(t, "cancelled", "phases", 9.2);
  assert.equal((await bare.box("retry"))?.why, WAITS);
  assert.deepEqual([bare.record.steers, /is kept/.test(bare.replies().at(-1) ?? "")], [undefined, false]);
});

const NO_DRAFT = "The plan's change is not open, so abox cannot change it. `/abox stop` ends the task.";
const close = (r: Rig): void => void (r.io.host.heldChanges.get("o/a#1")!.state = "closed");

test("an approved plan whose draft was closed: a resume with budget is refused, adds nothing and starts no session, and so is a retry", async (t) => {
  for (const via of ["box", "source"] as const) {
    for (const stage of ["planning", "phases"] as const) {
      const r = await planned(t, "waiting", "approval", 9.2);
      if (stage === "planning") await tell(r, 131, "split phase 2 in two");
      else Object.assign(r.record, { on: "budget", plan: { ...r.record.plan, stage, retried: true }, budget: { ...r.record.budget, hit: "run" } });
      assert.deepEqual([r.record.plan?.stage, r.record.budget?.hit], [stage, "run"]);
      close(r);
      if (via === "box") assert.deepEqual(await r.box("resume", { options: { budget: 10 } }).then((out) => [out?.answer, out?.why]), ["refused", NO_DRAFT]);
      else {
        await r.say(132, "resume budget=+10");
        assert.ok(r.replies().at(-1)?.includes(NO_DRAFT), r.replies().at(-1) ?? "");
      }
      waitsFor(r, r.record);
      assert.deepEqual([r.record.budget?.limit_usd, r.record.steers?.length], [9, stage === "planning" ? 1 : undefined]);
      // open again, the same resume goes on
      r.io.host.heldChanges.get("o/a#1")!.state = "open";
      assert.equal((await r.box("resume", { options: { budget: 10 } }))?.answer, "accepted");
      assert.equal(r.prompts.length, 1);
    }
    // the retry of the task its close blocked: with budget left or none, nothing starts and no wait names a resume
    for (const spent of [3, 9.2]) {
      for (const stage of ["planning", "phases"] as const) {
        const r = await planned(t, "blocked", "phases", spent);
        r.record.plan!.stage = stage;
        r.record.completed = { state: "closed", change: "o/a#1", at: "2026-12-22T11:00:00.000Z", commented: true };
        close(r);
        if (via === "box") assert.deepEqual(await r.box("retry", { text: "again" }).then((out) => [out?.answer, out?.why]), ["refused", NO_DRAFT]);
        else {
          await r.say(133, "retry again");
          assert.ok(r.replies().at(-1)?.includes(NO_DRAFT), r.replies().at(-1) ?? "");
        }
        assert.deepEqual([r.record.state, r.record.plan?.stage, r.record.steers, r.prompts.length, r.d.store.list().length], ["blocked", stage, undefined, 0, 0]);
        // and its resume says what goes on
        const why = "The plan's change was closed, so there is nothing to resume. Open the change again and comment `/abox retry` to go on with the plan. Or `/abox stop` ends the task.";
        assert.equal((await r.box("resume", { options: { budget: 10 } }))?.why, why);
      }
    }
  }
});

test("a plan not approved yet whose draft was closed: a change, a retry and a resume are refused before any session or budget; open again, it goes on", async (t) => {
  const GOES_ON = "The plan's change was closed, so there is nothing to resume. Open the change again and comment `/abox retry` to go on with the plan. Or `/abox stop` ends the task.";
  const unapproved = async (state: TaskState, stage: "approval" | "planning"): Promise<Rig> => {
    const r = await planned(t, state, "approval", 1.5);
    delete r.record.plan!.approved;
    r.record.plan!.stage = stage;
    r.record.budget = { limit_usd: 2, spent_usd: 1.5 };
    close(r);
    return r;
  };
  const cases = [
    ["waiting", "approval", "split phase 2 in two"],
    ["blocked", "approval", "retry"], ["blocked", "approval", "retry split phase 2 in two"], ["blocked", "planning", "retry"],
    ["paused", "approval", "resume"], ["paused", "approval", "resume split phase 2 in two"], ["paused", "planning", "resume budget=+5"],
  ] as const;
  for (const [i, [state, stage, words]] of cases.entries()) {
    for (const via of ["source", "box"] as const) {
      const [verb = "", ...rest] = words.split(" ");
      if (via === "box" && state === "waiting") continue; // a change is a source's message
      const r = await unapproved(state, stage);
      const what = `${state} ${stage}, ${words}, ${via}`;
      if (via === "source") {
        await (state === "waiting" ? tell(r, 150 + i, words) : r.say(150 + i, words));
        assert.ok(r.replies().at(-1)?.includes(NO_DRAFT), `${what}: ${r.replies().at(-1)}`);
      } else {
        const options = words.includes("budget=") ? { options: { budget: 5 } } : { text: rest.join(" ") };
        assert.deepEqual(await r.box(verb as "retry" | "resume", options).then((out) => [out?.answer, out?.why]), ["refused", NO_DRAFT], what);
      }
      assert.deepEqual([r.record.state, r.record.plan?.stage, r.record.budget, r.record.steers, r.prompts.length, r.d.store.list().length],
        [state, stage, { limit_usd: 2, spent_usd: 1.5 }, undefined, 0, 0], what);
    }
  }
  // the task that the close blocked: its resume names what goes on, and that does
  const r = await unapproved("blocked", "approval");
  r.record.completed = { state: "closed", change: "o/a#1", at: "2026-12-22T11:00:00.000Z", commented: true };
  assert.equal((await r.box("resume"))?.why, GOES_ON);
  r.io.host.heldChanges.get("o/a#1")!.state = "open";
  assert.equal((await r.box("retry"))?.why, AGAIN);
  assert.deepEqual([r.record.state, r.record.on, r.prompts.length], ["waiting", "approval", 0]);
  assert.equal((await r.box("go"))?.answer, "accepted");
  assert.deepEqual([r.record.state, r.record.plan?.stage], ["working", "phases"]);
  // an earlier task's change that is still open here is not the plan's draft: no message revises the plan in it
  const other = await planned(t, "waiting", "approval", 1.5);
  delete other.record.plan!.approved;
  other.record.plan!.change = "o/a#99";
  delete other.record.changes;
  const { host } = other.d;
  const changes = host.changes.bind(host);
  host.changes = async (query) => ({ changes: (await changes(query)).changes.map((change) => ({ ...change, thread: "o/a#1" })) }); // the host's word
  await tell(other, 170, "split phase 2 in two");
  assert.ok(other.replies().at(-1)?.includes(NO_DRAFT), String(other.replies().at(-1)));
  assert.deepEqual([other.record.state, other.prompts.length, other.d.store.list().length], ["waiting", 0, 0]);
  // a first plan that never had a draft plans again
  const first = await unapproved("blocked", "planning");
  delete first.record.plan!.change;
  first.record.changes = [];
  assert.equal((await first.box("retry"))?.answer, "accepted");
});

test("the day's cap with the plan's budget used up too: every text names a resume that adds enough", async (t) => {
  const day = "The box reached its daily budget of $15.00. The task continues when you resume it after the day's spend is under the cap (UTC), or after an admin raises `limits.max_cost_per_day_usd`.";
  // the phase's end, $9.40 or $25 of $9
  for (const [cost, spent, usd] of [[6.4, "9.40", 10], [22, "25.00", 17]] as const) {
    const r = await planned(t, "working", "phases", 3);
    const run = phaseRun(r.d, 1, cost);
    run.budget_hit = "day";
    await budgetWaitRun(r.d, run);
    const resume = `\`/abox resume budget=+${usd}\``;
    const words = `${day} The plan spent $${spent} of its budget of $9.00 too. The resume must add budget: ${resume}.`;
    assert.ok(r.replies().at(-1)?.includes(words), r.replies().at(-1) ?? "");
    const waits = `It waits for budget. ${resume} continues it, and \`/abox stop\` ends it.`;
    assert.equal((await r.box("retry"))?.why, waits);
    assert.equal((await r.box("pause"))?.why, waits);
    assert.equal((await r.box("resume"))?.why, `Add budget to continue: ${resume}.`);
    // the cap still reached: the refusal says both
    r.d.state.data.spend = { "2026-12-22": 15 };
    assert.equal((await r.box("resume"))?.why, words);
    r.d.state.data.spend = {};
    assert.equal((await r.box("resume", { options: { budget: usd } }))?.answer, "accepted");
    assert.equal(r.prompts.length, 1);
  }
  // past what one resume adds
  const past = await planned(t, "waiting", "phases", 109);
  Object.assign(past.record, { on: "budget", budget: { ...past.record.budget, hit: "day" } });
  assert.match((await past.box("retry"))?.why ?? "", /^It waits for budget\. The task needs \$101 more, .* `\/abox stop` ends it\.$/);
  // with budget left a plain resume goes on
  const left = await planned(t, "waiting", "phases", 3);
  Object.assign(left.record, { on: "budget", budget: { ...left.record.budget, hit: "day" } });
  assert.equal((await left.box("retry"))?.why, "It waits for budget. `/abox resume` continues it, and `/abox stop` ends it.");
  assert.equal((await left.box("resume"))?.answer, "accepted");
});

test("a yes at a gate whose host call or session fails keeps the change until the plan is revised with it, once", async (t) => {
  for (const [fails, spent] of [["transient", 3], ["transient", 9.2], ["rate", 3], ["session", 3]] as const) {
    const r = await confirms(t, "approval", "waiting");
    r.record.budget!.spent_usd = spent;
    const { host, runtime } = r.d;
    const { changes } = host;
    const { prompt } = runtime;
    if (fails !== "session") host.changes = async () => { throw new HostError(fails, "no answer"); };
    else runtime.prompt = async () => { throw new Error("no harness"); };
    const yes = incomingOf(item("o/a", 1, 141, "yes", { at: new Date(NOW).toISOString() }))!;
    // (a call that throws gives the message again, as an answer of `retry` does: `discover.ts`)
    const reply = async (): Promise<string> => {
      const thread = await resolveThread(r.d, yes);
      return await controlSource(r.d, r.d.config.repos[0]!, yes, thread).then((step) => step.result, () => "retry");
    };
    assert.equal(await reply(), "retry", fails);
    const record = reloaded(r);
    assert.deepEqual([record.state, record.on, record.plan?.stage, record.confirm?.decided, r.d.store.list().length], ["waiting", "confirm", "approval", "yes", 0], fails);
    host.changes = changes;
    runtime.prompt = prompt;
    if (fails === "session") rmSync(join(r.dir, "agents"), { recursive: true, force: true });
    if (fails === "session") rmSync(join(r.dir, "repos"), { recursive: true, force: true });
    assert.equal(await reply(), "done", fails);
    assert.equal(record.confirm, undefined);
    assert.equal(readDecisions(r.d, AT).length, 1);
    if (spent > 9) {
      waitsFor(r, record);
      assert.deepEqual(record.steers?.map((steer) => steer.text), ["use SQLite after all"]);
    } else {
      assert.deepEqual([record.state, record.plan?.stage, r.prompts.length], ["working", "planning", 1]);
      assert.match(r.prompts[0]!, /use SQLite after all/);
    }
  }
  // refused for good (the draft closed), it is said once and the plan waits for approval again
  const closed = await confirms(t, "approval", "waiting");
  close(closed);
  await closed.say(142, "yes");
  assert.ok(closed.replies().at(-1)?.includes(NO_DRAFT), closed.replies().at(-1) ?? "");
  assert.deepEqual([closed.record.state, closed.record.on, closed.record.confirm], ["waiting", "approval", undefined]);
});

test("a yes on a task in review whose host call fails keeps the change until its correction starts with it, once", async (t) => {
  const r = await confirms(t, "phases", "review");
  delete r.record.plan;
  r.record.budget!.spent_usd = 3;
  const { host } = r.d;
  const { changes } = host;
  host.changes = async () => { throw new HostError("transient", "no answer"); };
  const yes = incomingOf(item("o/a", 1, 141, "yes", { at: new Date(NOW).toISOString() }))!;
  const reply = async (): Promise<string> => {
    const thread = await resolveThread(r.d, yes);
    return await controlSource(r.d, r.d.config.repos[0]!, yes, thread).then((step) => step.result, () => "retry");
  };
  assert.equal(await reply(), "retry");
  const record = reloaded(r);
  assert.deepEqual([record.state, record.on, record.confirm?.decided, r.d.store.list().length], ["waiting", "confirm", "yes", 0]);
  host.changes = changes;
  assert.equal(await reply(), "done");
  assert.deepEqual([record.state, record.confirm, r.prompts.length], ["working", undefined, 1]);
  assert.equal(readDecisions(r.d, AT).length, 1);
  assert.match(r.prompts[0]!, /use SQLite after all/);
});

test("a go written before the plan, or before the phase's work, that it would approve is refused; one written after it goes on", async (t) => {
  for (const [stage, what] of [["approval", "plan"], ["phases", "last phase's work"]] as const) {
    const r = await planned(t, "waiting", stage, 3);
    if (stage === "approval") delete r.record.plan!.approved;
    Object.assign(r.record, { on: "approval", since: new Date(NOW + 60_000).toISOString() });
    await r.say(150, "go");
    assert.deepEqual([r.record.state, r.record.plan?.stage, r.prompts.length], ["waiting", stage, 0], stage);
    assert.ok((r.replies().at(-1) ?? "").includes(`The ${what} is newer than this comment. Read it, then comment \`/abox go\``), stage);
    r.record.since = new Date(NOW).toISOString();
    await r.say(151, "go");
    assert.deepEqual([r.record.state, r.prompts.length], ["working", 1], stage);
  }
});
