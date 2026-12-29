// e2e:contracts-chat: trigger@1 played by a chat-style source on the contracts' fakes alone
// (e2e-contracts-rig.ts): its signals name no repository, only their channel, which the config's bindings link to one;
// it pushes (its health says `push`), so agentd keeps one `items` open and a signal is taken as it comes. agentd runs
// live here (a pump works only so), stopped at each test's end. CHAT1: a command runs to its draft change. CHAT2: a
// bare `stop` on the same thread stops the run in flight.
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { setTimeout as sleep } from "node:timers/promises";

import type { FakeEventsSeed, FakeItem } from "../../contracts/trigger@1/fake.ts";
import type { FakeRepoHostSeed } from "../../contracts/repo-host@1/fake.ts";
import { agentdBuild } from "./e2e-build.js";
import { agentdBuilt, contractsRig, currentState, originFile, REPO, type ContractsRig } from "./e2e-contracts-rig.js";

agentdBuilt();

const THREAD = "C1/1700000000.000100";

const CHAT: FakeEventsSeed = {
  name: "chat",
  login: "chat-bot",
  push: true,
  // a chat has no `reopen` (trigger@1's optional operation)
  reopen: false,
  threads: {
    [THREAD]: {
      title: "Add a feature",
      body: "Create feature.txt containing the word implemented.",
      url: "https://chat.example.invalid/C1/1700000000.000100",
      author: "alice",
      labels: [],
      comments: [],
      open: true,
    },
  },
};

const HOST: FakeRepoHostSeed = {
  repos: [{ slug: REPO, default_branch: "main", can_push: true, private: false, files: {} }],
  health: { auth: "token", login: "chat-bot" },
};

/** A message said on the chat thread: no repository, its channel. */
function said(id: string, text: string): FakeItem {
  return {
    id, source: "chat", thread: THREAD, thread_short: "c1-1700000000-000100", kind: "command", text,
    person: { id: "u-alice", name: "alice" }, reply_to: THREAD, channel: "C1", at: new Date().toISOString(), ref: id,
  };
}

/** agentd live (not one tick); `stop` sends SIGTERM and waits for its exit (SIGKILL past 30 s). */
function live(rig: ContractsRig): { stop: () => Promise<{ code: number | null; log: string }> } {
  const child = spawn(process.execPath, [agentdBuild], { env: rig.env, stdio: ["ignore", "pipe", "pipe"] });
  let log = "";
  child.stdout.on("data", (chunk: Buffer) => void (log += chunk.toString()));
  child.stderr.on("data", (chunk: Buffer) => void (log += chunk.toString()));
  const exited = new Promise<number | null>((resolve) => child.on("exit", (code) => resolve(code)));
  return {
    stop: async () => {
      child.kill("SIGTERM");
      const code = await Promise.race([exited, sleep(30_000).then(() => (child.kill("SIGKILL"), -1))]);
      if (process.env.DEBUG_E2E) process.stderr.write(`--- agentd (live) ---\n${log}\n`);
      return { code, log };
    },
  };
}

async function until(predicate: () => boolean, seconds: number, what: string, log: () => string = () => ""): Promise<void> {
  const end = Date.now() + seconds * 1000;
  while (!predicate()) {
    if (Date.now() > end) assert.fail(`no ${what} within ${seconds} s\n${log()}`);
    await sleep(50);
  }
}

const pushedReads = (rig: ContractsRig): number => rig.events.calls.filter((c) => c.op === "items" && c.arg.wait === "25").length;

test("CHAT1: a chat's command, its channel bound to the repository, runs to its draft change; the source is read by one open items", async (t) => {
  const rig = await contractsRig(t, { provider: "chat", events: CHAT, host: HOST, bindings: [{ source: "chat", channel: "C1", repo: REPO }] });
  const agentd = live(rig);
  try {
    // the pump's ask is open before the signal comes: the signal answers it
    await until(() => pushedReads(rig) > 0, 20, "open items (wait 25)");
    rig.events.push(said("m1", "Create feature.txt containing the word implemented."));
    await until(() => rig.host.heldChanges.size > 0 && currentState(rig).active === null, 60, "draft change", () => JSON.stringify(rig.events.replies));
  } finally {
    const { code } = await agentd.stop();
    assert.equal(code, 0, "agentd stops cleanly");
  }
  const [change] = [...rig.host.heldChanges.values()];
  assert.equal(change?.ready, false, "a draft");
  assert.equal(originFile(rig, change?.head ?? "", "feature.txt"), "implemented\n");
  const record = currentState(rig).threads?.[`chat:${THREAD}`];
  assert.equal(record?.repo, REPO, "the binding's repository is the task's");
  assert.ok(rig.events.replies.some((r) => r.thread === THREAD), "replied on the chat thread");
  assert.ok(!rig.events.calls.some((c) => c.op === "items" && c.arg.wait === "0" && c.arg.limit === undefined), "never polled: the pump reads it");
});

test("CHAT2: a bare stop on the chat thread stops the run in flight", async (t) => {
  // the triage's session stays busy: the run is in flight until stopped
  const rig = await contractsRig(t, {
    provider: "chat", events: CHAT, host: HOST, harness: { busyPolls: 1_000_000 }, bindings: [{ source: "chat", channel: "C1", repo: REPO }],
  });
  const agentd = live(rig);
  try {
    await until(() => pushedReads(rig) > 0, 20, "open items (wait 25)");
    rig.events.push(said("m1", "Create feature.txt containing the word implemented."));
    await until(() => currentState(rig).active !== null, 30, "a run in flight", () => JSON.stringify(rig.events.replies));
    rig.events.push(said("m2", "stop"));
    await until(() => currentState(rig).active === null, 30, "the run stopped", () => JSON.stringify(rig.events.replies));
  } finally {
    await agentd.stop();
  }
  assert.equal(rig.host.heldChanges.size, 0, "no change");
  const texts = rig.events.replies.filter((r) => r.thread === THREAD).map((r) => r.text).join("\n---\n");
  assert.match(texts, /stopped/i, texts);
});
