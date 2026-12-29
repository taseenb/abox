/**
 * e2e family PIN-A: a plain task whose repository joins a project stays a one-repository task. Its
 * correction opens no sibling draft and keeps the plain branch, and a change in the new sibling named like the task's
 * branch is not read as the task's.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { join } from "node:path";

import {
  currentState,
  deliverInitialBuild,
  issueComments,
  labelSet,
  leadSessionCount,
  ledgerEvents,
  mention,
  noGoldens,
  runUntil,
  threadRecord,
  writeJson,
} from "./e2e-harness.js";
import { addMember, correctionStarts, pinRig, PLAIN_BRANCH, prsOf, setShop, subjectOn } from "./e2e-pin-rig.js";

noGoldens();

/** A plain task on `o/r#1` delivered (PR 101), then `o/r` and the new `o/site` made the project `shop`. */
async function joined(t: Parameters<typeof pinRig>[0]): Promise<Awaited<ReturnType<typeof pinRig>>> {
  const rig = await pinRig(t, { corrections: true });
  await deliverInitialBuild(rig.h);
  assert.equal(threadRecord(rig.h, "o/r#1")?.project, undefined);
  addMember(rig.h, "o/site");
  setShop(rig.h, ["o/r", "o/site"]);
  return rig;
}

test("PINA1: a plain task's repository joins a project; `/abox` on its PR is a plain correction on the plain branch", async (t) => {
  const { h, server } = await joined(t);
  const leads = leadSessionCount(server);
  mention(h, 101, "/abox also append a corrected line");
  await runUntil(h, () => leadSessionCount(server) > leads, 6);
  const run = currentState(h).runs?.[0] ?? currentState(h).active;
  assert.equal(run?.correction, true, "the correction started");
  assert.equal(run?.project, undefined, "the run is the repository's, not the project's");
  assert.equal(run?.members, undefined);
  await runUntil(h, () => /\[correction\]$/.test(subjectOn(h, "o/r", PLAIN_BRANCH)) || labelSet(h).has("agent:blocked"), 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.match(subjectOn(h, "o/r", PLAIN_BRANCH), /\(#1\) \[correction\]$/);
  assert.deepEqual(prsOf(h, "o/site"), [], "no sibling draft");
  assert.equal(subjectOn(h, "o/site", PLAIN_BRANCH), "", "nothing pushed to o/site");
  assert.equal(prsOf(h, "o/r").length, 1, "no second PR on o/r");
  assert.equal(existsSync(join(h.dir, "workspace", "project.shop@0")), false, "no project slot");
  const record = threadRecord(h, "o/r#1");
  assert.equal(record?.project, undefined);
  assert.equal(record?.repo, "o/r");
  assert.equal(record?.changes?.[0]?.branch, PLAIN_BRANCH, "the branch in changes");
  const [start] = correctionStarts(ledgerEvents(h));
  assert.equal(start?.project, undefined, "the ledger's correction is a plain run");
});

test("PINA2: a merged change in the new sibling named like the plain task's branch is not the task's", async (t) => {
  const { h } = await joined(t);
  // o/site's PR #1 (the plain issue's number) on a branch named like the task's, merged
  const at = new Date().toISOString();
  writeJson(join(h.dir, "prs-o_site.json"), [
    {
      number: 1,
      url: "https://github.com/o/site/pull/1",
      headRefName: PLAIN_BRANCH,
      baseRefName: "main",
      state: "MERGED",
      mergedAt: at,
      updatedAt: at,
      isDraft: false,
      isCrossRepository: false,
      title: "Add a feature",
    },
  ]);
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed !== undefined, 4);
  const record = threadRecord(h, "o/r#1");
  assert.equal(record?.completed, undefined, "the plain task's own PR is still open");
  assert.equal(record?.state, "review");
  assert.equal(labelSet(h).has("agent:review"), true);
  assert.doesNotMatch(issueComments(h), /was merged/);
});
