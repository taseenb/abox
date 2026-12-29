/**
 * The answers wait: a lead's questions and handoff end the run waiting on answers (the round posted as a new comment,
 * the work kept, the slot freed); questions with no handoff take the pause's 10 minutes; a partial reply keeps it
 * waiting; a full reply (or `go`) closes the round and resumes the task (here queued behind a busy slot); the answers
 * go above the handoff; `go` is refused elsewhere; a reply that is no exact form goes to the interpreter first (one
 * open too), one that answers nothing gets "abox could not match this…" every time, a partial one what is still open;
 * the rounds left are passed to `create`; a new task forgets the old log. On the rotation rig (`rotate-rig.ts`).
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import type { Question } from "../../contracts/agent-harness@1/types.js";
import { answersFromMention, goRefusal } from "../src/daemon/control-answers.js";
import { controlBox } from "../src/daemon/control.js";
import { forgetDecisions, openOf, openRound, readDecisions } from "../src/daemon/decisions.js";
import { setState } from "../src/daemon/threads.js";
import { readHandoff } from "../src/daemon/handoffs.js";
import { eventsOf, incomingOf, type Incoming } from "../src/daemon/items.js";
import { NONE_NEXT } from "../src/daemon/pause.js";
import { renderAnswers } from "../src/run/decisions-prompt.js";
import { buildHandoffPrompt } from "../src/run/handoff-prompt.js";
import type { ResolvedThread } from "../src/route.js";
import type { ActiveRun, ThreadRecord } from "../src/state.js";
import { sessionAt } from "./harness-fixtures.js";
import { item } from "./fake-ports.js";
import { building, HANDOFF, KEY, pollAt, REPO, rig, RUN, SECRET, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1" };
const THREAD = { ...AT, repo: "o/a", number: 1, title: "t", subject: "thread", replyTo: "issue:1", state: "waiting", open: true } as unknown as ResolvedThread;

const QUESTIONS: Question[] = [
  { topic: "Database", question: `Postgres or SQLite? The key is ${SECRET}.`, recommended: "SQLite", options: ["Postgres"] },
  { topic: "Port", question: "Which port?", recommended: "8080" },
];

/** The lead after a turn that asked the people: idle (with its handoff, or none) or still busy. */
function asked(r: Rig, handoff: typeof HANDOFF | null, busy = false): void {
  const time = busy ? { created: 1, updated: 2, busy: 3 } : { created: 1, updated: 2, busy: 3, idle: 50 };
  r.h.sessions.set("ses_run", sessionAt("ses_run", time, { outcome: busy ? null : "succeeded", context: { tokens: 10_000, window: 1_000_000 }, handoff, questions: QUESTIONS }));
}

const posted = (r: Rig): Array<{ id: string; text: string }> =>
  (eventsOf(r.d, "fake") as unknown as { replies: Array<{ id: string; text: string }> }).replies;

const reply = (text: string, id = 7): Incoming => incomingOf(item("o/a", 1, id, text, { at: "2026-12-18T12:30:00Z" })) as Incoming;

/** A build whose lead asked two questions and handed off: the task waits on answers. */
async function waiting(r: Rig): Promise<void> {
  building(r);
  asked(r, HANDOFF);
  assert.equal(await pollAt(r, "12:01:00"), null);
}

/** Another run holding the repository's one slot: a closed round's resume queues. */
function slotBusy(r: Rig): void {
  r.d.store.save({ ...(r.d.store.list()[0] ?? {}), run_id: "20261218T110500000Z-ob2", thread: "o/a#2", source: "fake", repo: "o/a", phase: "building", session_id: "ses_other" } as unknown as ActiveRun);
}

test("a lead's questions and handoff end the run waiting on answers, the round posted and the work kept", async (t) => {
  const r = rig(t);
  await waiting(r);
  const record = r.d.state.data.threads[KEY];
  assert.deepEqual([record?.state, record?.on], ["waiting", "answers"]);
  assert.deepEqual([record?.round?.n, record?.round?.open, record?.round?.by], [1, [1, 2], "lead"]);
  assert.equal(r.d.store.get(RUN) ?? null, null, "the slot is freed");
  assert.equal(r.h.created.length, 0, "no session opened");
  assert.equal(readHandoff(r.d, AT)?.reason, "answers");
  assert.equal(r.ledger.find((event) => event.stage === "paused")?.reason, "answers");
  const round = posted(r).map((entry) => entry.text).find((text) => text.endsWith("<sub>abox · questions · round 1 of 5</sub>"));
  assert.ok(round, "the round is posted as a new comment, the round in its footer");
  assert.match(round, /\n\nReply here to answer, or `\/abox go` to accept the recommendations for the rest\.\n\n<sub>/);
  assert.match(round, /1\. \*\*Database\*\*: Postgres or SQLite\?.*→ \*Recommended: SQLite\*/);
  assert.match(round, /- a\) Postgres/);
  assert.match(round, /2\. \*\*Port\*\*: Which port\? → \*Recommended: 8080\*/);
  assert.doesNotMatch(JSON.stringify(posted(r)), new RegExp(SECRET), "masked");
  assert.doesNotMatch(JSON.stringify(readDecisions(r.d, AT)), new RegExp(SECRET), "masked in the log");
  assert.ok(record?.active, "the polling clock restarted");
});

test("questions with no handoff: after 10 minutes the lead is interrupted, a handoff of reason none stored, the task waits on answers", async (t) => {
  const r = rig(t);
  building(r);
  asked(r, null, true);
  assert.notEqual(await pollAt(r, "12:00:00"), null);
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, "answers", "the session counts as asked");
  assert.notEqual(await pollAt(r, "12:09:59"), null, "still within the 10 minutes");
  assert.equal(await pollAt(r, "12:10:00"), null);
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  assert.deepEqual([readHandoff(r.d, AT)?.reason, readHandoff(r.d, AT)?.fields.next], ["none", [NONE_NEXT]]);
  assert.equal(r.d.state.data.threads[KEY]?.state, "waiting");
  assert.deepEqual(r.d.state.data.threads[KEY]?.round?.open, [1, 2]);
});

test("malformed questions are logged and the session goes on as if it asked none", async (t) => {
  const r = rig(t);
  building(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }, { questions: [{ topic: "", question: "?" }] as unknown as Question[] }));
  assert.notEqual(await pollAt(r, "12:00:00"), null);
  const rotation = r.d.store.get(RUN)?.rotation;
  assert.deepEqual([rotation?.ask, rotation?.malformed], [undefined, true]);
});

test("questions on the task's last session are dropped: the session goes on as if it asked none", async (t) => {
  const r = rig(t);
  building(r, 1, { last: true });
  asked(r, null, true);
  assert.notEqual(await pollAt(r, "12:00:00"), null);
  const rotation = r.d.store.get(RUN)?.rotation;
  assert.deepEqual([rotation?.ask, rotation?.questions, rotation?.malformed], [undefined, undefined, true]);
});

test("a partial reply keeps the task waiting and edits the status; a full one closes the round and resumes it", async (t) => {
  const r = rig(t);
  await waiting(r);
  const before = posted(r).length;
  const partial = await answersFromMention(r.d, REPO, reply("1 yes"), THREAD, "answer", "waiting");
  assert.ok(partial !== null && partial !== "retriage");
  assert.equal(partial.answer, "accepted");
  // the partial answer says what is still open, with the prefix's go (the questions' footer)
  assert.deepEqual(posted(r).slice(before).map((entry) => entry.text), [
    "Noted the answer to 1. Still open: 2. `/abox go` takes the recommendation for it.\n\n<sub>abox · questions</sub>",
  ]);
  const record = r.d.state.data.threads[KEY];
  assert.deepEqual([record?.state, record?.round?.open], ["waiting", [2]]);
  const first = readDecisions(r.d, AT)[0];
  assert.deepEqual([first?.answer, first?.how, first?.person], ["SQLite", "yes", "alice"]);

  slotBusy(r);
  const full = await answersFromMention(r.d, REPO, reply("2: 9090", 8), THREAD, "answer", "waiting");
  assert.ok(full !== null && full !== "retriage");
  assert.equal(full.answer, "queued", "the resume waits for the busy slot");
  assert.deepEqual(openOf(r.d, AT), []);
  assert.deepEqual([record?.round?.open, record?.round?.owed], [[], true]);
  assert.equal(r.d.state.data.mentions.pending.length, 1, "the resume is queued");
});

test("the answers go above the handoff, in a resume's direction's place", () => {
  const entries = [
    { n: 1, round: 1, by: "lead" as const, topic: "Database", question: "Postgres or SQLite?", recommended: "SQLite", answer: "SQLite", how: "yes" as const },
    { n: 2, round: 1, by: "lead" as const, topic: "Port", question: "Which port?", recommended: "8080", answer: "9090", how: "reply" as const },
  ];
  const answers = renderAnswers(entries, 1);
  const text = buildHandoffPrompt({ task: "o/a#1", session: 2, max: 50, checks: "pass", answers, direction: { text: "ignored" }, handoff: HANDOFF });
  assert.match(text, /## Answers to your questions\n\nThe people answered the questions you asked\./);
  assert.match(text, /2\. Port: Which port\?\n {3}Answer: 9090/);
  assert.ok(text.indexOf("## Answers to your questions") < text.indexOf("## The handoff from the previous session"));
  assert.doesNotMatch(text, /A new direction/);
});

test("go takes every open recommendation and closes the round; elsewhere it is refused", async (t) => {
  const r = rig(t);
  await waiting(r);
  slotBusy(r);
  const early = { ...reply(""), item: item("o/a", 1, 7, "go", { at: "2026-12-18T11:00:00Z" }) };
  const step = await answersFromMention(r.d, REPO, early, THREAD, "go", "waiting");
  assert.equal(step !== null && step !== "retriage" && step.answer, "refused", "a go written before the questions accepts none of them");
  assert.deepEqual(readDecisions(r.d, AT).map((entry) => entry.answer), [undefined, undefined]);
  const out = await answersFromMention(r.d, REPO, reply(""), THREAD, "go", "waiting");
  assert.ok(out !== null && out !== "retriage");
  assert.deepEqual(readDecisions(r.d, AT).map((entry) => [entry.answer, entry.how]), [["SQLite", "go"], ["8080", "go"]]);
  assert.equal(r.d.state.data.threads[KEY]?.round?.owed, true);

  const other = rig(t);
  building(other);
  assert.equal(await answersFromMention(other.d, REPO, reply(""), { ...THREAD, state: "working" } as ResolvedThread, "go", "working"), null);
  assert.equal(goRefusal("/abox"), "Nothing here waits for answers. `/abox go` accepts the recommended answers to abox's questions.");
});

test("the box's go on a round: queued behind a busy slot, nothing taken; budget= refused, as a source's go", async (t) => {
  const r = rig(t);
  await waiting(r);
  slotBusy(r);
  const queued = await controlBox(r.d, { verb: "go", task: AT, by: { via: "web" } });
  assert.equal(queued?.answer, "queued", "the slot is busy: asked again");
  assert.deepEqual(openOf(r.d, AT).map((entry) => entry.n), [1, 2], "nothing taken yet");
  const options = await controlBox(r.d, { verb: "go", task: AT, by: { via: "cli" }, options: { budget: 4 } });
  assert.deepEqual([options?.answer, options?.why], ["refused", "`budget=` and `gates=` apply when a plan waits for approval."]);
});

test("the box's go on a triage's round: queued behind a busy slot; then the recommendations placed by admin and a re-triage with rounds + 1", async (t) => {
  const r = rig(t);
  Object.assign(r.d.ledger, { newRunID: () => "20261218T120100000Z-oa3" });
  r.d.state.data.threads[KEY] = { state: "waiting", on: "answers", rounds: 2, repo: "o/a" } as ThreadRecord;
  openRound(r.d, AT, "triage", QUESTIONS, []);
  slotBusy(r);
  const queued = await controlBox(r.d, { verb: "go", task: AT, by: { via: "cli" } });
  assert.equal(queued?.answer, "queued", "the slot is busy: asked again");
  assert.deepEqual(openOf(r.d, AT).map((entry) => entry.n), [1, 2], "nothing taken yet");
  assert.equal(r.ledger.some((event) => event.stage === "run_started"), false, "no re-triage yet");

  r.d.store.clear("20261218T110500000Z-ob2");
  // the re-triage's prepare with no git and no workspace: every call answers a commit id (as confirm.test.ts's)
  const commit = "0123456789abcdef0123456789abcdef01234567";
  const any = new Proxy({}, { get: (_target, key) => (key === "then" ? undefined : async () => commit) });
  Object.assign(r.d, { git: { forRepo: () => any } });
  Object.assign(r.d, { workspace: new Proxy(r.d.workspace, { get: (target, key) => (key in target ? (target as never)[key] : async () => ({ code: 0, stdout: "", stderr: "", output: "" })) }) });
  const out = await controlBox(r.d, { verb: "go", task: AT, by: { via: "web" } });
  assert.deepEqual([out?.answer, out?.why], ["accepted", "abox took the recommended answers and is reading them."]);
  assert.deepEqual(readDecisions(r.d, AT).map((entry) => [entry.answer, entry.how, entry.person]), [["SQLite", "go", "admin"], ["8080", "go", "admin"]]);
  const run = r.d.store.forThread("fake", "o/a#1");
  assert.deepEqual([run?.phase, run?.triage_rounds, run?.trigger?.kind, run?.trigger?.via], ["triaging", 3, "admin", "web"]);
  const started = r.ledger.find((event) => event.stage === "run_started");
  assert.deepEqual([started?.re_triage, started?.triage_rounds], [true, 3], "a re-triage, its rounds the task's + 1");
  assert.deepEqual([r.d.state.data.threads[KEY]?.state, r.d.state.data.threads[KEY]?.rounds], ["working", 3]);
});

test("a reply with no number and several questions open goes to the interpreter; mapping nothing, the could-not-match reply every time", async (t) => {
  const r = rig(t);
  await waiting(r);
  const before = posted(r).length;
  // the parser's miss is kept for the interpreter, marked `round`, with no reply yet
  await answersFromMention(r.d, REPO, reply("sounds good to me"), THREAD, "answer", "waiting");
  assert.deepEqual(r.d.state.data.threads[KEY]?.inbox?.map((entry) => [entry.text, entry.round]), [["sounds good to me", true]]);
  assert.equal(posted(r).length, before);
  // the interpreter's answers come back on the reply: none mapped, the reply every time, what is still open
  await answersFromMention(r.d, REPO, { ...reply("sounds good to me"), answers: [] }, THREAD, "answer", "waiting");
  await answersFromMention(r.d, REPO, { ...reply("still unsure", 9), answers: [] }, THREAD, "answer", "waiting");
  const added = posted(r).slice(before).filter((entry) => entry.text.startsWith("abox could not match this to a question."));
  assert.equal(added.length, 2, "every time");
  assert.match(added[0]!.text, /Reply with its number, such as `2: …`, or `\/abox go` for the recommendations\. Still open: 1 and 2\.\n\n<sub>abox · questions<\/sub>$/);
  assert.deepEqual(r.d.state.data.threads[KEY]?.round?.open, [1, 2], "nothing answered");
  // one it maps is answered, as the parser's would be
  await answersFromMention(r.d, REPO, { ...reply("the first, yes", 10), answers: [{ n: 1, text: "yes" }, { n: 7, text: "x" }] }, THREAD, "answer", "waiting");
  assert.deepEqual(r.d.state.data.threads[KEY]?.round?.open, [2]);
  // one question open: free text is not its answer by code; the interpreter reads it first
  await answersFromMention(r.d, REPO, reply("what port does the proxy use?", 11), THREAD, "answer", "waiting");
  assert.deepEqual(r.d.state.data.threads[KEY]?.round?.open, [2], "not taken as the answer");
  assert.deepEqual(r.d.state.data.threads[KEY]?.inbox?.at(-1)?.text, "what port does the proxy use?");
});

test("the rounds left are passed to create: 5, then 4 after a round", async (t) => {
  const r = rig(t);
  building(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens: 200_000, window: 1_000_000 }, handoff: HANDOFF }));
  await pollAt(r, "12:01:00");
  assert.equal((r.h.created[0]?.handoff as { rounds?: number } | undefined)?.rounds, 5);

  const s = rig(t);
  building(s);
  openRound(s.d, AT, "lead", QUESTIONS, []);
  s.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens: 200_000, window: 1_000_000 }, handoff: HANDOFF }));
  await pollAt(s, "12:01:00");
  assert.equal((s.h.created[0]?.handoff as { rounds?: number } | undefined)?.rounds, 4);
});

test("a new task on the thread forgets the old log, its count and its round", (t) => {
  const r = rig(t);
  building(r);
  openRound(r.d, AT, "lead", QUESTIONS, []);
  assert.equal(r.d.state.data.threads[KEY]?.decisions, 2);
  forgetDecisions(r.d, AT);
  assert.deepEqual(readDecisions(r.d, AT), []);
  assert.deepEqual([r.d.state.data.threads[KEY]?.decisions, r.d.state.data.threads[KEY]?.round], [undefined, undefined]);
});

test("an owed resume is dropped when the task leaves waiting other than by it; a new round is a fresh one", async (t) => {
  const r = rig(t);
  await waiting(r);
  slotBusy(r);
  await answersFromMention(r.d, REPO, reply("", 8), THREAD, "go", "waiting");
  const record = r.d.state.data.threads[KEY];
  assert.equal(record?.round?.owed, true);
  // a stop: the task is cancelled, the owed resume forgotten (a later wait is not read as one)
  await setState(r.d, AT, "stop", "cancelled", { from: "waiting" });
  assert.equal(r.d.state.data.threads[KEY]?.round?.owed, undefined);
  // a new round (a later triage's) carries nothing of the last one
  r.d.state.data.threads[KEY]!.round = { ...r.d.state.data.threads[KEY]!.round!, owed: true };
  const opened = openRound(r.d, AT, "triage", QUESTIONS.slice(0, 1), []);
  assert.deepEqual(Object.keys(opened!.round).sort(), ["at", "by", "n", "open"]);
  assert.deepEqual(Object.keys(r.d.state.data.threads[KEY]!.round!).sort(), ["at", "by", "n", "open"]);
  assert.deepEqual([opened!.round.n, opened!.round.by, opened!.round.open], [2, "triage", [3]]);
  const secret = "ghp_" + "a".repeat(36);
  const hidden = openRound(r.d, AT, "lead", [{ topic: "Da\u202eta\u200bbase", question: "Which?", recommended: "SQL\u200bite" }], [])!;
  assert.deepEqual([hidden.entries[0]!.topic, hidden.entries[0]!.recommended], ["Database", "SQLite"], "no character a reader cannot see");
  assert.ok(!openRound(r.d, AT, "lead", [{ topic: "Key", question: "Which?", recommended: `use ${secret}` }], [])!.entries[0]!.recommended.includes(secret));
});
