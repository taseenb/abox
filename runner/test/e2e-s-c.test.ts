import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  startFakeServer,
  harness,
  triageSessionCount,
  leadSessionCount,
  mention,
  reactions,
  issueComments,
  currentState,
  cleanup,
  addRepo,
  runAgentd,
  connect,
  runUntil,
  deliveredPrs,
  startBuilding,
  lastStatusReply,
  shownOn,
  git,
} from "./e2e-harness.js";

goldens();

test("S3: /abox stop interrupts the run, cancels the task and never opens a PR", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 8 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  const stop = mention(h, 1, "/abox stop");

  await runUntil(h, () => currentState(h).active === null, 6);

  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted");
  assert.equal(deliveredPrs(h), 0);
  const labels = readFileSync(join(h.dir, "labels.txt"), "utf8");
  // cancelled shows no label
  assert.doesNotMatch(labels, /--add-label agent:blocked/);
  assert.match(labels, /--remove-label agent:working/);
  assert.equal(currentState(h).threads["github:o/r#1"]?.state, "cancelled");
  assert.match(shownOn(h), /@alice Stopped\. The work is kept for a retry\./);
  assert.match(shownOn(h), /`\/abox retry` continues it, `\/abox` starts over\./);
  assert.match(reactions(h).join("\n"), new RegExp(`comments/${stop.id}/reactions`));
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${stop.id}`]);
  assert.equal(server.prompts.filter((prompt) => prompt.kind === "steer").length, 0);
});
test("G6: /abox stop during the build keeps its work; after a push to the base branch, /abox retry continues it on the kept branch", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns: [{ file: "kept.txt", content: "first run\n", polls: 30 }, { file: null }] });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);
  const leads = (): Array<Record<string, any>> => [...server.sessions.values()].filter((session) => session.agent === "lead");
  await runUntil(h, () => leads().length === 1 && existsSync(join(String(leads()[0]!.directory), "kept.txt")), 6);
  mention(h, 1, "/abox stop");
  await runUntil(h, () => currentState(h).active === null, 6);
  assert.equal(currentState(h).threads["github:o/r#1"]?.state, "cancelled");
  assert.match(shownOn(h), /@alice Stopped\. The work is kept for a retry\./);
  assert.equal(currentState(h).threads["github:o/r#1"]?.kept?.length, 1);
  // someone pushes to the base branch meanwhile: the retry still resumes the kept work, on its own base
  const seed = join(h.dir, "seed");
  writeFileSync(join(seed, "later.txt"), "later\n");
  git(["add", "-A"], seed);
  git(["-c", "user.name=seed", "-c", "user.email=seed@example.com", "commit", "-q", "-m", "later"], seed);
  git(["push", "-q", "origin", "main"], seed);

  mention(h, 1, "/abox retry keep going");
  await startBuilding(h);
  const second = leads()[1];
  assert.ok(second, "the retry's build has its lead");
  assert.equal(readFileSync(join(String(second.directory), "kept.txt"), "utf8"), "first run\n", "the new run's tree holds the stopped run's file");
  assert.equal(existsSync(join(String(second.directory), "later.txt")), false, "on the kept base, not the base branch's new head");
  assert.ok(server.prompts.some((prompt) => prompt.agent === "triage" && /This run continues a stopped run's work\./.test(String(prompt.text))));
  // the task keeps naming the kept work until a delivery: a second stop on a clean tree still resumes it
  assert.equal(currentState(h).threads["github:o/r#1"]?.kept?.length, 1, "still named after the prepare took it");
});
test("/abox status never names a run in another repository", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 10 });
  cleanup(t, h, server);
  connect(h, server);
  const secretIssue = {
    number: 3,
    title: "Work in the other repository",
    labels: [],
    state: "OPEN",
    updatedAt: "now",
    url: "https://github.com/o/s/issues/3",
  };
  addRepo(h, "o/s", [secretIssue], {
    3: { ...secretIssue, body: "Create feature.txt containing the word implemented.", author: { login: "alice" }, comments: [] },
  });
  mention(h, 3, "/abox", { repo: "o/s" });
  await startBuilding(h);
  assert.equal(currentState(h).active?.repo, "o/s");

  mention(h, 1, "/abox status");
  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 6);

  const reply = lastStatusReply(h);
  // the thread's own line: no other run is named
  assert.match(reply, /^Idle\. Follow it: /);
  assert.doesNotMatch(reply, /o\/s/, "the other repository's name leaked into a reply on this one");
  assert.doesNotMatch(reply, /#3\b/, "the other repository's issue number leaked");
  assert.doesNotMatch(reply, /building/, "the other repository's phase leaked");
});
test("S11: a steer and a stop in the same poll: the steer is settled, the run stops, nothing restarts", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 8 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);

  const steer = mention(h, 1, "/abox use another file name", { author: "bob", association: "MEMBER" });
  const stop = mention(h, 1, "/abox stop");
  await runUntil(h, () => currentState(h).active === null, 6);

  assert.equal(server.prompts.filter((prompt) => prompt.kind === "steer").length, 0, "a run that is being stopped is not steered");
  assert.equal(currentState(h).threads["github:o/r#1"]?.state, "cancelled");
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${steer.id}`], "the steer must be settled, or it would restart the run");
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${stop.id}`]);
  assert.match(reactions(h).join("\n"), new RegExp(`comments/${steer.id}/reactions`));

  const triages = triageSessionCount(server);
  const leads = leadSessionCount(server);
  for (let i = 0; i < 3; i += 1) await runAgentd(h.env, ["--once"]);
  assert.equal(triageSessionCount(server), triages, "the stopped issue must not start again");
  assert.equal(leadSessionCount(server), leads);
});
