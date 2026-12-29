/**
 * A plan's delivery and its words. The delivery exports the plan folder alone, skips the
 * tests step (its ledger line says why), scans and pushes, and opens the draft with the plan's body read from the
 * pushed commit. The body, the issue's summary and an invalid plan's sentence, a revision's reply; a
 * revision's routing on approval.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { resolveRoleModels } from "../src/config.js";
import type { Deps } from "../src/daemon/deps.js";
import { planBlocked, planDelivery, planViewOf } from "../src/daemon/plan-deliver.js";
import { approving } from "../src/daemon/plan-revise.js";
import type { ActiveRun } from "../src/state.js";
import { classifyBlock, NO_CHANGES_REASON, noChangesReason, recoveryOf } from "../src/run/blockclass.js";
import { renderBlocked } from "../src/run/comments.js";
import { planInvalidText, renderPlanBody, renderPlanSummary } from "../src/run/plan-text.js";
import type { StepEvent } from "../src/run/verify.js";
import { verifyAndDeliver } from "../src/run/verify-unit.js";
import { deliveryRig, rigGit } from "./delivery-rig.js";
import { repoConfig } from "./project-delivery-rig.js";

const DIR = "plans/1-a-feature";
const d = { config: { mentions: { prefix: "/abox" } } } as unknown as Deps;

test("a plan's delivery: the folder alone, no tests step, the draft's body from the pushed plan", async (t) => {
  // tests that would fail: a plan's delivery never runs them
  const repo = repoConfig("o/r", ["false"]);
  const rig = await deliveryRig(repo, { "README.md": "# o/r\n" }, { t });
  mkdirSync(join(rig.tree, DIR), { recursive: true });
  writeFileSync(join(rig.tree, DIR, "README.md"), "# Plan\n\nBudget: $7\n");
  writeFileSync(join(rig.tree, DIR, "phase-1-loader.md"), "# The @loader <b>x</b>\n\n- [ ] read\n- [ ] parse\n");
  writeFileSync(join(rig.tree, "stray.txt"), "not the plan's\n");
  const host = fakeRepoHost();
  const steps: StepEvent[] = [];
  const branch = "agent/issue-1";
  const result = await verifyAndDeliver({
    layout: "flat",
    target: {
      kind: "draft", host, runID: "20261219T000000000Z-run1", models: resolveRoleModels({ model: "p/m", roles: {} } as never),
      cost: { totalUSD: 0, sessions: [], unpriced: false } as never, durationMs: 1000,
    },
    origin: "o/r",
    members: [{ repo, git: rig.git(), access: rig.access, only: [DIR] }],
    thread: { number: 1, title: "A feature" } as never,
    branch,
    modelKeys: [],
    summary: "Wrote the plan.",
    onStep: (event) => steps.push(event),
    plan: planDelivery(d, { branch, number: 1 } as ActiveRun, DIR),
    log: () => {},
  });
  assert.equal(result.status, "delivered", JSON.stringify(result));
  const ends = steps.filter((event) => event.phase === "end").map((event) => (event.phase === "end" ? `${event.step} ${event.outcome}${event.why ? ` (${event.why})` : ""}` : ""));
  assert.deepEqual(ends, ["export ok", "tests skipped (a plan changes no code)", "scan ok", "push ok", "change ok"]);
  const drafts = host.calls.filter((call) => call.op === "draft");
  assert.equal(drafts.length, 1, "one draft");
  const body = String((drafts[0]?.arg as Record<string, unknown>).body);
  assert.match(body, /^This draft holds abox's plan for #1 as first written\. The plan's live state is in `abox tasks` and the web\. While the plan waits for approval, a comment here changes it, and `\/abox go` approves it\. abox then builds it on this branch\./);
  assert.match(body, /1\. .*\(2 items\)/);
  assert.ok(body.includes("\\<b>") && !body.includes(" <b>"), "the title masked");
  assert.match(body, /\*\*Estimate, as first written:\*\* \$7/);
  assert.match(body, /Closes #1$/);
  const files = rigGit(rig.dir, "--git-dir", rig.origin, "ls-tree", "-r", "--name-only", branch).trim().split("\n");
  assert.ok(!files.includes("stray.txt"), "the stray file is not exported");
  assert.ok(files.includes(`${DIR}/phase-1-loader.md`));
});

test("the plan's words: the body (what stays true), the summary once, an invalid plan's sentence", () => {
  const plan = { ok: true as const, phases: [{ title: "Loader", done: 0, total: 3 }, { title: "Tests", done: 1, total: 2 }], estimate: 5 };
  const body = renderPlanBody({ number: 4, prefix: "/abox", plan });
  assert.equal(body, [
    "This draft holds abox's plan for #4 as first written. The plan's live state is in `abox tasks` and the web. While the plan waits for approval, a comment here changes it, and `/abox go` approves it. abox then builds it on this branch.",
    "", "**Phases, as first written:**", "", "1. Loader (3 items)", "2. Tests (1 of 2 items done)", "", "**Estimate, as first written:** $5", "", "Closes #4",
  ].join("\n"));
  assert.match(renderPlanBody({ number: 0, prefix: "@bot", plan }), /^This draft holds abox's plan as first written\. The plan's live state is in `abox tasks` and the web\. .*`@bot go` approves it\./, "no number");
  assert.match(renderPlanBody({ number: 4, prefix: "/abox", plan: { ok: true, phases: plan.phases } }), /\*\*Estimate, as first written:\*\* none given\.\n/);
  // the link, the phases, the estimate, one line of what to do; no header (the poster adds the footer)
  const summary = renderPlanSummary({ url: "https://example.invalid/o/r/pull/5", prefix: "/abox", plan });
  assert.equal(summary, [
    "The plan is ready for review: https://example.invalid/o/r/pull/5", "", "1. Loader (3 items)", "2. Tests (1 of 2 items done)", "", "Estimate: $5.", "",
    "Reply to change it, or `/abox go` to approve: `budget=N`, `gates=phase`.",
  ].join("\n"));
  const other = renderPlanSummary({ url: "u", prefix: "@bot", plan: { ok: true, phases: plan.phases } });
  assert.match(other, /\n\nEstimate: none given\.\n\nReply to change it, or `@bot go` to approve: /, "the prefix; no estimate");
  assert.equal(planInvalidText("The plan has no README.md."), "The plan is not valid: the plan has no README.md. Reply to change it.");
  assert.equal(planInvalidText("README.md is larger than 64 KiB."), "The plan is not valid: README.md is larger than 64 KiB. Reply to change it.");
  const invalid = renderPlanSummary({ url: "u", prefix: "/abox", plan: { ok: false, why: "The plan has no phase file (phase-1-NAME.md)." } });
  assert.equal(invalid, "The plan's draft: u\n\nThe plan is not valid: the plan has no phase file (phase-1-NAME.md). Reply to change it.");
  assert.ok(!invalid.includes("go budget"), "an invalid plan is not offered for approval");
  assert.ok(!renderPlanBody({ number: 0, prefix: "/abox", plan }).includes("Closes"), "no number, no Closes");
  // a revision answers with the same comment, its first line saying it
  assert.equal(renderPlanSummary({ url: "https://example.invalid/o/r/pull/5", prefix: "/abox", plan, revision: "revised" }), `Plan revised.\n\n${summary}`);
  assert.match(renderPlanSummary({ url: "u", prefix: "/abox", plan, revision: "unchanged" }), /^The plan did not change\.\n\nThe plan is ready for review: u\n/);
  assert.equal(renderPlanSummary({ url: "u", prefix: "/abox", plan: { ok: false, why: "The plan has no README.md." }, revision: "revised" }),
    "Plan revised.\n\nThe plan's draft: u\n\nThe plan is not valid: the plan has no README.md. Reply to change it.");
});

test("a plan read as shown: titles masked, an invalid read's reason kept", () => {
  const view = planViewOf({ ok: true, plan: { estimate: 3, phases: [{ file: "phase-1-a.md", n: 1, title: "Use <script>x</script>", done: 0, total: 1 }] } }, undefined);
  assert.ok(view.ok && view.phases[0]!.title === "Use \\<script>x\\</script>", JSON.stringify(view));
  assert.deepEqual(planViewOf({ ok: false, why: "The plan has no README.md." }, undefined), { ok: false, why: "The plan has no README.md." });
});

test("a message revises a plan only while it waits for approval", () => {
  const at = { source: "github", thread: "o/r#1" };
  const deps = (plan?: { stage: string }): Deps => ({ state: { data: { threads: { "github:o/r#1": { state: "waiting", repo: "o/r", ...(plan ? { plan } : {}) } } } } }) as unknown as Deps;
  assert.equal(approving(deps({ stage: "approval" }), at, "waiting"), true);
  assert.equal(approving(deps({ stage: "planning" }), at, "waiting"), false, "a round's wait: answers");
  assert.equal(approving(deps(), at, "waiting"), false);
  assert.equal(approving(deps({ stage: "approval" }), at, "working"), false);
});

test("a planning run that exported nothing is blocked with the plan's words; a build's block keeps its own", () => {
  const at = { source: "github", thread: "o/r#1", repo: "o/r" } as ActiveRun;
  const deps = (plan?: { stage: string; dir: string }): Deps =>
    ({ config: { mentions: { prefix: "/abox" } }, state: { data: { threads: { "github:o/r#1": { state: "working", repo: "o/r", ...(plan ? { plan } : {}) } } } } }) as unknown as Deps;
  const planning = deps({ stage: "planning", dir: DIR });
  const reason = planBlocked(planning, at, { reason: NO_CHANGES_REASON });
  assert.equal(reason, "The plan was not written. abox found no file in `plans/1-a-feature`, the folder this task names. `/abox retry` plans again.");
  assert.equal(classifyBlock(reason!), "no-changes", "the history's class: nothing was exported");
  const comment = renderBlocked(reason!, "20261219T000000000Z-run1");
  assert.match(comment, /^abox cannot continue: The plan was not written\. abox found no file in `plans\/1-a-feature`/);
  assert.match(recoveryOf(reason!).join("\n"), /abox pushes the plan's folder alone\. The planner wrote no file there, or wrote the plan under another name\./);
  assert.ok(!recoveryOf(reason!).join("\n").includes("without changing any file"), "not the build's words");
  // a build's block, another reason, a plan past its writing: the block keeps its words
  assert.equal(planBlocked(deps(), at, { reason: NO_CHANGES_REASON }), null);
  assert.equal(planBlocked(planning, at, { reason: "tests failed: x" }), null);
  assert.equal(planBlocked(deps({ stage: "phases", dir: DIR }), at, { reason: NO_CHANGES_REASON }), null);
  assert.match(recoveryOf(noChangesReason("Nothing to do.")).join("\n"), /the agent finished without changing any file/);
});

test("a project task's plan block names the member's folder, as the planner's prompt did", () => {
  const at = { source: "github", thread: "o/web#1", repo: "o/web", project: "demo", members: [{ repo: "o/api", folder: "api" }, { repo: "o/web", folder: "web" }] } as ActiveRun;
  const config = {
    mentions: { prefix: "/abox" },
    repos: [repoConfig("o/api"), repoConfig("o/web")],
    projects: [{ name: "demo", repos: ["o/api", "o/web"], max_parallel_runs: 1, timeout_min: 60 }],
  };
  const planning = { config, state: { data: { threads: { "github:o/web#1": { state: "working", repo: "o/web", project: "demo", plan: { stage: "planning", dir: DIR } } } } } } as unknown as Deps;
  assert.equal(
    planBlocked(planning, at, { reason: NO_CHANGES_REASON }),
    "The plan was not written. abox found no file in `web/plans/1-a-feature`, the folder this task names. `/abox retry` plans again.",
  );
});
