// agentd on the providers it finds: trigger@1 and repo-host@1 from the sockets in its providers' folder
// (/run/abox-svc on a box). With no repo host it waits in-process (status.json `waiting`, nothing discovered, an admin's
// request answered queued) until a reload finds one; with two trigger@1 providers it reads each in its own pass; with a repo host and no event
// source it discovers nothing and says so. What these check is agentd's composition, not what GitHub sees: no
// goldens are recorded (the other e2e files hold GitHub's side).
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { request as httpRequest } from "node:http";
import { join } from "node:path";

import {
  cleanup,
  connect,
  currentStatus,
  harness,
  ledgerEvents,
  mention,
  noGoldens,
  reactions,
  runAgentd,
  spawnAgentd,
  startFakeServer,
  stopAll,
  waitFor,
  writeProviders,
} from "./e2e-harness.js";

noGoldens();

/** A request on agentd's control socket (root's on a box); its answer. */
function control(dir: string, body: Record<string, unknown>): Promise<Record<string, any>> {
  return new Promise((resolve, reject) => {
    const req = httpRequest({ socketPath: join(dir, "ctl.sock"), path: "/control", method: "POST" }, (res) => {
      let data = "";
      res.setEncoding("utf8");
      res.on("data", (chunk: string) => (data += chunk));
      res.on("end", () => resolve(JSON.parse(data) as Record<string, any>));
    });
    req.on("error", reject);
    req.end(JSON.stringify(body));
  });
}

const ghCalls = (dir: string): string[] =>
  existsSync(join(dir, "gh-calls.txt")) ? readFileSync(join(dir, "gh-calls.txt"), "utf8").split("\n").filter(Boolean) : [];

test("B1: with no repo host found agentd waits, answers an admin request queued, and a reload that finds one resumes", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  cleanup(t, h, server);
  connect(h, server);
  const found = { "trigger-1": { github: h.github.events }, "repo-host-1": { github: h.github.repoHost } };
  writeProviders(h.svc, { "trigger-1": {}, "repo-host-1": {} });
  mention(h, 1, "/abox");
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.resume();
  await waitFor(() => currentStatus(h).waiting === "repo-host@1" && existsSync(join(h.dir, "ctl.sock")));
  // a retry asked while it waits (abox retry RUN): answered queued, not acted on
  const run = "20261122120000000-0123abcd";
  const queued = await control(h.dir, { verb: "retry", task: { run }, via: "cli" });
  assert.deepEqual([queued.answer, queued.why], ["queued", "agentd waits for repo-host@1, as no repo host is found. It acts on this when one is."]);
  const answered = () => ledgerEvents(h).filter((event) => event.stage === "control" && event.run_id === run);
  const waiting = currentStatus(h);
  assert.equal(waiting.state, "waiting");
  assert.deepEqual(waiting.warnings, ["no repo host is installed (repo-host@1), so agentd starts no work. Add one in Configuration > Extensions or with sudo abox ext add ID"]);
  assert.equal(waiting.sources, undefined);
  assert.deepEqual(answered(), [], "a queued answer writes no line");
  // nothing asked GitHub: no discovery, no identity
  assert.deepEqual(ghCalls(h.dir), []);
  assert.deepEqual(ledgerEvents(h).filter((event) => event.stage === "run_started"), []);
  // the log line reaches the pipe after the status file: wait for it, do not read it once
  const warned = /"level":"warn","msg":"no repo host is installed \(repo-host@1\), so agentd starts no work\. Add one in Configuration > Extensions/;
  await waitFor(() => warned.test(out));
  assert.match(out, warned);

  // the github extension added again: its sockets, then the reload abox sends
  writeProviders(h.svc, found);
  child.kill("SIGHUP");
  await waitFor(() => reactions(h).length > 0 && currentStatus(h).state !== "waiting", 20_000);
  const resumed = currentStatus(h);
  assert.equal(resumed.waiting, undefined);
  assert.equal(resumed.warnings, undefined);
  assert.deepEqual(resumed.repo_host, { name: "github", auth: "token", state: "ok", words: { change: "pull request", changes: "pull requests", short: "PR" } });
  assert.match(out, /"msg":"a repo host is found: agentd stops waiting","provider":"github"/);
  // the request is acted on now: the run is not agentd's
  await waitFor(() => answered().length > 0);
  assert.deepEqual(answered().map((event) => [event.answer, event.why]), [["refused", "The run is not in the ledger, so there is nothing to retry."]]);
});

test("B2: two trigger@1 providers: agentd reads each in its own pass, and one that does not answer leaves the other's work going", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  // slack's socket answers nothing: each of its requests fails at once (transient), and only its pass is cut
  writeProviders(h.svc, {
    "trigger-1": { slack: join(h.dir, "slack.sock"), github: h.github.events },
    "repo-host-1": { github: h.github.repoHost },
  });
  mention(h, 1, "/abox");

  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 0, result.err || result.out);
  assert.match(result.out, /"msg":"an event source did not say who it acts as at startup; it is asked again","provider":"slack"/);
  assert.match(result.out, /"msg":"could not read the work items","source":"slack"/);
  const status = currentStatus(h);
  assert.equal(status.warnings, undefined, "both are read: nothing to warn of");
  assert.deepEqual(Object.keys(status.sources ?? {}).sort(), ["github", "slack"]);
  assert.deepEqual(status.sources?.slack, { state: "ok" }, "found and read; no login while it has not said one");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "run_started")[0]?.source, "github");
});

test("B3: a repo host and no event source: nothing is discovered, the status says so", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" });
  cleanup(t, h, server);
  connect(h, server);
  writeProviders(h.svc, { "repo-host-1": { github: h.github.repoHost } });
  mention(h, 1, "/abox");

  const result = await runAgentd(h.env, ["--once"]);

  assert.equal(result.code, 0, result.err || result.out);
  const status = currentStatus(h);
  assert.equal(status.state, "idle");
  assert.deepEqual(status.warnings, ["no event source is found (trigger@1): agentd discovers no work"]);
  // the repo host was asked who it acts as; no item was read
  assert.deepEqual(ghCalls(h.dir), ["GET /user"]);
  assert.deepEqual(reactions(h), []);
});
