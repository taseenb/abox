/** A run's `run_started` keys over its unit: a nested unit's name and members; a flat unit's none. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";

import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ProjectConfig } from "../src/config-projects.js";
import { unitLedgerKeys } from "../src/units.js";

const repo = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 30, enabled: true, max_parallel_runs: 1 });
const SHOP: ProjectConfig = { name: "shop", repos: ["acme/web", "acme/api", "acme/docs"], max_parallel_runs: 2, timeout_min: 90 };
const CONFIG = { repos: [repo("acme/web"), repo("acme/api"), repo("acme/docs"), repo("acme/other")], projects: [SHOP] } as unknown as AgentdConfig;

test("a project run's run_started names the project and every member, the origin first", () => {
  assert.deepEqual(unitLedgerKeys(CONFIG, { repo: "acme/api", project: "shop" }), { project: "shop", repos: ["acme/api", "acme/web", "acme/docs"] });
  assert.deepEqual(unitLedgerKeys(CONFIG, { repo: "Acme/Web", project: "shop" }).repos, ["Acme/Web", "acme/api", "acme/docs"], "the origin as the run has it, once");
});

test("a plain run's run_started gains nothing; a project a reload removed keeps its name and the origin", () => {
  assert.deepEqual(unitLedgerKeys(CONFIG, { repo: "acme/other" }), {});
  assert.deepEqual(unitLedgerKeys(CONFIG, { repo: "acme/web", project: "gone" }), { project: "gone", repos: ["acme/web"] });
});
