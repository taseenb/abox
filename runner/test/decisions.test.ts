/**
 * The decision log: numbered across rounds, at most 100 entries, masked on disk (`0600`), the record's
 * count and round, a revise keeping `was`, gone with the record; and its prompt sections (an empty log adds none).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Question } from "../../contracts/agent-harness@1/types.js";
import type { RepoConfig } from "../src/config.js";
import {
  answer, decisionLinesOf, decisionsFile, decisionsSection, DECISIONS_KEPT, openOf, openRound, readDecisions, removeDecisions, revise,
} from "../src/daemon/decisions.js";
import type { Deps } from "../src/daemon/deps.js";
import { StateDoc } from "../src/daemon/runstore.js";
import { dropThread } from "../src/daemon/threads.js";
import { buildBuildPrompt, buildCorrectionPrompt } from "../src/run/build.js";
import { renderAnswers, renderDecisions, type DecisionEntry } from "../src/run/decisions-prompt.js";
import { buildHandoffPrompt } from "../src/run/handoff-prompt.js";
import { buildPrompt, type ThreadView } from "../src/run/prompts.js";
import { validateThreads } from "../src/state-threads.js";

const SECRET = "s3cr3t-value-0123456789";
const AT = { source: "fake", thread: "o/a#1" };
const NOW = Date.parse("2026-12-18T12:00:00Z");

function rig(t: { after: (fn: () => void) => void }) {
  const dir = mkdtempSync(join(tmpdir(), "abox-decisions-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = new StateDoc(dir, () => {}, () => NOW);
  state.data.threads[`${AT.source}:${AT.thread}`] = { state: "working", rounds: 1 };
  const d = { paths: { stateDir: dir }, state, now: () => NOW } as unknown as Deps;
  return { d, dir, record: () => state.data.threads[`${AT.source}:${AT.thread}`] };
}

const q = (topic: string, extra: Partial<Question> = {}): Question => ({ topic, question: `${topic}?`, recommended: `${topic} rec`, ...extra });

test("the numbers run on across rounds; the record keeps the count and the round's open numbers", (t) => {
  const r = rig(t);
  const one = openRound(r.d, AT, "triage", [q("A"), q("B"), q("C")], []);
  assert.deepEqual(one?.entries.map((e) => [e.n, e.round, e.by]), [[1, 1, "triage"], [2, 1, "triage"], [3, 1, "triage"]]);
  assert.deepEqual(r.record()?.round, { n: 1, open: [1, 2, 3], at: new Date(NOW).toISOString(), by: "triage" });
  assert.equal(r.record()?.decisions, 3);
  assert.equal(answer(r.d, AT, 2, "B it is", "reply", "alice", [])?.answer, "B it is");
  assert.equal(answer(r.d, AT, 2, "again", "reply", "alice", []), null, "an answered question is not open");
  assert.equal(answer(r.d, AT, 9, "x", "reply", "alice", []), null, "a number not in the log");
  assert.deepEqual(r.record()?.round?.open, [1, 3]);
  assert.deepEqual(openOf(r.d, AT).map((e) => e.n), [1, 3]);
  const two = openRound(r.d, AT, "lead", [q("D"), q("E")], []);
  assert.deepEqual(two?.entries.map((e) => [e.n, e.round, e.by]), [[4, 2, "lead"], [5, 2, "lead"]]);
  assert.deepEqual(r.record()?.round?.open, [4, 5]);
  assert.equal(r.record()?.decisions, 5);
  assert.equal(openRound(r.d, AT, "lead", [], []), null, "no question: no round");
  // the record's fields survive a load; malformed ones go
  const loaded = validateThreads({ k: { state: "waiting", rounds: 1, decisions: 5, round: r.record()?.round }, bad: { state: "idle", rounds: 0, decisions: -1, round: { n: 1, open: ["x"], at: "t", by: "x" } } });
  assert.equal(loaded.k?.decisions, 5);
  assert.deepEqual(loaded.k?.round, r.record()?.round);
  assert.equal(loaded.bad?.decisions, undefined);
  assert.equal(loaded.bad?.round, undefined);
});

test("every text field is masked on disk, cut to its bounds; the file is 0600 in a 0700 folder", (t) => {
  const r = rig(t);
  openRound(r.d, AT, "lead", [q("Token", { question: `Is ${SECRET} right? ${"x".repeat(600)}`, recommended: `use ${SECRET}`, options: [`not ${SECRET}`] })], [SECRET]);
  answer(r.d, AT, 1, `yes, ${SECRET} ${"y".repeat(3000)}`, "reply", "bob", [SECRET]);
  const raw = readFileSync(decisionsFile(r.d, AT), "utf8");
  assert.ok(!raw.includes(SECRET), raw);
  const [entry] = readDecisions(r.d, AT);
  assert.equal(entry?.question.length, 500);
  assert.equal(entry?.answer?.length, 2_000);
  assert.match(entry?.recommended ?? "", /\[REDACTED\]/u);
  assert.equal(statSync(decisionsFile(r.d, AT)).mode & 0o777, 0o600);
  assert.equal(statSync(join(r.dir, "decisions")).mode & 0o777, 0o700);
});

test("at most 100 entries: the oldest answered go first, and the numbers still run on", (t) => {
  const r = rig(t);
  for (let round = 0; round < 20; round += 1) {
    const opened = openRound(r.d, AT, "lead", [q("a"), q("b"), q("c"), q("d"), q("e")], []);
    // the first round's first question stays open; every other is answered
    for (const e of opened?.entries ?? []) if (e.n !== 1) answer(r.d, AT, e.n, "ok", "yes", "p", []);
  }
  assert.equal(readDecisions(r.d, AT).length, DECISIONS_KEPT);
  const next = openRound(r.d, AT, "lead", [q("f"), q("g")], []);
  assert.deepEqual(next?.entries.map((e) => e.n), [101, 102]);
  const kept = readDecisions(r.d, AT);
  assert.equal(kept.length, DECISIONS_KEPT);
  assert.equal(kept[0]?.n, 1, "the open entry stays");
  assert.deepEqual(kept.slice(1, 3).map((e) => e.n), [4, 5], "the oldest answered (2 and 3) went");
  assert.equal(r.record()?.decisions, DECISIONS_KEPT);
});

test("a revise keeps the earlier answer in was", (t) => {
  const r = rig(t);
  openRound(r.d, AT, "triage", [q("Database")], []);
  assert.equal(revise(r.d, AT, 1, "SQLite", "carol", []), null, "an open question has no answer to revise");
  answer(r.d, AT, 1, "Postgres", "yes", "alice", []);
  const revised = revise(r.d, AT, 1, `SQLite ${SECRET}`, "carol", [SECRET]);
  assert.deepEqual({ ...revised, at: undefined }, {
    n: 1, round: 1, by: "triage", topic: "Database", question: "Database?", recommended: "Database rec",
    answer: "SQLite [REDACTED]", how: "revised", person: "carol", at: undefined, was: "Postgres",
  });
});

test("the log goes with its record; another task's stays", (t) => {
  const r = rig(t);
  const other = { source: "fake", thread: "o/a#2" };
  r.d.state.data.threads["fake:o/a#2"] = { state: "working", rounds: 1 };
  openRound(r.d, AT, "triage", [q("A")], []);
  openRound(r.d, other, "triage", [q("B")], []);
  dropThread(r.d, AT);
  assert.equal(existsSync(decisionsFile(r.d, AT)), false);
  assert.equal(existsSync(decisionsFile(r.d, other)), true);
  removeDecisions(r.d, other);
  assert.equal(existsSync(decisionsFile(r.d, other)), false);
  // a log whose record aged out goes at the next round of another task
  openRound(r.d, other, "triage", [q("C")], []);
  delete r.d.state.data.threads["fake:o/a#2"];
  r.d.state.data.threads[`${AT.source}:${AT.thread}`] = { state: "working", rounds: 1 };
  openRound(r.d, AT, "triage", [q("D")], []);
  assert.equal(existsSync(decisionsFile(r.d, other)), false);
});

const answered: DecisionEntry[] = [
  { n: 1, round: 1, by: "triage", topic: "Database", question: "Which one?", recommended: "Postgres", answer: "Postgres", how: "yes" },
  { n: 2, round: 1, by: "triage", topic: "Auth", question: "Which?", recommended: "OAuth" },
  { n: 3, round: 2, by: "lead", topic: "Cache", question: "Redis?", recommended: "no", answer: "Use Redis\nwith a TTL", how: "reply" },
];

test("the prompt sections: the answered entries, framed as the people's; none answered, no section", () => {
  assert.equal(renderDecisions([]), "");
  assert.equal(renderDecisions([answered[1]!]), "");
  const section = renderDecisions(answered);
  assert.match(section, /^## Decisions\n\nThe people on this task answered these questions\./u);
  assert.match(section, /\n1\. Database: Postgres\n3\. Cache: Use Redis\n   with a TTL$/u);
  assert.equal(renderAnswers(answered, 2), "## Answers to your questions\n\nThe people answered the questions you asked. Each answer is their decision: follow it.\n\n3. Cache: Redis?\n   Answer: Use Redis\n   with a TTL");
  assert.equal(renderAnswers(answered, 3), "");
  // the newest 16 KiB: the oldest go first
  const many = Array.from({ length: 30 }, (_, i): DecisionEntry => ({ ...answered[0]!, n: i + 1, answer: "z".repeat(1_000) }));
  const kept = renderDecisions(many);
  assert.ok(Buffer.byteLength(kept) < 17 * 1024);
  assert.match(kept, /\n30\. Database: z+$/u);
  assert.ok(!kept.includes("\n1. Database"));
});

test("each prompt holds the decisions only when the log has an answered entry; triage's says (none)", (t) => {
  const r = rig(t);
  const issue = { number: 1, title: "t", body: "b", url: "u", author: "a", labels: [], comments: [], open: true } as unknown as ThreadView;
  const repo = { slug: "o/a", base: "main", setup: [], test: [] } as unknown as RepoConfig;
  const prompts = () => ({
    triage: buildPrompt(issue, repo, null, undefined, { decisions: decisionLinesOf(r.d, AT) }),
    build: buildBuildPrompt({ issue, repo, verdict: null, branch: "b", slot: 0, builders: 1, decisions: decisionsSection(r.d, AT) }),
    correct: buildCorrectionPrompt({ issue, repo, branch: "b", base: "main", pr: 7, diff: "", feedback: [], slot: 0, builders: 1, decisions: decisionsSection(r.d, AT) }),
    handoff: buildHandoffPrompt({ task: "o/a#1", session: 2, max: 50, checks: "ok", decisions: decisionsSection(r.d, AT), handoff: { goal: "g", done: [], next: [] } }),
  });
  openRound(r.d, AT, "triage", [q("Database")], []);
  const empty = prompts();
  assert.match(empty.triage, /## Decisions\n\nThe people's answers[^]*\n\n\(none\)\n/u);
  for (const name of ["build", "correct", "handoff"] as const) assert.ok(!empty[name].includes("## Decisions"), name);
  answer(r.d, AT, 1, "Postgres", "yes", "alice", []);
  const full = prompts();
  assert.match(full.triage, /\n1\. Database: Postgres\n/u);
  assert.ok(!full.triage.includes("(none)"));
  for (const name of ["build", "correct", "handoff"] as const) assert.match(full[name], /## Decisions\n\n[^]*\n1\. Database: Postgres/u, name);
  assert.ok(full.handoff.indexOf("## Decisions") < full.handoff.indexOf("## The handoff from the previous session"));
});
