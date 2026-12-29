// Plan mode's settings: the keys as agentd reads them (the vectors hold each bad value), a project's
// `plan_first` over its repository's, and `limits.max_question_rounds` as the rounds a task may ask.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Question } from "../../contracts/agent-harness@1/types.js";
import { parseConfig, type AgentdConfig } from "../src/config.js";
import { planFolderOf } from "../src/config-plan.js";
import { openRound, roundsLeft } from "../src/daemon/decisions.js";
import type { Deps } from "../src/daemon/deps.js";
import { planFirstOf } from "../src/daemon/plan-config.js";
import { StateDoc } from "../src/daemon/runstore.js";
import { buildPrompt, type ThreadView } from "../src/run/prompts.js";

const config = (extra: Record<string, unknown> = {}): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [{ slug: "o/a", base: "main" }, { slug: "o/b", base: "main", plan_first: true, plan_folder: "docs/plans", keep_plan: false }, { slug: "o/c", base: "main", plan_first: true }],
    projects: [{ name: "shop", repos: ["o/c"], plan_first: false }, { name: "web", repos: ["o/a"], plan_first: true }],
    ...extra,
  });

test("the plan keys: their defaults, a repository's own, and a project's plan_first over its repository's", () => {
  const c = config();
  const [a, b] = c.repos;
  assert.deepEqual([a?.plan_first, a?.plan_folder, a?.keep_plan, planFolderOf(a)], [undefined, undefined, undefined, "plans"]);
  assert.deepEqual([b?.plan_first, b?.plan_folder, b?.keep_plan, planFolderOf(b)], [true, "docs/plans", false, "docs/plans"]);
  assert.equal(c.limits.max_question_rounds, 5, "the default");
  const d = { config: c };
  assert.equal(planFirstOf(d, "o/a", {}), false, "nothing set");
  assert.equal(planFirstOf(d, "o/b", {}), true, "the repository's");
  assert.equal(planFirstOf(d, "o/c", { project: "shop" }), false, "the project's false wins");
  assert.equal(planFirstOf(d, "o/c", {}), true, "outside a project task, the repository's");
  assert.equal(planFirstOf(d, undefined, { project: "web" }), true, "a project's thread");
  assert.equal(planFirstOf(d, "o/a", { project: "gone" }), false, "an unknown project: the repository's");
});

function rig(t: { after: (fn: () => void) => void }, rounds: number) {
  const dir = mkdtempSync(join(tmpdir(), "abox-plan-config-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const state = new StateDoc(dir, () => {}, () => 0);
  const at = { source: "fake", thread: "o/a#1" };
  state.data.threads[`${at.source}:${at.thread}`] = { state: "working", rounds: 1 };
  const d = { paths: { stateDir: dir }, state, now: () => 0, config: config({ limits: { max_question_rounds: rounds } }) } as unknown as Deps;
  return { d, at };
}

const q = (topic: string): Question => ({ topic, question: `${topic}?`, recommended: `${topic} rec` });

test("limits.max_question_rounds 2: the task asks two rounds, triage and the lead together", (t) => {
  const { d, at } = rig(t, 2);
  assert.equal(roundsLeft(d, at), 2);
  openRound(d, at, "triage", [q("A")], []);
  assert.equal(roundsLeft(d, at), 1);
  openRound(d, at, "lead", [q("B")], []);
  assert.equal(roundsLeft(d, at), 0);
});

test("limits.max_question_rounds 0: no round is left, so triage and the lead ask nothing", (t) => {
  const { d, at } = rig(t, 0);
  // roundsLeft 0: triage blocks with its questions listed (triage.ts) and the lead's sessions get handoff.rounds 0, so
  // the harness refuses ask_people (session.ts, answers.ts)
  assert.equal(roundsLeft(d, at), 0);
});

test("the triage prompt names the configured rounds", () => {
  const issue = { number: 1, title: "t", body: "b", author: "a", labels: [], comments: [] } as unknown as ThreadView;
  const repo = config().repos[0]!;
  assert.match(buildPrompt(issue, repo, null, undefined, { maxRounds: 2 }), /asks at most 2 rounds of questions/);
  assert.match(buildPrompt(issue, repo, null), /asks at most 5 rounds of questions/, "the default");
});
