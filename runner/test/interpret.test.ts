// The thread interpreter, with a scripted `ask`: the answer's check (an entry a message; `null` is absent, a fence
// taken off, unknown numbers dropped; the lenience; each failure's why), each intent's route and a batch split by them,
// the suggestion (a suggested stop or pause, or a go on chatter, its reply alone; a go beside a change acts as its
// intent, the reply beside it) and the throttles, chatter recorded (no text, 20 at most) and abox's name never chatter,
// a failure (asked once more, then kept and said; a timeout, `unavailable` three times, the day's cap), the cost in the
// budget, the day and the ledger (`model_ms`), the loop woken by a settled call; the people's words reach the run,
// never the model's.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { HarnessError } from "../src/contracts.js";
import { answer as decide, openRound, readDecisions } from "../src/daemon/decisions.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { flushDue } from "../src/daemon/inbox.js";
import { wordsOf } from "../src/daemon/items.js";
import { interpretArrived, namesAbox, readInterpreted, settleInterpreted } from "../src/daemon/interpret.js";
import { staleWhy } from "../src/daemon/stale.js";
import type { ActiveRun } from "../src/state.js";
import { item, ports, type Ports, testExternal } from "./fake-ports.js";

const START = Date.parse("2026-11-22T12:00:00Z");
const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });

interface Rig {
  d: Deps;
  io: Ports;
  prompts: string[];
  logs: Array<Record<string, unknown>>;
  clock: { now: number };
  restart: () => Deps;
  asks: Array<{ model: string; purpose?: string; context: string }>;
  events: Array<Record<string, unknown>>;
}

function rig(t: { after: (fn: () => void) => void }, script: (body: { model: string; context: string }) => Promise<unknown>): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-inbox-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pushable = { push: { ok: true }, change: { ok: true } };
  const io = ports({ host: { access: { "o/a": pushable } } });
  const prompts: string[] = [];
  const logs: Array<Record<string, unknown>> = [];
  const clock = { now: START };
  const asks: Array<{ model: string; purpose?: string; context: string }> = [];
  const events: Array<Record<string, unknown>> = [];
  const config = {
    repos: [REPO("o/a")],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0, max_builders_per_run: 1 },
    mentions: { prefix: "/abox" },
    people: [{ name: "Alice", ids: ["fake:alice"] }],
    model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const external = testExternal({
    config,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    ...io,
    runtime: {
      create: async () => sessionAt("ses_1", { created: 1, updated: 2 }),
      prompt: async ({ text }: { id: string; text: string }) => {
        prompts.push(text);
        return {};
      },
      interrupt: async () => ({ interrupted: true }),
      session: async ({ id }: { id: string }) => sessionAt(id, { created: 1, updated: 2 }),
      ask: async (body: { model: string; purpose?: string; context: string }) => {
        asks.push(body);
        return script(body);
      },
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => events.push(event), newRunID: () => "20261122T120000000Z-1" },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels({ model: "p/m", roles: {} } as unknown as AgentdConfig),
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: (entry: Record<string, unknown>) => logs.push(entry),
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { d: makeDeps(external), io, prompts, logs, clock, restart: () => makeDeps(external), asks, events };
}

const answer = (text: string, costUSD = 0) => async (body: { model: string }) => ({ text, model: body.model, costUSD, unpriced: costUSD === 0 });

/** The same intent for each message of the batch the context numbers, and the batch's other fields. */
const each = (intent: string, extra: Record<string, unknown> = {}, suggest?: string) => async (body: { model: string; context: string }) => {
  const count = (JSON.parse(body.context) as { messages: unknown[] }).messages.length;
  const messages = Array.from({ length: count }, (_, i) => ({ i, intent, ...(suggest !== undefined ? { suggest } : {}) }));
  return { text: JSON.stringify({ messages, ...extra }), model: body.model, costUSD: 0, unpriced: true };
};

const message = (id: number, text: string, person = "alice") =>
  item("o/a", 4, id, text, { kind: "message", person: { id: person, name: person }, at: new Date(START + id * 1000).toISOString() });

const record = (d: Deps) => d.state.data.threads["fake:o/a#4"]!;

function engage(d: Deps, state: "review" | "working" = "review"): void {
  d.state.data.threads["fake:o/a#4"] = { state, rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-4", change: "o/a#104" }] };
}

function running(d: Deps): void {
  engage(d, "working");
  d.store.save({
    run_id: "20261122T110000000Z-oa4", source: "fake", thread: "o/a#4", repo: "o/a", number: 4, title: "t", phase: "building",
    session_id: "ses_run", branch: "agent/issue-4", base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0,
  } as ActiveRun);
}

/** The messages said, their batch due, the interpreter's answer taken. */
async function say(r: Rig, ...texts: string[]): Promise<void> {
  r.io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
  for (const text of texts) r.io.events.push(message(++said, text));
  await discoverMentions(r.d, r.d.config.repos);
  r.clock.now += 60_000;
  await flushDue(r.d);
  await tick(r.d);
}
let said = 0;

const tick = async (d: Deps): Promise<void> => {
  await new Promise((resolve) => setImmediate(resolve));
  await settleInterpreted(d);
};

// the interpreter's own replies (a block's left out), each checked for its footer (`reply` or a refusal's) and given
// without it
const FOOTER = /\n\n<sub>abox · (reply|refused)( · change #\d+)?<\/sub>$/u;
const replies = (io: Ports): string[] => io.events.replies.map((entry) => entry.text).filter((text) => !/^(@\S+ )?🤖|^abox cannot continue: /u.test(text)).map((text) => {
  assert.match(text, FOOTER);
  return text.replace(FOOTER, "");
});

const one = (entry: string, rest = ""): string => `{"messages":[${entry}]${rest}}`;

test("readInterpreted: an entry a message (none: a steer), the fields' rules, the lenience, and each failure's why", () => {
  const known = new Set([1, 2]);
  const read = (text: string, count = 1) => readInterpreted(text, known, count);
  assert.deepEqual(read(one('{"i":0,"intent":"steer","suggest":null}', ',"answers":[{"n":0,"text":""}]')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  assert.deepEqual(read('```json\n' + one('{"i":0,"intent":"chatter"}') + '\n```'), { read: { messages: [{ i: 0, intent: "chatter" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"steer","suggest":"stop"}')), { read: { messages: [{ i: 0, intent: "steer", suggest: "stop" }] } });
  assert.deepEqual(read(one('{"i":1,"intent":"question"}'), 3), { read: { messages: [{ i: 0, intent: "steer" }, { i: 1, intent: "question" }, { i: 2, intent: "steer" }] } }, "no entry: a steer");
  assert.deepEqual(read(one('{"i":0,"intent":"answer"}', ',"answers":[{"n":1,"text":"Postgres"},{"n":9,"text":"x"}]')),
    { read: { messages: [{ i: 0, intent: "answer" }], answers: [{ n: 1, text: "Postgres" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"revise"}', ',"revise":[{"n":1,"was":"Postgres","now":"SQLite"}]')),
    { read: { messages: [{ i: 0, intent: "revise" }], revise: [{ n: 1, was: "Postgres", now: "SQLite" }] } });
  // the lenience: JSON inside prose, an unknown suggest dropped, an answer with no mapped answer and a revise of nothing a steer
  assert.deepEqual(read('Sure! Here it is: {"note": "a } in a string"} then ' + one('{"i":0,"intent":"question"}') + " Hope it helps."), { why: "messages" }, "the first object is taken");
  assert.deepEqual(read('Here: ' + one('{"i":0,"intent":"question"}') + " Done."), { read: { messages: [{ i: 0, intent: "question" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"steer","suggest":"approve"}')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"answer"}', ',"answers":[{"n":9,"text":"x"}]')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"answer"}')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"revise"}', ',"revise":[{"n":7,"was":"a","now":"b"}]')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  // `answers` is read only when an entry is an `answer`: a steer's known answers are not kept, a bad list is no failure
  assert.deepEqual(read(one('{"i":0,"intent":"steer"}', ',"answers":[{"n":1,"text":"x"}]')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  assert.deepEqual(read(one('{"i":0,"intent":"steer"}', ',"answers":"x"')), { read: { messages: [{ i: 0, intent: "steer" }] } });
  // an answer's text: at most 2000 characters (under the 4 KiB whole)
  assert.deepEqual(read(one('{"i":0,"intent":"answer"}', ',"answers":[{"n":1,"text":"' + "a".repeat(2000) + '"}]')),
    { read: { messages: [{ i: 0, intent: "answer" }], answers: [{ n: 1, text: "a".repeat(2000) }] } });
  const whys: Array<[string, string]> = [
    ["not json", "not json"], ["[1]", "not json"],
    ['{"intent":"steer"}', "messages"], [one('{"i":1,"intent":"steer"}'), "messages"], [one('{"i":0,"intent":"steer"},{"i":0,"intent":"chatter"}'), "messages"],
    [one('{"i":0,"intent":"go"}'), "intent"],
    [one('{"i":0,"intent":"steer"}', ',"x":"' + "y".repeat(5000) + '"'), "size"],
    [one('{"i":0,"intent":"answer"}', ',"answers":[{"n":1,"text":""}]'), "answers"], [one('{"i":0,"intent":"answer"}', ',"answers":{}'), "answers"],
    [one('{"i":0,"intent":"answer"}', ',"answers":[{"n":1,"text":"' + "a".repeat(2001) + '"}]'), "answers"],
    [one('{"i":0,"intent":"revise"}', ',"revise":[{"n":1,"was":"a","now":"' + "b".repeat(201) + '"}]'), "revise"],
  ];
  for (const [text, why] of whys) assert.deepEqual(read(text), { why }, text.slice(0, 60));
});

test("namesAbox: the word abox or the prefix's bare word, word-bounded, any case", () => {
  assert.equal(namesAbox("/abox", [{ text: "ABox, what is this?" }]), true);
  assert.equal(namesAbox("/bot", [{ text: "hey bot" }]), true);
  assert.equal(namesAbox("/abox", [{ text: "the aboxes and unabox-ish words" }]), false);
});

test("a question goes to the explorer, its words the people's; the run goes on untouched", async (t) => {
  const r = rig(t, each("question"));
  running(r.d);
  await say(r, "Why a regular expression here?");
  assert.equal(r.asks[0]?.purpose, "interpret");
  const context = JSON.parse(r.asks[0]!.context);
  assert.deepEqual(Object.keys(context), ["task", "decisions", "open", "messages_are", "messages"]);
  assert.deepEqual(context.messages.map((m: { text: string }) => m.text), ["Why a regular expression here?"]);
  assert.equal(record(r.d).explore?.state, "queued");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["Why a regular expression here?"]);
  assert.equal(r.prompts.length, 0, "no steer");
  assert.ok(r.d.store.get("20261122T110000000Z-oa4"), "the run goes on");
});

test("chatter: no reply, no 👀, recorded with no text (the newest 20); a batch naming abox gets one question back an hour", async (t) => {
  const r = rig(t, each("chatter"));
  engage(r.d);
  record(r.d).chatter = Array.from({ length: 19 }, (_, n) => ({ by: "bob", at: new Date(START).toISOString(), item: `old${n}` }));
  await say(r, "thanks!", "great work");
  assert.deepEqual(replies(r.io), []);
  assert.deepEqual(r.io.events.acks, []);
  assert.equal(record(r.d).chatter?.length, 20);
  assert.ok(record(r.d).chatter!.every((entry) => !("text" in entry)));
  assert.equal(record(r.d).chatter!.at(-1)?.by, "alice");
  await say(r, "abox, nice");
  await say(r, "abox, nice again");
  assert.deepEqual(replies(r.io), ["What should abox do? Ask a question, or say what to change."], "once an hour");
  assert.equal(record(r.d).chatter?.length, 20, "a named batch is not recorded");
});

test("a suggested stop: its reply every time and nothing else (no steer, recorded); another suggestion keeps its rule", async (t) => {
  const r = rig(t, each("steer", { answers: [{ n: 0, text: "STOP NOW" }] }, "stop"));
  running(r.d);
  await say(r, "please stop");
  await say(r, "please stop it");
  assert.deepEqual(replies(r.io), ["Did you mean `/abox stop`?", "Did you mean `/abox stop`?"]);
  assert.ok(r.d.store.get("20261122T110000000Z-oa4"), "not stopped");
  assert.equal(r.prompts.length, 0, "no steer");
  assert.equal(record(r.d).chatter?.length, 2);
  assert.ok(r.logs.some((line) => line.reason === "suggested a verb"));

  const s = rig(t, each("steer", {}, "status"));
  running(s.d);
  await say(s, "how is it going, keep tabs");
  await say(s, "and spaces");
  assert.deepEqual(replies(s.io), ["Did you mean `/abox status`?"], "once an hour");
  assert.equal(s.prompts.length, 2, "the steer still applied, in the people's words");
  assert.match(s.prompts[0]!, /keep tabs/);
});

test("\"please stop\" on review starts no correction", async (t) => {
  const r = rig(t, each("correct", {}, "stop"));
  engage(r.d);
  await say(r, "please stop");
  assert.deepEqual(replies(r.io), ["Did you mean `/abox stop`?"]);
  assert.equal(r.d.store.list().length, 0, "no correction");
  assert.equal(record(r.d).state, "review");
  assert.equal(record(r.d).steers, undefined);
});

test("a suggested go beside a change: the change acts as its intent and the reply is posted every time", async (t) => {
  for (const intent of ["steer", "answer", "revise", "correct"]) {
    const r = rig(t, each(intent, {}, "go"));
    running(r.d);
    await say(r, "add one more item to phase 1, then go");
    await say(r, "and a test for it");
    assert.deepEqual(replies(r.io), ["Did you mean `/abox go`?", "Did you mean `/abox go`?"], `${intent}: every time`);
    assert.equal(r.prompts.length, 2, `${intent}: acted, in the people's words`);
    assert.match(r.prompts[0]!, /one more item to phase 1/);
    assert.equal(record(r.d).chatter, undefined, `${intent}: not recorded as chatter`);
    assert.ok(!r.logs.some((line) => line.reason === "suggested a verb"));
  }
  // on review a correction starts, the reply beside it
  const c = rig(t, each("correct", {}, "go"));
  engage(c.d);
  await say(c, "rename the flag, then go");
  assert.deepEqual(replies(c.io), ["Did you mean `/abox go`?"]);
  assert.notEqual(record(c.d).state, "review", "the correction started");
});

test("a correction asked in plain words on the task's change is the change's (its whole reply there); on the issue, the issue's", async (t) => {
  for (const [number, expected] of [[104, [true, "issue:104"]], [4, [undefined, "issue:4"]]] as const) {
    const r = rig(t, each("correct"));
    const triggers: Array<ActiveRun["trigger"]> = [];
    const save = r.d.store.save.bind(r.d.store);
    r.d.store.save = (run: ActiveRun) => (triggers.push(run.trigger), save(run));
    engage(r.d);
    r.io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
    r.io.events.push(item("o/a", number, ++said, "also print 0 for empty input", { kind: "message", at: new Date(START + said * 1000).toISOString() }));
    await discoverMentions(r.d, r.d.config.repos);
    r.clock.now += 60_000;
    await flushDue(r.d);
    await tick(r.d);
    // the run it started (no change found here: the claim, blocked on the rig's workspace), its trigger as saved
    const trigger = triggers[0];
    assert.deepEqual([trigger?.on_change, trigger?.reply_to, trigger?.message], [...expected, "also print 0 for empty input"], `said on #${number}`);
  }
});

test("a suggested stop or pause beside a steer still starts nothing; a go on chatter its reply alone; on a question the explorer", async (t) => {
  for (const verb of ["stop", "pause"]) {
    const r = rig(t, each("steer", {}, verb));
    running(r.d);
    await say(r, "add one more item, and " + verb);
    assert.deepEqual(replies(r.io), [`Did you mean \`/abox ${verb}\`?`]);
    assert.equal(r.prompts.length, 0, `${verb}: no steer`);
    assert.ok(r.d.store.get("20261122T110000000Z-oa4"), `${verb}: never the verb`);
    assert.equal(record(r.d).chatter?.length, 1);
  }
  const c = rig(t, each("chatter", {}, "go"));
  engage(c.d);
  await say(c, "looks good, ship it");
  assert.deepEqual(replies(c.io), ["Did you mean `/abox go`?"]);
  assert.equal(c.d.store.list().length, 0, "nothing started");
  assert.equal(record(c.d).state, "review");
  assert.equal(record(c.d).chatter?.length, 1);
  const q = rig(t, each("question", {}, "go"));
  running(q.d);
  await say(q, "is the parser done? then go");
  assert.deepEqual(replies(q.io), ["Did you mean `/abox go`?"]);
  assert.deepEqual(record(q.d).explore?.asked.map((m) => m.text), ["is the parser done? then go"]);
  assert.equal(q.prompts.length, 0, "no steer");
  assert.equal(record(q.d).chatter, undefined);
});

test("a batch split three ways: the steer sent, the chatter recorded, the question to the explorer", async (t) => {
  const r = rig(t, answer('{"messages":[{"i":0,"intent":"steer"},{"i":1,"intent":"chatter"},{"i":2,"intent":"question"}]}'));
  running(r.d);
  await say(r, "use tabs", "thanks!", "why the parser?");
  assert.equal(r.prompts.length, 1);
  assert.match(r.prompts[0]!, /use tabs/);
  assert.doesNotMatch(r.prompts[0]!, /thanks|parser/);
  assert.equal(record(r.d).chatter?.length, 1);
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["why the parser?"]);
  const line = r.events.find((event) => event.stage === "interpret");
  assert.deepEqual([line?.intent, line?.intents], ["steer", ["steer", "chatter", "question"]]);
});

test("a failure is asked once more; then a working run gets the batch as a steer, else it is kept and said every time", async (t) => {
  const r = rig(t, answer("I think they want a change"));
  running(r.d);
  await say(r, "use tabs");
  await tick(r.d);
  assert.equal(r.asks.length, 2, "asked once more");
  assert.equal(r.prompts.length, 1);
  r.d.store.clear("20261122T110000000Z-oa4");
  engage(r.d);
  await say(r, "hmm");
  await tick(r.d);
  await say(r, "hmm again");
  await tick(r.d);
  const kept = "abox could not read this message. It is kept for the agent's next session. Start it with `/abox` to make it a command.";
  assert.deepEqual(replies(r.io), [kept, kept], "no hour's throttle");
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["hmm", "hmm again"]);
  assert.equal(r.io.events.acks.length, 3, "the 👀: the steer's, then each kept message's");
  assert.equal(r.d.store.list().length, 0, "no correction");
  const lines = r.events.filter((event) => event.stage === "interpret");
  assert.equal(lines.length, 3);
  assert.deepEqual(lines.map((line) => [line.ok, line.why]), [[false, "not json"], [false, "not json"], [false, "not json"]]);
  assert.doesNotMatch(JSON.stringify(lines), /tabs|hmm/);
  assert.ok(r.logs.some((line) => line.msg === "the interpreter could not read a batch" && line.why === "not json"));

  const done = rig(t, answer('{"intent":"steer"}'));
  done.d.state.data.threads["fake:o/a#4"] = { state: "done", rounds: 0, repo: "o/a" };
  await say(done, "and a test");
  await tick(done.d);
  assert.deepEqual(replies(done.io), ["abox could not read this message. Start it with `/abox` to make it a command."]);
  assert.equal(record(done.d).steers, undefined);
  assert.equal(done.events.find((event) => event.stage === "interpret")?.why, "messages");
});

test("a failure on a task whose thread closed posts nothing, on a closed change the one reply; the batch kept; open, or a failed check: said on the thread", async (t) => {
  const kept = "abox could not read this message. It is kept for the agent's next session. Start it with `/abox` to make it a command.";
  const hint = (r: Rig): string => `The ${wordsOf(r.d, "fake").change} was closed, so abox did not start this again. \`/abox retry\` starts it again.`;
  const asked = (io: Ports) => io.events.calls.filter((call) => call.op === "open").map((call) => call.arg);
  const change = (r: Rig, open: boolean) =>
    r.io.events.threads.set("o/a#104", { title: "Add a flag", body: "", url: "https://example.invalid/104", author: "abox", labels: [], comments: [], open, number: 104 });
  const closed = rig(t, answer("not json"));
  engage(closed.d);
  change(closed, false);
  await say(closed, "hmm");
  await tick(closed.d);
  assert.deepEqual(replies(closed.io), [hint(closed)], "a closed change: the one reply, never silence");
  assert.deepEqual(asked(closed.io), [{ threads: ["o/a#4", "o/a#104"] }], "one question: the thread and its open change");
  assert.deepEqual(record(closed.d).steers?.map((steer) => steer.text), ["hmm"], "kept");
  assert.ok(closed.logs.some((line) => line.msg === "a reply on a closed change: kept, no retry"), "a change's log");

  // the record's word (a change a person closed): nothing asked, nothing posted
  const known = rig(t, answer("not json"));
  known.d.state.data.threads["fake:o/a#4"] = { state: "blocked", rounds: 1, repo: "o/a", since: "2026-11-22T11:00:00Z", completed: { state: "closed", change: "o/a#104", at: "2026-11-22T11:00:00Z", commented: true } };
  await say(known, "hmm");
  await tick(known.d);
  assert.deepEqual([asked(known.io), replies(known.io)], [[], [hint(known)]]);

  // the thread itself closed: nothing posted, kept
  const shut = closingRig(t, "o/a#4", answer("not json"));
  engage(shut.d);
  await say(shut, "hmm");
  await tick(shut.d);
  assert.deepEqual(replies(shut.io), [], "a closed thread: nothing posted");
  assert.deepEqual(record(shut.d).steers?.map((steer) => steer.text), ["hmm"], "kept");
  assert.ok(shut.logs.some((line) => line.msg === "a plain message on a closed thread: nothing posted"));

  const open = rig(t, answer("not json"));
  engage(open.d);
  change(open, true);
  await say(open, "hmm");
  await tick(open.d);
  assert.deepEqual(replies(open.io), [kept], "open: said");
  const failed = rig(t, answer("not json"));
  engage(failed.d);
  (failed.io.events as { open: unknown }).open = async () => {
    throw new Error("the host is down");
  };
  await say(failed, "hmm");
  await tick(failed.d);
  assert.deepEqual(replies(failed.io), [kept], "a failed check: said");
});

/** Two logged decisions (1 Database, 2 Port) on o/a#4's task; `answered`: both answered, else both open. */
function decisions(d: Deps, answered = true): void {
  const at = { source: "fake", thread: "o/a#4" };
  openRound(d, at, "lead", [{ topic: "Database", question: "Postgres or SQLite?", recommended: "Postgres" }, { topic: "Port", question: "Which port?", recommended: "8080" }], []);
  if (answered) for (const [n, text] of [[1, "Postgres"], [2, "8080"]] as const) decide(d, at, n, text, "reply", "alice", []);
}

/** A rig whose interpreter answers with `script` as `thread` closes (a close a second after the message). */
function closingRig(t: { after: (fn: () => void) => void }, thread: string, script: (body: { model: string; context: string }) => Promise<unknown>): Rig {
  const box: { r?: Rig } = {};
  box.r = rig(t, async (body) => {
    box.r!.io.events.threads.set(thread, { title: "t", body: "", url: "https://example.invalid/x", author: "alice", labels: [], comments: [], open: false, number: Number(thread.split("#")[1]) });
    return await script(body);
  });
  return box.r;
}

const CLOSED = "a plain message on a closed thread: nothing posted";
const opened = (io: Ports) => io.events.calls.filter((call) => call.op === "open").map((call) => call.arg);
const retried = (r: Rig): number => r.events.filter((event) => event.stage === "control" && event.verb === "retry").length;
const REVISE = each("revise", { revise: [{ n: 1, was: "Postgres", now: "SQLite" }] });

test("a revise on a thread closed before its batch was read: no confirmation asked, the task as it was, the batch settled", async (t) => {
  const revise = closingRig(t, "o/a#4", REVISE);
  engage(revise.d);
  decisions(revise.d);
  await say(revise, "use SQLite after all");
  assert.deepEqual(revise.io.events.replies, [], "no confirm question");
  assert.deepEqual([record(revise.d).state, record(revise.d).confirm, record(revise.d).inbox], ["review", undefined, undefined], "the task as it was");
  assert.deepEqual(opened(revise.io), [{ threads: ["o/a#4", "o/a#104"] }], "one question: the thread and its open change");
  assert.ok(revise.logs.some((line) => line.msg === CLOSED) && !revise.logs.some((line) => line.msg === "the task holds for a confirmation"));
  await flushDue(revise.d);
  await tick(revise.d);
  assert.equal(revise.asks.length, 1, "settled: never read again");
});

test("a round's answer on a thread closed before it was read (two open, the parser's miss): nothing answered or posted", async (t) => {
  const round = closingRig(t, "o/a#4", each("answer", { answers: [{ n: 1, text: "SQLite" }, { n: 2, text: "9090" }] }));
  engage(round.d, "working");
  record(round.d).state = "waiting";
  decisions(round.d, false);
  await say(round, "SQLite, and 9090");
  await flushDue(round.d);
  await tick(round.d);
  assert.equal(round.asks.length, 1, "the interpreter read it");
  assert.deepEqual(round.io.events.replies, []);
  assert.deepEqual([record(round.d).state, record(round.d).round?.open, record(round.d).inbox], ["waiting", [1, 2], undefined], "the round still open");
  assert.ok(round.logs.some((line) => line.msg === CLOSED));
});

test("a steer on review on a thread closed before it was read: no correction, nothing posted", async (t) => {
  const steer = closingRig(t, "o/a#4", each("steer"));
  engage(steer.d);
  await say(steer, "please use tabs");
  assert.deepEqual(steer.io.events.replies, [], "no correction");
  assert.deepEqual([record(steer.d).state, record(steer.d).inbox], ["review", undefined], "the task as it was, the batch settled");
  assert.equal(steer.d.store.list().length, 0, "no run");
  assert.ok(steer.logs.some((line) => line.msg === CLOSED));
});

/** The one reply on a closed change, once a thread an hour. */
const closedHint = (r: Rig): string => `The ${wordsOf(r.d, "fake").change} was closed, so abox did not start this again. \`/abox retry\` starts it again.`;
const KEPT = "a reply on a closed change: kept, no retry";

test("a change the source says closed, the task in review: a correction starts nothing, kept, the reply", async (t) => {
  const change = closingRig(t, "o/a#104", each("correct"));
  engage(change.d);
  await say(change, "please use tabs");
  assert.deepEqual(replies(change.io), [closedHint(change)], "the one reply, no correction");
  assert.deepEqual([record(change.d).state, change.d.store.list().length], ["review", 0], "the task as it was, no run");
  assert.deepEqual(record(change.d).steers?.map((steer) => steer.text), ["please use tabs"], "kept for the next session");
  assert.ok(change.logs.some((line) => line.msg === KEPT));
});

/** A task blocked by a person's close of its change, recorded (nothing asked of the source). */
function closedByPerson(r: Rig): void {
  const closed = { state: "closed" as const, change: "o/a#104", at: new Date(START).toISOString(), commented: true };
  r.d.state.data.threads["fake:o/a#4"] = { state: "blocked", rounds: 1, repo: "o/a", since: closed.at, completed: closed };
}

test("a closed change on an open thread: a question goes to the explorer, nothing else posted", async (t) => {
  const r = rig(t, each("question"));
  closedByPerson(r);
  await say(r, "why was it closed?");
  assert.equal(record(r.d).explore?.state, "queued", "the explorer asked");
  assert.deepEqual([replies(r.io), record(r.d).steers, retried(r), opened(r.io)], [[], undefined, 0, []]);
});

test("a closed change: a steer retries nothing, kept, the reply once an hour", async (t) => {
  const r = rig(t, each("steer"));
  closedByPerson(r);
  await say(r, "we will do this with library X instead");
  assert.deepEqual([retried(r), r.d.store.list().length, record(r.d).state], [0, 0, "blocked"], "no retry, no run");
  assert.deepEqual(replies(r.io), [closedHint(r)], "the reply names the retry");
  await say(r, "and keep the old flag");
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["we will do this with library X instead", "and keep the old flag"], "both kept");
  assert.equal(replies(r.io).length, 1, "within the hour: no second reply");
  r.clock.now += 3_600_000;
  await say(r, "one more thing");
  assert.equal(replies(r.io).length, 2, "an hour on: said again");
  assert.ok(r.logs.some((line) => line.msg === KEPT));
});

test("chatter on a closed change: recorded, nothing posted", async (t) => {
  const r = rig(t, each("chatter"));
  closedByPerson(r);
  await say(r, "thanks abox");
  assert.deepEqual([replies(r.io), record(r.d).steers, record(r.d).chatter?.length], [[], undefined, 1]);
});

test("a failed check counts as open: a revise holds the task for its confirmation, the question posted", async (t) => {
  const failed = closingRig(t, "o/a#4", REVISE);
  engage(failed.d);
  decisions(failed.d);
  (failed.io.events as { open: unknown }).open = async () => {
    throw new Error("the host is down");
  };
  await say(failed, "use SQLite after all");
  assert.ok(failed.io.events.replies.some((entry) => entry.text.startsWith("This changes decision 1 (Database): Postgres → SQLite.")), "the confirm question");
  assert.ok(failed.logs.some((line) => line.msg === "the task holds for a confirmation"));
});

test("a retry that reads: its cost counted, the batch acted once; model_ms the asks' own time", async (t) => {
  const texts = ["Sure, I can do that.", '{"messages":[{"i":0,"intent":"steer"}]}'];
  const clock = { at: undefined as { now: number } | undefined };
  const r = rig(t, async (body: { model: string }) => {
    clock.at!.now += 1500;
    return { text: texts.shift()!, model: body.model, costUSD: 0.01, unpriced: false };
  });
  clock.at = r.clock;
  running(r.d);
  await say(r, "use tabs");
  await tick(r.d);
  assert.equal(r.asks.length, 2);
  assert.equal(r.prompts.length, 1);
  const line = r.events.find((event) => event.stage === "interpret");
  assert.deepEqual([line?.ok, line?.intent, line?.cost_usd, line?.model_ms], [true, "steer", 0.02, 3000]);
  assert.ok((line?.ms as number) >= 3000);
});

test("a settled call wakes the loop's wait: interpretArrived settles with the answer, at once while one waits", async (t) => {
  let release: (text: string) => void = () => {};
  const r = rig(t, (body: { model: string }) => new Promise((resolve) => (release = (text) => resolve({ text, model: body.model, costUSD: 0, unpriced: true }))));
  running(r.d);
  const late = (ms: number) => new Promise((resolve) => setTimeout(() => resolve("late"), ms));
  assert.equal(await Promise.race([interpretArrived(r.d), late(5)]), "late", "nothing asked");
  r.io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
  r.io.events.push(message(++said, "use tabs"));
  await discoverMentions(r.d, r.d.config.repos);
  r.clock.now += 60_000;
  await flushDue(r.d);
  const woke = interpretArrived(r.d);
  assert.equal(await Promise.race([woke, late(5)]), "late", "asked, not answered");
  release('{"messages":[]}');
  assert.equal(await Promise.race([woke, late(1000)]), "interpreted");
  assert.equal(await Promise.race([interpretArrived(r.d), late(5)]), "interpreted", "at once while its result waits");
  await settleInterpreted(r.d);
  assert.equal(r.prompts.length, 1, "a message with no entry is a steer");
  assert.equal(await Promise.race([interpretArrived(r.d), late(5)]), "late", "taken");
});

test("unavailable: asked again at the next three ticks, then a failure; a timeout at 60 s; the day's cap starts none", async (t) => {
  const busy = rig(t, async () => {
    throw new HarnessError("unavailable", "busy");
  });
  engage(busy.d);
  await say(busy, "x");
  await tick(busy.d);
  assert.equal(busy.asks.length, 1, "not before a tick's time");
  // each try: its tick's ask, then its refusal taken
  for (let n = 0; n < 6; n++) {
    busy.clock.now += busy.d.tuning.tickMs;
    await tick(busy.d);
  }
  assert.equal(busy.asks.length, 4);
  assert.equal(replies(busy.io).length, 1);

  const slow = rig(t, () => new Promise(() => {}));
  engage(slow.d);
  await say(slow, "y");
  await tick(slow.d);
  assert.equal(replies(slow.io).length, 0, "within its bound");
  slow.clock.now += 61_000;
  await tick(slow.d);
  assert.equal(replies(slow.io).length, 1);
  assert.equal(slow.events.find((event) => event.stage === "interpret")?.ok, false);

  const capped = rig(t, each("steer"));
  engage(capped.d);
  capped.d.state.data.spend[new Date(START).toISOString().slice(0, 10)] = 15;
  await say(capped, "z");
  assert.equal(capped.asks.length, 0);
  assert.equal(replies(capped.io).length, 1);
});

test("the cost: the task's budget, today's spend and the ledger line", async (t) => {
  const r = rig(t, answer('{"messages":[{"i":0,"intent":"chatter"}]}', 0.01));
  engage(r.d);
  record(r.d).budget = { limit_usd: 2, spent_usd: 0.5 };
  await say(r, "ok");
  assert.equal(record(r.d).budget?.spent_usd, 0.51);
  assert.equal(r.d.state.data.spend[new Date(r.clock.now).toISOString().slice(0, 10)], 0.01);
  const line = r.events.find((event) => event.stage === "interpret");
  assert.deepEqual([line?.via, line?.intent, line?.cost_usd, line?.ok], ["plain", "chatter", 0.01, true]);
});

test("on done: a question goes to the explorer; a steer starts a new task through triage, the people's words its trigger", async (t) => {
  const r = rig(t, each("question"));
  r.d.state.data.threads["fake:o/a#4"] = { state: "done", rounds: 0, repo: "o/a" };
  await say(r, "What does the flag do?");
  assert.equal(record(r.d).explore?.state, "queued");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["What does the flag do?"]);

  const s = rig(t, each("steer"));
  s.d.state.data.threads["fake:o/a#4"] = { state: "done", rounds: 0, repo: "o/a" };
  await say(s, "please also add a test");
  // the claim (this rig has no git, so its triage stops at the workspace): its trigger is the people's own words
  assert.ok(s.logs.some((line) => line.msg === "claiming thread" && line.thread === "o/a#4"), "a new task through triage");
  // the block says its reason alone; the trigger is the run's (its ledger's)
  assert.ok(s.io.events.replies.some((entry) => entry.text.startsWith("abox cannot continue: could not start triage")));
  assert.ok(s.io.events.acks.length > 0, "the 👀");
});

/** A blocked task's record, and the retries it got (the control ledger's `retry` lines). */
function blockedTask(r: Rig): void {
  r.d.state.data.threads["fake:o/a#4"] = { state: "blocked", rounds: 1, repo: "o/a" };
}

test("on blocked: a steer, an answer, a correction, a revise that holds nothing or a suggested retry retries it", async (t) => {
  for (const script of [each("steer"), each("answer"), each("correct"), each("revise"), each("chatter", {}, "retry"), each("question", {}, "retry")]) {
    const r = rig(t, script);
    blockedTask(r);
    await say(r, "use tabs, the linter wants them");
    assert.equal(retried(r), 1, "retry-with: the task retries");
    assert.ok(r.logs.some((line) => line.msg === "claiming thread" && line.thread === "o/a#4"), "a retry through triage");
    assert.deepEqual(replies(r.io).filter((text) => /Did you mean|blocked/.test(text)), [], "no suggestion, no blocked reply");
    assert.ok(r.io.events.acks.length > 0, "the 👀");
  }
});

test("on blocked: a change a person closed: a plain instruction is kept, no retry, the reply; a run's block after it retries", async (t) => {
  const closed = { state: "closed" as const, change: "o/a#104", at: new Date(START).toISOString(), commented: true };
  const r = rig(t, each("steer"));
  r.d.state.data.threads["fake:o/a#4"] = { state: "blocked", rounds: 1, repo: "o/a", since: closed.at, completed: closed };
  await say(r, "we will do this with library X instead");
  assert.equal(retried(r), 0, "no retry");
  assert.ok(!r.logs.some((line) => line.msg === "claiming thread"), "no triage");
  assert.equal(r.d.store.list().length, 0, "no run");
  assert.deepEqual(replies(r.io), [closedHint(r)], "the reply on a closed change");
  assert.equal(record(r.d).state, "blocked");
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["we will do this with library X instead"], "kept for the next session");
  assert.ok(r.logs.some((line) => line.msg === "a reply on a closed change: kept, no retry"));

  // a run's own block since the close (an explicit retry's run, tests failed): a reply retries it
  const s = rig(t, each("steer"));
  s.d.state.data.threads["fake:o/a#4"] = { state: "blocked", rounds: 1, repo: "o/a", since: new Date(START + 60_000).toISOString(), completed: closed };
  await say(s, "we will do this with library X instead");
  assert.equal(retried(s), 1, "the run's block retries");
});

test("on blocked: chatter, a quote and abox named in thanks are recorded with nothing posted; no retry", async (t) => {
  const r = rig(t, each("chatter"));
  blockedTask(r);
  await say(r, "thanks", "ok", "> abox cannot continue: tests failed", "thanks abox");
  assert.equal(record(r.d).chatter?.length, 4);
  assert.deepEqual(replies(r.io), [], "nothing posted (not even the question back)");
  assert.equal(retried(r), 0);
  assert.equal(record(r.d).state, "blocked");
  assert.equal(r.d.store.list().length, 0);
});

test("on blocked: a question goes to the explorer, another suggested verb gets Did you mean, an unlisted person is dropped", async (t) => {
  const q = rig(t, each("question"));
  blockedTask(q);
  await say(q, "why did the tests fail?");
  assert.equal(record(q.d).explore?.state, "queued");
  assert.equal(retried(q), 0);

  const v = rig(t, each("chatter", {}, "stop"));
  blockedTask(v);
  await say(v, "just stop it");
  assert.deepEqual(replies(v.io), ["Did you mean `/abox stop`?"]);
  assert.equal(retried(v), 0);

  const s = rig(t, each("chatter", {}, "status"));
  blockedTask(s);
  await say(s, "where is it at");
  assert.deepEqual(replies(s.io), ["Did you mean `/abox status`?"]);
  assert.equal(retried(s), 0);

  // only a listed person's reply reaches the interpreter (the usual admission)
  const u = rig(t, each("steer"));
  blockedTask(u);
  u.io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
  u.io.events.push(message(++said, "use tabs", "bob"));
  await discoverMentions(u.d, u.d.config.repos);
  u.clock.now += 60_000;
  await flushDue(u.d);
  await tick(u.d);
  assert.equal(u.asks.length, 0, "never read");
  assert.equal(retried(u), 0);
  assert.deepEqual(replies(u.io), []);
  assert.equal(record(u.d).state, "blocked");
});

test("a suggested retry acts on blocked only: on working or review a question with it gets Did you mean, goes to the explorer, no retry", async (t) => {
  for (const state of ["working", "review"] as const) {
    const r = rig(t, each("question", {}, "retry"));
    if (state === "working") running(r.d);
    else engage(r.d);
    await say(r, "why did the tests fail? try again");
    assert.deepEqual(replies(r.io), ["Did you mean `/abox retry`?"], `${state}: the suggestion's reply`);
    assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["why did the tests fail? try again"], `${state}: to the explorer`);
    assert.equal(retried(r), 0, `${state}: no retry`);
    assert.equal(r.prompts.length, 0, `${state}: no steer`);
    assert.equal(record(r.d).state, state, `${state}: the task's state kept`);
    assert.equal(r.d.store.list().length, state === "working" ? 1 : 0, `${state}: the run untouched, none started`);
  }
});

test("with no run, the interpreter asks the harness the task's last run started on, with its small model", async (t) => {
  const r = rig(t, each("question"));
  const used: string[] = [];
  r.d.defaultHarness = "opencode";
  r.d.runtimeOf = (id: string) => {
    used.push(id);
    return r.d.runtime;
  };
  (r.d.config as unknown as Record<string, unknown>).harnesses = { "claude-code": { model: "q/n", small_model: "q/s", roles: {} } };
  r.d.state.data.threads["fake:o/a#4"] = { state: "done", rounds: 0, repo: "o/a", harness: "claude-code" };
  await say(r, "What does the flag do?");
  assert.deepEqual(r.asks.map((ask) => ask.model), ["q/s"]);
  assert.ok(used.includes("claude-code"), "its client");
});

test("through the loop's wake, a busy harness: the retries wait for ticks, the batch read once it is free", async (t) => {
  let busy = true;
  const r = rig(t, async (body) => {
    if (busy) throw new HarnessError("unavailable", "busy");
    return each("chatter")(body);
  });
  engage(r.d);
  const late = (ms: number) => new Promise((resolve) => setTimeout(() => resolve("late"), ms));
  r.io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
  r.io.events.push(message(++said, "use tabs"));
  await discoverMentions(r.d, r.d.config.repos);
  r.clock.now += 60_000;
  await flushDue(r.d);
  // the wake path: the refusal wakes the loop, which takes it
  assert.equal(await Promise.race([interpretArrived(r.d), late(1000)]), "interpreted");
  await settleInterpreted(r.d);
  for (let n = 0; n < 5; n++) {
    assert.equal(await Promise.race([interpretArrived(r.d), late(5)]), "late", "a refusal taken does not wake the loop again");
    await settleInterpreted(r.d);
  }
  assert.equal(r.asks.length, 1, "no try burnt between ticks");
  r.clock.now += r.d.tuning.tickMs;
  await settleInterpreted(r.d);
  assert.equal(r.asks.length, 2, "asked again at the tick");
  assert.equal(await Promise.race([interpretArrived(r.d), late(1000)]), "interpreted");
  await settleInterpreted(r.d);
  busy = false;
  r.clock.now += r.d.tuning.tickMs;
  await settleInterpreted(r.d);
  assert.equal(await Promise.race([interpretArrived(r.d), late(1000)]), "interpreted");
  await settleInterpreted(r.d);
  assert.equal(r.asks.length, 3);
  assert.deepEqual(r.events.filter((event) => event.stage === "interpret").map((event) => event.ok), [true], "read, not failed");
  assert.equal(record(r.d).inbox, undefined);
  assert.deepEqual(replies(r.io), []);
});

test("two threads on one harness: one call at a time, the second asked when the first ends", async (t) => {
  const pending: Array<() => void> = [];
  const r = rig(t, (body) => new Promise((resolve) => pending.push(() => resolve(each("chatter")(body)))));
  engage(r.d);
  r.d.state.data.threads["fake:o/a#5"] = { state: "review", rounds: 1, repo: "o/a" };
  for (const n of [4, 5]) {
    r.io.events.threads.set(`o/a#${n}`, { title: "t", body: "b", url: `https://example.invalid/${n}`, author: "alice", labels: [], comments: [], open: true, number: n });
  }
  r.io.events.push(message(++said, "on four"));
  r.io.events.push(item("o/a", 5, ++said, "on five", { kind: "message", person: { id: "alice", name: "alice" }, at: new Date(START + said * 1000).toISOString() }));
  await discoverMentions(r.d, r.d.config.repos);
  r.clock.now += 60_000;
  await flushDue(r.d);
  assert.equal(r.asks.length, 1, "the harness answers one ask at a time");
  pending.shift()!();
  await tick(r.d);
  await flushDue(r.d);
  assert.equal(r.asks.length, 2, "the second thread's batch once the first call ended");
  pending.shift()!();
  await tick(r.d);
  const lines = r.events.filter((event) => event.stage === "interpret");
  assert.deepEqual(lines.map((event) => [event.thread, event.ok]), [["o/a#4", true], ["o/a#5", true]]);
});

/** A task waiting on a round: o/a#4's two logged decisions open (`open`: those left, the others answered). */
function roundWaits(d: Deps, open: readonly number[] = [1, 2]): void {
  engage(d, "working");
  record(d).state = "waiting";
  record(d).on = "answers";
  decisions(d, false);
  for (const n of [1, 2].filter((one) => !open.includes(one))) decide(d, { source: "fake", thread: "o/a#4" }, n, "x", "reply", "alice", []);
}

/** The intents of a batch's messages, one each, with the batch's other fields. */
const intents = (list: readonly string[], extra: Record<string, unknown> = {}) =>
  answer(JSON.stringify({ messages: list.map((intent, i) => ({ i, intent })), ...extra }));

/** The thread's posts, each without its footer. */
const said_ = (io: Ports): string[] => io.events.replies.map((entry) => entry.text.replace(/\n\n<sub>[^<]*<\/sub>$/u, ""));

test("a round's batch through the split: the question to the explorer, the steer kept, the answer placed and what is still open said", async (t) => {
  const r = rig(t, intents(["question", "steer", "answer"], { answers: [{ n: 2, text: "9090" }] }));
  roundWaits(r.d);
  await say(r, "what is the difference between Postgres and SQLite here?", "also add a test for the flag", "the port: 9090");
  assert.equal(r.asks.length, 1, "the interpreter read the batch at once");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["what is the difference between Postgres and SQLite here?"]);
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["also add a test for the flag"]);
  assert.deepEqual([record(r.d).state, record(r.d).round?.open], ["waiting", [1]]);
  assert.deepEqual(said_(r.io), ["Noted the answer to 2. Still open: 1. `/abox go` takes the recommendation for it."]);
});

test("a round's reply the interpreter cannot read: could not read (not could not match), what is still open, every time", async (t) => {
  const r = rig(t, answer("not json"));
  roundWaits(r.d);
  await say(r, "hmm, the second one I guess");
  await tick(r.d);
  await say(r, "or the first?");
  await tick(r.d);
  const want = "abox could not read this message. Still open: 1 and 2. Reply with its number, such as `2: …`, or `/abox go` for the recommendations.";
  assert.deepEqual(said_(r.io), [want, want]);
  assert.deepEqual(record(r.d).round?.open, [1, 2]);
});

test("the day's cap on a round or a confirmation names the cap, then what is still open or how to confirm; an exact form is still code's", async (t) => {
  const day = new Date(START).toISOString().slice(0, 10);
  const round = rig(t, intents(["answer"]));
  roundWaits(round.d);
  round.d.state.data.spend[day] = 15;
  await say(round, "use Postgres for the first one");
  assert.equal(round.asks.length, 0, "capped: no model asked");
  const capped = "abox reached today's spending cap, so it did not read this.";
  assert.deepEqual(said_(round.io), [`${capped} Still open: 1 and 2. Reply with its number, such as \`2: …\`, or \`/abox go\` for the recommendations.`]);
  assert.deepEqual(record(round.d).round?.open, [1, 2]);
  await say(round, "2: 9090", "and why a db at all?");
  assert.deepEqual(record(round.d).round?.open, [1], "the exact form placed by code, capped or not");
  assert.equal(said_(round.io).at(-1), `${capped} Still open: 1. Reply with its number, such as \`2: …\`, or \`/abox go\` for the recommendations.`);
  const confirm = rig(t, intents(["answer"]));
  confirmWaits(confirm.d);
  confirm.d.state.data.spend[day] = 15;
  await say(confirm, "sure, sounds right");
  assert.deepEqual(said_(confirm.io), [`${capped} Reply yes to confirm the change to decision 1, or no to keep it.`]);
  assert.equal(record(confirm.d).confirm?.decided, undefined, "nothing decided");
});

test("a question after an exact answer in one batch: the interpreter reads it, the question to the explorer, answer 2 the exact form's alone", async (t) => {
  const r = rig(t, intents(["answer", "question"]));
  roundWaits(r.d);
  await say(r, "2: 9090", "wait, why do we need a db at all?");
  assert.equal(r.asks.length, 1, "the interpreter read the batch");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["wait, why do we need a db at all?"]);
  assert.deepEqual(readDecisions(r.d, { source: "fake", thread: "o/a#4" }).map((entry) => entry.answer), [undefined, "9090"]);
  assert.deepEqual(record(r.d).round?.open, [1]);
});

test("one question open: a question is not its answer, it goes to the explorer; an exact form is code's, no model", async (t) => {
  const r = rig(t, intents(["question"]));
  roundWaits(r.d, [2]);
  await say(r, "what port does the proxy use now?");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["what port does the proxy use now?"]);
  assert.deepEqual([record(r.d).round?.open, said_(r.io)], [[2], []], "not answered, nothing posted");
  const asks = r.asks.length;
  await say(r, "2: 9090");
  assert.equal(r.asks.length, asks, "no model for `2: …`");
  assert.deepEqual(record(r.d).round?.open, []);
});

/** A task held for a confirmation of decision 1 (Postgres → SQLite), its log answered. */
function confirmWaits(d: Deps): void {
  engage(d, "review");
  decisions(d);
  Object.assign(record(d), { state: "waiting", on: "confirm", confirm: { changes: [{ n: 1, now: "SQLite" }], by: "alice", at: new Date(START).toISOString(), from: "review", text: "use SQLite", held: true } });
}

test("a confirmation's batch through the split: the question to the explorer, the steer kept, the rest gets the reply every time; a yes is code's", async (t) => {
  const r = rig(t, intents(["question", "steer", "revise"], { revise: [{ n: 1, was: "Postgres", now: "SQLite" }] }));
  confirmWaits(r.d);
  await say(r, "what would that change break?", "also keep the old flag", "SQLite, I think");
  assert.deepEqual(record(r.d).explore?.asked.map((m) => m.text), ["what would that change break?"]);
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["also keep the old flag"]);
  const want = "Reply yes to confirm the change to decision 1, or no to keep it.";
  assert.deepEqual(said_(r.io), [want]);
  // the script's three entries for one message: a read that failed, said as one, then how to confirm
  await say(r, "SQLite, I think");
  await tick(r.d);
  assert.deepEqual(said_(r.io), [want, `abox could not read this message. ${want}`], "every time");
  const asks = r.asks.length;
  await say(r, "no");
  assert.equal(r.asks.length, asks, "no model for a plain no");
  assert.deepEqual([record(r.d).state, record(r.d).confirm], ["review", undefined]);
});

/** A task with no run, paused, or waiting on its run's budget. */
function heldTask(d: Deps, on: "paused" | "budget"): void {
  engage(d, "working");
  if (on === "paused") record(d).state = "paused";
  else Object.assign(record(d), { state: "waiting", on: "budget", budget: { limit_usd: 2, spent_usd: 2.1, hit: "run" } });
}

test("a steer kept on a paused task says how to go on, once an hour; stale once a resume is held; the failure's reply alone on a failure", async (t) => {
  const r = rig(t, each("steer"));
  heldTask(r.d, "paused");
  await say(r, "also handle the empty case", "and the docs");
  const paused = "Kept for the agent's next session. The task is paused: `/abox resume` continues it.";
  assert.deepEqual(replies(r.io), [paused], "one reply for the batch");
  await say(r, "go ahead");
  assert.deepEqual(replies(r.io), [paused], "once an hour");
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["also handle the empty case", "and the docs", "go ahead"]);
  // stale once a resume is held for the thread (the pass's later items)
  const at = { source: "fake", thread: "o/a#4" };
  assert.equal(staleWhy(r.d, at, "kept"), null);
  r.d.discovery.held = new Map([["fake:o/a#4", ["resume"]]]);
  assert.equal(staleWhy(r.d, at, "kept"), "kept");
  r.d.discovery.held = new Map([["fake:o/a#4", ["status"]]]);
  assert.equal(staleWhy(r.d, at, "kept"), null);

  const failed = rig(t, answer("not json"));
  heldTask(failed.d, "paused");
  await say(failed, "hmm");
  await tick(failed.d);
  assert.deepEqual(replies(failed.io), ["abox could not read this message. It is kept for the agent's next session. Start it with `/abox` to make it a command."], "no second line");
});

test("a steer kept on a task waiting on its budget names the resume with a budget; on working, 👀 only", async (t) => {
  const r = rig(t, each("steer"));
  heldTask(r.d, "budget");
  await say(r, "also handle the empty case");
  assert.deepEqual(replies(r.io), ["Kept for the agent's next session. The task waits on its budget: `/abox resume budget=+10` continues it."]);
  const queued = rig(t, each("steer"));
  engage(queued.d, "working");
  await say(queued, "also handle the empty case");
  assert.deepEqual([replies(queued.io), queued.io.events.acks.length], [[], 1], "the next session takes it");
});

test("a waiting label added by hand (waits on nothing abox knows): a plain change is triaged, never kept unseen", async (t) => {
  const r = rig(t, each("steer"));
  r.d.state.data.threads["fake:o/a#4"] = { state: "waiting", on: "answers", rounds: 1, repo: "o/a" };
  await say(r, "also handle the empty case");
  assert.equal(record(r.d).steers, undefined);
  assert.equal(r.events.find((e) => e.stage === "run_started")?.re_triage, true, "its re-triage began");
});

test("chatter the hour's throttle leaves unanswered is recorded", async (t) => {
  const named = rig(t, each("chatter"));
  engage(named.d);
  await say(named, "abox is fast");
  await say(named, "abox did well here");
  assert.deepEqual(replies(named.io), ["What should abox do? Ask a question, or say what to change."]);
  assert.equal(record(named.d).chatter?.length, 1, "the second one, swallowed, recorded");
  const suggested = rig(t, each("chatter", {}, "status"));
  engage(suggested.d);
  await say(suggested, "where is it at");
  await say(suggested, "where is it at now");
  assert.deepEqual(replies(suggested.io), ["Did you mean `/abox status`?"]);
  assert.equal(record(suggested.d).chatter?.length, 1, "the second one, swallowed, recorded");
});

test("the day's cap names the cap (kept; on done no kept part); a failure's reply that fails is logged as its own", async (t) => {
  const capped = rig(t, each("steer"));
  engage(capped.d);
  capped.d.state.data.spend[new Date(START).toISOString().slice(0, 10)] = 15;
  await say(capped, "z");
  assert.deepEqual(replies(capped.io), ["abox reached today's spending cap, so it did not read this. It is kept for the agent's next session."]);
  assert.deepEqual(record(capped.d).steers?.map((steer) => steer.text), ["z"]);
  const done = rig(t, each("steer"));
  done.d.state.data.threads["fake:o/a#4"] = { state: "done", rounds: 0, repo: "o/a" };
  done.d.state.data.spend[new Date(START).toISOString().slice(0, 10)] = 15;
  await say(done, "z");
  assert.deepEqual(replies(done.io), ["abox reached today's spending cap, so it did not read this."]);

  const lost = rig(t, answer("not json"));
  engage(lost.d);
  lost.io.events.reply = async () => {
    throw new Error("the comment was refused");
  };
  await say(lost, "hmm");
  await tick(lost.d);
  assert.ok(lost.logs.some((line) => line.level === "warn" && line.msg === "could not post the reply that abox did not read a batch"));
});

test("a steer kept on a round or a confirmation says what still waits, one reply a batch; chatter on a confirmation gets its line", async (t) => {
  const round = rig(t, intents(["steer", "steer"]));
  roundWaits(round.d);
  await say(round, "also add a test", "and the docs");
  assert.deepEqual(said_(round.io), ["Kept for the agent's next session. Still open: 1 and 2. Reply with its number, such as `2: …`, or `/abox go` for the recommendations."]);
  const confirm = rig(t, intents(["steer"]));
  confirmWaits(confirm.d);
  await say(confirm, "also keep the old flag");
  const yes = "Reply yes to confirm the change to decision 1, or no to keep it.";
  assert.deepEqual(said_(confirm.io), [`Kept for the agent's next session. ${yes}`]);
  const chatter = rig(t, intents(["chatter"]));
  confirmWaits(chatter.d);
  await say(chatter, "sounds good to me");
  assert.deepEqual(said_(chatter.io), [yes]);
  const asks = chatter.asks.length;
  await say(chatter, "yes please");
  assert.equal(chatter.asks.length, asks, "a yes with polite words is code's");
  assert.equal(record(chatter.d).confirm, undefined);
});

test("on a round a correction, and a revise that holds nothing, are kept for the next session, not parsed as answers", async (t) => {
  const still = "Kept for the agent's next session. Still open: 1 and 2. Reply with its number, such as `2: …`, or `/abox go` for the recommendations.";
  const correct = rig(t, intents(["correct"]));
  roundWaits(correct.d);
  await say(correct, "no, keep the patch smaller");
  assert.deepEqual(record(correct.d).steers?.map((steer) => steer.text), ["no, keep the patch smaller"]);
  assert.deepEqual([record(correct.d).round?.open, said_(correct.io)], [[1, 2], [still]], "no could-not-match reply");
  // decision 1 is still open: the revise holds no confirmation, so it is kept as a steer
  const revise = rig(t, intents(["revise"], { revise: [{ n: 1, was: "Postgres", now: "SQLite" }] }));
  roundWaits(revise.d);
  await say(revise, "make the database SQLite instead");
  assert.deepEqual(record(revise.d).steers?.map((steer) => steer.text), ["make the database SQLite instead"]);
  assert.deepEqual([record(revise.d).round?.open, record(revise.d).confirm, said_(revise.io)], [[1, 2], undefined, [still]]);
});

test("a go suggested on a revise or an answer: their own reply alone, no Did you mean; on a steer, Did you mean", async (t) => {
  const r = rig(t, each("revise", { revise: [{ n: 1, was: "Postgres", now: "SQLite" }] }, "go"));
  engage(r.d);
  decisions(r.d);
  await say(r, "change decision 1: use SQLite, then go");
  assert.equal(said_(r.io).length, 1, said_(r.io).join(" | "));
  assert.ok(said_(r.io)[0]!.startsWith("This changes decision 1 (Database): Postgres → SQLite."), "the confirmation alone");
  assert.equal(record(r.d).confirm?.changes[0]?.now, "SQLite", "the revise acts");
  const a = rig(t, each("answer", { answers: [{ n: 2, text: "9090" }] }, "go"));
  roundWaits(a.d);
  await say(a, "the port: 9090, then go");
  assert.deepEqual(said_(a.io), ["Noted the answer to 2. Still open: 1. `/abox go` takes the recommendation for it."]);
  const s = rig(t, each("steer", {}, "go"));
  running(s.d);
  await say(s, "add a test for it, then go");
  assert.deepEqual(replies(s.io), ["Did you mean `/abox go`?"], "a steer: the verb suggested");
  assert.equal(s.prompts.length, 1, "the steer acts");
});
