/**
 * The task table's verbs, checked from the tables themselves: every verb `verbsOf`
 * gives a person in every state it lists (each `waiting` task's `on` too) is accepted by a source's command (`carry`,
 * through `control`) and by the box's request (`controlBox`), and no change it makes is missing from the task's table
 * (`setState`'s warning "a task's change is not in its table").
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { controlBox, type ControlVerb } from "../src/daemon/control.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { drainInterpreted } from "../src/daemon/interpret.js";
import { storeHandoff } from "../src/daemon/handoffs.js";
import type { ActiveRun } from "../src/state.js";
import { TASK_TABLE, verbsOf, type MessageMeaning, type TaskState, type TaskVerb, type WaitOn } from "../src/task.js";
import { item, ports, type Ports, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const WARNING = "a task's change is not in its table";
const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });

interface Rig {
  d: Deps;
  io: Ports;
  ledger: Array<Record<string, unknown>>;
  logs: Array<Record<string, unknown>>;
}

function rig(t: { after: (fn: () => void) => void }): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-verbs-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pushable = { push: { ok: true }, change: { ok: true } };
  // the task's draft, open on its branch (a plan's, a review's, kept work's)
  const io = ports({ host: { access: { "o/a": pushable }, changes: [{ id: "o/a#20", url: "https://example.invalid/pull/20", state: "open", head: "agent/issue-1", base: "main" }] } });
  const ledger: Array<Record<string, unknown>> = [];
  const logs: Array<Record<string, unknown>> = [];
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
      prompt: async () => ({}),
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
    log: (line: Record<string, unknown>) => logs.push(line),
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), io, ledger, logs };
}

const N = 1;
const THREAD = `o/a#${N}`;
const KEY = `fake:${THREAD}`;

/** A task in `state` (a `waiting` one on `on`), with what that state holds as the core leaves it there. */
function task(r: Rig, state: TaskState, on: WaitOn | undefined): void {
  r.io.events.threads.set(THREAD, { title: "Add a flag", body: "Please", url: `https://example.invalid/${N}`, author: "alice", labels: [], comments: [], open: true, number: N });
  r.d.state.data.threads[KEY] = { state, rounds: 1, repo: "o/a", ...(on !== undefined ? { on } : {}) };
  const record = r.d.state.data.threads[KEY]!;
  if (state === "queued") {
    record.queued_from = "idle";
    r.d.state.data.mentions.pending.push({ source: "fake", thread: THREAD, repo: "o/a", item: "1", author: "alice", message: "go", item_thread: THREAD, queued_at: "2026-11-22T11:00:00.000Z" } as never);
  }
  if (state === "working") {
    r.d.store.save({
      run_id: "20261122T110000000Z-oa1", source: "fake", thread: THREAD, repo: "o/a", number: N, title: "t", phase: "building",
      session_id: "ses_run", branch: `agent/issue-${N}`, base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
      timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
      correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0,
    } as ActiveRun);
  }
  if (state === "paused" || on === "budget") {
    // the commit its run was prepared on: the draft's head, as the fake git answers it
    record.kept = [{ repo: "o/a", branch: `agent/issue-${N}`, base: "0".repeat(40) }];
    storeHandoff(r.d, { source: "fake", thread: THREAD }, { session: 1, at: "2026-11-22T11:30:00.000Z", run: "r1", reason: "pause", fields: { goal: "Add it.", done: [], next: ["the test"] } }, []);
  }
  if (state === "review" || state === "paused" || on === "budget" || on === "approval") record.changes = [{ repo: "o/a", branch: `agent/issue-${N}`, change: "o/a#20" }];
  // a lead's round owed its answers: `go` takes the recommendations
  if (on === "answers") record.round = { n: 1, open: [], at: "2026-11-22T11:30:00.000Z", by: "lead", owed: true } as never;
  if (state === "paused") record.paused = { by: "alice", at: "2026-11-22T11:30:00.000Z", reason: "person" };
  if (on === "budget") record.budget = { limit_usd: 2, spent_usd: 2.04, hit: "run" };
  if (on === "confirm") record.confirm = { changes: [], by: "alice", at: "2026-11-22T11:30:00.000Z", from: "working", text: "use the other API", held: true } as never;
  if (on === "approval") record.plan = { stage: "approval", dir: "plans/1-add-a-flag", change: "o/a#20", phases: [{ file: "phase-1-a.md", title: "A", done: 0, total: 1 }] };
}

/** What a person says for a verb on a source (a budget wait's resume adds budget, as its refusal asks). */
const SAID: Record<TaskVerb, string> = { stop: "stop", status: "status", retry: "retry", message: "please also add a test", pause: "pause", resume: "resume", go: "go" };
const said = (verb: TaskVerb, on: WaitOn | undefined): string => (verb === "resume" && on === "budget" ? "resume budget=+10" : SAID[verb]);
/** The box's request for a verb; a plain message by what it means there (the box steers or retries; the rest is a source's). */
function boxVerb(verb: TaskVerb, meaning: MessageMeaning | undefined): ControlVerb | null {
  if (verb !== "message") return verb;
  return meaning === "steer" ? "steer" : meaning === "retry" ? "retry" : null;
}

/** Every state, each `waiting` one on every `on`, with the verbs `verbsOf` gives it: the cases, from the tables. */
const WAITS: readonly WaitOn[] = ["answers", "budget", "confirm", "approval"];
const cases = (Object.keys(TASK_TABLE) as TaskState[]).flatMap((state) =>
  (state === "waiting" ? WAITS : [undefined]).flatMap((on) => {
    const { verbs, message } = verbsOf(state, on);
    return verbs.map((verb) => ({ state, on, verb, box: boxVerb(verb, message) }));
  }),
);

const named = (c: { state: TaskState; on: WaitOn | undefined; verb: TaskVerb }): string => `${c.verb} on ${c.state}${c.on !== undefined ? ` (${c.on})` : ""}`;
const warned = (r: Rig): Array<Record<string, unknown>> => r.logs.filter((line) => line.msg === WARNING);

test("the cases come from the tables: every state with verbs has some, each waiting task's on too", () => {
  const states = new Set(cases.map((c) => c.state));
  for (const state of Object.keys(TASK_TABLE) as TaskState[]) assert.equal(states.has(state), TASK_TABLE[state].verbs.length > 0, state);
  assert.deepEqual([...new Set(cases.filter((c) => c.state === "waiting").map((c) => c.on))], WAITS);
});

for (const c of cases) {
  test(`a source's ${named(c)}: accepted, every change in the table`, async (t) => {
    const r = rig(t);
    task(r, c.state, c.on);
    r.io.events.push(item("o/a", N, 11, said(c.verb, c.on)));
    await discoverMentions(r.d, r.d.config.repos);
    await drainInterpreted(r.d);
    // carry's answer: its `control` line, or its `mention` log line (a resume whose start must be asked again is queued)
    const answers = [
      ...r.ledger.filter((event) => event.stage === "control").map((event) => [event.answer, event.why]),
      ...r.logs.filter((line) => line.msg === "mention").map((line) => [line.answer, line.verb]),
    ];
    assert.ok(answers.length > 0, `${named(c)}: answered`);
    assert.ok(answers.every(([answer]) => answer !== "refused"), `${named(c)}: ${JSON.stringify(answers)}`);
    assert.deepEqual(warned(r), [], named(c));
  });
  const box = c.box;
  if (box === null) continue;
  // (found here) a task waiting for answers offers `go`: the box's takes the recommendations, as a source's
  test(`the box's ${named(c)}: accepted, every change in the table`, async (t) => {
    const r = rig(t);
    task(r, c.state, c.on);
    const options = box === "resume" && c.on === "budget" ? { options: { budget: 10 } } : {};
    const answer = await controlBox(r.d, { verb: box, task: { source: "fake", thread: THREAD }, by: { via: "cli" }, ...(box === "steer" ? { text: SAID.message } : {}), ...options });
    assert.notEqual(answer?.answer, "refused", `${named(c)}: ${answer?.why}`);
    assert.deepEqual(warned(r), [], named(c));
  });
}
