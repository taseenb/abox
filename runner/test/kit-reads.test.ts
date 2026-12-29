// The page kit's types (web/kit/abox.d.ts) cover the core operations the official pages declare: each `web.ops` entry
// of an extension or example that is not its own (`ID.*`) is a key of AboxReads, AboxPlannedWrites or
// AboxSubscriptionWrites, so the kit types its answer. AboxReads holds reads only (a page asks them by POST: not
// streamed, not a callback, not the UI's own), AboxPlannedWrites the two-step writes a harness's page may ask, and
// AboxSubscriptionWrites the write it asks for its own subscription provider. Any other read resolves through `op<T>`.
import assert from "node:assert/strict";
import { readdirSync, readFileSync, existsSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { OPS } from "../src/web/ops.js";

const REPO = join(import.meta.dirname, "..", "..");
const KIT = readFileSync(join(REPO, "web", "kit", "abox.d.ts"), "utf8");

/** The quoted keys of `interface NAME { ... }` in the kit's types. */
function keysOf(name: string): string[] {
  const block = new RegExp(`^interface ${name} \\{\\n([\\s\\S]*?)^\\}`, "m").exec(KIT);
  assert.ok(block?.[1], `web/kit/abox.d.ts has no interface ${name}`);
  return [...block[1].matchAll(/^\s+"([^"]+)":/gm)].map((m) => m[1] ?? "");
}

/** Each official manifest's id and the core operations its page declares. */
function declared(): Array<{ id: string; ops: string[] }> {
  const out: Array<{ id: string; ops: string[] }> = [];
  for (const top of ["extensions", "examples"]) {
    for (const dir of readdirSync(join(REPO, top))) {
      const path = join(REPO, top, dir, "extension.json");
      if (!existsSync(path)) continue;
      const m = JSON.parse(readFileSync(path, "utf8")) as { id: string; web?: { ops?: string[] } };
      const ops = (m.web?.ops ?? []).filter((op) => !op.startsWith(`${m.id}.`));
      out.push({ id: m.id, ops });
    }
  }
  return out;
}

const READS = keysOf("AboxReads");
const PLANNED = keysOf("AboxPlannedWrites");
const SUBSCRIPTION = keysOf("AboxSubscriptionWrites");

test("each core operation an official page declares is typed by the kit", () => {
  const all = declared();
  assert.ok(all.some((m) => m.ops.length > 0), "no official page declares a core operation");
  for (const { id, ops } of all) {
    for (const op of ops) {
      assert.ok(READS.includes(op) || PLANNED.includes(op) || SUBSCRIPTION.includes(op), `${id} declares ${op}: add it to AboxReads, AboxPlannedWrites or AboxSubscriptionWrites`);
    }
  }
});

test("AboxReads holds reads a page may ask; AboxPlannedWrites a harness's two-step writes", () => {
  assert.ok(READS.length > 0 && PLANNED.length > 0);
  for (const op of READS) {
    const spec = OPS[op];
    assert.ok(spec, `AboxReads names ${op}, which is no operation`);
    assert.equal(spec.write, false, `${op} is a write`);
    assert.ok(!spec.no_page && !spec.stream && !spec.callback, `${op} is not a page's to ask by POST`);
  }
  for (const op of PLANNED) {
    const spec = OPS[op];
    assert.ok(spec, `AboxPlannedWrites names ${op}, which is no operation`);
    assert.ok(spec.write && spec.plan && spec.harness, `${op} is not a harness's two-step write`);
  }
  assert.ok(SUBSCRIPTION.length > 0);
  for (const op of SUBSCRIPTION) {
    assert.ok(OPS[op]?.write === true && OPS[op]?.subscription === true, `${op} is not a write a harness's page asks for its own provider`);
  }
});
