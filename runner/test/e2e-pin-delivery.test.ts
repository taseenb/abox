/**
 * e2e family PIN-DELIVERY: a project's drafts are recorded as they open, so a block after the origin's keeps it; a
 * correction records a member's open PR the thread lacks and pushes to it; a member's PR merged during a run is noted
 * then, the run goes on, and the verdict after it counts that member.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  connect,
  currentState,
  git,
  harness,
  issueComments,
  labelSet,
  leadSessionCount,
  ledgerEvents,
  mention,
  noGoldens,
  readJson,
  runUntil,
  setIssueState,
  startFakeServer,
  threadRecord,
  writeJson,
  type FakeServer,
  type Harness,
  shownOn,
} from "./e2e-harness.js";
import { addMember, correctionStarts, PROJECT_BRANCH, prsOf, setShop } from "./e2e-pin-rig.js";

noGoldens();

/** `shop` (`o/r`, `o/site`); the build's lead writes `r/feature.txt`, the correction's `corrected`; each turn `polls` polls. */
async function shopTask(t: { after: (fn: () => Promise<void>) => void }, corrected: string, polls = 2): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: polls,
      leadTurns: [
        { file: "r/feature.txt", content: "implemented\n" },
        { file: corrected, content: "implemented\ncorrected\n", finalText: "Added the requested correction." },
      ],
    },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  addMember(h, "o/site");
  setShop(h, ["o/r", "o/site"]);
  return { h, server };
}

/** The build's session started; the test writes `site/feature.txt` while it works. */
async function startBuild(h: Harness, server: FakeServer): Promise<void> {
  mention(h, 1, "/abox");
  await runUntil(h, () => leadSessionCount(server) > 0);
  writeFileSync(join(h.dir, "workspace", "project.shop@0", "site", "feature.txt"), "implemented\n");
}

const recordedChange = (h: Harness, slug: string): Record<string, any> | undefined =>
  (threadRecord(h, "o/r#1")?.changes as Array<Record<string, any>> | undefined)?.find((entry) => entry.repo === slug && entry.change !== undefined);

/** The subjects on `branch` in a repository's origin, newest first. */
function subjects(h: Harness, slug: string): string[] {
  return git(["log", "--format=%s", PROJECT_BRANCH], join(h.dir, `${slug.replace("/", "__")}.git`)).toString().trim().split("\n");
}

/** A correction from `/abox` on o/r's PR, run to its end. */
async function correct(h: Harness, server: FakeServer): Promise<void> {
  const leads = leadSessionCount(server);
  mention(h, Number(prsOf(h, "o/r")[0]?.number), "/abox please correct it");
  await runUntil(h, () => leadSessionCount(server) > leads, 6);
  assert.equal(correctionStarts(ledgerEvents(h)).length, 1, issueComments(h));
  await runUntil(h, () => currentState(h).active === null, 18);
}

test("PIND1: o/site's draft refused after o/r's opened: the block keeps o/r's draft on the record; `/abox` pushes to it", async (t) => {
  const { h, server } = await shopTask(t, "r/feature.txt");
  writeJson(join(h.dir, "rate-limit.json"), { match: "POST /repos/o/site/pulls", status: 422, message: "Validation Failed" });
  await startBuild(h, server);
  await runUntil(h, () => recordedChange(h, "o/r") !== undefined, 18);
  assert.equal(prsOf(h, "o/r").length, 1, "o/r's draft");
  assert.equal(prsOf(h, "o/site").length, 0, "o/site's refused");
  assert.equal(recordedChange(h, "o/r")?.branch, PROJECT_BRANCH, "recorded as it opened");

  // GitHub's refusal is final: the run blocks at once, not at the delivery's deadline, and the
  // record keeps o/r's draft
  await runUntil(h, () => labelSet(h).has("agent:blocked"), 4);
  assert.equal(labelSet(h).has("agent:blocked"), true, issueComments(h));
  assert.doesNotMatch(issueComments(h), /did not complete within the session timeout/);
  assert.match(issueComments(h), /o\/site: the branch was pushed but the draft change could not be created/);
  assert.match(recordedChange(h, "o/r")?.change ?? "", /^o\/r#/);

  rmSync(join(h.dir, "rate-limit.json"));
  await correct(h, server);
  assert.equal(prsOf(h, "o/r").length, 1, "pushed to o/r's draft, no second");
  assert.equal(subjects(h, "o/r")[0], "agent: Add a feature (#1) [correction]", issueComments(h));
});

test("PIND2: o/site's open PR missing from the record: the correction records it, prepares o/site at the branch, pushes to the PR", async (t) => {
  const { h, server } = await shopTask(t, "site/feature.txt");
  await startBuild(h, server);
  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  assert.equal(prsOf(h, "o/site").length, 1, issueComments(h));
  // o/site's PR is not on the record (a restart cut the save that noted it)
  const state = readJson<Record<string, any>>(join(h.state, "state.json"), {});
  const record = state.threads["github:o/r#1"];
  record.changes = (record.changes as Array<Record<string, any>>).filter((entry) => entry.repo !== "o/site");
  writeJson(join(h.state, "state.json"), state);
  assert.equal(recordedChange(h, "o/site"), undefined);

  await correct(h, server);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.match(recordedChange(h, "o/site")?.change ?? "", /^o\/site#/, "recorded at the correction's start");
  assert.equal(prsOf(h, "o/site").length, 1, "no second PR");
  assert.deepEqual(subjects(h, "o/site"), ["agent: Add a feature (o/r#1) [correction]", "agent: Add a feature (o/r#1)", "initial"], "a fast-forward from the branch's head");
});

test("PIND3: o/site's PR merged during a correction: noted then, the run goes on, the verdict after counts it merged", async (t) => {
  const { h, server } = await shopTask(t, "r/feature.txt", 6);
  // two slots: discovery's whole pass runs beside a run in flight (one slot reads only mentions then)
  writeJson(join(h.dir, "capacity.json"), { slots: 2, computed: 2, limited_by: "cpu", override: 0 });
  await startBuild(h, server);
  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  assert.equal(prsOf(h, "o/site").length, 1, issueComments(h));

  const leads = leadSessionCount(server);
  mention(h, Number(prsOf(h, "o/r")[0]?.number), "/abox please correct it");
  await runUntil(h, () => leadSessionCount(server) > leads, 6);
  const path = join(h.dir, "prs-o_site.json");
  const prs = readJson<Array<Record<string, any>>>(path, []);
  for (const pr of prs) Object.assign(pr, { state: "MERGED", mergedAt: new Date().toISOString(), updatedAt: new Date().toISOString() });
  writeJson(path, prs);
  await runUntil(h, () => recordedChange(h, "o/site")?.ended !== undefined, 4);
  assert.equal(recordedChange(h, "o/site")?.ended?.state, "merged", "noted during the run");
  assert.notEqual(currentState(h).active, null, "the run goes on: o/r's PR is open");

  await runUntil(h, () => currentState(h).active === null, 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.equal(threadRecord(h, "o/r#1")?.completed, undefined, "o/r's PR still open: the task waits");
  const origin = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  for (const pr of origin) Object.assign(pr, { state: "MERGED", mergedAt: new Date().toISOString(), updatedAt: new Date().toISOString() });
  writeJson(join(h.dir, "prs.json"), origin);
  setIssueState(h, "CLOSED");
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed?.state === "merged", 6);
  assert.equal(threadRecord(h, "o/r#1")?.completed?.state, "merged", issueComments(h));
  // the verdict posts nothing: no list, no status
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*/);
  assert.doesNotMatch(shownOn(h), /This task's draft/);
});
