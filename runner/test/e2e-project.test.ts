/**
 * e2e family PROJECT: an issue on a project's member triages and builds in the project's slot and is delivered with a
 * draft PR per changed member, each validated before any push; a failing member test blocks it with nothing pushed;
 * `/abox` on the sibling's PR corrects the task in the slot, both branches pushed; both PRs merged is done, one closed
 * unmerged is blocked. A repository outside the project keeps its own task. No goldens: what it checks is agentd's
 * composition (the slot, the prompts, the record, the PRs and their bodies), not GitHub's view.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  addRepo,
  connect,
  git,
  harness,
  issueComments,
  labelSet,
  leadSessionCount,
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
  ledgerEvents,
} from "./e2e-harness.js";

noGoldens();

const BRANCH = "agent/r-issue-1-add-a-feature";

/** Commits an `AGENTS.md` to the clone's `main` and pushes it to its origin. */
function pushAgentsMd(seed: string, text: string): void {
  writeFileSync(join(seed, "AGENTS.md"), text);
  git(["add", "AGENTS.md"], seed);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-m", "agents"], seed);
  git(["push", "origin", "main"], seed);
}

/** `o/r` (the harness's) and `o/site`, each with its own origin and `AGENTS.md`, in the project `shop`. */
function shop(h: Harness): void {
  pushAgentsMd(join(h.dir, "seed"), "R-AGENTS-MARKER: the r repository's rules\n");
  addRepo(h, "o/site", [], {});
  pushAgentsMd(join(h.dir, "seed-o__site"), "SITE-AGENTS-MARKER: the site repository's rules\n");
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.projects = [{ name: "shop", repos: ["o/r", "o/site"] }];
  writeJson(join(h.dir, "config.json"), config);
}

/** Every PR of `file` (`prs.json`, `prs-o_site.json`) merged or closed; the origin's merge closes `o/r#1` (`Closes #1`). */
function endPulls(h: Harness, file: string, state: "MERGED" | "CLOSED"): void {
  const path = join(h.dir, file);
  const prs = readJson<Array<Record<string, any>>>(path, []);
  for (const pr of prs) {
    pr.state = state;
    if (state === "MERGED") pr.mergedAt = new Date().toISOString();
  }
  writeJson(path, prs);
  if (file === "prs.json" && state === "MERGED") setIssueState(h, "CLOSED");
}

/** A project task on `o/r#1` whose lead writes `r/feature.txt` while the test writes `site/SITEFILE`. */
async function projectTask(t: { after: (fn: () => Promise<void>) => void }, siteFile: string): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadFile: "r/feature.txt" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  shop(h);
  mention(h, 1, "/abox");
  await runUntil(h, () => leadSessionCount(server) > 0);
  writeFileSync(join(h.dir, "workspace", "project.shop@0", "site", siteFile), "the feature\n");
  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  return { h, server };
}

const pushed = (h: Harness, origin: string): boolean => git(["branch", "--list"], join(h.dir, origin)).toString().includes(BRANCH);

function headOf(dir: string): string {
  return git(["rev-parse", "--abbrev-ref", "HEAD"], dir).toString().trim();
}

test("PROJ1: an issue on a member triages and builds in the project's slot, then delivers a draft PR per changed member", async (t) => {
  const h = harness({ test: ["true"] });
  // the lead writes in o/r's folder; the test writes in o/site's while the lead works (below)
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadFile: "r/feature.txt" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  shop(h);
  mention(h, 1, "/abox");

  const slot = join(h.dir, "workspace", "project.shop@0");
  // the slot while the lead works in it: a member's folder per repository on the task's branch, `scratch/` empty
  await runUntil(h, () => leadSessionCount(server) > 0);
  assert.equal(leadSessionCount(server), 1, "the build started");
  assert.deepEqual(readdirSync(slot).sort(), ["r", "scratch", "site"]);
  assert.equal(headOf(join(slot, "r")), BRANCH);
  assert.equal(headOf(join(slot, "site")), BRANCH);
  assert.deepEqual(readdirSync(join(slot, "scratch")), []);
  // o/site's own test (the harness's) looks for feature.txt in its folder
  writeFileSync(join(slot, "site", "feature.txt"), "the feature\n");
  for (const member of ["r", "site"]) assert.equal(existsSync(join(slot, member, ".git")), true, `${member}/ is a worktree`);
  assert.equal(existsSync(join(h.dir, "workspace", "o__r@1")), false, "no slot of the member's own");

  const sessions = [...server.sessions.values()];
  for (const agent of ["triage", "lead"]) {
    const session = sessions.find((entry) => entry.agent === agent);
    assert.equal(session?.directory, slot, `the ${agent} session works in the project's slot`);
    const prompt = server.prompts.find((entry) => entry.sessionID === session?.id && entry.kind === "start");
    const text = String(prompt?.text ?? "");
    assert.match(text, /## Project/, `${agent}'s prompt holds the project section`);
    assert.match(text, /`r\/` holds `o\/r`/);
    assert.match(text, /`site\/` holds `o\/site`/);
    if (agent === "triage") {
      assert.match(text, /R-AGENTS-MARKER/);
      assert.match(text, /SITE-AGENTS-MARKER/);
    }
  }

  const record = threadRecord(h, "o/r#1");
  assert.equal(record?.project, "shop");
  assert.equal(record?.changes?.[0]?.branch, BRANCH, "the branch is in changes");
  const run = readJson<Record<string, any>>(join(h.state, "state.json"), {}).runs?.[0];
  assert.equal(run?.project, "shop");
  assert.equal(run?.slot, 0);

  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
  const sitePrs = readJson<Array<Record<string, any>>>(join(h.dir, "prs-o_site.json"), []);
  assert.deepEqual(prs.map((pr) => [pr.headRefName, pr.isDraft]), [[BRANCH, true]], "one draft PR on o/r");
  assert.deepEqual(sitePrs.map((pr) => [pr.headRefName, pr.isDraft]), [[BRANCH, true]], "one draft PR on o/site");
  const rBody = readFileSync(join(h.dir, "pr-body-o_r.txt"), "utf8");
  const siteBody = readFileSync(join(h.dir, "pr-body-o_site.txt"), "utf8");
  assert.match(rBody, new RegExp(`^Closes #1\n\nThis task also changes o/site on the same branch, \`${BRANCH}\`\.\n`));
  assert.match(siteBody, new RegExp(`^Part of o/r#1\n\nThis task also changes o/r on the same branch, \`${BRANCH}\`\.\n`));
  assert.doesNotMatch(siteBody, /Closes/);
  const comments = issueComments(h);
  assert.match(comments, new RegExp(`\\[o/r#\\d+\\]\\(${prs[0]?.url}\\)`));
  assert.match(comments, new RegExp(`\\[o/site#\\d+\\]\\(${sitePrs[0]?.url}\\)`));
  for (const origin of ["o__r.git", "o__site.git"]) {
    assert.match(git(["branch", "--list"], join(h.dir, origin)).toString(), new RegExp(BRANCH), `pushed to ${origin}`);
  }
  assert.match(git(["log", "-1", "--format=%s", BRANCH], join(h.dir, "o__site.git")).toString().trim(), /\(o\/r#1\)$/);
  const thread = threadRecord(h, "o/r#1");
  assert.equal(thread?.project, "shop");
  assert.deepEqual(
    (thread?.changes as Array<Record<string, unknown>> | undefined)?.map((entry) => [entry.repo, entry.branch, typeof entry.change]),
    [
      ["o/r", BRANCH, "string"],
      ["o/site", BRANCH, "string"],
    ],
  );
  // the run ended: its slot let go with project-release
  assert.equal(existsSync(slot), false, "the project's slot was released");

  // `/abox` on the o/site PR resumes the task in the project's slot and pushes to both branches
  const leads = leadSessionCount(server);
  mention(h, Number(sitePrs[0]?.number), "/abox also correct the site", { repo: "o/site" });
  await runUntil(h, () => leadSessionCount(server) > leads, 18);
  assert.equal(headOf(join(slot, "site")), BRANCH, "the sibling on its branch");
  assert.equal(readFileSync(join(slot, "site", "feature.txt"), "utf8"), "the feature\n", "the sibling's delivered change");
  writeFileSync(join(slot, "site", "feature.txt"), "the corrected feature\n");
  writeFileSync(join(slot, "r", "corrected.txt"), "corrected\n");
  const subjectOf = (origin: string): string => git(["log", "-1", "--format=%s", BRANCH], join(h.dir, origin)).toString().trim();
  await runUntil(h, () => / \[correction\]$/.test(subjectOf("o__site.git")) || labelSet(h).has("agent:blocked"), 18);
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  assert.match(subjectOf("o__r.git"), /\(#1\) \[correction\]$/);
  assert.match(subjectOf("o__site.git"), /\(o\/r#1\) \[correction\]$/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1, "no second PR on o/r");
  assert.equal(readJson<unknown[]>(join(h.dir, "prs-o_site.json"), []).length, 1, "no second PR on o/site");
  assert.equal((threadRecord(h, "o/r#1")?.changes as unknown[] | undefined)?.length, 2, "the task's two changes, no third");

  // one merged: the task waits for the other; both merged: done
  endPulls(h, "prs.json", "MERGED");
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed !== undefined, 2);
  assert.equal(threadRecord(h, "o/r#1")?.completed, undefined, "one PR merged: the task waits");
  // the issue the origin's merge closed waits in review for o/site's PR
  assert.equal(threadRecord(h, "o/r#1")?.state, "review", issueComments(h));
  assert.equal((threadRecord(h, "o/r#1")?.changes as unknown[] | undefined)?.length, 2, "o/site's PR still followed");
  endPulls(h, "prs-o_site.json", "MERGED");
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed?.state === "merged", 6);
  assert.equal(threadRecord(h, "o/r#1")?.completed?.state, "merged");
  assert.equal(labelSet(h).has("agent:blocked"), false);
  // the end posts nothing: no verdict, no status
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*|was merged|This task's draft/);
});

test("PROJ2: a repository outside the project still gets its own task", async (t) => {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  shop(h);
  const issue = { number: 1, title: "Add a feature", labels: [], state: "OPEN", updatedAt: "now", url: "https://github.com/o/other/issues/1" };
  addRepo(h, "o/other", [issue], {
    1: { ...issue, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });
  mention(h, 1, "/abox", { repo: "o/other" });

  await runUntil(h, () => readJson<unknown[]>(join(h.dir, "prs-o_other.json"), []).length === 1, 18);
  const prs = readJson<Array<Record<string, any>>>(join(h.dir, "prs-o_other.json"), []);
  assert.equal(prs[0]?.headRefName, "agent/issue-1-add-a-feature");
  assert.equal(threadRecord(h, "o/other#1")?.project, undefined);
  assert.equal(existsSync(join(h.dir, "workspace", "project.shop@0")), false);
});

test("PROJ3: a failing test in o/site blocks the task with nothing pushed to either repository", async (t) => {
  const { h } = await projectTask(t, "other.txt");
  assert.equal(labelSet(h).has("agent:blocked"), true, issueComments(h));
  // the comment names the member and its failure's first line; the rest is in the reason on the box
  assert.match(issueComments(h), /abox cannot continue: o\/site: tests failed: `test -f feature\.txt[^\n]*\. Reply with the fix or a decision, and abox tries again\./);
  // the box's reason is the block's own, as the comment's first line gives it: `abox history RUN` shows it
  assert.match(String(ledgerEvents(h).find((event) => event.stage === "blocked")?.reason), /^o\/site: tests failed: `test -f feature\.txt/);
  assert.deepEqual(readJson<unknown[]>(join(h.dir, "prs.json"), []), [], "no PR on o/r");
  assert.deepEqual(readJson<unknown[]>(join(h.dir, "prs-o_site.json"), []), [], "no PR on o/site");
  for (const origin of ["o__r.git", "o__site.git"]) assert.equal(pushed(h, origin), false, `nothing pushed to ${origin}`);
});

test("PROJ4: one of the task's PRs closed unmerged blocks it", async (t) => {
  const { h } = await projectTask(t, "feature.txt");
  assert.equal(labelSet(h).has("agent:blocked"), false, issueComments(h));
  endPulls(h, "prs.json", "MERGED");
  // the origin's merge closed the issue: the task still waits, then o/site's PR closed unmerged blocks it
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed !== undefined, 2);
  assert.equal(threadRecord(h, "o/r#1")?.state, "review", issueComments(h));
  endPulls(h, "prs-o_site.json", "CLOSED");
  await runUntil(h, () => threadRecord(h, "o/r#1")?.completed?.state === "closed", 6);
  assert.equal(threadRecord(h, "o/r#1")?.completed?.state, "closed");
  // its issue, closed by the origin's merge, then ends the task done (the prune), the blocked mark taken off it:
  // a mark left there reads as an admin's hand to a later item
  assert.equal(threadRecord(h, "o/r#1")?.state, "done");
  assert.equal(labelSet(h).has("agent:blocked"), false);
  // the end posts nothing: no verdict, no status
  assert.doesNotMatch(shownOn(h), /🤖 \*\*abox\*\*|closed without merging|This task's draft/);
});

test("PROJ5: a project's plan is delivered in the issue's repository alone: one draft, the other member left out", async (t) => {
  const dir = "r/plans/1-add-a-feature";
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [{ file: `${dir}/README.md`, content: "# Plan\n\nBudget: $4\n", files: { [`${dir}/phase-1-feature.md`]: "# The feature\n\n- [ ] write it\n" } }],
  });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  shop(h);
  mention(h, 1, "/abox plan");
  await runUntil(h, () => leadSessionCount(server) > 0);
  // a change in the other member while the planner works: a plan's delivery leaves it out
  writeFileSync(join(h.dir, "workspace", "project.shop@0", "site", "feature.txt"), "the feature\n");
  await runUntil(h, () => labelSet(h).has("agent:waiting") || labelSet(h).has("agent:blocked"), 30);
  assert.equal(labelSet(h).has("agent:waiting"), true, issueComments(h));
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 1, "one draft, in o/r");
  assert.deepEqual(readJson<unknown[]>(join(h.dir, "prs-o_site.json"), []), [], "no draft on o/site");
  assert.equal(pushed(h, "o__site.git"), false, "nothing pushed to o/site");
  const plan = threadRecord(h, "o/r#1")?.plan as Record<string, any> | undefined;
  assert.equal(plan?.stage, "approval");
  // the planner is told the member's path; the record keeps the repository's own
  const planner = String(server.prompts.find((prompt) => prompt.agent === "lead" && prompt.kind === "start")?.text ?? "");
  assert.match(planner, new RegExp(`Write the plan in the folder \`${dir}\``));
  assert.equal(plan?.dir, "plans/1-add-a-feature");
  assert.deepEqual(plan?.phases?.map((phase: { title: string }) => phase.title), ["The feature"]);
});
