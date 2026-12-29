/** e2e family PAR: runs in several repositories at once. The rig: `e2e-par-rig.ts`. */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { currentState, goldens, ledgerEvents, mention, waitFor, shownOn } from "./e2e-harness.js";
import {
  HELD_TEST,
  par,
  running,
  tick,
  ticksUntil,
  daemon,
  leadOf,
  fake,
  boxStatus,
  prsOf,
  finished,
} from "./e2e-par-rig.js";

goldens({ byRepository: true });

test("PAR8: one slot keeps one job at a time, and the queue says why", async (t) => {
  const p = await par(t, null);
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });
  assert.deepEqual(await tick(p), ["o/r#1"]);
  assert.ok(currentState(p.h).mentions.pending.some((entry: { thread: string }) => entry.thread.endsWith("#2")), "queued");
  assert.doesNotMatch(shownOn(p.h, 2), /Queued: /, "the queue posts no note");
  const seen = await ticksUntil(p, () => finished(p.h, "o/r", 1)() && finished(p.h, "o/s", 2)());
  assert.ok(seen.every((runs) => runs.length <= 1));
  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.equal(prsOf(p.h, "prs-o_s.json"), 1);
});
test("PAR6: agentd killed with two runs in flight, one in its step: the next start resumes both and delivers each once", async (t) => {
  const p = await par(t, 2, { leadPolls: 12, test: [HELD_TEST] });
  mention(p.h, 1, "/abox");
  const first = daemon(p);
  await waitFor(() => existsSync(fake(p, "held")), 30_000);
  mention(p.h, 2, "/abox", { repo: "o/s" });
  // kill only after `build_started`: an earlier kill is the build's own recovery (`build_resumed`), not this one
  const sessionOf = (repo: string): unknown => (currentState(p.h).runs ?? []).find((run: Record<string, any>) => run.repo === repo)?.session_id;
  const started = (): boolean => ledgerEvents(p.h).some((event) => event.repo === "o/s" && event.stage === "build_started");
  await waitFor(() => leadOf(p, "o/s") !== undefined && sessionOf("o/s") === leadOf(p, "o/s")?.id && started(), 30_000);

  first.kill("SIGKILL");
  await new Promise((resolve) => first.once("exit", resolve));
  assert.deepEqual(running(p.h).sort(), ["o/r#1", "o/s#2"], "both runs are in the state the next start reads");
  writeFileSync(fake(p, "release"), "");
  rmSync(fake(p, "held"));
  await ticksUntil(p, () => finished(p.h, "o/r", 1)() && finished(p.h, "o/s", 2)());
  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.equal(prsOf(p.h, "prs-o_s.json"), 1);
  assert.deepEqual(running(p.h), []);
});
test("PAR7: paused with two runs in flight, neither is polled; resumed, both go on", async (t) => {
  const p = await par(t, 2, { leadPolls: 6 });
  mention(p.h, 1, "/abox");
  mention(p.h, 2, "/abox", { repo: "o/s" });
  await tick(p);
  await tick(p);
  assert.deepEqual(running(p.h).sort(), ["o/r#1", "o/s#2"]);
  const polls = (): Array<number | undefined> => ["o/r", "o/s"].map((repo) => leadOf(p, repo)?.turn?.polls);
  const before = polls();
  assert.ok(before.every((n) => typeof n === "number"), JSON.stringify(before));

  writeFileSync(join(p.h.dir, "STANDBY"), "");
  for (let i = 0; i < 3; i += 1) await tick(p);
  assert.deepEqual(polls(), before, "a paused box polled a run");
  assert.equal(boxStatus(p.h).state, "paused");
  assert.deepEqual(boxStatus(p.h).runs.map((run: Record<string, any>) => run?.thread).sort(), ["o/r#1", "o/s#2"]);

  rmSync(join(p.h.dir, "STANDBY"));
  await ticksUntil(p, () => finished(p.h, "o/r", 1)() && finished(p.h, "o/s", 2)());
  assert.equal(prsOf(p.h, "prs.json"), 1);
  assert.equal(prsOf(p.h, "prs-o_s.json"), 1);
});
