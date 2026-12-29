// The explorer's lane: a question queued on its thread's record, one running a repository across threads, the oldest
// first, a joined question, admission refused by a restart owed, the headroom, the day's cap and the source's back-off
// (never the slots), the waiting reply once, the stop, and never a run in flight; the tree's target (the first there
// is: the task's kept branch, the open change's pushed head in any state, the base).
import { test } from "node:test";
import assert from "node:assert/strict";

import { askExplorer, exploreAdmission, pumpExplorers, stopExplorer } from "../src/daemon/explore.js";
import { pollExplorers } from "../src/daemon/explore-run.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { item } from "./fake-ports.js";
import { MAX_ASKED, MAX_ASKED_TEXT } from "../src/state-explore.js";
import { validateThreads } from "../src/state-threads.js";
import { control, controlBox } from "../src/daemon/control.js";
import { batchIncoming } from "../src/daemon/intents.js";
import { asked, at, BASE_COMMIT, CHANGE_COMMIT, exploreRig, KEPT_COMMIT, START } from "./explore-rig.js";

const entryOf = (r: ReturnType<typeof exploreRig>, thread: string) => r.d.state.data.threads[`fake:${thread}`]?.explore;

test("a question is queued on its thread's record, 👀 on each message, and started as the role explorer with no run in flight", async (t) => {
  const r = exploreRig(t);
  await askExplorer(r.d, at("o/a#1"), [asked(1, "What is the first line of hello.txt?")]);
  assert.equal(entryOf(r, "o/a#1")?.state, "queued");
  assert.deepEqual(r.io.events.acks, ["fake:c1"]);
  await pumpExplorers(r.d);
  const entry = entryOf(r, "o/a#1");
  assert.equal(entry?.state, "running");
  assert.deepEqual(r.harness.creates.map(({ role, model }) => ({ role, model })), [{ role: "explorer", model: "p/explore" }]);
  assert.match(r.harness.creates[0]!.directory, /o__a@explore$/);
  assert.deepEqual(r.workspace.prepared, [{ repo: "o/a", mode: "explore", target: "refs/remotes/origin/main" }]);
  assert.deepEqual(entry?.run?.target, { ref: "refs/remotes/origin/main", commit: BASE_COMMIT });
  assert.equal(r.harness.prompts.length, 1);
  assert.match(r.harness.prompts[0]!.text, /What is the first line of hello\.txt\?/);
  assert.equal(r.d.store.list().length, 0, "the explorer is never a run in flight");
  const started = r.ledger.find((line) => line.stage === "explore_started");
  assert.equal(started?.model, "p/explore");
  assert.equal(JSON.stringify(started).includes("hello.txt"), false, "the ledger never holds the text");
});

test("one explorer a repository across threads, the oldest first; another repository's runs beside it; no waiting reply", async (t) => {
  const r = exploreRig(t);
  await askExplorer(r.d, at("o/a#1"), [asked(1, "first?")]);
  r.clock.now += 1000;
  await askExplorer(r.d, at("o/a#2"), [asked(2, "second?")]);
  r.clock.now += 1000;
  await askExplorer(r.d, at("o/a#3"), [asked(3, "third?")]);
  await askExplorer(r.d, at("o/b#1"), [asked(4, "other repo?")]);
  assert.equal(r.io.events.replies.length, 0, "a queued question is not told so");
  await pumpExplorers(r.d);
  assert.deepEqual([entryOf(r, "o/a#1")?.state, entryOf(r, "o/a#2")?.state, entryOf(r, "o/a#3")?.state, entryOf(r, "o/b#1")?.state], ["running", "queued", "queued", "running"]);
  // the first answered: the next one of its repository starts, and is not told again
  r.answer(entryOf(r, "o/a#1")!.run!.session_id, "It is `hello`.");
  await pollExplorers(r.d);
  await pumpExplorers(r.d);
  assert.deepEqual(r.logs.filter((line) => line.level === "warn"), []);
  assert.equal(entryOf(r, "o/a#1"), undefined);
  assert.equal(entryOf(r, "o/a#2")?.state, "running");
  await askExplorer(r.d, at("o/a#3"), [asked(5, "still there?")]);
  assert.equal(r.io.events.replies.filter((reply) => reply.text.startsWith("abox is answering another question")).length, 0);
  assert.deepEqual(entryOf(r, "o/a#3")?.asked.map((message) => message.text), ["third?", "still there?"], "a new question on a queued one joins it");
});

test("a message asked while the thread's explorer runs is its next question, queued when the answer is posted", async (t) => {
  const r = exploreRig(t);
  await askExplorer(r.d, at("o/a#1"), [asked(1, "first?")]);
  await pumpExplorers(r.d);
  await askExplorer(r.d, at("o/a#1"), [asked(2, "and then?")]);
  assert.deepEqual(entryOf(r, "o/a#1")?.next?.map((message) => message.text), ["and then?"]);
  r.answer(entryOf(r, "o/a#1")!.run!.session_id, "One.");
  await pollExplorers(r.d);
  assert.equal(entryOf(r, "o/a#1")?.state, "queued");
  assert.deepEqual(entryOf(r, "o/a#1")?.asked.map((message) => message.text), ["and then?"]);
});

test("the asked messages are capped: 5, each cut at 4,000 characters, masked", async (t) => {
  const r = exploreRig(t);
  const many = Array.from({ length: MAX_ASKED + 2 }, (_, n) => asked(n + 1, n === 0 ? "x".repeat(MAX_ASKED_TEXT + 50) : `q${n}`));
  await askExplorer(r.d, at("o/a#1"), many);
  const entry = entryOf(r, "o/a#1")!;
  assert.equal(entry.asked.length, MAX_ASKED);
  assert.equal(entry.asked[0]!.text.length, MAX_ASKED_TEXT);
});

test("questions past the cap get no 👀, and the thread one reply for each batch the cap cut", async (t) => {
  const r = exploreRig(t);
  const FULL = `abox holds ${MAX_ASKED} questions here at a time. Ask this again after the answers.\n\n<sub>abox · reply</sub>`;
  await askExplorer(r.d, at("o/a#1"), Array.from({ length: MAX_ASKED - 1 }, (_, n) => asked(n + 1, `q${n + 1}?`)));
  await askExplorer(r.d, at("o/a#1"), [asked(5, "q5?"), asked(6, "q6?"), asked(7, "q7?")]);
  assert.deepEqual(entryOf(r, "o/a#1")?.asked.map((message) => message.text), ["q1?", "q2?", "q3?", "q4?", "q5?"]);
  assert.deepEqual(r.io.events.acks, ["fake:c1", "fake:c2", "fake:c3", "fake:c4", "fake:c5"], "no 👀 on the two left out");
  assert.deepEqual(r.io.events.replies.map((reply) => [reply.thread, reply.reply_to, reply.text]), [["o/a#1", "issue:7", FULL]], "one reply for the batch");
  // a later batch the cap cuts whole: told again, nothing kept, no 👀
  await askExplorer(r.d, at("o/a#1"), [asked(8, "q8?")]);
  assert.equal(r.io.events.replies.length, 2);
  assert.equal(r.io.events.acks.length, MAX_ASKED);
  assert.equal(entryOf(r, "o/a#1")?.asked.length, MAX_ASKED);
});

test("questions the byte cap left out are told the bytes' words, not the count's", async (t) => {
  const r = exploreRig(t);
  const BYTES = "abox holds 16 KiB of question text here at a time. Ask this again after the answers.\n\n<sub>abox · reply</sub>";
  // four of 4,000 characters fill 16,000 bytes: a fifth of 400 is past 16 KiB, with four held
  await askExplorer(r.d, at("o/a#1"), [...Array.from({ length: 4 }, (_, n) => asked(n + 1, "x".repeat(MAX_ASKED_TEXT))), asked(5, "y".repeat(400))]);
  assert.equal(entryOf(r, "o/a#1")?.asked.length, 4);
  // two of 3,000 CJK characters (9,000 bytes each): the second is left out, one held
  await askExplorer(r.d, at("o/a#2"), [asked(6, "字".repeat(3_000)), asked(7, "字".repeat(3_000))]);
  assert.equal(entryOf(r, "o/a#2")?.asked.length, 1);
  assert.deepEqual(r.io.events.replies.map((reply) => [reply.thread, reply.reply_to, reply.text]), [["o/a#1", "issue:5", BYTES], ["o/a#2", "issue:7", BYTES]]);
});

test("admission: a restart owed, the headroom, the day's cap and the source's back-off hold it; the slots never do", async (t) => {
  const r = exploreRig(t);
  assert.equal(exploreAdmission(r.d, "fake"), null);
  const owed = r.d as unknown as { restartOwed: () => unknown };
  const before = owed.restartOwed;
  owed.restartOwed = () => ({ unit: "harness" });
  assert.equal(exploreAdmission(r.d, "fake"), "restart-owed");
  owed.restartOwed = before;
  r.d.capacity.headroom = { memAvailable: () => 0, diskFree: () => null, need: { memory: 1, disk: 1 } } as never;
  assert.equal(exploreAdmission(r.d, "fake"), "memory");
  r.d.capacity.headroom = null;
  // the day's cap: room for one explorer's bound ($0.50)
  r.d.state.data.spend[new Date(START).toISOString().slice(0, 10)] = 14.6;
  assert.equal(exploreAdmission(r.d, "fake"), "budget");
  await askExplorer(r.d, at("o/a#1"), [asked(1, "q?")]);
  await pumpExplorers(r.d);
  assert.equal(entryOf(r, "o/a#1")?.state, "queued", "held, still queued");
  r.d.state.data.spend = {};
  // a full run slot does not hold it
  r.d.store.save({ run_id: "run-1", source: "fake", thread: "o/a#9", repo: "o/a", slot: 0 } as never);
  assert.equal(exploreAdmission(r.d, "fake"), null);
});

test("a stop drops a queued question, and interrupts and releases a running one; a stop with none holds nothing", async (t) => {
  const r = exploreRig(t);
  await askExplorer(r.d, at("o/a#1"), [asked(1, "a?")]);
  await askExplorer(r.d, at("o/a#2"), [asked(2, "b?")]);
  await pumpExplorers(r.d);
  assert.equal(await stopExplorer(r.d, at("o/a#2")), true);
  assert.equal(entryOf(r, "o/a#2"), undefined);
  const session = entryOf(r, "o/a#1")!.run!.session_id;
  assert.equal(await stopExplorer(r.d, at("o/a#1")), true);
  assert.equal(entryOf(r, "o/a#1"), undefined);
  assert.deepEqual(r.harness.interrupts, [session]);
  assert.deepEqual(r.workspace.released, ["o/a"]);
  assert.equal(r.ledger.find((line) => line.stage === "explore_finished")?.outcome, "stopped");
  assert.equal(r.io.events.replies.some((reply) => reply.text.includes("could not answer")), false, "a stop posts no failure");
  assert.equal(await stopExplorer(r.d, at("o/a#3")), false);
});

test("a /abox stop that stopped only a question says so in one line, the person named", async (t) => {
  const r = exploreRig(t);
  r.io.events.threads.set("o/a#1", { title: "Q", body: "", url: "https://example.invalid/1", author: "alice", labels: [], comments: [], open: true, number: 1 });
  await askExplorer(r.d, at("o/a#1"), [asked(1, "first?")]);
  r.io.events.push(item("o/a", 1, 9, "stop"));
  await discoverMentions(r.d, r.d.config.repos);
  assert.equal(entryOf(r, "o/a#1"), undefined, "the question dropped");
  assert.deepEqual(r.io.events.replies.map((reply) => [reply.thread, reply.text]), [["o/a#1", "@alice Stopped answering the question.\n\n<sub>abox · reply</sub>"]]);
});

test("the record's explore at a load: a malformed one goes, a running one with no valid run goes", () => {
  const message = asked(1, "q?");
  const threads = validateThreads({
    "fake:o/a#1": { state: "done", rounds: 1, explore: { state: "queued", repo: "o/a", asked: [message], at: message.at, attempts: 0 } },
    "fake:o/a#2": { state: "done", rounds: 1, explore: { state: "running", repo: "o/a", asked: [message], at: message.at, attempts: 1 } },
    "fake:o/a#3": { state: "done", rounds: 1, explore: { state: "queued", repo: "o/a", asked: [], at: message.at, attempts: 0 } },
    "fake:o/a#4": { state: "done", rounds: 1, explore: { state: "lost", repo: "o/a", asked: [message], at: message.at, attempts: 0 } },
  });
  assert.equal(threads["fake:o/a#1"]?.explore?.state, "queued");
  assert.deepEqual([threads["fake:o/a#2"]?.explore, threads["fake:o/a#3"]?.explore, threads["fake:o/a#4"]?.explore], [undefined, undefined, undefined]);
});

/** Asks one question on `thread`, sets its record up, starts and answers it: the tree's target, the helper's call, the prompt. */
function startedIn(r: ReturnType<typeof exploreRig>) {
  const recordOf = (thread: string) => r.d.state.data.threads[`fake:${thread}`]!;
  return async (thread: string, setUp: (record: ReturnType<typeof recordOf>) => void) => {
    await askExplorer(r.d, at(thread), [asked(1, "What did the task change?")]);
    setUp(recordOf(thread));
    await pumpExplorers(r.d);
    const entry = entryOf(r, thread)!;
    const prompt = r.harness.prompts.at(-1)!.text;
    r.answer(entry.run!.session_id, "Done.");
    await pollExplorers(r.d);
    return { target: entry.run!.target, prepared: r.workspace.prepared.at(-1), prompt };
  };
}

const CHANGE = (n: number, repo = "o/a") => ({ repo, branch: `agent/${n}-change`, change: `https://example.invalid/${repo}/pull/${n}` });

test("a paused task's question reads its kept branch, before its open change; with none, or the branch gone, the base", async (t) => {
  const r = exploreRig(t);
  r.workspace.keptHeads.set("agent/1-kept", KEPT_COMMIT);
  const started = startedIn(r);
  // paused with kept work: the helper asked for the branch, the tree on its head, the prompt names it
  const paused = await started("o/a#1", (record) => Object.assign(record, { state: "paused", kept: [{ repo: "o/b", branch: "agent/1-other", base: BASE_COMMIT }, { repo: "o/a", branch: "agent/1-kept", base: BASE_COMMIT }] }));
  assert.deepEqual(paused.prepared, { repo: "o/a", mode: "explore", target: "refs/remotes/origin/main", kept: "agent/1-kept" });
  assert.deepEqual(paused.target, { ref: "refs/heads/agent/1-kept", commit: KEPT_COMMIT });
  assert.match(paused.prompt, /kept on branch `agent\/1-kept`, at commit cccccccccccc\./);
  // paused with kept work and an open change: the kept branch (the newest work), the change's head the helper's fallback
  const both = await started("o/a#2", (record) => Object.assign(record, { state: "paused", changes: [CHANGE(2)], kept: [{ repo: "o/a", branch: "agent/1-kept", base: BASE_COMMIT }] }));
  assert.deepEqual(both.prepared, { repo: "o/a", mode: "explore", target: "refs/remotes/origin/agent/2-change", kept: "agent/1-kept" });
  assert.deepEqual(both.target, { ref: "refs/heads/agent/1-kept", commit: KEPT_COMMIT });
  assert.match(both.prompt, /State: paused\nChange: https:\/\/example\.invalid\/o\/a\/pull\/2/);
  // a kept branch the clone does not hold: the base, as with no kept work
  const gone = await started("o/a#3", (record) => Object.assign(record, { state: "blocked", kept: [{ repo: "o/a", branch: "agent/3-gone", base: BASE_COMMIT }] }));
  assert.deepEqual(gone.prepared, { repo: "o/a", mode: "explore", target: "refs/remotes/origin/main", kept: "agent/3-gone" });
  assert.deepEqual(gone.target, { ref: "refs/remotes/origin/main", commit: BASE_COMMIT });
  assert.match(gone.prompt, /The base branch `main` at commit aaaaaaaaaaaa\./);
  const none = await started("o/b#1", (record) => Object.assign(record, { state: "paused" }));
  assert.deepEqual(none.prepared, { repo: "o/b", mode: "explore", target: "refs/remotes/origin/main" });
  assert.deepEqual(r.logs.filter((line) => line.level === "warn"), []);
});

test("the open change's pushed head in any state: a phase, a gate, a correction, review; a project reads its issue repository's; a closed one the base", async (t) => {
  const r = exploreRig(t);
  const started = startedIn(r);
  const onChange = (n: number, result: Awaited<ReturnType<typeof started>>) => {
    assert.deepEqual(result.prepared, { repo: "o/a", mode: "explore", target: `refs/remotes/origin/agent/${n}-change` });
    assert.deepEqual(result.target, { ref: `refs/remotes/origin/agent/${n}-change`, commit: CHANGE_COMMIT });
    assert.match(result.prompt, new RegExp(`The open change's pushed head, branch \`agent/${n}-change\` \\(https://example\\.invalid/o/a/pull/${n}\\), at commit b{12}\\. Work that a running build, phase or correction has not pushed yet is not in it\\.`));
  };
  // a phase: the task works, its run in flight on the draft's branch
  r.d.store.save({ run_id: "run-1", source: "fake", thread: "o/a#1", repo: "o/a", slot: 0, phase: "building" } as never);
  const phase = await started("o/a#1", (record) => Object.assign(record, { state: "working", changes: [CHANGE(1)] }));
  onChange(1, phase);
  assert.match(phase.prompt, /State: working\nPhase: building\nChange: https:\/\/example\.invalid\/o\/a\/pull\/1/);
  // a gate: the task waits for approval
  onChange(2, await started("o/a#2", (record) => Object.assign(record, { state: "waiting", on: "approval", changes: [CHANGE(2)] })));
  // a correction: its run in flight
  r.d.store.save({ run_id: "run-3", source: "fake", thread: "o/a#3", repo: "o/a", slot: 0, phase: "correcting" } as never);
  const correction = await started("o/a#3", (record) => Object.assign(record, { state: "working", changes: [CHANGE(3)] }));
  onChange(3, correction);
  assert.match(correction.prompt, /Phase: correcting/);
  onChange(1, await started("o/a#1", (record) => Object.assign(record, { state: "review", changes: [CHANGE(1)] })));
  // a project task: the issue's repository's change, never another member's
  onChange(2, await started("o/a#2", (record) => Object.assign(record, { state: "working", changes: [CHANGE(7, "o/b"), CHANGE(2)] })));
  // a closed change: the base
  const closed = await started("o/a#3", (record) => Object.assign(record, { state: "review", changes: [{ ...CHANGE(3), ended: { state: "closed", at: "2026-12-18T11:00:00Z" } }] }));
  assert.deepEqual(closed.prepared, { repo: "o/a", mode: "explore", target: "refs/remotes/origin/main" });
  assert.deepEqual(closed.target, { ref: "refs/remotes/origin/main", commit: BASE_COMMIT });
  assert.doesNotMatch(closed.prompt, /Change: /);
  assert.deepEqual(r.logs.filter((line) => line.level === "warn"), []);
});

test("with no run, the explorer runs on the harness the task's last run started on, with its explorer model", async (t) => {
  const r = exploreRig(t);
  const used: string[] = [];
  r.d.defaultHarness = "opencode";
  r.d.runtimeOf = (id: string) => {
    used.push(id);
    return r.d.runtime;
  };
  (r.d.config as unknown as Record<string, unknown>).harnesses = { "claude-code": { model: "q/n", small_model: "q/n", roles: { explorer: "q/explore" } } };
  await askExplorer(r.d, at("o/a#1"), [asked(1, "What is the first line of hello.txt?")]);
  r.d.state.data.threads["fake:o/a#1"]!.harness = "claude-code";
  await pumpExplorers(r.d);
  assert.deepEqual(r.harness.creates.map(({ role, model }) => ({ role, model })), [{ role: "explorer", model: "q/explore" }]);
  assert.ok(used.includes("claude-code"), "its client");
  assert.equal(r.ledger.find((line) => line.stage === "explore_started")?.harness, "claude-code");
});

test("an admin's stop of a question says so on the thread too; a disabled repository's request gets the disabled words", async (t) => {
  const r = exploreRig(t);
  r.io.events.threads.set("o/a#1", { title: "Q", body: "", url: "https://example.invalid/1", author: "alice", labels: [], comments: [], open: true, number: 1 });
  await askExplorer(r.d, at("o/a#1"), [asked(1, "first?")]);
  const answer = await controlBox(r.d, { verb: "stop", task: { source: "fake", thread: "o/a#1" }, by: { via: "cli" } });
  assert.deepEqual([answer?.answer, answer?.why], ["accepted", "Stopped answering the question."]);
  assert.deepEqual(r.io.events.replies.map((reply) => [reply.thread, reply.text]), [["o/a#1", "Stopped answering the question.\n\n<sub>abox · reply</sub>"]]);

  r.d.config.repos[0]!.enabled = false;
  const message = { by: "alice", at: new Date(START).toISOString(), text: "go on", item: "c9", reply_to: "issue:1", got: new Date(START).toISOString() };
  const refused = await control(r.d, { verb: "stop", task: at("o/a#1"), by: { via: "source" }, incoming: batchIncoming(at("o/a#1"), "o/a", [message]) });
  assert.deepEqual([refused.answer, refused.why], ["refused", "`o/a` is disabled on this box; an admin enables it with `sudo abox repos set o/a --enabled true`."]);
});

test("a round's and a confirmation's unknown fields are dropped at a load", () => {
  const threads = validateThreads({
    "fake:o/a#1": {
      state: "waiting", rounds: 1, on: "answers", round: { n: 1, open: [2], at: new Date(START).toISOString(), by: "lead", extra: true },
      confirm: { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: new Date(START).toISOString(), from: "review", text: "x", extra: true },
    },
  });
  const record = threads["fake:o/a#1"]!;
  assert.deepEqual(record.round, { n: 1, open: [2], at: new Date(START).toISOString(), by: "lead" });
  assert.deepEqual(record.confirm, { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: new Date(START).toISOString(), from: "review", text: "x" });
});

test("a question the day's cap holds is told so once, in the day cap's words, over passes still at the cap", async (t) => {
  const r = exploreRig(t);
  r.d.state.data.spend[new Date(START).toISOString().slice(0, 10)] = 14.6;
  await askExplorer(r.d, at("o/a#1"), [asked(1, "q?")]);
  await pumpExplorers(r.d);
  assert.equal(entryOf(r, "o/a#1")?.capped, true, "the record keeps that it was told");
  await pumpExplorers(r.d);
  assert.equal(entryOf(r, "o/a#1")?.state, "queued");
  assert.equal(r.io.events.replies.length, 1, "one reply, not one a pass");
  assert.match(r.io.events.replies[0]!.text, /spent today \(UTC\)\. abox answers this question after the budget resets at 00:00 UTC\./u);
});
