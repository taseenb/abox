// e2e:contracts: the core on the three contracts' own fakes alone (e2e-contracts-rig.ts): trigger@1's, repo-host@1's
// and agent-harness@1's, never GitHub's server or a harness's adapter. NEU1: a thread id with no number (`acme/api!7`),
// a source that calls its threads "tickets" and a host that calls its changes "merge requests"; the replies name the
// providers' words, never GitHub's. NEU2: the same thread to its merged change: the harness writes the file, the core
// pushes it and opens the change, the host merges it, the thread is done and runs no more.
import { test } from "node:test";
import assert from "node:assert/strict";

import type { FakeEventsSeed } from "../../contracts/trigger@1/fake.ts";
import type { FakeRepoHostSeed } from "../../contracts/repo-host@1/fake.ts";
import { agentdBuilt, contractsRig, currentState, implement, originFile, REPO, runUntil } from "./e2e-contracts-rig.js";

agentdBuilt();

const THREAD = "acme/api!7";

const TICKET: FakeEventsSeed = {
  name: "forge",
  login: "forge-bot",
  words: { thread: "ticket", threads: "tickets" },
  items: [
    {
      id: "note-a",
      source: "forge",
      thread: THREAD,
      thread_short: "api-seven",
      kind: "command",
      text: "Create feature.txt containing the word implemented.",
      person: { id: "u-alice", name: "alice" },
      reply_to: THREAD,
      repo: REPO,
      at: new Date().toISOString(),
    },
  ],
  threads: {
    [THREAD]: {
      title: "Add a feature",
      body: "Create feature.txt containing the word implemented.",
      url: "https://forge.example.invalid/acme/api/tickets/seven",
      author: "alice",
      labels: [],
      comments: [],
      open: true,
    },
  },
};

const MERGE_REQUESTS: FakeRepoHostSeed = {
  repos: [{ slug: REPO, default_branch: "main", can_push: true, private: false, files: {} }],
  health: { auth: "token", login: "forge-bot", words: { change: "merge request", changes: "merge requests", short: "MR" } },
};

const repliesOn = (rig: { events: { replies: Array<{ thread: string; text: string }> } }): string[] =>
  rig.events.replies.filter((r) => r.thread === THREAD).map((r) => r.text);

test("NEU1: a ticket runs to its merge request on the contracts' fakes; the replies say ticket and merge request, never issue or pull request", async (t) => {
  const rig = await contractsRig(t, { events: TICKET, host: MERGE_REQUESTS });

  await runUntil(rig, () => currentState(rig).active === null && rig.host.heldChanges.size > 0, 14);

  assert.equal(rig.host.heldChanges.size, 1, JSON.stringify(rig.events.replies));
  const texts = repliesOn(rig);
  assert.ok(texts.length > 0, "no reply on the ticket");
  const all = texts.join("\n---\n");
  assert.match(all, /Draft MR \[/, all);
  assert.doesNotMatch(all, /\bissues?\b|pull request|\bPR\b/i, all);
});

test("NEU2: the harness's change reaches the host, merged there: the ticket is done, its reply says so, and it runs no more", async (t) => {
  const rig = await contractsRig(t, { events: TICKET, host: MERGE_REQUESTS, harness: { work: implement({ "feature.txt": "implemented\n" }) } });

  await runUntil(rig, () => currentState(rig).active === null && rig.host.heldChanges.size > 0, 14);
  const [change] = [...rig.host.heldChanges.values()];
  assert.ok(change, JSON.stringify(rig.events.replies));
  assert.equal(change.state, "open");
  // the lead's file, as the harness fake wrote it in its worktree, is on the change's branch in the origin
  assert.equal(originFile(rig, change.head, "feature.txt"), "implemented\n");
  assert.deepEqual(
    rig.harness.prompts.map((p) => rig.harness.heldSessions.get(p.id)?.role),
    ["triage", "lead"],
    "one triage, one lead",
  );
  const key = `forge:${THREAD}`;
  assert.equal(currentState(rig).threads?.[key]?.completed, undefined);

  // the host merges it
  const at = new Date().toISOString();
  Object.assign(change, { state: "merged", merged_at: at, updated_at: at });
  await runUntil(rig, () => currentState(rig).threads?.[key]?.completed?.state === "merged", 8);

  const record = currentState(rig).threads?.[key];
  assert.equal(record?.completed?.state, "merged", JSON.stringify(record));
  assert.equal(record?.completed?.change, change.id);
  const states = rig.events.statuses.filter((s) => s.thread === THREAD).map((s) => s.state);
  assert.equal(states.at(-1), "done", states.join(" "));
  // no verdict and no status: the source shows the merge itself
  const merged = repliesOn(rig).join("\n");
  assert.doesNotMatch(merged, /🤖 \*\*abox\*\*|was merged|No further work/, merged);

  // a later pass starts nothing on it
  const prompts = rig.harness.prompts.length;
  await runUntil(rig, () => false, 2);
  assert.equal(rig.harness.prompts.length, prompts);
  assert.equal(currentState(rig).active, null);
});
