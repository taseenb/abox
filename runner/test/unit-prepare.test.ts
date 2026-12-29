/**
 * One prepare. A run's workspace comes from its unit and its slot through one function (`prepareRun`):
 * a flat unit's one member at the slot's tree itself (folder `""`), a nested unit's members in their folders. The same
 * steps per member either way; only where the folders sit differs (a nested unit's `project-reset` first, its project
 * target). Recovery after a restart takes one path over both layouts.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { parseConfig, type AgentdConfig } from "../src/config.js";
import { workspaceOfRun } from "../src/daemon/context.js";
import type { Deps } from "../src/daemon/deps.js";
import { prepareRun } from "../src/daemon/project-run.js";
import { recoverTrees } from "../src/daemon/recovery-slots.js";
import type { ActiveRun } from "../src/state.js";

const BRANCH = "agent/issue-1-x";

const config = (): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [
      { slug: "acme/web", base: "main", max_parallel_runs: 2 },
      { slug: "acme/api", base: "trunk", max_parallel_runs: 2 },
      { slug: "acme/cli", base: "main", max_parallel_runs: 2 },
    ],
    projects: [{ name: "shop", repos: ["acme/web", "acme/api"], max_parallel_runs: 2 }],
  });

type Call = [string, ...unknown[]];

/** Deps with a helper and a git that record each step; `slots` is what the helper says of each unit's slots. */
function deps(t: { after: (fn: () => void) => void }, calls: Call[], options: { runs?: ActiveRun[]; threads?: Record<string, unknown>; slots?: Record<string, { present: number[]; usable: number[] }> } = {}): Deps {
  const reposRoot = mkdtempSync(join(tmpdir(), "abox-unit-prepare-"));
  t.after(() => rmSync(reposRoot, { recursive: true, force: true }));
  const git = (slug: string) => ({
    fetch: async () => void calls.push(["fetch", slug]),
    run: async (args: string[], options: { cwd: string }) => {
      // a bare clone made once: the next prepare of the member finds it
      if (args[0] === "init") writeFileSync(join(options.cwd, "HEAD"), "ref: refs/heads/main\n");
      if (args[0] === "rev-parse") {
        calls.push(["commit", slug, args.at(-1)]);
        return `${slug}@${args.at(-1)!.replace("^{commit}", "")}\n`;
      }
      if (args[0] === "update-ref") calls.push(["mark", slug, args[1]]);
      return "";
    },
    tryRun: async () => ({ code: 1, stdout: "", stderr: "" }),
  });
  const slots = options.slots ?? {};
  return {
    config: config(),
    paths: { workspaceRoot: "/ws", reposRoot },
    git: { forRepo: git },
    state: { data: { threads: options.threads ?? {} } },
    store: { list: () => options.runs ?? [] },
    watchdog: { mark: () => {} },
    workspace: {
      projectReset: async (request: unknown) => void calls.push(["project-reset", request]),
      prepare: async ({ git: _git, repoDir: _dir, ...request }: Record<string, unknown>) => {
        calls.push(["prepare", request]);
        return { prepared: true };
      },
      slots: async ({ repo }: { repo: string }) => slots[repo] ?? { present: [], usable: [] },
      projectSlots: async ({ project }: { project: string }) => slots[`project ${project}`] ?? { present: [], usable: [] },
      release: async (request: unknown) => void calls.push(["release", request]),
      projectRelease: async (request: unknown) => void calls.push(["project-release", request]),
    },
    log: () => {},
  } as unknown as Deps;
}

function run(given: Partial<ActiveRun>): ActiveRun {
  return {
    run_id: "run-1",
    source: "github",
    thread: "acme/web#1",
    repo: "acme/web",
    phase: "building",
    branch: BRANCH,
    slot: 1,
    ...given,
  } as ActiveRun;
}

const flat = (given: Partial<ActiveRun> = {}): ActiveRun => run({ unit: { name: "acme/web", layout: "flat" }, ...given });
const nested = (given: Partial<ActiveRun> = {}): ActiveRun =>
  run({
    unit: { name: "shop", layout: "nested" },
    project: "shop",
    members: [
      { repo: "acme/web", folder: "web" },
      { repo: "acme/api", folder: "api" },
    ],
    ...given,
  });

/** The steps one member's prepare takes, in order: fetch, its target's commit, the prepared marks, the helper's reset. */
function memberSteps(slug: string, target: string, mode: "build" | "correction", project?: { name: string; dir: string }, also?: string): Call[] {
  return [
    ["fetch", slug],
    ["commit", slug, `${target}^{commit}`],
    ["mark", slug, `refs/abox/prepared/${BRANCH}`],
    ["mark", slug, `refs/heads/${BRANCH}`],
    ["prepare", { repo: slug, slot: 1, branch: BRANCH, mode, target, ...(also ? { also: [also] } : {}), ...(project ? { project } : {}) }],
  ];
}

test("one prepare: a flat unit's one member at the tree itself, a nested unit's in their folders, the same steps per member", async (t) => {
  const flatCalls: Call[] = [];
  const flatPrepared = await prepareRun(deps(t, flatCalls), flat());
  assert.deepEqual(flatPrepared, [{ folder: "", repo: "acme/web", commit: "acme/web@refs/remotes/origin/main" }]);
  assert.deepEqual(flatCalls, memberSteps("acme/web", "refs/remotes/origin/main", "build"));

  const nestedCalls: Call[] = [];
  const nestedPrepared = await prepareRun(deps(t, nestedCalls), nested());
  assert.deepEqual(nestedPrepared.map((member) => [member.folder, member.repo]), [["web", "acme/web"], ["api", "acme/api"]]);
  assert.deepEqual(nestedCalls, [
    ["project-reset", { project: "shop", slot: 1, keep: ["web", "api"] }],
    ...memberSteps("acme/web", "refs/remotes/origin/main", "build", { name: "shop", dir: "web" }),
    ...memberSteps("acme/api", "refs/remotes/origin/trunk", "build", { name: "shop", dir: "api" }),
  ]);

  // the run's tree: its unit's slot, the member's folders inside a nested one
  const d = deps(t, []);
  assert.equal(workspaceOfRun(d, flat()), "/ws/acme__web@1");
  assert.equal(workspaceOfRun(d, nested()), "/ws/project.shop@1");
  assert.equal(workspaceOfRun(d, run({ slot: 0 })), "/ws/acme__web@0", "a run recorded without its unit reads it from its repository");
});

test("one prepare, a correction: a flat unit's member at its branch's head; a nested unit's member whose change has the branch, the other at its base", async (t) => {
  const flatCalls: Call[] = [];
  await prepareRun(deps(t, flatCalls), flat({ phase: "correcting", correction: true }), { correction: true });
  assert.deepEqual(flatCalls, memberSteps("acme/web", `refs/remotes/origin/${BRANCH}`, "correction", undefined, "refs/remotes/origin/main"));

  const nestedCalls: Call[] = [];
  const threads = { "github:acme/web#1": { rounds: 1, repo: "acme/web", project: "shop", changes: [{ repo: "acme/api", branch: BRANCH, change: "acme/api#7" }] } };
  await prepareRun(deps(t, nestedCalls, { threads }), nested({ phase: "correcting", correction: true }), { correction: true });
  assert.deepEqual(nestedCalls, [
    ["project-reset", { project: "shop", slot: 1, keep: ["web", "api"] }],
    ...memberSteps("acme/web", "refs/remotes/origin/main", "build", { name: "shop", dir: "web" }),
    ...memberSteps("acme/api", `refs/remotes/origin/${BRANCH}`, "correction", { name: "shop", dir: "api" }, "refs/remotes/origin/trunk"),
  ]);
});

test("recovery after a restart, one path over both layouts: an unheld slot released, a held one not usable prepared again", async (t) => {
  const calls: Call[] = [];
  const runs = [flat({ run_id: "run-flat", slot: 1 }), nested({ run_id: "run-nested", thread: "acme/web#2", slot: 0 }), flat({ run_id: "run-cli", repo: "acme/cli", unit: { name: "acme/cli", layout: "flat" }, slot: 0, phase: "delivering" })];
  const slots = {
    "acme/web": { present: [0, 1], usable: [0] },
    "acme/api": { present: [], usable: [] },
    "acme/cli": { present: [0], usable: [] },
    "project shop": { present: [0, 2], usable: [2] },
  };
  await recoverTrees(deps(t, calls, { runs, slots }));
  const releases = calls.filter((call) => call[0] === "release" || call[0] === "project-release");
  assert.deepEqual(releases, [
    ["release", { repo: "acme/web", slot: 0 }],
    ["project-release", { project: "shop", slot: 2 }],
  ]);
  const prepares = calls.filter((call) => call[0] === "prepare" || call[0] === "project-reset").map((call) => call[1]);
  assert.deepEqual(prepares, [
    // the flat run's slot 1, at its tree; the delivering run's left to its export
    { repo: "acme/web", slot: 1, branch: BRANCH, mode: "build", target: "refs/remotes/origin/main" },
    // the nested run's slot 0, its members in their folders
    { project: "shop", slot: 0, keep: ["web", "api"] },
    { repo: "acme/web", slot: 0, branch: BRANCH, mode: "build", target: "refs/remotes/origin/main", project: { name: "shop", dir: "web" } },
    { repo: "acme/api", slot: 0, branch: BRANCH, mode: "build", target: "refs/remotes/origin/trunk", project: { name: "shop", dir: "api" } },
  ]);
});

test("one prepare: kept work on another branch than the run's is not resumed", async (t) => {
  const calls: Call[] = [];
  const threads = { "github:acme/web#1": { rounds: 1, repo: "acme/web", kept: [{ repo: "acme/web", branch: "agent/issue-1-y", base: "a".repeat(40) }] } };
  await prepareRun(deps(t, calls, { threads }), flat());
  assert.deepEqual(calls, memberSteps("acme/web", "refs/remotes/origin/main", "build"));
});
