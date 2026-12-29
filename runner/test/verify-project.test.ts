/**
 * A project run's delivery pass: every changed member validated before the first push, each
 * pushed, each draft opened (the origin's first) with its own body; a refusal pushes nothing; a push that fails halfway
 * is retryable and the retry pushes only what is left.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, mkdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { resolveRoleModels } from "../src/config.js";
import { HostError } from "../src/contracts.js";
import type { StepEvent } from "../src/run/verify.js";
import { alsoChanges, memberSubject, verifyAndDeliver } from "../src/run/verify-unit.js";
import { BRANCH, git, projectRig, type ProjectRig } from "./project-delivery-rig.js";

const THREAD = { number: 1, title: "A feature, fixes #9" } as never;
const rig = projectRig;
type Rig = ProjectRig;

function deliver(r: Rig, steps: StepEvent[] = [], more: Partial<Parameters<typeof verifyAndDeliver>[0]> = {}): ReturnType<typeof verifyAndDeliver> {
  return verifyAndDeliver({
    layout: "nested",
    target: {
      kind: "draft",
      host: r.host,
      runID: "20261206T000000000Z-run1",
      models: resolveRoleModels({ model: "p/m", roles: {} } as never),
      cost: { totalUSD: 0, sessions: [], unpriced: false } as never,
      durationMs: 1000,
    },
    origin: "o/r",
    members: r.members,
    thread: THREAD,
    branch: BRANCH,
    modelKeys: [],
    summary: "Did the feature.",
    onStep: (event) => steps.push(event),
    log: () => {},
    ...more,
  });
}

const subjectAt = (r: Rig, slug: string): string => git(r.dir, "--git-dir", r.origins[slug]!, "log", "-1", "--format=%s", BRANCH);
const drafts = (r: Rig): Array<Record<string, unknown>> => r.host.calls.filter((call) => call.op === "draft").map((call) => call.arg as Record<string, unknown>);

test("the texts: a sibling's subject ends (OWNER/REPO#N), the origin's (#N); the also line names the others and the branch", () => {
  assert.equal(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/r").end, "(#1)");
  assert.deepEqual(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/site"), { message: "agent: A feature (o/r#1)", end: "(o/r#1)" });
  assert.equal(alsoChanges([], "b"), undefined);
  assert.equal(alsoChanges(["o/site"], "b"), "This task also changes o/site on the same branch, `b`.");
  assert.equal(alsoChanges(["o/a", "o/b", "o/c"], "b"), "This task also changes o/a, o/b and o/c on the same branch, `b`.");
});

test("two members changed: both validated before the first push, both pushed, two drafts with their own bodies, the origin's first", async (t) => {
  const r = await rig(t, { "o/r": ["true"], "o/site": ["test -f page.html"] });
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const steps: StepEvent[] = [];
  const result = await deliver(r, steps);

  assert.equal(result.status, "delivered", JSON.stringify(result));
  if (result.status !== "delivered") return;
  const lastTests = steps.map((event) => event.step).lastIndexOf("tests");
  const firstPush = steps.findIndex((event) => event.step === "push");
  assert.equal(steps.filter((event) => event.step === "tests" && event.phase === "end").length, 2, "each member's tests");
  assert.ok(lastTests < firstPush, "every member validated before the first push");
  assert.deepEqual(result.members?.map((member) => [member.repo, member.change.id, member.paths]), [
    ["o/r", "o/r#1", ["feature.txt"]],
    ["o/site", "o/site#1", ["page.html"]],
  ]);
  assert.equal(result.change?.id, "o/r#1", "the single fields are the origin's");
  assert.equal(subjectAt(r, "o/r"), "agent: A feature, fixes issue #9 (#1)");
  assert.equal(subjectAt(r, "o/site"), "agent: A feature, fixes issue #9 (o/r#1)");
  const [origin, sibling] = drafts(r);
  assert.deepEqual([origin?.slug, sibling?.slug], ["o/r", "o/site"]);
  assert.deepEqual([origin?.title, sibling?.title], ["A feature, fixes issue #9", "A feature, fixes issue #9"], "the title closes no other thread");
  assert.match(String(origin?.body), /^Closes #1\n\nThis task also changes o\/site on the same branch, `agent\/r-issue-1-a-feature`\.\n/);
  assert.match(String(sibling?.body), /^Part of o\/r#1\n\nThis task also changes o\/r on the same branch, `agent\/r-issue-1-a-feature`\.\n/);
  assert.doesNotMatch(String(sibling?.body), /Closes/);
  assert.match(String(sibling?.body), /`test -f page.html` → exit 0/, "the sibling's own validation");
});

test("a failing test in one member blocks the task: nothing pushed, the text names the member and its reason", async (t) => {
  const r = await rig(t, { "o/site": ["false"] });
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const result = await deliver(r);
  assert.equal(result.status, "blocked");
  if (result.status !== "blocked") return;
  assert.equal(result.retryable, undefined, "a refusal before any push is final");
  assert.match(result.reason, /^Nothing was pushed\.\n\no\/site: /);
  assert.doesNotMatch(result.reason, /o\/r:/);
  assert.equal(r.originHas("o/r", BRANCH), false, "o/r not pushed");
  assert.equal(r.originHas("o/site", BRANCH), false, "o/site not pushed");
  assert.deepEqual(drafts(r), []);
});

test("the sibling's push credential is not ready: nothing pushed, pending, naming the sibling (each member's credential before the first push)", async (t) => {
  const r = await rig(t, { "o/r": ["true"], "o/site": ["true"] });
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const site = r.members.find((member) => member.repo.slug === "o/site")!;
  Object.assign(site.git, {
    credential: async (): Promise<void> => {
      throw new Error("no token for o/site yet");
    },
  });
  const result = await deliver(r);
  assert.equal(result.status, "blocked");
  if (result.status !== "blocked") return;
  assert.equal(result.retryable, true, "a credential not ready yet is retried");
  assert.match(result.reason, /^o\/site: the push credential is not available yet: /);
  assert.equal(r.originHas("o/r", BRANCH), false, "o/r not pushed");
  assert.equal(r.originHas("o/site", BRANCH), false, "o/site not pushed");
  assert.deepEqual(drafts(r), []);
});

test("one member's push fails: pending with each member's state; the retry pushes only the other and opens both drafts", async (t) => {
  const r = await rig(t, { "o/r": ["true"], "o/site": ["true"] });
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const away = `${r.origins["o/site"]!}-away`;
  renameSync(r.origins["o/site"]!, away);
  const first = await deliver(r);
  assert.equal(first.status, "blocked");
  if (first.status !== "blocked") return;
  assert.equal(first.retryable, true, "a push started: retryable until the deadline");
  assert.match(first.reason, /^o\/site: push failed: /);
  assert.match(first.reason, /\n\n- o\/r: pushed, no change yet\n- o\/site: not pushed$/);
  assert.deepEqual(drafts(r), [], "no draft before every member is pushed");
  const pushedR = git(r.dir, "--git-dir", r.origins["o/r"]!, "rev-parse", BRANCH);

  renameSync(away, r.origins["o/site"]!);
  const steps: StepEvent[] = [];
  const retry = await deliver(r, steps);
  assert.equal(retry.status, "delivered", JSON.stringify(retry));
  if (retry.status !== "delivered") return;
  assert.equal(git(r.dir, "--git-dir", r.origins["o/r"]!, "rev-parse", BRANCH), pushedR, "o/r's push kept, not made again");
  assert.equal(steps.filter((event) => event.step === "push" && event.phase === "end").length, 1, "only o/site pushed");
  assert.deepEqual(retry.members?.map((member) => [member.repo, member.validation.length]), [
    ["o/r", 0],
    ["o/site", 1],
  ]);
  assert.deepEqual(drafts(r).map((call) => call.slug), ["o/r", "o/site"]);
  assert.ok(existsSync(r.origins["o/site"]!));
});

test("a draft that fails after the pushes: retryable naming each state; the retry takes the open change as it is", async (t) => {
  const r = await rig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const draft = r.host.draft.bind(r.host);
  r.host.draft = async (body) => {
    if (body.slug === "o/site") throw new Error("the host said no");
    return await draft(body);
  };
  const first = await deliver(r);
  assert.equal(first.status, "blocked");
  if (first.status !== "blocked") return;
  assert.equal(first.retryable, true);
  assert.match(first.reason, /- o\/r: change https:\/\/\S+\n- o\/site: pushed, no change yet$/);
  r.host.draft = draft;
  const retry = await deliver(r);
  assert.equal(retry.status, "delivered");
  // the failing draft never reached the fake's journal: o/r's from the first pass, o/site's from the retry
  assert.deepEqual(drafts(r).map((call) => call.slug), ["o/r", "o/site"], "o/r's draft not asked again");
});

test("a draft refused after the pushes blocks at once: not retryable, GitHub's refusal, its hint and each state", async (t) => {
  const r = await rig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const draft = r.host.draft.bind(r.host);
  r.host.draft = async (body) => {
    if (body.slug === "o/site") throw new HostError("refused", "Resource not accessible by integration", { hint: "Run abox github to see the App's access." });
    return await draft(body);
  };
  const first = await deliver(r);
  assert.equal(first.status, "blocked");
  if (first.status !== "blocked") return;
  assert.equal(first.retryable, undefined, "a refusal is final: the run blocks at once, not at the deadline");
  assert.match(first.reason, /^o\/site: the branch was pushed but the draft change could not be created: Resource not accessible by integration\n\nThe host says: Run abox github to see the App's access\./);
  assert.match(first.reason, /- o\/r: change https:\/\/\S+\n- o\/site: pushed, no change yet$/);
});

test("only the sibling changed: one draft, Part of, no Closes, no other repository named", async (t) => {
  const r = await rig(t);
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const result = await deliver(r);
  assert.equal(result.status, "delivered", JSON.stringify(result));
  if (result.status !== "delivered") return;
  assert.deepEqual(result.members?.map((member) => member.repo), ["o/site"]);
  assert.equal(result.change?.id, "o/site#1", "the first member's when the origin did not change");
  const [only, ...rest] = drafts(r);
  assert.deepEqual(rest, []);
  assert.match(String(only?.body), /^Part of o\/r#1\n\n(?!This task)/);
  assert.doesNotMatch(String(only?.body), /Closes|also changes/);
  assert.equal(r.originHas("o/r", BRANCH), false);
});

test("no member changed: today's no changes", async (t) => {
  const r = await rig(t);
  const result = await deliver(r);
  assert.equal(result.status, "blocked");
  if (result.status === "blocked") assert.equal(result.retryable, undefined);
});

test("a CI file that appears after another member was pushed waits for a person: it is never pushed with the rest", async (t) => {
  const r = await rig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const away = `${r.origins["o/site"]}.away`;
  renameSync(r.origins["o/site"]!, away);
  const first = await deliver(r);
  assert.equal(first.status, "blocked", JSON.stringify(first));
  assert.ok(r.originHas("o/r", BRANCH), "the first member's push stands");
  renameSync(away, r.origins["o/site"]!);

  // before the retry, a process that an agent left running (or the tests) writes a workflow
  mkdirSync(join(r.tree, "site", ".github", "workflows"), { recursive: true });
  writeFileSync(join(r.tree, "site", ".github", "workflows", "ci.yml"), "name: ci\n");
  let stored = "";
  const held = await deliver(r, [], { storeDiff: (text) => ((stored = text), true) });
  assert.equal(held.status, "held", JSON.stringify(held));
  if (held.status !== "held") return;
  assert.deepEqual(held.pushed, ["o/r"]);
  assert.deepEqual(held.members.map((member) => [member.repo, member.guarded]), [["o/r", []], ["o/site", [".github/workflows/ci.yml"]]]);
  assert.equal(held.shown, "", "a sibling's file is not shown on the thread");
  assert.match(stored, /^diff --git a\/o\/site\/\.github\/workflows\/ci\.yml/, "the run's page has it, under its repository");
  assert.equal(r.originHas("o/site", BRANCH), false);
  assert.equal(drafts(r).length, 0);

  // approved: exactly the held commits, each member with its draft
  const result = await deliver(r, [], { approved: held.members });
  assert.equal(result.status, "delivered", JSON.stringify(result));
  assert.equal(git(r.dir, "--git-dir", r.origins["o/site"]!, "show", `${BRANCH}:.github/workflows/ci.yml`), "name: ci");
  assert.equal(drafts(r).length, 2);
});

test("an approved push that the host refuses is not retried: its person hears why at once", async (t) => {
  const r = await rig(t);
  mkdirSync(join(r.tree, "site", ".github", "workflows"), { recursive: true });
  writeFileSync(join(r.tree, "site", ".github", "workflows", "ci.yml"), "name: ci\n");
  const held = await deliver(r);
  assert.equal(held.status, "held", JSON.stringify(held));
  if (held.status !== "held") return;
  const hook = join(r.origins["o/site"]!, "hooks", "pre-receive");
  writeFileSync(hook, "#!/bin/sh\necho no workflows >&2\nexit 1\n", { mode: 0o755 });
  const refused = await deliver(r, [], { approved: held.members });
  assert.equal(refused.status, "blocked");
  if (refused.status !== "blocked") return;
  assert.equal(refused.retryable, undefined, refused.reason);
  assert.match(refused.reason, /^o\/site: push failed: [\s\S]*no workflows/);
  rmSync(hook);
  assert.equal((await deliver(r, [], { approved: held.members })).status, "delivered");
});
