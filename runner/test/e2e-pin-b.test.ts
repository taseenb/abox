/**
 * e2e family PIN-B: a project task keeps the project its claim recorded. A member that leaves the
 * project stays the task's while its PR is open, and the task's origin stays. A project gone from the box refuses the
 * task's next run with one public line.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import { currentState, issueComments, labelSet, leadSessionCount, ledgerEvents, mention, noGoldens, runUntil, threadRecord } from "./e2e-harness.js";
import { correctionStarts, projectTask, PROJECT_BRANCH, prsOf, setShop } from "./e2e-pin-rig.js";
import { changesOf } from "../src/state-changes.js";

noGoldens();

test("PINB1: a member leaves the project with the task's PRs open; `/abox` on the origin's PR keeps the recorded unit", async (t) => {
  const { h, server } = await projectTask(t);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.equal(prsOf(h, "o/site").length, 1, "o/site's draft");
  setShop(h, ["o/r"]);
  const leads = leadSessionCount(server);
  mention(h, Number(prsOf(h, "o/r")[0]?.number), "/abox also correct it");
  await runUntil(h, () => leadSessionCount(server) > leads, 6);
  const run = currentState(h).active;
  assert.equal(run?.correction, true, "the correction started");
  assert.equal(run?.project, "shop");
  assert.equal(run?.repo, "o/r");
  assert.deepEqual(run?.members, [
    { repo: "o/r", folder: "r" },
    { repo: "o/site", folder: "site" },
  ]);
  const prompt = String(server.prompts.at(-1)?.text ?? "");
  assert.match(prompt, /`site\/` holds `o\/site`/, "the prompt names the member that left, its PR still open");
  const [start] = correctionStarts(ledgerEvents(h));
  assert.deepEqual(start?.repos, ["o/r", "o/site"]);
  await runUntil(h, () => currentState(h).active === null, 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  const record = threadRecord(h, "o/r#1");
  assert.equal(record?.repo, "o/r", "the origin unchanged");
  assert.equal(record?.project, "shop");
  // a project record holds its branch in changes only (no top-level mirror)
  assert.deepEqual(changesOf(record ?? {}).find((entry) => entry.repo === "o/r")?.branch, PROJECT_BRANCH);
  assert.equal(record !== undefined && "branch" in record, false);
  assert.equal(prsOf(h, "o/r").length, 1);
  assert.equal(prsOf(h, "o/site").length, 1);
});

test("PINB2: the project removed; `/abox` on its task's PR is refused with one public line and no run", async (t) => {
  const { h, server } = await projectTask(t);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  setShop(h, null);
  const leads = leadSessionCount(server);
  const runs = ledgerEvents(h).filter((event) => event.stage === "run_started").length;
  mention(h, Number(prsOf(h, "o/r")[0]?.number), "/abox once more");
  await runUntil(h, () => /no longer on the box/.test(issueComments(h)), 4);
  assert.match(
    issueComments(h),
    /This task's project, shop, is no longer on the box, so it cannot run again\. Open a new issue for more work\./,
  );
  await runUntil(h, () => false, 2);
  assert.equal(leadSessionCount(server), leads, "no run");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "run_started").length, runs, "no run started");
  assert.equal((issueComments(h).match(/no longer on the box/g) ?? []).length, 1, "said once");
  assert.equal(threadRecord(h, "o/r#1")?.project, "shop");
});
