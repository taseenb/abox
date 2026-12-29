/**
 * e2e family admin: `abox stop RUN` and `abox retry RUN`. Their ops call agentd's control socket (root's on a box,
 * `abox-control.socket`); here the test calls it at ABOX_CONTROL_SOCKET's path and reads the answers, and the control
 * API's ledger lines.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import type { ChildProcess } from "node:child_process";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { request as httpRequest } from "node:http";
import { join } from "node:path";

import { adminRetryFeedback } from "../src/daemon/control-retry.js";
import { PAUSED_WHY } from "../src/daemon/controlsock.js";
import { QUEUE_REASONS } from "../src/route.js";
import {
  type FakeServer,
  type Harness,
  addIssue,
  cleanup,
  connect,
  currentState,
  shownOn,
  deliverViaMention,
  goldens,
  harness,
  issueComments,
  labelsOf,
  ledgerEvents,
  mention,
  readJson,
  runUntil,
  spawnAgentd,
  startBuilding,
  startFakeServer,
  stopAll,
  waitFor,
  CORRECTION_TURNS,
} from "./e2e-harness.js";

goldens();

const TESTS_OK = 'test -f "$FAKE_GH_DIR/tests-ok"';
const HELD_TEST = 'touch "$FAKE_GH_DIR/held"; while [ ! -f "$FAKE_GH_DIR/release" ]; do sleep 0.05; done; test -f feature.txt';

type Task = { run: string } | { source: string; thread: string };

/** A request on the control socket, as the `task.*` ops send it (root's on a box); its answer, which waits for the loop. */
async function control(h: Harness, verb: "stop" | "retry" | "steer" | "status" | "go" | "pause", task: Task, extra: Record<string, unknown> = {}): Promise<Record<string, any>> {
  const socketPath = join(h.dir, "ctl.sock");
  await waitFor(() => existsSync(socketPath), 20_000);
  return new Promise((resolve, reject) => {
    const req = httpRequest({ socketPath, path: "/control", method: "POST", headers: { "content-type": "application/json" } }, (res) => {
      let data = "";
      res.setEncoding("utf8");
      res.on("data", (chunk: string) => (data += chunk));
      res.on("end", () => resolve({ status: res.statusCode, ...(JSON.parse(data) as Record<string, any>) }));
    });
    req.on("error", reject);
    req.end(JSON.stringify({ verb, task, via: "cli", ...extra }));
  });
}

/** The control API's ledger lines from the box (the CLI's). */
function answers(h: Harness, verb: string): Array<Record<string, any>> {
  return ledgerEvents(h).filter((event) => event.stage === "control" && event.via === "cli" && event.verb === verb);
}

function runOf(h: Harness, issue: number, repo = "o/r"): Record<string, any> | undefined {
  return ((currentState(h).runs ?? []) as Array<Record<string, any>>).find((run) => run.thread === `${repo}#${issue}`);
}

function lastRunOf(h: Harness, issue: number): string {
  const started = ledgerEvents(h).filter((event) => event.stage === "run_started" && event.thread === `o/r#${issue}`);
  const id = started.at(-1)?.run_id;
  assert.ok(typeof id === "string", `no run of #${issue} started`);
  return id;
}

async function rig(
  t: { after: (fn: () => void | Promise<void>) => void },
  options: { test?: string[]; leadPolls?: number; leadTurns?: typeof CORRECTION_TURNS } = {},
): Promise<{ h: Harness; server: FakeServer; procs: ChildProcess[] }> {
  const h = harness(options.test ? { test: options.test } : {});
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: options.leadPolls ?? 2, ...(options.leadTurns ? { leadTurns: options.leadTurns } : {}) },
  );
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  cleanup(t, h, server);
  connect(h, server);
  return { h, server, procs };
}

function daemon(h: Harness, procs: ChildProcess[]): ChildProcess {
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout?.resume();
  child.stderr?.resume();
  procs.push(child);
  return child;
}

async function blocked(h: Harness): Promise<string> {
  mention(h, 1, "/abox");
  await runUntil(h, () => labelsOf(h, 1).has("agent:blocked") && runOf(h, 1) === undefined, 14);
  assert.match(issueComments(h), /tests failed/);
  return lastRunOf(h, 1);
}

test("A1: abox stop ends a building run as stopped by the admin; a later stop is refused", async (t) => {
  const { h, server, procs } = await rig(t, { leadPolls: 100_000 });
  mention(h, 1, "/abox");
  await startBuilding(h);
  const run = runOf(h, 1)?.run_id as string;
  daemon(h, procs);
  // measured at the stop: triage's $0.001 and the lead's
  await waitFor(() => (runOf(h, 1)?.cost_usd ?? 0) >= 0.002, 20_000);

  const answer = await control(h, "stop", { run });
  assert.equal(answer.status, 200);
  assert.deepEqual([answer.answer, answer.why], ["accepted", "The run was stopped."]);
  await waitFor(() => /Stopped by an admin\./.test(shownOn(h)), 10_000);
  assert.equal(runOf(h, 1), undefined);
  // a stop cancels the task: no label, the stop's reply says an admin stopped it
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  assert.equal(currentState(h).threads["github:o/r#1"]?.state, "cancelled");
  assert.equal([...server.sessions.values()].find((session) => session.agent === "lead")?.outcome, "interrupted");
  const lines = ledgerEvents(h).filter((event) => event.run_id === run);
  assert.deepEqual(lines.slice(-2).map((event) => [event.stage, event.answer]), [["cancelled", undefined], ["control", "accepted"]]);
  assert.equal(lines.at(-2)?.reason, "stopped by the admin on the box");
  assert.equal(Number(lines.at(-2)?.cost_total_usd).toFixed(4), "0.0020");
  // the task's record keeps the run and its cost
  assert.deepEqual(currentState(h).threads["github:o/r#1"]?.runs?.slice(-1), [run]);

  const late = await control(h, "stop", { run });
  assert.deepEqual([late.answer, late.why], ["refused", "Nothing is running or waiting for this task."]);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "cancelled").length, 1);
  // a bad request is refused by the server: nothing reaches the loop
  const bad = await control(h, "stop", { run }, { incoming: {} });
  assert.deepEqual([bad.status, bad.error], [400, "Unknown fields: incoming."]);
  assert.equal(answers(h, "stop").length, 2);
});

test("A2: abox stop while paused stops the run; a retry is refused until the resume", async (t) => {
  const { h, server, procs } = await rig(t, { leadPolls: 100_000 });
  mention(h, 1, "/abox");
  daemon(h, procs);
  // the lead session measured once (triage's $0.001 and the lead's): the pause cannot land before that tick's poll
  await waitFor(() => runOf(h, 1)?.phase === "building" && (runOf(h, 1)?.cost_usd ?? 0) >= 0.002, 20_000);
  const run = runOf(h, 1)?.run_id as string;
  writeFileSync(join(h.dir, "STANDBY"), "");
  await waitFor(() => readJson<Record<string, any>>(join(h.state, "status.json"), {}).state === "paused", 10_000);

  assert.equal((await control(h, "stop", { run })).answer, "accepted");
  assert.equal(runOf(h, 1), undefined);
  await waitFor(() => /Stopped by an admin\./.test(shownOn(h)), 10_000);
  assert.equal([...server.sessions.values()].find((session) => session.agent === "lead")?.outcome, "interrupted");
  const retry = await control(h, "retry", { run });
  assert.deepEqual([retry.answer, retry.why], ["refused", PAUSED_WHY]);
  assert.equal(runOf(h, 1), undefined);
});

test("A2b: abox stop on a box agentd started paused stops the run; the box stays paused and starts nothing", async (t) => {
  const { h, server, procs } = await rig(t, { leadPolls: 100_000 });
  mention(h, 1, "/abox");
  await startBuilding(h);
  const run = runOf(h, 1)?.run_id as string;
  writeFileSync(join(h.dir, "STANDBY"), "");
  const status = (): Record<string, any> => readJson<Record<string, any>>(join(h.state, "status.json"), {});
  daemon(h, procs);
  // waiting, paused, to start (its status has no poll yet; its model check may already name the server)
  await waitFor(() => status().state === "paused" && status().last_poll_at === undefined, 10_000);
  const prompts = server.prompts.length;
  // refused at once, before the daemon starts
  assert.deepEqual([(await control(h, "retry", { run })).why], [PAUSED_WHY]);

  assert.equal((await control(h, "stop", { run })).answer, "accepted");
  assert.equal(runOf(h, 1), undefined);
  await waitFor(() => /Stopped by an admin\./.test(shownOn(h)), 10_000);
  assert.equal([...server.sessions.values()].find((session) => session.agent === "lead")?.outcome, "interrupted");
  await waitFor(() => status().state === "paused" && typeof status().last_poll_at === "string" && status().server?.version === "2.4.1", 10_000);
  assert.equal(server.prompts.length, prompts);
  const stopped = ledgerEvents(h).find((event) => event.run_id === run && event.stage === "cancelled");
  assert.equal(Number(stopped?.cost_total_usd).toFixed(4), "0.0020", "the lead measured at the stop");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "run_started" && event.run_id !== run), false);
});

test("A3: abox stop of a run in its step on a one-slot box ends it at the step's boundary, with no push", async (t) => {
  const { h, procs } = await rig(t, { test: [HELD_TEST] });
  mention(h, 1, "/abox");
  daemon(h, procs);
  await waitFor(() => existsSync(join(h.dir, "held")), 30_000);
  const run = runOf(h, 1)?.run_id as string;
  assert.equal((await control(h, "stop", { run })).answer, "accepted");
  // the stop's reply is posted once the run has ended (it says what was kept)
  await waitFor(() => runOf(h, 1) === undefined && /Stopped by an admin\./.test(shownOn(h)), 30_000);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "cancelled")?.reason, "stopped by the admin on the box");
  assert.equal(ledgerEvents(h).some((event) => event.stage === "run_finished" || event.stage === "pushed"), false);
});

test("A4: abox retry of a blocked run without a pull request starts a new triage and removes agent:blocked", async (t) => {
  const { h, server, procs } = await rig(t, { test: [TESTS_OK] });
  const run = await blocked(h);
  writeFileSync(join(h.dir, "tests-ok"), "");
  daemon(h, procs);

  const answer = await control(h, "retry", { run });
  assert.equal(answer.answer, "accepted");
  const next = lastRunOf(h, 1);
  assert.notEqual(next, run);
  assert.equal(answer.task.run_id, next);
  assert.equal(answer.change, undefined);
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  const start = ledgerEvents(h).find((event) => event.stage === "run_started" && event.run_id === next);
  assert.deepEqual(start?.trigger, { kind: "admin", via: "cli", author: "" });
  await waitFor(() => runOf(h, 1) === undefined, 30_000);
  // the golden holds status.json: read it once the live daemon has written the run's end, never mid-build (racy under load)
  await waitFor(() => readJson<Record<string, any>>(join(h.state, "status.json"), {}).state === "idle", 20_000);
  const triage = server.prompts.filter((prompt) => prompt.agent === "triage").at(-1);
  assert.match(String(triage?.text), /the admin retried this blocked run from the box/);
  assert.equal(labelsOf(h, 1).has("agent:review"), true);
  assert.doesNotMatch(issueComments(h), /> @:/, "no quote of an empty author");
});

test("A5: abox retry with abox's pull request open starts a correction of it", async (t) => {
  const { h, server, procs } = await rig(t, { leadPolls: 2, leadTurns: CORRECTION_TURNS });
  await deliverViaMention(h);
  mention(h, 1, "/abox also append a corrected line");
  await runUntil(h, () => runOf(h, 1)?.phase === "correcting", 4);
  const stopped = runOf(h, 1)?.run_id as string;
  daemon(h, procs);
  assert.equal((await control(h, "stop", { run: stopped })).answer, "accepted");
  await waitFor(() => currentState(h).threads["github:o/r#1"]?.state === "cancelled", 10_000);
  // a stopped correction shows no label: with `agent:review` left, `/abox retry` was refused as in review
  await waitFor(() => !labelsOf(h, 1).has("agent:review"), 10_000);

  const answer = await control(h, "retry", { run: stopped });
  assert.equal(answer.answer, "accepted");
  assert.equal(answer.change, "o/r#101");
  assert.equal(runOf(h, 1)?.run_id, answer.task.run_id);
  assert.equal(runOf(h, 1)?.correction, true);
  assert.equal(labelsOf(h, 1).has("agent:blocked"), false);
  await waitFor(() => server.prompts.some((prompt) => /the admin, on the box, at /.test(String(prompt.text))), 20_000);
  const prompt = String(server.prompts.find((entry) => /the admin, on the box, at /.test(String(entry.text)))?.text);
  assert.ok(prompt.includes(JSON.stringify(adminRetryFeedback({ thread: "issue", threads: "issues", change: "pull request", changes: "pull requests", short: "PR" }))), prompt);
});

test("A7: abox retry not admitted is queued, and starts once its repository has room", async (t) => {
  const { h, procs } = await rig(t, { leadPolls: 100_000 });
  addIssue(h, 2, "Another feature");
  daemon(h, procs);
  mention(h, 1, "/abox");
  // stopped once its lead session is priced (triage's and the lead's), never between the two
  const leadPriced = (n: number) => (): boolean => runOf(h, n)?.phase === "building" && Number(runOf(h, n)?.cost_usd ?? 0) > 0.0015;
  await waitFor(leadPriced(1), 20_000);
  const run = runOf(h, 1)?.run_id as string;
  assert.equal((await control(h, "stop", { run })).answer, "accepted");

  mention(h, 2, "/abox");
  await waitFor(leadPriced(2), 20_000);
  const queued = await control(h, "retry", { run });
  assert.deepEqual([queued.answer, queued.why], ["queued", QUEUE_REASONS.repo]);
  assert.equal(runOf(h, 1), undefined);
  // a queued answer writes no line: the request's one line is its final answer
  assert.deepEqual(answers(h, "retry"), []);

  assert.equal((await control(h, "stop", { run: runOf(h, 2)?.run_id as string })).answer, "accepted");
  await waitFor(() => answers(h, "retry").length > 0, 20_000);
  assert.deepEqual(answers(h, "retry").map((event) => event.answer), ["accepted"]);
  assert.equal(runOf(h, 1)?.run_id, answers(h, "retry")[0]?.run_id);
  // the recording ends at a point the run holds: its lead priced, building
  await waitFor(leadPriced(1), 20_000);
});

test("A9: abox go pushes a held security-sensitive change; a pause and options are refused; the draft names an admin", async (t) => {
  const { h, server, procs } = await rig(t, { test: ["true"], leadTurns: [{ file: "CODEOWNERS", content: "* @o/team\n" }] });
  mention(h, 1, "/abox");
  const record = (): Record<string, any> | undefined => currentState(h).threads?.["github:o/r#1"];
  await runUntil(h, () => record()?.on === "push" && runOf(h, 1) === undefined, 20);
  daemon(h, procs);
  const task = { source: "github", thread: "o/r#1" };
  const paused = await control(h, "pause", task);
  assert.equal(paused.answer, "refused");
  assert.match(paused.why, /Its change waits for your approval\. `\/abox go` pushes it/);
  const optioned = await control(h, "go", task, { options: { budget: 5 } });
  assert.equal(optioned.answer, "refused", JSON.stringify(optioned));
  // the box's approval names the change that its person read
  const unnamed = await control(h, "go", task);
  assert.equal(unnamed.answer, "refused");
  const change = /--change ([0-9a-f]{10})`/.exec(unnamed.why)?.[1];
  assert.ok(change, unnamed.why);
  const other = await control(h, "go", task, { options: { change: "0".repeat(10) } });
  assert.deepEqual([other.answer, /not the one you read/.test(other.why)], ["refused", true], JSON.stringify(other));
  const answer = await control(h, "go", task, { options: { change } });
  assert.deepEqual([answer.answer, answer.why], ["accepted", "abox is pushing the approved change."], JSON.stringify(answer));
  // the golden holds the status file: written once more after the run ended
  await waitFor(() => record()?.state === "review" && readJson<Record<string, any>>(join(h.state, "status.json"), {}).last_outcome?.outcome === "delivered", 20_000);
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /an admin approved the push\. Review them first:\n\n- `CODEOWNERS`/);
  assert.equal([...server.sessions.values()].filter((session) => session.agent === "lead").length, 1);
  assert.equal(ledgerEvents(h).find((event) => event.approves !== undefined)?.trigger?.kind, "admin");
});
