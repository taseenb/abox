// agent-harness@1's fake's work hook (contracts/agent-harness@1/work.ts): a prompted session writes the test's files in
// its folder and answers the test's text; without a hook the fake does no work and answers "done".
import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { type TestContext, test } from "node:test";

import { fakeAgentHarness } from "../../contracts/agent-harness@1/fake.ts";
import type { Message } from "../../contracts/agent-harness@1/types.ts";
import type { WorkHook } from "../../contracts/agent-harness@1/work.ts";

function folder(t: TestContext): string {
  const dir = mkdtempSync(join(tmpdir(), "harness-work-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

/** A session of `role` in `dir`, prompted with `text` and read until idle: its last assistant message's text. */
async function promptOnce(hook: WorkHook | undefined, dir: string, role: "triage" | "lead", text: string): Promise<string> {
  const harness = fakeAgentHarness({ busyPolls: 0, ...(hook ? { work: hook } : {}) });
  const s = await harness.create({ role, directory: dir, title: "t", model: "fake/model" });
  await harness.prompt({ id: s.id, text, first: true });
  assert.equal((await harness.session({ id: s.id })).state, "idle");
  const { messages } = await harness.messages({ id: s.id, context: true });
  return messages.filter((m: Message) => m.kind === "assistant").at(-1)?.text ?? "";
}

test("without a work hook a prompted session writes nothing and answers done", async (t) => {
  const dir = folder(t);
  assert.equal(await promptOnce(undefined, dir, "lead", "Create feature.txt."), "done");
  assert.deepEqual(readdirSync(dir), []);
});

test("the work hook writes its files in the session's folder and gives its answer, per role and prompt", async (t) => {
  const dir = folder(t);
  const seen: string[] = [];
  const hook: WorkHook = (session, text) => {
    seen.push(`${session.role}: ${text}`);
    return session.role === "triage" ? { text: '{"actionable":true}' } : { files: { "src/feature.txt": "implemented\n" }, text: "Wrote it." };
  };
  assert.equal(await promptOnce(hook, dir, "triage", "Is it actionable?"), '{"actionable":true}');
  assert.equal(existsSync(join(dir, "src")), false, "the triage wrote nothing");
  assert.equal(await promptOnce(hook, dir, "lead", "Create src/feature.txt."), "Wrote it.");
  assert.equal(readFileSync(join(dir, "src", "feature.txt"), "utf8"), "implemented\n");
  assert.deepEqual(seen, ["triage: Is it actionable?", "lead: Create src/feature.txt."]);
});

test("a work hook's file outside the session's folder is the test's mistake, refused", async (t) => {
  const dir = folder(t);
  for (const path of ["../escape.txt", "/etc/escape.txt", "."]) {
    await assert.rejects(promptOnce(() => ({ files: { [path]: "x" } }), join(dir, "work"), "lead", "go"), /is not inside the session's folder/);
  }
  assert.deepEqual(readdirSync(dir), []);
});
