import assert from "node:assert/strict";
import { DatabaseSync } from "node:sqlite";
import { test } from "node:test";

import { Index, INDEX_VERSION } from "../src/observe/index.js";
import { foldRun, runStages, type LedgerLine } from "../src/observe/runs.js";
import { sortEvents } from "./observe-oracle.js";
import { foldLedger, parseLedger } from "./observe-oracle.js";
import { NOW, projectEvents, R_DELIVERED, R_PROJECT, sampleEvents, sampleLedger } from "./ledger-fixture.js";
import { makeState, type TestState } from "./observe-state.js";

// a project run's `run_started` line names its project and every member; the web's index finds the run by
// any member.

const both = (): string => sampleLedger([...sampleEvents(), ...projectEvents()]);

const open = (state: TestState): Index => new Index({ stateDir: state.stateDir, dir: state.own, now: () => NOW, minSyncMs: 0, retentionDays: () => null });

function withIndex(ledger: string, work: (index: Index, state: TestState) => void): void {
  const state = makeState({ ledger });
  const index = open(state);
  try {
    work(index, state);
  } finally {
    index.close();
    state.cleanup();
  }
}

test("the fold keeps a project run's project and members, the origin first; a plain run has neither key", () => {
  const row = foldRun(sortEvents(projectEvents() as LedgerLine[]), Math.floor(NOW / 1000));
  assert.equal(row.repo, "acme/web");
  assert.equal(row.project, "shop");
  assert.deepEqual(row.repos, ["acme/web", "acme/api"]);
  const plain = foldLedger(parseLedger(sampleLedger()), Math.floor(NOW / 1000));
  assert.ok(plain.every((run) => !("project" in run) && !("repos" in run)), "a plain run's row has no new key");
});

test("a run's stages leave out project and repos, as they leave out its repository", () => {
  const stages = runStages(projectEvents() as LedgerLine[]);
  const started = stages.find((stage) => stage.stage === "run_started");
  assert.ok(started);
  assert.equal("project" in started.fields, false);
  assert.equal("repos" in started.fields, false);
  assert.equal(started.fields.branch, "abox/14");
});

test("the runs list, its text and the stats find a project run by any member; a plain run by its repository", () =>
  withIndex(both(), (index) => {
    assert.deepEqual(index.runs({ repo: "acme/api" }).runs.map((run) => run.run_id), [R_PROJECT]);
    assert.equal(index.runs({ repo: "acme/web" }).runs.length, 10, "the nine plain runs and the project run");
    assert.deepEqual(index.runs({ q: "shop" }).runs.map((run) => run.run_id), [R_PROJECT]);
    const found = index.runs({ repo: "acme/api" }).runs[0];
    assert.equal(found?.project, "shop");
    assert.deepEqual(found?.repos, ["acme/web", "acme/api"]);
    const oracle = foldLedger(parseLedger(both()), Math.floor(NOW / 1000)).reverse();
    assert.deepEqual(index.runs({ limit: 200 }).runs, oracle, "every row is the fold's");
    const api = index.breakdown("model", "2026-11-01", "2026-11-03", "acme/api");
    assert.equal(api.total_usd, 0.2, "the stats count the project run under its member");
    assert.ok(api.groups.length > 0);
    assert.equal(index.breakdown("model", "2026-11-01", "2026-11-03", "acme/none").groups.length, 0);
  }));

test("a plain run's rows are unchanged by a project run beside it", () =>
  withIndex(both(), (index) => {
    const alone = foldLedger(parseLedger(sampleLedger()), Math.floor(NOW / 1000));
    const delivered = index.runs({ limit: 200 }).runs.find((run) => run.run_id === R_DELIVERED);
    assert.deepEqual(delivered, alone.find((run) => run.run_id === R_DELIVERED));
  }));

test("an index of another version is rebuilt from the ledger, a plain run on one repository, a project run on each member", () => {
  const state = makeState({ ledger: both() });
  try {
    state.own.ensure();
    const old = new DatabaseSync(state.own.path("index.sqlite"));
    old.exec(`CREATE TABLE runs (run_id TEXT PRIMARY KEY, repo TEXT NOT NULL); PRAGMA user_version = ${INDEX_VERSION - 1}`);
    old.close();
    const index = open(state);
    assert.equal(index.rebuilt, true);
    index.sync(true);
    assert.deepEqual(index.runs({ repo: "acme/api" }).runs.map((run) => run.run_id), [R_PROJECT]);
    index.close();
    const db = new DatabaseSync(state.own.path("index.sqlite"), { readOnly: true });
    try {
      const rows = db.prepare("SELECT run_id, repo FROM run_repos WHERE run_id IN (?, ?) ORDER BY run_id, repo").all(R_DELIVERED, R_PROJECT);
      assert.deepEqual(rows.map((row) => ({ ...row })), [
        { run_id: R_DELIVERED, repo: "acme/web" },
        { run_id: R_PROJECT, repo: "acme/api" },
        { run_id: R_PROJECT, repo: "acme/web" },
      ]);
    } finally {
      db.close();
    }
  } finally {
    state.cleanup();
  }
});

// the web's Project filter
test("the runs list finds a repository in any case and a project by its name", () => {
  const state = makeState({ ledger: both() });
  try {
    const index = open(state);
    try {
      index.sync(true);
      assert.deepEqual(index.runs({ repo: "ACME/Api" }).runs.map((run) => run.run_id), [R_PROJECT]);
      assert.equal(index.runs({ repo: "Acme/Web" }).runs.length, 10, "the nine plain runs and the project run");
      assert.deepEqual(index.runs({ project: "shop" }).runs.map((run) => run.run_id), [R_PROJECT]);
      assert.deepEqual(index.runs({ project: "SHOP" }).runs.map((run) => run.run_id), [R_PROJECT]);
      assert.equal(index.runs({ project: "tools" }).runs.length, 0);
      assert.equal(index.breakdown("model", "2026-11-01", "2026-11-03", "ACME/API").total_usd, 0.2, "the stats' filter too");
    } finally {
      index.close();
    }
  } finally {
    state.cleanup();
  }
});

test("the search's repository filter finds a project run's trail by any member", async () => {
  const state = makeState({ ledger: both() });
  await state.writeTrail(R_PROJECT, { issue: 14 });
  await state.writeTrail(R_DELIVERED, { issue: 7 });
  const index = open(state);
  try {
    const hits = index.search({ q: "git", repo: "acme/api", limit: 200 }).hits;
    assert.ok(hits.length > 0);
    assert.ok(hits.every((hit) => hit.run_id === R_PROJECT), "only the project run is on acme/api");
    assert.ok(index.search({ q: "git", repo: "acme/web", limit: 200 }).hits.some((hit) => hit.run_id === R_DELIVERED));
  } finally {
    index.close();
    state.cleanup();
  }
});
