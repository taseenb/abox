/**
 * The explorer's and the interpreter's ledger lines are no run's stages (as `control` and the reconcile lines): the
 * web's index lists no row for them, and a run's outcome and duration are as without them (Go's history: noRunLine).
 */
import assert from "node:assert/strict";
import { test } from "node:test";

import { Index } from "../src/observe/index.js";
import { parseRunLine } from "./observe-oracle.js";
import { foldLedger, parseLedger } from "./observe-oracle.js";
import { NOW } from "./ledger-fixture.js";
import { makeState, type TestState } from "./observe-state.js";

const open = (state: TestState): Index => new Index({ stateDir: state.stateDir, dir: state.own, now: () => NOW, minSyncMs: 0, retentionDays: () => null });
const line = (o: Record<string, unknown>): string => JSON.stringify(o);

const RUN = "20261101T110000000-bbbbbbbb";
const at = { source: "github", repo: "o/r" };
const runLines = [
  line({ ts: "2026-11-01T11:00:00.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "run_started", title: "t" }),
  line({ ts: "2026-11-01T11:03:01.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "run_finished", outcome: "delivered", cost_total_usd: 0.5 }),
];
const noRunLines = [
  // the interpreter on the run's thread after its end, on a task with no run (run id ""), and a failed read
  line({ ts: "2026-11-01T12:00:00.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "interpret", via: "source", intent: "steer", model: "m", cost_usd: 0.01, ok: true }),
  line({ ts: "2026-11-01T12:01:00.000Z", run_id: "", source: "github", thread: "o/r#9", repo: "", stage: "interpret", via: "source", intent: "question", model: "m", cost_usd: 0.01, ok: true }),
  line({ ts: "2026-11-01T12:02:00.000Z", run_id: "", source: "cli", thread: "o/r#10", repo: "", stage: "interpret", via: "cli", ok: false, why: "not json" }),
  // the explorer: one question answered, one started (its own run ids, no run's end)
  line({ ts: "2026-11-01T12:03:00.000Z", run_id: "20261101T120300000-eeeeeee1", ...at, thread: "o/r#9", stage: "explore_started", model: "m", session: "ses_1" }),
  line({ ts: "2026-11-01T12:04:00.000Z", run_id: "20261101T120300000-eeeeeee1", ...at, thread: "o/r#9", stage: "explore_finished", outcome: "answered" }),
  line({ ts: "2026-11-01T12:05:00.000Z", run_id: "20261101T120500000-eeeeeee2", ...at, thread: "o/r#11", stage: "explore_started", model: "m", session: "ses_2" }),
];
const text = (lines: string[]): string => `${lines.join("\n")}\n`;

test("an explorer's lines and an interpreter's lines are no run line", () => {
  for (const l of noRunLines) assert.equal(parseRunLine(l), null, l);
  for (const l of runLines) assert.notEqual(parseRunLine(l), null, l);
});

test("the index lists no row for the explorer's and the interpreter's lines, and a run's row and detail are as without them", () => {
  const alone = foldLedger(parseLedger(text(runLines)), Math.floor(NOW / 1000));
  assert.equal(alone.length, 1);
  assert.equal(alone[0]?.duration_s, 181);
  assert.deepEqual(foldLedger(parseLedger(text([...runLines, ...noRunLines])), Math.floor(NOW / 1000)), alone, "the oracle (history's fold) agrees");
  const state = makeState({ ledger: text([...runLines, ...noRunLines]) });
  const index = open(state);
  try {
    const rows = index.runs().runs;
    assert.deepEqual(rows, alone);
    assert.equal(index.runs({ outcome: "running" }).runs.length, 0, "nothing reads as running");
    assert.deepEqual(index.detail(RUN)?.stages.map((s) => s.stage), ["run_started", "run_finished"]);
    assert.equal(index.detail(RUN)?.run.duration_s, 181);
    for (const id of ["", "20261101T120300000-eeeeeee1", "20261101T120500000-eeeeeee2"]) assert.equal(index.detail(id), null, id);
  } finally {
    index.close();
    state.cleanup();
  }
});

// a message kept as a steer on a task with no run: its line's run id is ""
const steerNoRun = line({ ts: "2026-11-01T12:06:00.000Z", run_id: "", ...at, thread: "o/r#12", stage: "steer", steers: "queued", comments: [{ id: 5, source: "thread", author: "a" }] });

test("a line with no run id is no run: no row, nothing running, the run as without it", () => {
  assert.equal(parseRunLine(steerNoRun), null);
  const alone = foldLedger(parseLedger(text(runLines)), Math.floor(NOW / 1000));
  assert.deepEqual(foldLedger(parseLedger(text([...runLines, steerNoRun])), Math.floor(NOW / 1000)), alone, "the oracle (history's fold) agrees");
  const state = makeState({ ledger: text([...runLines, steerNoRun]) });
  try {
    const index = open(state);
    assert.deepEqual(index.runs().runs, alone);
    assert.equal(index.runs({ outcome: "running" }).runs.length, 0, "nothing reads as running");
    assert.equal(index.detail(""), null);
    index.close();
  } finally {
    state.cleanup();
  }
});
