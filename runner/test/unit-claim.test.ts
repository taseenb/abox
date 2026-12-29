/**
 * The unit at the claim. One unit (`units.ts`): a lone repository is a flat unit of one, a project a nested
 * unit of its members. A claim records the unit's name and layout on the thread's record and the run; the same task
 * claimed flat (a lone repository) and nested (a project of one member) is the same claim; the scheduler reads a flat
 * run with or without its recorded unit alike.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { parseConfig, type AgentdConfig } from "../src/config.js";
import type { Deps } from "../src/daemon/deps.js";
import { RunStore } from "../src/daemon/runstore.js";
import { othersOf } from "../src/daemon/schedule.js";
import { claimKeys, claimOf, slotUnitOf, threadUnitOf } from "../src/daemon/thread-unit.js";
import { noteClaim, recordOf } from "../src/daemon/threads.js";
import { branchFor } from "../src/run/branch.js";
import { emptyState, type ActiveRun } from "../src/state.js";
import { unitCap, unitOf, unitOfRun } from "../src/units.js";

const lone = (): AgentdConfig => parseConfig({ schema_version: 4, repos: [{ slug: "acme/web", base: "main", max_parallel_runs: 2 }] });
const ofOne = (): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [{ slug: "acme/web", base: "main", max_parallel_runs: 2 }],
    projects: [{ name: "shop", repos: ["acme/web"], max_parallel_runs: 2 }],
  });

function deps(config: AgentdConfig): Deps {
  const state = emptyState();
  const store = new RunStore({ data: state, save: () => undefined });
  store.slots = 4;
  store.caps = unitCap;
  store.unitOf = (slug) => unitOf(config, slug);
  return { config, state: { data: state, save: () => undefined }, store } as unknown as Deps;
}

const AT = { source: "github", thread: "acme/web#1", repo: "acme/web" };

/** A new task's claim as triage takes it: its unit, its branch, its run's keys and slot, the record's note. */
function claimNew(d: Deps): { branch: string; keys: ReturnType<typeof claimKeys>; slot: number; folder: string } {
  const claimed = claimOf(d, AT, threadUnitOf(d, AT, AT.repo));
  const branch = branchFor("issue-1", "Fix the cart", claimed.folder);
  const keys = claimKeys(claimed);
  const slot = d.store.freeSlot(unitOfRun(d.config, { repo: AT.repo, ...keys })) ?? -1;
  noteClaim(d, { ...AT, ...keys }, 1, branch);
  return { branch, keys, slot, folder: claimed.folder };
}

test("a claim records its unit: a lone repository's flat (its folder \"\"), a project's nested, on the record and the run", () => {
  const flat = deps(lone());
  const one = claimNew(flat);
  assert.deepEqual(one.keys, { unit: { name: "acme/web", layout: "flat" } }, "a flat run records no project and no members");
  assert.equal(one.folder, "");
  assert.deepEqual(recordOf(flat, AT)?.unit, { name: "acme/web", layout: "flat" });
  assert.equal(recordOf(flat, AT)?.project, undefined);

  const nested = deps(ofOne());
  const two = claimNew(nested);
  assert.deepEqual(two.keys, { unit: { name: "shop", layout: "nested" }, project: "shop", members: [{ repo: "acme/web", folder: "web" }] });
  assert.deepEqual(recordOf(nested, AT)?.unit, { name: "shop", layout: "nested" });
  assert.equal(recordOf(nested, AT)?.project, "shop", "the project is recorded beside the unit");
});

test("flat and nested alike: the same task claimed in a lone repository and in a project of one member is the same claim", () => {
  const flat = deps(lone());
  const nested = deps(ofOne());
  const one = claimNew(flat);
  const two = claimNew(nested);
  // the branch form follows the unit: a nested one's names the member's folder, a flat one's none
  assert.equal(one.branch, "agent/issue-1-fix-the-cart");
  assert.equal(two.branch, "agent/web-issue-1-fix-the-cart");
  const record = (d: Deps, branch: string) => {
    const { unit: _unit, project: _project, ...rest } = recordOf(d, AT)!;
    return { ...rest, changes: rest.changes?.map((entry) => ({ ...entry, branch: entry.branch === branch ? "BRANCH" : entry.branch })) };
  };
  assert.deepEqual(record(flat, one.branch), record(nested, two.branch), "the same record but for its unit");
  assert.deepEqual(record(flat, one.branch), { state: "idle", rounds: 1, repo: "acme/web", changes: [{ repo: "acme/web", branch: "BRANCH" }] });
  assert.equal(one.slot, two.slot, "the same slot");
  // the same repositories, each once: the flat unit's one member is the repository itself
  const unitOne = unitOfRun(flat.config, { repo: AT.repo, ...one.keys });
  const unitTwo = unitOfRun(nested.config, { repo: AT.repo, ...two.keys });
  assert.deepEqual(unitOne.members.map((member) => member.repo.slug), unitTwo.members.map((member) => member.repo.slug));
  assert.equal(unitOne.cap, unitTwo.cap);
  // the queue waits for the same unit the claim takes
  assert.equal(slotUnitOf(flat, AT.repo, AT)?.key, unitOne.key);
  assert.equal(slotUnitOf(nested, AT.repo, AT)?.key, unitTwo.key);
});

function run(id: string, overrides: Partial<ActiveRun>): ActiveRun {
  return { run_id: id, source: "github", thread: `acme/web#${id}`, repo: "acme/web", phase: "building", slot: 0, areas: ["src"], ...overrides } as ActiveRun;
}

test("the scheduler reads a flat run with or without its recorded unit alike", () => {
  const d = deps(ofOne());
  const mine = run("1", {});
  d.store.save(mine);
  d.store.save(run("2", { slot: 1 }));
  d.store.save(run("3", { project: "shop", unit: { name: "shop", layout: "nested" }, members: [{ repo: "acme/web", folder: "web" }] }));
  const before = othersOf(d, mine).map((other) => other.run_id);
  assert.deepEqual(before, ["2", "3"], "its repository's run, and the project's run on it (across units)");
  mine.unit = { name: "acme/web", layout: "flat" };
  d.store.list().find((other) => other.run_id === "2")!.unit = { name: "acme/web", layout: "flat" };
  assert.deepEqual(othersOf(d, mine).map((other) => other.run_id), before);
});
