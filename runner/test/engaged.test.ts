// Engaged threads: the records of a source in queued, working, waiting, paused, review, blocked or done
// (until its thread closes), with their open changes, sent as `items`' `follow` (threads and changes, the most recently
// active first, in asks of 200, none left out).
import { test } from "node:test";
import assert from "node:assert/strict";

import type { Deps } from "../src/daemon/deps.js";
import { engagedThreadOf, engagedThreads, followOf, MAX_FOLLOW } from "../src/daemon/engaged.js";
import type { ThreadRecord } from "../src/state.js";

function deps(threads: Record<string, ThreadRecord>, logs: Array<Record<string, unknown>> = [], now = () => Date.parse("2026-12-18T10:00:00Z")): Deps {
  return { state: { data: { threads } }, log: (line: Record<string, unknown>) => logs.push(line), now: () => now() } as unknown as Deps;
}

const at = (minute: number): string => `2026-12-18T10:${String(minute).padStart(2, "0")}:00.000Z`;

test("the engaged states, each with its open changes; idle and cancelled are not, nor a done task whose thread closed", () => {
  const d = deps({
    "github:o/a#1": { state: "queued", rounds: 0, active: at(1) },
    "github:o/a#2": { state: "working", rounds: 1, active: at(2) },
    "github:o/a#3": { state: "waiting", rounds: 1, active: at(3) },
    "github:o/a#4": { state: "paused", rounds: 1, active: at(4) },
    "github:o/a#5": { state: "review", rounds: 1, repo: "o/a", active: at(5),
      changes: [{ repo: "o/a", branch: "agent/issue-5", change: "o/a#105" }, { repo: "o/b", branch: "agent/x", change: "o/b#7", ended: { state: "merged", at: at(0) } }] },
    "github:o/a#6": { state: "blocked", rounds: 1, active: at(6) },
    "github:o/a#7": { state: "idle", rounds: 0 },
    "github:o/a#8": { state: "cancelled", rounds: 1 },
    "github:o/a#9": { state: "done", rounds: 0, active: at(9) },
    "github:o/a#10": { state: "done", rounds: 0, active: at(10), closed: at(11) },
    "chat:C1": { state: "working", rounds: 1 },
  });
  assert.deepEqual(engagedThreads(d, "github").map((entry) => [entry.thread, entry.changes]), [
    ["o/a#9", []], ["o/a#6", []], ["o/a#5", ["o/a#105"]], ["o/a#4", []], ["o/a#3", []], ["o/a#2", []], ["o/a#1", []],
  ]);
  assert.deepEqual(followOf(d, "github"), [["o/a#9", "o/a#6", "o/a#5", "o/a#105", "o/a#4", "o/a#3", "o/a#2", "o/a#1"]]);
  assert.deepEqual(followOf(d, "chat"), [["C1"]]);
  assert.deepEqual(followOf(d, "none"), []);
});

test("a message on an open change resolves to its thread; an ended change, or a thread no longer engaged, to none", () => {
  const d = deps({
    "github:o/a#5": { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "b", change: "o/a#105" }, { repo: "o/a", branch: "c", change: "o/a#106", ended: { state: "closed", at: at(0) } }] },
    "github:o/a#9": { state: "cancelled", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "d", change: "o/a#109" }] },
  });
  assert.deepEqual(engagedThreadOf(d, { source: "github", thread: "o/a#5" }), { source: "github", thread: "o/a#5" });
  assert.deepEqual(engagedThreadOf(d, { source: "github", thread: "o/a#105", repo: "o/a" }), { source: "github", thread: "o/a#5" });
  assert.equal(engagedThreadOf(d, { source: "github", thread: "o/a#106" }), null);
  assert.equal(engagedThreadOf(d, { source: "github", thread: "o/a#109" }), null);
  assert.equal(engagedThreadOf(d, { source: "github", thread: "o/a#9" }), null);
});

test("the follow list in asks of 200, the most recently active first; none left out", () => {
  const threads: Record<string, ThreadRecord> = {};
  for (let n = 0; n < 150; n++) {
    threads[`github:o/a#${n}`] = { state: "review", rounds: 1, active: new Date(Date.parse(at(0)) + n * 1000).toISOString(),
      changes: [{ repo: "o/a", branch: `b${n}`, change: `o/a#${1000 + n}` }] };
  }
  const asks = followOf(deps(threads), "github");
  assert.deepEqual(asks.map((ask) => ask.length), [MAX_FOLLOW, 100]);
  assert.deepEqual(asks[0]!.slice(0, 4), ["o/a#149", "o/a#1149", "o/a#148", "o/a#1148"]);
  assert.deepEqual(asks[1]!.slice(-2), ["o/a#0", "o/a#1000"], "the least recently active in the last ask");
});
