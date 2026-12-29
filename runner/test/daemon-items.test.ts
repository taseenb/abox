/**
 * The core on work items, on the contracts' fakes alone (test/fake-ports.ts): what an item does by who
 * asked and where, the refusals' throttles, the queue's limit, the day's cap, a stop, an id given twice, the pass's
 * acknowledgement, and a back-off. No GitHub: the fake event source and repo host are all the outside there is.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { utcDay } from "../src/budgets.js";
import { HarnessError, HostError } from "../src/contracts.js";
import { admit, targetOf } from "../src/daemon/admit.js";
import { Pumps } from "../src/daemon/pump.js";
import { dropThread, originOf } from "../src/daemon/threads.js";
import { readHandoff, storeHandoff } from "../src/daemon/handoffs.js";
import { noneHandoff } from "../src/daemon/pause.js";
import { isNotFound } from "../src/daemon/items.js";
import { writeBoxStatus } from "../src/daemon/status.js";
import { MAX_PENDING_MENTIONS, MAX_REFUSALS_PER_POLL } from "../src/daemon/mentions.js";
import { TOLD_KEPT, withTold, type Told } from "../src/state-refusals.js";
import type { PendingMention } from "../src/state.js";
import { STOPPED_BY_USER } from "../src/run/blockclass.js";
import { item, type Ports } from "./fake-ports.js";
import { logs, NOW, REFUSAL, REFUSED, acknowledged, open, pass, rig, running, stateOf, transitions } from "./daemon-rig.js";

test("a thread or a session is gone by the error's kind: a failed read of thread 404 is not that", () => {
  assert.equal(isNotFound(new HostError("transient", "GitHub GET repos/o/r/issues/404 failed: Bad Gateway (HTTP 502)")), false);
  assert.equal(isNotFound(new HarnessError("unavailable", "session 404 not found yet")), false);
  assert.equal(isNotFound(new Error("connect ENOENT: not found")), false);
  assert.equal(isNotFound(new HostError("refused", "GitHub GET repos/o/r/issues/7 failed: Not Found (HTTP 404)")), true);
  assert.equal(isNotFound(new HarnessError("not_found", "no session s1")), true);
});

test("admit: a person on the list that applies is routed; any other is refused", () => {
  const box = { people: [{ name: "Alice", ids: ["github:Alice", "slack:U1"] }], projects: [] };
  const signal = (id: string, _unused: boolean, repo = "o/a", source = "github") => ({ source, repo, person: { id, name: id } });
  assert.equal(admit(box, signal("alice", false)), "route", "listed: routed");
  assert.equal(admit(box, signal("ALICE", false)), "route", "ids compare without case");
  assert.equal(admit(box, signal("mallory", true)), "unlisted", "not listed: refused");
  assert.equal(admit(box, signal("alice", true, "o/a", "gitlab")), "unlisted", "the source is part of the id");
  assert.equal(admit(box, signal("u1", true, "o/a", "slack")), "route");
  assert.equal(admit({ people: [], projects: [] }, signal("alice", true)), "unlisted", "an empty list admits nobody");

  // a project's own list replaces the box's for its repositories; a project without one takes the box's
  const projects = [
    { repos: ["O/Shop"], people: [{ name: "Bob", ids: ["github:bob"] }] },
    { repos: ["o/tools"] },
  ];
  const withProjects = { people: box.people, projects };
  assert.equal(admit(withProjects, signal("bob", false, "o/shop")), "route", "the project's list, the slug without case");
  assert.equal(admit(withProjects, signal("alice", true, "o/shop")), "unlisted", "the box's list does not apply there");
  assert.equal(admit(withProjects, signal("bob", true, "o/a")), "unlisted", "the project's list applies only to its repositories");
  const removed = { ...withProjects, projects: withProjects.projects.map((project) => ({ ...project, draining: true as const })) };
  assert.equal(admit(removed, signal("bob", true, "o/shop")), "unlisted", "a removed project's list admits nobody");
  assert.equal(admit(removed, signal("alice", false, "o/shop")), "route", "the box's list applies again");
  assert.equal(admit(withProjects, signal("alice", false, "o/tools")), "route", "a project without a list: the box's");
  assert.equal(admit({ people: box.people, projects: [{ repos: ["o/shop"], people: [] }] }, signal("alice", true, "o/shop")), "unlisted", "an empty project list admits nobody there");
});

test("admit: an entry fixed to an account admits that account alone, under that login alone", () => {
  const box = { people: [{ name: "Alice", ids: ["github:Alice#583231"] }, { name: "Bob", ids: ["github:bob"] }], projects: [] };
  const by = (id: string, account?: string) => admit(box, { source: "github", repo: "o/a", person: { id, name: id, ...(account !== undefined ? { account } : {}) } });
  assert.equal(by("alice", "583231"), "route");
  assert.equal(by("alice", "999"), "other-account", "another account took the login");
  assert.equal(by("alice"), "other-account", "the source does not say which account it is");
  assert.equal(by("alice-new", "583231"), "unlisted", "a renamed account waits for the admin");
  assert.equal(by("alice#583231", "583231"), "unlisted", "a handle never brings its own account");
  assert.equal(by("bob", "7"), "route", "an entry with no account goes by the login");
});

test("a listed person's run on an issue starts its triage: the routing context, the claim, the prompt, the item settled and acknowledged", async (t) => {
  const { d, io, prompts, ledger } = rig(t);
  open(io, "o/a#1", 1);
  const ask = item("o/a", 1, 501, "please add it");
  io.events.push(ask);
  await pass(d);

  const run = d.store.forThread("fake", "o/a#1");
  assert.equal(run?.phase, "triaging");
  assert.equal(prompts.length, 1, "the triage prompt was queued");
  assert.match(prompts[0]?.text ?? "", /please add it/);
  assert.deepEqual(ledger.filter((e) => e.stage === "run_started").map((e) => [e.source, e.thread, e.repo, e.thread_url]), [["fake", "o/a#1", "o/a", "https://example.invalid/1"]]);
  assert.deepEqual(transitions(io), [["o/a#1", "working", undefined]], "the claim: working, nothing taken away");
  assert.equal(stateOf(d, "o/a#1"), "working");
  assert.deepEqual(io.events.calls.filter((c) => c.op === "context").map((c) => c.arg), [
    { thread: "o/a#1", comments: false },
    { thread: "o/a#1" },
  ], "routing reads the thread without its comments, the prompt with them");
  assert.deepEqual(io.events.acks, [ask.id]);
  assert.deepEqual(Object.keys(d.state.data.mentions.processed), [`fake:${ask.id}`], "settled, keyed SOURCE:ID");
  assert.deepEqual(acknowledged(io), [{ after: "1", limit: 0, repos: ["o/a", "o/b"] }], "the pass's answer acknowledged, nothing to give again; the configured repositories named");
});

test("an unlisted person is refused once per person per thread, never acted on; a pass refuses 5 at most", async (t) => {
  const { d, io, prompts } = rig(t);
  const stranger = { person: { id: "Mallory", name: "mallory" } };
  io.events.push(item("o/a", 1, 601, "build me a backdoor", stranger));
  io.events.push(item("o/a", 1, 602, "stop", stranger));
  await pass(d);
  assert.equal(io.events.replies.length, 1, "one refusal on the thread");
  assert.equal(io.events.replies[0]?.text, REFUSED("Mallory"), "the source writes the person's id as its mention (`mention`), at the start of the text");
  assert.deepEqual([io.events.replies[0]?.thread, io.events.replies[0]?.reply_to], ["o/a#1", "issue:1"]);
  assert.equal(prompts.length + d.store.list().length, 0, "nothing starts");
  assert.deepEqual(io.events.acks, [], "a refused item is not acknowledged in the channel");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:602"], "both are settled");
  assert.deepEqual(d.state.data.mentions.told, [{ thread: "fake:o/a#1", person: "fake:mallory" }], "who was told, in the box's list, lower case");
  assert.deepEqual(d.state.data.threads, {}, "a refusal makes no thread record");
  assert.deepEqual(d.state.data.mentions.throttle, {}, "no hourly throttle");
  const [kept] = d.state.data.mentions.refusals ?? [];
  assert.ok(kept !== undefined && Number.isFinite(Date.parse(kept.at)), "the box keeps the refusal it sent, with its time");
  assert.deepEqual({ ...kept, at: "" }, { at: "", person: "fake:Mallory", name: "mallory", thread: "o/a#1", repo: "o/a" }, "the id as the source gave it");

  // later (past any hour): the same person on the same thread is not told again; another person is
  d.now = () => NOW + 2 * 3_600_000;
  io.events.push(item("o/a", 1, 603, "please?", stranger));
  io.events.push(item("o/a", 1, 604, "me too", { person: { id: "eve", name: "eve" } }));
  await pass(d);
  assert.deepEqual(io.events.replies.map((reply) => reply.text), [REFUSED("Mallory"), REFUSED("eve")]);
  assert.deepEqual(d.state.data.mentions.told, [{ thread: "fake:o/a#1", person: "fake:eve" }, { thread: "fake:o/a#1", person: "fake:mallory" }]);

  // who was told is the box's, not a task's: a dropped thread tells no one again
  dropThread(d, { source: "fake", thread: "o/a#1" });
  io.events.push(item("o/a", 1, 605, "again", stranger));
  await pass(d);
  assert.equal(io.events.replies.length, 2, "not told again");

  for (let n = 10; n < 17; n++) io.events.push(item("o/b", n, 700 + n, "x", stranger));
  await pass(d);
  assert.equal(io.events.replies.length - 2, MAX_REFUSALS_PER_POLL, "5 refusals a pass");
  assert.equal(Object.keys(d.state.data.mentions.processed).filter((id) => id.startsWith("fake:o/b#")).length, 7, "all settled");
});

// --- a backlog's refusals: the newest first, none on a closed thread ---

/** A stranger's `/abox` on thread N, said N minutes past noon (the page gives it oldest first). */
const late = (repo: string, n: number, fields: Partial<ReturnType<typeof item>> = {}) =>
  item(repo, n, 4000 + n, "fix it", { person: { id: `s${n}`, name: `s${n}` }, at: `2026-11-22T12:${String(n).padStart(2, "0")}:00Z`, ...fields });

test("a backlog of 7 strangers on 7 threads: the 5 newest answered, newest first, all 7 settled", async (t) => {
  const { d, io } = rig(t);
  for (let n = 1; n <= 7; n++) io.events.push(late("o/a", n));
  await pass(d);
  assert.deepEqual(io.events.replies.map((reply) => reply.thread), ["o/a#7", "o/a#6", "o/a#5", "o/a#4", "o/a#3"], "the newest five, newest first");
  assert.equal(Object.keys(d.state.data.mentions.processed).length, 7, "every one settled");
  assert.deepEqual(acknowledged(io), [{ after: "7", limit: 0, repos: ["o/a", "o/b"] }], "nothing given again");

  // a tie on `at` keeps the page's order; the four kinds share the budget, newest first
  const { d: d2, io: io2 } = rig(t);
  io2.events.push(item("o/x", 1, 4101, "fix it", { at: "2026-11-22T12:01:00Z" }));
  io2.events.push(late("o/a", 2, { at: "2026-11-22T12:05:00Z" }));
  io2.events.push(late("o/a", 3, { at: "2026-11-22T12:05:00Z" }));
  io2.events.push(item("o/x", 4, 4104, "fix it", { at: "2026-11-22T12:09:00Z" }));
  await pass(d2);
  assert.deepEqual(io2.events.replies.map((reply) => reply.thread), ["o/x#4", "o/a#2", "o/a#3", "o/x#1"]);
});

test("an `at` that does not parse sorts as the oldest: of 6 strangers, the undated one is the one left unanswered", async (t) => {
  const { d, io } = rig(t);
  for (let n = 1; n <= 6; n++) io.events.push(late("o/a", n, n === 3 ? { at: "not a time" } : {}));
  await pass(d);
  assert.deepEqual(io.events.replies.map((reply) => reply.thread), ["o/a#6", "o/a#5", "o/a#4", "o/a#2", "o/a#1"], "the five dated ones, newest first");
  assert.equal(Object.keys(d.state.data.mentions.processed).length, 6, "every one settled");
  assert.equal(d.state.data.mentions.told?.some((told) => told.person === "fake:s3"), false, "the undated one was not told");
});

test("a stranger on a closed thread is settled with no reply and no budget spent; a refusal of any kind there too", async (t) => {
  const { d, io } = rig(t);
  io.events.push(late("o/a", 9, { closed: true }));
  io.events.push(item("o/x", 8, 4108, "fix it", { closed: true, at: "2026-11-22T12:08:00Z" }));
  for (let n = 1; n <= 5; n++) io.events.push(late("o/a", n));
  await pass(d);
  assert.deepEqual(io.events.replies.map((reply) => reply.thread), ["o/a#5", "o/a#4", "o/a#3", "o/a#2", "o/a#1"], "the closed ones spent none of the 5");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:4009"] !== undefined, "the stranger's settled");
  assert.ok(d.state.data.mentions.processed["fake:o/x#issue:4108"] !== undefined, "the unconfigured repository's settled");
  assert.equal(d.state.data.mentions.told?.some((told) => told.person === "fake:s9"), false, "the closed thread's stranger was not told");
  assert.deepEqual(acknowledged(io), [{ after: "7", limit: 0, repos: ["o/a", "o/b"] }], "nothing given again");
});

test("a stranger on a thread the poll did not know closed: the source's open() is asked; closed settles it unanswered, open or failed refuses", async (t) => {
  const asked = (io: Ports) => io.events.calls.filter((call) => call.op === "open").map((call) => call.arg);
  const { d, io } = rig(t);
  open(io, "o/a#9", 9);
  io.events.threads.get("o/a#9")!.open = false;
  io.events.push(late("o/a", 9));
  io.events.push(late("o/a", 8, { closed: true }));
  io.events.push(late("o/a", 2));
  await pass(d);
  assert.deepEqual(io.events.replies.map((reply) => reply.thread), ["o/a#2"], "the closed thread got no refusal; the open one did");
  assert.deepEqual(asked(io), [{ threads: ["o/a#9", "o/a#2"] }], "one question, for the threads whose `closed` is unset");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:4009"] !== undefined, "the closed thread's stranger settled");
  assert.equal(d.state.data.mentions.told?.some((told) => told.person === "fake:s9"), false, "and not told");

  // nothing owed: nothing asked; after a failed answer the refusal is posted
  const { d: quiet, io: quietIo } = rig(t);
  await pass(quiet);
  assert.deepEqual(asked(quietIo), []);
  const { d: d2, io: io2 } = rig(t);
  (io2.events as { open: unknown }).open = async () => {
    throw new Error("the host is down");
  };
  io2.events.push(late("o/a", 9));
  await pass(d2);
  assert.deepEqual(io2.events.replies.map((reply) => reply.thread), ["o/a#9"], "refused");
});

test("a listed person's command on a closed thread is acted on: the source reopens it, no refusal", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#6", 6);
  io.events.threads.get("o/a#6")!.open = false;
  io.events.push(item("o/a", 6, 4206, "add a test", { closed: true }));
  await pass(d);
  assert.deepEqual(io.events.calls.filter((call) => call.op === "reopen").map((call) => call.arg), [{ thread: "o/a#6" }], "reopened");
  assert.equal(io.events.threads.get("o/a#6")?.open, true);
  assert.equal(io.events.replies.filter((reply) => /people list|refused/.test(reply.text)).length, 0, "no refusal");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:4206"] !== undefined, "settled");
});

test("a flood of strangers across many threads leaves no thread record and a bounded list; each is told once per thread", async (t) => {
  const { d, io } = rig(t);
  const flood = (round: number) => {
    for (let n = 0; n < 12; n++) io.events.push(item("o/a", n + 1, 900 + 100 * round + n, "/abox x", { person: { id: `s${n % 3}`, name: `s${n % 3}` } }));
  };
  for (let round = 0; round < 3; round++) {
    flood(round);
    for (let pass_ = 0; pass_ < 3; pass_++) await pass(d);
  }
  assert.equal(io.events.replies.length, 12, "once per thread and person, however often they ask");
  assert.deepEqual(d.state.data.threads, {}, "no thread record");
  assert.equal(d.state.data.mentions.told?.length, 12);

  let told: Told[] | undefined;
  for (let n = 0; n < TOLD_KEPT + 50; n++) told = withTold(told, { thread: `fake:o/a#${n}`, person: "fake:s" });
  assert.equal(told?.length, TOLD_KEPT, "the list keeps the newest marks only");
  assert.deepEqual(told?.[0], { thread: `fake:o/a#${TOLD_KEPT + 49}`, person: "fake:s" });
  assert.equal(withTold(told, told![5]!).length, TOLD_KEPT, "a mark given again moves first, never twice");
});

test("the box keeps the last 20 refusals it sent, newest first, and status.json shows them", async (t) => {
  const { d, io } = rig(t);
  for (let round = 0; round < 5; round++) {
    for (let n = 0; n < 5; n++) io.events.push(item("o/a", 10 * round + n + 1, 800 + 10 * round + n, "x", { person: { id: `s${round}-${n}`, name: `s${round}-${n}` } }));
    await pass(d);
  }
  const kept = d.state.data.mentions.refusals ?? [];
  assert.equal(io.events.replies.length, 25, "each one told");
  assert.equal(kept.length, 20, "the last 20 kept");
  assert.deepEqual([kept[0]?.person, kept[0]?.thread, kept.at(-1)?.person], ["fake:s4-4", "o/a#45", "fake:s1-0"], "newest first; the oldest five gone");
  writeBoxStatus(d);
  const status = JSON.parse(readFileSync(d.paths.statusPath ?? join(d.paths.stateDir, "status.json"), "utf8")) as { refusals?: unknown[] };
  assert.deepEqual(status.refusals, kept, "status.json's refusals");
});

test("the people list that applies: a project's own replaces the box's; an empty one refuses everyone", async (t) => {
  const { d, io } = rig(t);
  d.config.projects = [{ name: "shop", repos: ["o/b"], max_parallel_runs: 1, timeout_min: 60, people: [{ name: "Bob", ids: ["FAKE:Bob"] }] }];
  io.events.push(item("o/b", 1, 801, "fix it"));
  await pass(d);
  assert.match(io.events.replies[0]?.text ?? "", /^@alice is not on this box's people list\. An admin can add you\.\n\n/, "the box's list does not apply in the project");
  open(io, "o/b#2", 2);
  io.events.push(item("o/b", 2, 802, "fix it", { person: { id: "bob", name: "bob" } }));
  await pass(d);
  const told = () => io.events.replies.filter((reply) => /people list/.test(reply.text)).length;
  assert.equal(told(), 1, "the project's person is not refused there");
  assert.ok(io.events.calls.some((call) => call.op === "context" && call.arg.thread === "o/b#2"), "the project's person's item is routed");

  d.config.people = [];
  io.events.push(item("o/a", 3, 803, "fix it"));
  await pass(d);
  assert.match(io.events.replies.at(-1)?.text ?? "", /^@alice is not on this box's people list\. An admin can add you\.\n\n/, "an empty list admits nobody");
});

// --- an item for a repository the box does not have, and a malformed one ---

const UNCONFIGURED = "`o/x` is not one of this box's repositories; an admin adds it with `sudo abox repos add o/x`\n\n<sub>abox · refused</sub>";

test("a listed person's item for a repository the box does not have is answered once per thread per hour, settled and acknowledged, never acted on", async (t) => {
  const { d, io, prompts } = rig(t);
  io.events.push(item("o/x", 1, 2001, "fix it"));
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.reply_to, r.text]), [["o/x#1", "issue:1", UNCONFIGURED]]);
  assert.equal(prompts.length + d.store.list().length, 0, "nothing starts");
  assert.deepEqual(io.events.acks, [], "not acknowledged in the channel");
  assert.ok(d.state.data.mentions.processed["fake:o/x#issue:2001"], "settled");
  assert.deepEqual(acknowledged(io), [{ after: "1", limit: 0, repos: ["o/a", "o/b"] }], "nothing given again");
  assert.equal(io.events.calls.filter((c) => c.op === "context").length, 0, "its thread is not even read");

  io.events.push(item("o/x", 1, 2002, "go?"));
  await pass(d);
  assert.equal(io.events.replies.length, 1, "the same thread within the hour: no second reply");
  assert.ok(d.state.data.mentions.processed["fake:o/x#issue:2002"], "settled all the same");

  // a disabled repository is told it is disabled, and how an admin enables it; a stranger is refused as one,
  // whatever the repository
  d.config.repos[1]!.enabled = false;
  io.events.push(item("o/b", 3, 2003, "fix it"));
  io.events.push(item("o/y", 4, 2004, "fix it", { person: { id: "mallory", name: "mallory" } }));
  await pass(d);
  assert.equal(io.events.replies[1]?.text, "`o/b` is disabled on this box; an admin enables it with `sudo abox repos set o/b --enabled true`\n\n<sub>abox · refused</sub>");
  assert.match(io.events.replies[2]?.text ?? "", REFUSAL);
  assert.deepEqual(acknowledged(io).at(-1), { after: "4", limit: 0, repos: ["o/a"] });
});

test("refusals for repositories the box does not have count against the pass's 5, with the strangers'", async (t) => {
  const { d, io } = rig(t);
  for (let n = 1; n <= 4; n++) io.events.push(item("o/x", n, 2100 + n, "fix it"));
  for (let n = 5; n <= 7; n++) io.events.push(item("o/a", n, 2100 + n, "x", { person: { id: "mallory", name: "mallory" } }));
  await pass(d);
  assert.equal(io.events.replies.length, MAX_REFUSALS_PER_POLL);
  assert.equal(Object.keys(d.state.data.mentions.processed).length, 7, "every one settled");
});

// --- the target: a repository, a project, a channel's binding, none ---

const UNLINKED = "This thread is not linked to a repository. An admin can link it in abox's config.\n\n<sub>abox · refused</sub>";

/** A chat-style signal: no repository, a channel, thread `C1/N`. */
function chat(n: number, id: number, text: string, fields: Partial<ReturnType<typeof item>> = {}): ReturnType<typeof item> {
  const { repo: _repo, ...bare } = item("o/a", n, id, text);
  return { ...bare, id: `chat:${id}`, thread: `C1/${n}`, thread_short: `c1-${n}`, reply_to: `C1/${n}`, channel: "C1", ...fields };
}

test("targetOf: the repository, a project's first repository, the channel's binding, else none or the unknown project", () => {
  const config = {
    repos: [{ slug: "o/a" }, { slug: "O/Web" }, { slug: "o/b" }],
    projects: [{ name: "shop", repos: ["o/b", "o/a"] }, { name: "old", repos: ["o/a"], draining: true as const }],
    bindings: [
      { source: "chat", channel: "C1", repo: "o/web" },
      { source: "chat", channel: "C2", project: "shop" },
      { source: "chat", channel: "C3", project: "gone" },
    ],
  };
  assert.deepEqual(targetOf(config, { source: "chat", repo: "o/x", project: "shop", channel: "C2" }), { repo: "o/x" }, "the repository first");
  assert.deepEqual(targetOf(config, { source: "chat", project: "shop", channel: "C1" }), { repo: "o/b" }, "a project: its first repository");
  assert.deepEqual(targetOf(config, { source: "chat", project: "nope" }), { project: "nope" }, "a project the box does not have");
  assert.deepEqual(targetOf(config, { source: "chat", project: "old" }), { project: "old" }, "a project a reload is draining");
  assert.deepEqual(targetOf(config, { source: "chat", channel: "C1" }), { repo: "O/Web" }, "a binding to a repository: as repos[] writes it");
  assert.deepEqual(targetOf(config, { source: "chat", channel: "C2" }), { repo: "o/b" }, "a binding to a project");
  assert.deepEqual(targetOf(config, { source: "chat", channel: "C3" }), { project: "gone" }, "a binding to a project the box does not have");
  assert.equal(targetOf(config, { source: "other", channel: "C1" }), null, "another source's channel is not bound");
  assert.equal(targetOf(config, { source: "chat", channel: "c1" }), null, "a channel is matched exactly");
  assert.equal(targetOf(config, { source: "chat" }), null, "nothing named");
});

test("a project's signal starts its task in the project, at its first repository; the project's people list applies", async (t) => {
  const { d, io, ledger } = rig(t);
  d.config.projects = [{ name: "shop", repos: ["o/b", "o/a"], max_parallel_runs: 1, timeout_min: 60, people: [{ name: "Bob", ids: ["fake:bob"] }] }];
  open(io, "o/b#1", 1);
  io.events.push(item("o/b", 1, 3001, "fix it", { repo: undefined, project: "shop" }));
  await pass(d);
  assert.match(io.events.replies[0]?.text ?? "", /^@alice is not on this box's people list\. An admin can add you\.\n\n/, "the project's list, not the box's");
  io.events.push(item("o/b", 1, 3002, "fix it", { repo: undefined, project: "shop", person: { id: "bob", name: "bob" } }));
  await pass(d);
  // the claim: the project's unit at its first repository (the rig's helper prepares no project tree, so it ends there)
  assert.deepEqual(ledger.filter((e) => e.stage === "run_started").map((e) => [e.thread, e.repo, e.project, e.repos]), [["o/b#1", "o/b", "shop", ["o/b", "o/a"]]]);
  assert.equal(d.state.data.threads["fake:o/b#1"]?.repo, "o/b");
});

test("a channel's binding to a repository or a project is the target of a signal that names none", async (t) => {
  const { d, io } = rig(t);
  d.config.projects = [{ name: "shop", repos: ["o/b"], max_parallel_runs: 1, timeout_min: 60 }];
  d.config.bindings = [{ source: "fake", channel: "C1", repo: "o/a" }, { source: "fake", channel: "C2", project: "shop" }];
  open(io, "C1/1", 1);
  open(io, "C2/2", 2);
  io.events.push(chat(1, 3101, "please add it"));
  io.events.push(chat(2, 3102, "and this", { channel: "C2", thread: "C2/2", reply_to: "C2/2", thread_short: "c2-2" }));
  await pass(d);
  assert.deepEqual([d.store.forThread("fake", "C1/1")?.repo, d.store.forThread("fake", "C1/1")?.project], ["o/a", undefined], "the binding's repository");
  // the box's one slot is taken: the project's request waits in the queue, for its first repository
  // the queue posts no note and no status of its own
  assert.doesNotMatch(io.events.replies.map((r) => r.text).join("\n"), /Queued: /);
  assert.deepEqual(d.state.data.mentions.pending.map((p) => [p.thread, p.repo]), [["C2/2", "o/b"]], "the binding's project's first repository");
});

test("a signal with no target is told once per thread that it is not linked, settled, never acted on; a stranger gets the people refusal", async (t) => {
  const { d, io, prompts } = rig(t);
  io.events.push(chat(1, 3201, "fix it"));
  io.events.push(chat(1, 3202, "go again"));
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.reply_to, r.text]), [["C1/1", "C1/1", UNLINKED]], "said once on the thread");
  assert.equal(prompts.length + d.store.list().length, 0, "nothing starts");
  assert.deepEqual(io.events.acks, [], "not acknowledged in the channel");
  assert.ok(d.state.data.mentions.processed["fake:chat:3201"] && d.state.data.mentions.processed["fake:chat:3202"], "both settled");
  assert.deepEqual(d.state.data.mentions.told, [{ thread: "fake:C1/1" }], "the box's list keeps that the thread was told");
  assert.equal(d.state.data.threads["fake:C1/1"], undefined, "no thread record");
  assert.deepEqual(acknowledged(io), [{ after: "2", limit: 0, repos: ["o/a", "o/b"] }], "nothing given again");

  d.now = () => NOW + 2 * 3_600_000;
  io.events.push(chat(1, 3203, "hello?"));
  io.events.push(chat(2, 3204, "fix it", { thread: "C1/2", reply_to: "C1/2", person: { id: "mallory", name: "mallory" } }));
  io.events.push(chat(3, 3205, "fix it", { channel: undefined, thread: "X/3", reply_to: "X/3" }));
  await pass(d);
  assert.deepEqual(io.events.replies.slice(1).map((r) => [r.thread, r.text]), [
    ["C1/2", REFUSED("mallory")],
    ["X/3", UNLINKED],
  ], "not told again past the hour; a stranger is refused by the box's list; a signal naming no channel is not linked either");
});

test("a listed person's signal for a project the box does not have is refused as an unconfigured repository's", async (t) => {
  const { d, io, prompts } = rig(t);
  d.config.bindings = [{ source: "fake", channel: "C9", project: "gone" }];
  io.events.push(item("o/a", 1, 3301, "fix it", { repo: undefined, project: "nope" }));
  io.events.push(chat(2, 3302, "fix it", { channel: "C9" }));
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => r.text), [
    "`nope` is not one of this box's projects; an admin adds it with `sudo abox project add nope OWNER/REPO...`\n\n<sub>abox · refused</sub>",
    "`gone` is not one of this box's projects; an admin adds it with `sudo abox project add gone OWNER/REPO...`\n\n<sub>abox · refused</sub>",
  ]);
  assert.equal(prompts.length + d.store.list().length, 0, "nothing starts");
  io.events.push(item("o/a", 1, 3303, "go?", { repo: undefined, project: "nope" }));
  await pass(d);
  assert.equal(io.events.replies.length, 2, "the same thread within the hour: no second reply");
  assert.equal(Object.keys(d.state.data.mentions.processed).length, 3, "all settled");
});

test("a source whose health says push is read by its pump, one items open, each page passed in the loop's turn only; the loop's discovery skips it", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#1", 1);
  const until = async (ok: () => boolean, what: string): Promise<void> => {
    for (let n = 0; !ok(); n++) {
      if (n > 200) assert.fail(`no ${what}`);
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
  };
  d.health.sources = { fake: { status: "ok", login: "fake", push: true } };
  const pumps = new Pumps(d);
  pumps.sync();
  t.after(() => pumps.stop());
  assert.deepEqual([...d.discovery.pumped], ["fake"]);
  await pass(d);
  assert.equal(io.events.calls.filter((c) => c.op === "items" && c.arg.wait === 0).length, 0, "the loop's discovery skips a pumped source");
  await until(() => io.events.calls.some((c) => c.op === "items" && c.arg.wait === 25), "open items");
  let handed = false;
  void pumps.arrived().then(() => {
    handed = true;
  });
  io.events.push(item("o/a", 1, 4001, "please add it"));
  await until(() => handed, "a page handed over");
  assert.equal(d.store.forThread("fake", "o/a#1"), null, "nothing starts beside the loop: the page waits for its turn");
  await pumps.pass();
  assert.notEqual(d.store.forThread("fake", "o/a#1"), null, "run started from the pushed signal, in the loop's turn");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:4001"], "settled");

  // the source no longer pushes: its pump stops after its open ask, and the loop polls it again
  d.health.sources = { fake: { status: "ok", login: "fake" } };
  pumps.sync();
  io.events.push(item("o/a", 2, 4002, "x"));
  await until(() => d.discovery.pumped.size === 0, "the pump stopped");
});

test("a plain message: settled without action, never answered", async (t) => {
  const { d, io, prompts } = rig(t);
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 811, "looks good to me", { kind: "message" }));
  await pass(d);
  assert.equal(prompts.length + d.store.list().length + io.events.replies.length + io.events.acks.length, 0, "nothing starts, nothing is said");
  assert.deepEqual(Object.keys(d.state.data.mentions.processed), ["fake:o/a#issue:811"], "settled");
});

const HINT = "Comment `/abox` to start, or `/abox plan` to plan first.\n\n<sub>abox · hint</sub>";
const opened = (repo: string, number: number, person = "alice") =>
  item(repo, number, number, "A new issue", { id: `${repo}#opened:${number}`, kind: "opened", person: { id: person, name: person }, ref: undefined });

test("a new thread with no command: a listed author's gets one hint, given again none; never acknowledged", async (t) => {
  const { d, io, prompts } = rig(t);
  open(io, "o/a#1", 1);
  io.events.push(opened("o/a", 1));
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.reply_to, r.text]), [["o/a#1", "issue:1", HINT]], "one hint, on the thread");
  assert.deepEqual(Object.keys(d.state.data.mentions.processed), ["fake:o/a#opened:1"], "settled");
  io.events.push(opened("o/a", 1));
  await pass(d);
  assert.equal(io.events.replies.length, 1, "the same id given again: no second hint");
  assert.equal(prompts.length + d.store.list().length + io.events.acks.length, 0, "no run, no model call, no 👀");
});

test("a project's new thread is hinted by its people list, not the box's", async (t) => {
  const { d, io } = rig(t);
  d.config.projects = [{ name: "shop", repos: ["o/a"], max_parallel_runs: 1, timeout_min: 60, people: [{ name: "Bob", ids: ["fake:bob"] }] }];
  open(io, "o/a#1", 1);
  io.events.push({ ...opened("o/a", 1), repo: undefined, project: "shop" });
  io.events.push({ ...opened("o/a", 2, "bob"), repo: undefined, project: "shop" });
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.text]), [["o/a#2", HINT]], "alice, on the box's list only, gets none; bob, on the project's, gets it");
  assert.deepEqual(Object.keys(d.state.data.mentions.processed).sort(), ["fake:o/a#opened:1", "fake:o/a#opened:2"], "both settled");
});

test("the new-thread hint: a stranger's, an unknown repository's, the switch off, a closed thread's: settled with no reply; a failed reply is given again", async (t) => {
  const { d, io } = rig(t);
  d.config.repos[1]!.new_thread_hint = false;
  for (const signal of [opened("o/a", 1, "mallory"), opened("o/b", 2), opened("o/zzz", 3), { ...opened("o/a", 5), closed: true as const }]) io.events.push(signal);
  await pass(d);
  assert.equal(io.events.replies.length, 0, "no hint");
  assert.deepEqual(Object.keys(d.state.data.mentions.processed).sort(), ["fake:o/a#opened:1", "fake:o/a#opened:5", "fake:o/b#opened:2", "fake:o/zzz#opened:3"], "all settled");

  const reply = io.events.reply;
  io.events.reply = async () => {
    throw new Error("the channel is down");
  };
  io.events.push(opened("o/a", 4));
  await pass(d);
  assert.equal(d.state.data.mentions.processed["fake:o/a#opened:4"], undefined, "not settled: given again");
  io.events.reply = reply;
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => r.text), [HINT]);
  assert.ok(d.state.data.mentions.processed["fake:o/a#opened:4"], "settled once said");
});

test("`/abox help`: the commands, a new comment, settled and acknowledged whatever the thread's state", async (t) => {
  const { d, io, prompts } = rig(t);
  open(io, "o/a#1", 1, ["agent:working"]);
  running(d, "o/a", 1);
  const help = item("o/a", 1, 821, "help");
  io.events.push(help);
  await pass(d);
  assert.equal(io.events.replies.length, 1);
  assert.equal(io.events.replies[0]?.text, [
    "- `/abox <request>`: start work on this thread, or steer a run in progress",
    "- `/abox plan`: plan the work, ask questions, and wait for approval",
    "- `/abox stop`: stop the run on this thread",
    "- `/abox retry`: run a blocked or stopped task again; text after it goes to the agent",
    "- `/abox pause`: pause the task; it hands off first and keeps its work",
    "- `/abox resume`: continue a paused task; text after it is a new direction",
    "- `/abox go`: approve a plan, or accept the recommended answers to abox's questions",
    "- `/abox status`: show what abox is doing here",
    "- `/abox help`: list these commands",
    "",
    "Options, on the command's first line: `model=`, `variant=`, `harness=`, `budget=` and `gates=` (`resume budget=+N`, `go budget=N gates=phase`).",
    "",
    "<sub>abox · help</sub>",
  ].join("\n"));
  assert.deepEqual(io.events.acks, [help.id]);
  assert.equal(prompts.length, 0, "the run is not steered");
  assert.ok(d.state.data.mentions.processed[`fake:${help.id}`], "settled");
});

test("a listed person's stop on a thread with a run stops it; the same item given again is settled already", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#1", 1, ["agent:working"]);
  const run = running(d, "o/a", 1);
  const stop = item("o/a", 1, 801, "stop");
  io.events.push(stop);
  await pass(d);
  assert.equal(d.store.get(run.run_id), null, "the run ended");
  // a person's stop is answered by the stop's reply: no block comment of its own
  assert.doesNotMatch(io.events.replies.map((r) => r.text).join("\n"), new RegExp(STOPPED_BY_USER));
  // a stop cancels the task and keeps its work for a retry: its reply says who and the commands
  assert.match(io.events.replies.at(-1)?.text ?? "", /^@alice Stopped\. `\/abox retry` runs it again, `\/abox` starts over\.\n\n<sub>abox · reply · /);
  assert.deepEqual(io.events.acks, [stop.id]);
  const replies = io.events.replies.length;
  io.events.push(stop);
  await pass(d);
  assert.equal(io.events.replies.length, replies, "dropped: nothing answered twice");
});

test("a new task on a stopped task's thread counts its sessions from 1 and reads none of the old handoffs", async (t) => {
  const { d, io, prompts } = rig(t);
  const at = { source: "fake", thread: "o/a#1" };
  d.state.data.threads["fake:o/a#1"] = { state: "cancelled", rounds: 1, repo: "o/a", sessions: 50, handoff: 50 };
  storeHandoff(d, at, { session: 50, at: "2026-11-22T11:00:00.000Z", run: "r0", reason: "limit", fields: { goal: "The old goal.", done: [], next: [] } }, []);
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 905, "fix it"));
  await pass(d);
  assert.equal(prompts.length, 1, "the new task started");
  const record = d.state.data.threads["fake:o/a#1"];
  assert.deepEqual([record?.sessions, record?.handoff], [undefined, undefined], "its first session is session 1");
  assert.equal(readHandoff(d, at), null, "the old task's handoffs are set aside");
  assert.equal(noneHandoff(d, { ...at, title: "New work" }).goal, "New work", "the pause's fallback has no old goal");
});

test("the same item id twice starts one run", async (t) => {
  const { d, io, prompts } = rig(t);
  open(io, "o/a#1", 1);
  const ask = item("o/a", 1, 901, "fix it");
  io.events.push(ask);
  io.events.push({ ...ask });
  await pass(d);
  io.events.push({ ...ask });
  await pass(d);
  assert.equal(prompts.length, 1);
  assert.equal(d.store.list().length, 1);
  assert.equal(io.events.calls.filter((c) => c.op === "context" && c.arg.comments === false).length, 1, "the second is not even routed");
});

test("a closed thread gets the closed notice, a pull request the agent did not open the unsupported one; nothing starts", async (t) => {
  const { d, io, prompts } = rig(t);
  // a source without trigger@1's optional reopen
  delete (io.events as { reopen?: unknown }).reopen;
  open(io, "o/a#1", 1);
  io.events.threads.get("o/a#1")!.open = false;
  // a foreign change naming its id that no thread of another source recorded stays foreign (`originOf` none)
  io.events.threads.set("o/a#101", { title: "Theirs", body: "", url: "https://example.invalid/101", author: "bob", labels: [], comments: [], open: true, number: 101, foreign: true, change: "o/a#101" });
  const closed = item("o/a", 1, 951, "fix it");
  const foreign = item("o/a", 101, 952, "please take over", { reply_to: "pull:101" });
  io.events.push(closed);
  io.events.push(foreign);
  await pass(d);
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.reply_to]), [["o/a#1", "issue:1"], ["o/a#101", "pull:101"]]);
  assert.match(io.events.replies[0]?.text ?? "", /This is closed\. Reopen it, then comment again\./);
  assert.match(io.events.replies[1]?.text ?? "", /only works on threads and on the changes it opened itself/);
  assert.equal(prompts.length + d.store.list().length, 0, "nothing starts");
  assert.deepEqual(io.events.statuses, [], "no status moves");
  assert.deepEqual(io.events.acks, [closed.id, foreign.id], "both settled and acknowledged");
});

test("an item on a change is the thread of another source that recorded the change, never its own source's", (t) => {
  const { d } = rig(t);
  d.state.data.threads["github:o/a#4"] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-4-a", change: "o/a#102" }] };
  d.state.data.threads["chat:C1"] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "abox/chat-c1", change: "o/a#101" }] };
  assert.deepEqual(originOf(d, "github", "o/a#101"), { source: "chat", thread: "C1" });
  assert.equal(originOf(d, "github", "o/a#102"), null, "its own source's record is no other source's");
  assert.equal(originOf(d, "github", "o/a#103"), null);
});

test("the queue holds 20: a request past it is told so and not queued", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#5", 5);
  running(d, "o/a", 1);
  d.state.data.mentions.pending = Array.from({ length: MAX_PENDING_MENTIONS }, (_, n) => ({
    item: `o/b#issue:${100 + n}`, ref: String(100 + n), author: "alice", message: "", reply_to: `issue:${20 + n}`,
    source: "fake", thread: `o/b#${20 + n}`, repo: "o/b", item_thread: `o/b#${20 + n}`, queued_at: "2026-11-22T11:00:00.000Z",
  }) as PendingMention);
  io.events.push(item("o/a", 5, 1001, "fix it"));
  await pass(d);
  assert.equal(d.state.data.mentions.pending.length, MAX_PENDING_MENTIONS);
  assert.match(io.events.replies.at(-1)?.text ?? "", /queue is full \(20 waiting\)/);
});

test("the day's cap spent: a request is answered once with the cap and settled, never claimed", async (t) => {
  const { d, io, prompts } = rig(t, { max_cost_per_day_usd: 5 });
  d.state.data.spend[utcDay(NOW)] = 5;
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 1101, "fix it"));
  await pass(d);
  assert.equal(prompts.length + d.store.list().length, 0);
  assert.equal(io.events.replies.length, 1);
  assert.match(io.events.replies[0]?.text ?? "", /budget/i);
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:1101"]);
});

test("a steer during triage is settled and acknowledged at once, kept for the build: nothing is given again", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#1", 1, ["agent:working"]);
  running(d, "o/a", 1, "triaging");
  const steer = item("o/a", 1, 1201, "use tabs");
  io.events.push(steer);
  await pass(d);
  assert.ok(d.state.data.mentions.processed[`fake:${steer.id}`], "settled at once");
  assert.deepEqual(io.events.acks, [steer.id], "the 👀 at once");
  assert.deepEqual(acknowledged(io), [{ after: "1", limit: 0, repos: ["o/a", "o/b"] }], "nothing to give again");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.steers?.map((entry) => entry.text), ["use tabs"], "kept for the next session");
});

test("the core keeps the source's cursor: the acknowledgement's answer stored, passed back at the next pass with the repositories and the prefix", async (t) => {
  const { d, io } = rig(t);
  io.events.push(item("o/a", 9, 1501, "", { person: { id: "mallory", name: "mallory" } }));
  await pass(d);
  assert.deepEqual(d.state.data.sources, { fake: { cursor: "1", at: new Date(NOW).toISOString() } }, "the acknowledgement's answer, with its time");
  await pass(d);
  const polls = io.events.calls.filter((call) => call.op === "items" && call.arg.limit === undefined).map((call) => call.arg);
  assert.deepEqual(polls, [
    { wait: 0, repos: ["o/a", "o/b"], prefix: "/abox" },
    { after: "1", wait: 0, repos: ["o/a", "o/b"], prefix: "/abox" },
  ], "none at first (the source starts from now), then the one kept");
});

test("a pass reads no work items during a back-off (the loop calls it beside a run's step too)", async (t) => {
  const { d, io } = rig(t);
  io.events.push(item("o/a", 1, 1301, "fix it"));
  d.backoff.noteHostFailure("test", new HostError("rate", "slow down", { retry_after: 60 }));
  await pass(d);
  assert.deepEqual(io.events.calls, [], "the source is not asked");
});

// --- the hand gestures: the source's `shown` against the core's state ---

test("a block removed by hand (shown idle on a blocked thread): a run claims afresh, said once", async (t) => {
  const { d, io, ledger } = rig(t);
  const lines = logs(d);
  d.state.data.threads["fake:o/a#1"] = { state: "blocked", rounds: 1 };
  open(io, "o/a#1", 1);
  io.events.threads.get("o/a#1")!.shown = "idle";
  io.events.push(item("o/a", 1, 1401, "again"));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging", "claimed");
  assert.equal(ledger.find((e) => e.stage === "run_started")?.re_triage, false);
  assert.deepEqual(transitions(io), [["o/a#1", "working", undefined]], "a claim: no block to take away (a retry would)");
  assert.deepEqual(
    lines.filter((line) => line.msg === "the thread's state as its channel shows it is taken as the admin's").map((line) => [line.thread, line.state, line.shown]),
    [["o/a#1", "blocked", "idle"]],
  );
});

test("a review label added by hand (shown review on an idle thread with an agent change): a run corrects it", async (t) => {
  const { d, io } = rig(t);
  const host = io.host as unknown as { changes: (q: unknown) => Promise<unknown> };
  // the host says whose change it is (GitHub: the issue its agent branch names): the core never recorded it
  host.changes = async () => ({ changes: [{ id: "o/a#7", url: "https://example.invalid/o/a/7", state: "open", head: "agent/issue-1-add-a-flag", base: "main", number: 7, thread: "o/a#1" }] });
  open(io, "o/a#1", 1);
  io.events.threads.get("o/a#1")!.shown = "review";
  io.events.push(item("o/a", 1, 1501, "rename the flag"));
  await pass(d);
  const run = d.store.forThread("fake", "o/a#1");
  assert.equal(run?.correction, true, "a correction of the change");
  assert.equal(run?.change, "o/a#7");
  assert.equal(run?.change_number, 7);
});

test("a source with no shown state: routing reads the core's (a blocked thread retries)", async (t) => {
  const { d, io } = rig(t);
  d.state.data.threads["fake:o/a#1"] = { state: "blocked", rounds: 1 };
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 1601, "again"));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging");
  assert.deepEqual(transitions(io), [["o/a#1", "working", undefined], ["o/a#1", "working", "blocked"]], "the retry takes the block away once its run is admitted");
});
