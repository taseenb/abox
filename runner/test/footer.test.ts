// The one footer line every comment ends with (`run/footer.ts`, pure; `daemon/footer.ts`, the record's
// facts), and a cost's extras in one line above it (`budgets.ts` `costExtras`).
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { costExtras } from "../src/budgets.js";
import type { Deps } from "../src/daemon/deps.js";
import { footerOf } from "../src/daemon/footer.js";
import { changeLabel, renderFooter, shortRun } from "../src/run/footer.js";
import type { ThreadRecord } from "../src/state.js";

const RUN = "20261219120000000-8d055593";
const PR = { short: "PR" };

test("renderFooter: kind, detail, the PR, the cost, the run, in that order", () => {
  assert.equal(renderFooter({ kind: "hint" }), "<sub>abox · hint</sub>");
  assert.equal(renderFooter({ kind: "confirm" }), "<sub>abox · confirmation</sub>", "a noun, never an order");
  assert.equal(renderFooter({ kind: "questions", detail: "round 1 of 5" }), "<sub>abox · questions · round 1 of 5</sub>");
  assert.equal(
    renderFooter({ kind: "phase 2 of 3", changes: ["#102"], costUSD: 0.0123, run: RUN, w: PR }),
    "<sub>abox · phase 2 of 3 · PR #102 · $0.01 · run 8d055593</sub>",
  );
  assert.equal(renderFooter({ kind: "plan", costUSD: 0.004, run: RUN }), "<sub>abox · plan · $0.0040 · run 8d055593</sub>");
  assert.equal(renderFooter({ kind: "delivered", changes: ["#3", "o/b#4"], w: PR }), "<sub>abox · delivered · PR #3, o/b#4</sub>");
  assert.equal(renderFooter({ kind: "reply", changes: [] }), "<sub>abox · reply</sub>", "no changes: no PR part");
  assert.equal(renderFooter({ kind: "delivered", changes: ["#3"] }), "<sub>abox · delivered · change #3</sub>", "the neutral words");
});

test("shortRun is the run id's last 8 characters; changeLabel drops the thread's repository only", () => {
  assert.equal(shortRun(RUN), "8d055593");
  assert.equal(changeLabel("o/a#102", "o/a"), "#102");
  assert.equal(changeLabel("o/b#3", "o/a"), "o/b#3");
  assert.equal(changeLabel("o/ab#3", "o/a"), "o/ab#3", "a longer name is another repository");
  assert.equal(changeLabel("o/a/sub!3", "o/a"), "o/a/sub!3", "a subgroup is another repository");
  assert.equal(changeLabel("o/a#102", undefined), "o/a#102");
  assert.equal(changeLabel("o/a#102", ""), "o/a#102");
});

function depsWith(record: ThreadRecord | undefined): Deps {
  return {
    state: { data: { threads: record ? { "github:o/a#7": record } : {} } },
    health: { sources: { github: { words: { thread: "issue", threads: "issues" } } }, host: { words: { change: "pull request", changes: "pull requests", short: "PR" } } },
  } as unknown as Deps;
}

const AT = { source: "github", thread: "o/a#7", repo: "o/a" };

test("footerOf: the task's changes, and on a run's comment the task's spend so far", () => {
  const record: ThreadRecord = {
    state: "review", rounds: 1, repo: "o/a", cost_usd: 0.5, runs: ["r-old"],
    changes: [{ repo: "o/a", branch: "agent/a", change: "o/a#102" }, { repo: "o/b", branch: "agent/b", change: "o/b#3" }, { repo: "o/c", branch: "agent/c" }],
  } as ThreadRecord;
  const d = depsWith(record);
  assert.equal(footerOf(d, AT, { kind: "reply" }), "<sub>abox · reply · PR #102, o/b#3</sub>", "no run: no cost, no run; a branch with no change is not named");
  assert.equal(
    footerOf(d, AT, { kind: "plan" }, { run_id: RUN, cost_usd: 0.25 }),
    "<sub>abox · plan · PR #102, o/b#3 · $0.75 · run 8d055593</sub>",
    "the run in flight: its cost added to the ended runs'",
  );
  assert.equal(
    footerOf(depsWith({ ...record, runs: ["r-old", RUN] }), AT, { kind: "plan" }, { run_id: RUN, cost_usd: 0.25 }),
    "<sub>abox · plan · PR #102, o/b#3 · $0.50 · run 8d055593</sub>",
    "an ended run: the record holds its cost already",
  );
  assert.equal(footerOf(depsWith(undefined), AT, { kind: "hint" }), "<sub>abox · hint</sub>", "no task: the kind alone");
  assert.equal(footerOf(depsWith(undefined), AT, { kind: "answer" }, { run_id: RUN, cost_usd: 0.02 }), "<sub>abox · answer · $0.02 · run 8d055593</sub>");
  // an explorer is no run of the task: its answer shows its own cost, the task's PR still named
  assert.equal(footerOf(d, AT, { kind: "answer" }, { run_id: RUN, cost_usd: 0.02, own: true }), "<sub>abox · answer · PR #102, o/b#3 · $0.02 · run 8d055593</sub>");
});

/** The extensions' summary for one test (as `budgets.test.ts`'s): a fresh ABOX_EXTENSIONS with `notices`. */
function summaryWith(t: TestContext, notices: Record<string, string>): void {
  const saved = process.env.ABOX_EXTENSIONS;
  const dir = mkdtempSync(join(tmpdir(), "abox-footer-"));
  t.after(() => {
    if (saved === undefined) delete process.env.ABOX_EXTENSIONS;
    else process.env.ABOX_EXTENSIONS = saved;
    rmSync(dir, { recursive: true, force: true });
  });
  process.env.ABOX_EXTENSIONS = join(dir, "extensions.json");
  const extensions = Object.fromEntries(Object.entries(notices).map(([id, notice]) => [id, { version: "1.0.0", options: {}, notice }]));
  writeFileSync(process.env.ABOX_EXTENSIONS, JSON.stringify({ extensions }));
}

test("costExtras: none for a plain cost; the override, over the limit, the notices and the unpriced warning in one line", (t) => {
  summaryWith(t, {});
  assert.equal(costExtras(undefined), null);
  assert.equal(costExtras({ runUSD: 0.5, unpriced: false, limitUSD: 2 }), null);
  assert.equal(costExtras({ runUSD: 0.5, unpriced: false, override: "acme/big" }), "Model override `acme/big`.");
  assert.equal(costExtras({ runUSD: 2.5, unpriced: false, limitUSD: 2 }), "Over the per-run limit of $2.00.");
  const all = costExtras({ runUSD: 0, unpriced: true, unpricedModels: ["acme/free"], override: "acme/free" });
  assert.equal(all, "Model override `acme/free`. **Warning:** cost not reported by the harness for acme/free: shown as $0, not counted against the cost limits.");
  assert.ok(!/\p{Extended_Pictographic}/u.test(all!), "the word leads a warning, never an emoji");
  assert.ok(!all!.includes("\n"), "one line");
});

test("costExtras: the extensions' notices", (t) => {
  summaryWith(t, { hindsight: "Memory costs are not included; check your provider." });
  assert.equal(costExtras({ runUSD: 0.1, unpriced: false }), "Memory costs are not included; check your provider.");
});
