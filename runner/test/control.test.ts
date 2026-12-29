/**
 * The control API: what a source's `/abox TEXT` means in each state (the grammar's verb, else the task table's), each
 * verb's answer from a source and from a request (accepted, queued with its position and reason, refused and why), and
 * the `control` ledger line. On the contracts' fakes alone (test/fake-ports.ts).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { control, controlBox, verbOf } from "../src/daemon/control.js";
import { queueFromMention } from "../src/daemon/control-start.js";
import { queuedIncoming } from "../src/daemon/queue.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { drainInterpreted } from "../src/daemon/interpret.js";
import { pauseOn } from "../src/daemon/control-pause.js";
import { block } from "../src/daemon/outcome.js";
import { carrySpend } from "../src/daemon/budgetwait.js";
import { openRound, readDecisions } from "../src/daemon/decisions.js";
import { listHandoffs, storeHandoff } from "../src/daemon/handoffs.js";
import { takeQueuedPause } from "../src/daemon/pause.js";
import { startPending } from "../src/daemon/control-source.js";
import { startup } from "../src/daemon/recovery.js";
import { noteChange, resolveThread } from "../src/daemon/threads.js";
import { QUEUE_REASONS } from "../src/route.js";
import { StateStore, type ActiveRun, type ThreadRecord } from "../src/state.js";
import { HostError } from "../src/contracts.js";
import { WorkspaceError } from "../src/workspace.js";
import { TASK_TABLE, type TaskState, type WaitOn } from "../src/task.js";
import { item, ports, type Ports, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });

function rig(t: { after: (fn: () => void) => void }): { d: Deps; io: Ports; ledger: Array<Record<string, unknown>>; prompts: string[] } {
  const dir = mkdtempSync(join(tmpdir(), "abox-control-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pushable = { push: { ok: true }, change: { ok: true } };
  const io = ports({ host: { access: { "o/a": pushable, "o/b": pushable } } });
  const ledger: Array<Record<string, unknown>> = [];
  const prompts: string[] = [];
  let sessions = 0;
  const config = {
    repos: [REPO("o/a"), REPO("o/b")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1 },
    mentions: { prefix: "/abox" },
    people: [{ name: "Alice", ids: ["fake:alice"] }],
    model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const git = { forRepo: () => git, run: async () => "0".repeat(40), tryRun: async () => ({ code: 1, stdout: "", stderr: "" }), fetch: async () => {} };
  const external = testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...io,
    git,
    workspace: { prepare: async () => ({}), release: async () => ({}) },
    runtime: {
      create: async () => sessionAt(`ses_${++sessions}`, { created: 1, updated: 2 }),
      prompt: async ({ text }: { text: string }) => (prompts.push(text), {}),
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
    },
    ledger: {
      appendEvent: (event: Record<string, unknown>) => ledger.push(event),
      newRunID: () => `20261122T120000000Z-${ledger.length}`,
      runKeys: () => null,
    },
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
  return { d: makeDeps(external), io, ledger, prompts };
}

function open(io: Ports, n: number): void {
  io.events.threads.set(`o/a#${n}`, { title: "Add a flag", body: "Please", url: `https://example.invalid/${n}`, author: "alice", labels: [], comments: [], open: true, number: n });
}

function running(d: Deps, n: number, phase: ActiveRun["phase"] = "building"): ActiveRun {
  const run = {
    run_id: `20261122T110000000Z-oa${n}`, source: "fake", thread: `o/a#${n}`, repo: "o/a", number: n, title: "t", phase,
    session_id: "ses_run", branch: `agent/issue-${n}`, base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0,
  } as ActiveRun;
  d.store.save(run);
  return run;
}

/** A thread's record in `state`, as the core holds it. */
function holds(d: Deps, n: number, state: TaskState): void {
  d.state.data.threads[`fake:o/a#${n}`] = { state, rounds: 1, repo: "o/a" };
}

/** One command said on o/a#N, the pass run; the `control` lines written. */
async function say(d: Deps, io: Ports, n: number, id: number, text: string): Promise<Array<Record<string, unknown>>> {
  io.events.push(item("o/a", n, id, text));
  await discoverMentions(d, d.config.repos);
  // an `/abox TEXT` on an engaged task is read by the interpreter: its result applied, as a `--once` tick does
  await drainInterpreted(d);
  return [];
}

const lines = (ledger: Array<Record<string, unknown>>) =>
  ledger.filter((event) => event.stage === "control").map((event) => [event.verb, event.via, event.answer, event.why]);

const replies = (io: Ports): string[] => io.events.replies.map((reply) => reply.text);

test("a plain message's verb is the table's: start, steer, answer or retry; the grammar's verb comes first", () => {
  const want: Record<TaskState, string> = {
    idle: "start",
    queued: "steer",
    working: "steer",
    waiting: "answer",
    paused: "start",
    review: "steer",
    blocked: "retry",
    cancelled: "start",
    done: "start",
  };
  for (const state of Object.keys(TASK_TABLE) as TaskState[]) {
    assert.equal(verbOf(null, state), want[state], `a message on ${state}`);
    for (const verb of ["stop", "retry", "status", "help"] as const) assert.equal(verbOf(verb, state), verb, `${verb} on ${state}`);
  }
});

test("from a source: a message on idle, cancelled or done starts a task; the answer is accepted, one control line", async (t) => {
  for (const state of ["idle", "cancelled", "done"] as const) {
    const { d, io, ledger } = rig(t);
    open(io, 1);
    if (state !== "idle") holds(d, 1, state);
    await say(d, io, 1, 11, "add the flag");
    assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working", state);
    assert.deepEqual(lines(ledger), [["start", "source", "accepted", "abox started on this task."]], state);
    assert.equal(ledger.find((event) => event.stage === "control")?.person, "alice");
  }
});

test("from a source: a plain message on blocked retries with its text, as today; /abox retry does the same", async (t) => {
  for (const text of ["use the other API", "retry use the other API"]) {
    const { d, io, ledger } = rig(t);
    open(io, 1);
    holds(d, 1, "blocked");
    await say(d, io, 1, 11, text);
    assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working", text);
    assert.equal(d.store.forThread("fake", "o/a#1")?.trigger?.message, "use the other API", `${text}: the message goes with the retry`);
    assert.deepEqual(lines(ledger), [["retry", "source", "accepted", "abox is running the task again."]], text);
  }
});

test("from a source: /abox retry with nothing to retry, or with a run in flight, is refused and says why", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  await say(d, io, 1, 11, "retry");
  assert.match(replies(io)[0] ?? "", /Nothing here is blocked or stopped, so there is nothing to retry\. Comment `\/abox` with a request to start a task\./);
  assert.equal(d.store.forThread("fake", "o/a#1"), null, "nothing started");
  running(d, 1);
  await say(d, io, 1, 12, "retry");
  assert.match(replies(io)[1] ?? "", /A run is working on this thread now, so there is nothing to retry\. Use `\/abox stop` to stop it\./);
  assert.deepEqual(lines(ledger).map(([verb, , answer]) => [verb, answer]), [["retry", "refused"], ["retry", "refused"]]);
});

test("from a source: /abox go is refused with its words until a round waits; a box's go off approval is refused", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  const refusal = "Nothing here waits for answers. `/abox go` accepts the recommended answers to abox's questions.";
  await say(d, io, 1, 11, "go");
  holds(d, 1, "waiting");
  await say(d, io, 1, 12, "go");
  running(d, 1);
  await say(d, io, 1, 13, "go");
  assert.deepEqual(replies(io).map((reply) => reply.includes(refusal)), [true, true, true]);
  assert.deepEqual(lines(ledger).map(([verb, via, answer, why]) => [verb, via, answer, why]), Array(3).fill(["go", "source", "refused", refusal]));
  const boxed = await controlBox(d, { verb: "go", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" } });
  // the box's go approves, else takes a round's recommendations: here neither waits
  assert.deepEqual([boxed?.answer, boxed?.why], ["refused", "Nothing here waits for approval or answers."]);
});

test("the box's go on a lead's round takes every recommendation and resumes the task", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  holds(d, 1, "waiting");
  const at = { source: "fake", thread: "o/a#1" };
  openRound(d, at, "lead", [{ topic: "Database", question: "Postgres or SQLite?", recommended: "SQLite" }, { topic: "Port", question: "Which port?", recommended: "8080" }], []);
  const out = await controlBox(d, { verb: "go", task: at, by: { via: "web" } });
  assert.deepEqual([out?.answer, out?.why], ["accepted", "abox took the recommended answers and goes on with the task."]);
  assert.deepEqual(readDecisions(d, at).map((entry) => [entry.answer, entry.how, entry.person]), [["SQLite", "go", "admin"], ["8080", "go", "admin"]]);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.round?.owed, undefined, "the resume began");
  assert.deepEqual(lines(ledger).map(([verb, via, answer]) => [verb, via, answer]), [["go", "web", "accepted"]]);
});

test("from a source: plan starts a task in plan mode on an idle, cancelled or done thread; elsewhere it is refused", async (t) => {
  for (const state of ["idle", "cancelled", "done"] as const) {
    const { d, io, ledger } = rig(t);
    open(io, 1);
    if (state !== "idle") holds(d, 1, state);
    await say(d, io, 1, 11, "plan add a settings loader");
    assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working", state);
    assert.equal(d.state.data.threads["fake:o/a#1"]?.plan?.stage, "planning", state);
    assert.deepEqual(lines(ledger), [["plan", "source", "accepted", "abox started planning this task."]], state);
  }
  const { d, io, ledger } = rig(t);
  open(io, 1);
  holds(d, 1, "blocked");
  await say(d, io, 1, 11, "plan");
  holds(d, 1, "working");
  running(d, 1);
  await say(d, io, 1, 12, "plan");
  assert.deepEqual(lines(ledger).map(([verb, , answer, why]) => [verb, answer, why]), [
    ["plan", "refused", "It is blocked. `/abox retry` runs it again, and `/abox stop` ends it."],
    ["plan", "refused", "A task is working here. `/abox stop` ends it, and then `/abox plan` plans a new one."],
  ]);
});

test("from a source: go's options apply only on a plan waiting for approval", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  const elsewhere = "`budget=` and `gates=` apply when a plan waits for approval.";
  await say(d, io, 1, 13, "go budget=5 gates=phase");
  await say(d, io, 1, 14, "go budget=900");
  await say(d, io, 1, 15, "go gates=step");
  holds(d, 1, "waiting");
  // a plan waiting for approval: an invalid one is refused, with why
  d.state.data.threads["fake:o/a#1"]!.on = "approval";
  d.state.data.threads["fake:o/a#1"]!.plan = { stage: "approval", dir: "plans/1-a", invalid: "No README.md." };
  await say(d, io, 1, 16, "go budget=5");
  await say(d, io, 1, 17, "go");
  assert.deepEqual(lines(ledger).map(([verb, via, answer, why]) => [verb, via, answer, why]), [
    ["go", "source", "refused", elsewhere],
    ["go", "source", "refused", "`budget=` takes N, whole dollars from 1 to 500."],
    ["go", "source", "refused", "`gates=` takes `phase`."],
    ["go", "source", "refused", "The plan is not valid: no README.md. Reply to change it first."],
    ["go", "source", "refused", "The plan is not valid: no README.md. Reply to change it first."],
  ]);
  assert.equal(replies(io).length, 5);
  assert.equal(d.store.list().length, 0, "nothing started");
});

test("a stranger's go on a plan waiting for approval never reaches the approval", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  holds(d, 1, "waiting");
  const record = d.state.data.threads["fake:o/a#1"]!;
  record.on = "approval";
  record.plan = { stage: "approval", dir: "plans/1-a", phases: [{ file: "phase-1-a.md", title: "A", done: 0, total: 1 }] };
  io.events.push(item("o/a", 1, 21, "go budget=5", { person: { id: "Mallory", name: "mallory" } }));
  await discoverMentions(d, d.config.repos);
  await drainInterpreted(d);
  assert.deepEqual(lines(ledger), [], "no control line");
  assert.equal(record.plan.stage, "approval");
  assert.equal(record.plan.approved, undefined);
  assert.equal(record.budget, undefined);
  assert.equal(d.store.list().length, 0, "nothing started");
});

test("from a source: stop with nothing running is refused; with a run it is accepted", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  await say(d, io, 1, 11, "stop");
  assert.match(replies(io)[0] ?? "", /Nothing is running for this thread, so there is nothing to stop\./);
  const run = running(d, 1);
  await say(d, io, 1, 12, "stop");
  assert.equal(d.store.get(run.run_id), null, "stopped");
  assert.deepEqual(lines(ledger).map(([verb, , answer, why]) => [verb, answer, why]), [
    ["stop", "refused", "Nothing is running for this thread, so there is nothing to stop."],
    ["stop", "accepted", "The run was stopped."],
  ]);
});

test("from a source: a start while the repository is busy is queued with its position and reason; stop takes it back", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  open(io, 2);
  running(d, 2);
  await say(d, io, 1, 11, "add the flag");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "queued");
  assert.equal(d.state.data.mentions.pending.length, 1);
  // a second message steers the queued start: kept for its first session, settled at once, the entry as it was
  await say(d, io, 1, 12, "and a test");
  assert.equal(d.state.data.mentions.pending[0]?.message, "add the flag");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((steer) => steer.text), ["and a test"]);
  await say(d, io, 1, 13, "stop");
  assert.equal(d.state.data.mentions.pending.length, 0);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "idle", "back to the state it left");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.steers, undefined, "the task's end drops its steers");
  const why = `Queued: ${QUEUE_REASONS.repo}.`;
  assert.deepEqual(lines(ledger).map(([verb, , answer, said]) => [verb, answer, said]), [
    ["start", "queued", why],
    ["steer", "queued", "The message is queued. The agent reads it after this step."],
    ["stop", "accepted", "Removed from the queue; nothing will start for this thread."],
  ]);
  assert.deepEqual(ledger.filter((event) => event.stage === "control").slice(0, 1).map((event) => event.why), [why]);
});

test("from a source: status is accepted on any state; a closed issue is reopened for a command, a verb refused", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  await say(d, io, 1, 11, "status");
  io.events.threads.set("o/a#1", { ...io.events.threads.get("o/a#1")!, open: false });
  await say(d, io, 1, 12, "add it");
  assert.deepEqual(io.events.calls.filter((c) => c.op === "reopen").map((c) => c.arg), [{ thread: "o/a#1" }]);
  assert.equal(io.events.threads.get("o/a#1")?.open, true);
  assert.deepEqual(lines(ledger).map(([verb, , answer]) => [verb, answer]), [["status", "accepted"], ["start", "accepted"]]);
  open(io, 2);
  io.events.threads.set("o/a#2", { ...io.events.threads.get("o/a#2")!, open: false });
  await say(d, io, 2, 13, "retry");
  assert.match(replies(io).at(-1) ?? "", /This is closed \(or its (pull request|change) was merged\), so nothing will happen\./);
  assert.equal(io.events.calls.filter((c) => c.op === "reopen").length, 1, "a verb never reopens");
});

test("from a request: stop and retry answer through the API, with a control line naming the via", async (t) => {
  const { d, ledger } = rig(t);
  const run = running(d, 1);
  const stopped = await control(d, { verb: "stop", task: { run: run.run_id }, by: { via: "cli" } });
  assert.deepEqual([stopped.answer, stopped.why, stopped.task.thread], ["accepted", "The run was stopped.", "o/a#1"]);
  const again = await control(d, { verb: "stop", task: { run: run.run_id }, by: { via: "web" } });
  assert.deepEqual([again.answer, again.why], ["refused", "Nothing is running or waiting for this task."]);
  const retry = await controlBox(d, { verb: "retry", task: { run: "20261122T000000000Z-gone" }, by: { via: "cli" } });
  assert.deepEqual([retry?.answer, retry?.why], ["refused", "The run is not in the ledger, so there is nothing to retry."]);
  assert.deepEqual(lines(ledger), [
    ["stop", "cli", "accepted", "The run was stopped."],
    ["stop", "web", "refused", "Nothing is running or waiting for this task."],
    ["retry", "cli", "refused", "The run is not in the ledger, so there is nothing to retry."],
  ]);
  assert.equal(ledger.find((event) => event.stage === "control")?.run_id, run.run_id, "the run's id when there is one");
});

test("from a request: a pause with no lead to ask waits for the step's end; a resume of a working task is refused", async (t) => {
  const { d, ledger } = rig(t);
  const run = running(d, 1);
  const paused = await controlBox(d, { verb: "pause", task: { run: run.run_id }, by: { via: "cli" } });
  const resumed = await controlBox(d, { verb: "resume", task: { source: "fake", thread: "o/a#1" }, by: { via: "web" }, text: "go on", options: { budget: 10 } });
  assert.deepEqual([paused?.answer, paused?.why, paused?.task.thread], ["queued", "The task pauses after this step.", "o/a#1"]);
  const working = "It is not paused: it is working. Comment `/abox` with a message for the agent, or `/abox pause` to pause it.";
  assert.deepEqual([resumed?.answer, resumed?.why], ["refused", working]);
  assert.deepEqual(lines(ledger), [["pause", "cli", "queued", "The task pauses after this step."], ["resume", "web", "refused", working]]);
});

test("a resume of a paused task: a new run from the kept branch, no triage, the handoff and the direction in its first prompt", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  open(io, 1);
  holds(d, 1, "paused");
  storeHandoff(d, { source: "fake", thread: "o/a#1" }, { session: 1, at: "2026-11-22T11:00:00.000Z", run: "r0", reason: "pause", fields: { goal: "Add the parser.", done: [], next: ["its tests"] } }, []);
  const resumed = await controlBox(d, { verb: "resume", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, text: "add a fixture too" });
  assert.deepEqual([resumed?.answer, resumed?.why], ["accepted", "abox resumed the task."]);
  const run = d.store.forThread("fake", "o/a#1");
  assert.equal(run?.phase, "building");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working");
  assert.equal(ledger.some((event) => event.stage === "triage_started"), false, "no triage");
  assert.equal(ledger.find((event) => event.stage === "build_started")?.resumed, true);
  const first = prompts.at(-1) ?? "";
  assert.match(first, /^\[abox · task o\/a#1 · session 1 of /, "the rig sets no session limit");
  assert.ok(first.indexOf("A new direction from an admin. It replaces the handoff's next steps where they differ:\n\nadd a fixture too") > 0);
  assert.ok(first.indexOf("## A new direction") < first.indexOf("Add the parser."), "the direction above the handoff");
  assert.deepEqual(lines(ledger).at(-1), ["resume", "cli", "accepted", "abox resumed the task."]);
});

test("from a request: a steer reaches the run's session as the admin's, or waits for its next session; none is refused", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  const building = running(d, 1);
  const sent = await controlBox(d, { verb: "steer", task: { run: building.run_id }, by: { via: "cli" }, text: "use the other API" });
  assert.deepEqual([sent?.answer, sent?.why, sent?.applied], ["queued", "The message was sent to the run. The agent reads it after this step.", "after-step"]);
  assert.match(prompts.at(-1) ?? "", /- the admin, on the box, at .*: "use the other API"/);
  assert.doesNotMatch(io.events.replies.map((reply) => reply.text).join("\n"), /queued for after this step|A message from/, "a steer posts no note");
  running(d, 2, "triaging");
  const kept = await controlBox(d, { verb: "steer", task: { source: "fake", thread: "o/a#2" }, by: { via: "web" }, text: "and a test" });
  assert.deepEqual([kept?.answer, kept?.applied, kept?.task.key], ["queued", "after-step", "fake:o/a#2"]);
  assert.deepEqual(d.state.data.threads["fake:o/a#2"]?.steers?.map((steer) => [steer.by, steer.text, steer.via]), [["admin", "and a test", "web"]]);
  holds(d, 3, "blocked");
  const none = await controlBox(d, { verb: "steer", task: { source: "fake", thread: "o/a#3" }, by: { via: "cli" }, text: "again" });
  assert.deepEqual([none?.answer, none?.why], ["refused", "Nothing is running or queued for this task, so there is nothing to steer. Retry it with the message instead."]);
  assert.deepEqual(lines(ledger).map(([verb, via, answer]) => [verb, via, answer]), [["steer", "cli", "queued"], ["steer", "web", "queued"], ["steer", "cli", "refused"]]);
});

test("from a request: a retry's text is its direction, as a source's /abox retry TEXT", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  holds(d, 1, "blocked");
  const retry = await controlBox(d, { verb: "retry", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, text: "use the other API" });
  assert.deepEqual([retry?.answer, retry?.why], ["accepted", "abox is running the task again."]);
  const trigger = d.store.forThread("fake", "o/a#1")?.trigger;
  assert.deepEqual([trigger?.kind, trigger?.message], ["admin", "use the other API"]);
});

test("a paused correction resumes as a correction of its change: no new change, its first prompt from the handoff", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  open(io, 1);
  holds(d, 1, "paused");
  const at = { source: "fake", thread: "o/a#1", repo: "o/a" };
  const change = await io.host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "t", body: "" });
  noteChange(d, at, change.id, "agent/issue-1");
  storeHandoff(d, at, { session: 2, at: "2026-11-22T11:00:00.000Z", run: "r1", reason: "pause", fields: { goal: "Fix the review.", done: [], next: ["the rename"] } }, []);
  const resumed = await controlBox(d, { verb: "resume", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, text: "keep the old name" });
  assert.deepEqual([resumed?.answer, resumed?.why], ["accepted", "abox resumed the task."]);
  const run = d.store.forThread("fake", "o/a#1");
  assert.deepEqual([run?.phase, run?.correction, run?.change, run?.branch], ["correcting", true, change.id, "agent/issue-1"], "a correction of the open change: its delivery updates it");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working");
  assert.equal(ledger.some((event) => event.stage === "triage_started" || event.stage === "build_started"), false);
  const started = ledger.find((event) => event.stage === "correction_started");
  assert.deepEqual([started?.resumed, started?.change], [true, change.id]);
  const first = prompts.at(-1) ?? "";
  assert.match(first, /^\[abox · task o\/a#1 · session 1 of /, "the handoff prompt, not the correction prompt");
  assert.ok(first.includes("keep the old name") && first.includes("Fix the review."));
  assert.equal((await io.host.changes({ slug: "o/a" })).changes.length, 1, "no second change");
});

test("a pause queued during delivery that cannot apply says so once on the thread, naming who asked", async (t) => {
  const { d, io } = rig(t);
  const at = { source: "fake", thread: "o/a#1" };
  const run = running(d, 1, "delivering");
  assert.equal((await pauseOn(d, at, "working", "alice")).answer, "queued");
  const asked = d.store.get(run.run_id)!;
  d.store.clear(run.run_id);
  holds(d, 1, "review");
  await takeQueuedPause(d, asked);
  await takeQueuedPause(d, asked);
  const said = (thread: string) => io.events.replies.filter((reply) => reply.thread === thread).map((reply) => reply.text);
  // the source's mention goes at the start of the text (trigger@1)
  assert.deepEqual(said("o/a#1"), ["@alice The task is in review now, so it did not pause.\n\n<sub>abox · reply</sub>"], "once");

  const second = running(d, 2, "delivering");
  await pauseOn(d, { source: "fake", thread: "o/a#2" }, "working", "admin");
  const admin = d.store.get(second.run_id)!;
  d.store.clear(second.run_id);
  holds(d, 2, "blocked");
  await takeQueuedPause(d, admin);
  assert.deepEqual(said("o/a#2"), ["An admin asked to pause this task. The task is blocked now, so it did not pause.\n\n<sub>abox · reply</sub>"]);
});

test("a queued pause leaves a budget or a confirmation wait alone and says why; a wait for answers pauses", async (t) => {
  const { d, io } = rig(t);
  const said = (thread: string) => io.events.replies.filter((reply) => reply.thread === thread).map((reply) => reply.text);
  /** A step that asked a pause ends the run with the task waiting on `on`. */
  const endsWaiting = async (n: number, on: WaitOn, by: string): Promise<void> => {
    const run = running(d, n);
    assert.equal((await pauseOn(d, { source: "fake", thread: `o/a#${n}` }, "working", by)).answer, "queued");
    const asked = d.store.get(run.run_id)!;
    d.store.clear(run.run_id);
    holds(d, n, "waiting");
    const record = d.state.data.threads[`fake:o/a#${n}`]!;
    record.on = on;
    if (on === "budget") record.budget = { limit_usd: 2, spent_usd: 2.04, hit: "run" };
    await takeQueuedPause(d, asked);
    await takeQueuedPause(d, asked);
  };
  await endsWaiting(1, "budget", "alice");
  assert.deepEqual([d.state.data.threads["fake:o/a#1"]?.state, d.state.data.threads["fake:o/a#1"]?.budget?.hit], ["waiting", "run"], "the budget wait kept");
  assert.deepEqual(said("o/a#1"), ["@alice The task did not pause. It waits for budget. `/abox resume budget=+10` continues it, and `/abox stop` ends it.\n\n<sub>abox · reply</sub>"], "once");
  await endsWaiting(2, "confirm", "admin");
  assert.deepEqual([d.state.data.threads["fake:o/a#2"]?.state, d.state.data.threads["fake:o/a#2"]?.on], ["waiting", "confirm"], "the confirmation kept");
  assert.deepEqual(said("o/a#2"), ["An admin asked to pause this task. The task did not pause. It waits for a yes or a no to a change to its decisions. Reply yes or no, or `/abox stop` to end it.\n\n<sub>abox · reply</sub>"]);
  await endsWaiting(3, "answers", "alice");
  assert.equal(d.state.data.threads["fake:o/a#3"]?.state, "paused", "a wait for answers pauses");
});

/** A paused task with kept work and a handoff, as a pause leaves it. */
function pausedWithWork(d: Deps, n: number): void {
  holds(d, n, "paused");
  const record = d.state.data.threads[`fake:o/a#${n}`]!;
  record.paused = { by: "alice", at: "2026-11-22T11:30:00.000Z", reason: "person" };
  record.kept = [{ repo: "o/a", branch: `agent/issue-${n}`, base: "main" }];
  storeHandoff(d, { source: "fake", thread: `o/a#${n}` }, { session: 1, at: "2026-11-22T11:30:00.000Z", run: "r1", reason: "pause", fields: { goal: "Add it.", done: [], next: ["the test"] } }, []);
}

test("a resume that cannot read the repo host: the error's text goes to the box's log, not to the thread", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  pausedWithWork(d, 1);
  const logs: Array<Record<string, unknown>> = [];
  Object.assign(d, { log: (event: Record<string, unknown>) => logs.push(event) });
  d.host.changes = async () => { throw new HostError("refused", "403 for acme/private at /home/abox/x"); };
  await say(d, io, 1, 11, "resume");
  const reply = io.events.replies.at(-1)?.text ?? "";
  assert.match(reply, /The repo host could not be read\. The box's log has the details\./);
  assert.doesNotMatch(reply, /acme/);
  assert.ok(logs.some((event) => String(event.error).includes("acme/private")));
});

test("from a source: /abox stop on a paused task cancels it; the kept work and the handoff stay", async (t) => {
  const { d, io, ledger } = rig(t);
  open(io, 1);
  pausedWithWork(d, 1);
  await say(d, io, 1, 11, "stop");
  const record = d.state.data.threads["fake:o/a#1"];
  assert.equal(record?.state, "cancelled");
  assert.deepEqual(record?.kept, [{ repo: "o/a", branch: "agent/issue-1", base: "main" }], "the work kept for a retry");
  assert.equal(record?.paused, undefined);
  assert.equal(listHandoffs(d, { source: "fake", thread: "o/a#1" }).length, 1, "the handoff kept");
  assert.deepEqual(io.events.statuses.at(-1), { thread: "o/a#1", state: "cancelled", from: "paused" });
  assert.deepEqual(lines(ledger), [["stop", "source", "accepted", "The task was stopped."]]);
});

test("the box's stop with no run: a queued start taken back; waiting, paused, review, blocked cancelled; the rest refused", async (t) => {
  const stopOf = (d: Deps, n: number) => controlBox(d, { verb: "stop", task: { source: "fake", thread: `o/a#${n}` }, by: { via: "web" } });
  const { d, io, ledger } = rig(t);
  open(io, 1);
  holds(d, 1, "queued");
  d.state.data.threads["fake:o/a#1"]!.queued_from = "idle";
  d.state.data.mentions.pending.push({ source: "fake", thread: "o/a#1", repo: "o/a", item: "1", author: "alice", message: "go", item_thread: "o/a#1", queued_at: "2026-11-22T11:00:00.000Z" } as never);
  const queued = await stopOf(d, 1);
  assert.deepEqual([queued?.answer, queued?.why], ["accepted", "Removed from the queue; nothing will start for this thread."]);
  assert.deepEqual([d.state.data.mentions.pending.length, d.state.data.threads["fake:o/a#1"]?.state ?? "idle"], [0, "idle"]);
  // the queued stop's reply: the note in one line, no mention (an admin's)
  assert.match(io.events.replies.at(-1)?.text ?? "", /^Removed from the queue; nothing will start for this thread\.\n\n<sub>abox · reply/);
  const cases: Array<[TaskState, WaitOn | undefined, string]> = [
    ["waiting", "answers", "abox stopped waiting for answers."],
    ["waiting", "budget", "The task was stopped."],
    ["waiting", "confirm", "The task was stopped."],
    ["waiting", "approval", "The task was stopped."],
    ["paused", undefined, "The task was stopped."],
    ["review", undefined, "The task was stopped."],
    ["blocked", undefined, "The task was stopped."],
  ];
  let n = 2;
  for (const [state, on, why] of cases) {
    open(io, n);
    if (state === "paused") pausedWithWork(d, n);
    else holds(d, n, state);
    if (on !== undefined) d.state.data.threads[`fake:o/a#${n}`]!.on = on;
    const answer = await stopOf(d, n);
    assert.deepEqual([answer?.answer, answer?.why, answer?.task.state], ["accepted", why, "cancelled"], `${state} ${on ?? ""}`);
    assert.equal(d.state.data.threads[`fake:o/a#${n}`]?.stopped_by, undefined, "an admin stopped it");
    if (state === "paused") assert.equal(d.state.data.threads[`fake:o/a#${n}`]?.kept?.length, 1, "the paused task's work kept");
    n++;
  }
  for (const state of ["idle", "done", "cancelled"] as const) {
    holds(d, n, state);
    const answer = await stopOf(d, n);
    assert.deepEqual([answer?.answer, answer?.why], ["refused", "Nothing is running or waiting for this task."], state);
    assert.equal(d.state.data.threads[`fake:o/a#${n}`]?.state, state, state);
    n++;
  }
  assert.equal(lines(ledger).length, 1 + cases.length + 3, "one control line each");
});

test("the box's retry: refused on paused, waiting and review with the verb that applies; blocked and cancelled retried from their state", async (t) => {
  const retryOf = (d: Deps, n: number) => controlBox(d, { verb: "retry", task: { source: "fake", thread: `o/a#${n}` }, by: { via: "cli" } });
  const { d, io } = rig(t);
  const refused: Array<[TaskState, string]> = [
    ["paused", "It is paused. `/abox resume` continues it, and `/abox stop` ends it."],
    ["waiting", "It waits for answers. Reply to answer, or `/abox go` to take the recommended answers."],
    ["review", "It is in review. A comment starts a correction, and `/abox stop` ends the task."],
    ["idle", "Nothing here is blocked or stopped, so there is nothing to retry. Comment `/abox` with a request to start a task."],
  ];
  let n = 1;
  for (const [state, why] of refused) {
    open(io, n);
    if (state === "paused") pausedWithWork(d, n);
    else holds(d, n, state);
    const answer = await retryOf(d, n);
    assert.deepEqual([answer?.answer, answer?.why], ["refused", why], state);
    assert.equal(d.state.data.threads[`fake:o/a#${n}`]?.state, state, `${state}: unchanged`);
    assert.equal(d.store.forThread("fake", `o/a#${n}`), null, `${state}: nothing started`);
    n++;
  }
  for (const state of ["blocked", "cancelled"] as const) {
    const { d: box, io: events } = rig(t);
    open(events, 1);
    holds(box, 1, state);
    const answer = await retryOf(box, 1);
    assert.deepEqual([answer?.answer, answer?.why], ["accepted", "abox is running the task again."], state);
    assert.deepEqual(events.events.statuses.at(-1), { thread: "o/a#1", state: "working", from: state, run_id: box.store.forThread("fake", "o/a#1")?.run_id }, state);
  }
});

/** A task on o/a#1 with abox's draft open and a plan in `stage`, stopped or blocked. */
async function stoppedPlan(t: Parameters<typeof rig>[0], state: TaskState, stage: "planning" | "approval" | "phases") {
  const r = rig(t);
  open(r.io, 1);
  holds(r.d, 1, state);
  const at = { source: "fake", thread: "o/a#1", repo: "o/a" };
  const change = await r.io.host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "t", body: "" });
  noteChange(r.d, at, change.id, "agent/issue-1");
  const record = r.d.state.data.threads["fake:o/a#1"]!;
  const phases = ["a", "b"].map((name, i) => ({ file: `phase-${i + 1}-${name}.md`, title: name, done: 0, total: 1 }));
  record.plan = { stage, dir: "plans/1-a", change: change.id, phase: 2, phases, approved: { by: "fake:alice", at: "2026-11-22T10:00:00.000Z", budget: 9 } };
  record.budget = { limit_usd: 9, spent_usd: 3 };
  const retry = (text?: string) => controlBox(r.d, { verb: "retry", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, ...(text !== undefined ? { text } : {}) });
  return { ...r, record, retry };
}

test("a retry of a stopped phase runs the phase the record names, from its prompt, with the kept work and the retry's text", async (t) => {
  const { d, ledger, prompts, record, retry } = await stoppedPlan(t, "cancelled", "phases");
  record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
  const answer = await retry("use the other API");
  assert.deepEqual([answer?.answer, answer?.why], ["accepted", "abox is running phase 2 again."]);
  const prompt = prompts.at(-1) ?? "";
  assert.match(prompt, /^You are building one phase of a plan/);
  assert.match(prompt, /Phase 2, `plans\/1-a\/phase-2-b\.md`/);
  assert.match(prompt, /This run continues a stopped run's work\./);
  assert.match(prompt, /## A new direction\n\n[\s\S]*use the other API/);
  assert.equal(ledger.find((event) => event.stage === "correction_started")?.plan_phase, 2);
  assert.deepEqual([record.state, record.plan?.stage, d.store.forThread("fake", "o/a#1")?.correction], ["working", "phases", true]);
});

test("a phase's retry with no text and no kept work says neither", async (t) => {
  const { prompts, retry } = await stoppedPlan(t, "blocked", "phases");
  assert.equal((await retry())?.answer, "accepted");
  assert.match(prompts.at(-1) ?? "", /^You are building one phase of a plan/);
  assert.doesNotMatch(prompts.at(-1) ?? "", /A new direction|continues a stopped run/);
});

test("a retry of a plan that waited for approval waits again with no run; with a text, the text revises the plan", async (t) => {
  for (const state of ["cancelled", "blocked"] as const) {
    const { d, io, prompts, record, retry } = await stoppedPlan(t, state, "approval");
    const waits = await retry("  ");
    assert.deepEqual([waits?.answer, waits?.why, waits?.task.state], ["accepted", "The plan waits for approval again.", "waiting"], state);
    assert.deepEqual([record.on, record.plan?.stage, d.store.forThread("fake", "o/a#1"), prompts.length], ["approval", "approval", null, 0]);
    assert.deepEqual(record.budget, { limit_usd: 9, spent_usd: 3 }, "the approved budget stays");
    assert.match(replies(io).at(-1) ?? "", /^The plan waits for approval again, as an admin asked\. Reply to change it, or `\/abox go` to approve it\./);

    const other = await stoppedPlan(t, state, "approval");
    const revised = await other.retry("split the second phase");
    assert.deepEqual([revised?.answer, revised?.why], ["accepted", "abox started revising the plan."]);
    assert.equal(other.d.store.forThread("fake", "o/a#1")?.phase, "planning");
    assert.match(other.prompts.at(-1) ?? "", /## A new direction\n\n[\s\S]*split the second phase/);
    assert.deepEqual([other.record.state, other.record.plan?.stage, other.record.budget], ["working", "planning", { limit_usd: 9, spent_usd: 3 }]);
  }
});

test("from a source: /abox retry of a stopped plan waits again even on a busy box; its words revise it", async (t) => {
  const { d, io, prompts, record } = await stoppedPlan(t, "cancelled", "approval");
  running(d, 2);
  await say(d, io, 1, 31, "retry");
  assert.deepEqual([record.state, record.on, d.state.data.mentions.pending.length, prompts.length], ["waiting", "approval", 0, 0], "no slot is needed");
  const other = await stoppedPlan(t, "blocked", "approval");
  await say(other.d, other.io, 1, 32, "retry split the second phase");
  assert.deepEqual([other.record.state, other.d.store.forThread("fake", "o/a#1")?.phase], ["working", "planning"]);
  assert.match(other.prompts.at(-1) ?? "", /split the second phase/);
});

test("a revision by a retry whose start fails leaves the task and the plan as they were", async (t) => {
  const { d, record, retry } = await stoppedPlan(t, "cancelled", "approval");
  Object.assign(d.runtime, { create: async () => { throw new Error("no session"); } });
  assert.equal(await retry("split it"), null, "asked again at the next tick");
  assert.deepEqual([record.state, record.plan?.stage, d.store.forThread("fake", "o/a#1")], ["cancelled", "approval", null]);
});

test("the stop's reply: `/abox` corrects the open change; with none open it starts over; with plan_first a plan's draft takes only a retry", async (t) => {
  const said = async (change: (d: Deps, record: ThreadRecord) => void): Promise<string> => {
    const { d, io, record } = await stoppedPlan(t, "blocked", "phases");
    change(d, record);
    await controlBox(d, { verb: "stop", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" } });
    return (replies(io).at(-1) ?? "").split("\n")[0]!;
  };
  assert.equal(await said(() => {}), "Stopped by an admin. `/abox retry` runs it again, `/abox` starts a correction of it.");
  const over = "Stopped by an admin. `/abox retry` runs it again, `/abox` starts over.";
  assert.equal(await said((_d, record) => delete record.changes), over);
  assert.equal(await said((_d, record) => (record.completed = { state: "closed", change: record.changes![0]!.change!, at: "2026-11-22T10:00:00.000Z" })), over, "a person closed it");
  assert.equal(await said((d) => (d.config.repos[0]!.plan_first = true)), "Stopped by an admin. `/abox retry` runs it again.");
  assert.equal(await said((d, record) => ((d.config.repos[0]!.plan_first = true), (record.plan!.stage = "done"))), "Stopped by an admin. `/abox retry` runs it again, `/abox` starts a correction of it.");
});

/** o/a's one slot taken, `text` said on a stopped o/a#1 with kept work, then the slot freed and the queue's turn taken. */
async function queuedOnStopped(t: Parameters<typeof rig>[0], text: string, meanwhile: (r: ReturnType<typeof rig>) => Promise<void> | void = () => {}) {
  const r = rig(t);
  open(r.io, 1);
  holds(r.d, 1, "cancelled");
  const record = r.d.state.data.threads["fake:o/a#1"]!;
  record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
  const other = running(r.d, 2);
  await say(r.d, r.io, 1, 51, text);
  assert.equal(record.state, "queued", text);
  await meanwhile(r);
  r.d.store.clear(other.run_id);
  await startPending(r.d);
  assert.deepEqual([record.state, r.d.state.data.mentions.pending.length], ["working", 0], text);
  return { ...r, record, run: r.d.store.forThread("fake", "o/a#1") };
}

test("a queued retry of a stopped task is a retry at its turn, on its kept work, with its text and what was added to it", async (t) => {
  const { record, run, ledger, d } = await queuedOnStopped(t, "retry stop", async (r) => {
    // the entry goes through the state file, as over a restart
    const entry = r.d.state.data.mentions.pending[0]!;
    assert.equal(entry.verb, "retry");
    const dir = mkdtempSync(join(tmpdir(), "abox-queued-"));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const store = new StateStore(join(dir, "state.json"));
    store.save(r.d.state.data);
    assert.deepEqual(store.load().mentions.pending, [entry]);
    const incoming = queuedIncoming(entry)!;
    await queueFromMention(r.d, { ...incoming, reserved: null, message: "and test it" }, { ...(await resolveThread(r.d, incoming)) }, { position: 1, reason: "repo" });
    assert.equal(r.d.state.data.mentions.pending[0]?.verb, "retry", "an added message keeps the verb");
  });
  assert.equal(record.kept?.length, 1, "the kept work is not forgotten");
  assert.equal(run?.branch, "agent/issue-1", "on the kept branch");
  assert.equal(run?.trigger?.message, "stop\n\nand test it", "the text is the direction, never a verb");
  assert.deepEqual(lines(ledger).map(([verb, , answer]) => [verb, answer]).at(-1), ["retry", "accepted"]);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "working");
});

test("a queued start or plan of a stopped task starts over", async (t) => {
  for (const text of ["use the other API", "plan use the other API"]) {
    const { record, ledger } = await queuedOnStopped(t, text, (r) => assert.equal(r.d.state.data.mentions.pending[0]?.verb, undefined));
    assert.equal(record.kept, undefined, text);
    assert.equal(record.plan?.stage, text.startsWith("plan") ? "planning" : undefined, text);
    assert.deepEqual(lines(ledger).map(([verb, , answer]) => [verb, answer]).at(-1), ["start", "accepted"], text);
  }
});

test("a retry of a stopped plan revision opens the planning session again on its kept work, never a correction", async (t) => {
  for (const text of ["split the second phase", undefined]) {
    const { d, ledger, prompts, record, retry } = await stoppedPlan(t, "cancelled", "planning");
    record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
    const answer = await retry(text);
    assert.deepEqual([answer?.answer, answer?.why], ["accepted", "abox started revising the plan."]);
    assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "planning");
    assert.equal(ledger.some((event) => event.stage === "correction_started"), false);
    const prompt = prompts.at(-1) ?? "";
    assert.match(prompt, /This run continues a stopped run's work\./);
    assert.equal(/## A new direction\n\n[\s\S]*split the second phase/.test(prompt), text !== undefined);
    assert.deepEqual([record.state, record.plan?.stage, record.budget], ["working", "planning", { limit_usd: 9, spent_usd: 3 }], "a gate's approved budget stays");
  }
  const { d, record, retry } = await stoppedPlan(t, "blocked", "planning");
  record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
  Object.assign(d.runtime, { create: async () => { throw new Error("no session"); } });
  assert.equal(await retry("split it"), null, "asked again at the next tick");
  assert.deepEqual([record.state, record.plan?.stage, record.kept?.length], ["blocked", "planning", 1], "as it was");
});

test("a retry whose start fails shows a blocked task's mark again, its kept work still the task's", async (t) => {
  const { d, io, record, retry } = await stoppedPlan(t, "blocked", "planning");
  record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
  Object.assign(d.runtime, { create: async () => { throw new Error("no session"); } });
  assert.equal(await retry("split it"), null);
  assert.deepEqual(io.events.statuses.at(-1), { thread: "o/a#1", state: "blocked", from: "working" }, "no undo: the start took the block's mark away");
  assert.equal(record.kept?.length, 1);
});

test("an open change of an earlier task is not the plan's draft: a retry of a first plan with no draft plans as with none, any other is refused", async (t) => {
  for (const stage of ["planning", "approval"] as const) {
    const { d, record, retry } = await stoppedPlan(t, "blocked", stage);
    delete record.plan!.change;
    if (stage === "planning") {
      // a change to an approved plan is made on its draft alone
      assert.match((await retry("split it"))?.why ?? "", /^The plan's change is not open/);
      assert.equal(d.store.list().length, 0);
      delete record.plan!.approved;
    }
    const answer = await retry("split it");
    if (stage === "approval") {
      assert.deepEqual([answer?.answer, d.store.list().length], ["refused", 0]);
      assert.match(answer?.why ?? "", /^The plan's change is not open/);
      continue;
    }
    assert.deepEqual([answer?.answer, answer?.why], ["accepted", "abox is running the task again."]);
    assert.deepEqual([d.store.forThread("fake", "o/a#1")?.phase, d.store.forThread("fake", "o/a#1")?.correction], ["triaging", false]);
    const other = await stoppedPlan(t, "blocked", stage);
    other.record.plan!.change = "o/a#99";
    delete other.record.plan!.approved;
    delete other.record.changes;
    // one that had a draft goes on in that draft alone
    await say(other.d, other.io, 1, 70, "retry split it");
    assert.match(replies(other.io).at(-1) ?? "", /The plan's change is not open/);
    assert.equal(other.d.store.list().length, 0);
    delete other.record.plan!.change;
    await say(other.d, other.io, 1, 71, "retry split it");
    assert.equal(other.d.store.forThread("fake", "o/a#1")?.phase, "triaging", "from a source too");
  }
});

test("a gate's revision stopped at a cap: its retry clears the hit, and waits for budget again when the budget is used up", async (t) => {
  const day = await stoppedPlan(t, "cancelled", "planning");
  day.record.budget = { limit_usd: 9, spent_usd: 3, hit: "day" };
  assert.equal((await day.retry())?.why, "abox started revising the plan.");
  assert.deepEqual(day.record.budget, { limit_usd: 9, spent_usd: 3 });

  const words = "The task waits for budget. `/abox resume budget=+10` continues it.";
  const said = /^This task reached its budget of \$9(\.00)? \(\$9\.20 spent\)\. Reply `\/abox resume budget=\+10` to continue with \$10 more\./;
  for (const stage of ["planning", "approval"] as const) {
    const { d, io, prompts, record, retry } = await stoppedPlan(t, "cancelled", stage);
    record.budget = { limit_usd: 9, spent_usd: 9.2, ...(stage === "planning" ? { hit: "run" as const } : {}) };
    record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
    const answer = await retry("split it");
    assert.deepEqual([answer?.answer, answer?.why], ["accepted", `${words} The change is kept, and that session revises the plan with it.`]);
    assert.deepEqual([record.state, record.on, d.store.list().length, prompts.length], ["waiting", "budget", 0, 0], "no session spends");
    assert.match(replies(io).at(-1) ?? "", said);
    assert.match(replies(io).at(-1) ?? "", /The change is kept, and that session revises the plan with it\./);
    // the way on it names, the words not said again
    const resumed = await controlBox(d, { verb: "resume", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" }, text: "budget=+10" });
    assert.equal(resumed?.answer, "accepted");
    const run = d.store.forThread("fake", "o/a#1");
    assert.deepEqual([record.budget, run?.phase, run?.correction], [{ limit_usd: 19, spent_usd: 9.2 }, "planning", true], "a revision on the draft");
    assert.match(prompts.at(-1) ?? "", /split it/);
  }
  const source = await stoppedPlan(t, "cancelled", "planning");
  source.record.budget = { limit_usd: 9, spent_usd: 9.2, hit: "run" };
  await say(source.d, source.io, 1, 72, "retry");
  assert.deepEqual([source.record.state, source.record.on, source.d.store.list().length], ["waiting", "budget", 0]);
  assert.deepEqual(lines(source.ledger).at(-1), ["retry", "source", "accepted", words]);
});

test("a retry with words of a stopped plan whose draft is no longer open is refused, with nothing started", async (t) => {
  for (const via of ["box", "source"]) {
    const { d, io, ledger, prompts, record, retry } = await stoppedPlan(t, "cancelled", "approval");
    delete record.changes;
    if (via === "box") assert.match((await retry("split it"))?.why ?? "", /^The plan's .+ is not open, so abox cannot change it\./);
    else await say(d, io, 1, 41, "retry split it");
    assert.equal(lines(ledger).at(-1)?.[2], "refused", via);
    assert.deepEqual([record.state, record.plan?.stage, d.store.forThread("fake", "o/a#1"), prompts.length], ["cancelled", "approval", null, 0], via);
  }
});

test("a queued retry's text that starts with a verb is kept whole", () => {
  const entry = { source: "fake", thread: "o/a#1", repo: "o/a", item: "1", author: "alice", message: "plan the tests first", item_thread: "o/a#1", queued_at: "2026-11-22T11:00:00.000Z", verb: "retry" };
  const incoming = queuedIncoming(entry as never);
  assert.deepEqual([incoming?.reserved, incoming?.message], ["retry", "plan the tests first"]);
  for (const message of ["go", "Retry logic should back off", "Plan looks wrong, add tests", "Resume uploads after a crash"]) {
    const plain = queuedIncoming({ ...entry, message, verb: undefined } as never);
    assert.deepEqual([plain?.reserved, plain?.message, plain?.go], [null, message, undefined], message);
  }
});

test("a retry on kept work: a temporary workspace failure is tried again, a lasting one blocks", async (t) => {
  for (const [transient, state] of [[true, "cancelled"], [false, "blocked"]] as const) {
    const { d, record, retry } = await stoppedPlan(t, "cancelled", "phases");
    record.kept = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
    Object.assign(d.workspace, { prepare: async () => { throw new WorkspaceError("the helper did not answer", transient); } });
    const answer = await retry();
    assert.deepEqual([answer === null, record.state, record.kept?.length], [transient, state, 1]);
  }
});

const AT = { source: "fake", thread: "o/a#1" };
const KEPT = [{ repo: "o/a", branch: "agent/issue-1", base: "0".repeat(40) }];
const WAITS = "The task waits for budget. `/abox resume budget=+10` continues it.";

test("a phase's retry goes on with the approved budget, from the box, a source and the queue; any other retry gets a new one", async (t) => {
  for (const state of ["cancelled", "blocked"] as const) {
    for (const via of ["box", "source", "queue"] as const) {
      const { d, io, record, retry } = await stoppedPlan(t, state, "phases");
      record.budget = { limit_usd: 9, spent_usd: 3, hit: "run" };
      const other = via === "queue" ? running(d, 2) : null;
      if (via === "box") await retry("go on");
      else await say(d, io, 1, 81, "retry go on");
      if (other !== null) {
        assert.equal(record.state, "queued");
        d.store.clear(other.run_id);
        await startPending(d);
      }
      assert.deepEqual([record.state, record.budget], ["working", { limit_usd: 9, spent_usd: 3 }], `${state}, ${via}`);
    }
  }
  const fresh = { limit_usd: 2, spent_usd: 0 };
  const cases: Array<[string, (record: ThreadRecord) => void]> = [
    ["a build", (record) => (delete record.plan, delete record.changes)],
    ["a correction", (record) => delete record.plan],
    ["a correction of a plan's delivery", (record) => (record.plan!.stage = "done")],
    ["a plan not approved yet", (record) => ((record.plan!.stage = "planning"), delete record.plan!.approved)],
    ["a phase with no budget recorded", (record) => delete record.budget],
  ];
  for (const [name, change] of cases) {
    const { record, retry } = await stoppedPlan(t, "cancelled", "phases");
    change(record);
    assert.equal((await retry("go on"))?.answer, "accepted", name);
    assert.deepEqual([record.state, record.budget], ["working", fresh], name);
  }
});

test("a phase's retry with its budget used up waits with no session; the resume opens the phase on its kept work", async (t) => {
  for (const via of ["box", "source", "queue"] as const) {
    const { d, io, ledger, prompts, record, retry } = await stoppedPlan(t, "cancelled", "phases");
    record.kept = [...KEPT];
    if (via === "queue") {
      // the budget is read at the retry's turn
      const other = running(d, 2);
      await say(d, io, 1, 82, "retry use the other API");
      record.budget = { limit_usd: 9, spent_usd: 9.2 };
      d.store.clear(other.run_id);
      await startPending(d);
      assert.equal(d.state.data.mentions.pending.length, 0);
    } else {
      record.budget = { limit_usd: 9, spent_usd: 9.2 };
      if (via === "box") await retry("use the other API");
      else await say(d, io, 1, 82, "retry use the other API");
    }
    assert.deepEqual(lines(ledger).at(-1), ["retry", via === "box" ? "cli" : "source", "accepted", `${WAITS} The direction is kept, and that session builds the phase with it.`]);
    assert.deepEqual([record.state, record.on, record.plan?.stage, d.store.list().length, prompts.length], ["waiting", "budget", "phases", 0, 0], via);
    assert.match(replies(io).at(-1) ?? "", /This task reached its budget of \$9\.00 \(\$9\.20 spent\)\. Reply `\/abox resume budget=\+10` to continue with \$10 more\. The direction is kept, and that session builds the phase with it\./);
    // the wait survives a restart
    const dir = mkdtempSync(join(tmpdir(), "abox-waits-"));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
    const store = new StateStore(join(dir, "state.json"));
    store.save(d.state.data);
    assert.deepEqual(store.load().threads["fake:o/a#1"]?.plan, record.plan);
    if (via === "box") {
      const resumed = await controlBox(d, { verb: "resume", task: AT, by: { via: "cli" }, text: "budget=+10 use the other API" });
      assert.equal(resumed?.answer, "accepted");
    } else await say(d, io, 1, 83, "resume budget=+10 use the other API");
    const run = d.store.forThread("fake", "o/a#1");
    assert.deepEqual([record.state, record.budget, run?.phase, run?.correction], ["working", { limit_usd: 19, spent_usd: 9.2 }, "correcting", true], via);
    const prompt = prompts.at(-1) ?? "";
    assert.match(prompt, /^You are building one phase of a plan[\s\S]*Phase 2, `plans\/1-a\/phase-2-b\.md`[\s\S]*This run continues a stopped run's work\.[\s\S]*## A new direction\n\n[\s\S]*use the other API/);
    assert.doesNotMatch(prompt, /budget=/);
    assert.equal(ledger.find((event) => event.stage === "correction_started")?.plan_phase, 2);
    assert.equal(record.plan?.retried, undefined, "a later pause resumes from its handoff");
  }
});

test("a stopped or blocked run of an approved plan adds its cost to the budget once; another task's adds none", async (t) => {
  const ended = async (how: "stop" | "block", change: (record: ThreadRecord, run: ActiveRun) => void = () => {}) => {
    const { d, record } = await stoppedPlan(t, "working", "phases");
    const run = Object.assign(running(d, 1, "correcting"), { correction: true, cost_usd: 1.5 });
    change(record, run);
    if (how === "stop") await controlBox(d, { verb: "stop", task: AT, by: { via: "cli" } });
    else await block(d, run, "the harness session no longer exists");
    assert.deepEqual([record.state, d.store.list().length], [how === "stop" ? "cancelled" : "blocked", 0]);
    return record.budget;
  };
  for (const how of ["stop", "block"] as const) {
    assert.deepEqual(await ended(how), { limit_usd: 9, spent_usd: 4.5 }, how);
    assert.deepEqual(await ended(how, (record) => (record.plan!.stage = "planning")), { limit_usd: 9, spent_usd: 4.5 }, `${how}, a revision`);
    assert.deepEqual(await ended(how, (record) => (record.plan!.stage = "done")), { limit_usd: 9, spent_usd: 3 }, `${how}, a correction after the plan`);
    assert.deepEqual(await ended(how, (record) => delete record.plan), { limit_usd: 9, spent_usd: 3 }, `${how}, no plan`);
  }
  assert.deepEqual(await ended("block", (_record, run) => (run.carried_usd = 1.5)), { limit_usd: 9, spent_usd: 3 }, "its delivery added it");
});

test("a phase's start that fails leaves its budget as it was, for a retry and for the resume of one that waited", async (t) => {
  const { d, record, retry } = await stoppedPlan(t, "blocked", "phases");
  const create = d.runtime.create;
  const fails = { create: async () => { throw new Error("no session"); } };
  record.budget = { limit_usd: 9, spent_usd: 3, hit: "day" };
  Object.assign(d.runtime, fails);
  assert.equal(await retry(), null, "asked again at the next tick");
  assert.deepEqual([record.state, record.budget], ["blocked", { limit_usd: 9, spent_usd: 3, hit: "day" }]);
  // (the fake git leaves a repository folder that a second start refuses)
  const again = () => rmSync(d.paths.reposRoot, { recursive: true, force: true });
  again();

  record.budget = { limit_usd: 9, spent_usd: 9.2 };
  assert.equal((await retry())?.why, WAITS);
  const resume = () => controlBox(d, { verb: "resume", task: AT, by: { via: "cli" }, text: "budget=+10" });
  assert.equal(await resume(), null);
  assert.deepEqual([record.state, record.on, record.budget], ["waiting", "budget", { limit_usd: 9, spent_usd: 9.2, hit: "run" }]);
  Object.assign(d.runtime, { create });
  again();
  assert.equal((await resume())?.answer, "accepted");
  assert.deepEqual([record.budget, d.store.forThread("fake", "o/a#1")?.phase], [{ limit_usd: 19, spent_usd: 9.2 }, "correcting"], "raised once, the phase again");
});

test("the day's cap refuses a phase's retry, its budget untouched", async (t) => {
  const { d, record, retry } = await stoppedPlan(t, "cancelled", "phases");
  d.state.data.spend["2026-11-22"] = 15;
  const answer = await retry();
  assert.equal(answer?.answer, "refused");
  assert.match(answer?.why ?? "", /^The day's budget is spent/);
  assert.deepEqual([record.state, record.budget], ["cancelled", { limit_usd: 9, spent_usd: 3 }]);
});

/** An idle, done or cancelled o/a#1 whose earlier task left its change open (`plan`: a plan's own draft). */
async function leftOpen(t: Parameters<typeof rig>[0], state: TaskState, planFirst = false) {
  const r = await stoppedPlan(t, state, "phases");
  delete r.record.plan;
  delete r.record.budget;
  if (planFirst) r.d.config.repos[0]!.plan_first = true;
  return r;
}

test("plan over an earlier task's open change is refused before any run, and names it; the ways on work", async (t) => {
  const why = "The change o/a#1 of an earlier task is still open here, so abox cannot plan a new one. Close it, then comment `/abox plan` again, or comment `/abox` with a request to correct it.";
  for (const state of ["idle", "cancelled", "done"] as const) {
    for (const busy of [false, true]) {
      const { d, io, ledger, prompts, record } = await leftOpen(t, state);
      if (busy) running(d, 2);
      await say(d, io, 1, 91, "plan add a settings loader");
      assert.deepEqual(lines(ledger).at(-1), ["plan", "source", "refused", why], `${state}, busy ${busy}`);
      assert.deepEqual([record.state, record.plan, d.store.forThread("fake", "o/a#1"), d.state.data.mentions.pending.length, prompts.length], [state, undefined, null, 0, 0]);
    }
  }
  const corrects = await leftOpen(t, "cancelled");
  await say(corrects.d, corrects.io, 1, 92, "add a settings loader");
  assert.equal(corrects.d.store.forThread("fake", "o/a#1")?.correction, true, "a plain message corrects it");
  const closed = await leftOpen(t, "cancelled");
  closed.io.host.heldChanges.get("o/a#1")!.state = "closed";
  await say(closed.d, closed.io, 1, 93, "plan add a settings loader");
  assert.deepEqual([closed.record.state, closed.record.plan?.stage], ["working", "planning"], "closed, it plans");
});

test("with plan_first a plain start corrects an earlier task's open change, and plans with none open", async (t) => {
  for (const busy of [false, true]) {
    const { d, io, record } = await leftOpen(t, "cancelled", true);
    const other = busy ? running(d, 2) : null;
    await say(d, io, 1, 94, "add a settings loader");
    if (other !== null) {
      assert.equal(record.state, "queued");
      d.store.clear(other.run_id);
      await startPending(d);
    }
    assert.deepEqual([record.state, record.plan, d.store.forThread("fake", "o/a#1")?.correction], ["working", undefined, true], `busy ${busy}`);
  }
  const none = await leftOpen(t, "cancelled", true);
  none.io.host.heldChanges.get("o/a#1")!.state = "closed";
  await say(none.d, none.io, 1, 95, "add a settings loader");
  assert.equal(none.record.plan?.stage, "planning");
});

test("a plan over the stopped task's own plan is refused with the retry that goes on with it, its plan kept", async (t) => {
  for (const text of ["plan again", "add a settings loader"]) {
    const { d, io, ledger, record } = await stoppedPlan(t, "cancelled", "approval");
    d.config.repos[0]!.plan_first = true;
    await say(d, io, 1, 96, text);
    assert.deepEqual(lines(ledger).at(-1)?.slice(2), ["refused", "The stopped task's plan is still open in the change o/a#1. `/abox retry` goes on with it. To plan again, close the change, then comment `/abox plan`."], text);
    assert.deepEqual([record.state, record.plan?.stage, d.store.list().length], ["cancelled", "approval", 0]);
    await say(d, io, 1, 97, "retry");
    assert.deepEqual([record.state, record.on], ["waiting", "approval"], "the retry goes on with it");
  }
});

test("a queued plan whose turn finds a change opened meanwhile is refused, with no plan left on the task", async (t) => {
  const { d, io, ledger, prompts, record } = await leftOpen(t, "cancelled");
  io.host.heldChanges.get("o/a#1")!.state = "closed";
  const other = running(d, 2);
  await say(d, io, 1, 98, "plan add a settings loader");
  assert.deepEqual([record.state, record.plan?.stage], ["queued", "planning"]);
  io.host.heldChanges.get("o/a#1")!.state = "open";
  d.store.clear(other.run_id);
  await startPending(d);
  assert.match(String(lines(ledger).at(-1)?.[3]), /^The change o\/a#1 of an earlier task is still open here/);
  assert.deepEqual([record.state, record.plan, d.store.list().length, prompts.length, d.state.data.mentions.pending.length], ["cancelled", undefined, 0, 0, 0]);
});

test("a phase's retry with its draft closed is refused from the box, a source and the queue; a stop and a new start go on", async (t) => {
  const closed = "The plan's change is not open, so abox cannot change it.";
  const why = `${closed} \`/abox stop\` ends the task.`;
  for (const state of ["cancelled", "blocked"] as const) {
    for (const via of ["box", "source", "queue"] as const) {
      const { d, io, ledger, prompts, record, retry } = await stoppedPlan(t, state, "phases");
      io.host.heldChanges.get("o/a#1")!.state = "closed";
      const other = via === "queue" ? running(d, 2) : null;
      if (via === "box") await retry("go on");
      else await say(d, io, 1, 101, "retry go on");
      if (other !== null) {
        d.store.clear(other.run_id);
        await startPending(d);
      }
      // a stopped task has nothing to stop
      const said = lines(ledger).at(-1)?.slice(2);
      assert.deepEqual(said, ["refused", state === "cancelled" ? `${closed} \`/abox\` starts a new task.` : why], `${state}, ${via}`);
      assert.deepEqual([record.state, record.plan?.stage, record.budget, d.store.list().length, prompts.length], [state, "phases", { limit_usd: 9, spent_usd: 3 }, 0, 0]);
      if (via !== "source") continue;
      // what a person can do there: end a blocked task, then start a new one, planned or not
      if (state === "blocked") await say(d, io, 1, 102, "stop");
      assert.equal(record.state, "cancelled");
      await say(d, io, 1, 103, "plan add a settings loader");
      assert.deepEqual([record.state, record.plan?.stage, record.plan?.change], ["working", "planning", undefined]);
      const plain = await stoppedPlan(t, "cancelled", "phases");
      plain.io.host.heldChanges.get("o/a#1")!.state = "closed";
      await say(plain.d, plain.io, 1, 104, "add a settings loader");
      assert.deepEqual([plain.record.state, plain.record.plan, plain.d.store.forThread("fake", "o/a#1")?.phase], ["working", undefined, "triaging"]);
    }
  }
  // one that waited for budget: its resume is refused too, with nothing added
  const { d, io, ledger, record, retry } = await stoppedPlan(t, "cancelled", "phases");
  record.budget = { limit_usd: 9, spent_usd: 9.2 };
  await retry();
  io.host.heldChanges.get("o/a#1")!.state = "closed";
  await say(d, io, 1, 105, "resume budget=+10");
  assert.deepEqual(lines(ledger).at(-1)?.slice(2), ["refused", why]);
  assert.deepEqual([record.state, record.budget, d.store.list().length], ["waiting", { limit_usd: 9, spent_usd: 9.2, hit: "run" }, 0]);
  // a paused phase, never retried: its resume is no ordinary build either
  const held = await stoppedPlan(t, "blocked", "phases");
  held.record.state = "paused";
  held.io.host.heldChanges.get("o/a#1")!.state = "closed";
  await say(held.d, held.io, 1, 106, "resume budget=+10");
  assert.deepEqual(lines(held.ledger).at(-1)?.slice(2), ["refused", why]);
  assert.deepEqual([held.record.state, held.record.budget, held.d.store.list().length], ["paused", { limit_usd: 9, spent_usd: 3 }, 0]);
});

test("a restart between a resume's budget and its first prompt: the same message read again adds once", async (t) => {
  const waiting = async () => {
    const r = await stoppedPlan(t, "cancelled", "phases");
    r.record.budget = { limit_usd: 9, spent_usd: 9.2 };
    await r.retry();
    return r;
  };
  const first = await waiting();
  // the state file as the crash leaves it: the budget raised, no session yet
  let left = "";
  Object.assign(first.d.runtime, { create: async () => { left = JSON.stringify(first.d.state.data); throw new Error("no session"); } });
  await say(first.d, first.io, 1, 111, "resume budget=+10");
  assert.equal(first.record.budget?.limit_usd, 9, "a start that failed took it back");

  const dir = mkdtempSync(join(tmpdir(), "abox-raise-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "state.json"), left);
  const second = await waiting();
  Object.assign(second.d.state.data, new StateStore(join(dir, "state.json")).load());
  const budget = () => second.d.state.data.threads["fake:o/a#1"]?.budget;
  assert.equal(budget()?.limit_usd, 19, "raised before the crash");
  await startup(second.d);
  assert.deepEqual([second.d.state.data.threads["fake:o/a#1"]?.state, second.d.store.list().length], ["waiting", 0], "back to its wait");
  await say(second.d, second.io, 1, 111, "resume budget=+10");
  assert.deepEqual([second.d.state.data.threads["fake:o/a#1"]?.state, budget()], ["working", { limit_usd: 19, spent_usd: 9.2 }]);
});

test("a queued resume keeps its raise until its turn is over, so read again it adds once; the next message's raise adds to it", async (t) => {
  const { d, io, prompts, record, retry } = await stoppedPlan(t, "cancelled", "phases");
  record.budget = { limit_usd: 9, spent_usd: 9.2 };
  await retry();
  const other = running(d, 2);
  await say(d, io, 1, 112, "resume budget=+10");
  assert.equal(record.state, "queued");
  const entry = d.state.data.mentions.pending[0]!;
  const turn = async (): Promise<void> => {
    d.store.clear(other.run_id);
    // (the fake git leaves a repository folder that a second start refuses)
    rmSync(d.paths.reposRoot, { recursive: true, force: true });
    await startPending(d);
  };
  await turn();
  assert.deepEqual([record.state, record.budget?.limit_usd], ["working", 19]);
  assert.match(prompts.at(-1) ?? "", /^You are building one phase of a plan/, "the queue keeps that a phase's retry waited");
  const waitsAgain = (): void => {
    const run = d.store.forThread("fake", "o/a#1")!;
    carrySpend(d, run, "run");
    d.store.clear(run.run_id);
    Object.assign(record, { state: "waiting", on: "budget" });
  };
  // a crash before the entry left the queue: the same message is read again
  waitsAgain();
  Object.assign(record, { state: "queued", queued_from: "waiting" });
  d.state.data.mentions.pending.push(entry);
  await turn();
  assert.deepEqual([record.state, record.budget?.limit_usd], ["working", 19], "the same message adds once");
  waitsAgain();
  rmSync(d.paths.reposRoot, { recursive: true, force: true });
  await say(d, io, 1, 113, "resume budget=+5");
  assert.deepEqual([record.state, record.budget?.limit_usd], ["working", 24], "another message's raise takes nothing back");
});

test("a phase's retry at exactly its budget waits; a budget of 0 is no limit; a paused phase resumes from where it was", async (t) => {
  const spent = await stoppedPlan(t, "cancelled", "phases");
  spent.record.budget = { limit_usd: 9, spent_usd: 9 };
  assert.equal((await spent.retry())?.why, WAITS);
  const none = await stoppedPlan(t, "cancelled", "phases");
  none.record.budget = { limit_usd: 0, spent_usd: 3 };
  assert.equal((await none.retry())?.why, "abox is running phase 2 again.");
  const paused = await stoppedPlan(t, "paused", "phases");
  await say(paused.d, paused.io, 1, 114, "resume");
  assert.deepEqual([paused.record.state, paused.prompts.length], ["working", 1]);
  assert.doesNotMatch(paused.prompts[0]!, /^You are building one phase of a plan/, "from its handoff, not the phase's prompt");
});

test("plan waits while the repo host limits abox, with nothing noted; an idle task's open change is an earlier one", async (t) => {
  const { d, io, ledger, record } = await leftOpen(t, "cancelled");
  const changes = d.host.changes;
  d.host.changes = async () => { throw new HostError("rate", "slow down"); };
  await say(d, io, 1, 115, "plan add a settings loader");
  assert.deepEqual([record.state, record.plan, lines(ledger).length, d.store.list().length], ["cancelled", undefined, 0, 0]);
  d.host.changes = changes;
  const idle = await stoppedPlan(t, "idle", "phases");
  await say(idle.d, idle.io, 1, 116, "plan add a settings loader");
  assert.match(String(lines(idle.ledger).at(-1)?.[3]), /^The change o\/a#1 of an earlier task is still open here/);
});

test("a retry with budget= is refused from a source and the box, and names the resume that adds it", async (t) => {
  const why = "`budget=` does not apply to a retry. `/abox resume budget=+N` adds N dollars (1 to 100) to a task that is paused or waits for budget.";
  for (const text of ["budget=+10", "use the other API budget=+10", "budget=5"]) {
    for (const via of ["box", "source"] as const) {
      const { d, io, ledger, prompts, record, retry } = await stoppedPlan(t, "blocked", "phases");
      if (via === "box") await retry(text);
      else await say(d, io, 1, 121, `retry ${text}`);
      assert.deepEqual(lines(ledger).at(-1)?.slice(2), ["refused", why], `${text}, ${via}`);
      assert.deepEqual([record.state, record.budget, d.store.list().length, prompts.length], ["blocked", { limit_usd: 9, spent_usd: 3 }, 0, 0]);
    }
  }
  const { record, retry } = await stoppedPlan(t, "blocked", "phases");
  assert.equal((await retry("read the config\nbudget=5 is a line of it"))?.answer, "accepted", "only the command's own line counts");
  assert.equal(record.state, "working");
});

test("a retry of a restored task whose kept branch the agents' clone lost starts without it, its prompt too", async (t) => {
  for (const plain of [true, false]) {
    const { d, prompts, record, retry } = await stoppedPlan(t, "cancelled", "phases");
    delete record.plan;
    if (plain) delete record.changes;
    record.kept = [{ ...KEPT[0]!, restored: true }];
    if (plain) d.host.changes = async () => ({ changes: [] });
    const asked: Array<string | undefined> = [];
    Object.assign(d.workspace, { prepare: async ({ resume, branch }: { resume?: string; branch: string }) => {
      asked.push(resume);
      if (resume !== undefined) throw new WorkspaceError(`the workspace helper refused: the branch ${branch} to resume is missing`);
      return {};
    } });
    assert.equal((await retry("go on"))?.answer, "accepted");
    assert.deepEqual([record.state, record.kept, asked], ["working", undefined, ["0".repeat(40), undefined]], `plain ${plain}`);
    assert.doesNotMatch(prompts.at(-1) ?? "", /continues a stopped run's work/);
  }
  // the helper fails another way: the branch may be there, so the work stays named
  const { d, record, retry } = await stoppedPlan(t, "cancelled", "phases");
  delete record.plan;
  record.kept = [{ ...KEPT[0]!, restored: true }];
  Object.assign(d.workspace, { prepare: async () => { throw new WorkspaceError("the workspace helper refused: no space left on device"); } });
  await retry("go on");
  assert.deepEqual(record.kept, [{ ...KEPT[0]!, restored: true }]);
});
