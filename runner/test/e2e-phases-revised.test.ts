/** The phases end to end, changed on the way: a plan revised, paused or closed while it waits, and a budget used up. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { type FakeLeadTurn, goldens, mention, currentState, runUntil, writeJson, issueComments, labelsOf, setPullState } from "./e2e-harness.js";
import { DIR, PHASE1, PHASE2, TICKED1, LEAD, prs, git, runCosts, planned, LONGER, startsOf } from "./phases-kit.js";

goldens();

test("PH5: a steer at a gate revises the plan and keeps its budget", async (t) => {
  const more = "# The tests\n\n- [ ] test it\n- [ ] test an empty file\n";
  const lead: FakeLeadTurn[] = [LEAD[0]!, LEAD[1]!, { file: PHASE2, content: more }, { file: "loader.test.txt", content: "the tests\n", files: { [PHASE2]: more.replaceAll("[ ]", "[x]") } }];
  const { h, task, idle } = await planned(t, true, { leadTurns: lead });
  mention(h, 2, "/abox go budget=4 gates=phase", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.phase === 2, 60);
  const first = task().budget.spent_usd;
  assert.ok(first > 0);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 2, "/abox test an empty file too", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.phases?.[1]?.total === 2, 60);
  assert.equal(task().plan.phases[1].total, 2, "the plan was revised");
  assert.equal(task().budget.limit_usd, 4, "the approved budget, never the run's cap");
  const revised = task().budget.spent_usd;
  assert.ok(revised > first, "the revision's cost on top of phase 1's");
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && task().state === "review", 60);
  assert.equal(task().budget.limit_usd, 4);
  assert.ok(task().budget.spent_usd > revised, "and phase 2's");
});

test("PH13: a revision paused and resumed delivers the revised plan on its draft", async (t) => {
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { file: PHASE2, content: LONGER, polls: 30 }, { file: PHASE1, content: "# The loader\n\n- [ ] read the file\n" }];
  const { h, server, task, idle } = await planned(t, true, { leadTurns });
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.handoff = (session, held) =>
    held.ask === "pause" && session.state !== "busy" ? { goal: "The plan.", done: ["the file"], next: ["the rest"], findings: [] } : null;
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 2, "/abox test an empty file too", { seed: false });
  await runUntil(h, () => startsOf(server).length === 2, 30);
  mention(h, 2, "/abox pause", { seed: false });
  await runUntil(h, () => task().state === "paused" && idle(), 60);
  mention(h, 2, "/abox resume", { seed: false });
  await runUntil(h, () => idle() && ["waiting", "blocked"].includes(task().state), 60);
  assert.deepEqual([task().state, task().on], ["waiting", "approval"]);
  assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => phase.total), [1, 2], "the paused work and the resumed session's");
});

test("PH15: a phase stopped and retried spends the approved budget; used up, it waits, and resume budget=+N builds the phase", async (t) => {
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { ...LEAD[1]!, polls: 30 }, { file: "more.txt", content: "more\n", polls: 30 }, { file: "last.txt", content: "last\n" }, LEAD[2]!];
  const { h, server, task, idle, head } = await planned(t, true, { leadTurns, cost: { base: 0.01 } });
  mention(h, 2, "/abox go budget=4", { seed: false });
  const stopped = async (start: number): Promise<number> => {
    await runUntil(h, () => startsOf(server).length === start && task().state === "working" && currentState(h).active !== null, 30);
    const id = String(currentState(h).active!.run_id);
    mention(h, 2, "/abox stop", { seed: false });
    await runUntil(h, () => task().state === "cancelled" && idle(), 60);
    return runCosts(h, [id])[0]!;
  };
  const near = (usd: number): void => assert.ok(Math.abs(task().budget.spent_usd - usd) < 1e-9, `spent ${task().budget.spent_usd}, not ${usd}`);
  const first = await stopped(2);
  assert.ok(first > 0);
  assert.equal(task().budget.limit_usd, 4);
  near(first);
  mention(h, 2, "/abox retry", { seed: false });
  const second = await stopped(3);
  assert.equal(task().budget.limit_usd, 4, "the approved budget, never the run's cap");
  near(first + second);

  const state = currentState(h);
  (state.threads as Record<string, Record<string, any>>)["github:o/r#2"]!.budget.spent_usd = 4.2;
  writeJson(join(h.state, "state.json"), state);
  mention(h, 2, "/abox retry", { seed: false });
  await runUntil(h, () => task().state === "waiting", 20);
  assert.deepEqual([task().on, task().plan.stage, idle(), startsOf(server).length], ["budget", "phases", true, 3], "no session");
  assert.match(issueComments(h), /This task reached its budget of \$4\.00 \(\$4\.20 spent\)\. Reply `\/abox resume budget=\+10` to continue with \$10 more\./);
  mention(h, 2, "/abox resume budget=+10 read the file as UTF-8", { seed: false });
  await runUntil(h, () => idle() && ["review", "blocked"].includes(task().state), 60);
  assert.equal(task().state, "review");
  assert.match(startsOf(server)[3]!, new RegExp(`^You are building one phase of a plan[\\s\\S]*Phase 1, \`${PHASE1}\`[\\s\\S]*This run continues a stopped run's work\\.[\\s\\S]*read the file as UTF-8`));
  assert.equal(git(h, "show", `${head}:${PHASE1}`), TICKED1, "the first stopped run's ticks are delivered");
  assert.equal(git(h, "show", `${head}:last.txt`), "last\n");
  assert.equal(task().budget.limit_usd, 14);
  assert.ok(task().budget.spent_usd > 4.2);
});

test("PH16: a waiting plan's draft closed: its label goes, a retry and a resume start nothing until it is open again", async (t) => {
  const again: FakeLeadTurn = { file: `${DIR}/README.md`, content: "# Plan again\n\nBudget: $5\n", files: { [PHASE2]: LONGER } };
  const { h, server, task, idle, head } = await planned(t, true, { leadTurns: [LEAD[0]!, LEAD[1]!, again] });
  mention(h, 2, "/abox go budget=4 gates=phase", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.phase === 2, 60);
  assert.deepEqual([...labelsOf(h, 2)].filter((label) => label.startsWith("agent:")), ["agent:waiting"]);
  const state = currentState(h);
  (state.threads as Record<string, Record<string, any>>)["github:o/r#2"]!.budget.spent_usd = 4.2;
  writeJson(join(h.state, "state.json"), state);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 2, "/abox test more too", { seed: false });
  await runUntil(h, () => task().on === "budget", 30);
  assert.equal(task().plan.stage, "planning", "the change waits for budget");
  const tip = git(h, "rev-parse", head);
  const sessions = startsOf(server).length;

  setPullState(h, Number(prs(h)[0]!.number), "CLOSED");
  await runUntil(h, () => task().state === "blocked", 30);
  assert.deepEqual([...labelsOf(h, 2)].filter((label) => label.startsWith("agent:")), ["agent:blocked"]);

  const refused = async (text: string, want: RegExp): Promise<void> => {
    const before = issueComments(h).length;
    mention(h, 2, text, { seed: false });
    await runUntil(h, () => issueComments(h).length > before, 30);
    assert.match(issueComments(h).slice(before), want);
    assert.deepEqual([task().state, idle(), startsOf(server).length], ["blocked", true, sessions], text);
  };
  await refused("/abox retry", /The plan's pull request is not open, so abox cannot change it\. `\/abox stop` ends the task\./);
  await refused("/abox resume budget=+10", /The plan's pull request was closed, so there is nothing to resume\. Open the pull request again and comment `\/abox retry`/);
  assert.equal(task().budget.limit_usd, 4, "nothing added");
  assert.equal(git(h, "rev-parse", head), tip, "nothing pushed");

  // open again, the retry waits for budget, and its resume revises the plan on the draft
  setPullState(h, Number(prs(h)[0]!.number), "OPEN");
  mention(h, 2, "/abox retry", { seed: false });
  await runUntil(h, () => task().state === "waiting", 30);
  assert.equal(task().on, "budget");
  mention(h, 2, "/abox resume budget=+10", { seed: false });
  await runUntil(h, () => idle() && ["waiting", "blocked"].includes(task().state) && startsOf(server).length > sessions, 60);
  assert.deepEqual([task().state, task().on, startsOf(server).length], ["waiting", "approval", sessions + 1]);
  assert.equal(git(h, "show", `${head}:${PHASE2}`), LONGER);
});
