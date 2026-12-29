/**
 * The fixture's admin helper answers the harness ops, so the screenshots and `npm run dev:fixture` show
 * Settings > Models' harnesses and Health > Harnesses: both harnesses installed, OpenCode the default, "Use for runs"
 * planned then applied, and the doctor's rows about each with `checks`.
 */
import assert from "node:assert/strict";
import { test } from "node:test";

import { fakeSettings } from "../dev/fake-settings.js";
import type { OpHarnessShow, OpHarnessStatus } from "../src/observe/ops-types-harness.js";

const ok = <T>(answer: ReturnType<ReturnType<typeof fakeSettings>["answer"]>): T => {
  assert.ok(answer !== undefined && answer.ok, `not an ok answer: ${JSON.stringify(answer)}`);
  return answer.result as T;
};

test("harness.show names both harnesses in their names' order, OpenCode the default, each with a model", () => {
  const show = ok<OpHarnessShow>(fakeSettings().answer("harness.show", {}));
  assert.equal(show.default, "opencode");
  assert.deepEqual(
    show.harnesses.map((h) => [h.id, h.name, h.installed, h.default]),
    [
      ["claude-code", "Claude", true, false],
      ["opencode", "OpenCode", true, true],
    ],
  );
  for (const h of show.harnesses) assert.ok(h.model, `${h.id} has no model`);
});

test("harness.status gives the default first; with checks, the doctor's rows that are not ok", () => {
  const settings = fakeSettings();
  const status = ok<OpHarnessStatus>(settings.answer("harness.status", {}));
  assert.deepEqual(
    status.harnesses.map((h) => [h.id, h.default]),
    [
      ["opencode", true],
      ["claude-code", false],
    ],
  );
  assert.equal(status.checked, undefined);
  assert.ok(status.harnesses.every((h) => h.checks === undefined));
  const checked = ok<OpHarnessStatus>(settings.answer("harness.status", { checks: true }));
  assert.equal(checked.checked, true);
  assert.ok(checked.harnesses.every((h) => Array.isArray(h.checks) && h.checks.every((c) => c.status !== "ok")));
  assert.ok(checked.harnesses.some((h) => (h.checks ?? []).length > 0));
});

test("harness.default plans, then applies: the other harness is the default and comes first", () => {
  const settings = fakeSettings();
  const planned = ok<{ digest: string }>(settings.answer("harness.default", { id: "claude-code", step: "plan" }));
  assert.equal(ok<OpHarnessShow>(settings.answer("harness.show", {})).default, "opencode", "the plan step changed the default");
  ok(settings.answer("harness.default", { id: "claude-code", step: "apply", digest: planned.digest }));
  assert.equal(ok<OpHarnessShow>(settings.answer("harness.show", {})).default, "claude-code");
  assert.equal(ok<OpHarnessStatus>(settings.answer("harness.status", {})).harnesses[0]?.id, "claude-code");
  const refused = settings.answer("harness.default", { id: "nope", step: "plan" });
  assert.ok(refused !== undefined && !refused.ok);
});
