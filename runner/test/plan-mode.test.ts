// Plan mode's start: the verb on each state, `plan_first` on a repository and a
// project, the record's plan set and dropped, triage's prompt in plan mode, and the planner's prompt.
import { test } from "node:test";
import assert from "node:assert/strict";

import { parseConfig, type AgentdConfig } from "../src/config.js";
import type { Deps } from "../src/daemon/deps.js";
import { GO_OPTIONS_ELSEWHERE, notePlanMode, planModeOf, planRefusal, planningDir, startsPlan } from "../src/daemon/plan.js";
import { buildPlanPrompt } from "../src/run/plan-prompt.js";
import { buildPrompt, PLAN_MODE_LINE, type ThreadView } from "../src/run/prompts.js";
import type { TaskState } from "../src/task.js";

const config = (): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [{ slug: "o/a", base: "main" }, { slug: "o/b", base: "main", plan_first: true, plan_folder: "docs/plans" }, { slug: "o/c", base: "main" }],
    projects: [{ name: "web", repos: ["o/c"], plan_first: true }],
  });

function deps(): Deps {
  let saved = 0;
  return { config: config(), state: { data: { threads: {}, mentions: { pending: [] } }, save: () => (saved += 1) } } as unknown as Deps;
}

const thread = (repo: string, number = 7) => ({ source: "github", thread: `${repo}#${number}`, repo, number, title: "Add a settings loader!" });
const repoOf = (d: Deps, slug: string) => d.config.repos.find((entry) => entry.slug === slug)!;

test("`plan` starts a task on an idle, done or cancelled thread; elsewhere it is refused with the verb that applies", () => {
  for (const state of ["idle", "done", "cancelled"] as TaskState[]) assert.equal(planRefusal("plan", {}, state, undefined, "/abox"), null, state);
  const refused: Array<[TaskState, string | undefined, RegExp]> = [
    ["working", undefined, /`\/abox stop` ends it, and then `\/abox plan` plans a new one\./],
    ["queued", undefined, /`\/abox stop` ends it/],
    ["waiting", "answers", /It is waiting\. `\/abox stop` ends it/],
    ["waiting", "approval", /Its plan waits for approval\. Reply to change it, or `\/abox go` to approve it\./],
    ["paused", undefined, /`\/abox resume` continues it/],
    ["review", undefined, /A comment starts a correction/],
    ["blocked", undefined, /`\/abox retry` runs it again/],
  ];
  for (const [state, on, words] of refused) assert.match(planRefusal("plan", {}, state, on as never, "/abox") ?? "", words, state);
  assert.equal(planRefusal("go", {}, "waiting", "approval", "/abox"), null, "approval's go goes on (approve.ts)");
  assert.equal(planRefusal("go", { go: { budget: 3, gates: "phase" } }, "waiting", "approval", "/abox"), null);
  assert.equal(planRefusal("go", { go: { budget: 5 } }, "waiting", "answers", "/abox"), GO_OPTIONS_ELSEWHERE);
  assert.equal(planRefusal("go", {}, "waiting", "answers", "/abox"), null);
  assert.equal(planRefusal("start", {}, "working", undefined, "/abox"), null);
});

test("plan_first: a bare start of a new task plans on a repository or a project that sets it; `plan` always plans", () => {
  const d = deps();
  assert.equal(startsPlan(d, repoOf(d, "o/a"), {}, thread("o/a"), "start", "idle"), false, "nothing set");
  assert.equal(startsPlan(d, repoOf(d, "o/a"), {}, thread("o/a"), "plan", "idle"), true, "the verb");
  assert.equal(startsPlan(d, repoOf(d, "o/b"), {}, thread("o/b"), "start", "done"), true, "the repository's");
  assert.equal(startsPlan(d, repoOf(d, "o/c"), {}, thread("o/c"), "start", "cancelled"), true, "the project's");
  assert.equal(startsPlan(d, repoOf(d, "o/b"), {}, thread("o/b"), "start", "working"), false, "not a new task");
  assert.equal(startsPlan(d, repoOf(d, "o/b"), {}, thread("o/b"), "steer", "idle"), false, "not a start");
  // a queued turn plans when its queueing did: the record says so
  assert.equal(startsPlan(d, repoOf(d, "o/b"), { fromQueue: true }, thread("o/b"), "start", "idle"), false);
});

test("the record's plan: set by a plan's claim in the repository's folder, kept for its queued turn, dropped by a plain claim", () => {
  const d = deps();
  const at = thread("o/b");
  assert.equal(planModeOf(d, repoOf(d, "o/b"), {}, { ...at, thread_short: "issue-7", url: "", subject: "thread", open: true, state: "idle", change: null, replyTo: "" }, "start", "idle"), true);
  assert.deepEqual(d.state.data.threads["github:o/b#7"]?.plan, { stage: "planning", dir: "docs/plans/7-add-a-settings-loader" });
  assert.equal(planningDir(d, at), "docs/plans/7-add-a-settings-loader");
  assert.equal(startsPlan(d, repoOf(d, "o/b"), { fromQueue: true }, at, "start", "idle"), true, "the queued turn plans");
  notePlanMode(d, at, repoOf(d, "o/b"), false);
  assert.equal(d.state.data.threads["github:o/b#7"]?.plan, undefined);
  assert.equal(planningDir(d, at), null);
  // a plain claim on a thread with no record writes none
  const other = thread("o/a", 8);
  notePlanMode(d, other, repoOf(d, "o/a"), false);
  assert.equal(d.state.data.threads["github:o/a#8"], undefined);
});

const ISSUE: ThreadView = { number: 7, title: "Add a settings loader", body: "Load settings from a file.", labels: [], comments: [] } as unknown as ThreadView;

test("triage in plan mode is told not to ask; otherwise its prompt holds no such line", () => {
  const repo = config().repos[0]!;
  assert.ok(buildPrompt(ISSUE, repo, null, undefined, { plans: true }).includes(PLAN_MODE_LINE));
  const plain = buildPrompt(ISSUE, repo, null, undefined, {});
  assert.ok(!plain.includes(PLAN_MODE_LINE));
  assert.ok(!plain.includes("{{PLAN_MODE}}"));
});

test("the planner's prompt: the issue, the folder, the decisions, the rounds left, a revision's words", () => {
  const repo = config().repos[0]!;
  const text = buildPlanPrompt({ issue: ISSUE, repo, dir: "plans/7-add-a-settings-loader", decisions: "", roundsLeft: 3 });
  assert.match(text, /"title": "Add a settings loader"/);
  assert.match(text, /Write the plan in the folder `plans\/7-add-a-settings-loader`/);
  assert.match(text, /`plans\/7-add-a-settings-loader\/phase-<N>-<name>\.md`/);
  assert.match(text, /## Decisions[\s\S]*\(none\)/);
  assert.match(text, /This task may ask 3 more rounds\./);
  assert.match(text, /Budget: \$N/);
  assert.match(text, /decided by abox/);
  assert.match(text, /`ask_people`/);
  // the folder's exact name; the people's choices named, "decided by abox" for no rounds left only
  assert.match(text, /Use this exact name: abox reads\nthe plan only there\./);
  for (const choice of [/what is in scope, and what is out of it/, /a name or an interface a person sees/, /where new code goes, when the repository has no convention/, /a trade-off between two valid ways/]) assert.match(text, choice);
  assert.match(text, /write in the README the words that settle it/);
  assert.match(text, /Only with no rounds left, make the open choices yourself\.[\s\S]*While rounds are left, never write it\./);
  assert.match(text, /Never ask the people a fact\./);
  assert.doesNotMatch(text, /\{\{|A new direction/);
  const revised = buildPlanPrompt({ issue: ISSUE, repo, dir: "plans/x", decisions: "1. Format: JSON", roundsLeft: 0, direction: "Split phase 2." });
  assert.match(revised, /\n1\. Format: JSON\n/);
  assert.match(revised, /## A new direction\n\nSplit phase 2\./);
  assert.match(revised, /This task may ask 0 more rounds\./);
});
