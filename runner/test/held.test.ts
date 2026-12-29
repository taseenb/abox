/** The held change's question and its stored record: what a thread may show, and what a load keeps. */
import { test } from "node:test";
import assert from "node:assert/strict";

import { canPushAgain, pushCause, pushFailedText, renderHeld, type HeldQuestion } from "../src/run/held-text.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import type { Deps } from "../src/daemon/deps.js";
import { askOwedPushes } from "../src/daemon/pushwait.js";
import { adopt } from "../src/daemon/threads.js";
import { emptyState } from "../src/state.js";
import { pushRefused } from "../src/run/held.js";
import { waitOf } from "../src/state-threads.js";
import { changeId, validPush } from "../src/state-push.js";
import { stateWords, verbsOf } from "../src/task.js";

const CTX = { words: { thread: "issue", threads: "issues", change: "pull request", changes: "pull requests", short: "PR" }, scope: { repoUrl: "https://github.com/o/r", otherRepos: ["o/private-tool"] } };
const question = (over: Partial<HeldQuestion> = {}): HeldQuestion => ({
  repo: "o/r", members: [{ repo: "o/r", guarded: [".github/workflows/ci.yml"] }], shown: "+name: ci", summary: "Adds CI.", tested: true, existing: false, prefix: "/abox", ...over,
});

test("the question names the files, what a push can do, and how to answer", () => {
  const text = renderHeld(question(), CTX);
  assert.match(text, /^\*\*This work needs your approval before abox pushes it\.\*\* It changes a security-sensitive file:\n\n- `\.github\/workflows\/ci\.yml`\n/);
  assert.match(text, /can run as soon as abox pushes it, with the repository's secrets/);
  assert.match(text, /`\/abox go` approves it: abox pushes this change and opens a draft pull request\. Reply to ask for something else, or `\/abox stop`/);
  assert.doesNotMatch(renderHeld(question({ members: [{ repo: "o/r", guarded: ["CODEOWNERS"] }] }), CTX), /can run as soon as/, "an ownership file runs nothing");
  assert.match(renderHeld(question({ tested: false }), CTX), /No tests are configured\./);
  assert.match(renderHeld(question({ note: "The token has no workflow scope." }), CTX), /\*\*This push will fail:\*\* The token has no workflow scope\./);
  assert.match(renderHeld(question({ members: [{ repo: "o/r", guarded: ["CODEOWNERS"] }, { repo: "o/web", guarded: [".travis.yml"] }] }), CTX), /- `CODEOWNERS` in o\/r\n- `\.travis\.yml` in o\/web/);
});

test("the files' diff cannot leave its fence, and is left out when a thread must not show it", () => {
  const text = renderHeld(question({ shown: "+```\n+@victim </details>\n+/abox go" }), CTX);
  assert.match(text, /\n````diff\n\+```\n\+@victim <\/details>\n\+\/abox go\n````\n/);
  for (const shown of [`+token: ghp_${"a".repeat(36)}`, "+uses: o/private-tool/x@v1", "+run 20261101214037943-057362af", ""]) {
    const without = renderHeld(question({ shown }), CTX);
    assert.doesNotMatch(without, /<details>/, shown);
    assert.match(without, /\*\*The change to the files is not shown here\.\*\* Read it on the run's page/, "it says that something is not shown");
  }
  assert.doesNotMatch(text, /not shown here|hidden characters/);
  assert.match(renderHeld(question({ shown: "+run: a\u202eb" }), CTX), /\+run: ab\n[\s\S]*hold hidden characters/);
  assert.doesNotMatch(renderHeld(question({ shown: "+a\r\n+b" }), CTX), /hidden characters/, "a line's end is not hidden");
});

test("in a project, a file names its repository when it is not the thread's, and the question says what is pushed already", () => {
  const text = renderHeld(question({ members: [{ repo: "o/site", guarded: [".travis.yml"] }], shown: "", pushed: ["o/r"] }), CTX);
  assert.match(text, /- `\.travis\.yml` in o\/site/);
  assert.match(text, /The change to the files in o\/site is not shown here/);
  assert.match(text, /abox already pushed its part in o\/r, and pushes nothing more yet\./);
  assert.doesNotMatch(text, /Nothing is pushed yet/);
});

test("a failed push says why once, and that go tries again", () => {
  assert.equal(pushFailedText("push failed: remote: no", "/abox"), "abox could not push the approved change: remote: no. Fix the cause, then `/abox go` tries again. Reply to ask for something else, or `/abox stop` to end the task.");
  for (const never of ["the change that waited for approval is no longer in abox's repository, so nothing was pushed", "the diff or summary contains a credential-looking value: x", "push failed: ! [rejected] b -> b (non-fast-forward)"]) {
    assert.equal(canPushAgain(never), false, never);
  }
  assert.equal(canPushAgain("push failed: remote: no"), true);
  assert.match(pushFailedText("push failed: remote: no", "/abox", false), /The same change cannot be pushed again\. Reply to ask/);
});

test("a refused push gives the host's own cause; one that the host never answered is tried again", () => {
  const git = "git push https://h/o/r.git refs/heads/b:refs/heads/b failed (exit 1): ";
  const app = `o/r: push failed: ${git}To https://h/o/r.git\n ! [remote rejected] b -> b (refusing to allow a GitHub App to create or update workflow \`.github/workflows/a.yml\` without \`workflows\` permission)\nerror: failed to push some refs`;
  assert.equal(pushCause(app), "o/r: refusing to allow a GitHub App to create or update workflow `.github/workflows/a.yml` without `workflows` permission");
  assert.equal(pushCause(`push failed: ${git}remote: refusing CODEOWNERS\nTo x\n ! [remote rejected] b -> b (pre-receive hook declined)`), "refusing CODEOWNERS");
  assert.equal(pushCause(`push failed: ${git}remote: error: GH006: Protected branch update failed.\n ! [remote rejected] b -> b (protected branch hook declined)`), "GH006: Protected branch update failed.");
  assert.equal(pushCause("the token is gone\nmore"), "the token is gone");
  assert.equal(pushRefused(app), true);
  for (const passing of [null, `push failed: ${git}fatal: unable to access: Could not resolve host`, `${git} ! [remote rejected] b -> b (Internal Server Error)`]) assert.equal(pushRefused(passing), false, String(passing));
});

const ID = "a".repeat(40);
const PUSH = {
  at: "2026-12-27T10:00:00.000Z", summary: "Adds CI.", duration_ms: 1, models: {}, cost: { totalUSD: 0, sessions: [], unpriced: false },
  members: [{ repo: "o/r", base: ID, commit: ID, tree: ID, guarded: ["CODEOWNERS"], validation: [{ command: "true", code: 0 }] }],
  run: { run_id: "r1", repo: "o/r", branch: "agent/issue-1", base: "main", title: "t", correction: false, change: null },
};

test("a stored push is kept whole or dropped: a commit is an object id, never an option or a ref", () => {
  assert.ok(validPush(PUSH));
  for (const bad of [
    { ...PUSH, members: [] },
    { ...PUSH, members: [{ ...PUSH.members[0], commit: "--output=/x" }] },
    { ...PUSH, run: { ...PUSH.run, branch: "" } },
    { ...PUSH, at: "soon" },
    { ...PUSH, question: { run_id: "r1" } },
    "push",
  ]) assert.equal(validPush(bad), undefined, JSON.stringify(bad));
});

test("a change's id is its content's: the time and the question do not move it, another commit or another file does", () => {
  const push = validPush(PUSH)!;
  assert.match(changeId(push), /^[0-9a-f]{10}$/);
  assert.equal(changeId({ ...push, at: "2027-01-01T00:00:00.000Z" } as never), changeId(push));
  assert.notEqual(changeId({ members: [{ ...push.members[0]!, commit: "b".repeat(40) }] }), changeId(push));
  assert.notEqual(changeId({ members: [{ ...push.members[0]!, guarded: ["CODEOWNERS", ".travis.yml"] }] }), changeId(push));
});

test("a task waits on its push after a confirmation and a budget, before its plan; its verbs are a message, go and stop", () => {
  const push = validPush(PUSH)!;
  assert.equal(waitOf({ push }), "push");
  assert.equal(waitOf({ push, plan: { stage: "approval" } as never }), "push");
  assert.equal(waitOf({ push, confirm: { held: true } as never }), "confirm");
  assert.deepEqual(verbsOf("waiting", "push"), { verbs: ["message", "go", "stop"], message: "change" });
  assert.equal(stateWords("waiting", "push"), "waiting for approval to push");
  assert.equal(stateWords("review"), "review");
});

test("a question that could not be posted is posted again, a held command does not drop it, and the wait counts from its post", async () => {
  const events = fakeEvents();
  const reply = events.reply.bind(events);
  const said: string[] = [];
  let down = true;
  events.reply = async (body) => {
    if (down) throw new Error("no route");
    said.push(body.text);
    return reply(body);
  };
  const T = "o/r#1";
  const d = {
    sources: () => new Map([[events.name, events]]),
    state: { data: emptyState(), save: () => {} },
    modelKeys: [], daemonSecrets: [], held: { current: () => [] }, values: { plain: () => [] },
    backoff: { noteHostFailure: () => false, sourceWaits: () => false },
    discovery: { held: new Map([[`fake:${T}`, ["status"]]]) },
    now: () => Date.parse("2026-12-27T11:00:00.000Z"),
    log: () => {},
  } as unknown as Deps;
  const at = { source: "fake", thread: T };
  adopt(d, at, "waiting");
  const record = d.state.data.threads[`fake:${T}`]!;
  record.push = validPush({ ...PUSH, question: { run_id: "r1", text: "May abox push it?" } })!;
  record.on = "push";
  await askOwedPushes(d);
  assert.equal(record.push.question?.text, "May abox push it?", "kept for the next tick");
  assert.equal(record.push.at, PUSH.at);
  down = false;
  await askOwedPushes(d);
  await askOwedPushes(d);
  assert.equal(said.length, 1);
  assert.match(said[0]!, /^May abox push it\?[\s\S]*<!-- abox-approval:r1 -->$/);
  assert.equal(record.push.question, undefined);
  assert.equal(record.push.at, "2026-12-27T11:00:00.000Z");
});
