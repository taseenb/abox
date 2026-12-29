// agentd's harness is its provider's: agent-harness@1 on the socket in its providers' folder
// (/run/abox-svc/agent-harness-1/ID.sock on a box), never an OpenCode client of its own. Against the contract's fake
// served on a socket (contracts/agent-harness@1/fake.ts, as an author runs it) agentd starts: its model check is the
// fake's `health` and `models`, its status the fake's version. With no harness found it waits, saying so, as it waits
// for a repo host, and a harness that appears ends the wait. No goldens: the other e2e files hold the run's side.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  PASSWORD,
  cleanup,
  currentStatus,
  harness,
  repoRoot,
  spawnAgentd,
  stopAll,
  waitFor,
  writeProviders,
  type Harness,
} from "./e2e-harness.js";
import { noGoldens } from "./e2e-harness.js";

noGoldens();

const FAKE = join(repoRoot, "contracts", "agent-harness@1", "fake.ts");

/** The contract's fake on `socket`, once it says it listens. */
async function startFake(t: { after: (fn: () => void | Promise<void>) => void }, socket: string): Promise<ChildProcess> {
  const fake = spawn(process.execPath, [FAKE, socket], { stdio: ["ignore", "pipe", "pipe"] });
  let out = "";
  fake.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  fake.stderr?.resume();
  t.after(() => stopAll([fake]));
  await waitFor(() => out.includes(`listening ${socket}`));
  return fake;
}

/** The harness's config with the fake's model. */
function fakeModel(h: Harness): void {
  const config = JSON.parse(readFileSync(join(h.dir, "config.json"), "utf8")) as Record<string, unknown>;
  config.extensions = { ...(config.extensions as object), opencode: { models: { default: "fake/model" } } };
  writeFileSync(join(h.dir, "config.json"), JSON.stringify(config));
}

const providers = (h: Harness, harnesses: Record<string, string>) => ({
  "agent-harness-1": harnesses,
  "trigger-1": { github: h.github.events },
  "repo-host-1": { github: h.github.repoHost },
});

test("H1: agentd starts on the contract's fake harness served on a socket: its model check and its status are the fake's", async (t) => {
  const h = harness();
  cleanup(t, h);
  fakeModel(h);
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  const socket = join(h.dir, "fk.sock");
  await startFake(t, socket);
  writeProviders(h.svc, providers(h, { opencode: socket }));
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.resume();
  await waitFor(() => /"msg":"harness server ready"/.test(out) && currentStatus(h).state === "idle", 20_000);
  assert.match(out, /"msg":"harness server ready".*"version":"1\.0\.0".*"model":"fake\/model"/);
  const status = currentStatus(h);
  assert.equal(status.server?.version, "1.0.0");
  assert.equal(status.waiting, undefined);
  assert.equal(status.model_problem, null);
});

test("H2: with no harness found agentd waits and says so; a harness that appears ends the wait", async (t) => {
  const h = harness();
  cleanup(t, h);
  fakeModel(h);
  h.env.OPENCODE_SERVER_PASSWORD = PASSWORD;
  writeProviders(h.svc, providers(h, {}));
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  procs.push(child);
  let out = "";
  child.stdout?.on("data", (chunk: Buffer) => (out += chunk.toString("utf8")));
  child.stderr?.resume();
  await waitFor(() => currentStatus(h).waiting === "agent-harness@1");
  const waiting = currentStatus(h);
  assert.equal(waiting.state, "waiting");
  assert.deepEqual(waiting.warnings, ["no harness is installed (agent-harness@1), so agentd starts no work. Add one in Configuration > Extensions or with sudo abox ext add ID"]);
  await waitFor(() => /"level":"warn","msg":"no harness is installed/.test(out));

  const socket = join(h.dir, "fk.sock");
  await startFake(t, socket);
  writeProviders(h.svc, providers(h, { opencode: socket }));
  await waitFor(() => /"msg":"harness server ready"/.test(out) && currentStatus(h).waiting === undefined && currentStatus(h).server?.version !== "unknown", 20_000);
  assert.equal(currentStatus(h).server?.version, "1.0.0");
});
