/**
 * A change with a security-sensitive file waits for a person's approval before its push (`daemon/pushwait.ts`),
 * end to end: held with a question and nothing pushed, approved by a listed person's `go` and delivered with no session
 * and no tests again; changed by a reply and held again, then stopped; a failed push that can be tried again; a
 * correction's. The replies GitHub sees are the goldens.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { chmodSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, issueComments, labelsOf, git, pullComments, type Harness, type FakeLeadTurn } from "./e2e-harness.js";

goldens();

const CI = ".github/workflows/ci.yml";
const prs = (h: Harness): Array<Record<string, any>> => readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);
const task = (h: Harness): Record<string, any> => Object.values(currentState(h).threads as Record<string, Record<string, any>>)[0] ?? {};
const onOrigin = (h: Harness): string => git(["branch", "--list"], h.origin);
/** The task's branch at the origin (its name holds the issue's title). */
const branch = (h: Harness): string => onOrigin(h).match(/agent\/issue-1\S*/)?.[0] ?? "no branch";
const waits = (h: Harness) => (): boolean => task(h).state === "waiting" && task(h).on === "push" && currentState(h).active === null;
const inReview = (h: Harness) => (): boolean => task(h).state === "review" && currentState(h).active === null;

async function rig(t: Parameters<typeof cleanup>[0], leadTurns: FakeLeadTurn[]): Promise<{ h: Harness; server: Awaited<ReturnType<typeof startFakeServer>> }> {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns });
  cleanup(t, h, server);
  h.env.ABOX_AGENTD_DEBOUNCE_MS = "0";
  connect(h, server);
  mention(h, 1, "/abox");
  return { h, server };
}

test("PUSH1: a CI file waits for a person: nothing is pushed until a listed person's go, then the draft says who approved it", async (t) => {
  const { h, server } = await rig(t, [{ file: CI, content: "name: ci\n", files: { "package.json": "{}\n" } }]);
  await runUntil(h, waits(h), 30);
  assert.equal(prs(h).length, 0);
  assert.doesNotMatch(onOrigin(h), /agent\/issue-1/, "nothing is pushed");
  assert.match(issueComments(h), /needs your approval before abox pushes it/);
  assert.match(issueComments(h), /- `\.github\/workflows\/ci\.yml`/);
  assert.match(issueComments(h), /\+name: ci/, "the file's change is shown");
  await runUntil(h, () => labelsOf(h, 1).has("agent:waiting"), 5);
  const held = ledgerEvents(h).find((event) => event.stage === "paused");
  assert.equal(held?.reason, "push");
  assert.deepEqual(held?.guarded, [CI]);
  assert.deepEqual(held?.high_risk, ["package.json"]);

  // a person who is not listed approves nothing
  mention(h, 1, "/abox go", { author: "mallory", association: "NONE", seed: false });
  await runUntil(h, () => false, 2);
  assert.ok(waits(h)());

  const sessions = server.sessions.size;
  mention(h, 1, "/abox go", { seed: false });
  await runUntil(h, inReview(h), 20);
  assert.equal(server.sessions.size, sessions, "the approved push opens no session");
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "step" && event.step === "tests" && event.phase === "start").length, 1, "nor runs the tests again");
  assert.equal(prs(h).length, 1);
  const body = readFileSync(join(h.dir, "pr-body.txt"), "utf8");
  assert.match(body, /## Security-sensitive changes[\s\S]*alice approved the push[\s\S]*`\.github\/workflows\/ci\.yml`[\s\S]*## High-risk changes[\s\S]*`package\.json`/);
  assert.equal(git(["show", `${branch(h)}:${CI}`], h.origin), "name: ci\n");
  const delivery = ledgerEvents(h).find((event) => event.stage === "delivery" && event.status === "delivered");
  assert.equal(delivery?.approved_by, "alice");
  assert.deepEqual(delivery?.guarded, [CI]);
  assert.equal(ledgerEvents(h).find((event) => event.approves !== undefined)?.approves, held?.run_id);
  assert.equal(task(h).push, undefined);
});

test("PUSH2: a reply changes the held work and the new change is held again; a stop ends it with nothing pushed", async (t) => {
  const { h, server } = await rig(t, [{ file: CI, content: "name: ci\n" }, { file: CI, content: "name: checks\n" }]);
  await runUntil(h, waits(h), 30);
  const first = task(h).push.members[0].commit;
  mention(h, 1, "/abox looks good to me!", { seed: false });
  await runUntil(h, () => /To approve this change, comment `\/abox go`/.test(issueComments(h)), 10);
  assert.ok(waits(h)(), "words that only agree start no session and approve nothing");
  assert.equal(server.prompts.filter((entry) => String(entry.text).includes("looks good")).length, 0);
  mention(h, 1, "/abox call the workflow checks", { seed: false });
  await runUntil(h, () => waits(h)() && task(h).push.members[0].commit !== first, 40);
  assert.ok(server.prompts.some((entry) => String(entry.text).includes("call the workflow checks")), "the next session has the words");
  assert.match(issueComments(h), /\+name: checks/);
  assert.equal(ledgerEvents(h).filter((event) => event.stage === "triage_started").length, 1, "the change runs no triage");
  mention(h, 1, "/abox stop", { seed: false });
  await runUntil(h, () => task(h).state === "cancelled", 10);
  assert.equal(task(h).push, undefined);
  assert.equal(prs(h).length, 0);
  assert.doesNotMatch(onOrigin(h), /agent\/issue-1/);
});

test("PUSH3: an approved push that fails keeps the change: the reason is said, and go tries again", async (t) => {
  const { h, server } = await rig(t, [{ file: "CODEOWNERS", content: "* @o/team\n" }]);
  await runUntil(h, waits(h), 30);
  const hook = join(h.origin, "hooks", "pre-receive");
  writeFileSync(hook, "#!/bin/sh\necho 'refusing to update CODEOWNERS' >&2\nexit 1\n");
  chmodSync(hook, 0o755);
  mention(h, 1, "/abox go", { seed: false });
  await runUntil(h, () => /could not push the approved change/.test(issueComments(h)), 20);
  assert.ok(waits(h)(), JSON.stringify(task(h)));
  assert.equal(prs(h).length, 0);
  const sessions = server.sessions.size;
  rmSync(hook);
  mention(h, 1, "/abox go", { seed: false });
  await runUntil(h, inReview(h), 20);
  assert.equal(server.sessions.size, sessions);
  assert.equal(prs(h).length, 1);
});

test("PUSH4: a correction that touches a CI file waits as well, then reaches the open draft", async (t) => {
  const { h } = await rig(t, [{ file: "feature.txt" }, { file: CI, content: "name: ci\n" }]);
  await runUntil(h, inReview(h), 30);
  const before = git(["rev-parse", branch(h)], h.origin);
  mention(h, 1, "/abox add a workflow", { seed: false });
  await runUntil(h, waits(h), 40);
  assert.equal(git(["rev-parse", branch(h)], h.origin), before, "the draft's branch did not move");
  mention(h, 1, "/abox go", { seed: false });
  await runUntil(h, inReview(h), 20);
  assert.equal(git(["show", `${branch(h)}:${CI}`], h.origin), "name: ci\n");
  assert.equal(prs(h).length, 1);
  assert.match(`${issueComments(h)}\n${pullComments(h)}`, /\*\*Security-sensitive changes:\*\* `\.github\/workflows\/ci\.yml` \(approved by alice\)\./);
});
