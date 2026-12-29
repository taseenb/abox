/**
 * Plan mode end to end: agentd over the fake OpenCode server. `/abox plan …` claims the task in plan mode: triage is
 * told so, and its actionable verdict starts the planning run, a lead session in the phase `planning` from the plan
 * prompt. The planner (scripted) writes a stray file and asks one round; a plain reply answers it; the task resumes in
 * a planning session (the plan prompt, the answers above the handoff), the planner writes the plan folder, and the
 * export takes the folder alone. A planning run whose first prompt was never admitted is prompted with the plan prompt
 * again after a restart, never a build's. The plan is delivered as a draft (no tests step, the plan's body), the issue
 * gets its summary once, and the task waits for approval; a question there goes to the explorer and a change to a
 * decision holds; a review comment or an issue comment revises the plan (a new commit on the draft's branch, the issue
 * says "Plan revised."); an invalid plan waits with why. A planner that writes another folder is blocked with the
 * plan's own words, and `retry` plans again. A review comment read as a steer with a suggested go revises the plan and
 * gets the reply; a go alone only replies.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import type { Handoff, Question } from "../../contracts/agent-harness@1/types.js";
import { PLAN_MODE_LINE } from "../src/run/prompts.js";
import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, writeJson, runAgentd, issueComments, addIssue, currentStatus, shownOn } from "./e2e-harness.js";

goldens();

const prs = (h: { dir: string }): Array<Record<string, any>> => readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);

const HANDOFF: Handoff = { goal: "Plan the settings loader.", done: ["read the code"], next: ["write the plan"], findings: ["the planner's finding"] };
const QUESTIONS: Question[] = [{ topic: "Format", question: "Should the settings be JSON or TOML?", recommended: "JSON" }];
const DIR = "plans/2-add-a-settings-loader";

const PHASE1 = `${DIR}/phase-1-loader.md`;
const PLAN_FILES = { [PHASE1]: "# The loader\n\n- [ ] read the file\n- [ ] parse it\n" };

test("PLAN1: plan mode: triage told, a planner round, a plain reply, the plan folder delivered as a draft, waiting for approval", async (t) => {
  // no tests step for a plan: the fake repository's own test (it needs feature.txt) is never run
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadTurns: [
        { file: "stray.txt", content: "not the plan's\n" },
        { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN_FILES },
        { file: `${DIR}/phase-2-toml.md`, content: "# TOML\n\n- [ ] use TOML\n" },
      ],
      explore: ["The settings live in settings.json."],
    },
  );
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  addIssue(h, 2, "Add a settings loader");
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  const first = (id: string, state: string): boolean => leads()[0] === id && state !== "busy";
  h.opencode.questions = (session) => (first(session.id, session.state) ? QUESTIONS : null);
  h.opencode.handoff = (session) => (first(session.id, session.state) ? HANDOFF : null);
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  await runUntil(h, () => task().state === "waiting" && issueComments(h).includes("<sub>abox · questions · round 1 of 5</sub>"), 60);

  const triage = String(server.prompts.find((prompt) => prompt.agent === "triage")?.text ?? "");
  assert.ok(triage.includes(PLAN_MODE_LINE), "triage is told the task plans first");
  assert.deepEqual(task().plan, { stage: "planning", dir: DIR });
  const planner = server.prompts.find((prompt) => prompt.sessionID === leads()[0] && prompt.kind === "start");
  assert.equal(planner?.agent, "lead", "the planner is a lead session");
  assert.match(String(planner?.text ?? ""), new RegExp(`Write the plan in the folder \`${DIR}\``));
  assert.match(String(planner?.text ?? ""), /This task may ask 5 more rounds\./);
  assert.equal(h.opencode.handoffs?.get(leads()[0]!)?.rounds, 5, "the planner was told the rounds left");
  assert.ok(ledgerEvents(h).some((event) => event.stage === "build_started" && event.planning === true), "the planning run's start");
  assert.equal(prs(h).length, 0, "nothing pushed");

  mention(h, 2, "1: JSON, please", { seed: false });
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 60);
  const second = String(server.prompts.find((prompt) => prompt.sessionID === leads()[1] && prompt.kind === "start")?.text ?? "");
  assert.match(second, new RegExp(`Write the plan in the folder \`${DIR}\``), "the resume is a planning session");
  assert.ok(second.indexOf("## Answers to your questions") < second.indexOf("the planner's finding"), "the answers above the handoff");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the resume ran no triage");
  const head = String(prs(h)[0]?.headRefName ?? "");
  assert.ok(head !== "", "the draft names its branch");
  const files = execFileSync("git", ["--git-dir", h.origin, "diff", "--name-only", `main...${head}`], { encoding: "utf8" }).trim().split("\n");
  assert.deepEqual(files, [`${DIR}/README.md`, PHASE1], "only the plan folder was exported");
  // no tests step; the draft's body is the plan's; the issue's summary once; the task waits for approval
  const tests = ledgerEvents(h).filter((event) => event.stage === "step" && event.step === "tests" && event.phase === "end");
  assert.deepEqual(tests.map((event) => [event.outcome, event.why]), [["skipped", "a plan changes no code"]]);
  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(body, /^This draft holds abox's plan for #2 as first written\. The plan's live state is in `abox tasks` and the web\. While the plan waits for approval, a comment here changes it, and `\/abox go` approves it/);
  assert.match(body, /1\. The loader \(2 items\)/);
  assert.match(body, /Closes #2$/);
  assert.equal(issueComments(h).split("The plan is ready for review:").length - 1, 1, "the summary posted once");
  assert.match(issueComments(h), /\n\nReply to change it, or `\/abox go` to approve: `budget=N`, `gates=phase`\.\n\n<sub>abox · plan · PR #\d+ · \$[0-9.]+ · run [0-9a-f]{8}<\/sub>/);
  await runUntil(h, () => (currentStatus(h).runs ?? []).length === 0 && task().state === "waiting", 5);
  assert.equal(task().on, "approval");
  assert.deepEqual({ ...task().plan, change: undefined }, { stage: "approval", dir: DIR, change: undefined, url: String(prs(h)[0]!.url ?? "https://github.com/o/r/pull/101"), phases: [{ file: "phase-1-loader.md", title: "The loader", done: 0, total: 2 }], estimate: 5 });

  // on approval a question goes to the explorer, and a change to a decision holds for a yes: neither revises
  const planning = (): number => ledgerEvents(h).filter((event) => event.stage === "build_started" && event.planning === true).length;
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"question"}]}', '{"messages":[{"i":0,"intent":"revise"}],"revise":[{"n":1,"was":"JSON","now":"TOML"}]}'];
  mention(h, 2, "which file holds the settings?", { seed: false });
  await runUntil(h, () => issueComments(h).includes("The settings live in settings.json.") && task().explore === undefined, 30);
  mention(h, 2, "use TOML after all", { seed: false });
  await runUntil(h, () => task().on === "confirm", 30);
  assert.equal(task().state, "waiting");
  assert.equal(planning(), 2, "no revision run");
  assert.equal(prs(h).length, 1);

  // a yes confirms the change and revises the plan with the words, as a plain message does
  const comments = issueComments(h);
  mention(h, 2, "yes", { seed: false });
  await runUntil(h, () => planning() === 3 && currentState(h).active === null && task().state === "waiting" && task().on === "approval", 60);
  const revision = String(server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").at(-1)?.text ?? "");
  assert.match(revision, /## A new direction/);
  assert.match(revision, /use TOML after all/);
  assert.deepEqual(task().plan.phases.map((phase: { title: string }) => phase.title), ["The loader", "TOML"]);
  assert.equal(task().confirm, undefined);
  // the revision answers with the plan, its first line saying it
  assert.match(issueComments(h).replace(comments, ""), /Plan revised\.\n\nThe plan is ready for review: \S+\n\n1\. The loader \([^)]*\)\n2\. TOML /);
  await runUntil(h, () => (currentStatus(h).runs ?? []).length === 0 && currentStatus(h).state === "idle", 10);
});

test("PLAN2: a planning run whose prompt was never admitted is prompted with the plan prompt again", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  await runUntil(h, () => currentState(h).active?.phase === "planning", 30);

  // a crash between saving the planning session and admitting its first prompt: no turn, no outcome, no busy time
  const statePath = join(h.state, "state.json");
  const state = readJson<Record<string, any>>(statePath, {});
  const lead = server.sessions.get(state.runs[0].session_id);
  assert.ok(lead, "the planning session exists");
  lead.turn = null;
  lead.promptCount = 0;
  lead.steps = [];
  delete lead.outcome;
  delete lead.time.busy;
  state.runs[0].prompt_queued = false;
  writeJson(statePath, state);

  const before = server.prompts.filter((prompt) => prompt.agent === "lead").length;
  const tick = await runAgentd(h.env, ["--once"]);
  assert.equal(tick.code, 0, tick.err || tick.out);
  const prompts = server.prompts.filter((prompt) => prompt.agent === "lead");
  assert.equal(prompts.length, before + 1);
  assert.equal(prompts.at(-1)?.sessionID, lead.id);
  assert.match(String(prompts.at(-1)?.text ?? ""), new RegExp(`Write the plan in the folder \`${DIR}\``), "the plan prompt, not a build's");
  const after = currentState(h);
  assert.equal(after.active?.phase, "planning");
  assert.equal(after.active?.prompt_queued, true);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "build_resumed" && event.planning === true).length, 1);
});

test("PLAN3: a plan revised on approval: an inline review comment and an issue comment, each a commit, each answered once", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [
      { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN_FILES },
      { file: `${DIR}/phase-2-tests.md`, content: "# The tests\n\n- [ ] test it\n" },
      { file: `${DIR}/phase-3-docs.md`, content: "# The docs\n\n- [ ] say it\n" },
    ],
  });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  const planned = (n: number): boolean => ledgerEvents(h).filter((event) => event.stage === "build_started" && event.planning === true).length === n;
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.stage === "approval", 60);
  const pr = prs(h)[0]!;
  const head = String(pr.headRefName);
  const commits = (): number => Number(execFileSync("git", ["--git-dir", h.origin, "rev-list", "--count", `main..${head}`], { encoding: "utf8" }).trim());
  assert.equal(commits(), 1);
  const comments = issueComments(h);

  // an inline review comment on the draft, a plain one: the interpreter reads a steer, and the plan is revised
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}', '{"messages":[{"i":0,"intent":"correct"}]}'];
  mention(h, Number(pr.number), "add a phase for the tests", { inline: { path: PHASE1, line: 3 }, seed: false });
  await runUntil(h, () => planned(2) && idle() && task().state === "waiting" && commits() === 2, 60);
  const revision = String(server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").at(-1)?.text ?? "");
  assert.match(revision, new RegExp(`Write the plan in the folder \`${DIR}\``), "a planning session");
  assert.match(revision, /## A new direction/);
  assert.match(revision, /\[inline on plans\/2-add-a-settings-loader\/phase-1-loader\.md:3\]: "add a phase for the tests"/);
  assert.equal(task().on, "approval");
  assert.deepEqual(task().plan.phases.map((phase: { title: string }) => phase.title), ["The loader", "The tests"]);
  assert.equal(prs(h).length, 1, "the same draft");
  // a revision answers once on the issue: the plan, its first line saying it
  const revised = (): string[] => issueComments(h).replace(comments, "").split("Plan revised.\n\nThe plan is ready for review: ").slice(1);
  assert.equal(revised().length, 1);
  assert.match(revised()[0]!, /^\S+\n\n1\. The loader \([^)]*\)\n2\. The tests \(1 item\)\n[\s\S]*<sub>abox · plan · /);

  // a plain comment on the issue revises it again
  mention(h, 2, "and document it", { seed: false });
  await runUntil(h, () => planned(3) && idle() && task().state === "waiting" && commits() === 3, 60);
  assert.deepEqual(task().plan.phases.map((phase: { title: string }) => phase.title), ["The loader", "The tests", "The docs"]);
  assert.equal(revised().length, 2, "one answer a revision");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "interpret").length, 2);
  // each revision's commit says it changed the plan; the first plan's is a build's
  const subjects = execFileSync("git", ["--git-dir", h.origin, "log", "--format=%s", `main..${head}`], { encoding: "utf8" }).trim().split("\n");
  assert.deepEqual(subjects, ["agent: Add a settings loader (#2) [plan]", "agent: Add a settings loader (#2) [plan]", "agent: Add a settings loader (#2)"]);
});

test("PLAN7: a review comment read as a steer with a suggested go revises the plan and gets the reply", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [
      { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN_FILES },
      { file: PHASE1, content: "# The loader\n\n- [ ] read the file\n- [ ] parse it\n- [ ] check it\n" },
    ],
  });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  const planned = (n: number): boolean => ledgerEvents(h).filter((event) => event.stage === "build_started" && event.planning === true).length === n;
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.stage === "approval", 60);
  const pr = prs(h)[0]!;

  // one more work item in phase 1, read as a steer that also suggests go: the plan is revised, and the reply posted
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer","suggest":"go"}]}'];
  mention(h, Number(pr.number), "add a check step to phase 1, then go", { inline: { path: PHASE1, line: 3 }, seed: false });
  await runUntil(h, () => planned(2) && idle() && task().state === "waiting" && issueComments(h).includes("Did you mean `/abox go`?"), 60);
  const revision = String(server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").at(-1)?.text ?? "");
  assert.match(revision, /add a check step to phase 1, then go/, "the plan revised with the person's words");
  assert.equal(task().plan.stage, "approval", "never approved by the suggestion");
  assert.equal(task().plan.approved, undefined);
  assert.equal(issueComments(h).split("Did you mean").length - 1, 1);
  assert.equal(task().chatter, undefined, "not recorded as chatter");
});

test("PLAN4: an invalid plan waits for approval with why, and a reply to change it", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns: [{ file: `${DIR}/README.md`, content: "# Plan\n" }] });
  cleanup(t, h, server);
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  await runUntil(h, () => (currentStatus(h).runs ?? []).length === 0 && task().state === "waiting" && task().plan?.stage === "approval", 60);
  assert.equal(task().on, "approval");
  assert.equal(task().plan.invalid, "The plan has no phase file (phase-1-NAME.md).");
  assert.equal(task().plan.phases, undefined);
  assert.match(issueComments(h), /The plan is not valid: the plan has no phase file \(phase-1-NAME\.md\)\. Reply to change it\./);
  assert.doesNotMatch(issueComments(h), /go budget=N|ready for review/, "an invalid plan is not offered for approval");
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /The plan is not valid:/);
});

test("PLAN6: a planner that writes another folder is blocked with the plan's words, the row says not written, and `retry` plans again", async (t) => {
  const h = harness();
  const other = "plans/2-settings-loader";
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [
      { file: `${other}/README.md`, content: "# Plan\n\nBudget: $5\n", files: { [`${other}/phase-1-loader.md`]: "# The loader\n\n- [ ] read\n" } },
      { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN_FILES },
    ],
  });
  cleanup(t, h, server);
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  await runUntil(h, () => idle() && task().state === "blocked" && /The plan was not written/.test(issueComments(h)), 60);
  assert.equal(task().plan?.stage, "planning");
  assert.equal(prs(h).length, 0, "no draft");
  const blocked = issueComments(h);
  assert.match(blocked, new RegExp(`The plan was not written\\. abox found no file in \`${DIR}\`, the folder this task names\\. \`/abox retry\` plans again\\.`));
  assert.doesNotMatch(blocked, /without changing any file/, "not the build's words");

  // `retry` on the blocked planning task plans again: the planner writes the folder this time
  mention(h, 2, "/abox retry", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.stage === "approval", 60);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "build_started" && event.planning === true).length, 2);
  assert.equal(prs(h).length, 1, "the plan's draft");
  assert.equal(task().plan?.estimate, 5);
});

test("PLAN5: `go budget=3` approves the plan: the budget set, the approval recorded, phase 1 started on the draft's branch", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [
      { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: PLAN_FILES },
      { file: "feature.txt", content: "the loader\n", files: { [PHASE1]: "# The loader\n\n- [x] read the file\n- [x] parse it\n" } },
    ],
  });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "200";
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  mention(h, 2, "/abox plan add a settings loader");
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  await runUntil(h, () => idle() && task().state === "waiting" && task().plan?.stage === "approval", 60);
  const head = String(prs(h)[0]!.headRefName);
  const comments = issueComments(h);

  // a go alone is chatter with the suggestion: a reply only, nothing approved, nothing revised
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"chatter","suggest":"go"}]}'];
  mention(h, 2, "looks good, ship it", { seed: false });
  await runUntil(h, () => issueComments(h).includes("Did you mean `/abox go`?"), 30);
  assert.equal(task().plan.stage, "approval");
  assert.equal(task().plan.approved, undefined);

  // a listed person's go with a budget: phase 1 starts on the draft's branch, the budget and the approval recorded
  mention(h, 2, "/abox go budget=3", { seed: false });
  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "correction_started" && event.plan_phase === 1), 60);
  const started = ledgerEvents(h).find((event) => event.stage === "correction_started" && event.plan_phase === 1)!;
  assert.equal(started.branch, head, "on the draft's branch");
  assert.equal(task().plan.stage, "phases");
  assert.equal(task().plan.phase, 1);
  assert.equal(task().plan.approved.budget, 3);
  assert.equal(typeof task().plan.approved.by, "string");
  assert.deepEqual(task().budget, { limit_usd: 3, spent_usd: 0 });
  const phase = String(server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").at(-1)?.text ?? "");
  assert.match(phase, new RegExp(`Phase 1, \`${PHASE1}\``));
  // the approval's one-line reply
  assert.match(shownOn(h, 2), /@\S+ Approved, budget \$3\.00\.\n\n<sub>abox · reply/);
  const added = issueComments(h).replace(comments, "");
  assert.equal((added.match(/Approved, budget/g) ?? []).length, 1, "one reply for the approval");
  await runUntil(h, () => idle() && currentStatus(h).state === "idle" && task().state === "review", 60);
});
