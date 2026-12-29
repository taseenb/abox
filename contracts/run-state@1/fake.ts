// run-state@1's fake provider for consumers' fast tests, in memory, no dependencies: `node fake.ts SOCKET` (serves
// FIXTURE on a Unix socket, prints "listening SOCKET", stops on SIGTERM/SIGINT) or `import { fakeRunState }`
// in-process, where a test adds runs and moments as it goes. It answers as agentd does (ring.ts): the same ring, the
// same answers.
import { rmSync } from "node:fs";
import { createServer } from "node:http";

import { isMain, send } from "../lib/serve.ts";
import { answerOf, MomentRing, type NewMoment } from "./ring.ts";
import type { RunInFlight, Task } from "./types.ts";

export interface FakeRunStateSeed {
  epoch?: string;
  runs?: RunInFlight[];
  tasks?: Task[];
  moments?: NewMoment[];
}

/**
 * The fixture `node fake.ts` serves: a run building and one whose triage stalled, their tasks, a blocked one and a plan
 * waiting for approval, with their moments.
 */
export const FIXTURE: Required<FakeRunStateSeed> = {
  epoch: "2026-12-10T12:00:00.000Z",
  runs: [
    {
      run_id: "r-20261210-120100-a1b2",
      source: "tracker",
      thread: "acme/web#42",
      repo: "acme/web",
      phase: "building",
      started_at: "2026-12-10T12:01:00.000Z",
      last_activity_at: "2026-12-10T12:09:30.000Z",
    },
    {
      run_id: "r-20261210-120500-c3d4",
      source: "tracker",
      thread: "acme/api#7",
      repo: "acme/api",
      project: "shop",
      phase: "triaging",
      started_at: "2026-12-10T12:05:00.000Z",
      last_activity_at: "2026-12-10T12:05:40.000Z",
      stalled: { at: "2026-12-10T12:15:41.000Z", nudged_at: "2026-12-10T12:15:42.000Z" },
    },
  ],
  tasks: [
    { source: "tracker", thread: "acme/web#42", repo: "acme/web", state: "working", phase: "building", run_id: "r-20261210-120100-a1b2", since: "2026-12-10T12:01:00.000Z" },
    { source: "tracker", thread: "acme/api#7", repo: "acme/api", project: "shop", state: "working", phase: "triaging", run_id: "r-20261210-120500-c3d4", since: "2026-12-10T12:05:00.000Z" },
    { source: "tracker", thread: "acme/web#40", repo: "acme/web", state: "blocked", since: "2026-12-10T12:16:00.000Z" },
    {
      source: "tracker",
      thread: "acme/web#44",
      repo: "acme/web",
      state: "waiting",
      on: "approval",
      plan: { stage: "approval", phases: 3, done: 0, total: 9 },
      since: "2026-12-10T12:20:00.000Z",
    },
  ],
  moments: [
    { at: "2026-12-10T12:01:00.000Z", kind: "started", run_id: "r-20261210-120100-a1b2", source: "tracker", thread: "acme/web#42", repo: "acme/web", phase: "triaging" },
    { at: "2026-12-10T12:03:10.000Z", kind: "phase", run_id: "r-20261210-120100-a1b2", source: "tracker", thread: "acme/web#42", repo: "acme/web", phase: "building" },
    { at: "2026-12-10T12:05:00.000Z", kind: "started", run_id: "r-20261210-120500-c3d4", source: "tracker", thread: "acme/api#7", repo: "acme/api", phase: "triaging" },
    { at: "2026-12-10T12:15:41.000Z", kind: "stalled", run_id: "r-20261210-120500-c3d4", source: "tracker", thread: "acme/api#7", repo: "acme/api", action: "interrupted" },
    { at: "2026-12-10T12:15:42.000Z", kind: "stalled", run_id: "r-20261210-120500-c3d4", source: "tracker", thread: "acme/api#7", repo: "acme/api", action: "nudged" },
    { at: "2026-12-10T12:16:00.000Z", kind: "ended", run_id: "r-20261210-114000-e5f6", source: "tracker", thread: "acme/web#40", repo: "acme/web", outcome: "blocked", class: "tests" },
    { at: "2026-12-10T12:16:00.000Z", kind: "task", source: "tracker", thread: "acme/web#40", repo: "acme/web", state: "blocked", from: "working" },
  ],
};

/** A fake provider's state: its ring and its runs, which a test changes as it goes. */
export function fakeRunState(seed: FakeRunStateSeed = {}) {
  const ring = new MomentRing(seed.epoch ?? new Date().toISOString());
  for (const moment of seed.moments ?? []) ring.add(moment);
  const runs = new Map((seed.runs ?? []).map((run) => [run.run_id, run]));
  const tasks = new Map((seed.tasks ?? []).map((task) => [`${task.source}:${task.thread}`, task]));
  return {
    ring,
    runs: () => [...runs.values()],
    tasks: () => [...tasks.values()],
    setRun: (run: RunInFlight) => void runs.set(run.run_id, run),
    endRun: (runId: string) => void runs.delete(runId),
    setTask: (task: Task) => void tasks.set(`${task.source}:${task.thread}`, task),
    endTask: (source: string, thread: string) => void tasks.delete(`${source}:${thread}`),
    add: (moment: NewMoment) => ring.add(moment),
  };
}

export function serve(socket: string, seed: FakeRunStateSeed = FIXTURE) {
  const state = fakeRunState(seed);
  rmSync(socket, { force: true });
  const server = createServer((req, res) => {
    const answer = answerOf(req.method ?? "", req.url ?? "/", state);
    send(res, answer.status, answer.body);
    process.stderr.write(`${req.method} ${req.url} ${answer.status}\n`);
  });
  server.listen(socket, () => process.stdout.write(`listening ${socket}\n`));
  for (const signal of ["SIGTERM", "SIGINT"] as const) {
    process.on(signal, () => {
      server.closeAllConnections();
      server.close(() => process.exit(0));
    });
  }
  return { server, state };
}

/** Run as `node fake.ts SOCKET` (through a link too); imported, it only exports. */
if (isMain(import.meta.url)) {
  const socket = process.argv[2];
  if (!socket || process.argv.length > 3) {
    process.stderr.write("usage: node fake.ts SOCKET\n");
    process.exit(2);
  }
  serve(socket);
}
