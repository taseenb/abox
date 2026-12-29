/**
 * The phases end to end: agentd over the fake OpenCode server. A two-phase plan is approved with
 * `/abox go`; the scripted lead ticks each phase's boxes; each phase is a run on the draft's branch from the phase
 * prompt, its counts read at each push, and the task ends in review with the boxes ticked on the branch. With
 * `gates=phase` the task waits after phase 1 ("Phase 1 is done"), a `go` starts phase 2, and with `keep_plan: false`
 * the last phase's commit drops the plan folder; the record says so. Each phase's commit
 * and comment name the phase, and each `go`'s answer says which phase started. A question asked during a
 * phase reads the draft's pushed head.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { type FakeLeadTurn, goldens, mention, currentState, ledgerEvents, runUntil, writeJson, issueComments, commentsOn } from "./e2e-harness.js";
import { DIR, PHASE1, PHASE2, PLAN, TICKED1, TICKED2, LEAD, prs, git, goAnswers, runCosts, planned, startsOf } from "./phases-kit.js";

goldens();

test("PH1: a two-phase plan approved: each phase a run from the phase prompt, the counts read at each push, review with the boxes ticked", async (t) => {
  const { h, server, task, idle, head } = await planned(t);
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && task().state === "review", 60);
  const phases = ledgerEvents(h).filter((event) => event.stage === "correction_started" && event.plan_phase !== undefined);
  assert.deepEqual(phases.map((event) => event.plan_phase), [1, 2], "one run a phase, phase 2 in a fresh run");
  assert.notEqual(phases[0]!.run_id, phases[1]!.run_id);
  const starts = server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));
  const second = starts.at(-1)!;
  assert.match(second, new RegExp(`Phase 2, \`${PHASE2}\``));
  assert.match(second, /- Phase 1: The loader: 2 of 2 items done\n- Phase 2: The tests: 0 of 1 items done \(this phase\)/, "the progress after phase 1's push");
  assert.match(second, /- \[ \] test it/, "the phase's file quoted as pushed");
  assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => [phase.done, phase.total]), [[2, 2], [1, 1]]);
  assert.equal(task().plan.stage, "done");
  assert.equal(git(h, "show", `${head}:${PHASE1}`), TICKED1);
  assert.equal(git(h, "show", `${head}:${PHASE2}`), TICKED2);
  assert.equal(prs(h).length, 1, "the plan's draft is the change: no second draft");
  // the commits, the comments and the go's answer say the work: the plan, then each phase
  assert.deepEqual(git(h, "log", "--format=%s", `main..${head}`).trim().split("\n"), [
    "agent: Add a settings loader (#2) [phase 2]", "agent: Add a settings loader (#2) [phase 1]", "agent: Add a settings loader (#2)",
  ]);
  // the phases post nothing on the issue: each phase's full summary on the draft, one delivery at the end
  assert.match(commentsOn(h, Number(prs(h)[0]!.number)), /<sub>abox · phase 1 of 2 · [^<]*<\/sub>[\s\S]*<sub>abox · phase 2 of 2 · /);
  assert.doesNotMatch(commentsOn(h, 2), /<sub>abox · phase \d of 2|is delivered/, "no phase's comment on the issue");
  assert.match(commentsOn(h, 2), /is ready for review\.\n\n- Phase 1: The loader, 2 of 2 items\n- Phase 2: The tests, 1 of 1 item\n\nComment `\/abox` with a change to make\.\n\n<sub>abox · delivered · /);
  assert.equal(commentsOn(h, 2).split("is ready for review.").length - 1, 1, "the delivery once");
  assert.doesNotMatch(issueComments(h), /abox · correction/);
  assert.deepEqual(goAnswers(h), ["abox approved the plan and started phase 1."]);
  // one budget for the task: both phases' costs count against it
  const costs = runCosts(h, phases.map((event) => String(event.run_id)));
  assert.ok(costs.every((usd) => usd > 0), "each phase cost something");
  assert.equal(task().budget.limit_usd, 5, "the plan's estimate");
  assert.ok(Math.abs(task().budget.spent_usd - (costs[0]! + costs[1]!)) < 1e-9, `spent ${task().budget.spent_usd}, the phases cost ${costs}`);
});

test("PH2: gates=phase waits after phase 1; a go starts phase 2; keep_plan false drops the folder in the last commit", async (t) => {
  const { h, task, idle, head } = await planned(t, false);
  mention(h, 2, "/abox go gates=phase", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.phase === 2, 60);
  assert.equal(task().plan.stage, "approval", "the gate waits for approval");
  assert.equal(task().on, "approval");
  assert.match(issueComments(h), /Phase 1 is done\. `\/abox go` starts phase 2\./);
  assert.equal(git(h, "show", `${head}:${PHASE1}`), TICKED1, "phase 1's boxes on the branch");
  // the gate knows what phase 1 spent, and its `go` keeps it
  const first = task().budget.spent_usd;
  assert.ok(first > 0, "phase 1's cost is the task's spend");
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && task().state === "review", 60);
  assert.equal(task().plan.stage, "done");
  assert.ok(task().budget.spent_usd > first, "phase 2's cost on top of phase 1's");
  assert.deepEqual(goAnswers(h), ["abox approved the plan and started phase 1.", "abox started phase 2."], "the gate's go");
  const tree = git(h, "ls-tree", "-r", "--name-only", head).split("\n");
  assert.ok(!tree.some((path) => path.startsWith(`${DIR}/`)), "the plan folder left the last commit");
  assert.ok(tree.includes("feature.txt") && tree.includes("loader.test.txt"));
  // the folder dropped: the record says so
  assert.equal(task().plan.dropped, true);
});

test("PH3: a question during a phase reads the draft's pushed head, not the base", async (t) => {
  const { h, task, idle, head } = await planned(t, true, { leadPolls: 8, explore: ["Phase 1 adds the loader."] });
  const draft = git(h, "rev-parse", head).trim();
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => task().state === "working" && currentState(h).active !== null, 20);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"question"}]}'];
  mention(h, 2, "What does phase 1 change?", { seed: false });
  await runUntil(h, () => issueComments(h).includes("abox-answer:"), 20);
  const started = ledgerEvents(h).find((event) => event.stage === "explore_started");
  assert.deepEqual(started?.target, { ref: `refs/remotes/origin/${head}`, commit: draft }, "the draft's head as pushed when the phase began");
  assert.match(issueComments(h), /Phase 1 adds the loader\./);
  await runUntil(h, () => idle() && task().state === "review", 60);
  assert.equal(task().plan.stage, "done");
});

test("PH4: keep_plan false with an item open: the last phase runs again on its folder, then review says the item", async (t) => {
  // phase 2 ticks nothing, twice: its counts are read from the run's tree before the export would drop the folder
  const lead: FakeLeadTurn[] = [LEAD[0]!, LEAD[1]!, { file: "loader.test.txt", content: "the tests\n" }, { file: "loader.more.txt", content: "more tests\n" }];
  const { h, server, task, idle, head } = await planned(t, false, { leadTurns: lead });
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && task().state === "review", 80);
  const phases = ledgerEvents(h).filter((event) => event.stage === "correction_started" && event.plan_phase !== undefined);
  assert.deepEqual(phases.map((event) => [event.plan_phase, event.again ?? false]), [[1, false], [2, false], [2, true]], "phase 2 ran again, as with the folder kept");
  const again = server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text)).at(-1)!;
  assert.match(again, /- \[ \] test it/, "the second run reads its open item in the folder the first run kept");
  assert.equal(git(h, "show", `${head}~1:${PHASE2}`), PLAN[PHASE2], "the first run of the last phase kept the folder");
  const tree = git(h, "ls-tree", "-r", "--name-only", head).split("\n");
  assert.ok(!tree.some((path) => path.startsWith(`${DIR}/`)), "the second run's commit dropped it");
  assert.ok(tree.includes("loader.test.txt") && tree.includes("loader.more.txt"));
  assert.equal(task().plan.stage, "done");
  assert.equal(task().plan.dropped, true);
  assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => [phase.done, phase.total]), [[2, 2], [0, 1]], "the counts read before the drop");
  await runUntil(h, () => /Phase 2 ended with 1 item open\./.test(commentsOn(h, 2)), 30);
  assert.match(commentsOn(h, 2), /- Phase 2: The tests, 0 of 1 item\n\nPhase 2 ended with 1 item open\.\n\nComment /, "the delivery says the item");
});

test("PH6: a phase paused and resumed delivers, and the next phase starts from its commit", async (t) => {
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { ...LEAD[1]!, polls: 30 }, { file: "more.txt", content: "more\n" }, LEAD[2]!];
  const { h, server, task, idle, head } = await planned(t, true, { leadTurns });
  h.opencode.handoff = (session, held) =>
    held.ask === "pause" && session.state !== "busy" ? { goal: "The loader.", done: ["the file"], next: ["the rest"], findings: [] } : null;
  const started = (): number => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").length;
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => started() === 2, 30);
  mention(h, 2, "/abox pause", { seed: false });
  await runUntil(h, () => task().state === "paused" && idle(), 60);
  assert.equal(task().kept?.length, 1);
  mention(h, 2, "/abox resume", { seed: false });
  await runUntil(h, () => idle() && ["review", "blocked"].includes(task().state), 60);
  assert.equal(task().state, "review");
  assert.equal(git(h, "show", `${head}:${PHASE1}`), TICKED1);
  assert.equal(git(h, "show", `${head}:${PHASE2}`), TICKED2);
  assert.equal(git(h, "show", `${head}:more.txt`), "more\n");
});

test("PH14: agentd restarted between two phases, before the next one's session: a go starts it", async (t) => {
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, LEAD[1]!, { ...LEAD[2]!, polls: 30 }, LEAD[2]!];
  const { h, server, task, idle } = await planned(t, true, { leadTurns });
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => startsOf(server).length === 3, 60);
  const state = currentState(h);
  const run = state.runs![0] as unknown as Record<string, any>;
  Object.assign(run, { phase: "correcting", session_id: "pending", prompt_queued: false, verdict: null });
  delete run.rotation;
  writeJson(join(h.state, "state.json"), state);
  await runUntil(h, () => idle() && task().state !== "working", 20);
  assert.deepEqual([task().state, task().on, task().plan.stage, task().plan.phase], ["waiting", "approval", "approval", 2]);
  assert.match(issueComments(h), /Phase 2 could not start: its run did not begin\. `\/abox go` starts it\./);
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && ["review", "blocked"].includes(task().state), 60);
  assert.equal(task().state, "review");
});
