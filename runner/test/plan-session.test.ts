/**
 * A planning session's rotation and recovery (`daemon/plan-session.ts`) on the rotation rig: the next
 * session after a planning lead's handoff has no builders, runs no checks gate and reads the plan prompt with the
 * handoff, never a build's words; a rotated planning session's first prompt after a restart is the same composer's; a
 * waiting planning run starts a planning session again.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import { storeHandoff } from "../src/daemon/handoffs.js";
import { reconsiderWaiting } from "../src/daemon/resume.js";
import { resumeRotatedPrompt } from "../src/daemon/rotate.js";
import type { Verdict } from "../src/run/verdict.js";
import { sessionAt } from "./harness-fixtures.js";
import { building, HANDOFF, idleLead, iso, KEY, pollAt, rig, RUN, SECRET, type Rig } from "./rotate-rig.js";

const DIR = "plans/1-t";

/** The rig's run, planning: the run phase `planning` and the record's plan folder. */
function planning(r: Rig, n = 1): ReturnType<typeof building> {
  const run = building(r, n);
  run.phase = "planning";
  r.d.store.save(run);
  r.d.state.data.threads[KEY]!.plan = { stage: "planning", dir: DIR };
  return run;
}

test("a planning lead's handoff rotates to a planning session: no builders, no checks gate, the plan prompt and the handoff", async (t) => {
  // three builders a run: a build's rotation would give the run its builders
  const r = rig(t, { max_builders_per_run: 3 });
  planning(r);
  // a checks gate that ran would show this failure in the prompt
  r.h.validate = { results: [{ kind: "tests", command: "npm test", code: 2, output: "boom", timedOut: false, ms: 1 }], timeout: null };
  idleLead(r, 120_000, HANDOFF);
  const run = await pollAt(r, "12:00:00");

  assert.equal(run?.session_id, "ses_2");
  assert.equal(run?.phase, "planning");
  const [created] = r.h.created;
  assert.equal(created?.title, "abox plan o/a#1 session 2");
  assert.equal(run?.builders, undefined, "no builders");
  const first = r.h.prompts.find((prompt) => prompt.id === "ses_2")?.text ?? "";
  assert.match(first, new RegExp(`Write the plan in the folder \`${DIR}\``));
  assert.match(first, /\[abox · plan for o\/a#1 · session 2 of 50\] A fresh planning session/);
  assert.match(first, /### Next\n\n- the parser\n- its tests/);
  assert.ok(first.indexOf("Write the plan") < first.indexOf("## The handoff"), "the plan prompt above the handoff");
  assert.doesNotMatch(first, /## Checks|npm test|boom|Keep working until the task is finished/, "no build's handoff words, no checks");
  const line = r.ledger.find((event) => event.stage === "rotated");
  assert.equal(line?.checks, "skipped");
  assert.equal(line?.planning, true);
  assert.equal(line?.number, 2);
});

test("the task's last planning session hands off: the task pauses, as a build's", async (t) => {
  const r = rig(t);
  const run = planning(r, 50);
  run.rotation = { ...run.rotation!, last: true };
  r.d.store.save(run);
  idleLead(r, 90_000, HANDOFF);
  assert.equal(await pollAt(r, "12:00:00"), null);
  assert.equal(r.h.created.length, 0);
  assert.equal(r.d.state.data.threads[KEY]?.state, "paused");
});

test("a restart before a rotated planning session's first prompt: the plan prompt with the stored handoff", async (t) => {
  const r = rig(t);
  const run = planning(r, 2);
  run.prompt_queued = false;
  r.d.store.save(run);
  storeHandoff(r.d, { source: "fake", thread: "o/a#1" }, { session: 1, at: iso("12:00:00"), run: RUN, reason: "point", fields: HANDOFF }, [SECRET]);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2 }));
  assert.equal(await resumeRotatedPrompt(r.d, run), true);
  const [sent] = r.h.prompts;
  assert.equal(sent?.id, "ses_run");
  assert.match(sent?.text ?? "", new RegExp(`Write the plan in the folder \`${DIR}\``));
  assert.match(sent?.text ?? "", /session 2 of 50/);
  assert.match(sent?.text ?? "", /- the parser/);
  assert.doesNotMatch(sent?.text ?? "", /## Checks|the checks did not run again/);
  assert.ok(!sent?.text.includes(SECRET));
  assert.equal(r.d.store.get(RUN)?.prompt_queued, true);
});

test("a restart before a rotated planning session's first prompt, its plan folder gone: blocked with a sentence", async (t) => {
  const r = rig(t);
  const run = planning(r, 2);
  delete r.d.state.data.threads[KEY]!.plan;
  run.prompt_queued = false;
  r.d.store.save(run);
  storeHandoff(r.d, { source: "fake", thread: "o/a#1" }, { session: 1, at: iso("12:00:00"), run: RUN, reason: "point", fields: HANDOFF }, []);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2 }));
  assert.equal(await resumeRotatedPrompt(r.d, run), true);
  assert.equal(r.h.prompts.length, 0);
  assert.equal(r.d.store.get(RUN), null, "the run ended blocked");
  assert.match(JSON.stringify(r.ledger), /the planning task kept no plan folder/);
});

test("a waiting planning run starts its planning session again (startPlan), never a build", async (t) => {
  const r = rig(t);
  const run = planning(r);
  const verdict: Verdict = { actionable: true, confidence: 0.9, summary: "Add the parser.", reason: "clear", questions: [], plan: [], risk: "low", question: false };
  Object.assign(run, { phase: "waiting", session_id: "", prompt_queued: false, verdict, waiting: { reason: "o/a#2 holds the files", since: iso("11:30:00") } });
  delete run.rotation;
  r.d.store.save(run);
  // the start's prepare with no git and no workspace: every call answers a commit id (as confirm.test.ts's)
  const commit = "0123456789abcdef0123456789abcdef01234567";
  const any = new Proxy({}, { get: (_target, key) => (key === "then" ? undefined : async () => commit) });
  Object.assign(r.d, { git: { forRepo: () => any } });
  Object.assign(r.d, { workspace: new Proxy(r.d.workspace, { get: (target, key) => (key in target ? (target as never)[key] : async () => ({ code: 0, stdout: "", stderr: "", output: "" })) }) });
  await reconsiderWaiting(r.d, true);
  await r.d.steps.drain();

  const started = r.d.store.get(RUN);
  assert.equal(started?.phase, "planning", JSON.stringify(r.ledger.filter((event) => event.stage === "blocked")));
  assert.deepEqual(r.h.created.map((body) => body.title), ["abox plan o/a#1"], "a planning session, not a build's");
  const first = r.h.prompts.find((prompt) => prompt.id === started?.session_id)?.text ?? "";
  assert.match(first, new RegExp(`Write the plan in the folder \`${DIR}\``));
  assert.doesNotMatch(first, /Keep working until the task is finished/, "no build's words");
  assert.equal(r.ledger.find((event) => event.stage === "build_started")?.planning, true);
});
