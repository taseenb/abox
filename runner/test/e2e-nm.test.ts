import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, readJson, writeJson, startFakeServer, type Harness, harness, mention, issueComments, currentState, cleanup, runAgentd, connect, runUntil, seedSpend } from "./e2e-harness.js";

goldens();

function clearModel(h: Harness): void {
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  delete config.extensions.opencode.models.default;
  delete config.extensions.opencode.models.small;
  writeJson(join(h.dir, "config.json"), config);
}

test("NM1: with no model a mention gets one static reply, starts nothing, and the daemon stays up", async (t) => {
  const h = harness();
  clearModel(h);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  const asked = mention(h, 1, "/abox");

  await runUntil(h, () => /No model is configured/.test(issueComments(h)), 4);
  await runUntil(h, () => false, 3); // more ticks: the reply must not repeat

  const text = issueComments(h);
  assert.equal(text.match(/No model is configured/g)?.length, 1, "one reply, however many ticks pass");
  assert.match(text, /sudo abox model set default PROVIDER\/MODEL/);
  assert.match(text, /sudo abox provider login PROVIDER/);
  assert.match(text, /comment `\/abox` again/);
  assert.equal(server.sessions.size, 0, "no session was created");
  assert.equal(server.prompts.length, 0, "no model call was made");
  assert.equal(currentState(h).active, null);
  assert.equal(existsSync(join(h.dir, "labels.txt")) && /agent:working/.test(readFileSync(join(h.dir, "labels.txt"), "utf8")), false, "nothing was labelled as working");
  assert.ok(currentState(h).mentions.processed[`github:o/r#issue:${asked.id}`], "the mention is settled, so it is not answered again");
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "idle", "not paused, not an error");
  assert.equal(status.models, undefined);
  assert.match(String(status.model_problem), /^no model is configured: sudo abox model set default PROVIDER\/MODEL/);
});

test("NM2: a model the server cannot use gets the variant reply on the same static path", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "opencode", id: "big-pickle" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");

  await runUntil(h, () => /cannot be used right now/.test(issueComments(h)), 4);

  const text = issueComments(h);
  assert.match(text, /The model `deepseek\/deepseek-flash` cannot be used right now/);
  assert.match(text, /sudo abox provider login deepseek/);
  assert.doesNotMatch(text, /mismatch/, "the server's message is not posted");
  assert.equal(server.sessions.size, 0);
  assert.equal(currentState(h).active, null);
});

test("NM3: the reply is for trusted authors only, and a model set later makes the next mention work", async (t) => {
  const h = harness();
  clearModel(h);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox", { association: "NONE", author: "mallory" });
  await runUntil(h, () => /is not on this box's people list/.test(issueComments(h)), 4);
  assert.doesNotMatch(issueComments(h), /No model is configured/, "a stranger gets the usual refusal, not the how-to");

  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.extensions.opencode.models.default = "deepseek/deepseek-flash";
  writeJson(join(h.dir, "config.json"), config);
  mention(h, 1, "/abox");
  await runUntil(h, () => server.sessions.size > 0, 6);
  assert.ok(server.sessions.size > 0, "with a model, the mention starts triage");
});

test("NM5: /abox status works on a box with no model, and says so without the server's message", async (t) => {
  const h = harness();
  clearModel(h);
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox status");

  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 4);

  const text = issueComments(h);
  assert.match(text, /^Idle\. Follow it: /, "one line");
  assert.doesNotMatch(text, /No model is configured, so nothing was started/, "status is not a work request");
  assert.equal(server.sessions.size, 0);
});

test("NM6: /abox status with a model the server cannot use says so, and leaks nothing of the server's message", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "opencode", id: "big-pickle" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox status");

  await runUntil(h, () => /<sub>abox · status/.test(issueComments(h)), 4);

  const text = issueComments(h);
  assert.match(text, /^Idle\. Follow it: /, "one line");
  assert.doesNotMatch(text, /mismatch|resolved/);
});

test("NM7: a run in flight when the model goes away is blocked cleanly, not left to crash at delivery", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 1000 });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => currentState(h).active?.phase === "building", 12);
  assert.equal(currentState(h).active?.phase, "building", "the run is in flight");

  clearModel(h);
  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 0, `${result.err}${result.out}`);
  assert.equal(currentState(h).active, null, "the run was released");
  const text = issueComments(h);
  assert.match(text, /no usable model/);
  assert.match(text, /sudo abox model set default PROVIDER\/MODEL/);
  assert.match(readFileSync(join(h.dir, "labels.txt"), "utf8"), /agent:blocked/);
  const lead = [...server.sessions.values()].find((session) => session.agent === "lead");
  assert.equal(lead?.outcome, "interrupted", "the lead session was interrupted");
});

test("NM4: --dry-run says a mention that would start work is refused while the box has no model", async (t) => {
  const h = harness();
  cleanup(t, h);
  clearModel(h);
  seedSpend(h, {});
  const stateBefore = readFileSync(join(h.state, "state.json"), "utf8");

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause", "--thread", "o/r#1"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /dry run: would refuse \(no model is configured\)/);
  assert.doesNotMatch(result.out, /dry run: would claim/);
  assert.equal(readFileSync(join(h.state, "state.json"), "utf8"), stateBefore, "a dry run must not write state");
});
