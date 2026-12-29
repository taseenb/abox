/** The extensions' notices (notices.ts): each installed extension's, from the extensions' summary, by no name. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { costNotices } from "../src/notices.js";

test("costNotices: every extension's notice in the summary, in its order; none without one", (t) => {
  t.mock.timers.enable({ apis: ["Date"], now: 1_000_000 });
  const dir = mkdtempSync(join(tmpdir(), "abox-notices-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "extensions.json");
  const summary = (extensions: Record<string, unknown>): string => JSON.stringify({ extensions });
  writeFileSync(file, summary({ outside: { version: "1.0.0", options: {}, notice: "Outside's costs are its own." }, plain: { version: "1.0.0", options: {} } }));
  assert.deepEqual(costNotices(file), ["Outside's costs are its own."], "an outside extension's notice is said");
  // Cost lines are rendered several times a tick: the file is not re-read within a few seconds.
  writeFileSync(file, summary({}));
  assert.deepEqual(costNotices(file), ["Outside's costs are its own."], "a second call right after comes from the cache");
  t.mock.timers.tick(5_000);
  assert.deepEqual(costNotices(file), [], "no extension, no notice");
  const none = (content: string, why: string): void => {
    writeFileSync(file, content);
    t.mock.timers.tick(5_000);
    assert.deepEqual(costNotices(file), [], why);
  };
  none(JSON.stringify({ extensions: { x: { version: "1.0.0", options: {}, notice: 3 } } }), "a notice that is not a string");
  none(JSON.stringify({ extensions: { x: { version: "1.0.0", options: {}, notice: "" } } }), "an empty notice");
  none(JSON.stringify({ extensions: [] }), "extensions not an object");
  none("not json", "not JSON");
  none("null", "null");
  assert.deepEqual(costNotices(join(dir, "missing.json")), [], "a missing file");
});
