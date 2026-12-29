import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, readdirSync, readFileSync, statSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, PASSWORD, MODEL_KEY, type FakeLeadTurn, startFakeServer, type Harness, harness, setIssueState, setPullState, mention, pullComments, currentState, currentStatus, ledgerEvents, cleanup, runAgentd, spawnAgentd, waitFor, stopAll, deliverInitialBuild, connect, runUntil, deliveredPrs, addIssue, startBuilding, CORRECTION_TURNS, deliverViaMention, setLimits, CHANGES, APPROVED, limitRun, finishedOrBlocked } from "./e2e-harness.js";

goldens();

function trailDir(h: Harness): string {
  return join(h.state, "trails");
}

function trailFile(h: Harness, runId: string): string {
  return join(trailDir(h), `${runId}.jsonl`);
}

function trailOf(h: Harness, runId: string): Array<Record<string, any>> {
  const file = trailFile(h, runId);
  if (!existsSync(file)) return [];
  return readFileSync(file, "utf8")
    .split("\n")
    .filter(Boolean)
    .map((line) => JSON.parse(line) as Record<string, any>);
}

function runIds(h: Harness): string[] {
  return ledgerEvents(h)
    .filter((event) => event.stage === "run_started")
    .map((event) => String(event.run_id));
}

function assertNoDuplicates(records: Array<Record<string, any>>): void {
  const keys = records.map((record) => `${record.kind}|${record.session}|${record.msg ?? ""}|${record.call ?? ""}`);
  assert.equal(new Set(keys).size, keys.length, `a record was written twice:\n${keys.join("\n")}`);
  assert.deepEqual(
    records.map((record) => record.n),
    records.map((_, i) => i + 1),
    "the sequence numbers are 1..N with no gap",
  );
}

function spawnDaemon(h: Harness, procs: ChildProcess[]): { child: ChildProcess; output: () => string } {
  // Its own process group: `tsx` starts agentd as a child, so a kill that must reach agentd has to reach the group.
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"], detached: true });
  procs.push(child);
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  return { child, output: () => out };
}

test("TR1: a delivered run leaves a masked trail that agrees with the ledger, across separate agentd processes", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 4, reviews: [APPROVED], cost: { children: [{ agent: "builder" }, { agent: "reviewer" }] } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h); // every --once is a new process: the writer recovers from the file each time

  const [runId] = runIds(h);
  assert.ok(runId, "the ledger has a run");
  const file = trailFile(h, runId);
  assert.equal(statSync(trailDir(h)).mode & 0o777, 0o750);
  assert.equal(statSync(file).mode & 0o777, 0o640);
  const records = trailOf(h, runId);
  assertNoDuplicates(records);
  assert.ok(records.every((record) => record.v === 2 && record.run_id === runId && record.repo === "o/r" && record.thread === "o/r#1"));

  const sessionIds = records.filter((record) => record.kind === "session").map((record) => String(record.session));
  assert.deepEqual([...sessionIds].sort(), [...server.sessions.keys()].sort());
  for (const event of ledgerEvents(h)) {
    if (typeof event.session === "string") assert.ok(sessionIds.includes(event.session), `${event.stage}: session ${event.session} has no trail`);
  }
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  const triage = [...server.sessions.values()].find((session) => session.agent === "triage");
  for (const session of [lead, triage]) {
    const idle = records.find((record) => record.kind === "idle" && record.session === session?.id);
    assert.equal(idle?.outcome, "succeeded", `${session?.agent} has its idle record, written before the run was finished`);
  }

  const children = [...server.sessions.values()].filter((session) => session.parentID === lead?.id);
  const calls = records.filter((record) => record.kind === "tool" && record.name === "subagent");
  assert.deepEqual(calls.map((record) => record.child).sort(), children.map((child) => child.id).sort());
  for (const child of children) {
    assert.equal(records.find((record) => record.kind === "session" && record.session === child.id)?.parent, lead?.id);
  }

  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  const spent = records.filter((record) => record.kind === "assistant").reduce((sum, record) => sum + Number(record.cost_usd ?? 0), 0);
  assert.ok(Math.abs(spent - Number(finished?.cost_total_usd)) < 1e-9, `trail ${spent} vs ledger ${finished?.cost_total_usd}`);

  assert.ok(records.some((record) => record.kind === "tool" && record.name === "edit" && /feature\.txt/.test(record.input_preview)));
  const raw = readFileSync(file, "utf8");
  // the fake tool output prints the server password and the model key (agentd holds no GitHub token of its own: one its
  // repo host hands it for a git operation is held from then on, credentials.test.ts)
  for (const secret of [PASSWORD, MODEL_KEY]) {
    assert.ok(secret && secret.length >= 8, "the harness holds the secret");
    assert.ok(!raw.includes(secret), `the trail holds a secret: ${secret}`);
  }
  assert.match(raw, /\[MASKED\]/);
  assert.ok(records.some((record) => record.kind === "synthetic" && record.source === "memory" && !("preview" in record)));
});

test("TR2: a blocked run keeps its trail: the interrupted session is written before the blocked event", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { permission: true });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "blocked"), 8);

  const [runId] = runIds(h);
  assert.ok(runId);
  const records = trailOf(h, runId);
  assertNoDuplicates(records);
  const triage = [...server.sessions.values()].find((session) => session.agent === "triage");
  assert.ok(records.some((record) => record.kind === "session" && record.session === triage?.id));
  assert.equal(records.find((record) => record.kind === "idle" && record.session === triage?.id)?.outcome, "interrupted");
  assert.ok(records.some((record) => record.kind === "assistant" && record.session === triage?.id), "the step the block cut short is there");
});

test("TR3: a correction is its own run with its own trail, and the first run's trail is not touched", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 2, leadTurns: CORRECTION_TURNS },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverViaMention(h);
  const [buildRun] = runIds(h);
  assert.ok(buildRun);
  const buildTrail = readFileSync(trailFile(h, buildRun), "utf8");
  const buildDiff = readFileSync(join(trailDir(h), `${buildRun}.diff`), "utf8");

  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 14);

  const ids = runIds(h);
  assert.equal(ids.length, 2);
  const correctionRun = ids[1] as string;
  assert.notEqual(correctionRun, buildRun);
  assert.equal(readFileSync(trailFile(h, buildRun), "utf8"), buildTrail, "the earlier run's trail did not change");
  assert.equal(readFileSync(join(trailDir(h), `${buildRun}.diff`), "utf8"), buildDiff, "nor its diff");
  assert.deepEqual(readdirSync(trailDir(h)).sort(), [`${buildRun}.jsonl`, `${buildRun}.diff`, `${correctionRun}.jsonl`, `${correctionRun}.diff`].sort());

  const records = trailOf(h, correctionRun);
  assertNoDuplicates(records);
  assert.ok(records.every((record) => record.run_id === correctionRun));
  const lead = [...server.sessions.values()].filter((session) => session.agent === "lead").at(-1);
  const files = records.filter((record) => record.kind === "files" || record.kind === "tree");
  assert.ok(files.length > 0, "what its one short turn changed is there, though no tick came during it");
  assert.deepEqual([...new Set(records.filter((record) => !files.includes(record)).map((record) => record.session))], [lead?.id]);
  assert.equal(records.find((record) => record.kind === "idle")?.outcome, "succeeded");
  assert.ok(records.some((record) => record.kind === "user" && record.chars > 0), "the correction prompt is recorded");
});

test("TR4: at the review limit the trail holds the steer, the children and the interrupted lead", async (t) => {
  const { h, server } = await limitRun(t, [CHANGES("a"), CHANGES("b")], { leadPolls: 80, ticks: 2 });

  await runUntil(h, finishedOrBlocked(h), 24);

  const [runId] = runIds(h);
  assert.ok(runId);
  const records = trailOf(h, runId);
  assertNoDuplicates(records);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.ok(
    records.some((record) => record.kind === "user" && record.session === lead?.id && /Review limit reached/.test(record.preview)),
    "the orchestrator's steer is in the lead's trail",
  );
  assert.equal(records.find((record) => record.kind === "idle" && record.session === lead?.id)?.outcome, "interrupted");
  const children = [...server.sessions.values()].filter((session) => session.parentID === lead?.id);
  assert.equal(children.length, 3);
  for (const child of children) assert.ok(records.some((record) => record.kind === "session" && record.session === child.id));
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished")?.review_limit, "stopped");
});

test("TR5: agentd killed in the middle of a run: the next process carries the trail on without a duplicate or a gap", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 60, cost: { children: [{ agent: "builder" }, { agent: "reviewer" }] } },
  );
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  const first = spawnDaemon(h, procs);
  // killed after build_started: the phase is saved before the prompt, so the phase alone could catch the kill inside
  // the build's start, a different recovery. And after the start comment's post (the golden holds it): on
  // a slower machine the kill could come before that write.
  const writes = join(h.dir, "gh-writes.jsonl");
  const started = (): boolean => existsSync(writes) && readFileSync(writes, "utf8").split("\n").some((line) => {
    let write: { method?: string; path?: string; body?: { body?: unknown } };
    try {
      write = JSON.parse(line) as typeof write;
    } catch {
      return false; // an empty or a partly written line
    }
    return write.method === "POST" && String(write.body?.body ?? "").startsWith("Working on it. ");
  });
  await waitFor(() => {
    const [id] = runIds(h);
    return (
      Boolean(id) &&
      currentState(h).active?.phase === "building" &&
      ledgerEvents(h).some((event) => event.stage === "build_started") &&
      trailOf(h, id as string).some((record) => record.kind === "tool") &&
      started()
    );
  });
  const [runId] = runIds(h);
  const before = trailOf(h, runId as string).length;
  assert.ok(before > 0);
  process.kill(-(first.child.pid as number), "SIGKILL");
  await new Promise<void>((resolve) => first.child.once("exit", () => resolve()));
  await waitFor(() => {
    try {
      process.kill(-(first.child.pid as number), 0);
      return false; // the group still has a member
    } catch {
      return true;
    }
  });

  const second = spawnDaemon(h, procs);
  // Waits on the run itself, not a clock from the spawn: under load the second agentd's start alone can take seconds.
  // It fails fast when the second agentd exits, or when neither the ledger nor the trail moved for 20 s.
  let exited = false;
  second.child.once("exit", () => (exited = true));
  let progress = "";
  let still = Date.now();
  await waitFor(() => {
    if (ledgerEvents(h).some((event) => event.stage === "run_finished")) return true;
    if (exited) throw new Error(`the second agentd exited before run_finished:\n${second.output()}`);
    const now = `${ledgerEvents(h).length}:${trailOf(h, runId as string).length}:${second.output().length}`;
    if (now !== progress) [progress, still] = [now, Date.now()];
    if (Date.now() - still > 20_000) throw new Error(`no progress for 20 s:\n${second.output()}`);
    return false;
  }, 120_000);

  const records = trailOf(h, runId as string);
  assert.ok(records.length > before);
  assertNoDuplicates(records);
  assert.equal(currentStatus(h).trail_errors, 0, "a healthy trail reports no errors");
  assert.doesNotMatch(second.output(), /could not write the trail/);
  await waitFor(() => currentStatus(h).state === "idle");
});

test("TR6: a trail that cannot be written is counted and logged once, and the run is delivered anyway", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { messageFailure: true, leadPolls: 4 });
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");

  const daemon = spawnDaemon(h, procs);
  await waitFor(() => ledgerEvents(h).some((event) => event.stage === "run_finished"), 20_000);

  assert.equal(deliveredPrs(h), 1);
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false, "a trail error never blocks a run");
  await waitFor(() => Number(currentStatus(h).trail_errors) >= 1);
  const lines = daemon.output().split("\n").filter((line) => line.includes("could not write the trail"));
  assert.equal(lines.length, 1, `one journal line per run, got ${lines.length}`);
  assert.match(lines[0] ?? "", /message list failed for test/);
  const [runId] = runIds(h);
  // what agentd reads from the working tree itself does not need the messages
  const seen = trailOf(h, runId as string).filter((record) => record.kind !== "session");
  assert.deepEqual(seen.map(({ kind, member, paths, files }) => [kind, member, paths ?? files]), [["tree", "o/r", ["README.md"]], ["files", "o/r", [{ path: "feature.txt", how: "added", added: 1, removed: 0 }]]]);
  await waitFor(() => currentStatus(h).state === "idle");
});

test("TR7: status.json shows the queue length, and 0 trail errors on a healthy run", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 10 });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 1, "/abox");
  await startBuilding(h);
  assert.equal(currentStatus(h).queue_len, 0);

  mention(h, 2, "/abox when you can");
  await runAgentd(h.env, ["--once"]);
  await runAgentd(h.env, ["--once"]);
  assert.equal(currentState(h).mentions.pending.length, 1);
  assert.equal(currentStatus(h).queue_len, 1);
  assert.equal(currentStatus(h).trail_errors, 0);
});

test("TR8: trails older than limits.trail_retention_days are pruned when agentd starts; 0 keeps them", async (t) => {
  for (const [days, kept] of [[undefined, false], [0, true]] as const) {
    const h = harness();
    const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
    cleanup(t, h, server);
    connect(h, server);
    if (days !== undefined) setLimits(h, { trail_retention_days: days });
    mkdirSync(trailDir(h), { recursive: true, mode: 0o700 });
    const old = join(trailDir(h), "20200101000000000-deadbeef.jsonl");
    const fresh = join(trailDir(h), "20991231000000000-cafebabe.jsonl");
    writeFileSync(old, '{"v":1}\n');
    writeFileSync(fresh, '{"v":1}\n');
    const longAgo = new Date(Date.now() - 40 * 24 * 60 * 60 * 1000);
    utimesSync(old, longAgo, longAgo);
    writeFileSync(join(h.state, "runs.jsonl"), "");
    utimesSync(join(h.state, "runs.jsonl"), longAgo, longAgo);

    const run = await runAgentd(h.env, ["--once"]);
    assert.equal(run.code, 0, run.err);

    assert.equal(existsSync(old), kept, `trail_retention_days ${days ?? "default"}`);
    assert.equal(existsSync(fresh), true);
    assert.equal(existsSync(join(h.state, "runs.jsonl")), true);
  }
});

test("TR9: an issue closed during a build: the interrupted lead is in the trail before the run is finished", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 30 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  setIssueState(h, "CLOSED");

  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "run_finished"), 4);

  const events = ledgerEvents(h);
  assert.equal(events.find((event) => event.stage === "run_finished")?.verdict, "thread-closed");
  const [runId] = runIds(h);
  const records = trailOf(h, runId as string);
  assertNoDuplicates(records);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(records.find((record) => record.kind === "idle" && record.session === lead?.id)?.outcome, "interrupted");
});

test("TR10: a pull request merged during a correction: the correction's trail is complete before the run is finished", async (t) => {
  const h = harness();
  const turns = [CORRECTION_TURNS[0] as FakeLeadTurn, { ...(CORRECTION_TURNS[1] as FakeLeadTurn), polls: 40 }];
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 2, leadTurns: turns });
  cleanup(t, h, server);
  connect(h, server);
  await deliverViaMention(h);

  writeFileSync(join(h.dir, "pr-diff.txt"), "diff --git a/feature.txt b/feature.txt\n+implemented\n");
  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active?.phase === "correcting", 6);
  assert.equal(currentState(h).active?.phase, "correcting");
  setPullState(h, 101, "MERGED", "2026-11-01T12:00:00Z");

  await runUntil(h, () => ledgerEvents(h).some((event) => event.verdict === "change-merged"), 4);

  const ids = runIds(h);
  assert.equal(ids.length, 2);
  const records = trailOf(h, ids[1] as string);
  assertNoDuplicates(records);
  const lead = [...server.sessions.values()].filter((session) => session.agent === "lead").at(-1);
  assert.equal(records.find((record) => record.kind === "idle" && record.session === lead?.id)?.outcome, "interrupted");
});

test("TR11: under the unit's umask, the web account reads exactly what agentd shares with the group", async (t) => {
  // agentd's unit has UMask=0077: only the modes agentd sets itself may give the group anything
  const umask = process.umask(0o077);
  t.after(() => process.umask(umask));
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 2 });
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);

  const state = h.env.ABOX_AGENTD_STATE as string;
  const trees = { home: h.env.HOME as string, state, repos: h.env.ABOX_AGENTD_REPOS as string };
  const shared: string[] = [];
  let walked = 0;
  const walk = (name: string, root: string, dir: string): void => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name);
      walked += 1;
      if (!entry.isSymbolicLink() && (lstatSync(path).mode & 0o044) !== 0) shared.push(`${name}${path.slice(root.length)}`);
      if (entry.isDirectory()) walk(name, root, path);
    }
  };
  for (const [name, root] of Object.entries(trees)) {
    if ((statSync(root).mode & 0o044) !== 0) shared.push(`${name}/`);
    walk(name, root, root);
  }
  assert.ok(walked > 20, `the trees hold agentd's files (${walked})`);
  const [runId] = runIds(h);
  assert.deepEqual(
    shared.sort(),
    ["state/", "state/runs.jsonl", "state/status.json", "state/trails", `state/trails/${runId}.jsonl`, `state/trails/${runId}.diff`].sort(),
  );
  for (const path of shared) {
    const mode = statSync(join(state, path.slice("state".length))).mode & 0o777;
    assert.equal(mode, path === "state/" || path === "state/trails" ? 0o750 : 0o640, `${path}: ${mode.toString(8)}`);
  }
});
