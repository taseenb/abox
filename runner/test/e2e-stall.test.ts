/**
 * The stalled run end to end: agentd over the fake OpenCode server, `limits.stall_min` 0.02 (about a second),
 * the lead's build turn silent (busy, nothing moves). Nudged then delivered; nudged, silent again, then blocked; the
 * nudge off, blocked at once. No test waits a minute.
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

import { STALL_NUDGE } from "../src/harness/neutral.js";
import { goldens, startFakeServer, harness, mention, currentState, ledgerEvents, cleanup, connect, runUntil, readJson, setLimits, type FakeServer, type Harness } from "./e2e-harness.js";

goldens();

const WINDOW_S = 1.5;
const stalled = (h: Harness): string[] => ledgerEvents(h).filter((event) => event.stage === "stalled").map((event) => String(event.action));
const prs = (h: Harness): unknown[] => readJson<unknown[]>(join(h.dir, "prs.json"), []);
const comments = (h: Harness): string => (existsSync(join(h.dir, "comments.txt")) ? readFileSync(join(h.dir, "comments.txt"), "utf8") : "");

/** A run whose build turn is silent, polled until it builds, then left past the window. */
async function silentBuild(
  t: { after: (fn: () => void | Promise<void>) => void },
  limits: Record<string, number | boolean>,
  fake: Parameters<typeof startFakeServer>[1] = {},
): Promise<{ h: Harness; server: FakeServer }> {
  const h = harness();
  setLimits(h, { stall_min: 0.02, ...limits });
  const server = await startFakeServer({ providerID: "deepseek", id: "deepseek-flash" }, { leadTurns: [{ file: "feature.txt", silent: true }], ...fake });
  cleanup(t, h, server);
  connect(h, server);
  mention(h, 1, "/abox");
  await runUntil(h, () => currentState(h).active?.phase === "building", 8);
  execFileSync("sleep", [String(WINDOW_S)]);
  return { h, server };
}

test("STALL1: a silent build turn is interrupted and nudged once; the nudged turn works and the run is delivered", async (t) => {
  const { h, server } = await silentBuild(t, {});
  await runUntil(h, () => currentState(h).active === null && prs(h).length > 0, 14);
  assert.deepEqual(stalled(h), ["interrupted", "nudged"]);
  assert.equal(server.synthetics.length, 1, "one nudge");
  assert.equal(server.synthetics[0]?.text, STALL_NUDGE);
  assert.equal(server.synthetics[0]?.resume, true, "through the wake path");
  assert.equal(prs(h).length, 1, "delivered");
  assert.doesNotMatch(comments(h), /stalled/);
});

test("STALL2: nudged and silent again: the second window blocks the run with its comment", async (t) => {
  const { h, server } = await silentBuild(t, {}, { silentWake: true });
  await runUntil(h, () => stalled(h).includes("nudged"), 6);
  execFileSync("sleep", [String(WINDOW_S)]);
  await runUntil(h, () => currentState(h).active === null, 6);
  assert.deepEqual(stalled(h), ["interrupted", "nudged", "blocked"]);
  assert.equal(server.synthetics.length, 1, "nudged once");
  assert.match(comments(h), /the run stalled: no agent activity in its building turn since .*limits\.stall_min is 0\.02 min; the agent was nudged once and stayed silent/);
  assert.equal(prs(h).length, 0);
});

test("STALL3: limits.stall_nudge false blocks a silent turn at its first window, with no nudge", async (t) => {
  const { h, server } = await silentBuild(t, { stall_nudge: false });
  await runUntil(h, () => currentState(h).active === null, 6);
  assert.deepEqual(stalled(h), ["blocked"]);
  assert.equal(server.synthetics.length, 0);
  assert.match(comments(h), /the run stalled: .*limits\.stall_nudge is false/);
  assert.equal(prs(h).length, 0);
});
