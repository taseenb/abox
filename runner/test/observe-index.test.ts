import assert from "node:assert/strict";
import { appendFileSync, chmodSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";

import { BadQuery, Index, INDEX_VERSION, phrase } from "../src/observe/index.js";
import { resolveRun } from "../src/observe/run-id.js";
import { foldLedger, parseLedger } from "./observe-oracle.js";
import { NOW, R_BLOCKED, R_BUDGET, R_CORRECTION, R_DELIVERED, R_NEEDS_INFO, R_PRE_04, R_RELEASED, R_RETRY, R_RUNNING, sampleEvents, sampleLedger } from "./ledger-fixture.js";
import { makeState, sampleState, SECRET, type TestState } from "./observe-state.js";


const open = (state: TestState, extra: { retentionDays?: number | null } = {}): Index =>
  new Index({ stateDir: state.stateDir, dir: state.own, now: () => NOW, minSyncMs: 0, retentionDays: () => extra.retentionDays ?? 30 });

async function withState(work: (state: TestState, index: Index) => void | Promise<void>): Promise<void> {
  const state = await sampleState();
  const index = open(state);
  try {
    await work(state, index);
  } finally {
    index.close();
    state.cleanup();
  }
}

test("runs: newest first, every field of a row, running runs lasting until now", () =>
  withState((_state, index) => {
    const page = index.runs();
    assert.equal(page.next, null);
    assert.deepEqual(
      page.runs.map((r) => r.run_id),
      [R_RUNNING, R_NEEDS_INFO, R_BUDGET, R_RELEASED, R_CORRECTION, R_RETRY, R_BLOCKED, R_DELIVERED, R_PRE_04],
    );
    assert.equal(page.runs.length, 9);
    const running = page.runs.find((r) => r.run_id === R_RUNNING);
    assert.equal(running?.outcome, "running");
    assert.equal(running?.duration_s, 3600, "11:00 to the injected now of 12:00");
    const delivered = page.runs.find((r) => r.run_id === R_DELIVERED);
    assert.equal(delivered?.cost_usd, 0.31);
    assert.equal(delivered?.retried, false);
    assert.equal(page.runs.find((r) => r.run_id === R_BLOCKED)?.retried, true);
  }));

test("the index's rows are the fold's rows: the retried flag and every field, with the pure fold as the oracle", () =>
  withState((_state, index) => {
    const oracle = foldLedger(parseLedger(sampleLedger()), Math.floor(NOW / 1000)).reverse();
    assert.deepEqual(index.runs({ limit: 200 }).runs, oracle);
  }));

test("runs: filters by repo, thread, outcome, kind, date and text", () =>
  withState((_state, index) => {
    assert.equal(index.runs({ repo: "acme/web" }).runs.length, 9);
    assert.equal(index.runs({ repo: "other/none" }).runs.length, 0);
    assert.deepEqual(index.runs({ thread: "acme/web#8" }).runs.map((r) => r.run_id).sort(), ["20261101T110000000-bbbbbbbb", "20261101T120000000-cccccccc", "20261101T130000000-dddddddd"].sort());
    assert.deepEqual(index.runs({ outcome: "blocked" }).runs.map((r) => r.run_id).sort(), [R_BLOCKED, R_BUDGET].sort());
    assert.equal(index.runs({ kind: "correction" }).runs.length, 1);
    assert.equal(index.runs({ from: "2026-11-02", to: "2026-11-03" }).runs.length, 2);
    assert.deepEqual(index.runs({ q: "NPM TEST" }).runs.map((r) => r.run_id), [R_BLOCKED]);
    assert.deepEqual(index.runs({ q: "bob" }).runs.map((r) => r.run_id), [R_RETRY]);
  }));

test("runs: cursor pagination is stable for every sort and ends on a null cursor", () =>
  withState((_state, index) => {
    for (const sort of ["-started", "started", "-cost", "cost", "-duration", "duration"] as const) {
      const seen: string[] = [];
      let cursor: string | undefined;
      for (let pages = 0; pages < 20; pages += 1) {
        const page = index.runs({ sort, limit: 2, ...(cursor ? { cursor } : {}) });
        seen.push(...page.runs.map((r) => r.run_id));
        if (page.next === null) break;
        cursor = page.next;
      }
      assert.equal(seen.length, 9, `${sort}: every run once`);
      assert.equal(new Set(seen).size, 9, `${sort}: no run twice`);
    }
    assert.equal(index.runs({ sort: "-cost" }).runs[0]?.run_id, R_BUDGET, "highest cost first");
    assert.equal(index.runs({ sort: "duration" }).runs[0]?.run_id, R_NEEDS_INFO, "shortest first: 30 seconds");
  }));

test("runs: a bad cursor, sort or limit is a BadQuery, and limit is capped at 200", () =>
  withState((_state, index) => {
    assert.throws(() => index.runs({ cursor: "!!!" }), BadQuery);
    const cursor = index.runs({ limit: 1 }).next as string;
    assert.throws(() => index.runs({ cursor, sort: "-cost" }), BadQuery, "a cursor belongs to its sort");
    assert.throws(() => index.runs({ sort: "nope" as never }), BadQuery);
    assert.throws(() => index.runs({ limit: 0 }), BadQuery);
    assert.equal(index.runs({ limit: 100000 }).runs.length, 9, "capped, not an error");
  }));

test("detail: the stages, and a trail that is there, missing or removed by retention", () =>
  withState((state, index) => {
    const delivered = index.detail(R_DELIVERED);
    assert.ok(delivered);
    assert.equal(delivered.trail.available, true);
    assert.ok(delivered.trail.records > 10);
    assert.equal(delivered.trail.truncated, false);
    const missing = index.detail(R_BUDGET);
    assert.deepEqual({ available: missing?.trail.available, reason: missing?.trail.reason }, { available: false, reason: "missing" });
    const strict = open(state, { retentionDays: 1 });
    try {
      assert.equal(strict.detail(R_BUDGET)?.trail.reason, "retention");
    } finally {
      strict.close();
    }
    assert.equal(index.detail("nope"), null);
  }));

test("trail: records of a run in order, filtered by session and kind, paged by n", () =>
  withState((_state, index) => {
    const all = index.trail(R_DELIVERED, { limit: 200 });
    assert.ok(all);
    const ns = all.records.map((r) => r.n);
    assert.deepEqual(ns, [...ns].sort((a, b) => a - b));
    assert.ok(all.records.some((r) => r.kind === "tool"));
    assert.ok(all.records.some((r) => r.kind === "assistant"));
    const tools = index.trail(R_DELIVERED, { kind: "tool", limit: 200 });
    assert.ok(tools && tools.records.length > 0 && tools.records.every((r) => r.kind === "tool"));
    const session = all.records.find((r) => r.agent === "builder")?.session as string;
    const builder = index.trail(R_DELIVERED, { session, limit: 200 });
    assert.ok(builder && builder.records.length > 0 && builder.records.every((r) => r.session === session));

    const seen: number[] = [];
    let cursor: string | undefined;
    for (let pages = 0; pages < 100; pages += 1) {
      const page = index.trail(R_DELIVERED, { limit: 5, ...(cursor ? { cursor } : {}) });
      assert.ok(page);
      seen.push(...page.records.map((r) => r.n));
      if (page.next === null) break;
      cursor = page.next;
    }
    assert.deepEqual(seen, ns, "the pages add up to the whole trail, no record twice");
    assert.equal(index.trail("nope"), null);
    assert.throws(() => index.trail(R_DELIVERED, { cursor: "x" }), BadQuery);
  }));

test("trail and search: a query is always one quoted phrase, so punctuation and FTS words are not syntax", () =>
  withState((_state, index) => {
    assert.equal(phrase('a "b" c'), '"a ""b"" c" *');
    assert.throws(() => phrase("   "), BadQuery);
    for (const q of ["uth.t", "AND", "(", '"', "a OR b", "x*", "-y", "NEAR(a b)", "col:val", "***", "…", "a'b"]) {
      assert.doesNotThrow(() => index.search({ q }), `search ${JSON.stringify(q)}`);
      assert.doesNotThrow(() => index.trail(R_DELIVERED, { q }), `trail ${JSON.stringify(q)}`);
    }
    const hits = index.search({ q: "readme" });
    assert.ok(hits.hits.length > 0);
    assert.ok(index.search({ q: "READM" }).hits.length > 0, "a prefix of a word finds it");
    assert.equal(index.search({ q: "zzzzqqq" }).hits.length, 0);
  }));

test("search: hits carry the run, session, kind, tool name and a bounded snippet; filters and paging work", () =>
  withState((_state, index) => {
    const found = index.search({ q: "git", limit: 3 });
    assert.ok(found.hits.length > 0);
    for (const hit of found.hits) {
      assert.match(hit.run_id, /^20261101/);
      assert.ok(hit.snippet.length > 0 && hit.snippet.length <= 200);
      assert.equal(typeof hit.session, "string");
    }
    assert.equal(index.search({ q: "git", repo: "none/none" }).hits.length, 0);
    assert.ok(index.search({ q: "git", kind: "tool" }).hits.every((h) => h.kind === "tool" && h.name !== null));
    const all: string[] = [];
    let cursor: string | undefined;
    for (let pages = 0; pages < 100; pages += 1) {
      const page = index.search({ q: "git", limit: 4, ...(cursor ? { cursor } : {}) });
      all.push(...page.hits.map((h) => `${h.run_id}:${h.n}`));
      if (page.next === null) break;
      cursor = page.next;
    }
    assert.equal(new Set(all).size, all.length, "no hit twice");
    assert.equal(all.length, index.search({ q: "git", limit: 200 }).hits.length);
  }));

test("a synthetic Memory record has no text, so nothing can find it; masked values are not in the index", () =>
  withState((state, index) => {
    const text = readFileSync(join(state.stateDir, "trails", `${R_DELIVERED}.jsonl`), "utf8");
    assert.ok(!text.includes(SECRET));
    assert.equal(index.search({ q: "Hindsight" }).hits.filter((h) => h.kind === "synthetic").length, 0);
    assert.equal(index.search({ q: SECRET }).hits.length, 0);
  }));

test("sync is incremental by byte offset: appended lines are read, nothing is read twice", async () => {
  const state = makeState();
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  const index = open(state);
  try {
    index.sync(true);
    const before = index.stats();
    assert.ok(before.trail_records > 0);
    index.sync(true);
    assert.deepEqual(index.stats(), before, "a second sync of unchanged files adds nothing");

    appendFileSync(join(state.stateDir, "runs.jsonl"), `\n${JSON.stringify({ ts: "2026-11-03T11:30:00.000Z", run_id: R_RUNNING, source: "github", thread: "acme/web#12", repo: "acme/web", stage: "run_finished", verdict: "delivered", cost_total_usd: 0.2 })}\n`);
    appendFileSync(join(state.stateDir, "trails", `${R_DELIVERED}.jsonl`), `${JSON.stringify({ v: 1, ts: "2026-11-01T10:07:00.000Z", run_id: R_DELIVERED, source: "github", thread: "acme/web#7", repo: "acme/web", session: "ses_x", parent: null, agent: "lead", n: 9999, kind: "idle", outcome: "succeeded" })}\n`);
    index.sync(true);
    assert.equal(index.stats().trail_records, before.trail_records + 1);
    assert.equal(index.runs({ outcome: "running" }).runs.length, 0, "the run that finished is no longer running");
    assert.equal(index.detail(R_RUNNING)?.run.cost_usd, 0.2);
    assert.equal(index.stats().runs, before.runs);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a line still being written (no newline) is left until it is complete", async () => {
  const state = makeState();
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  const index = open(state);
  try {
    index.sync(true);
    const before = index.stats().trail_records;
    const file = join(state.stateDir, "trails", `${R_DELIVERED}.jsonl`);
    const line = JSON.stringify({ v: 1, ts: "2026-11-01T10:07:00.000Z", run_id: R_DELIVERED, source: "github", thread: "acme/web#7", repo: "acme/web", session: "ses_x", parent: null, agent: "lead", n: 9999, kind: "idle", outcome: "succeeded" });
    appendFileSync(file, line.slice(0, 40));
    index.sync(true);
    assert.equal(index.stats().trail_records, before);
    appendFileSync(file, `${line.slice(40)}\n`);
    index.sync(true);
    assert.equal(index.stats().trail_records, before + 1);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("what the trail says of the run's files is served when it is asked for by its kind, and is no line of the trail's page", async () => {
  const state = makeState();
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  const index = open(state);
  try {
    index.sync(true);
    const before = index.trail(R_DELIVERED, { limit: 200 })?.records.length;
    const line = (kind: string, n: number, more: object): string => `${JSON.stringify({ v: 1, ts: "2026-11-01T10:07:00.000Z", run_id: R_DELIVERED, source: "github", thread: "acme/web#7", repo: "acme/web", session: "", parent: null, agent: null, n, kind, member: "acme/web", ...more })}\n`;
    appendFileSync(join(state.stateDir, "trails", `${R_DELIVERED}.jsonl`), line("tree", 9998, { paths: ["a.ts"], more: 2 }) + line("files", 9999, { files: [{ path: "a.ts", how: "edited", added: 1, removed: null }], more: 0 }));
    index.sync(true);
    assert.equal(index.trail(R_DELIVERED, { limit: 200 })?.records.length, before);
    assert.deepEqual(index.trail(R_DELIVERED, { kind: "tree" })?.records.map(({ paths, more }) => [paths, more]), [[["a.ts"], 2]]);
    assert.deepEqual(index.trail(R_DELIVERED, { kind: "files" })?.records.map(({ files }) => files), [[{ path: "a.ts", how: "edited", added: 1, removed: null }]]);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a trail that vanished (retention) leaves the index; one rewritten shorter is read again from its start", async () => {
  const state = makeState();
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  await state.writeTrail(R_RETRY, { issue: 8 });
  const index = open(state);
  try {
    index.sync(true);
    const total = index.stats().trail_records;
    assert.ok(index.search({ q: "git" }).hits.some((h) => h.run_id === R_RETRY));
    rmSync(join(state.stateDir, "trails", `${R_RETRY}.jsonl`));
    index.sync(true);
    assert.ok(index.stats().trail_records < total);
    assert.ok(!index.search({ q: "git" }).hits.some((h) => h.run_id === R_RETRY), "its rows and its full-text entries are gone");
    assert.equal(index.detail(R_RETRY)?.trail.available, false);

    const file = join(state.stateDir, "trails", `${R_DELIVERED}.jsonl`);
    const lines = readFileSync(file, "utf8").split("\n").filter(Boolean);
    writeFileSync(file, `${lines.slice(0, 3).join("\n")}\n`);
    index.sync(true);
    assert.equal(index.detail(R_DELIVERED)?.trail.records, 3);
    assert.equal(index.trail(R_DELIVERED)?.records.length, 3);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a ledger that shrank is read again; a missing ledger is no runs", () => {
  const state = makeState();
  const index = open(state);
  try {
    index.sync(true);
    assert.equal(index.stats().runs, 9);
    writeFileSync(join(state.stateDir, "runs.jsonl"), sampleLedger(sampleEvents().slice(0, 6)));
    index.sync(true);
    assert.equal(index.stats().runs, 1);
    rmSync(join(state.stateDir, "runs.jsonl"));
    index.sync(true);
    assert.equal(index.stats().runs, 0);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("resolve: a full id, the one run its last 8 hex digits name, several newest first, none", () =>
  withState((state, index) => {
    assert.deepEqual(resolveRun(index, R_DELIVERED), [R_DELIVERED]);
    assert.deepEqual(resolveRun(index, R_DELIVERED.slice(-8)), [R_DELIVERED]);
    for (const none of ["99999999", "aaaaaaa", "aaaaaaaaa", "AAAAAAAA", "%aaaaaaa", "a_aaaaaa", "nope", ""]) assert.deepEqual(resolveRun(index, none), [], none);
    const twin = "20261219T090000000-aaaaaaaa";
    appendFileSync(join(state.stateDir, "runs.jsonl"), `\n${JSON.stringify({ ts: "2026-12-19T09:00:00.000Z", run_id: twin, source: "github", thread: "acme/web#99", repo: "acme/web", stage: "run_started" })}\n`);
    index.sync(true);
    assert.deepEqual(resolveRun(index, "aaaaaaaa"), [twin, R_DELIVERED], "several: newest first");
    assert.deepEqual(resolveRun(index, R_DELIVERED), [R_DELIVERED], "a full id is never ambiguous");
  }));

test("an index of another version, or a file that is not a database, is deleted and built again", async () => {
  const state = makeState();
  try {
    const first = open(state);
    assert.equal(first.rebuilt, false);
    first.sync(true);
    first.close();

    const db = new DatabaseSync(state.own.path("index.sqlite"));
    db.exec(`PRAGMA user_version = ${INDEX_VERSION + 1}`);
    db.close();
    const second = open(state);
    assert.equal(second.rebuilt, true, "version mismatch");
    assert.equal(second.stats().runs, 0, "empty until the next sync");
    second.sync(true);
    assert.equal(second.stats().runs, 9);
    second.close();

    writeFileSync(state.own.path("index.sqlite"), "this is not a database, it is a very long line of nonsense ".repeat(200));
    rmSync(state.own.path("index.sqlite-wal"), { force: true });
    rmSync(state.own.path("index.sqlite-shm"), { force: true });
    const third = open(state);
    assert.equal(third.rebuilt, true, "corruption");
    third.sync(true);
    assert.equal(third.stats().runs, 9);
    third.close();
  } finally {
    state.cleanup();
  }
});

test("the index lives in its own directory and nowhere else is written", async () => {
  const state = await sampleState();
  const index = open(state);
  try {
    index.sync(true);
    index.runs();
    index.search({ q: "git" });
    assert.ok(statSync(join(state.indexDir, "index.sqlite")).size > 0);
    const ledger = statSync(join(state.stateDir, "runs.jsonl"));
    index.sync(true);
    assert.equal(statSync(join(state.stateDir, "runs.jsonl")).mtimeMs, ledger.mtimeMs);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("overview data: per-day sums, durations of finished runs, cost per session model, blocked classes, retried", () =>
  withState((_state, index) => {
    const data = index.overviewData("2026-10-30", "2026-11-03");
    assert.deepEqual(
      data.days.map((d) => d.day),
      ["2026-10-30", "2026-11-01", "2026-11-02", "2026-11-03"],
    );
    const nov1 = data.days.find((d) => d.day === "2026-11-01");
    assert.equal(nov1?.runs, 5);
    assert.equal(nov1?.delivered, 3);
    assert.equal(nov1?.blocked, 1);
    assert.ok(Math.abs((nov1?.cost_usd ?? 0) - (0.31 + 0.22 + 0.4 + 0.12)) < 1e-9);
    assert.equal(nov1?.input_tokens, 3 * 14500);
    assert.equal(nov1?.output_tokens, 3 * 3200);
    assert.equal(data.durations.length, 8, "the running run has no duration yet");
    assert.deepEqual(data.classes, [
      { class: "budget-run", count: 1 },
      { class: "tests", count: 1 },
    ]);
    assert.equal(data.retried, 1);
    assert.ok(data.models.some((m) => m.model === "deepseek/flash"), "the session label of the ledger, as recorded");
  }));

test("a sync stops at its time budget, newest trails first, and the next one carries on", async () => {
  const state = makeState();
  const ids = ["20261101T100000000-aaaaaaaa", "20261101T110000000-bbbbbbbb", "20261101T120000000-cccccccc"];
  for (const id of ids) await state.writeTrail(id);
  let clock = NOW;
  // every look at the clock costs 200 ms: one trail fits in the 250 ms budget, the next check is already late
  const index = new Index({ stateDir: state.stateDir, dir: state.own, now: () => (clock += 200), minSyncMs: Number.POSITIVE_INFINITY });
  try {
    const counts: number[] = [];
    do {
      index.sync(true);
      counts.push(index.stats().trail_records);
      if (counts.length === 1) {
        assert.ok(index.after(ids[2] as string, 0).length > 0, "the newest trail is read first");
        assert.equal(index.after(ids[0] as string, 0).length, 0, "the oldest waits");
      }
    } while (index.catchingUp && counts.length < 10);
    assert.equal(counts.length, 3, `three trails, one slice each: ${counts.join(", ")}`);
    assert.ok(counts.every((n, i) => i === 0 || n > (counts[i - 1] as number)), "each slice reads one more trail");
    assert.equal(counts[0], (counts[2] as number) / 3, "the same fixture three times: a third per slice");
    assert.equal(index.catchingUp, false);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a sync is not followed at once by another: the pause is measured from the end of a sync", async () => {
  const state = makeState();
  let clock = NOW;
  const index = new Index({ stateDir: state.stateDir, dir: state.own, now: () => clock, minSyncMs: 1000 });
  try {
    index.sync();
    const reads = index.stats().runs;
    appendFileSync(join(state.stateDir, "runs.jsonl"), `\n${JSON.stringify({ ts: "2026-11-03T11:30:00.000Z", run_id: "20261103T113000000-99999999", source: "github", thread: "acme/web#99", repo: "acme/web", stage: "run_started" })}\n`);
    clock += 500;
    index.sync();
    assert.equal(index.stats().runs, reads, "500 ms after the last sync: skipped");
    clock += 600;
    index.sync();
    assert.equal(index.stats().runs, reads + 1);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a line with an impossible timestamp does not stop the index: the lines after it are read", async () => {
  const state = makeState();
  const index = open(state);
  try {
    index.sync(true);
    const before = index.stats().runs;
    appendFileSync(
      join(state.stateDir, "runs.jsonl"),
      `\n${JSON.stringify({ ts: "2026-13-45T25:61:61Z", run_id: "forged", source: "github", thread: "acme/web#1", repo: "acme/web", stage: "run_started" })}\n${JSON.stringify({ ts: "2026-11-03T11:40:00.000Z", run_id: "20261103T114000000-aaaaaaaa", source: "github", thread: "acme/web#77", repo: "acme/web", stage: "run_started" })}\n`,
    );
    assert.doesNotThrow(() => index.sync(true));
    assert.equal(index.stats().runs, before + 1, "the valid line after the forged one is indexed");
    assert.equal(index.runs({ thread: "acme/web#77" }).runs.length, 1);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("sort keys are the three that exist: Object.prototype names are not sort keys", () =>
  withState((_state, index) => {
    for (const sort of ["constructor", "__proto__", "valueOf", "toString", "hasOwnProperty", "-constructor", "isPrototypeOf"]) {
      assert.throws(() => index.runs({ sort: sort as never }), BadQuery, sort);
    }
  }));

test("a duration sort polled second after second keeps one statement", async () => {
  const state = await sampleState();
  let clock = NOW;
  const index = new Index({ stateDir: state.stateDir, dir: state.own, now: () => clock, minSyncMs: 0 });
  try {
    for (let i = 0; i < 300; i += 1) {
      clock += 1000;
      index.runs({ sort: "-duration" });
    }
    const private_ = index as unknown as { statements: Map<string, unknown> };
    const durations = [...private_.statements.keys()].filter((sql) => sql.includes(":now"));
    assert.equal(durations.length, 1, "the SQL text no longer carries the time");
  } finally {
    index.close();
    state.cleanup();
  }
});

test("a NUL or a control character in a search is text, not an FTS error", () =>
  withState((_state, index) => {
    assert.doesNotThrow(() => index.search({ q: "re\u0000adme" }));
    assert.throws(() => index.search({ q: "\u0001\u0002" }), BadQuery, "nothing but control characters is an empty query: a 400, not an FTS error");
  }));

test("a directory that cannot be read for a moment does not empty the index", async () => {
  if (process.getuid?.() === 0) return; // root reads anything
  const state = await sampleState();
  const index = open(state);
  try {
    index.sync(true);
    const before = index.stats();
    assert.ok(before.trail_records > 0);
    const dir = join(state.stateDir, "trails");
    chmodSync(dir, 0o000);
    try {
      index.sync(true);
      assert.equal(index.stats().trail_records, before.trail_records, "a bad moment is not a reason to forget");
    } finally {
      chmodSync(dir, 0o700);
    }
    index.sync(true);
    assert.equal(index.stats().trail_records, before.trail_records);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("the control API's lines are not a run's stages: a retried run's row and detail end at its block, as the fold's", () => {
  // the index skips control lines like foldLedger and Go's history: folded, they would stretch a retried run
  const run = "20261101T110000000-bbbbbbbb";
  const line = (o: Record<string, unknown>): string => JSON.stringify(o);
  const ledger = [
    line({ ts: "2026-11-01T11:00:00.000Z", run_id: run, source: "github", thread: "o/r#8", repo: "o/r", stage: "run_started", title: "t" }),
    line({ ts: "2026-11-01T11:03:01.000Z", run_id: run, source: "github", thread: "o/r#8", repo: "o/r", stage: "blocked", reason: "tests failed" }),
    line({ ts: "2026-11-02T11:03:01.000Z", run_id: run, source: "github", thread: "o/r#8", repo: "o/r", stage: "control", verb: "retry", via: "cli", answer: "accepted", why: "A new run started." }),
    line({ ts: "2026-11-02T11:04:00.000Z", run_id: "20261101T100000000-aaaaaaaa", source: "github", thread: "o/r#7", repo: "o/r", stage: "control", verb: "stop", via: "web", answer: "refused", why: "The run ended before the request, so there is nothing to stop." }),
  ].join("\n") + "\n";
  const state = makeState({ ledger });
  const index = open(state);
  try {
    const oracle = foldLedger(parseLedger(ledger), Math.floor(NOW / 1000));
    assert.deepEqual(index.runs().runs, oracle);
    assert.equal(oracle.length, 1);
    assert.equal(oracle[0]?.duration_s, 181);
    const detail = index.detail(run);
    assert.deepEqual(detail?.stages.map((s) => s.stage), ["run_started", "blocked"]);
    assert.equal(detail?.run.duration_s, 181);
    assert.equal(index.detail("20261101T100000000-aaaaaaaa"), null);
  } finally {
    index.close();
    state.cleanup();
  }
});

test("the explorer's and the interpreter's spend fills side_spend: an explorer run counted once (its last line), each interpreter line, the day's sum", () => {
  const line = (o: Record<string, unknown>): string => JSON.stringify(o);
  const RUN = "20261101T110000000-bbbbbbbb";
  const at = { source: "github", repo: "o/r" };
  const explorer = (run_id: string, ts: string, outcome: string, cost_usd: number) => line({ ts, run_id, ...at, thread: "o/r#9", stage: "explore_finished", outcome, model: "deepseek/flash", cost_usd });
  const lines = [
    line({ ts: "2026-11-01T11:00:00.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "run_started", title: "t" }),
    line({ ts: "2026-11-01T11:03:01.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "run_finished", outcome: "delivered", cost_total_usd: 0.5 }),
    line({ ts: "2026-11-01T12:00:00.000Z", run_id: "20261101T120000000-eeeeeee1", ...at, thread: "o/r#9", stage: "explore_started", model: "deepseek/flash", session: "ses_1" }),
    // a requeued attempt and the next one: two runs; one run's two ends: counted once, its last line
    explorer("20261101T120000000-eeeeeee1", "2026-11-01T12:01:00.000Z", "requeued", 0.01),
    explorer("20261101T120200000-eeeeeee2", "2026-11-01T12:03:00.000Z", "answered", 0.02),
    explorer("20261101T120200000-eeeeeee2", "2026-11-01T12:04:00.000Z", "answered", 0.03),
    // the interpreter: its run id is its task's (or ""), each line its own spend; a failed read costs nothing
    line({ ts: "2026-11-01T12:05:00.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "interpret", via: "source", model: "zai/glm-air", cost_usd: 0.004, ok: true }),
    line({ ts: "2026-11-01T12:06:00.000Z", run_id: RUN, ...at, thread: "o/r#8", stage: "interpret", via: "source", model: "zai/glm-air", cost_usd: 0.006, ok: true }),
    line({ ts: "2026-11-02T08:00:00.000Z", run_id: "", source: "cli", thread: "o/r#10", repo: "", stage: "interpret", via: "cli", model: "zai/glm-air", cost_usd: 0.002, ok: true }),
    line({ ts: "2026-11-02T08:01:00.000Z", run_id: "", source: "cli", thread: "o/r#10", repo: "", stage: "interpret", via: "cli", ok: false, why: "not json" }),
    line({ ts: "2026-11-02T08:02:00.000Z", run_id: "", source: "cli", thread: "o/r#10", repo: "", stage: "control", verb: "stop" }),
  ];
  const state = makeState({ ledger: `${lines.join("\n")}\n` });
  const index = open(state);
  const rows = (): Array<Record<string, unknown>> => {
    const db = new DatabaseSync(state.own.path("index.sqlite"), { readOnly: true });
    try {
      return db.prepare("SELECT key, day, kind, repo, model, cost_usd FROM side_spend ORDER BY day, key").all().map((r) => ({ ...r }));
    } finally {
      db.close();
    }
  };
  try {
    index.sync(true);
    const side = rows();
    const interpreted = side.filter((r) => r.kind === "interpreter");
    assert.deepEqual(side.filter((r) => r.kind === "explorer"), [
      { key: "20261101T120000000-eeeeeee1", day: "2026-11-01", kind: "explorer", repo: "o/r", model: "deepseek/flash", cost_usd: 0.01 },
      { key: "20261101T120200000-eeeeeee2", day: "2026-11-01", kind: "explorer", repo: "o/r", model: "deepseek/flash", cost_usd: 0.03 },
    ]);
    assert.equal(interpreted.length, 4, "each interpreter line, under its own offset");
    assert.ok(interpreted.every((r) => /^interpret:[0-9]+$/.test(String(r.key))), JSON.stringify(interpreted));
    assert.deepEqual(interpreted.map((r) => [r.day, r.repo, r.model, r.cost_usd]), [
      ["2026-11-01", "o/r", "zai/glm-air", 0.004],
      ["2026-11-01", "o/r", "zai/glm-air", 0.006],
      ["2026-11-02", "", "zai/glm-air", 0.002],
      ["2026-11-02", "", null, 0],
    ]);
    assert.deepEqual(index.runs().runs.map((r) => r.run_id), [RUN], "no row for them");
    assert.equal(index.runs().runs[0]?.cost_usd, 0.5, "a run's cost is its own");

    const days = (): Array<[string, number, number, number]> =>
      index.overviewData("2026-11-01", "2026-11-03").days.map((d) => [d.day, d.runs, d.cost_usd, Math.round((d.side_cost_usd ?? -1) * 1e6) / 1e6]);
    assert.deepEqual(days(), [
      ["2026-11-01", 1, 0.5, 0.05],
      ["2026-11-02", 0, 0, 0.002],
    ], "the day's sum beside the runs' cost; a day with no run");
    // a later end of a run already counted replaces it: counted once across syncs
    appendFileSync(join(state.stateDir, "runs.jsonl"), `${explorer("20261101T120200000-eeeeeee2", "2026-11-01T12:09:00.000Z", "answered", 0.04)}\n`);
    index.sync(true);
    assert.deepEqual(days()[0], ["2026-11-01", 1, 0.5, 0.06]);
    assert.equal(rows().length, 6);
    // a negative cost is no spend: its row holds 0, the day's sum stays
    appendFileSync(join(state.stateDir, "runs.jsonl"), `${line({ ts: "2026-11-02T08:03:00.000Z", run_id: "", source: "cli", thread: "o/r#10", repo: "", stage: "interpret", via: "cli", model: "zai/glm-air", cost_usd: -0.5, ok: true })}\n`);
    index.sync(true);
    assert.equal(rows().length, 7);
    assert.deepEqual(rows().filter((r) => r.day === "2026-11-02").map((r) => r.cost_usd), [0.002, 0, 0], "the negative line adds 0");
    assert.deepEqual(days()[1], ["2026-11-02", 0, 0, 0.002]);
    // the ledger cut back: the side spend goes with it
    writeFileSync(join(state.stateDir, "runs.jsonl"), `${lines.slice(0, 2).join("\n")}\n`);
    index.sync(true);
    assert.deepEqual(rows(), []);
    assert.deepEqual(days(), [["2026-11-01", 1, 0.5, 0]]);
  } finally {
    index.close();
    state.cleanup();
  }
});
