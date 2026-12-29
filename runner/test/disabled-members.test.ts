/**
 * A project's disabled member: a task's members are the enabled ones, its prompt names a disabled one, and a correction
 * holding a disabled member's open change is refused before any claim. A removed repository's entry a reload keeps for
 * a run (draining) is not disabled so.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import type { Deps } from "../src/daemon/deps.js";
import { projectContextOf } from "../src/daemon/project-run.js";
import { claimMembers, threadRefusalOf } from "../src/daemon/thread-unit.js";
import type { ThreadRecord } from "../src/state.js";
import { projectSection } from "../src/run/project-prompt.js";

const repo = (slug: string, more: Partial<RepoConfig> = {}): RepoConfig => ({
  slug,
  base: "main",
  setup: [],
  test: [],
  timeout_min: 30,
  enabled: true,
  max_parallel_runs: 1,
  ...more,
});
const SHOP: ProjectConfig = { name: "shop", repos: ["acme/web", "acme/api", "other/api"], max_parallel_runs: 2, timeout_min: 90 };
const AT = { source: "github", thread: "acme/web#7", repo: "acme/web" };
const WORDS = { thread: "issue" };

function deps(repos: RepoConfig[], threads: Record<string, ThreadRecord> = {}): Deps {
  const config = { repos, projects: [SHOP] } as unknown as AgentdConfig;
  return { config, state: { data: { threads } } } as unknown as Deps;
}

const disabledApi = [repo("acme/web"), repo("acme/api", { enabled: false }), repo("other/api")];

test("a task claims the enabled members; a disabled one's absence leaves the others' folders as they are", () => {
  const d = deps(disabledApi);
  // other/api keeps OWNER__REPO: the folder rule runs over every configured member, the disabled one included
  assert.deepEqual(claimMembers(d, AT, "shop"), [
    { repo: "acme/web", folder: "web" },
    { repo: "other/api", folder: "other__api" },
  ]);
  // a removed repository's entry a reload keeps for a run is not disabled by the person: it stays the task's
  const draining = deps([repo("acme/web"), repo("acme/api", { enabled: false, draining: true }), repo("other/api")]);
  assert.deepEqual(
    claimMembers(draining, AT, "shop").map((member) => member.repo),
    ["acme/web", "acme/api", "other/api"],
  );
});

test("the prompt names a disabled member the run does not hold, in one line", () => {
  const d = deps(disabledApi);
  const members = claimMembers(d, AT, "shop");
  const context = projectContextOf(d, { repo: "acme/web", project: "shop", slot: 0, members });
  assert.deepEqual(context?.disabled, ["acme/api"]);
  const section = projectSection(context);
  assert.match(section, /^acme\/api is disabled on this box, so this task does not change it\.$/m);
  assert.doesNotMatch(section, /`api\/`/);
  // a member the run recorded is never cut afterwards: disabled mid-run, it stays the run's and is not named
  const held = projectContextOf(d, { repo: "acme/web", project: "shop", slot: 0, members: [...members, { repo: "acme/api", folder: "api" }] });
  assert.equal(held?.disabled, undefined);
  assert.doesNotMatch(projectSection(held), /disabled/);
});

test("a correction whose record holds an open change of a disabled member is refused, naming it in the doctor's words", () => {
  const record = (ended: boolean): ThreadRecord =>
    ({
      state: "review",
      rounds: 1,
      repo: "acme/web",
      project: "shop",
      changes: [
        { repo: "acme/web", branch: "web-7", change: "PR_1" },
        { repo: "acme/api", branch: "web-7", change: "PR_2", ...(ended ? { ended: { state: "merged", at: "2026-12-06T00:00:00Z" } } : {}) },
      ],
    }) as ThreadRecord;
  const open = deps(disabledApi, { "github:acme/web#7": record(false) });
  assert.equal(
    threadRefusalOf(open, AT, "acme/web", WORDS),
    "acme/api is disabled on this box, so this task cannot change it. Run sudo abox repos set acme/api --enabled true to enable it.",
  );
  // the change ended: nothing left to change there
  assert.equal(threadRefusalOf(deps(disabledApi, { "github:acme/web#7": record(true) }), AT, "acme/web", WORDS), null);
  // every member enabled: the correction runs
  assert.equal(threadRefusalOf(deps([repo("acme/web"), repo("acme/api"), repo("other/api")], { "github:acme/web#7": record(false) }), AT, "acme/web", WORDS), null);
});
