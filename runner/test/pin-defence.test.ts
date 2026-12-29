/**
 * Defence in depth: a project delivery opens no draft in a member other than the origin on a branch
 * that does not name the origin, so no host can read that draft as another task's. Nothing is pushed.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

import { resolveRoleModels } from "../src/config.js";
import { verifyAndDeliver } from "../src/run/verify-unit.js";
import { BRANCH, git, projectRig } from "./project-delivery-rig.js";

test("a sibling's draft on a branch without the origin's prefix is refused before any push", async (t) => {
  const r = await projectRig(t, { "o/r": ["true"], "o/site": ["true"] });
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  // the branch names o/r (`agent/r-…`); a task whose origin is o/site would open o/r's draft on it
  const result = await verifyAndDeliver({
    layout: "nested",
    target: {
      kind: "draft",
      host: r.host,
      runID: "20261206T000000000Z-run1",
      models: resolveRoleModels({ model: "p/m", roles: {} } as never),
      cost: { totalUSD: 0, sessions: [], unpriced: false } as never,
      durationMs: 1000,
    },
    origin: "o/site",
    members: r.members,
    thread: { number: 1, title: "A feature" } as never,
    branch: BRANCH,
    modelKeys: [],
    summary: "Did the feature.",
    log: () => {},
  });
  assert.equal(result.status, "blocked", JSON.stringify(result));
  if (result.status !== "blocked") return;
  assert.match(result.reason, /^Nothing was pushed\.\n\nThe branch `agent\/r-issue-1-a-feature` does not name o\/site, the task's origin\. So no draft change is opened in o\/r\.$/);
  assert.deepEqual(r.host.calls.filter((call) => call.op === "draft"), [], "no draft");
  for (const slug of ["o/r", "o/site"]) {
    assert.equal(git(r.dir, "--git-dir", r.origins[slug]!, "branch", "--list", BRANCH).trim(), "", `nothing pushed to ${slug}`);
  }
});
