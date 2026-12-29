/**
 * e2e family approve: the box's `go`, as `abox`'s `task.go` op sends it on agentd's control socket. A
 * plan waiting for approval is approved from the CLI with a budget: phase 1 starts on the draft's branch with the
 * budget set and the approval recorded as the admin's; a `go` on a task that waits for nothing to approve is refused.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import type { ChildProcess } from "node:child_process";
import { existsSync } from "node:fs";
import { request as httpRequest } from "node:http";
import { join } from "node:path";

import { NOTHING_WAITS } from "../src/daemon/approve.js";
import { type Harness, cleanup, connect, currentState, currentStatus, goldens, harness, labelsOf, ledgerEvents, mention, readJson, runUntil, spawnAgentd, startFakeServer, stopAll, waitFor } from "./e2e-harness.js";

goldens();

const DIR = "plans/1-add-a-feature";
const TASK = { source: "github", thread: "o/r#1" };

/** A request on the control socket, as the `task.*` ops send it; its answer, which waits for the loop. */
async function control(h: Harness, verb: "go", extra: Record<string, unknown> = {}): Promise<Record<string, any>> {
  const socketPath = join(h.dir, "ctl.sock");
  await waitFor(() => existsSync(socketPath), 20_000);
  return new Promise((resolve, reject) => {
    const req = httpRequest({ socketPath, path: "/control", method: "POST", headers: { "content-type": "application/json" } }, (res) => {
      let data = "";
      res.setEncoding("utf8");
      res.on("data", (chunk: string) => (data += chunk));
      res.on("end", () => resolve({ status: res.statusCode, ...(JSON.parse(data) as Record<string, any>) }));
    });
    req.on("error", reject);
    req.end(JSON.stringify({ verb, task: TASK, via: "cli", ...extra }));
  });
}

test("AP1: the box's go approves a plan waiting for approval: phase 1 on the draft's branch, the budget set; elsewhere refused", async (t) => {
  const h = harness();
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, {
    leadTurns: [
      { file: `${DIR}/README.md`, content: "# Plan\n\nBudget: $5\n", files: { [`${DIR}/phase-1-feature.md`]: "# The feature\n\n- [ ] write it\n" } },
      { file: "feature.txt", content: "the feature\n", files: { [`${DIR}/phase-1-feature.md`]: "# The feature\n\n- [x] write it\n" } },
    ],
  });
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  cleanup(t, h, server);
  connect(h, server);
  const task = (): Record<string, any> => (currentState(h).threads as Record<string, Record<string, any>>)["github:o/r#1"] ?? {};
  mention(h, 1, "/abox plan");
  await runUntil(h, () => task().state === "waiting" && task().plan?.stage === "approval" && currentState(h).active === null, 60);
  const head = String(readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), [])[0]?.headRefName ?? "");
  assert.ok(head !== "", "the draft's branch");

  const child = spawnAgentd([], { env: h.env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout?.resume();
  child.stderr?.resume();
  procs.push(child);
  const answer = await control(h, "go", { options: { budget: 4 } });
  assert.deepEqual([answer.answer, answer.why], ["accepted", "abox approved the plan and started phase 1."]);
  await waitFor(() => ledgerEvents(h).some((event) => event.stage === "correction_started" && event.plan_phase === 1), 30_000);
  const started = ledgerEvents(h).find((event) => event.stage === "correction_started" && event.plan_phase === 1)!;
  assert.equal(started.branch, head);
  assert.equal(task().plan.stage, "phases");
  assert.equal(task().plan.approved.by, "admin");
  assert.equal(task().plan.approved.budget, 4);
  assert.deepEqual(task().budget, { limit_usd: 4, spent_usd: 0 });
  // the task works (or is in review) now: nothing waits for approval or answers
  const again = await control(h, "go");
  assert.deepEqual([again.answer, again.why], ["refused", NOTHING_WAITS]);
  const lines = ledgerEvents(h).filter((event) => event.stage === "control" && event.verb === "go" && event.via === "cli");
  assert.deepEqual(lines.map((event) => event.answer), ["accepted", "refused"]);
  // the plan's one phase ticked: the task ends in review, nothing running
  await waitFor(() => labelsOf(h, 1).has("agent:review") && currentState(h).active === null && (currentStatus(h).runs ?? []).length === 0, 30_000);
});
