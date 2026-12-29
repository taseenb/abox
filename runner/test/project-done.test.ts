/**
 * A project's task is done when its changes are. Each member change that ends between runs gets its end on the thread's
 * record; once every recorded change has ended, all merged is done, one closed unmerged is blocked (named); until then
 * the thread waits. A drop or a new claim keeps the ends until the verdict. A plain thread goes with its one change.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { reconcileTerminalPulls } from "../src/daemon/finish.js";
import { stopIfContextGone } from "../src/daemon/contexts.js";
import { pruneClosedThreads } from "../src/daemon/discover.js";
import type { ActiveRun } from "../src/state.js";
import { dropThread, noteChanges, noteClaim, noteMemberEnded } from "../src/daemon/threads.js";
import type { ThreadRecord } from "../src/state.js";
import { putChange, validChanges } from "../src/state-changes.js";
import { ports, type Ports, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-12-06T12:00:00Z");
const at = (minutes: number): string => new Date(NOW + minutes * 60_000).toISOString();
const BRANCH = "agent/a-issue-1-add-a-flag";
const KEY = "fake:o/a#1";

const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });

interface Rig {
  d: Deps;
  io: Ports;
  ledger: Array<Record<string, unknown>>;
}

function rig(t: { after: (fn: () => void) => void }, changes: Array<{ id: string; state: "open" | "merged" | "closed" }>): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-done-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports({
    host: {
      changes: changes.map((change, index) => ({
        ...change,
        url: `https://example.invalid/${change.id.replace("#", "/pull/")}`,
        number: Number(change.id.split("#")[1]),
        head: BRANCH,
        updated_at: at(-30 + index),
      })),
    },
  });
  const ledger: Rig["ledger"] = [];
  const config = {
    projects: [],
    repos: [REPO("o/a"), REPO("o/b")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1 },
    mentions: { prefix: "/abox" },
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
      create: async () => sessionAt("ses_1", { created: 1, updated: 2 }),
      prompt: async () => ({}),
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => "20261206T120000000Z-0" },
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
  return { d: makeDeps(external), io, ledger };
}

/** A project task in review with two delivered member changes: `o/a#7` (the issue's own repository) and `o/b#3`. */
function projectThread(d: Deps): void {
  d.state.data.threads[KEY] = {
    state: "review",
    rounds: 1,
    repo: "o/a",
    project: "shop",
    changes: [
      { repo: "o/a", branch: BRANCH, change: "o/a#7" },
      { repo: "o/b", branch: BRANCH, change: "o/b#3" },
    ],
  };
}

const reconcile = async (d: Deps, slug: string): Promise<Set<string>> => reconcileTerminalPulls(d, d.config.repos.find((repo) => repo.slug === slug) as RepoConfig);
const replies = (io: Ports): string[] => io.events.calls.filter((call) => call.op === "reply").map((call) => String(call.arg.text));
const ends = (ledger: Rig["ledger"]): unknown[] => ledger.filter((event) => event.stage === "change_ended").map((event) => [event.repo, event.status, event.change]);

test("one member merged: the task waits, no comment, the end noted; both merged: done once; a repeat pass does nothing more", async (t) => {
  const { d, io, ledger } = rig(t, [
    { id: "o/a#7", state: "merged" },
    { id: "o/b#3", state: "merged" },
  ]);
  projectThread(d);

  // o/b's change has not ended as far as the record knows: o/a's alone waits
  const first = await reconcile(d, "o/a");
  assert.equal(first.size, 0, "not merged: the task waits for o/b");
  assert.deepEqual(replies(io), []);
  assert.equal(d.state.data.threads[KEY]?.state, "review");
  assert.deepEqual(d.state.data.threads[KEY]?.changes?.[0]?.ended, { state: "merged", at: at(-30) });
  assert.equal(d.state.data.threads[KEY]?.changes?.[1]?.ended, undefined);

  const second = await reconcile(d, "o/b");
  assert.deepEqual([...second], [KEY], "every change merged: merged");
  assert.equal(replies(io).length, 0);
  assert.equal(d.state.data.threads[KEY]?.state, "done");
  assert.deepEqual({ ...d.state.data.threads[KEY]?.completed, at: "" }, { state: "merged", change: "o/b#3", at: "", commented: true });
  assert.equal(d.state.data.threads[KEY]?.changes, undefined, "the verdict given: the ends go");
  assert.deepEqual(ends(ledger), [["o/b", "merged", "o/b#3"]]);

  for (const slug of ["o/a", "o/b", "o/a"]) await reconcile(d, slug);
  assert.equal(replies(io).length, 0, "said once");
  assert.equal(ends(ledger).length, 1);
  assert.equal(d.state.data.threads[KEY]?.completed?.change, "o/b#3");
});

for (const order of [["o/a", "o/b"], ["o/b", "o/a"]]) {
  test(`one merged and one closed (${order.join(" then ")}): blocked once, naming the change closed unmerged; never taken as merged after`, async (t) => {
    const { d, io, ledger } = rig(t, [
      { id: "o/a#7", state: "merged" },
      { id: "o/b#3", state: "closed" },
    ]);
    projectThread(d);

    const first = await reconcile(d, order[0] as string);
    assert.equal(first.size, 0);
    assert.deepEqual(replies(io), [], "the other is open as far as the record knows: the task waits");
    assert.equal(d.state.data.threads[KEY]?.state, "review");

    const second = await reconcile(d, order[1] as string);
    assert.equal(second.size, 0, "not merged");
    assert.equal(replies(io).length, 0);
    assert.equal(d.state.data.threads[KEY]?.state, "blocked");
    assert.equal(d.state.data.threads[KEY]?.completed?.state, "closed");
    assert.equal(d.state.data.threads[KEY]?.completed?.change, "o/b#3");
    assert.deepEqual(ends(ledger), [["o/b", "closed", "o/b#3"]]);

    for (const slug of ["o/a", "o/b", "o/a"]) assert.equal((await reconcile(d, slug)).size, 0, "o/a's merge is never the thread's");
    assert.equal(replies(io).length, 0, "said once");
    assert.equal(d.state.data.threads[KEY]?.completed?.change, "o/b#3", "the merged member is not remembered over the verdict");
    assert.equal(d.state.data.threads[KEY]?.state, "blocked");
  });
}

test("a change that is not one of the task's recorded changes is skipped; a member not yet delivered does not count", async (t) => {
  const { d, io } = rig(t, [
    { id: "o/a#6", state: "closed" },
    { id: "o/a#7", state: "merged" },
  ]);
  d.state.data.threads[KEY] = {
    state: "review",
    rounds: 1,
    repo: "o/a",
    project: "shop",
    changes: [
      { repo: "o/a", branch: BRANCH, change: "o/a#7" },
      { repo: "o/b", branch: BRANCH },
    ],
  };
  const merged = await reconcile(d, "o/a");
  assert.deepEqual([...merged], [KEY], "o/a#6 (an older change on the branch) skipped; o/a#7 the only recorded change: done");
  assert.equal(replies(io).length, 0);
  assert.equal(d.state.data.threads[KEY]?.completed?.change, "o/a#7");
});

test("a plain thread: its change merged is done at once, another change on its branch skipped", async (t) => {
  const { d, io } = rig(t, [
    { id: "o/a#6", state: "closed" },
    { id: "o/a#7", state: "merged" },
  ]);
  d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#7" }] };
  const merged = await reconcile(d, "o/a");
  assert.deepEqual([...merged], [KEY]);
  assert.equal(replies(io).length, 0);
  assert.equal(d.state.data.threads[KEY]?.state, "done");
  const record = d.state.data.threads[KEY];
  assert.ok(record?.since, "since when");
  assert.deepEqual({ ...record, since: "", completed: { ...record?.completed, at: "" } }, { state: "done", rounds: 0, repo: "o/a", since: "", completed: { state: "merged", change: "o/a#7", at: "", commented: true } });
});

test("each close of a plain thread's change records its own time: a plain reply after either is kept, no retry", async (t) => {
  // the rule `closedChange` (intents.ts) reads: blocked since no later than the close's time
  const closedSince = (d: Deps): boolean => {
    const record = d.state.data.threads[KEY];
    return record?.completed?.state === "closed" && Date.parse(record.since ?? "") <= Date.parse(record.completed.at);
  };
  const first = rig(t, [{ id: "o/a#7", state: "closed" }]);
  first.d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#7" }] };
  await reconcile(first.d, "o/a");
  assert.equal(first.d.state.data.threads[KEY]?.state, "blocked");
  assert.ok(closedSince(first.d), "the first close");

  // a retry's run delivered a new change, closed in turn: the record still holds the first close
  const second = rig(t, [{ id: "o/a#8", state: "closed" }]);
  const firstClose = { state: "closed" as const, change: "o/a#7", at: "2026-12-06T11:00:00.000Z", commented: true };
  second.d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", completed: firstClose, changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#8" }] };
  await reconcile(second.d, "o/a");
  const record = second.d.state.data.threads[KEY];
  assert.equal(record?.state, "blocked");
  assert.equal(record?.completed?.change, "o/a#8");
  assert.notEqual(record?.completed?.at, firstClose.at, "the second close's own time");
  assert.ok(closedSince(second.d), "the second close");
});

/** A plain thread followed in review with its change `o/a#7` delivered (or, with no change, between its claim and delivery). */
function plainThread(d: Deps, change?: string): void {
  d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, ...(change !== undefined ? { change } : {}) }] };
}

test("an older merged change on a plain thread's branch that is not its change does not mark it merged", async (t) => {
  const { d, io, ledger } = rig(t, [
    { id: "o/a#6", state: "merged" },
    { id: "o/a#7", state: "open" },
  ]);
  plainThread(d, "o/a#7");
  const merged = await reconcile(d, "o/a");
  assert.deepEqual([...merged], [], "o/a#6 is not the thread's change: skipped, not merged");
  assert.deepEqual(replies(io), []);
  assert.deepEqual(ends(ledger), []);
  assert.equal(d.state.data.threads[KEY]?.state, "review");
  assert.equal(d.state.data.threads[KEY]?.completed, undefined);
});

test("a plain thread's merged change held by a run is noted, and marks it merged only at the verdict after the run", async (t) => {
  const { d, io, ledger } = rig(t, [{ id: "o/a#7", state: "merged" }]);
  plainThread(d, "o/a#7");
  const run = { run_id: "run-1", source: "fake", thread: "o/a#1", repo: "o/a", branch: BRANCH, change: "o/a#7", session_id: "ses_1", phase: "correcting", correction: true, started_at: at(-5), slot: 0 } as unknown as ActiveRun;
  d.store.save(run);

  const held = await reconcile(d, "o/a");
  assert.deepEqual([...held], [], "held by the run: no verdict yet, not merged");
  assert.deepEqual(replies(io), []);
  assert.equal(d.state.data.threads[KEY]?.state, "review");
  assert.deepEqual(d.state.data.threads[KEY]?.changes?.[0]?.ended, { state: "merged", at: at(-30) }, "its end noted while the run goes on");

  d.store.clear(run.run_id);
  const after = await reconcile(d, "o/a");
  assert.deepEqual([...after], [KEY], "the verdict after the run: merged");
  assert.equal(replies(io).length, 0);
  assert.equal(d.state.data.threads[KEY]?.state, "done");
  assert.deepEqual(ends(ledger), [["o/a", "merged", "o/a#7"]]);
});

test("a followed plain thread skips a change on its branch it never recorded, and ends at its recorded change's verdict", async (t) => {
  const { d, io, ledger } = rig(t, [
    { id: "o/a#6", state: "merged" },
    { id: "o/a#7", state: "merged" },
  ]);
  plainThread(d);
  const first = await reconcile(d, "o/a");
  assert.deepEqual([...first], [], "between the claim and its delivery: no change recorded, nothing ends");
  assert.deepEqual(replies(io), [], "no end comment");
  assert.deepEqual(ends(ledger), [], "no change_ended line");
  assert.deepEqual(io.events.statuses, [], "no state sent");
  assert.equal(d.state.data.threads[KEY]?.state, "review");
  assert.equal("completed" in (d.state.data.threads[KEY] ?? {}), false, "no end recorded");

  // the delivery records its change
  noteChanges(d, { source: "fake", thread: "o/a#1", repo: "o/a" }, BRANCH, [{ repo: "o/a", change: "o/a#7" }]);
  const second = await reconcile(d, "o/a");
  assert.deepEqual([...second], [KEY]);
  assert.equal(replies(io).length, 0);
  assert.deepEqual(ends(ledger), [["o/a", "merged", "o/a#7"]], "o/a#6, never recorded, is never the thread's end");
  assert.equal(d.state.data.threads[KEY]?.completed?.change, "o/a#7");
});

test("a drop or a new claim keeps the ends until the verdict; the verdict's drop takes them", () => {
  const d = { state: { data: { threads: {} as Record<string, ThreadRecord> } } } as unknown as Deps;
  const ref = { source: "fake", thread: "o/a#1" };
  const seed = (): void => {
    d.state.data.threads[KEY] = {
      state: "waiting",
      rounds: 1,
      repo: "o/a",
      project: "shop",
      changes: [
        { repo: "o/a", branch: BRANCH, change: "o/a#7" },
        { repo: "o/b", branch: BRANCH, change: "o/b#3" },
      ],
    };
  };
  seed();
  assert.equal(noteMemberEnded(d, ref, "o/b", "o/b#3", { state: "closed", at: at(-5) }), true);
  assert.equal(noteMemberEnded(d, ref, "o/b", "o/b#3", { state: "merged", at: at(-1) }), false, "an end is noted once");
  assert.equal(noteMemberEnded(d, ref, "o/a", "o/a#9", { state: "merged", at: at(-1) }), false, "not a recorded change");
  const ended = { repo: "o/b", branch: BRANCH, change: "o/b#3", ended: { state: "closed" as const, at: at(-5) } };

  dropThread(d, ref);
  assert.deepEqual(d.state.data.threads[KEY], { state: "waiting", rounds: 0, repo: "o/a", project: "shop", changes: [ended] }, "released: the end stays");

  noteClaim(d, { ...ref, repo: "o/a", project: "shop" }, 1, BRANCH);
  assert.deepEqual(d.state.data.threads[KEY]?.changes, [ended, { repo: "o/a", branch: BRANCH }], "a new claim keeps it (its branch beside it)");

  dropThread(d, ref, { verdict: true });
  assert.equal(d.state.data.threads[KEY], undefined, "the verdict: nothing held, the record goes");

  seed();
  dropThread(d, ref);
  assert.equal(d.state.data.threads[KEY], undefined, "no end: dropped");
});

test("an end is read leniently and stays with its change only", () => {
  assert.deepEqual(
    validChanges([
      { repo: "o/a", branch: "b", change: "o/a#7", ended: { state: "merged", at: "2026-12-06T10:00:00.000Z" } },
      { repo: "o/b", branch: "b", change: "o/b#3", ended: { state: "gone", at: "x" } },
      { repo: "o/c", branch: "b", change: "o/c#1", ended: "merged" },
      { repo: "o/d", branch: "b", ended: { state: "closed", at: "2026-12-06T10:00:00.000Z" } },
    ]),
    [
      { repo: "o/a", branch: "b", change: "o/a#7", ended: { state: "merged", at: "2026-12-06T10:00:00.000Z" } },
      { repo: "o/b", branch: "b", change: "o/b#3" },
      { repo: "o/c", branch: "b", change: "o/c#1" },
      { repo: "o/d", branch: "b" },
    ],
  );
  const holder = { repo: "o/a", branch: "b", changes: [{ repo: "o/b", branch: "b", change: "o/b#3", ended: { state: "closed" as const, at: at(-5) } }] };
  putChange(holder, { repo: "o/b", branch: "b" });
  assert.deepEqual(holder.changes[0]?.ended, { state: "closed", at: at(-5) }, "noted again: the end stays");
  putChange(holder, { repo: "o/b", branch: "b", change: "o/b#4" });
  assert.equal(holder.changes[0]?.ended, undefined, "a new change: its end goes");
});

/** The fake source's thread `o/a#1` closed, as the origin's `Closes #1` does when its pull request merges. */
function closeIssue(io: Ports): void {
  io.events.threads.set("o/a#1", { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false });
}

test("the end posts nothing, a project's or a plain thread's: the source shows the merge or the close", async (t) => {
  const merged = rig(t, [
    { id: "o/a#7", state: "merged" },
    { id: "o/b#3", state: "merged" },
  ]);
  projectThread(merged.d);
  await reconcile(merged.d, "o/a");
  await reconcile(merged.d, "o/b");
  assert.deepEqual(replies(merged.io), []);
  assert.equal(merged.d.state.data.threads[KEY]?.state, "done");

  const blocked = rig(t, [
    { id: "o/a#7", state: "closed" },
    { id: "o/b#3", state: "merged" },
  ]);
  projectThread(blocked.d);
  await reconcile(blocked.d, "o/b");
  await reconcile(blocked.d, "o/a");
  assert.deepEqual(replies(blocked.io), []);
  assert.equal(blocked.d.state.data.threads[KEY]?.state, "blocked");

  // a plain thread's: the same
  const plain = rig(t, [{ id: "o/a#7", state: "merged" }]);
  plain.d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#7" }] };
  await reconcile(plain.d, "o/a");
  assert.deepEqual(replies(plain.io), []);
});

test("the origin's merge closes the issue; the task waits in review for the sibling, then done or blocked", async (t) => {
  for (const sibling of ["merged", "closed"] as const) {
    const { d, io } = rig(t, [
      { id: "o/a#7", state: "merged" },
      { id: "o/b#3", state: "open" },
    ]);
    projectThread(d);
    closeIssue(io);
    await reconcile(d, "o/a");
    await pruneClosedThreads(d, REPO("o/a"));
    assert.equal(d.state.data.threads[KEY]?.state, "review", "the closed issue waits for o/b#3");
    assert.equal(d.state.data.threads[KEY]?.changes?.[1]?.change, "o/b#3", "the sibling is still followed");
    assert.deepEqual(replies(io), []);

    io.host.heldChanges.get("o/b#3")!.state = sibling;
    await reconcile(d, "o/b");
    assert.equal(d.state.data.threads[KEY]?.state, sibling === "merged" ? "done" : "blocked");
    assert.equal(replies(io).length, 0);
    await pruneClosedThreads(d, REPO("o/a"));
    // the verdict's task was engaged on a closed issue: no close notice
    assert.equal(replies(io).length, 0);
    await pruneClosedThreads(d, REPO("o/a"));
    assert.equal(replies(io).length, 0, "nothing more");
  }
});

function activeRun(d: Deps, change: string): ActiveRun {
  const run = {
    run_id: "run-1", source: "fake", thread: "o/a#1", repo: "o/a", branch: BRANCH, change, session_id: "ses_1",
    phase: "building", project: "shop", correction: true, started_at: at(-5), slot: 0,
  } as unknown as ActiveRun;
  d.store.save(run);
  return run;
}

test("in a run, its own change merging reads the others: one still open, the thread waits; all merged, done", async (t) => {
  const waiting = rig(t, [
    { id: "o/a#7", state: "merged" },
    { id: "o/b#3", state: "open" },
  ]);
  projectThread(waiting.d);
  const run = activeRun(waiting.d, "o/a#7");
  const own = waiting.io.host.heldChanges.get("o/a#7")!;
  assert.equal(await stopIfContextGone(waiting.d, run, { change: { ...own, number: 7 } as never, closed: false }), true);
  assert.equal(waiting.d.state.data.threads[KEY]?.state, "review");
  assert.deepEqual(waiting.d.state.data.threads[KEY]?.changes?.map((member) => member.ended?.state), ["merged", undefined]);
  assert.deepEqual(replies(waiting.io), []);
  // the issue closed by that merge does not end a later run of the task either
  const again = activeRun(waiting.d, "o/b#3");
  closeIssue(waiting.io);
  assert.equal(await stopIfContextGone(waiting.d, again, { change: null, closed: true }), false);
  assert.equal(waiting.d.state.data.threads[KEY]?.state, "review");

  const done = rig(t, [
    { id: "o/a#7", state: "merged" },
    { id: "o/b#3", state: "merged" },
  ]);
  projectThread(done.d);
  const last = activeRun(done.d, "o/a#7");
  const mine = done.io.host.heldChanges.get("o/a#7")!;
  assert.equal(await stopIfContextGone(done.d, last, { change: mine as never, closed: false }), true);
  assert.equal(done.d.state.data.threads[KEY]?.state, "done");
  assert.equal(replies(done.io).length, 0);
});

test("in a run, a plain thread's recorded change ending is its verdict by the recorded-changes rule, the merged set holding it; an unrecorded one is announced", async (t) => {
  const plain = (d: Deps, change: string): ActiveRun => {
    const run = { ...activeRun(d, change), project: undefined } as ActiveRun;
    d.store.save(run);
    return run;
  };
  const recorded = rig(t, [{ id: "o/a#7", state: "merged" }]);
  recorded.d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#7" }] };
  const run = plain(recorded.d, "o/a#7");
  const own = recorded.io.host.heldChanges.get("o/a#7")!;
  assert.equal(await stopIfContextGone(recorded.d, run, { change: own as never, closed: false }), true);
  assert.equal(recorded.d.state.data.threads[KEY]?.state, "done");
  assert.deepEqual({ ...recorded.d.state.data.threads[KEY]?.completed, at: "" }, { state: "merged", change: "o/a#7", at: "", commented: true });
  assert.equal(replies(recorded.io).length, 0);

  // the thread recorded another change: the run's own is announced as it is (closed: blocked, not merged)
  const other = rig(t, [{ id: "o/a#8", state: "closed" }]);
  other.d.state.data.threads[KEY] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: BRANCH, change: "o/a#7" }] };
  const second = plain(other.d, "o/a#8");
  const closed = other.io.host.heldChanges.get("o/a#8")!;
  assert.equal(await stopIfContextGone(other.d, second, { change: closed as never, closed: false }), true);
  assert.equal(other.d.state.data.threads[KEY]?.state, "blocked");
  assert.equal(other.d.state.data.threads[KEY]?.completed?.change, "o/a#8");
});
