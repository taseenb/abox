/**
 * The rig of the e2e family SCHED (e2e-sched-*): o/r with max_parallel_runs 2 on a box of 2 slots. Slot k is the worktree
 * `o__r@k` of the clone `o__r` (slot 0 too).
 */
import assert from "node:assert/strict";
import type { ChildProcess } from "node:child_process";
import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import {
  type FakeLeadTurn,
  type FakeServer,
  type Harness,
  VERDICT,
  addIssue,
  cleanup,
  commentsOn,
  connect,
  currentState,
  harness,
  leadSessionCount,
  ledgerEvents,
  mention,
  readJson,
  spawnAgentd,
  startFakeServer,
  stopAll,
  triageSessionCount,
  waitFor,
  writeJson,
  shownOn,
} from "./e2e-harness.js";

export const GIB_KB = 1024 * 1024;
export const SLOTS = 2;

export interface Sched {
  h: Harness;
  server: FakeServer;
  cap: number;
  procs: ChildProcess[];
}

export interface SchedOptions {
  /** Each issue's areas in its triage verdict; null: a verdict that names none. */
  areas?: Record<number, string[] | null>;
  cap?: number;
  test?: string[];
  leadPolls?: number;
  leadTurns?: FakeLeadTurn[];
}

export async function sched(t: { after: (fn: () => void | Promise<void>) => void }, options: SchedOptions = {}): Promise<Sched> {
  const h = harness(options.test ? { test: options.test } : {});
  const areas = options.areas ?? {};
  const server = await startFakeServer(
    { providerID: "deepseek", id: "deepseek-flash" },
    {
      leadPolls: options.leadPolls ?? 2,
      ...(options.leadTurns ? { leadTurns: options.leadTurns } : {}),
      verdictFor: (title) => {
        const named = areas[Number(/#(\d+)$/.exec(title)?.[1])];
        return named ? JSON.stringify({ ...JSON.parse(VERDICT), areas: named }) : undefined;
      },
    },
  );
  const procs: ChildProcess[] = [];
  t.after(() => stopAll(procs));
  cleanup(t, h, server);
  connect(h, server);
  const cap = options.cap ?? 2;
  const config = readJson<Record<string, any>>(join(h.dir, "config.json"), {});
  config.repos[0].max_parallel_runs = cap;
  writeJson(join(h.dir, "config.json"), config);
  addIssue(h, 2, "Add a second feature");
  addIssue(h, 3, "Add a third feature");
  writeJson(join(h.dir, "capacity.json"), { slots: SLOTS, computed: SLOTS, limited_by: "cpu", override: 0 });
  writeFileSync(join(h.dir, "meminfo"), `MemTotal: ${32 * GIB_KB} kB\nMemAvailable: ${8 * GIB_KB} kB\n`);
  h.env.ABOX_AGENTD_HEADROOM_DISK_GIB = "0";
  return { h, server, cap, procs };
}

export function runs(h: Harness): Array<Record<string, any>> {
  return (currentState(h).runs ?? []) as Array<Record<string, any>>;
}

/** A run's issue number: its thread's (GitHub's owner/name#N). */
export const numberOf = (run: Record<string, any> | undefined): number | undefined =>
  typeof run?.thread === "string" ? Number(/#(\d+)$/.exec(run.thread)?.[1]) : undefined;
export const runOf = (h: Harness, issue: number) => runs(h).find((run) => numberOf(run) === issue);

export function slotInvariant(s: Sched): void {
  const all = runs(s.h);
  const holding = all.filter((run) => run.phase !== "waiting");
  assert.ok(holding.length <= SLOTS, `${holding.length} runs hold a slot of ${SLOTS}`);
  assert.ok(holding.filter((run) => run.repo === "o/r").length <= s.cap, `o/r is over its cap of ${s.cap}`);
  const slots = holding.map((run) => `${run.repo}@${run.slot ?? 0}`);
  assert.equal(new Set(slots).size, slots.length, `two runs in one slot: ${slots.join(", ")}`);
  for (const run of all) if (run.phase === "waiting") assert.equal(run.slot, undefined, `waiting run ${run.thread} holds a slot`);
}

export async function until(s: Sched, predicate: () => boolean, timeoutMs = 30_000): Promise<void> {
  await waitFor(() => {
    slotInvariant(s);
    return predicate();
  }, timeoutMs);
}

export function daemon(s: Sched): ChildProcess {
  const child = spawnAgentd([], { env: s.h.env, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout?.resume();
  child.stderr?.resume();
  s.procs.push(child);
  return child;
}

export const events = (h: Harness, issue: number, stage: string) =>
  ledgerEvents(h).filter((event) => event.thread === `o/r#${issue}` && event.stage === stage);
export const finished = (h: Harness, issue: number) => (): boolean => events(h, issue, "run_finished").length > 0;
export const over = (h: Harness, issue: number, stage = "run_finished") => (): boolean => events(h, issue, stage).length > 0 && !runOf(h, issue);
export const boxStatus = (h: Harness): Record<string, any> => readJson<Record<string, any>>(join(h.state, "status.json"), {});
export const leadIn = (s: Sched, tree: string) =>
  [...s.server.sessions.values()].find((session) => session.agent === "lead" && String(session.directory).endsWith(`/${tree}`));
export const prs = (h: Harness) => readJson<Array<Record<string, any>>>(join(h.dir, "prs.json"), []);

export async function idle(s: Sched): Promise<void> {
  await until(s, () => runs(s.h).length === 0 && boxStatus(s.h).state === "idle" && (boxStatus(s.h).runs ?? []).length === 0);
}

export async function firstBuilds(s: Sched, file = "feature.txt"): Promise<void> {
  mention(s.h, 1, "/abox");
  daemon(s);
  await until(s, () => runOf(s.h, 1)?.phase === "building" && existsSync(join(s.h.workspace, file)));
  mention(s.h, 2, "/abox");
}

/** o/r's test command: each slot's validation waits for `release-<slot>` (`held-<slot>` says it started). */
export const HELD =
  'touch "$FAKE_GH_DIR/held-$ABOX_SLOT"; while [ ! -f "$FAKE_GH_DIR/release-$ABOX_SLOT" ]; do sleep 0.05; done; ' +
  'test -f feature.txt && echo "$ABOX_SLOT" > "$FAKE_GH_DIR/tested-slot-$ABOX_SLOT"';
export const release = (s: Sched, slot: number): void => writeFileSync(join(s.h.dir, `release-${slot}`), "");

/**
 * `afterFirst`: #2 started when #1 ended, else on a discovery tick that found no reason left to wait. `meanwhile` runs
 * once #2 is seen waiting (the test lifts what it waits on there).
 */
export async function waitedThenBuilt(s: Sched, reason: RegExp, afterFirst = true, meanwhile?: () => Promise<void>): Promise<void> {
  // the phase is saved a moment before the ledger's build_waiting line: wait for both
  await until(s, () => runOf(s.h, 2)?.phase === "waiting" && events(s.h, 2, "build_waiting").length > 0);
  const [wait] = events(s.h, 2, "scheduled");
  assert.equal(wait?.decision, "wait");
  assert.match(wait?.reason ?? "", reason);
  assert.equal(events(s.h, 2, "build_waiting").length, 1);
  assert.ok(!existsSync(`${s.h.clone}@1`));
  await until(s, () => (boxStatus(s.h).runs ?? []).some((run: Record<string, any>) => run.thread === "o/r#2" && run.waiting));
  const listed = (boxStatus(s.h).runs as Array<Record<string, any>>).find((run) => run.thread === "o/r#2");
  assert.equal(listed?.slot, null);
  assert.match(listed?.waiting?.reason ?? "", reason);
  await meanwhile?.();

  await until(s, finished(s.h, 2));
  await idle(s);
  assert.deepEqual(
    events(s.h, 2, "scheduled").map((event) => event.decision),
    ["wait", "run"],
  );
  assert.equal(triageSessionCount(s.server), 2);
  assert.equal(leadSessionCount(s.server), 2);
  assert.doesNotMatch(shownOn(s.h, 2), /🤖 \*\*abox\*\*/, "no status comment");
  assert.doesNotMatch(shownOn(s.h, 2), /Waiting: /, "the wait posts no note");
  // the Waiting notice names the run: its delivery reply is posted all the same
  assert.match(commentsOn(s.h, 2), /Draft PR \[#102\]\(https:\/\/github\.com\/o\/r\/pull\/102\)/);
  assert.deepEqual(
    prs(s.h).map((pr) => pr.number),
    [101, 102],
  );
  const ended = ledgerEvents(s.h).findIndex((event) => event.thread === "o/r#1" && event.stage === "run_finished");
  const built = ledgerEvents(s.h).findIndex((event) => event.thread === "o/r#2" && event.stage === "build_started");
  assert.ok(ended >= 0 && built >= 0 && (built > ended) === afterFirst, `#1 ended at ${ended}, #2 built at ${built}`);
}

