/** A project task's wiring: which issue starts a project run, what its prompts and timeouts read. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import type { Deps } from "../src/daemon/deps.js";
import {
  projectContextOf,
  projectGone,
  projectStartOf,
  runTimeoutMs,
  verdictProjectOf,
} from "../src/daemon/project-run.js";

const repo = (slug: string, timeout = 30): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: timeout, enabled: true, max_parallel_runs: 1 });
const SHOP: ProjectConfig = { name: "shop", repos: ["acme/web", "acme/api"], max_parallel_runs: 2, timeout_min: 90 };
const CONFIG = { repos: [repo("acme/web"), repo("acme/api", 45), repo("acme/other")], projects: [SHOP] } as unknown as AgentdConfig;

function deps(): Deps {
  return { config: CONFIG } as unknown as Deps;
}

test("an issue on a member starts a project run; its branch prefix is the member's folder", () => {
  assert.deepEqual(projectStartOf(deps(), "acme/web"), { name: "shop", folder: "web" });
  assert.deepEqual(projectStartOf(deps(), "Acme/API"), { name: "shop", folder: "api" });
  assert.equal(projectStartOf(deps(), "acme/other"), null);
});

test("a project run's prompts know the project, its members and the origin; a repository's run knows none", () => {
  const d = deps();
  const context = projectContextOf(d, { repo: "acme/api", project: "shop", slot: 1 });
  assert.equal(context?.name, "shop");
  assert.equal(context?.origin, "acme/api");
  assert.equal(context?.slot, 1);
  assert.deepEqual(context?.members.map((member) => member.folder), ["web", "api"]);
  assert.deepEqual(verdictProjectOf(d, { repo: "acme/api", project: "shop", slot: 1 }), { folders: ["web", "api"] });
  assert.equal(projectContextOf(d, { repo: "acme/web", slot: 0 }), undefined);
  assert.equal(verdictProjectOf(d, { repo: "acme/web", slot: 0 }), undefined);
});

test("a project run's session timeout is the project's; a repository run's its own", () => {
  const d = deps();
  assert.equal(runTimeoutMs(d, { repo: "acme/web", project: "shop" }, repo("acme/web")), 90 * 60_000);
  assert.equal(runTimeoutMs(d, { repo: "acme/web" }, repo("acme/web")), 30 * 60_000);
});

test("a project run whose project is gone cannot go on", () => {
  const d = deps();
  assert.equal(projectGone(d, { project: "shop" }), null);
  assert.equal(projectGone(d, {}), null);
  assert.equal(projectGone(d, { project: "gone" }), "project gone is no longer configured");
});
