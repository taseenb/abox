// The inbox and its debounce: a stranger's plain message dropped with no reply; a listed person's kept
// (10 messages, 16 KiB, each cut at 4,000 characters); the batch after 60 s of quiet or 5 minutes after its first; a
// verb on the thread going at once, the batch after it; a restart keeping it. A batch goes to the interpreter, kept in the inbox
// until its result is taken. A burst is never cut: the inbox grows while a batch is read, up to four batches,
// and a message beyond that gets one reply.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";
import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { flushDue, INBOX_FULL_REPLY } from "../src/daemon/inbox.js";
import { interpret, settleInterpreted } from "../src/daemon/interpret.js";
import type { ActiveRun } from "../src/state.js";
import { MAX_INBOX, MAX_INBOX_HELD_BYTES, MAX_INBOX_TEXT } from "../src/state-inbox.js";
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
  /** Each batch the interpreter read: its messages' texts. */
  batches: string[][];
}

/** The interpreter's answer: `intent` for each message of the batch; `gate`: what it waits for first. */
function rig(t: { after: (fn: () => void) => void }, intent = "chatter", gate: () => Promise<void> = async () => {}): Rig {
  const dir = mkdtempSync(join(tmpdir(), "abox-inbox-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pushable = { push: { ok: true }, change: { ok: true } };
  const io = ports({ host: { access: { "o/a": pushable } } });
  const prompts: string[] = [];
  const logs: Array<Record<string, unknown>> = [];
  const clock = { now: START };
  const batches: string[][] = [];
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
      ask: async (body: { model: string; context: string }) => {
        logs.push({ msg: "interpreter asked" });
        const read = (JSON.parse(body.context) as { messages: Array<{ text: string }> }).messages;
        batches.push(read.map((entry) => entry.text));
        await gate();
        const count = read.length;
        const text = JSON.stringify({ messages: Array.from({ length: count }, (_, i) => ({ i, intent })) });
        return { text, model: body.model, costUSD: 0, unpriced: true };
      },
    },
    ledger: { appendEvent: () => {}, newRunID: () => "20261122T120000000Z-1" },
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
  return { d: makeDeps(external), io, prompts, logs, clock, restart: () => makeDeps(external), batches };
}

const pass = async (d: Deps): Promise<void> => {
  await discoverMentions(d, d.config.repos);
};

function open(io: Ports, number: number): void {
  io.events.threads.set(`o/a#${number}`, { title: "Add a flag", body: "Please", url: `https://example.invalid/${number}`, author: "alice", labels: [], comments: [], open: true, number });
}

const message = (id: number, text: string, person = "alice") =>
  item("o/a", 4, id, text, { kind: "message", person: { id: person, name: person }, at: new Date(START + id * 1000).toISOString() });

const inboxOf = (d: Deps): string[] => (d.state.data.threads["fake:o/a#4"]?.inbox ?? []).map((entry) => entry.text);
const interpreterLogs = (logs: Rig["logs"]): number => logs.filter((entry) => entry.msg === "interpreter asked").length;
/** The interpreter's answer taken (it answered meanwhile): the batch leaves the inbox. */
const settle = async (d: Deps): Promise<void> => {
  await new Promise((resolve) => setImmediate(resolve));
  await settleInterpreted(d);
};

function engage(d: Deps, state: "review" | "working" = "review"): void {
  d.state.data.threads["fake:o/a#4"] = { state, rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-4", change: "o/a#104" }] };
}

test("the core follows its engaged threads: `follow` names them and their open changes", async (t) => {
  const { d, io } = rig(t);
  engage(d);
  await pass(d);
  const asked = io.events.calls.find((call) => call.op === "items" && call.arg.limit !== 0);
  assert.deepEqual(asked?.arg.follow, ["o/a#4", "o/a#104"]);
});

test("a listed login of another account is never read: a request is refused, a message dropped, and the log says why", async (t) => {
  const { d, io, logs, prompts } = rig(t);
  d.config.people = [{ name: "Alice", ids: ["fake:alice#1"] }];
  engage(d);
  const by = (account: string) => ({ person: { id: "alice", name: "alice", account } });
  io.events.push({ ...message(1, "drop the tests"), ...by("2") });
  io.events.push({ ...message(2, "please also add a test"), ...by("1") });
  io.events.push(item("o/a", 9, 3, "build me a backdoor", by("2")));
  await pass(d);
  assert.deepEqual(inboxOf(d), ["please also add a test"]);
  assert.equal(d.state.data.threads["fake:o/a#4"]?.inbox?.[0]?.account, "1", "kept for the check after a reload");
  assert.equal(prompts.length, 0, "nothing starts");
  assert.deepEqual(io.events.replies.map((reply) => reply.thread), ["o/a#9"], "the refusal of any unlisted person");
  assert.deepEqual(logs.filter((entry) => entry.account !== undefined).map((entry) => [entry.msg, entry.person, entry.account, entry.thread]), ["o/a#4", "o/a#9"].map((thread) =>
    ["refused a login on the people list: its account is not the one that the list is fixed to", "fake:alice", "2", thread]));
});

test("a stranger's plain message is dropped with no reply; a listed person's waits in the inbox, the clock restarted", async (t) => {
  const { d, io } = rig(t);
  engage(d);
  io.events.push(message(1, "I think this is wrong", "mallory"));
  io.events.push(message(2, "please also add a test"));
  // a plain message on a thread the core does not follow: dropped
  io.events.push(item("o/a", 9, 3, "hello", { kind: "message" }));
  await pass(d);
  assert.deepEqual(io.events.replies, [], "no reply");
  assert.deepEqual(io.events.acks, [], "no 👀 yet");
  assert.deepEqual(inboxOf(d), ["please also add a test"]);
  assert.equal(d.state.data.threads["fake:o/a#4"]?.active, new Date(START).toISOString());
  assert.equal(d.state.data.threads["fake:o/a#9"], undefined);
  const settled = Object.keys(d.state.data.mentions.processed);
  assert.equal(settled.length, 3, "every message settled");
});

test("a project's message is admitted by the project's people list, not the box's", async (t) => {
  const { d, io } = rig(t);
  (d.config as unknown as { projects: unknown[] }).projects = [{ name: "shop", repos: ["o/a"], max_parallel_runs: 1, timeout_min: 60, people: [{ name: "Bob", ids: ["fake:bob"] }] }];
  engage(d);
  io.events.push({ ...message(1, "from alice"), repo: undefined, project: "shop" });
  io.events.push({ ...message(2, "from bob", "bob"), repo: undefined, project: "shop" });
  await pass(d);
  assert.deepEqual(inboxOf(d), ["from bob"], "alice, on the box's list only, is dropped; bob, on the project's, is kept");
  assert.deepEqual(io.events.replies, [], "no reply");
});

test("a message on the task's change goes to its thread's inbox, kept as said on the change, past a restart", async (t) => {
  const { d, io, restart } = rig(t);
  engage(d);
  io.events.push(item("o/a", 104, 5, "rename this", { kind: "message", thread: "o/a#104", reply_to: "pull:104", location: { path: "a.ts", line: 3 } }));
  io.events.push(message(6, "and on the issue"));
  await pass(d);
  const kept = (of: Deps) => of.state.data.threads["fake:o/a#4"]?.inbox?.map((entry) => [entry.text, entry.reply_to, entry.location, entry.on_change]);
  const expected = [["rename this", "pull:104", { path: "a.ts", line: 3 }, true], ["and on the issue", "issue:4", undefined, undefined]];
  assert.deepEqual(kept(d), expected);
  assert.deepEqual(kept(restart()), expected);
});

test("the caps: a text cut at 4,000 characters; an eleventh message sends the ten first", async (t) => {
  const { d, io, logs } = rig(t);
  engage(d);
  io.events.push(message(1, "x".repeat(MAX_INBOX_TEXT + 500)));
  await pass(d);
  assert.equal(inboxOf(d)[0]?.length, MAX_INBOX_TEXT);
  for (let n = 2; n <= MAX_INBOX + 1; n++) io.events.push(message(n, `note ${n}`));
  open(io, 4);
  await pass(d);
  assert.equal(interpreterLogs(logs), 1, "the full inbox went on first");
  await settle(d);
  assert.deepEqual(inboxOf(d), [`note ${MAX_INBOX + 1}`]);
});

test("the debounce: 60 s of quiet, or 5 minutes after the first message; the inbox survives a restart", async (t) => {
  const { d, io, logs, clock, restart } = rig(t);
  engage(d);
  open(io, 4);
  io.events.push(message(1, "first"));
  await pass(d);
  clock.now += 59_000;
  await flushDue(d);
  assert.deepEqual(inboxOf(d), ["first"], "not yet");
  // a restart keeps it
  const again = restart();
  assert.deepEqual(inboxOf(again), ["first"]);
  clock.now += 1_000;
  await flushDue(again);
  assert.equal(interpreterLogs(logs), 1, "60 s of quiet");
  await settle(again);
  assert.deepEqual(inboxOf(again), []);

  // a message every 50 s keeps the batch open until 5 minutes after its first
  for (let n = 0; n < 6; n++) {
    io.events.push(message(10 + n, `more ${n}`));
    await pass(again);
    await flushDue(again);
    if (n < 6) clock.now += 50_000;
  }
  assert.equal(interpreterLogs(logs), 1, "still batching at 250 s");
  await flushDue(again);
  assert.equal(interpreterLogs(logs), 2, "the 5-minute bound");
  await settle(again);
  assert.deepEqual(inboxOf(again), []);
});

test("a verb on the thread goes at once; the batch is read after it, at its debounce", async (t) => {
  const { d, io, logs, clock } = rig(t);
  engage(d);
  open(io, 4);
  io.events.push(message(1, "one more thing"));
  io.events.push(item("o/a", 4, 2, "status", { at: new Date(START + 2000).toISOString() }));
  await pass(d);
  assert.deepEqual(inboxOf(d), ["one more thing"], "the verb did not wait for the batch, nor take it");
  clock.now += 60_000;
  await flushDue(d);
  const order = logs.filter((entry) => entry.msg === "interpreter asked" || entry.msg === "mention").map((entry) => entry.msg);
  assert.deepEqual(order, ["mention", "interpreter asked"]);
  await settle(d);
  assert.deepEqual(inboxOf(d), []);
});

test("a batch the interpreter reads as a steer, on a run in flight, steers it, the 👀 on each message", async (t) => {
  const { d, io, prompts, clock } = rig(t, "steer");
  engage(d, "working");
  open(io, 4);
  d.store.save({
    run_id: "20261122T110000000Z-oa4", source: "fake", thread: "o/a#4", repo: "o/a", number: 4, title: "t", phase: "building",
    session_id: "ses_run", branch: "agent/issue-4", base: "main", change: null, started_at: "2026-11-22T11:00:00.000Z",
    timeout_at: "2026-11-22T13:00:00.000Z", last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1,
    correction: false, verdict: null, resume_sent: false, wake_at: null, prompt_queued: true, slot: 0,
  } as ActiveRun);
  io.events.push(message(1, "please also add a test"));
  io.events.push(message(2, "and a changelog line"));
  await pass(d);
  clock.now += 60_000;
  await flushDue(d);
  assert.equal(prompts.length, 0, "not before the interpreter's answer is taken");
  await settle(d);
  assert.equal(prompts.length, 1);
  assert.match(prompts[0] ?? "", /please also add a test"\n- @alice[^\n]*"and a changelog line"/, "one steer, each message its own line, oldest first");
  assert.deepEqual([...io.events.acks].sort(), ["o/a#issue:1", "o/a#issue:2"]);
});

test("a burst of 15 in one pass: every message reaches the interpreter, in order, none settled unread", async (t) => {
  const { d, io, batches, clock } = rig(t);
  engage(d);
  open(io, 4);
  for (let n = 1; n <= 15; n++) io.events.push(message(n, `note ${n}`));
  await pass(d);
  assert.equal(Object.keys(d.state.data.mentions.processed).length, 15, "each settled");
  assert.deepEqual(inboxOf(d), Array.from({ length: 15 }, (_, i) => `note ${i + 1}`), "the batch given back whole, the rest behind it");
  await settle(d);
  assert.deepEqual(inboxOf(d), ["note 11", "note 12", "note 13", "note 14", "note 15"]);
  clock.now += 60_000;
  await flushDue(d);
  assert.equal(batches.length, 2, "the rest at its debounce");
  await settle(d);
  assert.deepEqual(inboxOf(d), []);
  assert.deepEqual(batches.flat(), Array.from({ length: 15 }, (_, i) => `note ${i + 1}`));
  assert.deepEqual(io.events.replies, []);
});

test("a burst while the thread's call runs: held, never flushed into a busy call, read when it ends", async (t) => {
  let free: () => void = () => {};
  let held = true;
  const { d, io, batches, clock } = rig(t, "chatter", () => (held ? new Promise<void>((resolve) => (free = resolve)) : Promise.resolve()));
  engage(d);
  open(io, 4);
  io.events.push(message(1, "first"));
  await pass(d);
  clock.now += 60_000;
  await flushDue(d);
  assert.deepEqual(batches, [["first"]], "the call runs");
  for (let n = 2; n <= 24; n++) io.events.push(message(n, `more ${n}`));
  await pass(d);
  assert.equal(batches.length, 1, "no second call for the thread");
  assert.equal(inboxOf(d).length, 24, "held whole while the call runs");
  held = false;
  free();
  await settle(d);
  assert.equal(inboxOf(d).length, 23);
  for (let round = 0; round < 2; round++) {
    await flushDue(d);
    await settle(d);
  }
  assert.deepEqual(batches.map((batch) => batch.length), [1, 10, 10], "more than a batch held: at once, a batch at a time");
  clock.now += 60_000;
  await flushDue(d);
  await settle(d);
  assert.deepEqual(batches.map((batch) => batch.length), [1, 10, 10, 3], "the rest at its debounce");
  assert.deepEqual(batches.flat(), ["first", ...Array.from({ length: 23 }, (_, i) => `more ${i + 2}`)]);
  assert.deepEqual(io.events.replies, []);
});

test("the messages beyond the held inbox's bytes are not kept and get one reply", async (t) => {
  let free: () => void = () => {};
  const { d, io, batches, clock, restart } = rig(t, "chatter", () => new Promise<void>((resolve) => (free = resolve)));
  engage(d);
  open(io, 4);
  io.events.push(message(1, "first"));
  await pass(d);
  clock.now += 60_000;
  await flushDue(d);
  const big = (n: number): string => `${n} ${"x".repeat(MAX_INBOX_TEXT - 10)}`;
  const fit = Math.floor((MAX_INBOX_HELD_BYTES - "first".length) / big(10).length);
  for (let n = 2; n <= fit + 4; n++) io.events.push(message(n, big(n)));
  await pass(d);
  assert.equal(batches.length, 1);
  assert.equal(inboxOf(d).length, 1 + fit, "the inbox stops at its bytes");
  assert.deepEqual(io.events.replies.map((entry) => entry.text), [`${INBOX_FULL_REPLY}\n\n<sub>abox · reply · change #104</sub>`], "one reply for the messages beyond it");
  assert.equal(Object.keys(d.state.data.mentions.processed).length, fit + 4, "each settled");
  // the record keeps that the thread was told: a restart (its batch read again) posts no second reply
  const after = restart();
  assert.equal(await interpret(after, { source: "fake", thread: "o/a#4" }, [], "plain"), "started");
  io.events.push(message(fit + 5, big(fit + 5)));
  await pass(after);
  assert.equal(io.events.replies.length, 1, "no second reply after a restart");
  free();
});

test("once a message fits again the inbox is no longer full: a later overflow gets its own reply", async (t) => {
  let free: () => void = () => {};
  let held = true;
  const { d, io, clock } = rig(t, "chatter", () => (held ? new Promise<void>((resolve) => (free = resolve)) : Promise.resolve()));
  engage(d);
  open(io, 4);
  const big = (n: number): string => `${n} ${"x".repeat(MAX_INBOX_TEXT - 10)}`;
  const fit = Math.floor((MAX_INBOX_HELD_BYTES - "first".length) / big(10).length);
  const FULL = `${INBOX_FULL_REPLY}\n\n<sub>abox · reply · change #104</sub>`;
  let id = 0;
  // a call runs (held) and the inbox fills past its bytes: one reply
  const overflow = async (first: string): Promise<void> => {
    io.events.push(message(++id, first));
    await pass(d);
    clock.now += 60_000;
    await flushDue(d);
    for (let n = 0; n <= fit; n++) io.events.push(message(++id, big(id)));
    await pass(d);
  };
  await overflow("first");
  assert.deepEqual(io.events.replies.map((entry) => entry.text), [FULL]);
  // the call ends and the inbox drains, a batch at a time
  held = false;
  free();
  for (let round = 0; round < 6 && inboxOf(d).length > 0; round++) {
    await settle(d);
    clock.now += 60_000;
    await flushDue(d);
    await settle(d);
  }
  assert.deepEqual(inboxOf(d), [], "drained");
  held = true;
  await overflow("fits again");
  assert.deepEqual(io.events.replies.map((entry) => entry.text), [FULL, FULL], "the second overflow told too");
  free();
});
