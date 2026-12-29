import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { formatUSD } from "../src/budgets.js";

import { goldens, type FakeServer, readJson, startFakeServer, harness, triageSessionCount, leadSessionCount, mention, reactions, issueComments, pullComments, currentState, ledgerEvents, cleanup, addRepo, deliverInitialBuild, connect, runUntil, deliveredPrs, addIssue, startBuilding, lastStatusReply, ANSWER, CORRECTION_TURNS, setLimits, utcToday, seedSpend } from "./e2e-harness.js";

goldens();

function totalCost(server: FakeServer): number {
  return [...server.sessions.values()].reduce((sum, session) => sum + Number(session.cost ?? 0), 0);
}

const utcDaysAgo = (days: number): string => new Date(Date.now() - days * 86_400_000).toISOString().slice(0, 10);

test("B1: the per-run cap asks a build's lead to hand off within one tick of crossing it, counts the children, and the task waits on its budget", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 1 });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: 30,
      cost: {
        perPoll: { lead: 0.1 },
        children: [
          { agent: "builder", base: 0.45, perPoll: 0.1 },
          { agent: "reviewer", base: 0.2 },
        ],
      },
    },
  );
  cleanup(t, h, server);
  // the lead hands off when the core asks for the budget, once its turn ended
  h.opencode.handoff = (session, held) => (held.ask === "budget" && session.state !== "busy" ? { goal: "Build the feature.", done: [], next: ["finish it"] } : null);
  connect(h, server);
  mention(h, 1, "/abox");
  const asked = (): boolean => [...(h.opencode.handoffs?.values() ?? [])].some((held) => held.ask === "budget");
  await runUntil(h, asked, 14);

  // Asked on the first look that found the run over the cap: at most one poll's growth ($0.20) beyond it.
  const measured = Number(currentState(h).active?.cost_usd);
  assert.ok(measured > 1 && measured < 1.25, `the lead was asked at $${measured.toFixed(3)}`);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.ok(Number(lead?.cost) < 0.5, "the lead's own row stayed far below the cap");

  const task = (): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
  await runUntil(h, () => task().state === "waiting" && currentState(h).active === null, 40);
  assert.equal(task().on, "budget");
  assert.equal(deliveredPrs(h), 0);
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "paused")?.reason, "budget");
  await runUntil(h, () => /This task reached its budget of \$1\.00/.test(issueComments(h)), 10);
  assert.match(issueComments(h), /This task reached its budget of \$1\.00 \(\$\d+\.\d\d spent\)\. Reply `\/abox resume budget=\+10` to continue with \$10 more\./);
  assert.match(readFileSync(join(h.dir, "labels.txt"), "utf8"), /--add-label agent:waiting/);
  assert.ok(Number(task().budget?.spent_usd) > 1, "the run's cost counts the children");
});

test("B2: with the daily cap reached a mention is refused once, claims nothing, and is settled", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_day_usd: 5 });
  seedSpend(h, { [utcToday()]: 5.2 });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  const asked = mention(h, 1, "/abox");

  await runUntil(h, () => /daily budget reached/.test(issueComments(h)), 4);
  await runUntil(h, () => false, 3); // more ticks: the refusal must not repeat

  const text = issueComments(h);
  assert.equal(text.match(/daily budget reached/g)?.length, 1, "one reply, however many ticks pass");
  assert.match(text, /daily budget reached: \$5\.20 of \$5\.00 spent today \(UTC\), so nothing was started/);
  assert.match(text, /resets at 00:00 UTC/);
  assert.match(text, /`limits\.max_cost_per_day_usd`/);
  assert.equal(server.sessions.size, 0, "no session was created");
  assert.equal(currentState(h).active, null);
  assert.equal(existsSync(join(h.dir, "labels.txt")) && /agent:working/.test(readFileSync(join(h.dir, "labels.txt"), "utf8")), false, "nothing was labelled as working");
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${asked.id}`], "the mention is settled, so it is not answered again");
  assert.match(reactions(h).join("\n"), new RegExp(`comments/${asked.id}/reactions`));
});

test("B3: yesterday's spend does not count, so the day starts fresh and a run is accepted", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_day_usd: 5 });
  seedSpend(h, { [utcDaysAgo(1)]: 99 });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.doesNotMatch(issueComments(h), /daily budget reached/);
  const spend = currentState(h).spend;
  assert.ok(spend[utcToday()] > 0, "today's spend was accrued");
  assert.ok(spend[utcToday()] < 1, "and starts from zero, not from yesterday's 99");
  assert.equal(spend[utcDaysAgo(1)], 99, "the earlier day is kept for status");
});

test("B4: a day cap reached while triage ran stops the run before its build starts, and a queued mention is refused", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_day_usd: 5 });
  seedSpend(h, { [utcToday()]: 4.9995 });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  addIssue(h, 2, "Another feature");
  mention(h, 1, "/abox");
  mention(h, 2, "/abox");

  await runUntil(h, () => ledgerEvents(h).some((event) => event.stage === "blocked") && /nothing was started/.test(issueComments(h)), 12);

  assert.equal(leadSessionCount(server), 0, "the build never started");
  const blocked = ledgerEvents(h).find((event) => event.stage === "blocked");
  // $5.0005 against a $5.00 limit rounds to the same cents, so it is shown with four places.
  assert.match(String(blocked?.reason), /^daily budget reached: \$5\.0005 of \$5\.00 spent today/);
  assert.match(issueComments(h), /so this run was stopped/);
  assert.equal(deliveredPrs(h), 0);
  assert.match(issueComments(h), /so nothing was started/);
  assert.equal(triageSessionCount(server), 1, "only the first issue was triaged");
  assert.deepEqual(currentState(h).mentions.pending, []);
});

test("B5: a model that reports tokens but no cost is flagged, never enforced, never a crash", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 0.0001, max_cost_per_day_usd: 0.0001 });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { cost: { unpriced: true, children: [{ agent: "builder" }] } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.equal(deliveredPrs(h), 1, "an unpriced run is delivered, not stopped by a cap");
  const delivery = ledgerEvents(h).find((event) => event.stage === "delivery");
  assert.equal(delivery?.cost_unpriced, true);
  assert.equal(delivery?.cost_total_usd, 0);
  assert.equal(ledgerEvents(h).find((event) => event.stage === "run_finished" && event.verdict === "delivered")?.cost_unpriced, true);
  assert.ok(currentState(h).unpriced_models["deepseek/deepseek-flash"], "the model is remembered for doctor");
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- Cost: \$0\.0000\n/);
  assert.match(readFileSync(join(h.dir, "pr-body.txt"), "utf8"), /- \*\*Warning:\*\* cost not reported by the harness for deepseek\/deepseek-flash: shown as \$0, not counted against the cost limits\./);
  assert.match(issueComments(h), /<sub>abox · delivered · PR #101 · \$0\.00 · run [0-9a-f]{8}<\/sub>/);
  assert.match(issueComments(h), /\*\*Warning:\*\* cost not reported by the harness for deepseek\/deepseek-flash: shown as \$0, not counted against the cost limits\./);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.deepEqual(status.unpriced_models, ["deepseek/deepseek-flash"]);
  assert.equal(status.spend_day, utcToday(), "the status says which UTC day its spend is for");
});

test("B6: the PR body and the delivered comment show what the whole run cost, broken down by stage", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      cost: {
        perPoll: { lead: 0.01 },
        children: [
          { agent: "builder", base: 0.004 },
          { agent: "reviewer", base: 0.002 },
        ],
      },
    },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  const total = totalCost(server);
  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(body, new RegExp(`- Cost: \\$${total.toFixed(4).replace(".", "\\.")}\\n`), `the PR body total is $${total.toFixed(4)}`);
  for (const stage of ["triage", "lead", "builder", "reviewer"]) {
    assert.match(body, new RegExp(`  - ${stage} \\(deepseek/deepseek-flash\\): \\$\\d\\.\\d{4}`), `${stage} has a line`);
  }
  // the delivery's footer: the task's spend, the run
  assert.match(issueComments(h), new RegExp(`<sub>abox · delivered · PR #101 · ${formatUSD(total).replace("$", "\\$")} · run [0-9a-f]{8}</sub>`));

  for (const stage of ["delivery", "run_finished"]) {
    const event = ledgerEvents(h).find((entry) => entry.stage === stage);
    assert.ok(Math.abs(Number(event?.cost_total_usd) - total) < 1e-9, `${stage} carries the run total`);
    const sessions = event?.sessions as Array<Record<string, any>>;
    assert.deepEqual(sessions.map((entry) => entry.agent).sort(), ["builder", "lead", "reviewer", "triage"]);
    const lead = sessions.find((entry) => entry.agent === "lead");
    assert.equal(sessions.find((entry) => entry.agent === "builder")?.parent, lead?.id);
    assert.equal(sessions.find((entry) => entry.agent === "triage")?.parent, null);
    assert.equal(typeof lead?.cost_usd, "number");
    assert.deepEqual(lead?.tokens, { input: 10, output: 5, reasoning: 0, cache_read: 0, cache_write: 0 });
    assert.ok(Date.parse(lead?.started_at) <= Date.parse(lead?.ended_at), JSON.stringify(lead));
    assert.equal(event?.cost_unpriced, undefined);
  }
  assert.ok(Math.abs(currentState(h).spend[utcToday()] - total) < 1e-9, "the same total is in today's spend");
});

test("B7: /abox status shows this run and today against the limits, and never another repository's run cost", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 3, max_cost_per_day_usd: 15 });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 10, cost: { perPoll: { lead: 0.02 } } },
  );
  cleanup(t, h, server);
  connect(h, server);
  const other = {
    number: 3,
    title: "Work in the other repository",
    labels: [],
    state: "OPEN",
    updatedAt: "now",
    url: "https://github.com/o/s/issues/3",
  };
  addRepo(h, "o/s", [other], {
    3: { ...other, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });
  mention(h, 3, "/abox", { repo: "o/s" });
  await startBuilding(h);

  // one line: the thread's own state and spend, never another repository's run
  mention(h, 1, "/abox status");
  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 6);
  const elsewhere = lastStatusReply(h);
  assert.match(elsewhere, /^Idle\. Follow it: `abox tasks 'o\/r#1'`/, elsewhere);
  assert.doesNotMatch(elsewhere, /o\/s|#3\b|\$/);

  mention(h, 3, "/abox status", { repo: "o/s" });
  await runUntil(h, () => /^Working · \w+ · \$\d+\.\d+ so far\./.test(lastStatusReply(h)), 6);
});

test("B8: a question's triage carries its run total in the ledger; the explorer's answer its own cost line", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { verdicts: [ANSWER], cost: { base: 0.0123 } },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox what does feature.txt need to say?");

  await runUntil(h, () => currentState(h).active === null && issueComments(h).includes("nothing needs to change"), 12);

  // the answer's footer: its own cost and run
  assert.match(issueComments(h), /<sub>abox · answer · \$0\.01 · run [0-9a-f]{8}<\/sub>\n\n<!-- abox-answer:/);
  const finished = ledgerEvents(h).find((event) => event.stage === "run_finished");
  assert.equal(finished?.verdict, "question");
  assert.ok(Math.abs(Number(finished?.cost_total_usd) - 0.0123) < 1e-9);
  assert.equal((finished?.sessions as unknown[]).length, 1);
  const explored = ledgerEvents(h).find((event) => event.stage === "explore_finished");
  assert.equal(explored?.outcome, "answered");
  assert.ok(Number(explored?.cost_usd) >= 0.0123, String(explored?.cost_usd));
});

test("B9: a correction counts as its own run: the ledger keeps its own cost, its footer names its run and the task's spend", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 2, leadTurns: CORRECTION_TURNS, cost: { base: 0.01 } },
  );
  cleanup(t, h, server);
  connect(h, server);
  await deliverInitialBuild(h);
  const buildTotal = totalCost(server);

  mention(h, 101, "/abox please append a corrected line");
  await runUntil(h, () => currentState(h).active === null && pullComments(h).includes("abox · correction"), 14);

  const correctionTotal = totalCost(server) - buildTotal;
  assert.ok(Math.abs(correctionTotal - 0.01) < 1e-9, `the correction cost $${correctionTotal}`);
  // its footer names its own run; the cost is the task's so far (the build's $0.02 and its $0.01)
  const own = ledgerEvents(h).filter((event) => event.stage === "run_finished").at(-1)?.run_id as string;
  assert.match(pullComments(h), new RegExp(`<sub>abox · correction · PR #101 · \\$0\\.03 · run ${own.slice(-8)}</sub>`));
  const finished = ledgerEvents(h).filter((event) => event.stage === "run_finished").at(-1);
  assert.equal(finished?.verdict, "corrected");
  assert.ok(Math.abs(Number(finished?.cost_total_usd) - 0.01) < 1e-9);
});

test("B10: 0 disables both caps: an expensive run is delivered and the day never refuses", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 0, max_cost_per_day_usd: 0 });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 3, cost: { perPoll: { lead: 40 }, children: [{ agent: "builder", base: 25 }] } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.equal(deliveredPrs(h), 1);
  assert.ok(totalCost(server) > 100);
  assert.doesNotMatch(issueComments(h), /budget reached/);
  mention(h, 1, "/abox status");
  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 4);
  assert.match(lastStatusReply(h), /^Review · \$\d+\.\d+ so far\. Follow it: /);
});

test("B11: a turn that completes over the per-run cap is delivered, and the cost line says it was over", async (t) => {
  const h = harness();
  setLimits(h, { max_cost_per_run_usd: 1 });
  // One poll, one jump: the lead finishes in the poll that takes it far above the cap. Its work is paid for, so it is
  // delivered.
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 1, cost: { perPoll: { lead: 5 } } },
  );
  cleanup(t, h, server);
  connect(h, server);

  await deliverInitialBuild(h);

  assert.equal(deliveredPrs(h), 1);
  assert.equal(ledgerEvents(h).some((event) => event.stage === "blocked"), false);
  assert.match(issueComments(h), /Over the per-run limit of \$1\.00\.\n\nComment `\/abox` with a change to make\.\n\n<sub>abox · delivered · PR #101 · \$5\.\d\d · run /);
  const delivery = ledgerEvents(h).find((event) => event.stage === "delivery");
  assert.ok(Number(delivery?.cost_total_usd) > 1, "the cost is recorded in full");
});
