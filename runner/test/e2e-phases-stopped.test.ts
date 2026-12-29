/** The phases end to end, stopped: a phase, a plan or its revision that a person stops, or that cannot start, and then retries. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { type FakeLeadTurn, goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, writeJson, issueComments, addIssue, currentStatus } from "./e2e-harness.js";
import { DIR, PHASE1, PHASE2, TICKED1, LEAD, git, planned, LONGER, startsOf } from "./phases-kit.js";

goldens();

test("PH7: a phase stopped and retried runs that phase again from its prompt, on its kept work, and the next phase follows", async (t) => {
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { ...LEAD[1]!, polls: 30 }, { file: "more.txt", content: "more\n" }, LEAD[2]!];
  const { h, server, task, idle, head } = await planned(t, true, { leadTurns });
  const starts = (): string[] => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => starts().length === 2, 30);
  mention(h, 2, "/abox stop", { seed: false });
  await runUntil(h, () => task().state === "cancelled" && idle(), 60);
  assert.equal(task().kept?.length, 1);
  mention(h, 2, "/abox retry read the file as UTF-8", { seed: false });
  await runUntil(h, () => idle() && ["review", "blocked"].includes(task().state), 60);
  assert.equal(task().state, "review");
  const retried = starts()[2]!;
  assert.match(retried, new RegExp(`^You are building one phase of a plan[\\s\\S]*Phase 1, \`${PHASE1}\``));
  assert.match(retried, /This run continues a stopped run's work\.[\s\S]*## A new direction\n\n[\s\S]*read the file as UTF-8/);
  assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => [phase.done, phase.total]), [[2, 2], [1, 1]]);
  assert.equal(git(h, "show", `${head}:${PHASE1}`), TICKED1, "the stopped run's ticks are delivered");
  assert.equal(git(h, "show", `${head}:more.txt`), "more\n");
});

test("PH8: a plan stopped while it waited: a bare retry waits for approval again with no run; a retry's words revise it", async (t) => {
  const more = "# The tests\n\n- [ ] test it\n- [ ] test an empty file\n";
  const { h, server, task, idle } = await planned(t, true, { leadTurns: [LEAD[0]!, { file: PHASE2, content: more }] });
  const starts = (): string[] => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));
  mention(h, 2, "/abox stop", { seed: false });
  await runUntil(h, () => task().state === "cancelled", 20);
  assert.match(issueComments(h), /`\/abox retry` runs it again, `\/abox` starts a correction of it\./, "the draft is open");
  mention(h, 2, "/abox retry", { seed: false });
  await runUntil(h, () => task().state === "waiting", 20);
  assert.deepEqual([task().on, task().plan.stage, idle(), starts().length], ["approval", "approval", true, 1], "no run");
  assert.match(issueComments(h), /The plan waits for approval again\. Reply to change it, or `\/abox go` to approve it\./);
  mention(h, 2, "/abox stop", { seed: false });
  await runUntil(h, () => task().state === "cancelled", 20);
  mention(h, 2, "/abox retry test an empty file too", { seed: false });
  await runUntil(h, () => idle() && task().state === "waiting", 60);
  assert.equal(starts().length, 2);
  assert.match(starts()[1]!, /## A new direction\n\n[\s\S]*test an empty file too/);
  assert.equal(task().plan.phases[1].total, 2, "the plan was revised");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "correction_started"), false, "never a correction");
});

test("PH9: a plan revision stopped and retried plans again on its kept work, never as a correction", async (t) => {
  const more = "# The tests\n\n- [ ] test it\n- [ ] test an empty file\n";
  const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { file: PHASE2, content: more, polls: 30 }, { file: PHASE1, content: "# The loader\n\n- [ ] read the file\n" }];
  const { h, server, task, idle, head } = await planned(t, true, { leadTurns });
  const starts = (): string[] => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 2, "/abox test an empty file too", { seed: false });
  await runUntil(h, () => starts().length === 2, 30);
  mention(h, 2, "/abox stop", { seed: false });
  await runUntil(h, () => task().state === "cancelled" && idle(), 60);
  assert.deepEqual([task().plan.stage, task().kept?.length], ["planning", 1]);
  mention(h, 2, "/abox retry make phase 1 one item", { seed: false });
  await runUntil(h, () => idle() && ["waiting", "blocked", "review"].includes(task().state), 60);
  assert.deepEqual([task().state, task().on, task().plan.stage], ["waiting", "approval", "approval"]);
  assert.match(starts()[2]!, /## A new direction\n\n[\s\S]*make phase 1 one item[\s\S]*This run continues a stopped run's work\./);
  assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => phase.total), [1, 2], "the stopped revision's work and the retry's");
  assert.equal(git(h, "show", `${head}:${PHASE2}`), more);
  assert.equal(ledgerEvents(h).some((event) => event.stage === "correction_started"), false);
});

test("PH10: a first plan stopped while it was written, then retried, is approved and built", async (t) => {
  const leadTurns: FakeLeadTurn[] = [{ ...LEAD[0]!, polls: 30 }, { file: `${DIR}/notes.md`, content: "notes\n" }, LEAD[1]!, LEAD[2]!];
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns });
  cleanup(t, h, server);
  addIssue(h, 2, "Add a settings loader");
  connect(h, server);
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#2"] ?? {};
  const idle = (): boolean => (currentStatus(h).runs ?? []).length === 0 && currentState(h).active === null;
  mention(h, 2, "/abox plan add a settings loader");
  await runUntil(h, () => startsOf(server).length === 1, 30);
  mention(h, 2, "/abox stop", { seed: false });
  await runUntil(h, () => task().state === "cancelled" && idle(), 60);
  assert.equal(task().kept?.length, 1);
  mention(h, 2, "/abox retry", { seed: false });
  await runUntil(h, () => idle() && ["waiting", "blocked"].includes(task().state), 60);
  assert.deepEqual([task().state, task().on, task().kept], ["waiting", "approval", undefined], "the plan is delivered: nothing is kept");
  mention(h, 2, "/abox go", { seed: false });
  await runUntil(h, () => idle() && ["review", "blocked"].includes(task().state), 60);
  assert.equal(task().state, "review");
});

test("PH11: a blocked revision whose retry fails once to start stays blocked, its label too, and the retry goes on", async (t) => {
  const fail = { fromLead: 1, type: "x", message: "boom" };
  const fake: NonNullable<Parameters<typeof startFakeServer>[1]> = { leadTurns: [LEAD[0]!, {}, { file: PHASE2, content: LONGER }], fail };
  const { h, server, task, idle } = await planned(t, true, fake);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
  mention(h, 2, "/abox test an empty file too", { seed: false });
  await runUntil(h, () => idle() && task().state === "blocked", 60);
  fail.fromLead = 99;
  server.failNextCreate = true;
  mention(h, 2, "/abox retry do it", { seed: false });
  await runUntil(h, () => idle() && ["waiting", "idle"].includes(task().state), 60);
  assert.equal(server.failNextCreate, false, "the first start failed");
  assert.deepEqual([task().state, task().on, task().plan.stage], ["waiting", "approval", "approval"]);
  assert.equal(task().plan.phases[1].total, 2, "the plan was revised");
});

for (const cut of ["before its session", "before its first prompt"] as const) {
  test(`PH12: agentd restarted while a revision's retry starts, ${cut}: the plan is revised on its kept work`, async (t) => {
    const leadTurns: FakeLeadTurn[] = [LEAD[0]!, { file: PHASE2, content: LONGER, polls: 30 }, { file: PHASE1, content: "# The loader\n\n- [ ] read the file\n", polls: 30 }, { file: PHASE1, content: "# The loader\n\n- [ ] read the file\n" }];
    const { h, server, task, idle } = await planned(t, true, { leadTurns });
    h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
    h.opencode.interpret = ['{"messages":[{"i":0,"intent":"steer"}]}'];
    mention(h, 2, "/abox test an empty file too", { seed: false });
    await runUntil(h, () => startsOf(server).length === 2, 30);
    mention(h, 2, "/abox stop", { seed: false });
    await runUntil(h, () => task().state === "cancelled" && idle(), 60);
    const { mentions } = currentState(h);
    const { kept } = task();
    mention(h, 2, "/abox retry make phase 1 one item", { seed: false });
    await runUntil(h, () => startsOf(server).length === 3, 30);
    // the state as the start had saved it at the cut
    const state = currentState(h);
    const run = state.runs![0] as unknown as Record<string, any>;
    if (cut === "before its session") {
      Object.assign(run, { phase: "correcting", session_id: "pending", prompt_queued: false, verdict: null });
      delete run.rotation;
      state.mentions = mentions;
    } else {
      run.prompt_queued = false;
      // the prompt never reached the harness: its session has no turn
      const session = server.sessions.get(run.session_id)!;
      session.turn = null;
      for (const at of ["busy", "idle"]) delete session.time[at];
    }
    state.threads["github:o/r#2"]!.kept = kept;
    writeJson(join(h.state, "state.json"), state);
    await runUntil(h, () => idle() && ["waiting", "blocked", "idle"].includes(task().state), 60);
    assert.deepEqual([task().state, task().on, task().plan.stage], ["waiting", "approval", "approval"]);
    // the fake writes a turn's file at a session's first prompt only: prompted again, its tree holds the kept work alone
    assert.deepEqual(task().plan.phases.map((phase: Record<string, number>) => phase.total), [cut === "before its session" ? 1 : 2, 2]);
    const asked = String(server.prompts.at(-1)!.text);
    assert.match(asked, /^You are planning[\s\S]*make phase 1 one item[\s\S]*This run continues a stopped run's work\./, "prompted again");
    assert.equal(ledgerEvents(h).some((event) => event.stage === "build_resumed"), cut !== "before its session");
  });
}
