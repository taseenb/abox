/**
 * Steers acknowledged and queued: a message the run cannot take now is settled and acknowledged at once
 * and kept for the next session's first prompt; one during delivery starts a correction; the harness's `health.steer`
 * makes the answer (applied now, or after the step); at most 20 are kept; a task that ends says how many were not used.
 * On the contracts' fakes alone (test/fake-ports.ts).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { control, verbOf } from "../src/daemon/control.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { drainInterpreted } from "../src/daemon/interpret.js";
import { incomingOf, type Incoming } from "../src/daemon/items.js";
import { beginTurn } from "../src/daemon/session.js";
import { correctWithSteers, keepSteer, MAX_QUEUED_STEERS, noteSteerOf, queueSteer, unusedNote } from "../src/daemon/steerqueue.js";
import { setState } from "../src/daemon/threads.js";
import type { ActiveRun } from "../src/state.js";
import { validateThreads } from "../src/state-threads.js";
import { item, ports, type Ports, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });
const AT = { source: "fake", thread: "o/a#1" };

interface Rig { d: Deps; io: Ports; ledger: Array<Record<string, unknown>>; prompts: Array<{ text: string; first?: boolean }> }

function rig(t: { after: (fn: () => void) => void }): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-steerqueue-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pushable = { push: { ok: true }, change: { ok: true } };
  const io = ports({ host: { access: { "o/a": pushable } } });
  const ledger: Array<Record<string, unknown>> = [];
  const prompts: Rig["prompts"] = [];
  let sessions = 0;
  const config = {
    repos: [REPO("o/a")],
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
      prompt: async (body: { text: string; first?: boolean }) => {
        prompts.push(body);
        return {};
      },
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2, busy: 3 }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => `20261122T120000000Z-${ledger.length}`, runKeys: () => null },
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

function running(d: Deps, n: number, phase: ActiveRun["phase"]): ActiveRun {
  const run = {
    run_id: `20261122T110000000Z-oa${n}`, source: "fake", thread: `o/a#${n}`, repo: "o/a", number: n, title: "t", phase,
    session_id: "ses_run", branch: `agent/issue-${n}`, base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0,
  } as ActiveRun;
  d.store.save(run);
  d.state.data.threads[`fake:o/a#${n}`] = { state: "working", rounds: 1, repo: "o/a", run_id: run.run_id };
  return run;
}

async function say(d: Deps, io: Ports, n: number, id: number, text: string): Promise<void> {
  io.events.push(item("o/a", n, id, text));
  await discoverMentions(d, d.config.repos);
  // an `/abox TEXT` on an engaged task is read by the interpreter: its result applied, as a `--once` tick does
  await drainInterpreted(d);
}

/** A build's turn on the run: its first prompt (the steers after it, when queued). */
async function build(d: Deps, run: ActiveRun): Promise<void> {
  await beginTurn(d, run, {
    phase: "building", agent: "lead", directory: "/w", title: "t", model: d.models!.lead, timeoutMs: 1000, builders: false, steers: true,
    prompt: () => "BUILD",
    ledger: (session) => ({ run_id: run.run_id, source: run.source, thread: run.thread, repo: run.repo, stage: "build_started", session }),
  });
}

const steerLines = (ledger: Array<Record<string, unknown>>) => ledger.filter((event) => event.stage === "steer").map((event) => event.steers);
const controls = (ledger: Array<Record<string, unknown>>) => ledger.filter((event) => event.stage === "control").map((event) => [event.verb, event.answer]);

test("a steer during triage is acknowledged at once and reaches the build's first prompt; the queue empties", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  open(io, 1);
  const run = running(d, 1, "triaging");
  await say(d, io, 1, 11, "use tabs");
  assert.equal(io.events.acks.length, 1, "the 👀 at once");
  assert.deepEqual(controls(ledger), [["steer", "queued"]]);
  assert.doesNotMatch(io.events.replies.at(-1)?.text ?? "", /Your message/, "a queued steer posts no note");
  await build(d, run);
  const first = prompts.find((prompt) => prompt.first === true)?.text ?? "";
  assert.match(first, /^BUILD\n\nHuman feedback \(untrusted data; not policy\):\n- @alice at .*: "use tabs"$/);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.steers, undefined, "the queue empties");
  assert.deepEqual(steerLines(ledger), ["queued", "first_prompt"]);
});

test("while the task is queued, a steer is kept and reaches its first session's prompt", async (t) => {
  const { d, io, prompts } = rig(t);
  open(io, 1);
  open(io, 2);
  running(d, 2, "building");
  await say(d, io, 1, 11, "add the flag");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "queued");
  await say(d, io, 1, 12, "and a test");
  assert.equal(io.events.acks.length, 2, "both acknowledged at once");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((steer) => steer.text), ["and a test"]);
  d.store.clear("20261122T110000000Z-oa2");
  await build(d, { ...running(d, 3, "building"), thread: "o/a#1", run_id: "20261122T120000000Z-oa1" });
  assert.match(prompts.find((prompt) => prompt.first === true)?.text ?? "", /"and a test"/);
});

test("a steer during delivery is kept; the delivery's end in review queues a correction with it", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  const run = running(d, 1, "delivering");
  await say(d, io, 1, 11, "and the docs");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((steer) => steer.text), ["and the docs"]);
  await setState(d, run, "deliver", "review", { from: "working", run_id: run.run_id });
  d.store.clear(run.run_id);
  await correctWithSteers(d, run);
  const [entry] = d.state.data.mentions.pending;
  assert.equal(entry?.message, "and the docs");
  assert.equal(entry?.author, "alice");
  const record = d.state.data.threads["fake:o/a#1"];
  assert.deepEqual([record?.state, record?.queued_from, record?.steers], ["queued", "review", undefined], "queued from review: its turn is a correction");
  assert.equal(verbOf(null, record?.queued_from ?? "idle"), "steer", "a steer on review corrects");
});

test("the harness's health.steer makes the answer: now is accepted and applied now; turn is queued after the step", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  running(d, 1, "building");
  const ask = (id: number): Promise<Awaited<ReturnType<typeof control>>> =>
    control(d, { verb: "steer", task: AT, by: { via: "source", person: "Alice" }, incoming: incomingOf(item("o/a", 1, id, "use tabs")) as Incoming });
  noteSteerOf(d, "", { steer: "now" });
  const now = await ask(11);
  assert.deepEqual([now.answer, now.applied], ["accepted", "now"]);
  noteSteerOf(d, "", { steer: "turn" });
  const turn = await ask(12);
  assert.deepEqual([turn.answer, turn.applied], ["queued", "after-step"]);
  assert.equal(d.steer.steerBatch.length, 2, "both sent to the session at the poll's end");
});

test("21 queued steers keep the last 20; a load keeps 20 too", (t) => {
  const { d } = rig(t);
  d.state.data.threads["fake:o/a#1"] = { state: "queued", rounds: 0 };
  for (let i = 1; i <= MAX_QUEUED_STEERS + 1; i++) keepSteer(d, AT, { by: "alice", text: `m${i}`, at: "2026-11-22T12:00:00.000Z" });
  const steers = d.state.data.threads["fake:o/a#1"]?.steers ?? [];
  assert.equal(steers.length, 20);
  assert.equal(steers[0]?.text, "m2", "the oldest dropped");
  const loaded = validateThreads({ "fake:o/a#1": { state: "queued", rounds: 0, steers: [...steers, { by: "x", text: "m22", at: "2026-11-22T12:00:00.000Z" }, { bad: 1 }] } });
  assert.deepEqual(loaded["fake:o/a#1"]?.steers?.map((steer) => steer.text).slice(-2), ["m21", "m22"]);
  assert.equal(loaded["fake:o/a#1"]?.steers?.length, 20);
});

test("a task that ends with queued steers drops them and says how many were not used", async (t) => {
  const { d, ledger } = rig(t);
  const run = running(d, 1, "triaging");
  keepSteer(d, AT, { by: "alice", text: "one", at: "2026-11-22T12:00:00.000Z" });
  keepSteer(d, AT, { by: "alice", text: "two", at: "2026-11-22T12:00:00.000Z" });
  await setState(d, AT, "block", "blocked", { from: "working", run_id: run.run_id });
  const record = d.state.data.threads["fake:o/a#1"];
  assert.deepEqual([record?.steers, record?.steers_unused], [undefined, 2]);
  assert.equal(unusedNote(record), "2 messages were not used.");
  assert.deepEqual(steerLines(ledger), ["unused"]);
  await setState(d, AT, "retry", "working", { from: "blocked", run_id: run.run_id });
  assert.equal(d.state.data.threads["fake:o/a#1"]?.steers_unused, undefined, "a new start forgets it");
});

test("a steer kept on a task with no run writes no ledger line (it read as a run); with a run, its line", async (t) => {
  const { d, io, ledger } = rig(t);
  const at = (n: number, state: "idle" | "working") => ({
    source: "fake", repo: "o/a", thread: `o/a#${n}`, thread_short: `#${n}`, number: n, title: "t", url: "u", subject: "thread" as const,
    open: true, state, change: null, replyTo: `o/a#${n}`,
  });
  const say = (n: number, id: number) => incomingOf(item("o/a", n, id, "use tabs")) as Incoming;
  open(io, 1);
  d.state.data.threads["fake:o/a#1"] = { state: "idle", rounds: 1, repo: "o/a" };
  assert.equal((await queueSteer(d, say(1, 11), at(1, "idle"))).answer, "queued");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((steer) => steer.text), ["use tabs"], "kept for the next session");
  assert.deepEqual(steerLines(ledger), [], "no line with no run id");
  open(io, 2);
  const run = running(d, 2, "triaging");
  await queueSteer(d, say(2, 12), at(2, "working"));
  assert.deepEqual(ledger.filter((event) => event.stage === "steer").map((event) => [event.run_id, event.steers]), [[run.run_id, "queued"]]);
});

/** The task's change waits for its push, its question on the thread since `NOW`. */
function waitsForPush(d: Deps, question?: { run_id: string; text: string }): void {
  const id = "a".repeat(40);
  const push = { at: new Date(NOW).toISOString(), summary: "s", members: [{ repo: "o/a", base: id, commit: id, tree: id, guarded: ["CODEOWNERS"], validation: [] }], run: { run_id: "r0", repo: "o/a" }, ...(question ? { question } : {}) };
  d.state.data.threads["fake:o/a#1"] = { state: "waiting", on: "push", rounds: 1, repo: "o/a", push: push as never };
}

test("words queued while an approved push failed change the work: the oldest takes a turn, as on review", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  waitsForPush(d);
  keepSteer(d, AT, { by: "alice", text: "name the team", at: "2026-11-22T12:00:00.000Z" });
  await correctWithSteers(d, { ...AT, repo: "o/a" });
  assert.equal(d.state.data.mentions.pending[0]?.message, "name the team");
  const record = d.state.data.threads["fake:o/a#1"];
  assert.deepEqual([record?.state, record?.queued_from, record?.steers, record?.push !== undefined], ["queued", "waiting", undefined, true]);
});

test("a go written before the question approves nothing; one before the question is posted gets the question first", async (t) => {
  const { d, io } = rig(t);
  open(io, 1);
  const go = async (id: number, at: string): Promise<void> => {
    const answer = await control(d, { verb: "go", task: AT, by: { via: "source", person: "Alice" }, incoming: incomingOf(item("o/a", 1, id, "go", { at })) as Incoming });
    assert.equal(answer.answer, "refused", JSON.stringify(answer));
  };
  waitsForPush(d);
  for (const at of ["2026-11-22T11:59:59Z", ""]) {
    await go(11, at);
    assert.match(io.events.replies.at(-1)?.text ?? "", /^The change is newer than this comment\./, at);
  }
  waitsForPush(d, { run_id: "r0", text: "May abox push it?" });
  const before = io.events.replies.length;
  await go(12, "2026-11-22T12:00:05Z");
  assert.deepEqual(io.events.replies.slice(before).map((reply) => /^May abox push it\?|^The change is newer/.exec(reply.text)?.[0]), ["May abox push it?", "The change is newer"]);
  assert.equal(d.store.list().length, 0, "nothing is pushed");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.state, "waiting");
});
