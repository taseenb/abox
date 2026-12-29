// The explorer's poll: its answer posted (masked, cut, once, the follow-up footer), its cost in the
// task's budget, the day's spend and the ledger (never the text), each bound (time, cost, stall), a permission request,
// a lost session or a new harness instance queued once then failed, and the restart's recovery.
import { test } from "node:test";
import assert from "node:assert/strict";

import { askExplorer, pumpExplorers } from "../src/daemon/explore.js";
import { pollExplorers, recoverExplorers } from "../src/daemon/explore-run.js";
import { asked, at, exploreRig, START, type ExploreRig } from "./explore-rig.js";

const entryOf = (r: ExploreRig, thread = "o/a#1") => r.d.state.data.threads[`fake:${thread}`]?.explore;
const day = new Date(START).toISOString().slice(0, 10);

async function running(r: ExploreRig, thread = "o/a#1"): Promise<string> {
  await askExplorer(r.d, at(thread), [asked(1, "What is the first line of hello.txt?")]);
  await pumpExplorers(r.d);
  return entryOf(r, thread)!.run!.session_id;
}

/** The failures' replies, each checked for its footer (`reply`) and given without it. */
const failures = (r: ExploreRig): string[] => r.io.events.replies.filter((reply) => reply.text.startsWith("abox could not answer this")).map((reply) => {
  assert.ok(reply.text.endsWith("\n\n<sub>abox · reply</sub>"), reply.text);
  return reply.text.slice(0, -"\n\n<sub>abox · reply</sub>".length);
});

test("the answer: a reply to the newest message, masked and cut, its footer with its own cost and run, posted once", async (t) => {
  const r = exploreRig(t);
  const id = await running(r);
  const run = entryOf(r)!.run!;
  r.harness.sessions.get(id)!.cost = 0.12;
  r.answer(id, `The first line is \`hello\`.\n\n${"x".repeat(7000)}`);
  await pollExplorers(r.d);
  const posted = r.io.events.replies.filter((reply) => reply.text.includes("abox-answer:"));
  assert.equal(posted.length, 1);
  const text = posted[0]!.text;
  assert.equal(posted[0]!.reply_to, "issue:1");
  assert.match(text, /The first line is `hello`\./);
  assert.ok(text.length < 6600, `cut at 6,000 characters: ${text.length}`);
  // the answer's own cost, not the task's (an explorer is no run of the task)
  assert.ok(text.endsWith(`\n\n<sub>abox · answer · $0.12 · run ${run.run_id.slice(-8)}</sub>\n\n<!-- abox-answer:${run.run_id} -->`), text.slice(-200));
  assert.doesNotMatch(text, /Automated run|\*\*Run:\*\*|\*\*Cost:\*\*|Ask a follow-up/);
  assert.doesNotMatch(text, /start work/);
  assert.equal(entryOf(r), undefined);
  assert.deepEqual(r.workspace.released, ["o/a"]);
  const finished = r.ledger.find((line) => line.stage === "explore_finished");
  assert.deepEqual([finished?.outcome, finished?.cost_usd, finished?.model], ["answered", 0.12, "p/explore"]);
  assert.equal(JSON.stringify(finished).includes("hello"), false, "the ledger never holds the text");
  // its marker is its `once`: a second post (a restart after it) finds it
  const calls = r.io.events.calls.filter((call) => call.op === "reply" && call.arg.once === `<!-- abox-answer:${run.run_id} -->`);
  assert.equal(calls.length, 1);
});

test("an answer goes through the public text: a link outside the repository shows as text", async (t) => {
  const r = exploreRig(t);
  const id = await running(r);
  r.answer(id, "See https://github.com/someone/elsewhere for it.");
  await pollExplorers(r.d);
  const text = r.io.events.replies.find((reply) => reply.text.includes("abox-answer:"))?.text ?? "";
  assert.match(text, /See `https:\/\/github\.com\/someone\/elsewhere` for it\./);
  assert.match(text, /abox-answer:/);
});

test("the cost: what grew goes to the task's budget (else its cost) and the day's spend, once each", async (t) => {
  const r = exploreRig(t);
  r.d.state.data.threads["fake:o/a#1"] = { state: "done", rounds: 1, repo: "o/a", budget: { limit_usd: 2, spent_usd: 0.5 } };
  const id = await running(r);
  r.harness.sessions.get(id)!.cost = 0.1;
  await pollExplorers(r.d);
  r.harness.sessions.get(id)!.cost = 0.25;
  await pollExplorers(r.d);
  await pollExplorers(r.d);
  assert.equal(r.d.state.data.threads["fake:o/a#1"]?.budget?.spent_usd, 0.75);
  assert.equal(r.d.state.data.spend[day], 0.25);
  // a thread with no budget: its cost
  const other = await running(r, "o/b#1");
  r.harness.sessions.get(other)!.cost = 0.2;
  await pollExplorers(r.d);
  assert.equal(r.d.state.data.threads["fake:o/b#1"]?.cost_usd, 0.2);
});

test("the bounds: the time, the cost ($0.50 or the run's cap when lower) and the stall each fail it with one reply", async (t) => {
  for (const bound of ["time", "cost", "low cap", "stall"] as const) {
    const r = exploreRig(t, bound === "low cap" ? { max_cost_per_run_usd: 0.3 } : {});
    const id = await running(r);
    if (bound === "time") r.clock.now += 10 * 60_000;
    if (bound === "cost") r.harness.sessions.get(id)!.cost = 0.5;
    if (bound === "low cap") r.harness.sessions.get(id)!.cost = 0.3;
    if (bound === "stall") {
      r.clock.now += 5 * 60_000;
    }
    await pollExplorers(r.d);
    assert.equal(entryOf(r), undefined, bound);
    assert.deepEqual(r.harness.interrupts, [id], bound);
    const why = {
      time: "it took longer than 10 minutes",
      cost: "it reached its cost bound of $0.50",
      "low cap": "it reached its cost bound of $0.30",
      stall: "it stopped making progress",
    }[bound];
    assert.deepEqual(failures(r), [`abox could not answer this: ${why}. Ask again, or narrow the question.`], bound);
    assert.equal(r.ledger.find((line) => line.stage === "explore_finished")?.outcome, "failed", bound);
    assert.equal(r.d.state.data.threads["fake:o/a#1"]?.state, "idle", `${bound}: the task is untouched`);
  }
});

test("a failure's raw text stays in the box's log: the thread gets a fixed sentence", async (t) => {
  const r = exploreRig(t);
  const id = await running(r);
  const raw = "HTTP 402: @someone quota exceeded for Acme-Corp, see https://example.invalid/x, /home/abox/x acme/private#3";
  Object.assign(r.harness.sessions.get(id)!, { turns: 1, outcome: "failed", state: "idle", error: raw, text: "" });
  await pollExplorers(r.d);
  assert.deepEqual(failures(r), ["abox could not answer this: the model failed (the box's log has the details). Ask again, or narrow the question."]);
  assert.equal(r.logs.find((event) => event.msg === "explorer failed")?.error, raw);
});

test("a pending permission request is rejected and fails the answer", async (t) => {
  const r = exploreRig(t);
  const id = await running(r);
  r.harness.sessions.get(id)!.permissions = 1;
  await pollExplorers(r.d);
  assert.equal(r.harness.sessions.get(id)!.permissions, 0, "rejected");
  assert.deepEqual(failures(r), ["abox could not answer this: it asked for a permission, and abox runs headless. Ask again, or narrow the question."]);
});

test("a lost session is queued again once (it keeps its place), then fails; so is a new harness instance", async (t) => {
  const r = exploreRig(t);
  const first = await running(r);
  r.harness.sessions.get(first)!.lost = true;
  await pollExplorers(r.d);
  assert.equal(entryOf(r)?.state, "queued");
  assert.equal(r.ledger.filter((line) => line.stage === "explore_finished").at(-1)?.outcome, "requeued");
  await pumpExplorers(r.d);
  assert.equal(entryOf(r)?.attempts, 2);
  r.harness.instance = "i2";
  await pollExplorers(r.d);
  assert.equal(entryOf(r), undefined);
  assert.deepEqual(failures(r), ["abox could not answer this: the agent harness restarted. Ask again, or narrow the question."]);
});

test("a restart: a kept session polls on (one wake after a new instance), a lost one is queued again, a left tree goes", async (t) => {
  const r = exploreRig(t);
  const kept = await running(r);
  const lost = await running(r, "o/b#1");
  await askExplorer(r.d, at("o/a#2"), [asked(2, "waiting?")]);
  r.d.state.save();
  r.harness.instance = "i2";
  r.harness.sessions.get(lost)!.lost = true;
  const d = r.restart();
  await recoverExplorers(d);
  const record = (thread: string) => d.state.data.threads[`fake:${thread}`]?.explore;
  assert.equal(record("o/a#1")?.state, "running");
  assert.equal(record("o/a#1")?.run?.instance, "i2");
  assert.deepEqual(r.harness.prompts.filter((prompt) => prompt.wake === true).map((prompt) => prompt.id), [kept]);
  assert.equal(record("o/b#1")?.state, "queued");
  // o/b has none running now: its tree goes; o/a's is in use
  assert.deepEqual(r.workspace.released, ["o/b"]);
  r.answer(kept, "Done.");
  await pollExplorers(d);
  assert.equal(record("o/a#1"), undefined);
});

test("a triage's question answered: the answer is the one comment, nothing edited", async (t) => {
  const r = exploreRig(t);
  r.d.state.data.threads["fake:o/a#1"] = { state: "done", rounds: 1, repo: "o/a" };
  await askExplorer(r.d, at("o/a#1"), [asked(1, "q?")]);
  await pumpExplorers(r.d);
  r.answer(entryOf(r)!.run!.session_id, "A.");
  await pollExplorers(r.d);
  const record = r.d.state.data.threads["fake:o/a#1"];
  assert.equal(record?.state, "done");
  assert.equal(r.io.events.calls.some((call) => call.op === "reply" && call.arg.edit !== undefined), false, "nothing edited");
  assert.equal(r.d.store.list().length, 0);
});

test("an answer whose post fails (not a host back-off) keeps its entry for one more try at the next poll, then goes", async (t) => {
  const r = exploreRig(t);
  const id = await running(r);
  r.answer(id, "The flag is read in `main.go`.");
  const reply = r.io.events.reply.bind(r.io.events);
  let fails = 1;
  r.io.events.reply = async (body) => {
    if (fails-- > 0) throw new Error("the comment was refused");
    return reply(body);
  };
  await pollExplorers(r.d);
  assert.notEqual(entryOf(r), undefined, "kept for the next poll");
  assert.ok(r.logs.some((line) => line.level === "warn" && line.msg === "could not post the explorer's answer; tried again at the next poll"));
  await pollExplorers(r.d);
  assert.equal(r.io.events.replies.filter((one) => one.text.includes("abox-answer:")).length, 1, "posted at the next poll");
  assert.equal(entryOf(r), undefined);

  const lost = exploreRig(t);
  const other = await running(lost);
  lost.answer(other, "x");
  lost.io.events.reply = async () => {
    throw new Error("the comment was refused");
  };
  await pollExplorers(lost.d);
  await pollExplorers(lost.d);
  assert.equal(entryOf(lost), undefined, "one more try only");
  assert.ok(lost.logs.some((line) => line.level === "warn" && line.msg === "could not post the explorer's answer"));
});
