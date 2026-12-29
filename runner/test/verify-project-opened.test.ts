/**
 * A project delivery's drafts as they open: `onOpened` once per draft the pass opens, never for a change that was open
 * already. A correction does not take an open member change the thread did not record.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { join } from "node:path";

import { resolveRoleModels } from "../src/config.js";
import { unrecordedReason, verifyAndDeliver, type RecordedChange } from "../src/run/verify-unit.js";
import { BRANCH, git, projectRig, type ProjectRig } from "./project-delivery-rig.js";

const THREAD = { number: 1, title: "A feature" } as never;

function deliver(r: ProjectRig, opened: string[], recorded?: RecordedChange[]): ReturnType<typeof verifyAndDeliver> {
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
    onOpened: (slug, change) => opened.push(`${slug} ${change.id}`),
    log: () => {},
  });
}

const subjectsOf = (r: ProjectRig, slug: string): string[] => git(r.dir, "--git-dir", r.origins[slug]!, "log", "--format=%s", BRANCH).split("\n");

test("onOpened: once per draft as the host answers it; a later draft's failure keeps it; the retry's existing change is not reported", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const draft = r.host.draft.bind(r.host);
  r.host.draft = async (body) => {
    if (body.slug === "o/site") throw new Error("the host said no");
    return await draft(body);
  };
  const opened: string[] = [];
  const first = await deliver(r, opened);
  assert.equal(first.status, "blocked");
  assert.deepEqual(opened, ["o/r o/r#1"], "the origin's draft reported before o/site's failed");
  r.host.draft = draft;
  const retry = await deliver(r, opened);
  assert.equal(retry.status, "delivered", JSON.stringify(retry));
  assert.deepEqual(opened, ["o/r o/r#1", "o/site o/site#1"], "o/r's change, taken as it is, is not reported again");
});

test("a correction with an open member change the thread did not record: blocked with a plain reason, nothing pushed", async (t) => {
  const r = await projectRig(t);
  writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(r.tree, "site", "page.html"), "<p>done</p>\n");
  const built = await deliver(r, []);
  assert.equal(built.status, "delivered", JSON.stringify(built));
  const before = { r: subjectsOf(r, "o/r"), site: subjectsOf(r, "o/site") };

  writeFileSync(join(r.tree, "r", "feature.txt"), "fixed\n");
  const opened: string[] = [];
  const result = await deliver(r, opened, [{ repo: "o/r", change: "o/r#1" }]);
  assert.equal(result.status, "blocked", JSON.stringify(result));
  if (result.status !== "blocked") return;
  assert.equal(result.retryable, undefined, "not retried");
  assert.equal(result.reason, `Nothing was pushed.\n\n${unrecordedReason("o/site", "https://example.invalid/o/site/changes/1", BRANCH)}`);
  assert.equal(
    unrecordedReason("o/site", "o/site#1", "b"),
    "o/site: the change o/site#1 is open on `b`, but this task did not record it. So this correction does not push to it.",
  );
  assert.deepEqual(opened, []);
  assert.deepEqual({ r: subjectsOf(r, "o/r"), site: subjectsOf(r, "o/site") }, before, "nothing pushed");
});
