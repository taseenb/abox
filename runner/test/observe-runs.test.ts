import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { foldLedger, parseLedger } from "./observe-oracle.js";
import { runDetail, runPaths, runSessions, runStages, runSteps } from "../src/observe/runs.js";
import { parseRunLine, sortEvents } from "./observe-oracle.js";
import {
  R_BLOCKED,
  R_BUDGET,
  R_CORRECTION,
  R_DELIVERED,
  R_NEEDS_INFO,
  R_PRE_04,
  R_RELEASED,
  R_RETRY,
  R_RUNNING,
  sampleEvents,
  sampleLedger,
} from "./ledger-fixture.js";
import { invented } from "./invented.js";

const REPO_ROOT = join(import.meta.dirname, "..", "..");
const NOW = Math.floor(Date.parse("2026-11-03T12:00:00Z") / 1000);

test("the junk a crash or a foreign writer leaves is skipped, never fatal", () => {
  const events = parseLedger(sampleLedger());
  assert.equal(events.length, sampleEvents().length);
  assert.ok(events.every((event) => typeof event.run_id === "string" && typeof event.ts === "string"));
});

test("each outcome folds the way abox history folds it", () => {
  const rows = foldLedger(parseLedger(sampleLedger()), NOW);
  const by = Object.fromEntries(rows.map((row) => [row.run_id, row]));
  assert.equal(by[R_DELIVERED]?.outcome, "delivered");
  assert.equal(by[R_BLOCKED]?.outcome, "blocked");
  assert.equal(by[R_RELEASED]?.outcome, "released");
  assert.equal(by[R_NEEDS_INFO]?.outcome, "needs-info");
  assert.equal(by[R_RUNNING]?.outcome, "running");
  assert.equal(by[R_PRE_04]?.outcome, "answered");
  assert.equal(by[R_CORRECTION]?.kind, "correction");
  assert.equal(by[R_DELIVERED]?.kind, "run");
});

test("the numbers of a delivered run: duration, cost of the closing event, tokens of every session, models, PR", () => {
  const row = foldLedger(parseLedger(sampleLedger()), NOW).find((r) => r.run_id === R_DELIVERED);
  assert.ok(row);
  assert.equal(row.duration_s, 391); // 10:00:00.123 to 10:06:31.000, fractions dropped
  assert.equal(row.cost_usd, 0.31);
  assert.deepEqual(row.tokens, { input: 14500, output: 3200 });
  assert.deepEqual(row.models, ["deepseek/deepseek-flash", "deepseek/flash"]);
  assert.equal(row.change, "acme/web#12");
  assert.equal(row.source, "github");
  assert.equal(row.thread, "acme/web#7");
  assert.equal(row.thread_url, "https://github.com/acme/web/issues/7");
  assert.equal(row.review_rounds, 2);
  assert.equal(row.last_review_verdict, "approve");
  assert.equal(row.trigger, "alice");
  assert.equal(row.day, "2026-11-01");
});

test("an admin's retry names its face: admin (via web|cli); a line that names none, admin", () => {
  const admin = (id: string, trigger: Record<string, unknown>) => ({ ts: "2026-11-01T12:00:00.000Z", run_id: id, source: "github", thread: "acme/web#8", repo: "acme/web", stage: "run_started", trigger });
  const rows = foldLedger(
    parseLedger(
      [
        admin("20261101T120000000-0000aaaa", { kind: "admin", via: "web", author: "" }),
        admin("20261101T120000000-0000bbbb", { kind: "admin", via: "cli", author: "" }),
        admin("20261101T120000000-0000cccc", { kind: "admin", author: "" }),
        admin("20261101T120000000-0000dddd", { kind: "admin", via: "elsewhere", author: "" }),
        admin("20261101T120000000-0000eeee", { author: "" }),
      ]
        .map((line) => JSON.stringify(line))
        .join("\n"),
    ),
    NOW,
  );
  assert.deepEqual(Object.fromEntries(rows.map((row) => [row.run_id.slice(-4), row.trigger])), {
    aaaa: "admin (via web)",
    bbbb: "admin (via cli)",
    cccc: "admin",
    dddd: "admin",
    eeee: null,
  });
});

test("a run still going has lasted until now", () => {
  const row = foldLedger(parseLedger(sampleLedger()), NOW).find((r) => r.run_id === R_RUNNING);
  assert.equal(row?.duration_s, NOW - Math.floor(Date.parse("2026-11-03T11:00:00Z") / 1000));
});

test("a blocked run: first line of the reason, the class, the review limit, and retried when a later run exists", () => {
  const rows = foldLedger(parseLedger(sampleLedger()), NOW);
  const blocked = rows.find((r) => r.run_id === R_BLOCKED);
  assert.equal(blocked?.reason, "tests failed: npm test exited 1");
  assert.equal(blocked?.block_class, "tests");
  assert.equal(blocked?.review_limit, "reached");
  assert.equal(blocked?.retried, true);
  assert.equal(rows.find((r) => r.run_id === R_BUDGET)?.block_class, "budget-run");
  assert.equal(rows.find((r) => r.run_id === R_BUDGET)?.retried, false, "no later run on issue 10");
  assert.equal(rows.find((r) => r.run_id === R_RETRY)?.block_class, null);
});

test("a control character in a reason is scrubbed in the detail, as history scrubs it", () => {
  const events = sortEvents(parseLedger(sampleLedger()).filter((e) => e.run_id === R_BLOCKED));
  const stages = runStages(events);
  const blocked = stages.find((s) => s.stage === "blocked");
  assert.equal(typeof blocked?.fields.reason, "string");
  assert.ok(!/[\u0001]/.test(String(blocked?.fields.reason)));
});

test("the run detail: stages in order, sessions, tests, PR link, review, no caveat for a priced run", () => {
  const events = sortEvents(parseLedger(sampleLedger()).filter((e) => e.run_id === R_DELIVERED));
  const detail = runDetail(events, { available: true, reason: null, records: 3, bytes: 10, truncated: false }, NOW);
  assert.deepEqual(
    detail.stages.map((s) => s.stage),
    ["run_started", "triage_verdict", "build_started", "tests", "delivery", "run_finished"],
  );
  assert.equal(detail.sessions.length, 3);
  assert.equal(detail.tests?.status, "passed");
  assert.deepEqual(detail.tests?.validation, [{ command: "npm test", code: 0, ms: null }], "a command with no time has none");
  assert.deepEqual(detail.steps, []);
  assert.equal(detail.paths, null, "a delivery that lists no paths has none");
  assert.equal(detail.change_url, "https://github.com/acme/web/pull/12");
  assert.deepEqual(detail.review, { rounds: 2, last_verdict: "approve", limit: null });
  assert.equal(detail.caveat, null);
  assert.ok(detail.stages.every((s) => !("run_id" in s.fields) && !("repo" in s.fields) && !("source" in s.fields) && !("thread" in s.fields)));
});

test("a run that handed off: each lead's session has its number in the task, as abox history gives it", () => {
  const line = (stage: string, more: object = {}) => JSON.stringify({ run_id: "h1", ts: "2026-11-10T10:00:00.000Z", source: "github", thread: "o/r#5", repo: "o/r", stage, ...more });
  const detail = (...lines: string[]) => runDetail(lines.map((one) => parseRunLine(one)!), { available: true, reason: null, records: 0, bytes: 0, truncated: false }, NOW);
  const sessions = ["triage", "lead", "builder", "lead"].map((agent, n) => ({ id: `s${n}`, agent, parent: agent === "builder" ? "s1" : null }));
  const handed = detail(line("run_started"), line("rotated", { number: 5, from: "s1" }), line("run_finished", { sessions }));
  assert.deepEqual(handed.sessions.map((one) => one.session), [undefined, 4, undefined, 5]);
  assert.deepEqual(detail(line("run_finished", { sessions })).sessions.map((one) => one.session), [undefined, undefined, undefined, undefined]);
});

test("a stalled run: its stalled lines on the run page, its block class stalled", () => {
  const keys = { run_id: "20261103T110000000Z-stall001", source: "github", thread: "acme/web#9", repo: "acme/web" };
  const line = (ts: string, stage: string, fields: Record<string, unknown> = {}) => JSON.stringify({ ...keys, ts, stage, ...fields });
  const reason = "the run stalled: no agent activity in its building turn since 2026-11-03T11:20:00.000Z (limits.stall_min is 10 min; the agent was nudged once and stayed silent)";
  const events = sortEvents(parseLedger([
    line("2026-11-03T11:00:00Z", "run_started"),
    line("2026-11-03T11:10:00Z", "build_started"),
    line("2026-11-03T11:20:00Z", "stalled", { action: "interrupted", phase: "building", last_activity_at: "2026-11-03T11:09:00.000Z", stall_min: 10 }),
    line("2026-11-03T11:20:30Z", "stalled", { action: "nudged", phase: "building" }),
    line("2026-11-03T11:30:31Z", "stalled", { action: "blocked", phase: "building", last_activity_at: "2026-11-03T11:20:30.000Z", stall_min: 10 }),
    line("2026-11-03T11:30:32Z", "blocked", { reason, class: "stalled" }),
  ].join("\n")));
  const detail = runDetail(events, { available: false, reason: "missing", records: 0, bytes: 0, truncated: false }, NOW);
  assert.deepEqual(detail.stages.filter((s) => s.stage === "stalled").map((s) => s.fields.action), ["interrupted", "nudged", "blocked"]);
  assert.equal(detail.run.outcome, "blocked");
  assert.equal(detail.run.block_class, "stalled");
  assert.equal(detail.run.reason, reason.slice(0, 160));
});

test("a blocked line's class is the run's; an unknown or a missing one is other; its steps are a stage field", () => {
  const keys = { run_id: "20261219T100000000-0c1a5500", source: "github", thread: "acme/web#12", repo: "acme/web" };
  const fold = (blocked: Record<string, unknown>) =>
    runDetail(
      sortEvents(parseLedger([{ ...keys, ts: "2026-12-19T10:00:00Z", stage: "run_started" }, { ...keys, ts: "2026-12-19T10:01:00Z", stage: "blocked", ...blocked }].map((line) => JSON.stringify(line)).join("\n"))),
      { available: false, reason: "missing", records: 0, bytes: 0, truncated: false },
      NOW,
    );
  const recover = "What this means: the provider refused the key.\nRecover: abox secret set opencode/api_key";
  const named = fold({ reason: "tests failed: npm test exited 1", class: "provider-auth", recover });
  assert.equal(named.run.block_class, "provider-auth", "agentd's class, not the reason's");
  assert.equal(named.stages.find((s) => s.stage === "blocked")?.fields.recover, recover);
  assert.equal(fold({ reason: "tests failed: npm test exited 1", class: "<b>made-up</b>" }).run.block_class, "other", "a class abox does not know");
  assert.equal(fold({ reason: "tests failed: npm test exited 1", class: "constructor" }).run.block_class, "other", "no Object.prototype name");
  assert.equal(fold({ reason: "tests failed: npm test exited 1", class: 7 }).run.block_class, "other");
  assert.equal(fold({ reason: "stopped by user" }).run.block_class, "other", "no class");
});

test("a run with an unpriced cost carries the caveat", () => {
  const events = sortEvents(parseLedger(sampleLedger()).filter((e) => e.run_id === R_BUDGET));
  assert.match(runDetail(events, { available: false, reason: "missing", records: 0, bytes: 0, truncated: false }, NOW).caveat ?? "", /without a price/);
});

test("ledger strings are masked at read time as well (a pattern the writer's exact list did not know)", () => {
  const events = parseLedger(
    `${JSON.stringify({ ts: "2026-11-01T10:00:00.000Z", run_id: "x1", source: "github", thread: "o/r#1", repo: "o/r", stage: "blocked", reason: `failed with API_TOKEN=${invented("", 16)}`, cost_total_usd: 0 })}\n`,
  );
  const stage = runStages(events)[0];
  assert.equal(stage?.fields.reason, "failed with API_TOKEN=[MASKED]");
});

// ---- parity with abox history ----
// `abox history` is tested against frozen recordings of ledgers (cli/testdata/golden/box/history): the fold must give
// those rows too.

const GOLDEN = join(REPO_ROOT, "cli", "testdata", "golden", "box");

function recordedStdout(name: string): string {
  const text = readFileSync(join(GOLDEN, "history", `${name}.txt`), "utf8");
  const start = text.indexOf("--- stdout\n") + "--- stdout\n".length;
  return text.slice(start, text.indexOf("--- stderr\n"));
}

// not "sessions": for an object value (the daemon never writes one) abox history lists its values' models and the fold
// lists none
for (const fixture of ["runs", "empty"]) {
  test(`parity: the fold gives abox history's rows for the recorded ledger "${fixture}" (the fields they share)`, () => {
    const ledger = readFileSync(join(GOLDEN, "fixtures", "history", `${fixture}.jsonl`), "utf8");
    const theirs = JSON.parse(recordedStdout(`${fixture}-json`)) as Array<Record<string, unknown>>;
    const ours = foldLedger(parseLedger(ledger), NOW);
    assert.equal(ours.length, theirs.length);
    const SHARED = [
      "run_id",
      "started",
      "source",
      "thread",
      "repo",
      "kind",
      "trigger",
      "outcome",
      "reason",
      "change",
      "duration_s",
      "cost_usd",
      "review_rounds",
      "last_review_verdict",
      "review_limit",
      "models",
      "harness",
    ] as const;
    for (const [i, expected] of theirs.entries()) {
      const mine = ours[i] as unknown as Record<string, unknown>;
      for (const field of SHARED) {
        assert.deepEqual(mine[field], expected[field], `${String(expected.run_id)}.${field}`);
      }
    }
  });
}

test("the reconcile pseudo-run (change_ended events) is no run: abox history and the web UI both leave it out", () => {
  const line = JSON.stringify({ ts: "2026-11-01T09:00:00.000Z", run_id: "reconcile", source: "github", thread: "acme/web#3", repo: "acme/web", stage: "change_ended", status: "MERGED", change: "acme/web#9" });
  assert.equal(foldLedger(parseLedger(`${line}\n`), NOW).length, 0, "the fold, as history's noRunLine (cli/internal/box/ledger_norun.go)");
  assert.equal(parseRunLine(line), null, "the web UI's reader (observe/index.ts) leaves it out");
});

test("a timestamp no clock writes (month 13, second 61) is not a ledger line, and the lines after it still count", () => {
  const bad = JSON.stringify({ ts: "2026-13-45T25:61:61Z", run_id: "x1", source: "github", thread: "o/r#1", repo: "o/r", stage: "run_started" });
  const good = JSON.stringify({ ts: "2026-11-01T10:00:00.000Z", run_id: "x2", source: "github", thread: "o/r#2", repo: "o/r", stage: "run_started" });
  const events = parseLedger(`${bad}\n${good}\n`);
  assert.deepEqual(events.map((e) => e.run_id), ["x2"]);
  assert.ok(Number.isFinite(foldLedger(events, NOW)[0]?.duration_s ?? Number.NaN));
});

test("a blocked event with no reason has reason null, as abox history says; one that starts with a line break has an empty one", () => {
  const ev = (reason?: string) => ({ ts: "2026-11-01T10:00:00.000Z", run_id: "r", source: "github", thread: "o/r#1", repo: "o/r", stage: "blocked", ...(reason === undefined ? {} : { reason }) });
  assert.equal(foldLedger([ev()], NOW)[0]?.reason, null);
  assert.equal(foldLedger([ev("")], NOW)[0]?.reason, null);
  assert.equal(foldLedger([ev("\nsecond line")], NOW)[0]?.reason, "");
  assert.equal(foldLedger([ev("first\nsecond")], NOW)[0]?.reason, "first");
});

test("what a forged ledger can make us serve is bounded: at most 200 stages, none with fields above 4 KB", () => {
  const many = Array.from({ length: 500 }, (_, i) => ({ ts: `2026-11-01T10:${String(Math.floor(i / 60)).padStart(2, "0")}:${String(i % 60).padStart(2, "0")}.000Z`, run_id: "r", source: "github", thread: "o/r#1", repo: "o/r", stage: "tests", note: "x".repeat(400) }));
  const big = { ts: "2026-11-01T12:00:00.000Z", run_id: "r", source: "github", thread: "o/r#1", repo: "o/r", stage: "tests", ...Object.fromEntries(Array.from({ length: 40 }, (_, i) => [`k${i}`, "y".repeat(400)])) };
  const stages = runStages(sortEvents([...many, big]));
  assert.equal(stages.length, 200);
  assert.ok(stages.every((s) => JSON.stringify(s.fields).length <= 4096 + 100));
  const huge = runStages([big as never]);
  assert.deepEqual(Object.keys(huge[0]?.fields ?? {}), ["truncated"]);
});

test("a waiting run folds as waiting with its reason, as abox history does, until it builds", () => {
  const lines = [
    { ts: "2026-11-01T10:00:00.000Z", run_id: "w", source: "github", thread: "o/r#2", repo: "o/r", stage: "run_started" },
    { ts: "2026-11-01T10:01:00.000Z", run_id: "w", source: "github", thread: "o/r#2", repo: "o/r", stage: "build_waiting", reason: "run #1 is changing `src/api`", blocker: 1 },
  ];
  const waiting = foldLedger(parseLedger(lines.map((line) => JSON.stringify(line)).join("\n")), NOW)[0];
  assert.equal(waiting?.outcome, "waiting");
  assert.equal(waiting?.reason, "run #1 is changing `src/api`");
  const started = [...lines, { ts: "2026-11-01T10:09:00.000Z", run_id: "w", source: "github", thread: "o/r#2", repo: "o/r", stage: "build_started" }];
  const running = foldLedger(parseLedger(started.map((line) => JSON.stringify(line)).join("\n")), NOW)[0];
  assert.equal(running?.outcome, "running");
  assert.equal(running?.reason, null);
});

test("a run's lists: steps paired start to end, a shortcut's end alone, one still going; paths bounded; spans and token kinds", () => {
  const at = (n: number, stage: string, extra: Record<string, unknown>) => ({ ts: `2026-11-18T10:00:${String(n).padStart(2, "0")}.000Z`, run_id: "r", source: "github", thread: "o/r#1", repo: "o/r", stage, ...extra });
  const events = sortEvents([
    at(1, "step", { step: "export", phase: "start" }),
    at(2, "step", { step: "export", phase: "end", ms: 1000, outcome: "ok" }),
    at(3, "step", { step: "tests", phase: "end", outcome: "skipped" }),
    at(4, "step", { step: "push", phase: "start" }),
    at(5, "step", { phase: "end" }),
    at(6, "delivery", { status: "delivered", paths: ["a.ts", 7, "b\u0001.ts"], paths_more: 3, sessions: [{ id: "s1", agent: "lead", parent: null, model: "p/m", variant: "high", started_at: "2026-11-18T10:00:00.000Z", ended_at: "nope", cost_usd: 0.1, tokens: { input: 1, output: 2 } }] }),
  ]);
  assert.deepEqual(runSteps(events), [
    { step: "export", started: "2026-11-18T10:00:01.000Z", ended: "2026-11-18T10:00:02.000Z", ms: 1000, outcome: "ok" },
    { step: "tests", started: null, ended: "2026-11-18T10:00:03.000Z", ms: null, outcome: "skipped" },
    { step: "push", started: "2026-11-18T10:00:04.000Z", ended: null, ms: null, outcome: null },
  ]);
  assert.deepEqual(runPaths(events), { list: ["a.ts", "b?.ts"], more: 3 });
  const [session] = runSessions(events);
  assert.deepEqual([session?.variant, session?.started_at, session?.ended_at], ["high", "2026-11-18T10:00:00.000Z", null], "a malformed time is none");
  assert.deepEqual(session?.tokens, { input: 1, output: 2, reasoning: 0, cache_read: 0, cache_write: 0 }, "a kind the line lacks is 0");
  const stages = runStages(events);
  assert.deepEqual(stages.map((s) => s.stage), ["delivery"]);
  assert.deepEqual(Object.keys(stages[0]?.fields ?? {}), ["status"]);

  const forged = sortEvents([
    ...Array.from({ length: 300 }, (_, i) => at(1, "step", { step: `s${i}`, phase: "start" })),
    at(2, "delivery", { status: "delivered", paths: Array.from({ length: 250 }, (_, i) => `f${i}`) }),
  ]);
  assert.equal(runSteps(forged).length, 200);
  assert.deepEqual([runPaths(forged)?.list.length, runPaths(forged)?.more], [200, 50]);
});

test("a change's high-risk and security-sensitive files, and who approved the push; a held run names them on its paused line", () => {
  const at = (n: number, stage: string, extra: Record<string, unknown>) => ({ ts: `2026-12-27T10:00:0${n}.000Z`, run_id: "r", source: "s", thread: "o/r#1", repo: "o/r", stage, ...extra });
  const trail = { available: true, reason: null, records: 0, bytes: 0, truncated: false } as const;
  const diff = { files: 2, added: 3, removed: 1, stored: true };
  const held = runDetail([at(1, "run_started", {}), at(2, "paused", { reason: "push", guarded: ["ci/a.yml", 7, "ci/\u0001b.yml"], guarded_more: 2, diff })], trail, NOW);
  assert.deepEqual([held.run.outcome, held.run.reason], ["paused", "push"]);
  assert.deepEqual(held.guarded, { list: ["ci/a.yml", "ci/?b.yml"], more: 2 });
  assert.deepEqual([held.high_risk, held.approved_by], [null, null]);
  assert.deepEqual(held.run.diff, diff, "the person can read the change before the approval");
  assert.ok(!("guarded" in (held.stages.at(-1)?.fields ?? {})), "the detail has the list");

  for (const stage of ["delivery", "correction_delivery"]) {
    const sent = runDetail([at(1, stage, { high_risk: ["package.json"], high_risk_more: 1, guarded: ["ci/a.yml"], approved_by: "ali\u0007ce" })], trail, NOW);
    assert.deepEqual(sent.high_risk, { list: ["package.json"], more: 1 });
    assert.deepEqual([sent.guarded, sent.approved_by], [{ list: ["ci/a.yml"], more: 0 }, "ali?ce"]);
  }
  assert.equal(held.approves, null);
  const pushed = runDetail([at(1, "run_started", { approves: "r-held" }), at(2, "blocked", { reason: "the push failed", class: "push" })], trail, NOW);
  assert.deepEqual([pushed.approves, pushed.run.block_class], ["r-held", "push"]);
  const plain = runDetail([at(1, "delivery", { paths: ["a.ts"] }), at(2, "paused", { reason: "budget", guarded: ["no"] })], trail, NOW);
  assert.deepEqual([plain.high_risk, plain.guarded, plain.approved_by], [null, null, null]);
});
