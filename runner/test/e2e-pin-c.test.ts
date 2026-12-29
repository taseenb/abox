/**
 * e2e family PIN-C: a project run keeps the members it claimed. A member removed from the project and
 * another added while it builds: it delivers the members it started with, the removed member's edits included, and
 * the added one is the next task's.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { currentState, issueComments, labelSet, leadSessionCount, ledgerEvents, mention, noGoldens, runUntil, threadRecord } from "./e2e-harness.js";
import { addMember, pinRig, PROJECT_BRANCH, prsOf, setShop, subjectOn } from "./e2e-pin-rig.js";

noGoldens();

test("PINC1: a member removed and one added mid-run; the run delivers the members it started with", async (t) => {
  const { h, server } = await pinRig(t, { leadFile: "r/feature.txt" });
  addMember(h, "o/site");
  setShop(h, ["o/r", "o/site"]);
  mention(h, 1, "/abox");
  await runUntil(h, () => leadSessionCount(server) > 0);
  const claimed = [
    { repo: "o/r", folder: "r" },
    { repo: "o/site", folder: "site" },
  ];
  assert.deepEqual(currentState(h).active?.members, claimed, "the run records its members at claim");
  // the configuration changes under the running task: o/site leaves the project, o/new joins it
  addMember(h, "o/new");
  setShop(h, ["o/r", "o/new"]);
  const slot = join(h.dir, "workspace", "project.shop@0");
  writeFileSync(join(slot, "site", "feature.txt"), "the feature\n");
  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.deepEqual(prsOf(h, "o/r").map((pr) => pr.headRefName), [PROJECT_BRANCH]);
  assert.deepEqual(prsOf(h, "o/site").map((pr) => pr.headRefName), [PROJECT_BRANCH], "the removed member's edits delivered");
  assert.deepEqual(prsOf(h, "o/new"), [], "the added member is not the run's");
  assert.equal(subjectOn(h, "o/new", PROJECT_BRANCH), "");
  assert.equal(existsSync(join(h.dir, "workspace", "project.shop@0", "new")), false);
  const start = ledgerEvents(h).find((event) => event.stage === "run_started");
  assert.deepEqual(start?.repos, ["o/r", "o/site"]);
  const record = threadRecord(h, "o/r#1");
  assert.deepEqual(
    (record?.changes as Array<Record<string, unknown>> | undefined)?.map((entry) => entry.repo),
    ["o/r", "o/site"],
  );
  assert.match(issueComments(h), /\[o\/site#\d+\]\(/);
});
