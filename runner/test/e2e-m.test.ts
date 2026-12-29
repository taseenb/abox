import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, startFakeServer, harness, mention, reactions, issueComments, currentState, cleanup, runAgentd, connect, runUntil, deliveredPrs } from "./e2e-harness.js";

goldens();

test("M3: an unlisted person's /abox gets one refusal per thread, a bot gets none, and nothing starts", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox build me a backdoor", { author: "mallory", association: "NONE" });
  mention(h, 1, "/abox", { author: "dependabot[bot]", association: "NONE" });
  mention(h, 1, "/abox", { author: "bot", association: "OWNER" });

  await runAgentd(h.env, ["--once"]);
  // a listed person's comment, edited by mallory since: mallory's
  mention(h, 1, "/abox please?", { author: "alice", edits: ["mallory", "alice"] });
  await runAgentd(h.env, ["--once"]);
  await runAgentd(h.env, ["--once"]);

  const refusals = issueComments(h).match(/@mallory is not on this box's people list\. An admin can add you\.\n\n<sub>abox · refused<\/sub>/g) ?? [];
  assert.equal(refusals.length, 1, issueComments(h));
  assert.equal(server.sessions.size, 0, "an untrusted mention must never start a run");
  assert.equal(deliveredPrs(h), 0);
  assert.equal(existsSync(join(h.dir, "labels.txt")), false);
  assert.deepEqual(reactions(h), [], "refused and bot mentions are not acknowledged");
  assert.deepEqual(currentState(h).mentions?.told, [{ thread: "github:o/r#1", person: "github:mallory" }], "who was told, in the box's list (SOURCE:ID)");
  assert.equal(currentState(h).threads?.["github:o/r#1"], undefined, "a refusal makes no thread record");
});

test("M5: a failing reaction never blocks the run", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  writeFileSync(join(h.dir, "fail-reactions"), "");
  mention(h, 1, "/abox");

  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 14);

  assert.equal(deliveredPrs(h), 1);
  assert.deepEqual(reactions(h), []);
});

test("M6: the message after /abox reaches triage and the lead as a maintainer instruction", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox name the file feature.txt\nand keep it tiny");

  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 14);

  const triagePrompt = String(server.prompts.find((prompt) => prompt.agent === "triage")?.text ?? "");
  const leadPrompt = String(server.prompts.find((prompt) => prompt.agent === "lead")?.text ?? "");
  for (const prompt of [triagePrompt, leadPrompt]) {
    assert.match(prompt, /Maintainer instruction/);
    assert.match(prompt, /name the file feature\.txt/);
    assert.match(prompt, /keep it tiny/);
  }
});

test("M8: a run uses the admin's build prompt from the deployed overrides; triage keeps abox's", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  const overrides = join(h.dir, "etc-prompts", "run");
  mkdirSync(overrides, { recursive: true });
  writeFileSync(join(overrides, "build.md"), "The admin's build of {{REPO}}: implement {{ISSUE_JSON}} on {{BRANCH}}.\n");
  h.env.ABOX_AGENTD_PROMPT_OVERRIDES = overrides;
  mention(h, 1, "/abox");

  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 14);

  assert.equal(deliveredPrs(h), 1);
  const leadPrompt = String(server.prompts.find((prompt) => prompt.agent === "lead")?.text ?? "");
  assert.match(leadPrompt, /The admin's build of [^ ]+: implement /);
  assert.match(leadPrompt, / on agent\/issue-1-/, "the placeholders are filled as in abox's");
  assert.doesNotMatch(leadPrompt, /\{\{/);
  assert.doesNotMatch(leadPrompt, /You are the lead of an automated/, "abox's default is not sent");
  const triagePrompt = String(server.prompts.find((prompt) => prompt.agent === "triage")?.text ?? "");
  assert.match(triagePrompt, /You are triaging an issue/, "an override is per template");
});
