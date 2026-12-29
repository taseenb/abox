import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";

import {
  goldens,
  readJson,
  writeJson,
  startFakeServer,
  harness,
  mention,
  currentState,
  cleanup,
  spawnAgentd,
  waitFor,
  stopAll,
  connect,
  blockedComment,
  startBuilding,
  ledgerEvents,
} from "./e2e-harness.js";
import { progressAfter } from "./e2e-f-rig.js";

goldens();

test("F1: a rejected GitHub token stops discovery, shows one error and one log line, and recovers", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "1500";
  // Every call about the repository fails as a revoked token does; `api user` (startup) still works.
  writeJson(join(h.dir, "rate-limit.json"), { match: "o/r", status: 401, message: "Bad credentials" });

  const statusFile = join(h.state, "status.json");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let output = "";
  child.stdout?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });
  child.stderr?.on("data", (chunk: Buffer) => {
    output += chunk.toString("utf8");
  });

  await waitFor(() => readJson<Record<string, any>>(statusFile, {}).state === "error");
  const during = readJson<Record<string, any>>(statusFile, {});
  assert.equal(during.error, "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.");
  assert.equal(during.rate_limited_until, undefined, "a rejected token is not reported as a rate limit");

  await new Promise((resolve) => setTimeout(resolve, 300));
  const calls = readFileSync(join(h.dir, "gh-calls.txt"), "utf8").split("\n").filter(Boolean).length;
  await new Promise((resolve) => setTimeout(resolve, 600));
  const later = readFileSync(join(h.dir, "gh-calls.txt"), "utf8").split("\n").filter(Boolean).length;
  assert.equal(later, calls, "discovery called GitHub while the token was rejected");
  assert.equal(output.match(/"msg":"the repo host rejected its credential/g)?.length, 1, output);
  assert.doesNotMatch(output, /rate limited/);
  assert.equal(existsSync(join(h.dir, "comments.txt")), false);
  assert.equal(existsSync(join(h.dir, "labels.txt")), false);

  await new Promise((resolve) => setTimeout(resolve, 1200));
  assert.equal(readJson<Record<string, any>>(statusFile, {}).state, "error");
  assert.equal(output.match(/"msg":"the repo host rejected its credential/g)?.length, 1, output);

  rmSync(join(h.dir, "rate-limit.json"), { force: true });
  await waitFor(() => currentState(h).active !== null, 15_000);
  await waitFor(() => readJson<Record<string, any>>(statusFile, {}).state !== "error");
  assert.equal(readJson<Record<string, any>>(statusFile, {}).error ?? null, null);
  assert.equal(output.match(/"msg":"the repo host accepted its credential again/g)?.length, 1, output);
});
test("F2: an empty provider balance is told apart from a rejected key and from a budget", async (t) => {
  const { comment, h } = await blockedComment(t, {
    fail: { type: "APIError", message: "Insufficient Balance", status: 402 },
  });

  // an admin acts; the steps are on the box
  assert.match(comment, /An admin can see the steps: `abox history [0-9a-f]{8}`/);
  const steps = String(ledgerEvents(h).find((event) => event.stage === "blocked")?.recover);
  assert.match(steps, /out of balance or quota/);
  assert.match(steps, /add credit/i);
  assert.doesNotMatch(steps, /abox auth (set|rotate)/);
  assert.doesNotMatch(steps, /abox config sync/);
});
test("F3: a rising cost moves the stamp", async (t) => {
  const h = harness();
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 1000, cost: { perPoll: { lead: 0.0001 } } },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await startBuilding(h);

  const first = await progressAfter(h, 2);
  const later = await progressAfter(h, 2);

  assert.ok(Date.parse(later) > Date.parse(first), `the stamp stayed at ${first} while the cost rose`);
});
