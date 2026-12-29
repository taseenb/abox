// e2e:two-sources: two event sources beside one repo host. A chat-like source (the contract's fake,
// contracts/trigger@1/fake.ts, as `chat`, with its own threads) sits beside GitHub's (the github extension's server over
// the fake gh), which is also the repo host. An item from the chat with a repository starts a run on it; the change is
// reported on the chat thread with the host's link; a review comment on GitHub's pull request corrects it, answered on
// the chat thread (where the work was asked). One agentd run.
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";

import { fakeEvents, ROUTES as EVENT_ROUTES } from "../../contracts/trigger@1/fake.ts";
import {
  CORRECTION_TURNS,
  cleanup,
  connect,
  currentState,
  deliveredPrs,
  harness,
  ledgerEvents,
  mention,
  noGoldens,
  pullComments,
  runUntil,
  serveContract,
  startFakeServer,
  writeProviders,
} from "./e2e-harness.js";

noGoldens();

const THREAD = "C042/1700000000.0001";

test("TWO1: a chat item runs on the box's repository, its change reported on the chat thread; a review on the pull request corrects it", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadPolls: 2, leadTurns: CORRECTION_TURNS });
  cleanup(t, h, server);
  connect(h, server);

  const chat = fakeEvents({
    name: "chat",
    login: "chat-bot",
    items: [
      {
        id: "msg-1",
        source: "chat",
        thread: THREAD,
        thread_short: "c042-0001",
        kind: "command",
        text: "Create feature.txt containing the word implemented.",
        person: { id: "U-ALICE", name: "alice" },
        reply_to: THREAD,
        repo: "o/r",
        at: new Date().toISOString(),
      },
    ],
    threads: {
      [THREAD]: {
        title: "Add a feature",
        body: "Create feature.txt containing the word implemented.",
        url: "https://chat.example.invalid/archives/C042/p1700000000",
        author: "alice",
        labels: [],
        comments: [],
        open: true,
      },
    },
  });
  const listening = await serveContract(join(h.dir, "ch.sock"), EVENT_ROUTES, chat, new Set(["retry", "repos", "threads"]));
  t.after(() => {
    listening.closeAllConnections();
    listening.close();
  });
  writeProviders(h.svc, {
    "trigger-1": { github: h.github.events, chat: join(h.dir, "ch.sock") },
    "repo-host-1": { github: h.github.repoHost },
  });

  await runUntil(h, () => currentState(h).active === null && deliveredPrs(h) > 0, 14);

  assert.equal(deliveredPrs(h), 1, JSON.stringify(chat.replies));
  const started = ledgerEvents(h).filter((event) => event.stage === "run_started");
  assert.deepEqual(started.map((event) => [event.source, event.thread, event.repo]), [["chat", THREAD, "o/r"]]);
  // the result on the chat thread names the change by the host's link
  const result = chat.replies.filter((reply) => reply.thread === THREAD).map((reply) => reply.text).join("\n---\n");
  assert.match(result, /https:\/\/github\.com\/o\/r\/pull\/101/, result);

  // a review comment on the pull request (GitHub's: the host's source) corrects the chat's change: the chat thread
  // recorded the change, so the item is that thread's, and the correction's replies go there, naming the reviewer and
  // the change; the pull request gets the pushed commit only.
  await t.test("TWO1b: a review on the pull request corrects the chat's change, answered on the chat thread", async () => {
    const before = pullComments(h);
    const said = chat.replies.length;
    mention(h, 101, "/abox please append a corrected line", { author: "bob" });
    await runUntil(h, () => currentState(h).active?.correction === true, 4);
    const active = currentState(h).active;
    assert.equal(active?.change, "o/r#101", JSON.stringify(active));
    assert.deepEqual([active?.source, active?.thread], ["chat", THREAD]);
    const answered = (): string => chat.replies.slice(said).filter((reply) => reply.thread === THREAD).map((reply) => reply.text).join("\n---\n");
    await runUntil(h, () => currentState(h).active === null && answered().includes("abox · correction"), 12);
    assert.match(answered(), /Tests passed: /);
    assert.match(answered(), /> @bob on o\/r#101: please append a corrected line/);
    assert.equal(pullComments(h), before, "nothing is said on the pull request");
    assert.equal(deliveredPrs(h), 1, "the correction pushes onto the same change");
  });
});
