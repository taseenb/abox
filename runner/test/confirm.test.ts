/**
 * Contradictions on the rotation rig (`rotate-rig.ts`): a `revise` on a working build posts the
 * question and asks the lead to hand off (`ask: "confirm"`), the run ends kept at its handoff, or after 10 minutes with
 * abox's own; a step holds at its end; a task with no run (review, paused, blocked, queued) holds at once. A yes writes
 * the change and carries the batch, a no keeps the log; anything else goes to the interpreter first, and
 * what it leaves gets the reply every time; a stop cancels.
 */
import { test } from "node:test";
import assert from "node:assert/strict";

import type { Question } from "../../contracts/agent-harness@1/types.js";
import { confirmAnswer, confirmDirection, confirmReply, holdForConfirm } from "../src/daemon/confirm.js";
import { controlSource } from "../src/daemon/control.js";
import { pauseOn } from "../src/daemon/control-pause.js";
import { answer, openRound, readDecisions } from "../src/daemon/decisions.js";
import { readHandoff } from "../src/daemon/handoffs.js";
import { eventsOf, incomingOf, type Incoming } from "../src/daemon/items.js";
import { resolveThread } from "../src/daemon/threads.js";
import { CONFIRM_PROMPT, confirmRefusal, NONE_NEXT, takeQueuedHold } from "../src/daemon/pause.js";
import type { ResolvedThread } from "../src/route.js";
import type { ActiveRun } from "../src/state.js";
import type { TaskState } from "../src/task.js";
import { sessionAt } from "./harness-fixtures.js";
import { item } from "./fake-ports.js";
import { building, HANDOFF, KEY, pollAt, REPO, rig, RUN, SECRET, type Rig } from "./rotate-rig.js";

const AT = { source: "fake", thread: "o/a#1" };
const threadIn = (state: TaskState): ResolvedThread =>
  ({ ...AT, repo: "o/a", number: 1, title: "t", subject: "thread", replyTo: "issue:1", state, open: true }) as unknown as ResolvedThread;
const QUESTIONS: Question[] = [
  { topic: "Database", question: "Postgres or SQLite?", recommended: "Postgres" },
  { topic: "Port", question: "Which port?", recommended: "8080" },
];
const SQLITE = [{ n: 1, was: "Postgres", now: "SQLite" }];

const replies = (r: Rig): string[] => (eventsOf(r.d, "fake") as unknown as { replies: Array<{ text: string }> }).replies.map((entry) => entry.text);
/** The replies without their footer, `confirm`'s (the words test checks it). */
const posted = (r: Rig): string[] => replies(r).map((text) => text.replace(/\n\n<sub>abox · confirmation[^<]*<\/sub>$/u, ""));
const said = (text: string, id = 7): Incoming => incomingOf(item("o/a", 1, id, text, { at: "2026-12-18T12:30:00Z" })) as Incoming;
const record = (r: Rig) => r.d.state.data.threads[KEY]!;

/** Both questions answered: decision 1 Postgres, decision 2 8080. */
function logged(r: Rig): void {
  openRound(r.d, AT, "lead", QUESTIONS, []);
  answer(r.d, AT, 1, "Postgres", "reply", "alice", []);
  answer(r.d, AT, 2, "8080", "reply", "alice", []);
}

/** A task with no run, in `state`, its log answered. */
function resting(r: Rig, state: TaskState): void {
  building(r);
  r.d.store.clear(RUN);
  Object.assign(record(r), { state });
  delete record(r).run_id;
  logged(r);
}

/** A working build whose lead was asked to hand off for a confirmation. */
async function heldBuild(r: Rig): Promise<void> {
  building(r);
  logged(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }));
  const step = await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("working"), SQLITE);
  assert.equal(step?.answer, "accepted");
}

test("a revise on a working build posts the question, asks the lead to hand off, and ends kept at its handoff", async (t) => {
  const r = rig(t);
  await heldBuild(r);
  assert.ok(posted(r).includes("This changes decision 1 (Database): Postgres → SQLite. Reply yes to confirm, or no to keep Postgres."));
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, "confirm");
  assert.deepEqual(r.h.handoffOps.map((op) => op.ask), ["confirm"]);
  assert.deepEqual(record(r).confirm?.changes, [{ n: 1, now: "SQLite" }]);
  assert.equal(record(r).confirm?.from, "working");
  assert.ok(record(r).active, "the polling clock restarted");
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens: 10_000, window: 1_000_000 }, handoff: HANDOFF }));
  assert.equal(await pollAt(r, "12:01:00"), null);
  assert.deepEqual([record(r).state, record(r).on, record(r).confirm?.held], ["waiting", "confirm", true]);
  assert.equal(r.ledger.find((event) => event.stage === "paused")?.reason, "confirm");
});

test("an idle lead gets the confirmation's prompt; no handoff in 10 minutes: interrupted, abox's handoff, the task held", async (t) => {
  const r = rig(t);
  building(r);
  logged(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 4 }));
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("working"), SQLITE);
  assert.deepEqual(r.h.prompts.map((prompt) => prompt.text), [CONFIRM_PROMPT]);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3 }));
  assert.notEqual(await pollAt(r, "12:09:59"), null);
  assert.equal(await pollAt(r, "12:10:00"), null);
  assert.deepEqual(r.h.interrupts, ["ses_run"]);
  assert.deepEqual([readHandoff(r.d, AT)?.reason, readHandoff(r.d, AT)?.fields.next], ["none", [NONE_NEXT]]);
  assert.deepEqual([record(r).state, record(r).on], ["waiting", "confirm"]);
});

test("in triage the hold waits for the step's end: a lead then asked; a run the step ended holds at once", async (t) => {
  const r = rig(t);
  const run = building(r);
  logged(r);
  r.d.store.save({ ...run, phase: "triaging" } as ActiveRun);
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("working"), SQLITE);
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, undefined, "nothing asked during the step");
  r.d.store.save({ ...r.d.store.get(RUN)!, phase: "building" } as ActiveRun);
  await takeQueuedHold(r.d, r.d.store.get(RUN)!);
  assert.equal(r.d.store.get(RUN)?.rotation?.ask, "confirm");

  const s = rig(t);
  const other = building(s);
  logged(s);
  s.d.store.save({ ...other, phase: "delivering" } as ActiveRun);
  await holdForConfirm(s.d, REPO, said("use SQLite after all"), threadIn("working"), SQLITE);
  s.d.store.clear(RUN);
  Object.assign(record(s), { state: "review" });
  await takeQueuedHold(s.d, other);
  assert.deepEqual([record(s).state, record(s).on, record(s).confirm?.from], ["waiting", "confirm", "review"]);
});

for (const state of ["review", "paused", "blocked", "queued"] as const) {
  test(`on ${state} the task holds at once`, async (t) => {
    const r = rig(t);
    resting(r, state);
    if (state === "queued") r.d.state.data.mentions.pending.push({ source: "fake", thread: "o/a#1", repo: "o/a", item: "x", author: "alice", message: "", kind: "issue_comment" } as never);
    const step = await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn(state), SQLITE);
    assert.equal(step?.answer, "accepted");
    assert.deepEqual([record(r).state, record(r).on, record(r).confirm?.from], ["waiting", "confirm", state]);
    if (state === "queued") assert.equal(r.d.state.data.mentions.pending.length, 0, "its queued start dropped");
  });
}

test("yes on a held build writes the change and resumes with the batch as its direction (here queued behind a busy slot)", async (t) => {
  const r = rig(t);
  resting(r, "queued");
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("queued"), SQLITE);
  r.d.store.save({ ...building(rig(t)), run_id: "20261218T110500000Z-ob2", thread: "o/a#2" } as ActiveRun);
  const step = await confirmReply(r.d, REPO, said("Yes!", 8), threadIn("waiting"));
  assert.equal(step.answer, "queued");
  const entry = readDecisions(r.d, AT)[0];
  assert.deepEqual([entry?.answer, entry?.was, entry?.how], ["SQLite", "Postgres", "revised"]);
  assert.equal(record(r).confirm?.decided, "yes", "the answer kept for the resume's turn");
  assert.equal(confirmDirection({ changes: [{ n: 1, now: "SQLite" }], text: "use SQLite after all" }), "A person changed decision 1 to SQLite: use SQLite after all");
});

test("a yes written before the question confirms nothing: the question is asked again", async (t) => {
  const r = rig(t);
  resting(r, "review");
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("review"), SQLITE);
  const early = incomingOf(item("o/a", 1, 8, "yes", { at: "2026-12-18T11:00:00Z" })) as Incoming;
  assert.equal((await confirmReply(r.d, REPO, early, threadIn("waiting"))).why, "abox waits for a yes or a no.");
  assert.deepEqual([record(r).state, record(r).confirm?.decided, readDecisions(r.d, AT)[0]?.answer], ["waiting", undefined, "Postgres"]);
});

test("no keeps the log; on review it goes back to review; yes on paused keeps the batch as a steer", async (t) => {
  const r = rig(t);
  resting(r, "review");
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("review"), SQLITE);
  await confirmReply(r.d, REPO, said("no", 8), threadIn("waiting"));
  assert.deepEqual([record(r).state, record(r).confirm], ["review", undefined]);
  assert.deepEqual([readDecisions(r.d, AT)[0]?.answer, readDecisions(r.d, AT)[0]?.how], ["Postgres", "reply"]);

  const s = rig(t);
  resting(s, "paused");
  await holdForConfirm(s.d, REPO, said("use SQLite after all"), threadIn("paused"), SQLITE);
  await confirmReply(s.d, REPO, said("ok", 8), threadIn("waiting"));
  assert.equal(record(s).state, "paused");
  assert.equal(readDecisions(s.d, AT)[0]?.answer, "SQLite");
  assert.deepEqual(record(s).steers?.map((steer) => steer.text), ["use SQLite after all"]);
});

test("anything else goes to the interpreter, then gets the reply every time; a stop cancels the task", async (t) => {
  const r = rig(t);
  resting(r, "blocked");
  await holdForConfirm(r.d, REPO, said("use SQLite after all"), threadIn("blocked"), SQLITE);
  // not read yet (an `/abox TEXT`): kept for the interpreter, nothing posted
  const before = posted(r).length;
  await confirmReply(r.d, REPO, said("hmm, what?", 8), threadIn("waiting"));
  assert.deepEqual([posted(r).length, record(r).inbox?.map((entry) => entry.text)], [before, ["hmm, what?"]]);
  delete record(r).inbox;
  // read, and neither a yes nor a no: the reply every time
  await confirmReply(r.d, REPO, said("hmm, what?", 8), threadIn("waiting"), true);
  await confirmReply(r.d, REPO, said("well", 9), threadIn("waiting"), true);
  assert.equal(posted(r).filter((text) => text === "Reply yes to confirm the change to decision 1, or no to keep it.").length, 2);
  assert.equal(record(r).state, "waiting");
  assert.deepEqual(await pauseOn(r.d, AT, "waiting", "alice"), { answer: "refused", why: confirmRefusal("/abox") }, "a pause keeps the hold");
  await controlSource(r.d, REPO, said("stop", 10), threadIn("waiting"));
  assert.deepEqual([record(r).state, record(r).confirm], ["cancelled", undefined]);
});

test("the words: a secret masked in the comment and the record; two decisions one line each", async (t) => {
  const r = rig(t);
  resting(r, "review");
  await holdForConfirm(r.d, REPO, said(`use ${SECRET}`), threadIn("review"), [
    { n: 1, was: "Postgres", now: `SQLite with ${SECRET}` },
    { n: 2, was: "8080", now: "9090" },
  ]);
  assert.match(replies(r).find((text) => text.startsWith("This changes decision 1"))!, /\n\n<sub>abox · confirmation[^<]*<\/sub>$/u, "the footer, a noun");
  const question = posted(r).find((text) => text.startsWith("This changes decision 1"));
  assert.equal(question, [
    "This changes decision 1 (Database): Postgres → SQLite with \\[REDACTED].",
    "This changes decision 2 (Port): 8080 → 9090.",
    "",
    "Reply yes to confirm these changes, or no to keep them.",
  ].join("\n"));
  assert.doesNotMatch(JSON.stringify(record(r).confirm), new RegExp(SECRET));
  assert.deepEqual(["yes", "Y", "confirm", "OK.", "👍", "👍🏽"].map(confirmAnswer), ["yes", "yes", "yes", "yes", "yes", "yes"]);
  assert.deepEqual(["no", "n", "keep", "withdraw"].map(confirmAnswer), ["no", "no", "no", "no"]);
});

test("a yes or a no with only polite words around it is code's; a question, more words or both are the model's", () => {
  assert.deepEqual(["yes please", "Yes, go ahead!", "y thanks", "confirm please", "no thanks", "No, thank you."].map(confirmAnswer), ["yes", "yes", "yes", "yes", "no", "no"]);
  assert.deepEqual(["yes please?", "yes please do it now", "yes no", "no go ahead", "yes but keep Postgres"].map(confirmAnswer), [null, null, null, null, null]);
});

test("polite words ride on yes, y or confirm only: \"ok thanks\" is talk, the model's; a bare ok stays a yes", () => {
  assert.deepEqual(["ok thanks", "ok thank you", "Ok, thanks!", "okay thanks", "👍 thanks", "ok sure"].map(confirmAnswer), [null, null, null, null, null, null]);
  assert.deepEqual(["ok", "OK.", "👍", "yes please", "no thanks"].map(confirmAnswer), ["yes", "yes", "yes", "yes", "no"]);
});

/** A held build (from `working`), the repository's one slot taken by another run. */
async function heldBehindBusySlot(r: Rig): Promise<void> {
  await heldBuild(r);
  r.h.sessions.set("ses_run", sessionAt("ses_run", { created: 1, updated: 2, busy: 3, idle: 50 }, { outcome: "succeeded", context: { tokens: 10_000, window: 1_000_000 }, handoff: HANDOFF }));
  assert.equal(await pollAt(r, "12:01:00"), null);
  assert.deepEqual([record(r).state, record(r).on, record(r).confirm?.from], ["waiting", "confirm", "working"]);
  r.d.store.save({ ...building(rig({ after: () => {} })), run_id: "20261218T110500000Z-ob2", thread: "o/a#2" } as ActiveRun);
}

/** The queued start's turn, the slot free again: the pump's incoming (`fromQueue`) on the thread as it resolves. */
async function queuedTurn(r: Rig, text: string): Promise<void> {
  r.d.store.clear("20261218T110500000Z-ob2");
  // the start's prepare and checks with no git and no workspace: every call answers a commit id
  const commit = "0123456789abcdef0123456789abcdef01234567";
  const any = new Proxy({}, { get: (_target, key) => (key === "then" ? undefined : async () => commit) });
  Object.assign(r.d.ledger, { newRunID: () => "20261218T120100000Z-oa9" });
  Object.assign(r.d, { git: { forRepo: () => any } });
  Object.assign(r.d, { workspace: new Proxy(r.d.workspace, { get: (target, key) => (key in target ? (target as never)[key] : async () => ({ code: 0, stdout: "", stderr: "", output: "" })) }) });
  const incoming = incomingOf(item("o/a", 1, 30, text), { fromQueue: true }) as Incoming;
  const step = await controlSource(r.d, REPO, incoming, await resolveThread(r.d, incoming));
  assert.equal(step.answer, "accepted", step.why);
}

const resumePrompt = (r: Rig): string => r.h.prompts.map((prompt) => prompt.text).find((text) => text.includes("## The handoff from the previous session")) ?? "";

for (const answered of ["yes", "no"] as const) {
  test(`${answered} on a held build behind a busy slot: kept and queued; its turn resumes it ${answered === "yes" ? "with the change as its direction" : "with no direction"}, the log written once`, async (t) => {
    const r = rig(t);
    await heldBehindBusySlot(r);
    const step = await confirmReply(r.d, REPO, said(answered, 8), threadIn("waiting"));
    assert.equal(step.answer, "queued");
    assert.equal(record(r).confirm?.decided, answered, "the answer kept for the queued turn");
    assert.equal(r.d.state.data.mentions.pending.length, 1, "a queued start");
    const want = answered === "yes" ? ["SQLite", "Postgres", "revised"] : ["Postgres", undefined, "reply"];
    const entry = () => readDecisions(r.d, AT)[0];
    assert.deepEqual([entry()?.answer, entry()?.was, entry()?.how], want);

    await queuedTurn(r, answered);
    assert.deepEqual([record(r).state, record(r).confirm], ["working", undefined]);
    assert.deepEqual([entry()?.answer, entry()?.was, entry()?.how], want, "the log is not written twice");
    const prompt = resumePrompt(r);
    assert.ok(prompt !== "", "the resumed session's first prompt");
    if (answered === "yes") assert.match(prompt, /A person changed decision 1 to SQLite: use SQLite after all/);
    else assert.doesNotMatch(prompt, /A person changed|## A new direction/);
  });
}
