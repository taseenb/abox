/**
 * Session rotation end to end: agentd over the fake OpenCode server, whose adapter is scripted
 * (`e2e-handoff.ts`) to report each lead session of the build past its point with a handoff, twice. The build rotates
 * twice: the third session's first prompt holds the second handoff, the task counts three sessions, two handoffs are
 * stored (masked, 0600), and the run delivers. ROT2: `/abox pause` during a build asks the lead to hand off; at its
 * idle the run ends paused with its work kept and no change; `/abox resume add a test` continues from the kept branch,
 * and the new session's first prompt holds the direction above the handoff. ROT3: a correction paused, then
 * resumed, resumes as a correction of its change and delivers to it: one change, the kept work in the correction's push.
 * ROT4: a build over its budget (a fake cost) hands off and the task waits on its budget, with a comment;
 * `/abox resume` with no budget is refused; `/abox resume budget=+10` continues it with the spend kept, and it delivers.
 * ROT5, ROT6: a resumed run paused again (or stopped) before it changes a file keeps the first session's
 * work: the next resume (or retry) continues it, and it is delivered.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

import type { Handoff } from "../../contracts/agent-harness@1/types.js";
import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, deliverInitialBuild, git, pullComments, issueComments, setLimits, type Harness, addIssue } from "./e2e-harness.js";

goldens();

const prs = (h: Harness): unknown[] => readJson<unknown[]>(join(h.dir, "prs.json"), []);

const handoffOf = (n: number): Handoff => ({ goal: "Create the feature files.", done: [`part ${n}`], next: [`part ${n + 1}`], findings: [`finding of session ${n}`] });

test("ROT1: a build hands off twice: the third session starts from the second handoff, and the run delivers", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt" }, { file: "part2.txt" }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  // the lead sessions created with a point, in order: the first two hand off past it, the third finishes
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  h.opencode.context = (session, held) => {
    const at = leads().indexOf(session.id);
    return held.point === undefined ? null : { tokens: at >= 0 && at < 2 ? held.point + 1 : 1_000, window: null };
  };
  h.opencode.handoff = (session) => {
    const at = leads().indexOf(session.id);
    return at >= 0 && at < 2 && session.state !== "busy" ? handoffOf(at + 1) : null;
  };
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 30);

  const rotated = ledgerEvents(h).filter((event) => event.stage === "rotated");
  assert.deepEqual(rotated.map((event) => event.number), [2, 3]);
  assert.equal(leads().length, 3, "three lead sessions, each with its point");
  const third = server.prompts.find((prompt) => prompt.sessionID === leads()[2] && prompt.kind === "start");
  const text = String(third?.text ?? "");
  assert.match(text, /^\[abox · task \S+ · session 3 of 50\] A fresh session continuing from a handoff\./);
  assert.match(text, /- part 2\n/);
  assert.match(text, /finding of session 2/);
  assert.doesNotMatch(text, /finding of session 1/);
  const record = Object.values(currentState(h).threads as Record<string, { sessions?: number; handoff?: number }>)[0];
  assert.equal(record?.sessions, 3);
  assert.equal(record?.handoff, 2);
  const stored = join(h.state, "handoffs");
  const [folder] = readdirSync(stored);
  const file = join(stored, folder!, "2.json");
  assert.equal(statSync(file).mode & 0o777, 0o600);
  assert.match(readFileSync(file, "utf8"), /finding of session 2/);
  assert.equal(prs(h).length, 1, "delivered");
});

test("ROT2: a pause during a build hands off and keeps the work; a resume continues it with a direction", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt", polls: 30 }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  // the lead hands off only when the core asks it to (the pause), once its turn ended
  h.opencode.handoff = (session, held) => (held.ask === "pause" && session.state !== "busy" ? handoffOf(1) : null);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => leads().length === 1, 30);
  mention(h, 1, "/abox pause");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "paused", 60);

  assert.equal(h.opencode.handoffs?.get(leads()[0]!)?.ask, "pause");
  assert.equal(currentState(h).active, null, "the slot is released");
  assert.equal(prs(h).length, 0, "nothing pushed");
  assert.deepEqual([task().paused?.by, task().paused?.reason], ["alice", "person"]);
  assert.ok(Array.isArray(task().kept) && task().kept.length === 1, "the work is kept");
  assert.equal(ledgerEvents(h).find((event) => event.stage === "paused")?.reason, "person");

  mention(h, 1, "/abox resume add a test");
  let kept = false;
  await runUntil(h, () => {
    const second = [...server.sessions.values()].find((session) => session.id === leads()[1]);
    if (second && existsSync(join(String(second.directory), "part1.txt"))) kept = true;
    return currentState(h).active === null && prs(h).length > 0;
  }, 60);
  assert.ok(kept, "the kept file is in the resumed run's tree");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the resume ran no triage");
  const first = String(server.prompts.find((prompt) => prompt.sessionID === leads()[1] && prompt.kind === "start")?.text ?? "");
  assert.match(first, /^\[abox · task \S+ · session 2 of 50\]/);
  assert.match(first, /A new direction from @alice\. It replaces the handoff's next steps where they differ:\n\nadd a test/);
  assert.ok(first.indexOf("add a test") < first.indexOf("finding of session 1"), "the direction above the handoff");
  assert.equal(prs(h).length, 1, "delivered");
});

test("ROT3: a correction paused, then resumed, resumes as a correction and delivers to the same change", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt", content: "implemented\n" }, { file: "fix1.txt", polls: 30 }, { file: "feature.txt", content: "implemented\ncorrected\n", finalText: "Corrected feature.txt." }] },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  h.opencode.handoff = (session, held) => (held.ask === "pause" && session.state !== "busy" ? handoffOf(1) : null);
  connect(h, server);
  await deliverInitialBuild(h);
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => leads().length === 2, 30);
  mention(h, 101, "/abox pause");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "paused", 60);
  assert.ok(Array.isArray(task().kept) && task().kept.length === 1, "the correction's work is kept");

  mention(h, 101, "/abox resume keep the line short");
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 60);
  const all = prs(h) as Array<{ headRefName: string }>;
  assert.equal(all.length, 1, "one change");
  const branch = all[0]!.headRefName;
  assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:fix1.txt`], h.origin), "the kept work is in the correction's push");
  assert.equal(git(["show", `${branch}:feature.txt`], h.origin), "implemented\ncorrected\n");
  const resumed = ledgerEvents(h).filter((event) => event.stage === "correction_started");
  assert.deepEqual(resumed.map((event) => event.resumed === true), [false, true]);
  const first = String(server.prompts.find((prompt) => prompt.sessionID === leads()[2] && prompt.kind === "start")?.text ?? "");
  assert.match(first, /^\[abox · task \S+ · session 3 of 50\]/);
  assert.match(first, /A new direction from @alice\. It replaces the handoff's next steps where they differ:\n\nkeep the line short/);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "run_finished").at(-1)?.verdict, "corrected");
  assert.equal(task().kept, undefined, "the correction's delivery pushed the kept work: no resume from it");
});

test("ROT4: a build over its budget hands off and waits on budget; a resume with budget=+10 continues it and delivers", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 0.5 });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt", polls: 12 }, { file: "feature.txt" }], cost: { perPoll: { lead: 0.1 } } },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  // the lead hands off only when the core asks it to (the budget), once its turn ended
  h.opencode.handoff = (session, held) => (held.ask === "budget" && session.state !== "busy" ? handoffOf(1) : null);
  connect(h, server);
  mention(h, 1, "/abox");
  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && currentState(h).active === null, 60);

  assert.equal(h.opencode.handoffs?.get(leads()[0]!)?.ask, "budget");
  assert.equal(task().on, "budget");
  assert.equal(task().budget?.hit, "run");
  assert.equal(task().budget?.limit_usd, 0.5);
  const spent = Number(task().budget?.spent_usd);
  assert.ok(spent > 0.5, `spent ${spent}`);
  assert.equal(prs(h).length, 0, "nothing pushed");
  assert.ok(Array.isArray(task().kept) && task().kept.length === 1, "the work is kept");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false, "a build's hit does not block");
  await runUntil(h, () => /This task reached its budget of \$0\.50/.test(issueComments(h)), 10);
  assert.match(issueComments(h), /Reply `\/abox resume budget=\+10` to continue with \$10 more\./);

  mention(h, 1, "/abox resume");
  await runUntil(h, () => /Add budget to continue/.test(issueComments(h)), 10);
  assert.equal(task().state, "waiting");

  mention(h, 1, "/abox resume budget=+10");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 60);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the resume ran no triage");
  assert.equal(task().budget?.limit_usd, 10.5, "the limit raised");
  assert.ok(Number(task().budget?.spent_usd) >= spent, "the spend kept");
  assert.equal(prs(h).length, 1, "delivered");
  // the delivery quotes the resume's words without its options: here none are left, so it quotes nothing
  await runUntil(h, () => /Draft PR \[/.test(issueComments(h)), 10);
  assert.doesNotMatch(issueComments(h), /> @alice: budget=/);
});

// the resumed session paused or stopped before it changes a file: the tree is clean, the branch still holds
// the first session's kept commit, and the task keeps naming it, so the next resume or retry continues from it
const task = (h: Harness): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};

async function pausedThenResumed(h: Harness, server: Awaited<ReturnType<typeof startFakeServer>>, leads: () => string[]): Promise<void> {
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => leads().length === 1, 30);
  mention(h, 1, "/abox pause");
  await runUntil(h, () => task(h).state === "paused", 60);
  mention(h, 1, "/abox resume");
  await runUntil(h, () => leads().length === 2 && task(h).state === "working", 30);
}

test("ROT5: a second pause on a clean tree keeps the earlier work; the next resume delivers it", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt", polls: 30 }, { file: null, polls: 30 }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  h.opencode.handoff = (session, held) => (held.ask === "pause" && session.state !== "busy" ? handoffOf(leads().indexOf(session.id) + 1) : null);
  await pausedThenResumed(h, server, leads);
  mention(h, 1, "/abox pause");
  await runUntil(h, () => task(h).state === "paused" && currentState(h).active === null, 60);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "paused").length, 2);
  assert.ok(Array.isArray(task(h).kept) && task(h).kept.length === 1, "the first keep is still named");

  mention(h, 1, "/abox resume");
  let kept = false;
  await runUntil(h, () => {
    const third = [...server.sessions.values()].find((session) => session.id === leads()[2]);
    if (third && existsSync(join(String(third.directory), "part1.txt"))) kept = true;
    return currentState(h).active === null && prs(h).length > 0;
  }, 60);
  assert.ok(kept, "the first session's file is in the third session's tree");
  const branch = (prs(h) as Array<{ headRefName: string }>)[0]!.headRefName;
  assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:part1.txt`], h.origin), "the first session's work is delivered");
  assert.equal(task(h).kept, undefined, "a delivery forgets the kept work");
});

test("ROT6: a resumed run stopped on a clean tree keeps the earlier work; a retry delivers it", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt", polls: 30 }, { file: null, polls: 30 }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  const leads = (): string[] => [...(h.opencode.handoffs?.entries() ?? [])].filter(([, held]) => held.point !== undefined).map(([id]) => id);
  h.opencode.handoff = (session, held) => (held.ask === "pause" && session.state !== "busy" ? handoffOf(1) : null);
  await pausedThenResumed(h, server, leads);
  mention(h, 1, "/abox stop");
  await runUntil(h, () => task(h).state === "cancelled" && currentState(h).active === null, 60);
  assert.ok(Array.isArray(task(h).kept) && task(h).kept.length === 1, "the first keep is still named");

  mention(h, 1, "/abox retry");
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 60);
  const branch = (prs(h) as Array<{ headRefName: string }>)[0]!.headRefName;
  assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:part1.txt`], h.origin), "the first session's work is delivered");
});

/** abox's draft delivered, then a correction whose lead wrote part2.txt, stopped: the task cancelled, its work kept. */
async function stoppedCorrection(t: Parameters<typeof cleanup>[0]) {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "feature.txt" }, { file: "part2.txt", polls: 30 }, { file: "part3.txt" }] },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);
  const branch = (prs(h) as Array<{ headRefName: string }>)[0]!.headRefName;
  const corrections = (): string[] => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text)).slice(1);
  mention(h, 1, "/abox add the second part");
  await runUntil(h, () => corrections().length === 1, 30);
  mention(h, 1, "/abox stop");
  await runUntil(h, () => task(h).state === "cancelled" && currentState(h).active === null, 60);
  assert.equal(task(h).kept?.length, 1, "the correction's work is kept");
  return { h, branch, corrections };
}

test("ROT7: a retry of a stopped correction continues its kept work, and delivers it on the open draft", async (t) => {
  const { h, branch, corrections } = await stoppedCorrection(t);
  mention(h, 1, "/abox retry");
  await runUntil(h, () => corrections().length === 2 && currentState(h).active === null && task(h).state === "review", 60);
  assert.match(corrections()[1]!, /This run continues a stopped run's work\./);
  assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:part2.txt`], h.origin), "the stopped correction's work is delivered");
  assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:part3.txt`], h.origin));
  assert.equal(prs(h).length, 1, "no second draft");
  assert.equal(task(h).kept, undefined);
});

test("ROT8: kept work under commits pushed since blocks the retry at once; a stop and a new start work from the branch as it is", async (t) => {
  const { h, branch, corrections } = await stoppedCorrection(t);
  // a person's push to the draft's branch between the stop and the retry
  const tree = git(["rev-parse", `${branch}^{tree}`], h.origin).trim();
  const who = { GIT_AUTHOR_NAME: "p", GIT_AUTHOR_EMAIL: "p@example.com", GIT_COMMITTER_NAME: "p", GIT_COMMITTER_EMAIL: "p@example.com" };
  const pushed = git(["commit-tree", tree, "-p", branch, "-m", "a person's commit"], h.origin, who).trim();
  git(["update-ref", `refs/heads/${branch}`, pushed], h.origin);

  mention(h, 1, "/abox retry");
  await runUntil(h, () => task(h).state === "blocked" && currentState(h).active === null, 20);
  assert.equal(corrections().length, 1, "no session was started");
  assert.match(issueComments(h), /the kept work cannot continue: \S+ has new commits in o\/r since the run stopped\. Stop the task, then start it again/);

  mention(h, 1, "/abox stop");
  await runUntil(h, () => task(h).state === "cancelled", 20);
  mention(h, 1, "/abox add the third part");
  await runUntil(h, () => corrections().length === 2 && currentState(h).active === null && task(h).state === "review", 60);
  assert.doesNotMatch(corrections()[1]!, /continues a stopped run's work/);
  assert.equal(git(["merge-base", pushed, branch], h.origin).trim(), pushed, "on top of the person's commit");
  assert.throws(() => git(["cat-file", "-e", `${branch}:part2.txt`], h.origin), "the forgotten work is not in it");
});

test("ROT9: a retry of a stopped task queued behind another continues the kept work at its turn", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: "part1.txt", polls: 30 }, { file: "feature.txt", polls: 6 }, { file: "feature.txt" }] },
  );
  cleanup(t, h, server);
  addIssue(h, 2, "Another task");
  connect(h, server);
  const starts = (): string[] => server.prompts.filter((prompt) => prompt.agent === "lead" && prompt.kind === "start").map((prompt) => String(prompt.text));
  mention(h, 1, "/abox");
  await runUntil(h, () => starts().length === 1, 30);
  mention(h, 1, "/abox stop");
  await runUntil(h, () => task(h).state === "cancelled" && currentState(h).active === null, 60);
  assert.equal(task(h).kept?.length, 1);
  mention(h, 2, "/abox");
  await runUntil(h, () => starts().length === 2, 30);
  mention(h, 1, "/abox retry write the second part");
  await runUntil(h, () => task(h).state === "queued", 20);
  await runUntil(h, () => ["review", "blocked"].includes(task(h).state ?? "") && currentState(h).active === null, 90);
  assert.equal(task(h).state, "review");
  assert.match(starts()[2]!, /This run continues a stopped run's work\./);
  assert.match(starts()[2]!, /write the second part/);
  const branch = (prs(h) as Array<{ headRefName: string }>).at(-1)!.headRefName;
  for (const file of ["part1.txt", "feature.txt"]) assert.doesNotThrow(() => git(["cat-file", "-e", `${branch}:${file}`], h.origin), file);
});
