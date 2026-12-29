import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

import { StateStore, emptyState, runTimes, type ActiveRun, type PendingMention } from "../src/state.js";

function tmp(t: { after: (fn: () => void) => void }): string {
  const dir = mkdtempSync(join(tmpdir(), "abox-state-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return join(dir, "state.json");
}

function pending(overrides: Partial<PendingMention> = {}): PendingMention {
  return {
    source: "github",
    thread: "o/r#4",
    repo: "o/r",
    item: "o/r#issue:900",
    item_thread: "o/r#4",
    ref: "900",
    author: "alice",
    message: "please also add tests",
    reply_to: "issue:4",
    queued_at: "2026-11-01T10:00:00.000Z",
    ...overrides,
  };
}

function activeRun(overrides: Partial<ActiveRun> = {}): ActiveRun {
  return {
    run_id: "run-1",
    source: "github",
    thread: "o/r#1",
    repo: "o/r",
    number: 1,
    title: "Add a feature",
    phase: "building",
    session_id: "ses_1",
    branch: "agent/issue-1-add-a-feature",
    base: "main",
    change: null,
    started_at: "2026-11-01T10:00:00.000Z",
    timeout_at: "2026-11-01T11:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    ...overrides,
  };
}

test("an empty state carries empty mention bookkeeping", () => {
  const state = emptyState();
  assert.deepEqual(state.mentions, { processed: {}, pending: [], throttle: {} });
});

test("mention bookkeeping and the run trigger survive a restart", (t) => {
  const store = new StateStore(tmp(t));
  const state = emptyState();
  state.mentions.processed["github:o/r#issue:11"] = "2026-11-01T09:30:00.000Z";
  state.mentions.pending.push(pending());
  state.mentions.throttle["github:o/r#4"] = "2026-11-01T09:45:00.000Z";
  state.runs = [activeRun({
    trigger: {
      item: "o/r#inline:11",
      ref: "11",
      location: { path: "src/a.ts", line: 3 },
      author: "alice",
      message: "rename it",
      reply_to: "pull:101",
    },
    cost_prior_usd: 0.0123,
    last_progress_at: "2026-11-01T10:05:00.000Z",
  })];
  store.save(state);

  const loaded = store.load();

  assert.deepEqual(loaded.mentions, state.mentions);
  assert.deepEqual(loaded.runs[0]?.trigger, state.runs[0]?.trigger);
  assert.equal(loaded.runs[0]?.cost_prior_usd, 0.0123);
  assert.equal(loaded.runs[0]?.last_progress_at, "2026-11-01T10:05:00.000Z");
});

test("the state schema version is not bumped by the mention fields", (t) => {
  const file = tmp(t);
  new StateStore(file).save(emptyState());
  assert.equal(JSON.parse(readFileSync(file, "utf8")).schema_version, 1);
});

test("malformed bookkeeping entries are dropped, well-formed ones kept", (t) => {
  const file = tmp(t);
  const raw = {
    ...emptyState(),
    mentions: {
      processed: { "github:o/r#issue:1": "2026-11-01T09:00:00.000Z", "github:o/r#issue:2": 7 },
      pending: [pending(), { repo: "o/r", source: "github" }, "junk", pending({ ref: 5 as never })],
      throttle: { "github:o/r#4": "2026-11-01T09:00:00.000Z", "github:o/r#5": false },
      refusals: [{ at: "2026-11-01T09:00:00.000Z", person: "github:Bob", name: "bob", thread: "o/r#4", repo: "o/r", extra: 1 }, { at: "soon", person: "github:x", name: "x", thread: "o/r#5" }, "junk"],
    },
  };
  writeFileSync(file, JSON.stringify(raw));

  const loaded = new StateStore(file).load();

  assert.deepEqual(Object.keys(loaded.mentions.processed), ["github:o/r#issue:1"]);
  assert.deepEqual(loaded.mentions.pending.map((entry) => entry.ref), ["900"]);
  assert.deepEqual(Object.keys(loaded.mentions.throttle), ["github:o/r#4"]);
  assert.deepEqual(loaded.mentions.refusals, [{ at: "2026-11-01T09:00:00.000Z", person: "github:Bob", name: "bob", thread: "o/r#4", repo: "o/r" }], "a refusal's unknown fields go");
});

test("a run trigger with no ref loads with none; a ref that is not text is malformed", (t) => {
  const file = tmp(t);
  const given = { item: "o/r#issue:9", author: "alice", message: "go", reply_to: "issue:4" };
  writeFileSync(file, JSON.stringify({ ...emptyState(), runs: [{ ...activeRun(), trigger: given }] }));
  assert.equal(new StateStore(file).load().runs[0]?.trigger?.ref, undefined);
  writeFileSync(file, JSON.stringify({ ...emptyState(), runs: [{ ...activeRun(), trigger: { ...given, ref: 9 } }] }));
  assert.throws(() => new StateStore(file).load(), /state\.runs\[0\]\.trigger is malformed/);
});

test("a malformed run trigger is a corrupt state, not a silent drop", (t) => {
  const file = tmp(t);
  writeFileSync(
    file,
    JSON.stringify({ ...emptyState(), runs: [{ ...activeRun(), trigger: { item: "i", ref: 5, author: "a", message: "" } }] }),
  );
  assert.throws(() => new StateStore(file).load(), /state\.runs\[0\]\.trigger/);
});

test("the run's progress and activity stamps, output high-water and stall survive a restart; nonsense is dropped", (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = store.load();
  const stall = { at: "2026-11-01T10:20:00.000Z", interrupted: true };
  state.runs = [activeRun({ last_progress_at: "2026-11-01T10:07:00.000Z", output_tokens: 1234, last_activity_at: "2026-11-01T10:08:00.000Z", stall })];
  store.save(state);
  const kept = new StateStore(file).load().runs[0];
  assert.equal(kept?.last_progress_at, "2026-11-01T10:07:00.000Z");
  assert.equal(kept?.output_tokens, 1234);
  assert.equal(kept?.last_activity_at, "2026-11-01T10:08:00.000Z");
  assert.deepEqual(kept?.stall, stall, "a flagged interrupt survives a restart: its outcome still starts the nudge");

  const raw = JSON.parse(readFileSync(file, "utf8"));
  raw.runs[0].last_progress_at = "a while ago";
  raw.runs[0].output_tokens = -5;
  raw.runs[0].last_activity_at = 1733826000000;
  raw.runs[0].stall = { at: "2026-11-01T10:20:00.000Z", nudged_at: "soon" };
  writeFileSync(file, JSON.stringify(raw));
  const dropped = new StateStore(file).load().runs[0];
  assert.equal(dropped?.last_progress_at, undefined);
  assert.equal(dropped?.output_tokens, undefined);
  assert.equal(dropped?.last_activity_at, undefined);
  assert.equal(dropped?.stall, undefined);
  for (const bad of ["stalled", { at: "2026-11-01T10:20:00.000Z", interrupted: "yes" }, { interrupted: true }]) {
    raw.runs[0].stall = bad;
    writeFileSync(file, JSON.stringify(raw));
    assert.equal(new StateStore(file).load().runs[0]?.stall, undefined, JSON.stringify(bad));
  }
});

test("status.json's run times: the start, the last progress and the last activity, each the start until known", () => {
  const started_at = "2026-11-01T10:00:00.000Z";
  assert.deepEqual(runTimes({ started_at }), { started_at, last_progress_at: started_at, last_activity_at: started_at });
  assert.deepEqual(runTimes({ started_at, last_progress_at: "2026-11-01T10:07:00.000Z", last_activity_at: "2026-11-01T10:08:00.000Z" }),
    { started_at, last_progress_at: "2026-11-01T10:07:00.000Z", last_activity_at: "2026-11-01T10:08:00.000Z" });
});

test("the review record survives a save and load, and a malformed one is dropped", (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = emptyState();
  state.runs = [activeRun({ review: { rounds: 2, lastVerdict: "changes_requested", blockingIds: ["a", "b"], blocking: [], repeated: true } })];
  store.save(state);
  assert.deepEqual(store.load().runs[0]?.review, { rounds: 2, lastVerdict: "changes_requested", blockingIds: ["a", "b"], blocking: [], repeated: true });

  const bad: unknown[] = [
    { rounds: -1, lastVerdict: null, blockingIds: [], blocking: [], repeated: false },
    { rounds: 1.5, lastVerdict: null, blockingIds: [], blocking: [], repeated: false },
    { rounds: 1, lastVerdict: "maybe", blockingIds: [], blocking: [], repeated: false },
    { rounds: 1, lastVerdict: "approve", blockingIds: [1], blocking: [], repeated: false },
    { rounds: 1, lastVerdict: "approve", blockingIds: [], blocking: [], repeated: "no" },
    { rounds: 1, lastVerdict: "approve", blockingIds: [], repeated: false },
    { rounds: 1, lastVerdict: "approve", blockingIds: [], blocking: [{ id: 3 }], repeated: false },
    "approve",
    [],
  ];
  for (const review of bad) {
    const raw = JSON.parse(readFileSync(file, "utf8"));
    raw.runs[0].review = review;
    writeFileSync(file, JSON.stringify(raw));
    const loaded = store.load();
    assert.ok(loaded.runs[0], "the run itself is kept");
    assert.equal(loaded.runs[0].review, undefined, JSON.stringify(review));
  }
});

test("a run with no review loads with none", (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = emptyState();
  state.runs = [activeRun()];
  store.save(state);
  assert.equal("review" in (store.load().runs[0] ?? {}), false);
});

const LIMIT_RECORD = {
  steered_at: "2026-11-02T10:00:00.000Z",
  rounds: 2,
  children: 3,
  ticks: 1,
  reason: "rounds",
  findings: [{ id: "a", severity: "blocking", file: "a.ts", line: 3, message: "m" }],
};

test("the review-limit record survives a save and load; a malformed one is dropped, the run kept", (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = emptyState();
  state.runs = [activeRun({ review_limit: { ...LIMIT_RECORD, reason: "rounds", stopped: true } as never })];
  store.save(state);
  assert.deepEqual(store.load().runs[0]?.review_limit, { ...LIMIT_RECORD, stopped: true });

  const bad: unknown[] = [
    { ...LIMIT_RECORD, steered_at: "yesterday" },
    { ...LIMIT_RECORD, rounds: -1 },
    { ...LIMIT_RECORD, children: 1.5 },
    { ...LIMIT_RECORD, ticks: "1" },
    { ...LIMIT_RECORD, reason: "because" },
    { ...LIMIT_RECORD, findings: [{ id: 1 }] },
    { ...LIMIT_RECORD, findings: "none" },
    { ...LIMIT_RECORD, stopped: "yes" },
    { ...LIMIT_RECORD, reached: 1 },
    "steered",
    [],
  ];
  for (const record of bad) {
    const raw = JSON.parse(readFileSync(file, "utf8"));
    raw.runs[0].review_limit = record;
    writeFileSync(file, JSON.stringify(raw));
    const loaded = store.load();
    assert.ok(loaded.runs[0], "the run itself is kept");
    assert.equal(loaded.runs[0].review_limit, undefined, JSON.stringify(record));
  }
});

test("the steer-failure counter survives a save and load; a nonsense one is dropped", (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = emptyState();
  state.runs = [activeRun({ review_steer_failures: 2 })];
  store.save(state);
  assert.equal(store.load().runs[0]?.review_steer_failures, 2);
  for (const bad of [-1, 1.5, "2", null]) {
    const raw = JSON.parse(readFileSync(file, "utf8"));
    raw.runs[0].review_steer_failures = bad;
    writeFileSync(file, JSON.stringify(raw));
    assert.equal(store.load().runs[0]?.review_steer_failures, undefined, JSON.stringify(bad));
  }
});

test("a save keeps the state before it as state.json.prev; a corrupt state.json falls back to it with one error line", (t) => {
  const file = tmp(t);
  const lines: Record<string, unknown>[] = [];
  const store = new StateStore(file, (entry) => lines.push(entry));
  const first = { ...emptyState(), last_repo: "o/first" };
  store.save(first);
  assert.equal(readFileSync(file, "utf8").includes("o/first"), true);
  assert.throws(() => readFileSync(`${file}.prev`), /ENOENT/, "the first save has nothing before it");
  store.save({ ...emptyState(), last_repo: "o/second" });
  assert.equal(JSON.parse(readFileSync(`${file}.prev`, "utf8")).last_repo, "o/first", ".prev is the previous content");
  assert.deepEqual(readdirSync(dirname(file)).sort(), ["state.json", "state.json.prev"], "no temporary file left");

  writeFileSync(file, '{"schema_version": 1, "runs": [');
  const fallen = new StateStore(file, (entry) => lines.push(entry));
  assert.equal(fallen.load().last_repo, "o/first");
  assert.equal(lines.length, 1);
  assert.equal(lines[0]?.level, "error");
  assert.match(String(lines[0]?.msg), /state\.json\.prev/);
  // the next save does not link the corrupt file over the good .prev
  fallen.save({ ...emptyState(), last_repo: "o/third" });
  assert.equal(JSON.parse(readFileSync(`${file}.prev`, "utf8")).last_repo, "o/first");
  assert.equal(new StateStore(file).load().last_repo, "o/third");
});

test("both state files corrupt: the load throws naming both; only .prev present: it is used", (t) => {
  const file = tmp(t);
  writeFileSync(file, "not json");
  writeFileSync(`${file}.prev`, "{]");
  assert.throws(() => new StateStore(file).load(), /state\.json is corrupt .*state\.json\.prev: /);
  rmSync(file);
  writeFileSync(`${file}.prev`, JSON.stringify({ ...emptyState(), last_repo: "o/prev" }));
  assert.equal(new StateStore(file).load().last_repo, "o/prev");
  rmSync(`${file}.prev`);
  assert.equal(new StateStore(file).load().last_repo, null, "neither: a first start");
});

test("a save of an unchanged state writes nothing; a change is written", async (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = { ...emptyState(), last_repo: "o/a" };
  store.save(state);
  const first = readFileSync(file, "utf8");
  await new Promise((resolve) => setTimeout(resolve, 5));
  store.save(state);
  assert.equal(readFileSync(file, "utf8"), first, "updated_at not moved: nothing written");
  assert.deepEqual(readdirSync(dirname(file)), ["state.json"], "no .prev made by a skipped save");
  state.last_repo = "o/b";
  store.save(state);
  assert.equal(JSON.parse(readFileSync(file, "utf8")).last_repo, "o/b");
  assert.equal(JSON.parse(readFileSync(`${file}.prev`, "utf8")).last_repo, "o/a");
});

test("a save stringifies the state once, and the file carries the new updated_at", async (t) => {
  const file = tmp(t);
  const store = new StateStore(file);
  const state = { ...emptyState(), last_repo: "o/a" };
  const stringify = JSON.stringify;
  let calls = 0;
  JSON.stringify = ((...args: Parameters<typeof stringify>) => {
    calls += 1;
    return stringify(...args);
  }) as typeof JSON.stringify;
  const counted = (fn: () => void): number => {
    calls = 0;
    try {
      fn();
    } finally {
      JSON.stringify = stringify;
    }
    return calls;
  };
  store.save(state);
  state.last_repo = "o/b";
  const before = state.updated_at;
  await new Promise((resolve) => setTimeout(resolve, 5));
  assert.equal(counted(() => store.save(state)), 1, "a changed state after a save: one stringify");
  const written = JSON.parse(readFileSync(file, "utf8")) as { updated_at: string; last_repo: string };
  assert.notEqual(written.updated_at, before);
  assert.equal(written.updated_at, state.updated_at);
  assert.equal(readFileSync(file, "utf8"), `${stringify(state, null, 2)}\n`, "the file is the state as it is now");
  const text = readFileSync(file, "utf8");
  store.save(state);
  assert.equal(readFileSync(file, "utf8"), text, "the same state again: nothing written");
});

test("each repository's changes mark survives a restart; a mark that is not a time is dropped", (t) => {
  const file = tmp(t);
  writeFileSync(file, JSON.stringify({ ...emptyState(), changes_seen: { "o/a": "2026-11-22T11:00:00.000Z", "o/b": "soon", "o/c": 3 } }));
  assert.deepEqual(new StateStore(file).load().changes_seen, { "o/a": "2026-11-22T11:00:00.000Z" });
  writeFileSync(file, JSON.stringify(emptyState()));
  assert.equal(new StateStore(file).load().changes_seen, undefined, "absent before the first pass");
});

test("who was told where loads as its well-formed marks; a thread's own marks are gone", (t) => {
  const file = tmp(t);
  const raw = {
    ...emptyState(),
    mentions: {
      ...emptyState().mentions,
      told: [{ thread: "github:o/r#1", person: "github:mallory", extra: 1 }, { thread: "" }, "junk", { thread: "chat:C1/1" }, { thread: "github:o/r#2", person: 7 }, { thread: "github:o/r#3", person: "" }],
    },
    threads: { "github:o/r#1": { state: "idle", rounds: 0, refused: ["github:mallory"], unlinked: true } },
  };
  writeFileSync(file, JSON.stringify(raw));
  const loaded = new StateStore(file).load();
  assert.deepEqual(loaded.mentions.told, [{ thread: "github:o/r#1", person: "github:mallory" }, { thread: "chat:C1/1" }]);
  assert.deepEqual(loaded.threads["github:o/r#1"], { state: "idle", rounds: 0 }, "a thread record keeps no marks");
});

test("a thread whose stored state is none of a task's loads as idle, with the rest of its record", (t) => {
  const file = tmp(t);
  const threads = { "github:o/r#3": { state: "asleep", rounds: 1, repo: "o/r" }, "github:o/r#4": { state: "cancelled", rounds: 1, repo: "o/r" } };
  writeFileSync(file, JSON.stringify({ ...emptyState(), threads }));
  const loaded = new StateStore(file).load().threads;
  assert.deepEqual(Object.values(loaded).map((record) => [record.state, record.rounds]), [["idle", 1], ["cancelled", 1]]);
});
