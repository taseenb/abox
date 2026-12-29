/**
 * The rig of the e2e family PIN: a task keeps the unit it started in while the configuration's projects
 * change. `o/r` (the harness's) and `o/site`; the project `shop` written and rewritten between ticks (each tick is a new
 * agentd, so it reads the file as it is then).
 */
import { join } from "node:path";
import { existsSync, writeFileSync } from "node:fs";

import {
  addRepo,
  connect,
  CORRECTION_TURNS,
  git,
  harness,
  labelSet,
  leadSessionCount,
  mention,
  readJson,
  runUntil,
  startFakeServer,
  writeJson,
  type FakeServer,
  type Harness,
} from "./e2e-harness.js";

export const PLAIN_BRANCH = "agent/issue-1-add-a-feature";
export const PROJECT_BRANCH = "agent/r-issue-1-add-a-feature";

export async function pinRig(
  t: { after: (fn: () => Promise<void>) => void },
  options: { leadFile?: string; corrections?: boolean } = {},
): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness({ test: ["true"] });
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      ...(options.leadFile ? { leadFile: options.leadFile } : {}),
      ...(options.corrections ? { leadPolls: 2, leadTurns: CORRECTION_TURNS } : {}),
    },
  );
  t.after(async () => {
    await server.close();
    h.dispose();
  });
  connect(h, server);
  return { h, server };
}

/** Adds a configured repository with its own origin (no issues). */
export function addMember(h: Harness, slug: string): void {
  addRepo(h, slug, [], {});
}

/** The configuration's projects: `shop` with these members, or none. */
export function setShop(h: Harness, repos: string[] | null): void {
  const path = join(h.dir, "config.json");
  const config = readJson<Record<string, any>>(path, {});
  config.projects = repos ? [{ name: "shop", repos }] : [];
  writeJson(path, config);
}

/** The repository entry dropped from the configuration (its origin stays). */
export function dropRepo(h: Harness, slug: string): void {
  const path = join(h.dir, "config.json");
  const config = readJson<Record<string, any>>(path, {});
  config.repos = (config.repos as Array<Record<string, any>>).filter((repo) => repo.slug !== slug);
  writeJson(path, config);
}

/** The PRs of a repository's file (`prs.json` for `o/r`, `prs-o_site.json` for `o/site`). */
export function prsOf(h: Harness, slug: string): Array<Record<string, any>> {
  const file = slug === "o/r" ? "prs.json" : `prs-${slug.replace(/[^A-Za-z0-9]+/g, "_")}.json`;
  return readJson<Array<Record<string, any>>>(join(h.dir, file), []);
}

/** The last commit's subject on `branch` in the repository's origin; "" when the branch is not there. */
export function subjectOn(h: Harness, slug: string, branch: string): string {
  const origin = join(h.dir, `${slug.replace("/", "__")}.git`);
  if (!existsSync(origin)) return "";
  if (!git(["branch", "--list", branch], origin).toString().trim()) return "";
  return git(["log", "-1", "--format=%s", branch], origin).toString().trim();
}

/** The correction runs' `run_started` lines. */
export function correctionStarts(events: Array<Record<string, any>>): Array<Record<string, any>> {
  return events.filter((event) => event.stage === "run_started" && event.correction === true);
}

/**
 * A project task on `o/r#1` in `shop` (`o/r`, `o/site`) delivered: the lead writes `r/feature.txt`, the test
 * `site/feature.txt` while it works, so each member gets a draft PR on `PROJECT_BRANCH`.
 */
export async function projectTask(t: Parameters<typeof pinRig>[0]): Promise<{ h: Harness; server: FakeServer }> {
  const rig = await pinRig(t, { leadFile: "r/feature.txt" });
  const { h, server } = rig;
  addMember(h, "o/site");
  setShop(h, ["o/r", "o/site"]);
  mention(h, 1, "/abox");
  await runUntil(h, () => leadSessionCount(server) > 0);
  writeFileSync(join(h.dir, "workspace", "project.shop@0", "site", "feature.txt"), "the feature\n");
  await runUntil(h, () => labelSet(h).has("agent:review") || labelSet(h).has("agent:blocked"), 18);
  return rig;
}
