import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { NO_RUN_STAGES, RECONCILE_RUN_ID } from "../src/ledger.js";

// agentd's run id for a change that ended between runs, and the stages that are no stage of a run, shared with the Go
// reader (box.ReconcileRunID, box's noRunStages) by cli/testdata/ledger-ids.json: `abox history` and `abox retry` skip
// those lines, as the web does.
const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const ids = JSON.parse(readFileSync(join(root, "cli", "testdata", "ledger-ids.json"), "utf8")) as Record<string, unknown>;

test("the ledger's reconcile run id and its stages that are no run are the shared ones", () => {
  assert.deepEqual(ids, { reconcile: RECONCILE_RUN_ID, no_run_stages: [...NO_RUN_STAGES] });
});
