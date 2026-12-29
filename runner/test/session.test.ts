import { test } from "node:test";
import assert from "node:assert/strict";

import type { Deps } from "../src/daemon/deps.js";
import { beginTurn, type Turn } from "../src/daemon/session.js";
import type { ActiveRun } from "../src/state.js";

const NOW = Date.parse("2026-11-27T12:00:00Z");

/** A run as a waiting build left it: its last turn's fields still set. */
function run(): ActiveRun {
  return {
    run_id: "20261127T120000000Z-r1",
    source: "fake",
    thread: "o/r#1",
    repo: "o/r",
    title: "t",
    phase: "triaging",
    session_id: "ses_old",
    branch: "abox/issue-1",
    base: "main",
    change: null,
    started_at: "2026-11-27T11:00:00.000Z",
    timeout_at: "2026-11-27T11:30:00.000Z",
    last_idle_ms: 5,
    baseline_idle: 5,
    last_busy_ms: 7,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: true,
    wake_at: "2026-11-27T11:40:00.000Z",
    prompt_queued: false,
  };
}

const FIELDS = ["phase", "session_id", "baseline_idle", "last_idle_ms", "last_busy_ms", "timeout_at", "resume_sent", "wake_at", "prompt_queued", "builders"] as const;

/** A recording daemon: each runtime call, save (the run's turn fields then) and ledger line, in order. */
function rig(active: ActiveRun, builders: number): { d: Deps; steps: unknown[] } {
  const steps: unknown[] = [];
  const fields = (): Record<string, unknown> => Object.fromEntries(FIELDS.filter((key) => key in active).map((key) => [key, active[key]]));
  const d = {
    now: () => NOW,
    config: { limits: { max_builders_per_run: builders } },
    runtime: {
      create: async (body: unknown) => {
        steps.push(["create", body]);
        return { id: "ses_new" };
      },
      session: async ({ id }: { id: string }) => {
        steps.push(["baseline", id]);
        return { id, turns: 42 };
      },
      prompt: async ({ id, text, first }: { id: string; text: string; first: boolean }) => {
        steps.push(["prompt", id, text, first]);
        return {};
      },
    },
    state: { save: () => steps.push(["save", fields()]) },
    ledger: { appendEvent: (event: unknown) => steps.push(["ledger", event]) },
  } as unknown as Deps;
  return { d, steps };
}

function turn(steps: unknown[], over: Partial<Turn> = {}): Turn {
  return {
    phase: "building",
    agent: "lead",
    directory: "/w",
    title: "abox build o/r#1",
    model: { providerID: "p", id: "m" },
    timeoutMs: 60_000,
    builders: true,
    prompt: () => "the prompt",
    ledger: (session) => ({ run_id: "r", ts: "t", stage: "build_started", session }) as never,
    created: (session) => steps.push(["created", session.id]),
    ready: () => steps.push(["ready"]),
    queued: () => steps.push(["queued"]),
    saved: async () => {
      steps.push(["saved"]);
    },
    ...over,
  };
}

test("beginTurn: the session, the turn's fields saved as a build start saved them, the prompt, the second save, the ledger line", async () => {
  const active = run();
  const { d, steps } = rig(active, 3);
  const session = await beginTurn(d, active, turn(steps));
  assert.equal(session.id, "ses_new");
  assert.deepEqual(steps, [
    ["create", { role: "lead", directory: "/w", title: "abox build o/r#1", model: "p/m" }],
    ["created", "ses_new"],
    ["baseline", "ses_new"],
    ["ready"],
    [
      "save",
      {
        phase: "building",
        session_id: "ses_new",
        baseline_idle: 42,
        last_idle_ms: 42,
        last_busy_ms: null,
        timeout_at: new Date(NOW + 60_000).toISOString(),
        resume_sent: false,
        wake_at: null,
        prompt_queued: false,
        builders: 3,
      },
    ],
    ["prompt", "ses_new", "the prompt", true],
    ["queued"],
    [
      "save",
      {
        phase: "building",
        session_id: "ses_new",
        baseline_idle: 42,
        last_idle_ms: 42,
        last_busy_ms: null,
        timeout_at: new Date(NOW + 60_000).toISOString(),
        resume_sent: false,
        wake_at: null,
        prompt_queued: true,
        builders: 3,
      },
    ],
    ["saved"],
    ["ledger", { run_id: "r", ts: "t", stage: "build_started", session: "ses_new" }],
  ]);
});

test("beginTurn: a turn without builders leaves them unset; the prompt is built after the first save", async () => {
  const active = run();
  const { d, steps } = rig(active, 3);
  const prompt = async (): Promise<string> => {
    steps.push(["built"]);
    return "p";
  };
  await beginTurn(d, active, turn(steps, { phase: "triaging", builders: false, prompt }));
  assert.equal("builders" in active, false);
  const names = steps.map((step) => (step as unknown[])[0]);
  assert.deepEqual(names, ["create", "created", "baseline", "ready", "save", "built", "prompt", "queued", "save", "saved", "ledger"]);
});

test("beginTurn: a failed prompt leaves the run saved once, not queued, and writes no ledger line", async () => {
  const active = run();
  const { d, steps } = rig(active, 1);
  (d.runtime as unknown as { prompt: unknown }).prompt = async () => {
    throw new Error("refused");
  };
  await assert.rejects(beginTurn(d, active, turn(steps)), /refused/);
  assert.equal(active.prompt_queued, false);
  assert.deepEqual(steps.map((step) => (step as unknown[])[0]), ["create", "created", "baseline", "ready", "save"]);
});

test("beginTurn: the turn records the harness's instance it started on; one that cannot be asked leaves none", async () => {
  const active = { ...run(), turn_instance: "3" };
  const { d, steps } = rig(active, 1);
  await beginTurn(d, active, turn(steps));
  assert.equal("turn_instance" in active, false, "no health: the last turn's instance is not kept");
  (d.runtime as unknown as { health: unknown }).health = async () => ({ status: "ok", instance: "7" });
  await beginTurn(d, active, turn(steps));
  assert.equal(active.turn_instance, "7");
});
