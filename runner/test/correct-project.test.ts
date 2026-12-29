/**
 * A project correction's delivery pass: a member with an open recorded change gets a fast-forward push
 * (no second draft, its body untouched), a first-time member a draft naming the others, a member whose change ended
 * and changes again blocks the correction with nothing pushed; no code change is `answered`.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { resolveRoleModels } from "../src/config.js";
import { prepareUnit } from "../src/run/unit-workspace.js";
import type { MemberChange } from "../src/state-changes.js";
import { membersOf } from "../src/units.js";
import { endedMemberReason, memberSubject, verifyAndDeliver, type RecordedChange } from "../src/run/verify-unit.js";
import { BRANCH, git, projectRig, type ProjectRig } from "./project-delivery-rig.js";

const THREAD = { number: 1, title: "A feature" } as never;

function deliver(r: ProjectRig, recorded?: RecordedChange[], pushed: string[] = []): ReturnType<typeof verifyAndDeliver> {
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
    ...(recorded ? { recorded } : {}),
    onPushed: (slug) => pushed.push(slug),
    log: () => {},
  });
}

/** The correction's slot as agentd prepares it: each recorded member on its branch, the others at their base. */
async function prepare(r: ProjectRig, changes: MemberChange[]): Promise<void> {
  const project = { name: "shop", repos: ["o/r", "o/site"], max_parallel_runs: 1, timeout_min: 30 };
  const prepared = await prepareUnit({
    unit: { name: "shop", layout: "nested", members: membersOf({ repos: r.repos }, project) },
    slot: 0,
    branch: BRANCH,
    helper: r.client,
    gitFor: (slug) => r.git.forRepo(slug),
    accessFor: (slug) => ({ repoDir: join(r.reposRoot, `${slug.replace("/", "__")}.git`) }),
    log: () => {},
    corrects: (slug) => changes.some((entry) => entry.repo === slug && entry.branch === BRANCH),
  });
  assert.equal(prepared.length, 2);
}

const subjects = (r: ProjectRig, slug: string): string[] =>
  git(r.dir, "--git-dir", r.origins[slug]!, "log", "--format=%s", BRANCH).split("\n");
const drafts = (r: ProjectRig): Array<Record<string, unknown>> =>
  r.host.calls.filter((call) => call.op === "draft").map((call) => call.arg as Record<string, unknown>);

test("the texts: a correction's subjects end [correction]; the ended member's reason asks for a new issue", () => {
  assert.equal(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/r", " [correction]").end, "(#1) [correction]");
  assert.equal(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/site", " [correction]").message, "agent: A feature (o/r#1) [correction]");
  // a sibling's subject in a phase and in a revision
  assert.deepEqual(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/site", " [phase 2]"), { message: "agent: A feature (o/r#1) [phase 2]", end: "(o/r#1) [phase 2]" });
  assert.equal(memberSubject({ title: "A feature", number: 1 }, "o/r", "o/r", " [plan]").message, "agent: A feature (#1) [plan]");
  assert.equal(
    endedMemberReason("o/site", "o/site#1", "merged"),
    "o/site: its change o/site#1 is merged, and this correction changes o/site again. Open a new issue for this work.",
  );
});

test("a correction changing both members: two fast-forward pushes to the recorded changes, no draft", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const built = await deliver(r);
  assert.equal(built.status, "delivered", JSON.stringify(built));
  assert.equal(drafts(r).length, 2);

  const recorded = [
    { repo: "o/r", change: "o/r#1" },
    { repo: "o/site", change: "o/site#1" },
  ];
  await prepare(r, recorded.map((entry) => ({ ...entry, branch: BRANCH })));
  assert.equal(readFileSync(join(r.tree, "site", "page.html"), "utf8"), "<p>done</p>\n", "each recorded member on its branch");
  writeFileSync(join(r.tree, "r", "feature.txt"), "fixed\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>fixed</p>\n");
  const result = await deliver(r, recorded);
  assert.equal(result.status, "delivered", JSON.stringify(result));
  if (result.status !== "delivered") return;
  assert.equal(drafts(r).length, 2, "no second draft");
  assert.deepEqual(result.members?.map((member) => [member.repo, member.change.id, member.opened ?? false]), [
    ["o/r", "o/r#1", false],
    ["o/site", "o/site#1", false],
  ]);
  assert.deepEqual(subjects(r, "o/r"), ["agent: A feature (#1) [correction]", "agent: A feature (#1)", "initial"], "fast-forward");
  assert.deepEqual(subjects(r, "o/site"), ["agent: A feature (o/r#1) [correction]", "agent: A feature (o/r#1)", "initial"]);
});

test("a correction changing a first-time member: one push to the recorded change, one draft naming the other", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  const built = await deliver(r);
  assert.equal(built.status, "delivered", JSON.stringify(built));
  assert.equal(drafts(r).length, 1);

  await prepare(r, [{ repo: "o/r", branch: BRANCH, change: "o/r#1" }]);
  writeFileSync(join(r.tree, "r", "feature.txt"), "fixed\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const result = await deliver(r, [{ repo: "o/r", change: "o/r#1" }]);
  assert.equal(result.status, "delivered", JSON.stringify(result));
  if (result.status !== "delivered") return;
  assert.deepEqual(result.members?.map((member) => [member.repo, member.change.id, member.opened ?? false]), [
    ["o/r", "o/r#1", false],
    ["o/site", "o/site#1", true],
  ]);
  const all = drafts(r);
  assert.equal(all.length, 2, "one new draft");
  assert.equal(all[1]?.slug, "o/site");
  assert.match(String(all[1]?.body), /^Part of o\/r#1\n\nThis task also changes o\/r on the same branch, `agent\/r-issue-1-a-feature`\.\n/);
  assert.deepEqual(subjects(r, "o/r"), ["agent: A feature (#1) [correction]", "agent: A feature (#1)", "initial"]);
  assert.deepEqual(subjects(r, "o/site"), ["agent: A feature (o/r#1)", "initial"]);
});

test("a correction changing a member whose change merged: blocked with the reason, nothing pushed", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  assert.equal((await deliver(r)).status, "delivered");

  await prepare(r, [
    { repo: "o/r", branch: BRANCH, change: "o/r#1" },
    { repo: "o/site", branch: BRANCH, change: "o/site#1" },
  ]);
  writeFileSync(join(r.tree, "r", "feature.txt"), "fixed\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>fixed</p>\n");
  const result = await deliver(r, [
    { repo: "o/r", change: "o/r#1" },
    { repo: "o/site", change: "o/site#1", ended: { state: "merged" } },
  ]);
  assert.equal(result.status, "blocked", JSON.stringify(result));
  if (result.status !== "blocked") return;
  assert.equal(result.reason, `Nothing was pushed.\n\n${endedMemberReason("o/site", "o/site#1", "merged")}`);
  assert.equal(result.retryable, undefined, "final");
  assert.deepEqual(subjects(r, "o/r"), ["agent: A feature (#1)", "initial"], "the origin not pushed either");
});

test("a correction with no code change is answered", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  assert.equal((await deliver(r)).status, "delivered");
  await prepare(r, [{ repo: "o/r", branch: BRANCH, change: "o/r#1" }]);
  const result = await deliver(r, [{ repo: "o/r", change: "o/r#1" }]);
  assert.equal(result.status, "answered", JSON.stringify(result));
});

test("onPushed: a member's push to its open change is told at once, also when a later member's push fails", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const built: string[] = [];
  assert.equal((await deliver(r, undefined, built)).status, "delivered");
  assert.deepEqual(built, [], "a first push has no change yet: its draft is told by onOpened");
  const recorded = [{ repo: "o/r", change: "o/r#1" }, { repo: "o/site", change: "o/site#1" }];
  await prepare(r, recorded.map((entry) => ({ ...entry, branch: BRANCH })));
  writeFileSync(join(r.tree, "r", "feature.txt"), "fixed\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>fixed</p>\n");
  // o/site refuses pushes
  writeFileSync(join(r.origins["o/site"]!, "hooks", "pre-receive"), "#!/bin/sh\nexit 1\n", { mode: 0o755 });
  const pushed: string[] = [];
  assert.equal((await deliver(r, recorded, pushed)).status, "blocked");
  assert.deepEqual(pushed, ["o/r"]);
});
