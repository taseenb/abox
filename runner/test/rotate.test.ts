/**
 * Session rotation (`daemon/rotate.ts`) on a fake clock and a fake harness: a lead's handoff past its point stores the
 * handoff (masked, 0600, the last 20 kept), runs the checks gate and opens the next lead session with the next prompt
 * (a passing and a failing check); a subagent still working 5 minutes after the handoff is stopped and named; the caps
 * count every session; no handoff (or one below the point) ends the phase; the task's last session pauses the task
 * instead of opening another.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import { capPoint, handoffTokensOf, noteRotatingSession } from "../src/daemon/handoffpoint.js";
import { handoffsDir, HANDOFFS_KEPT, storeHandoff } from "../src/daemon/handoffs.js";
import { runStatus } from "../src/daemon/status.js";
import { RESTART_CHECKS, resumeRotatedPrompt, rotateAtIdle } from "../src/daemon/rotate.js";
import type { Handoff } from "../../contracts/agent-harness@1/types.js";
import type { ActiveRun } from "../src/state.js";
import { sessionAt } from "./harness-fixtures.js";
import { building, HANDOFF, idleLead, iso, KEY, pollAt, REPO, rig, RUN, SECRET, type Rig } from "./rotate-rig.js";

const rotated = (r: Rig) => r.ledger.filter((event) => event.stage === "rotated");

test("a handoff past the point rotates: stored masked, the checks pass, the next session reads the handoff", async (t) => {
  const r = rig(t);
  building(r);
  idleLead(r, 120_000, HANDOFF);
  const run = await pollAt(r, "12:00:00");

  assert.equal(r.h.created.length, 1);
  assert.deepEqual(r.h.created[0]?.handoff, { point: 300_000, rounds: 5 }, "the default, under 70% of a 1M window; the rounds left");
  assert.equal(run?.session_id, "ses_2");
  assert.equal(run?.rotation?.n, 2);
  assert.equal(runStatus(r.d, run!).session, 2, "status.json names the session of a run that handed off");
  const first = r.h.prompts.find((prompt) => prompt.id === "ses_2")?.text ?? "";
  assert.match(first, /^\[abox · task o\/a#1 · session 2 of 50\] A fresh session continuing from a handoff\./);
  assert.match(first, /The checks passed: `npm test`\./);
  assert.match(first, /### Next\n\n- the parser\n- its tests/);
  assert.ok(first.indexOf("## Checks") < first.indexOf("## The handoff"));

  const record = r.d.state.data.threads[KEY];
  assert.equal(record?.sessions, 2);
  assert.equal(record?.handoff, 1);
  const file = join(handoffsDir(r.d, { source: "fake", thread: "o/a#1" }), "1.json");
  assert.equal(statSync(file).mode & 0o777, 0o600);
  const stored = readFileSync(file, "utf8");
  assert.ok(!stored.includes(SECRET), "the secret value is masked on disk");
  assert.match(stored, /\[REDACTED\]/);
  assert.equal(JSON.parse(stored).reason, "point");

  const [line] = rotated(r);
  assert.equal(line?.number, 2);
  assert.equal(line?.tokens, 120_000);
  assert.equal(line?.checks, "pass");
  assert.ok(!JSON.stringify(line).includes("the parser"), "the ledger never holds the handoff's text");
});

test("the first session of a later run goes on with the task's count, and nobody handed off: status.json does not name it", async (t) => {
  const r = rig(t);
  const run = building(r);
  r.d.state.data.threads[KEY]!.sessions = 3;
  delete run.rotation;
  await noteRotatingSession(r.d, run, { handoff: async () => {} } as never, run.session_id, 300_000);
  assert.equal((run as ActiveRun).rotation?.n, 4);
  assert.equal("session" in runStatus(r.d, run), false);
});

test("status.json numbers the leads: the one that handed off is never called by the next one's number", async (t) => {
  const r = rig(t);
  const run = building(r) as ActiveRun;
  const cost = (id: string, agent: string, parent: string | null) => ({ id, agent, parent, model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false }) as never;
  run.cost_prior_sessions = [cost("t", "triage", null), cost("ses_run", "lead", null), cost("b", "builder", "ses_run")];
  assert.ok(runStatus(r.d, run).agents.every((agent) => agent.number === undefined), "before a handoff");
  run.session_id = "ses_2";
  run.rotation = { session: "ses_2", n: 2, handed: true, point: 300_000 };
  const numbers = () => runStatus(r.d, run).agents.map((agent) => agent.number);
  assert.deepEqual(numbers(), [undefined, 1, undefined], "the new session is not in the list yet");
  run.cost_prior_sessions.push(cost("ses_2", "lead", null));
  assert.deepEqual(numbers(), [undefined, 1, undefined, 2]);
});

test("a failing check does not stop the rotation: the next prompt names it and its last 40 lines", async (t) => {
  const r = rig(t);
  building(r);
  const output = Array.from({ length: 60 }, (_, i) => `line ${i + 1}`).join("\n");
  r.h.validate = { results: [{ kind: "tests", command: "npm test", code: 2, output, timedOut: false, ms: 1 }], timeout: null };
  idleLead(r, 120_000, HANDOFF);
  await pollAt(r, "12:00:00");
  const first = r.h.prompts.find((prompt) => prompt.id === "ses_2")?.text ?? "";
  assert.match(first, /The check `npm test` failed with exit code 2\. Fix this first\./);
  assert.match(first, /line 21\n/);
  assert.match(first, /line 60/);
  assert.doesNotMatch(first, /line 20\n/);
  assert.equal(rotated(r)[0]?.checks, "fail");
});

test("a subagent still working 5 minutes after the handoff is stopped and named", async (t) => {
  const r = rig(t);
  building(r);
  r.h.children = [{ id: "ses_b", agent: "builder", parent: "ses_run", model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "active" }];
  r.h.sessions.set("ses_b", sessionAt("ses_b", { created: 1, updated: 2, busy: 3 }, { title: "builder: the parser" }));
  idleLead(r, 120_000, HANDOFF);
  await pollAt(r, "12:00:00");
  assert.equal(r.h.created.length, 0, "the descendants' wait holds the run");
  await pollAt(r, "12:04:59");
  assert.equal(r.h.created.length, 0);
  await pollAt(r, "12:05:01");
  assert.deepEqual(r.h.interrupts, ["ses_b"]);
  const first = r.h.prompts.find((prompt) => prompt.id === "ses_2")?.text ?? "";
  assert.match(first, /1 subagent was still running after 5 minutes and was stopped: builder: the parser\./);
});

test("the run's cost counts every session: the cap holds across a rotation", async (t) => {
  const r = rig(t);
  building(r);
  r.h.costs.set("ses_run", 1.5);
  idleLead(r, 120_000, HANDOFF);
  const run = await pollAt(r, "12:00:00");
  assert.equal(run?.session_id, "ses_2");
  assert.equal(run?.cost_prior_usd, 1.5);
  // the next session spends 0.6: 2.1 is past the $2 cap
  r.h.sessions.set("ses_2", sessionAt("ses_2", { created: 1, updated: 2, busy: 3 }));
  r.h.costs.set("ses_2", 0.6);
  // the hit asks the lead to hand off for the budget: the run waits for its handoff
  const after = await pollAt(r, "12:01:00");
  assert.notEqual(after, null, "a build's hit does not block");
  assert.deepEqual(r.h.handoffOps.at(-1), { id: "ses_2", ask: "budget" });
  assert.equal(after?.cost_usd, 2.1);
});

test("no handoff, or one below the point the core did not ask for, ends the phase as today", (t) => {
  const r = rig(t);
  const run = building(r);
  idleLead(r, 120_000, null);
  assert.equal(rotateAtIdle(r.d, run, r.h.sessions.get("ses_run")!, 0), false);
  idleLead(r, 90_000, HANDOFF);
  assert.equal(rotateAtIdle(r.d, run, r.h.sessions.get("ses_run")!, 0), false);
  idleLead(r, 120_000, { goal: "", done: [], next: [] } as Handoff);
  assert.equal(rotateAtIdle(r.d, run, r.h.sessions.get("ses_run")!, 0), false, "a malformed handoff is none");
  assert.equal(r.d.steps.has(RUN), false);
});

test("the task's last session hands off: the task pauses (reason limit), no session past the limit", async (t) => {
  const r = rig(t);
  building(r, 50, { last: true });
  idleLead(r, 90_000, HANDOFF);
  const run = await pollAt(r, "12:00:00");
  assert.equal(run, null);
  assert.equal(r.h.created.length, 0);
  assert.equal(r.ledger.find((event) => event.stage === "paused")?.reason, "limit");
  const record = r.d.state.data.threads[KEY];
  assert.equal(record?.state, "paused");
  assert.equal(record?.paused?.reason, "limit");
  assert.equal(record?.handoff, 50);
  // the pause's reply says it, with no mention
  assert.match(r.io.events.replies.at(-1)?.text ?? "", /^This task used its 50 sessions\. Reply `\/abox resume` to continue with 50 more\.\n\n<sub>abox · reply · /);
});

test("the session numbered max_sessions is created as the last", async (t) => {
  const r = rig(t);
  const run = building(r, 49);
  await noteRotatingSession(r.d, run, r.d.runtime, "ses_50", 1000);
  assert.deepEqual(r.h.handoffOps, [{ id: "ses_50", last: true }]);
  assert.equal(run.rotation?.n, 50);
  assert.equal(run.rotation?.last, true);
  // a resume after the limit's pause gives 50 more: the 51st is not the last, the 100th is
  await noteRotatingSession(r.d, run, r.d.runtime, "ses_51", 1000);
  assert.equal(run.rotation?.last, undefined);
});

test("the point: the config's tokens, at most 70% of the window (60% on a turn harness), an unknown window 200,000", () => {
  assert.equal(capPoint(300_000, 1_000_000, "tool"), 300_000);
  assert.equal(capPoint(300_000, 200_000, "tool"), 140_000);
  assert.equal(capPoint(300_000, 200_000, "turn"), 120_000);
  assert.equal(capPoint(300_000, null, "tool"), 140_000);
  assert.equal(capPoint(50_000, null, "turn"), 50_000);
});

test("21 handoffs keep the newest 20, and a task's folder goes when its record does", (t) => {
  const r = rig(t);
  building(r);
  const at = { source: "fake", thread: "o/a#1" };
  for (let n = 1; n <= 21; n += 1) storeHandoff(r.d, at, { session: n, at: iso("12:00:00"), run: RUN, reason: "point", fields: HANDOFF }, []);
  const names = readdirSync(handoffsDir(r.d, at)).sort((a, b) => parseInt(a) - parseInt(b));
  assert.equal(names.length, HANDOFFS_KEPT);
  assert.equal(names[0], "2.json");
  assert.equal(names.at(-1), "21.json");
  delete r.d.state.data.threads[KEY];
  storeHandoff(r.d, { source: "fake", thread: "o/b#2" }, { session: 1, at: iso("12:00:00"), run: RUN, reason: "point", fields: HANDOFF }, []);
  assert.throws(() => readdirSync(handoffsDir(r.d, at)), "the ended task's folder was swept");
});

test("a restart after the next session was saved, before its first prompt: recovery prompts it from the stored handoff", async (t) => {
  const r = rig(t);
  const run = building(r, 2);
  run.prompt_queued = false;
  r.d.store.save(run);
  storeHandoff(r.d, { source: "fake", thread: "o/a#1" }, { session: 1, at: iso("12:00:00"), run: RUN, reason: "point", fields: HANDOFF }, [SECRET]);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2 }));
  assert.equal(await resumeRotatedPrompt(r.d, run), true);
  const [sent] = r.h.prompts;
  assert.equal(sent?.id, "ses_run");
  assert.match(sent?.text ?? "", /session 2 of 50/);
  assert.ok(sent?.text.includes(RESTART_CHECKS));
  assert.match(sent?.text ?? "", /- the parser/);
  assert.ok(!sent?.text.includes(SECRET));
  assert.equal(r.d.store.get(RUN)?.prompt_queued, true);
  // a first build (session 1) is today's recovery's
  const first = building(r, 1);
  first.prompt_queued = false;
  assert.equal(await resumeRotatedPrompt(r.d, first), false);
});

test("a handoff seen at one idle and gone from the next read still rotates: the stored one, masked", async (t) => {
  const r = rig(t);
  building(r);
  r.h.children = [{ id: "ses_b", agent: "builder", parent: "ses_run", model: "p/m", costUSD: 0, tokens: { input: 1, output: 1 }, unpriced: false, state: "active" }];
  r.h.sessions.set("ses_b", sessionAt("ses_b", { created: 1, updated: 2, busy: 3 }));
  idleLead(r, 120_000, HANDOFF);
  await pollAt(r, "12:00:00");
  assert.equal(r.h.created.length, 0, "the descendants' wait holds the run");
  assert.equal(r.d.store.get(RUN)?.rotation?.stored, 1, "stored at its first read");
  // the builder's result woke the lead again: OpenCode's read of the newest messages no longer shows the call
  r.h.children = [];
  idleLead(r, 150_000, null);
  const run = await pollAt(r, "12:01:00");
  assert.equal(run?.session_id, "ses_2");
  const first = r.h.prompts.find((prompt) => prompt.id === "ses_2")?.text ?? "";
  assert.match(first, /### Next\n\n- the parser\n- its tests/);
  assert.ok(!first.includes(SECRET), "the stored one is masked");
  assert.match(first, /\[REDACTED\]/);
  assert.equal(r.ledger.some((event) => event.stage === "paused"), false);
  // the run's rotation keeps marks only: state.json holds no handoff text
  r.d.state.save();
  const state = readFileSync(join(r.dir, "state.json"), "utf8");
  assert.ok(!state.includes("the parser") && !state.includes("Add the parser"), "no handoff field in state.json");
});

test("a project task's point: the project's, else its repository's, else 300,000", (t) => {
  const r = rig(t);
  const run = building(r);
  const config = r.d.config as unknown as { repos: unknown[]; projects: Array<Record<string, unknown>> };
  run.project = "demo";
  config.projects.push({ name: "demo" });
  assert.equal(handoffTokensOf(r.d, run), 300_000, "neither sets one");
  config.repos = [{ ...REPO, handoff_tokens: 150_000 }];
  assert.equal(handoffTokensOf(r.d, run), 150_000, "a project with none: the repository's");
  config.projects[0]!.handoff_tokens = 120_000;
  assert.equal(handoffTokensOf(r.d, run), 120_000, "the project's first");
});
