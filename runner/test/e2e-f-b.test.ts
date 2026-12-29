import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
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
  waitFor,
  stopAll,
  connect,
  blockedComment,
  ledgerEvents,
  startBuilding,
} from "./e2e-harness.js";
import { TOKEN_HINT, startDaemon, progressAfter } from "./e2e-f-rig.js";

goldens();

test("F1: a rate limit after a rejected token replaces the error: the token was accepted", async (t) => {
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
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "1000";
  h.env.ABOX_AGENTD_RATE_LIMIT_BASE_MS = "60000";
  h.env.ABOX_AGENTD_RATE_LIMIT_MAX_MS = "60000";
  const statusFile = join(h.state, "status.json");
  const status = (): Record<string, any> => readJson<Record<string, any>>(statusFile, {});
  writeJson(join(h.dir, "rate-limit.json"), { match: "o/r", status: 401, message: "Bad credentials" });
  const daemon = startDaemon(h, procs);

  await waitFor(() => status().error === TOKEN_HINT, 15_000);
  writeJson(join(h.dir, "rate-limit.json"), { match: "o/r", message: "API rate limit exceeded for test" });
  await waitFor(() => typeof status().rate_limited_until === "string", 15_000);

  const during = status();
  assert.equal(during.state, "idle", "the rejected-token error outlived the evidence that the token works");
  assert.equal(during.error ?? null, null);
  assert.equal(during.rate_limit_scope !== undefined, true);
  assert.equal(daemon.output().match(/"msg":"the repo host accepted its credential again/g)?.length, 1, daemon.output());
  assert.equal(daemon.output().match(/"msg":"the repo host rejected its credential/g)?.length, 1, daemon.output());
});
test("F2: a build with no changes quotes what the agent said", async (t) => {
  const { comment, h } = await blockedComment(t, {
    leadTurns: [{ file: null, finalText: "I checked feature.txt; it already holds the word.\n/abox stop" }],
  });

  // the comment says the reason's first line; what the agent said and the steps are on the box
  assert.match(comment, /abox cannot continue: no changes in the working tree\. Reply with the fix or a decision, and abox tries again\./);
  assert.doesNotMatch(comment, /I checked feature\.txt/);
  for (const line of comment.split("\n")) assert.ok(!line.startsWith("/abox"), `a line starts with the prefix: ${line}`);
  const blocked = ledgerEvents(h).find((event) => event.stage === "blocked");
  assert.match(String(blocked?.reason), /^> I checked feature\.txt; it already holds the word\.$/m);
  assert.match(String(blocked?.recover), /more specific instructions/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
});
test("F3: output tokens alone move the stamp when the model is unpriced, and a flat unpriced run does not", async (t) => {
  const moving = harness();
  const movingServer = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 1000, cost: { unpriced: true, tokensPerPoll: { lead: 7 } } },
  );
  cleanup(t, moving, movingServer);
  connect(moving, movingServer);
  mention(moving, 1, "/abox");
  await startBuilding(moving);
  const first = await progressAfter(moving, 2);
  const later = await progressAfter(moving, 2);
  assert.ok(Date.parse(later) > Date.parse(first), "rising output tokens did not count as progress");
  assert.equal(currentState(moving).active?.output_tokens !== undefined, true);

  const flat = harness();
  const flatServer = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadPolls: 1000, cost: { unpriced: true } },
  );
  cleanup(t, flat, flatServer);
  connect(flat, flatServer);
  mention(flat, 1, "/abox");
  await startBuilding(flat);
  const flatFirst = await progressAfter(flat, 2);
  const flatLater = await progressAfter(flat, 3);
  assert.equal(flatLater, flatFirst, "a run that produced nothing moved its stamp");
});
