/**
 * The one delivery: a lone repository is a flat unit of one member, a project a nested unit; the same
 * function delivers both. What the layout decides is the blocked text (a nested unit names the member and says what
 * was pushed) and the result's `members` (a nested unit's only); the rest is the same for both: a step no member runs
 * is reported skipped, and every push credential is asked before the tests and again before the first push.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { resolveRoleModels } from "../src/config.js";
import type { StepEvent } from "../src/run/verify.js";
import { verifyAndDeliver, type MemberAccess } from "../src/run/verify-unit.js";
import type { Layout } from "../src/units.js";
import { deliveryRig } from "./delivery-rig.js";
import { BRANCH, projectRig, repoConfig } from "./project-delivery-rig.js";

const THREAD = { number: 1, title: "A feature" } as never;

interface Unit {
  members: MemberAccess[];
  host: ReturnType<typeof fakeRepoHost>;
  dir: string;
  branch: string;
}

/** The same task, one changed file in `o/r` whose tests run `test`: as a flat unit, or as a nested unit of `o/r` alone. */
async function unitOf(t: { after: (fn: () => void | Promise<void>) => void }, layout: Layout, tests: string[]): Promise<Unit> {
  if (layout === "nested") {
    const r = await projectRig(t, { "o/r": tests });
    writeFileSync(join(r.tree, "r", "feature.txt"), "done\n");
    return { members: r.members.filter((member) => member.repo.slug === "o/r"), host: r.host, dir: r.dir, branch: BRANCH };
  }
  const repo = repoConfig("o/r", tests);
  const rig = await deliveryRig(repo, { "README.md": "# o/r\n" }, { t });
  writeFileSync(join(rig.tree, "feature.txt"), "done\n");
  // the rig's slot is prepared on its own branch
  return { members: [{ repo, git: rig.git(), access: rig.access }], host: fakeRepoHost(), dir: rig.dir, branch: "agent/issue-1" };
}

function deliver(layout: Layout, unit: Unit, steps: StepEvent[] = []): ReturnType<typeof verifyAndDeliver> {
  return verifyAndDeliver({
    layout,
    target: {
      kind: "draft",
      host: unit.host,
      runID: "20261207T000000000Z-run1",
      models: resolveRoleModels({ model: "p/m", roles: {} } as never),
      cost: { totalUSD: 0, sessions: [], unpriced: false } as never,
      durationMs: 1000,
    },
    origin: "o/r",
    members: unit.members,
    thread: THREAD,
    branch: unit.branch,
    modelKeys: [],
    summary: "Did the feature.",
    onStep: (event) => steps.push(event),
    log: () => {},
  });
}

const ended = (steps: StepEvent[]): string[] => steps.filter((event) => event.phase === "end").map((event) => `${event.step} ${event.phase === "end" ? event.outcome : ""}`);

test("the same task delivered flat and nested: one draft each, the same steps; only a nested unit's result names its members", async (t) => {
  for (const layout of ["flat", "nested"] as const) {
    const unit = await unitOf(t, layout, ["true"]);
    const steps: StepEvent[] = [];
    const result = await deliver(layout, unit, steps);
    assert.equal(result.status, "delivered", `${layout}: ${JSON.stringify(result)}`);
    if (result.status !== "delivered") return;
    assert.equal(result.change?.id, "o/r#1", layout);
    assert.deepEqual(result.paths, ["feature.txt"], layout);
    assert.deepEqual(ended(steps), ["export ok", "tests ok", "scan ok", "push ok", "change ok"], layout);
    assert.deepEqual(result.members?.map((member) => member.repo), layout === "nested" ? ["o/r"] : undefined, layout);
  }
});

test("a draft already open: every step reported skipped for both layouts, the change taken as it is", async (t) => {
  for (const layout of ["flat", "nested"] as const) {
    const unit = await unitOf(t, layout, []);
    assert.equal((await deliver(layout, unit)).status, "delivered", layout);
    const steps: StepEvent[] = [];
    const again = await deliver(layout, unit, steps);
    assert.equal(again.status, "delivered", layout);
    if (again.status !== "delivered") return;
    assert.equal(again.change?.id, "o/r#1", layout);
    assert.deepEqual(ended(steps), ["export skipped", "tests skipped", "scan skipped", "push skipped", "change skipped"], layout);
  }
});

test("a blocked delivery: a flat unit's text is its member's own with its paths; a nested unit's names it and says nothing was pushed", async (t) => {
  for (const layout of ["flat", "nested"] as const) {
    const unit = await unitOf(t, layout, ["false"]);
    const result = await deliver(layout, unit);
    assert.equal(result.status, "blocked", layout);
    if (result.status !== "blocked") return;
    assert.notEqual(result.retryable, true, layout);
    if (layout === "flat") {
      assert.match(result.reason, /^tests failed/);
      assert.deepEqual(result.paths, ["feature.txt"]);
    } else {
      assert.match(result.reason, /^Nothing was pushed\.\n\no\/r: tests failed/);
      assert.deepEqual(result.paths, []);
    }
  }
});

test("a push credential not ready: both layouts ask it before the tests, which do not run; the text names the member only nested", async (t) => {
  for (const layout of ["flat", "nested"] as const) {
    const unit = await unitOf(t, layout, []);
    const tested = join(unit.dir, "tested");
    unit.members[0]!.repo.test.push(`touch ${JSON.stringify(tested)}`);
    Object.assign(unit.members[0]!.git, {
      credential: async (): Promise<void> => {
        throw new Error("no token yet");
      },
    });
    const result = await deliver(layout, unit);
    assert.equal(result.status, "blocked", layout);
    if (result.status !== "blocked") return;
    assert.equal(result.retryable, true, layout);
    assert.equal(existsSync(tested), false, `${layout}: the tests ran although nothing could be pushed`);
    assert.match(result.reason, layout === "nested" ? /^o\/r: the push credential is not available yet: / : /^the push credential is not available yet: /);
  }
});
