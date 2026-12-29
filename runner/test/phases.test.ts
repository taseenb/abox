/**
 * The phases: a phase's end from its counts (all ticked, open twice, a gate, the last), the run a phase's target
 * applies to (a resumed phase keeps its phase), the folder the last phase drops, a project member's "The plan:" line,
 * and the phase's prompt (the files quoted back, the progress, the open items). A phase that could not start on an
 * error: a fixed sentence on the thread, the error in the log. The last phase's delivery on the issue.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { resolveRoleModels, type AgentdConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import {
  continuePhases, decidePhase, droppedDir, PHASE_ERROR, phaseDoneText, phaseOf, phaseOpenText, phaseStuckText, planLinkOf,
} from "../src/daemon/phases.js";
import { setState } from "../src/daemon/threads.js";
import { sourcesOf, testExternal } from "./fake-ports.js";
import { buildPhasePrompt, openItems } from "../src/run/phase-prompt.js";
import { renderPrBody } from "../src/run/build.js";
import { phaseTitle, planPhaseLines, renderPhasesDelivered } from "../src/run/plan-text.js";
import type { ActiveRun } from "../src/state.js";
import type { TaskPlan } from "../src/state-plan.js";

const P = "/abox";
const phases = (done1: number, done2: number): TaskPlan["phases"] => [
  { file: "phase-1-a.md", title: "A", done: done1, total: 2 },
  { file: "phase-2-b.md", title: "B", done: done2, total: 3 },
];
const plan = (extra: Partial<TaskPlan> = {}): TaskPlan => ({ stage: "phases", dir: "plans/1-x", phase: 1, phases: phases(2, 0), ...extra });

test("all ticked: the next phase; with gates=phase the wait for go names it", () => {
  const p = plan();
  assert.deepEqual(decidePhase(p, P), { kind: "next" });
  assert.equal(p.phase, 2);
  const gated = plan({ gates: "phase" });
  assert.deepEqual(decidePhase(gated, P), { kind: "wait", text: "Phase 1 is done. `/abox go` starts phase 2." });
  assert.equal(gated.phase, 2, "the gate's go starts the next phase");
  assert.equal(phaseDoneText(1, "/robot"), "Phase 1 is done. `/robot go` starts phase 2.");
});

test("boxes open: the phase runs once more, then the wait for go to the next phase", () => {
  const p = plan({ phases: phases(1, 0) });
  assert.deepEqual(decidePhase(p, P), { kind: "again" });
  assert.deepEqual([p.phase, p.again], [1, 1]);
  assert.deepEqual(decidePhase(p, P), { kind: "wait", text: "Phase 1 ended with 1 item open. `/abox go` goes on to phase 2." });
  assert.deepEqual([p.phase, p.again], [2, undefined]);
  assert.equal(phaseOpenText(2, 3, P), "Phase 2 ended with 3 items open. `/abox go` goes on to phase 3.");
});

test("the last phase: review, all ticked or open after its second run", () => {
  const p = plan({ phase: 2, phases: phases(2, 3) });
  assert.deepEqual(decidePhase(p, P), { kind: "review" });
  const open = plan({ phase: 2, phases: phases(2, 1), again: 1 });
  assert.deepEqual(decidePhase(open, P), { kind: "review", note: "Phase 2 ended with 2 items open." });
  assert.equal(open.again, undefined);
  assert.deepEqual(decidePhase(plan({ phase: 2, phases: phases(2, 1), gates: "phase" }), P), { kind: "again" }, "a gate does not skip the second run");
});

function deps(record: Record<string, unknown>, keepPlan?: false): Deps {
  return {
    config: { mentions: { prefix: P }, repos: [{ slug: "o/r", enabled: true, ...(keepPlan === false ? { keep_plan: false } : {}) }] },
    state: { data: { threads: { "github:o/r#1": { repo: "o/r", ...record } } } },
  } as unknown as Deps;
}
const run = (correction: boolean): ActiveRun => ({ source: "github", thread: "o/r#1", repo: "o/r", correction, run_id: "r1" }) as unknown as ActiveRun;

test("a phase's target: a correction-style run of a task in its phases (a resume after a pause keeps the record's phase)", () => {
  const paused = deps({ state: "paused", plan: plan({ phase: 2, phases: phases(2, 1) }) });
  assert.equal(phaseOf(paused, run(true))?.phase, 2, "the resumed correction delivers phase 2");
  assert.equal(phaseOf(paused, run(false)), null, "a build is not a phase");
  assert.equal(phaseOf(deps({ plan: plan({ stage: "approval" }) }), run(true)), null, "a revision delivers a plan");
});

test("the drop: only the last phase, only with keep_plan false on the issue's repository", () => {
  assert.equal(droppedDir(deps({ plan: plan({ phase: 2, phases: phases(2, 3) }) }, false), run(true)), "plans/1-x");
  assert.equal(droppedDir(deps({ plan: plan({ phase: 1 }) }, false), run(true)), null, "not the last phase");
  assert.equal(droppedDir(deps({ plan: plan({ phase: 2, phases: phases(2, 3) }) }), run(true)), null, "kept by default");
});

test("a last phase with open items: keep_plan false decides as keep_plan true (again, then review with the items open)", () => {
  // the counts as read from the run's tree before the export (`readTicksBeforeDrop`): 1 of phase 2's 3 boxes ticked
  for (const keepPlan of [undefined, false] as const) {
    const p = plan({ phase: 2, phases: phases(2, 1) });
    const d = deps({ plan: p }, keepPlan);
    assert.equal(droppedDir(d, run(true)), null, `the first end keeps the folder (keep_plan ${String(keepPlan)}): the phase runs again on it`);
    assert.deepEqual(decidePhase(p, P), { kind: "again" });
    assert.equal(droppedDir(d, run(true)), keepPlan === false ? "plans/1-x" : null, "the second run's export drops it with keep_plan false");
    assert.deepEqual(decidePhase(p, P), { kind: "review", note: "Phase 2 ended with 2 items open." }, "the open items reported");
  }
});

test("a project's member draft during the phases says where the plan is", () => {
  assert.equal(planLinkOf(deps({ plan: plan({ url: "https://example.invalid/o/r/pull/2" }) }), run(true)), "https://example.invalid/o/r/pull/2");
  const body = renderPrBody({
    issue: { number: 1, title: "X", labels: [], author: "a", open: true, url: "", body: "", comments: [] }, runID: "run-1", summary: "Did it",
    validation: [], highRisk: [], testsConfigured: true, models: resolveRoleModels({ model: "p/m", roles: {} }), cost: { totalUSD: 0, sessions: [], unpriced: false },
    durationMs: 1000, modelKeys: [], project: { partOf: "o/r#1", plan: "https://example.invalid/o/r/pull/2" },
  });
  assert.match(body, /^Part of o\/r#1\nThe plan: https:\/\/example\.invalid\/o\/r\/pull\/2\n\nDid it\n/);
});

test("the phase's prompt: the phase's file and the README quoted, the progress, the decisions, a second run's open items", () => {
  const text = "# A\n\n- [x] one\n- [ ] two ```\n  * [ ] three\n";
  const input = {
    n: 1, dir: "r/plans/1-x", file: "phase-1-a.md", phaseText: text, readme: "# Plan\n\nBudget: $5\n", phases: phases(1, 0)!,
    decisions: "- Q: A",
  };
  const first = buildPhasePrompt(input);
  assert.match(first, /Phase 1, `r\/plans\/1-x\/phase-1-a\.md`:\n\n````markdown\n# A\n/);
  assert.match(first, /```markdown\n# Plan\n\nBudget: \$5\n```/);
  assert.match(first, /- Phase 1: A: 1 of 2 items done \(this phase\)\n- Phase 2: B: 0 of 3 items done/);
  assert.match(first, /- Q: A/);
  assert.match(first, /tick its checkbox/);
  assert.ok(!first.includes("ran once"), "no second run's section");
  assert.ok(!/\{\{[A-Z_]+\}\}/.test(first), "every placeholder filled");
  assert.deepEqual(openItems(text), ["two ```", "three"]);
  const again = buildPhasePrompt({ ...input, open: openItems(text) });
  assert.match(again, /This phase ran once and left these items open:\n\n- two ```\n- three\n/);
  assert.match(buildPhasePrompt({ ...input, phaseText: "", readme: "" }), /abox could not read it: read `r\/plans\/1-x\/phase-1-a\.md` yourself/);
});

test("the last phase's delivery on the issue: the draft's link, a line a phase, the open items' note, what to do", () => {
  const draft = { short: "PR", id: "#3", url: "https://example.invalid/o/r/pull/3" };
  const both = phases(2, 3)!;
  assert.equal(renderPhasesDelivered({ draft, phases: both, action: "Comment `/abox` with a change to make." }), [
    "Draft PR [#3](https://example.invalid/o/r/pull/3) is ready for review.", "", "- Phase 1: A, 2 of 2 items", "- Phase 2: B, 3 of 3 items", "",
    "Comment `/abox` with a change to make.",
  ].join("\n"));
  const open = renderPhasesDelivered({ draft: { ...draft, url: "" }, phases: phases(2, 1)!.slice(1), note: "Phase 2 ended with 2 items open.", action: "Ask." });
  assert.equal(open, "Draft PR #3 is ready for review.\n\n- Phase 1: B, 1 of 3 items\n\nPhase 2 ended with 2 items open.\n\nAsk.");
  assert.equal(renderPhasesDelivered({ draft, phases: [], action: "Ask." }), "Draft PR [#3](https://example.invalid/o/r/pull/3) is ready for review.\n\nAsk.", "no phases on the record");
  assert.match(renderPhasesDelivered({ draft, phases: [{ title: "One", done: 1, total: 1 }], action: "Ask." }), /- Phase 1: One, 1 of 1 item\n/);
});

test("a title that starts with the plan's own `Phase N:` or `Phase N -` is numbered once, wherever abox numbers it", () => {
  assert.deepEqual(["Phase 1: upper case tool", "phase 2 - lower", "PHASE 7:  any N", "Phase 1:", "Phases of the moon", "Phase one: words"].map(phaseTitle),
    ["upper case tool", "lower", "any N", "Phase 1:", "Phases of the moon", "Phase one: words"]);
  const titled = [{ title: "Phase 1: upper case tool", done: 1, total: 1 }, { title: "phase 2 - docs", done: 0, total: 2 }];
  const draft = { short: "PR", id: "#3", url: "" };
  assert.match(renderPhasesDelivered({ draft, phases: titled, action: "Ask." }), /\n- Phase 1: upper case tool, 1 of 1 item\n- Phase 2: docs, 0 of 2 items\n/);
  assert.deepEqual(planPhaseLines(titled), ["1. upper case tool (1 of 1 item done)", "2. docs (2 items)"]);
  const prompt = buildPhasePrompt({ n: 1, dir: "r/plans/1-x", file: "phase-1-a.md", phaseText: "# A\n", readme: "# Plan\n", phases: titled, decisions: "" });
  assert.match(prompt, /- Phase 1: upper case tool: 1 of 1 items done \(this phase\)\n- Phase 2: docs: 0 of 2 items done/);
});

test("a phase that could not start on an error: the thread gets a fixed sentence, the log the error", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-phases-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, "state"), { recursive: true });
  const a = fakeEvents({ name: "a" });
  const secret = "fatal: /var/lib/abox/agents/o-a/1 is locked by @mallory\nmore";
  Object.assign(a, { context: async () => { throw new Error(secret); } });
  const logs: Array<Record<string, unknown>> = [];
  const d = makeDeps(testExternal({
    config: {
      repos: [{ slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 }],
      limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 0, trail_retention_days: 30, trail_max_mb: 0 },
      mentions: { prefix: P }, model: "p/m", small_model: "p/m", roles: {}, providerEnv: [],
    } as unknown as AgentdConfig,
    paths: { stateDir: join(dir, "state"), statusPath: join(dir, "status.json"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(a), bound: () => ({ host: "a", sources: ["a"] }), host: fakeRepoHost(), workspace: null,
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails"), writeDiff: () => false },
    isPaused: () => false, log: (line: Record<string, unknown>) => void logs.push(line), now: () => Date.now(), tuning: makeTuning({ tickMs: 1 }),
  }));
  const at = { source: "a", thread: "o/a#1", repo: "o/a", run_id: "r1", correction: true } as unknown as ActiveRun;
  await setState(d, at, "claim", "working", { from: null, run_id: "r1" });
  await continuePhases(d, at);
  const posted = a.calls.filter((call) => call.op === "reply").map((call) => String((call.arg as { text?: unknown }).text));
  const notice = posted.find((text) => text.includes("could not start"));
  assert.ok(notice?.includes(phaseStuckText(1, PHASE_ERROR, P)), String(notice));
  assert.ok(posted.every((text) => !text.includes("/var/lib") && !text.includes("mallory")), posted.join("\n---\n"));
  const logged = logs.find((line) => line.msg === "a phase could not start");
  assert.equal(logged?.error, secret, "the error in the box's log");
});
