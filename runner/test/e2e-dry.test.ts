import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, readJson, startFakeServer, harness, mention, reactions, currentState, cleanup, runAgentd, connect, setLimits, utcToday, seedSpend } from "./e2e-harness.js";

goldens();

test("a dry run writes nothing: a live daemon's status.json survives it", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  // A live daemon's status.json.
  const live = JSON.stringify({ pid: 4242, state: "running", runs: [{ phase: "building", source: "github", thread: "o/r#1", repo: "o/r" }], heartbeat: new Date().toISOString() });
  writeFileSync(join(h.state, "status.json"), live);

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /would claim/);
  assert.equal(readFileSync(join(h.state, "status.json"), "utf8"), live, "the dry run replaced the live status");
  assert.equal(existsSync(join(h.state, "runs.jsonl")), false);
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
});

test("D1: --dry-run --thread N shows what a bare mention would do and writes nothing", async (t) => {
  const h = harness();
  cleanup(t, h);

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause", "--thread", "o/r#1"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /"msg":"cycle complete"/);
  assert.match(result.out, /dry run: would claim/);
  assert.match(result.out, /"thread":"o\/r#1"/, "the thread the source named");
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.equal(existsSync(join(h.dir, "labels.txt")), false);
  assert.deepEqual(reactions(h), []);
  assert.deepEqual(readJson<unknown[]>(join(h.dir, "prs.json"), []), []);
  assert.equal(existsSync(join(h.state, "status.json")), false, "a dry run must not write a status (it may run beside the service)");
  assert.equal(existsSync(join(h.state, "state.json")), false, "a dry run must not write state");
});

test("D2: --dry-run lists the mentions that are waiting, with what each would do, and changes nothing", async (t) => {
  const h = harness();
  cleanup(t, h);
  const waiting = mention(h, 1, "/abox please start", { at: new Date(Date.now() - 1000).toISOString() });
  mention(h, 1, "/abox hello", { author: "mallory", association: "NONE", at: new Date(Date.now() - 500).toISOString() });
  const stateBefore = readFileSync(join(h.state, "state.json"), "utf8");

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /dry run: would claim/);
  assert.match(result.out, /dry run: would refuse a mention from a person not on the people list/);
  assert.match(result.out, /please start/);
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.equal(existsSync(join(h.dir, "labels.txt")), false);
  assert.deepEqual(reactions(h), []);
  assert.equal(readFileSync(join(h.state, "state.json"), "utf8"), stateBefore, "a dry run must not write state");
  assert.equal(currentState(h).mentions.processed[`github:o/r#issue:${waiting.id}`], undefined);
});

test("D4: --dry-run says a mention that would start work is refused once the daily budget is spent", async (t) => {
  const h = harness();
  cleanup(t, h);
  setLimits(h, { max_cost_per_day_usd: 5 });
  seedSpend(h, { [utcToday()]: 5 });
  const stateBefore = readFileSync(join(h.state, "state.json"), "utf8");

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause", "--thread", "o/r#1"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /dry run: would refuse \(daily budget reached\)/);
  assert.doesNotMatch(result.out, /dry run: would claim/);
  assert.equal(readFileSync(join(h.state, "state.json"), "utf8"), stateBefore, "a dry run must not write state");
});

test("D3: --dry-run for a repo the daemon has not seen says the first poll starts from now", async (t) => {
  const h = harness();
  cleanup(t, h);
  mention(h, 1, "/abox", { at: "2026-01-01T00:00:00Z", seed: false });

  const result = await runAgentd(h.env, ["--dry-run", "--ignore-pause"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /no mention cursor yet; the first poll starts from now/);
  assert.doesNotMatch(result.out, /would claim/);
});

test("D5: --dry-run --thread takes a thread id of any shape: the source's context names it, agentd adds no shape", async (t) => {
  const h = harness();
  cleanup(t, h);

  const bare = await runAgentd(h.env, ["--dry-run", "--ignore-pause", "--thread", "1"]);
  assert.notEqual(bare.code, 0, "a bare number is no thread of this source's: its context fails");
  assert.doesNotMatch(bare.out, /would claim/);
  const bad = await runAgentd(h.env, ["--dry-run", "--ignore-pause", "--thread", "o/r#1\nx"]);
  assert.notEqual(bad.code, 0);
  assert.match(bad.err + bad.out, /--thread takes a thread id/);
});
