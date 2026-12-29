/**
 * The areas check across units, reload and the thread lookups: a project run's public text keeps its members'
 * names and links, a project run and its member's own run wait for each other, a reload keeps a dropped project's
 * config while its run is in flight, and a member's change resolves by its repository.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import type { Deps } from "../src/daemon/deps.js";
import { publicScope } from "../src/daemon/links.js";
import { decide, othersOf, schedule } from "../src/daemon/schedule.js";
import { threadOfChange } from "../src/daemon/threads.js";
import { publicText } from "../src/publictext.js";
import { quotedBlock } from "../src/safetext.js";
import { emptyState, type ActiveRun } from "../src/state.js";
import { WHOLE_REPOSITORY } from "../src/run/verdict.js";
import { projectOf } from "../src/units.js";

const repo = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });
const SHOP: ProjectConfig = { name: "shop", repos: ["acme/web", "acme/api"], max_parallel_runs: 1, timeout_min: 60 };
const CONFIG = { repos: ["acme/web", "acme/api", "acme/secret"].map(repo), projects: [SHOP] } as unknown as AgentdConfig;

function deps(runs: ActiveRun[] = []): Deps {
  return {
    config: CONFIG,
    git: { hostRemote: async (slug: string) => `https://github.com/${slug}.git` },
    daemonSecrets: [],
    held: { current: () => [] },
    modelKeys: [],
    values: { plain: () => [] },
    log: () => {},
    store: { list: () => runs },
    state: { data: emptyState() },
  } as unknown as Deps;
}

test("publicScope: without a project today's scope; with one, every member is no other repository and its link stays", async () => {
  const d = deps();
  assert.deepEqual(await publicScope(d, "acme/web"), {
    repoUrl: "https://github.com/acme/web",
    otherRepos: ["acme/api", "acme/secret"],
    secrets: [],
  });
  assert.deepEqual(await publicScope(d, "acme/web", "shop"), {
    repoUrl: "https://github.com/acme/web",
    memberUrls: ["https://github.com/acme/api"],
    otherRepos: ["acme/secret"],
    secrets: [],
  });
  // a project no longer configured has no members: the scope of a repository alone
  assert.deepEqual(await publicScope(d, "acme/web", "gone"), await publicScope(d, "acme/web"));
});

test("public text in a project: a member named is kept, a non-member withheld; a member's link stays a link, another's is text", async () => {
  const d = deps();
  const plain = await publicScope(d, "acme/web");
  const project = await publicScope(d, "acme/web", "shop");
  assert.equal(publicText("The API lives in acme/api.", plain), null, "outside a project the sibling is another repository");
  assert.equal(publicText("The API lives in acme/api.", project), "The API lives in acme/api.");
  assert.equal(publicText("See acme/secret for the keys.", project), null);
  assert.notEqual(quotedBlock("edited acme/api/src/x.ts", project.otherRepos, { lines: 5, chars: 200 }), null);
  assert.equal(quotedBlock("edited acme/secret/x.ts", project.otherRepos, { lines: 5, chars: 200 }), null);

  const pr = "https://github.com/acme/api/pull/7";
  assert.equal(publicText(`Opened ${pr}`, project), `Opened ${pr}`);
  assert.equal(publicText(`[the API change](${pr})`, project), `[the API change](${pr})`);
  assert.equal(publicText(`Opened ${pr}`, plain), null, "outside a project the sibling's link names another repository");
  assert.equal(publicText(`Opened ${pr}`, { ...plain, otherRepos: [] }), `Opened \`${pr}\``, "and is no link");
  const outside = "https://github.com/other/thing/pull/1";
  assert.equal(publicText(`Opened ${outside}`, project), `Opened \`${outside}\``);
  assert.equal(publicText(`[x](${outside})`, project)?.startsWith("\\["), true);
});

function run(id: string, extra: Partial<ActiveRun>): ActiveRun {
  return { run_id: id, source: "github", thread: `acme/web#${id}`, repo: "acme/web", phase: "building", slot: 0, branch: `agent/issue-${id}`, ...extra } as ActiveRun;
}

test("othersOf: a member's own run and a run of its project see each other; another project's or repository's run not", () => {
  const own = run("1", { areas: ["src"] });
  const project = run("2", { project: "shop", repo: "acme/api", areas: ["web/src"] });
  const apiOwn = run("3", { repo: "acme/api", areas: ["lib"] });
  const secret = run("4", { repo: "acme/secret", areas: ["x"] });
  const other = run("5", { project: "elsewhere", repo: "acme/secret", areas: ["x"] });
  const d = deps([own, project, apiOwn, secret, other]);
  const ids = (of: ActiveRun) => othersOf(d, of).map((entry) => entry.run_id);
  assert.deepEqual(ids(own), ["2"], "acme/web's own run waits for the project run (acme/web is a member)");
  assert.deepEqual(ids(project), ["1", "3"], "the project run waits for every member's own run");
  assert.deepEqual(ids(apiOwn), ["2"]);
  assert.deepEqual(ids(secret), ["5"], "the other project's run is on acme/secret");
  // with no project run in flight, the repository's runs only (today)
  const plain = deps([own, run("6", { areas: ["docs"] }), apiOwn]);
  assert.deepEqual(othersOf(plain, own).map((entry) => entry.run_id), ["6"]);
});

function scheduling(t: { after: (fn: () => void) => void }, runs: ActiveRun[], changed: Record<string, string[]>) {
  const reposRoot = mkdtempSync(join(tmpdir(), "abox-project-scope-"));
  t.after(() => rmSync(reposRoot, { recursive: true, force: true }));
  for (const slug of ["acme/web", "acme/api"]) {
    mkdirSync(join(reposRoot, `${slug.replace("/", "__")}.git`));
    writeFileSync(join(reposRoot, `${slug.replace("/", "__")}.git`, "HEAD"), "ref: refs/heads/main\n");
  }
  const asked: unknown[] = [];
  const events: Record<string, unknown>[] = [];
  const d = {
    ...deps(runs),
    paths: { reposRoot },
    git: { forRepo: () => ({ tryRun: async () => ({ code: 0, stdout: "base0\n" }) }) },
    workspace: {
      changes: async (request: { repo: string; project?: { name: string; dir: string } }) => {
        asked.push(request);
        return { paths: changed[request.repo] ?? [] };
      },
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => events.push(event) },
  } as unknown as Deps;
  return { d, asked, events };
}

test("schedule: another unit's run counts as the whole repository; two project runs compare folder paths", async (t) => {
  const own = run("1", { areas: ["src"], phase: "triaging" });
  const project = run("2", { project: "shop", repo: "acme/api", areas: ["web/docs"], slot: 1 });
  const across = scheduling(t, [own, project], {});
  const decision = await schedule(across.d, own);
  assert.equal(decision.decision, "wait");
  assert.equal(decision.reason, "run acme/web#2 may touch the whole repository");
  assert.deepEqual(across.asked, [], "no changes read for another unit's run");
  assert.deepEqual((await schedule(across.d, project)).reason, "run acme/web#1 may touch the whole repository", "and the reverse");

  const changed = { "acme/web": ["src/a.ts"], "acme/api": ["lib/x.go"] };
  const near = scheduling(t, [project, run("3", { project: "shop", repo: "acme/web", areas: ["api/lib"] })], changed);
  const waits = await schedule(near.d, near.d.store.list()[1] as ActiveRun);
  assert.equal(waits.decision, "wait");
  assert.deepEqual(waits.blocker?.overlap, ["api/lib", "api/lib/x.go"]);
  assert.deepEqual(near.asked, [
    { repo: "acme/web", project: { name: "shop", dir: "web" }, slot: 1, base: "base0" },
    { repo: "acme/api", project: { name: "shop", dir: "api" }, slot: 1, base: "base0" },
  ]);
  const apart = scheduling(t, [project, run("3", { project: "shop", repo: "acme/web", areas: ["web/assets"] })], changed);
  assert.equal((await schedule(apart.d, apart.d.store.list()[1] as ActiveRun)).decision, "run");

  // a project run whose project is no longer configured: what it changed cannot be read, so the candidate waits
  const gone = run("4", { project: "gone", repo: "acme/web", areas: ["x"] });
  const lost = scheduling(t, [gone, run("5", { project: "gone", repo: "acme/web", areas: ["y"] })], {});
  assert.equal((await schedule(lost.d, lost.d.store.list()[1] as ActiveRun)).reason, "what run acme/web#4 changed could not be read");
  assert.equal(decide(["web/src"], [{ run_id: "x", thread: "t", areas: [WHOLE_REPOSITORY], changes: { paths: [] } }]).decision, "wait");
});

test("threadOfChange: a member's change resolves by its repository", () => {
  const d = deps();
  d.state.data.threads["github:acme/web#3"] = {
    state: "review", rounds: 1, repo: "acme/web", project: "shop", branch: "agent/web-issue-3-x",
    changes: [{ repo: "acme/web", branch: "agent/web-issue-3-x" }, { repo: "acme/api", branch: "agent/web-issue-3-x" }],
  } as never;
  d.state.data.threads["github:acme/secret#1"] = { state: "review", rounds: 1, repo: "acme/secret", branch: "agent/issue-1-y" } as never;
  assert.deepEqual(threadOfChange(d, "github", { id: "acme/api#8", head: "agent/web-issue-3-x", repo: "acme/api" }), { source: "github", thread: "acme/web#3" });
  assert.equal(threadOfChange(d, "github", { id: "acme/other#8", head: "agent/web-issue-3-y", repo: "acme/api" }), null);
});

test("a project a reload keeps for its run (draining) starts no new task", () => {
  assert.equal(projectOf({ projects: [{ ...SHOP, draining: true }] }, "acme/web"), null);
  assert.equal(projectOf({ projects: [SHOP] }, "acme/web")?.name, "shop");
});
