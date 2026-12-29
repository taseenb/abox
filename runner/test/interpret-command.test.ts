// `/abox TEXT` with no verb on an engaged task, read by the interpreter on its own call: the
// batch said before it goes first, its intent applied with its own `Incoming` (a pull request's command answered
// there), a steer with the person's words, chatter and a failure keeping the state's meaning, a question to the
// explorer, a task stopped meanwhile, and a restart while its call is pending (unsettled: given again, asked again);
// a suggested stop or pause, or a go on chatter, its reply alone; a go beside a change applied.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { answer as decide, openRound } from "../src/daemon/decisions.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { drainInterpreted, settleInterpreted } from "../src/daemon/interpret.js";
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

function rig(t: { after: (fn: () => void) => void }, script: (body: { model: string }) => Promise<unknown>): Rig {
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


const at = (id: number): string => new Date(START + id * 1000).toISOString();
const command = (id: number, text: string, extra: Parameters<typeof item>[4] = {}) => item("o/a", 4, id, text, { at: at(id), ...extra });
const message = (id: number, text: string) => item("o/a", 4, id, text, { kind: "message", at: at(id) });

const record = (d: Deps) => d.state.data.threads["fake:o/a#4"]!;
const processed = (d: Deps, id: number): boolean => d.state.data.mentions.processed[`fake:o/a#issue:${id}`] !== undefined;
const acked = (io: Ports, id: number): boolean => io.events.acks.some((ack) => JSON.stringify(ack).includes(`o/a#issue:${id}`));
// each checked for its footer (`reply` or a refusal's) and given without it; a block's left out
const FOOTER = /\n\n<sub>abox · (reply|refused)( · change #\d+)?<\/sub>$/u;
const replies = (io: Ports): Array<{ thread: string; text: string; reply_to: string }> => io.events.replies.filter((entry) => !/^(@\S+ )?🤖|^abox cannot continue: /u.test(entry.text)).map((entry) => {
  assert.match(entry.text, FOOTER);
  return { ...entry, text: entry.text.replace(FOOTER, "") };
});
const asked = (r: Rig, n: number): string[] => JSON.parse(r.asks[n]!.context).messages.map((m: { text: string }) => m.text);

function engage(d: Deps, state: "review" | "working" | "paused"): void {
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

function open(io: Ports): void {
  io.events.threads.set("o/a#4", { title: "Add a flag", body: "Please", url: "https://example.invalid/4", author: "alice", labels: [], comments: [], open: true, number: 4 });
  io.events.threads.set("o/a#104", {
    title: "Add a flag", body: "", url: "https://example.invalid/104", author: "abox", labels: [], comments: [], open: true, number: 104,
    change: "o/a#104", thread: "o/a#4", thread_short: "issue-4",
  });
}

const pass = async (r: Rig): Promise<void> => {
  open(r.io);
  await discoverMentions(r.d, r.d.config.repos);
};

const tick = async (d: Deps): Promise<void> => {
  await new Promise((resolve) => setImmediate(resolve));
  await settleInterpreted(d);
};

/** Each call's answer in turn (the last repeats). */
const answers = (...texts: string[]) => async (body: { model: string }) => ({ text: texts.length > 1 ? texts.shift()! : texts[0]!, model: body.model, costUSD: 0, unpriced: true });

test("a steer from a command reaches the working run with the person's words; settled with its 👀 once applied", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"steer","suggest":"status"}]}'));
  running(r.d);
  r.io.events.push(command(1, "use tabs, please stop the spaces"));
  await pass(r);
  assert.equal(r.asks[0]?.purpose, "interpret");
  assert.deepEqual(asked(r, 0), ["use tabs, please stop the spaces"]);
  assert.equal(processed(r.d, 1), false, "unsettled while its call runs");
  assert.equal(r.d.state.data.threads["fake:o/a#4"]?.inbox, undefined, "never the inbox");
  await tick(r.d);
  assert.equal(r.prompts.length, 1);
  assert.match(r.prompts[0]!, /use tabs, please stop the spaces/);
  assert.ok(r.d.store.get("20261122T110000000Z-oa4"), "the run goes on");
  assert.deepEqual(replies(r.io).map((entry) => entry.text), ["Did you mean `/abox status`?"]);
  assert.ok(processed(r.d, 1) && acked(r.io, 1));
  const line = r.events.find((event) => event.stage === "interpret");
  assert.deepEqual([line?.via, line?.intent, line?.ok], ["command", "steer", true]);
  // the same item given again is not asked twice
  await pass(r);
  assert.equal(r.asks.length, 1);
});

test("a command that suggests stop: the suggestion's reply and nothing else, settled with its 👀", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"steer","suggest":"stop"}]}'));
  running(r.d);
  r.io.events.push(command(1, "please stop the spaces"));
  await pass(r);
  await tick(r.d);
  assert.equal(r.prompts.length, 0, "no steer");
  assert.ok(r.d.store.get("20261122T110000000Z-oa4"), "the suggestion never stops it");
  assert.deepEqual(replies(r.io).map((entry) => entry.text), ["Did you mean `/abox stop`?"]);
  assert.ok(processed(r.d, 1) && acked(r.io, 1));
  assert.equal(record(r.d).chatter?.length, 1, "recorded like chatter");
});

test("a command whose go is beside a change: the intent applied and the reply; a halt beside it, or a go on chatter, its reply alone", async (t) => {
  for (const intent of ["steer", "answer", "revise", "correct"]) {
    const r = rig(t, answers(`{"messages":[{"i":0,"intent":"${intent}","suggest":"go"}]}`));
    running(r.d);
    r.io.events.push(command(1, "add one more item to phase 1, then go"));
    await pass(r);
    await tick(r.d);
    r.io.events.push(command(2, "and a test for it, then go"));
    await pass(r);
    await tick(r.d);
    assert.equal(r.prompts.length, 2, `${intent}: applied`);
    assert.match(r.prompts[0]!, /one more item to phase 1/);
    assert.deepEqual(replies(r.io).map((entry) => entry.text), ["Did you mean `/abox go`?", "Did you mean `/abox go`?"], `${intent}: every time`);
    assert.ok(processed(r.d, 2) && acked(r.io, 2));
    assert.equal(record(r.d).chatter, undefined, `${intent}: not recorded as chatter`);
  }
  const c = rig(t, answers('{"messages":[{"i":0,"intent":"correct","suggest":"go"}]}'));
  engage(c.d, "review");
  c.io.events.push(command(1, "rename it, then go"));
  await pass(c);
  await tick(c.d);
  assert.deepEqual(replies(c.io).map((entry) => entry.text), ["Did you mean `/abox go`?"]);
  assert.notEqual(record(c.d).state, "review", "a correction started");
  for (const [intent, verb] of [["steer", "pause"], ["correct", "stop"], ["chatter", "go"]] as const) {
    const r = rig(t, answers(`{"messages":[{"i":0,"intent":"${intent}","suggest":"${verb}"}]}`));
    engage(r.d, "review");
    r.io.events.push(command(1, `rename it, and ${verb}`));
    await pass(r);
    await tick(r.d);
    assert.deepEqual(replies(r.io).map((entry) => entry.text), [`Did you mean \`/abox ${verb}\`?`]);
    assert.equal(record(r.d).state, "review", `${intent} + ${verb}: nothing started`);
    assert.equal(r.d.store.list().length, 0);
    assert.ok(processed(r.d, 1) && acked(r.io, 1));
    assert.equal(record(r.d).chatter?.length, 1, "recorded like chatter");
  }
  const q = rig(t, answers('{"messages":[{"i":0,"intent":"question","suggest":"go"}]}'));
  running(q.d);
  q.io.events.push(command(1, "is the parser done? then go"));
  await pass(q);
  await tick(q.d);
  assert.deepEqual(replies(q.io).map((entry) => entry.text), ["Did you mean `/abox go`?"]);
  assert.deepEqual(record(q.d).explore?.asked.map((entry) => entry.text), ["is the parser done? then go"]);
  assert.equal(q.prompts.length, 0, "no steer");
});

test("a command whose go is beside a revise held for its yes: the confirmation alone, no Did you mean", async (t) => {
  const at4 = { source: "fake", thread: "o/a#4" };
  const asks = [{ topic: "Database", question: "Postgres or SQLite?", recommended: "Postgres" }, { topic: "Port", question: "Which port?", recommended: "8080" }];
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"revise","suggest":"go"}],"revise":[{"n":1,"was":"Postgres","now":"SQLite"}]}'));
  engage(r.d, "review");
  openRound(r.d, at4, "lead", asks, []);
  for (const [n, text] of [[1, "Postgres"], [2, "8080"]] as const) decide(r.d, at4, n, text, "reply", "alice", []);
  r.io.events.push(command(1, "change decision 1: use SQLite, then go"));
  await pass(r);
  await tick(r.d);
  const said = r.io.events.replies.map((entry) => entry.text);
  assert.equal(said.length, 1, said.join(" | "));
  assert.match(said[0]!, /This changes decision 1 \(Database\): Postgres → SQLite\./);
  assert.equal(record(r.d).confirm?.changes[0]?.now, "SQLite", "the revise held for its yes");
});

test("the order: the batch said before a command goes first, as its own call; the command's starts after its result", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"steer"}]}'));
  running(r.d);
  r.io.events.push(message(1, "first thought"));
  r.io.events.push(command(2, "use tabs"));
  r.io.events.push(message(3, "said after"));
  await pass(r);
  assert.equal(r.asks.length, 1);
  assert.deepEqual(asked(r, 0), ["first thought"]);
  await tick(r.d);
  assert.equal(r.asks.length, 2, "the command's call, once the batch's result is applied");
  assert.deepEqual(asked(r, 1), ["use tabs"]);
  assert.deepEqual(record(r.d).inbox?.map((entry) => entry.text), ["said after"], "a later message waits behind the command");
  await tick(r.d);
  assert.deepEqual(r.prompts.map((prompt) => /first thought/.test(prompt) ? "batch" : /use tabs/.test(prompt) ? "command" : prompt), ["batch", "command"]);
  assert.ok(processed(r.d, 2));
});

test("chatter and a failure keep the command's state meaning; a steer on a paused task is kept for its next session", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"chatter"}]}', "not json", "not json", '{"messages":[{"i":0,"intent":"steer"}]}'));
  engage(r.d, "paused");
  const paused = "It is paused. `/abox resume` continues it, and `/abox stop` ends it.";
  r.io.events.push(command(1, "thanks"));
  await pass(r);
  await tick(r.d);
  r.io.events.push(command(2, "hmm"));
  await pass(r);
  await tick(r.d);
  // asked once more before it counts
  await tick(r.d);
  const texts = r.io.events.replies.map((entry) => entry.text);
  assert.equal(texts.filter((text) => text.replace(FOOTER, "").endsWith(paused)).length, 2);
  assert.doesNotMatch(texts.join("\n"), /could not read|What should abox do/, "never the interpreter's own replies");
  assert.equal(record(r.d).chatter, undefined, "a command is never recorded as chatter");
  assert.equal(record(r.d).steers, undefined);
  r.io.events.push(command(3, "also add a test"));
  await pass(r);
  await tick(r.d);
  assert.deepEqual(record(r.d).steers?.map((steer) => steer.text), ["also add a test"]);
  assert.equal(record(r.d).state, "paused");
  assert.ok([1, 2, 3].every((id) => processed(r.d, id) && acked(r.io, id)));
  // the kept steer says how to go on
  assert.equal(r.io.events.replies.at(-1)?.text.replace(FOOTER, ""), "Kept for the agent's next session. The task is paused: `/abox resume` continues it.");
});

test("a waiting label added by hand (no round, no budget, no approval): a command read as a steer is triaged, never kept unseen", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"steer"}]}'));
  r.d.state.data.threads["fake:o/a#4"] = { state: "waiting", on: "answers", rounds: 1, repo: "o/a" };
  r.io.events.push(command(1, "also add a test"));
  await pass(r);
  await tick(r.d);
  assert.equal(record(r.d).steers, undefined, "not kept: no session would read it");
  const started = r.events.find((e) => e.stage === "run_started");
  assert.deepEqual([started?.re_triage, started?.trigger], [true, { ref: "1", author: "alice" }], "its re-triage began");
});

test("a question from a command goes to the explorer; the run goes on untouched", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"question"}]}'));
  running(r.d);
  r.io.events.push(command(1, "why a regular expression here?"));
  await pass(r);
  await tick(r.d);
  assert.deepEqual(record(r.d).explore?.asked.map((entry) => entry.text), ["why a regular expression here?"]);
  assert.equal(r.prompts.length, 0);
  assert.ok(r.d.store.get("20261122T110000000Z-oa4"));
  assert.ok(processed(r.d, 1) && acked(r.io, 1));
});

test("a command on the pull request: its intent applied with its own place, answered on the pull request", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"correct","suggest":"status"}]}'));
  engage(r.d, "review");
  r.io.events.push(command(1, "rename it", { thread: "o/a#104", reply_to: "pull:104", location: { path: "a.ts", line: 3 } }));
  await pass(r);
  assert.equal(record(r.d).inbox, undefined, "never the issue's inbox");
  await tick(r.d);
  assert.ok(replies(r.io).length > 0);
  assert.ok(replies(r.io).every((entry) => entry.thread === "o/a#104" && entry.reply_to === "pull:104"), JSON.stringify(replies(r.io)));
  assert.ok(processed(r.d, 1) && acked(r.io, 1));
  assert.notEqual(record(r.d).state, "review", "a correction started");
});

test("a task stopped while its command is read: the command is settled, nothing starts", async (t) => {
  const r = rig(t, answers('{"messages":[{"i":0,"intent":"steer"}]}'));
  running(r.d);
  r.io.events.push(command(1, "use tabs"));
  r.io.events.push(command(2, "stop"));
  await pass(r);
  await drainInterpreted(r.d);
  assert.equal(record(r.d).state, "cancelled");
  assert.equal(r.prompts.length, 0);
  assert.ok(processed(r.d, 1) && acked(r.io, 1));
  assert.equal(r.d.state.data.mentions.pending.length, 0);
});

test("a restart while the command's call is pending: unsettled, given again, asked again, then applied", async (t) => {
  let release: (text: string) => void = () => {};
  const r = rig(t, async (body) => {
    if (r.asks.length === 1) return await new Promise(() => {});
    return await new Promise((resolve) => (release = (text) => resolve({ text, model: body.model, costUSD: 0, unpriced: true })));
  });
  running(r.d);
  r.io.events.push(command(1, "use tabs"));
  await pass(r);
  assert.equal(processed(r.d, 1), false);
  r.d = r.restart();
  await pass(r);
  assert.equal(r.asks.length, 2, "asked again");
  release('{"messages":[{"i":0,"intent":"steer"}]}');
  await tick(r.d);
  assert.equal(r.prompts.length, 1);
  assert.match(r.prompts[0]!, /use tabs/);
  assert.ok(processed(r.d, 1));
});
