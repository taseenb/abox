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
  issueComments,
  currentState,
  ledgerEvents,
  cleanup,
  addRepo,
  runAgentd,
  waitFor,
  stopAll,
  connect,
  runUntil,
  blockedComment,
} from "./e2e-harness.js";
import { TOKEN_HINT, startDaemon } from "./e2e-f-rig.js";

goldens();

test("F1: a run in flight is not blocked by a rejected token: delivery waits, one log line, then it delivers", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 30 });
  const procs: ChildProcess[] = [];
  t.after(async () => {
    await stopAll(procs);
    await server.close();
    h.dispose();
  });
  connect(h, server);
  mention(h, 1, "/abox");
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "1500";
  const statusFile = join(h.state, "status.json");
  const status = (): Record<string, any> => readJson<Record<string, any>>(statusFile, {});
  const daemon = startDaemon(h, procs);

  await waitFor(() => currentState(h).active?.phase === "building", 15_000);
  writeJson(join(h.dir, "rate-limit.json"), { match: "GET /repos/o/r/pulls?head=", status: 401, message: "Bad credentials" });
  await waitFor(() => status().error === TOKEN_HINT, 15_000);

  assert.equal(status().state, "running", "the run is still the daemon's work, not an idle error");
  assert.equal(status().runs?.[0]?.phase != null, true);
  await new Promise((resolve) => setTimeout(resolve, 600));
  assert.notEqual(currentState(h).active, null, "the run was dropped");
  assert.equal(existsSync(join(h.dir, "labels.txt")) ? /agent:blocked/.test(readFileSync(join(h.dir, "labels.txt"), "utf8")) : false, false);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  assert.equal(daemon.output().match(/"msg":"the repo host rejected its credential/g)?.length, 1, daemon.output());
  assert.ok(
    (daemon.output().match(/delivery deferred by the rejected-token back-off/g)?.length ?? 0) <= 1,
    "a deferred step logged more than once inside one back-off",
  );
  assert.doesNotMatch(daemon.output(), /rate-limit backoff/, "a rejected token was described as a rate limit");

  rmSync(join(h.dir, "rate-limit.json"), { force: true });
  await waitFor(() => readJson<unknown[]>(join(h.dir, "prs.json"), []).length === 1, 20_000);
  await waitFor(() => currentState(h).active === null, 15_000);
  await waitFor(() => status().state !== "error" && (status().error ?? null) === null, 15_000);
  assert.equal(daemon.output().match(/"msg":"the repo host accepted its credential again/g)?.length, 1, daemon.output());
  assert.match(issueComments(h), /Draft PR \[#101\]/);
});
test("F1: a token rejected at startup fails with the rotate hint in the status", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  writeJson(join(h.dir, "rate-limit.json"), { match: "GET /user", status: 401, message: "Bad credentials" });
  // systemd restarts a failed daemon after 5 s with no start limit: exiting at once would retry a rejected token for
  // ever, so the daemon waits out the back-off first.
  h.env.ABOX_AGENTD_AUTH_BACKOFF_MS = "1200";
  const begun = performance.now(); // monotonic, as agentd's wait is: a VM's clock may be slewed

  const result = await runAgentd(h.env, ["--once"]);

  assert.ok(performance.now() - begun >= 1100, `exited after ${Math.round(performance.now() - begun)} ms: the restart loop would retry every few seconds`);
  assert.equal(result.code, 1);
  const status = readJson<Record<string, any>>(join(h.state, "status.json"), {});
  assert.equal(status.state, "error");
  assert.equal(status.error, "GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github token to replace it.");
  assert.match(result.out + result.err, /Bad credentials/);
});
test("F2: a rejected provider key is blocked with the rotate step, stage, model, cost and run id", async (t) => {
  const { comment, h } = await blockedComment(t, {
    fail: { type: "APIError", message: "invalid x-api-key", status: 401 },
  });

  // the comment: the reason and who acts; the steps on the box
  assert.match(comment, /abox cannot continue: session failed: APIError \(HTTP 401\): invalid x-api-key\. An admin can see the steps: `abox history [0-9a-f]{8}`\. Reply once it is fixed\./);
  assert.match(comment, /<sub>abox · blocked · \$[0-9.]+ · run [0-9a-f]{8}<\/sub>/);
  assert.equal(readJson<unknown[]>(join(h.dir, "prs.json"), []).length, 0);
  const blocked = ledgerEvents(h).find((event) => event.stage === "blocked");
  assert.match(String(blocked?.reason), /HTTP 401/);
  assert.equal(blocked?.class, "provider-auth");
  assert.match(String(blocked?.recover), /rejected the API key/);
  assert.match(String(blocked?.recover), /sudo abox provider login <provider>/);
});
test("F2: the quoted agent text is left out when it names another configured repository", async (t) => {
  const h = harness({ test: ["true"] });
  addRepo(h, "o/other", [], {});
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    { leadTurns: [{ file: null, finalText: "I compared this with o/other#9; nothing needs to change" }] },
  );
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => {
    const labels = existsSync(join(h.dir, "labels.txt")) ? readFileSync(join(h.dir, "labels.txt"), "utf8") : "";
    return labels.includes("agent:blocked");
  });

  const comment = issueComments(h);
  assert.match(comment, /abox cannot continue: no changes in the working tree\./);
  assert.doesNotMatch(comment, /What the agent said/);
  assert.doesNotMatch(comment, /o\/other/, "another repository's name reached this thread");
});
