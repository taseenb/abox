/**
 * One delivery: a task gives the same deliveries flat and nested. The same one-repository task runs once as a plain
 * repository (a flat unit of one) and once as a project of that one member (nested), through `finishDelivery`: the same
 * delivered change (title, body, branch, files, draft state) and the same thread record `changes[]`; only what the
 * layout says differs (the record's `members`, the ledger's `project`/`repos`/`changes`, the reply's list).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";

import { resolveRoleModels, type AgentdConfig } from "../src/config.js";
import { workspaceOfRun } from "../src/daemon/context.js";
import { cancelRun } from "../src/daemon/cancel.js";
import { finishDelivery } from "../src/daemon/deliver.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { prepareRun } from "../src/daemon/project-run.js";
import { recordOf } from "../src/daemon/threads.js";
import type { ActiveRun } from "../src/state.js";
import { unitLedgerKeys, unitOfRun } from "../src/units.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { sourcesOf, testExternal } from "./fake-ports.js";
import { BRANCH, git, projectRig, type ProjectRig } from "./project-delivery-rig.js";

const INFO = sessionAt("ses_1", { created: 1, updated: 2, busy: 1 });
const SOLO = { name: "solo", repos: ["o/r"], max_parallel_runs: 1, timeout_min: 30 };

interface Delivered {
  run: ActiveRun;
  d: Deps;
  ledger: Array<Record<string, unknown>>;
  replies: string[];
  p: ProjectRig;
  events: ReturnType<typeof fakeEvents>;
}

/** The task on `o/r` delivered by `finishDelivery`, its unit flat (no project) or nested (project `solo`, `o/r` alone). */
async function deliver(t: Parameters<typeof projectRig>[0], nested: boolean, project = SOLO): Promise<Delivered> {
  const p = await projectRig(t);
  const ledger: Array<Record<string, unknown>> = [];
  const events = fakeEvents();
  const config = {
    repos: p.repos,
    projects: nested ? [project] : [],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0 },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const d = makeDeps(
    testExternal({
      config,
      paths: { stateDir: join(p.dir, "state"), statusPath: join(p.dir, "status.json"), workspaceRoot: p.root, reposRoot: p.reposRoot },
      sources: sourcesOf(events, fakeEvents({ name: "outside" })),
      host: p.host,
      git: p.git,
      workspace: p.client,
      runtime: {
        interrupt: async () => ({ interrupted: true }),
        cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
        messages: async () => ({ messages: [], next: null }),
      },
      ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => "20261206T120000000Z-run9" },
      trailWriter: { pump: async () => {}, errors: 0, dir: join(p.dir, "trails"), writeDiff: () => false },
      server: { url: "http://x", version: "1", pid: 1 },
      models: resolveRoleModels({ model: "p/m", roles: {} }),
      modelProblem: null,
      modelKeys: [],
      isPaused: () => false,
      log: () => {},
      now: () => Date.parse("2026-12-06T12:00:00Z"),
      tuning: makeTuning({ tickMs: 10 }),
    }),
  );
  const run = {
    run_id: "20261206T120000000Z-run1",
    source: "fake",
    thread: "o/r#1",
    repo: "o/r",
    ...(nested ? { project: project.name } : {}),
    number: 1,
    title: "A feature",
    phase: "building",
    session_id: "ses_1",
    branch: BRANCH,
    base: "main",
    change: null,
    started_at: "2026-12-06T11:00:00.000Z",
    timeout_at: "2026-12-06T13:00:00.000Z",
    last_idle_ms: 0,
    baseline_idle: 0,
    last_busy_ms: null,
    triage_rounds: 1,
    correction: false,
    verdict: null,
    resume_sent: false,
    wake_at: null,
    prompt_queued: true,
    slot: 0,
  } as ActiveRun;
  d.store.save(run);
  // the one prepare puts the unit's one member at the slot's tree (flat) or in its folder (nested); the agent's work there
  await prepareRun(d, run);
  const [member] = unitOfRun(d.config, run).members;
  writeFileSync(join(workspaceOfRun(d, run), member!.folder, "feature.txt"), "done\n");
  await finishDelivery(d, run, INFO, "did it");
  // the delivery's replies (no comment opens with a header line)
  return { run, d, ledger, replies: events.replies.map((reply) => reply.text).filter((text) => !text.startsWith("🤖 **abox** · ")), p, events };
}

/** What the host and the origin hold of the delivered change. */
function changeOf(x: Delivered): Record<string, unknown> {
  const [draft, ...more] = x.p.host.calls.filter((call) => call.op === "draft").map((call) => call.arg as Record<string, unknown>);
  assert.equal(more.length, 0, "one draft");
  const origin = x.p.origins["o/r"]!;
  return {
    ...draft,
    files: git(x.p.dir, "--git-dir", origin, "ls-tree", "-r", "--name-only", BRANCH).split("\n"),
    subject: git(x.p.dir, "--git-dir", origin, "log", "-1", "--format=%s", BRANCH),
  };
}

const line = (x: Delivered, stage: string): Record<string, unknown> => x.ledger.find((event) => event.stage === stage) ?? {};

test("a task gives the same deliveries flat and nested: the change and the thread's changes; only the layout's fields differ", async (t) => {
  const flat = await deliver(t, false);
  const nested = await deliver(t, true);

  // the delivered change: title, body, branch, base, files, subject; a draft on both
  assert.deepEqual(changeOf(nested), changeOf(flat));
  assert.equal(changeOf(flat).head, BRANCH);
  assert.deepEqual(changeOf(flat).files, ["README.md", "feature.txt"]);
  for (const x of [flat, nested]) {
    const { changes } = await x.p.host.changes({ slug: "o/r" });
    assert.deepEqual(changes.map((change) => [change.id, change.state, change.ready]), [["o/r#1", "open", false]]);
    assert.equal(x.d.store.get(x.run.run_id), null, "the run ended");
  }

  // the thread's record: the same changes[]; a nested unit's names its project
  assert.deepEqual(recordOf(nested.d, nested.run)?.changes, recordOf(flat.d, flat.run)?.changes);
  assert.deepEqual(recordOf(flat.d, flat.run)?.changes, [{ repo: "o/r", branch: BRANCH, change: "o/r#1" }]);
  assert.equal(recordOf(flat.d, flat.run)?.project, undefined);
  assert.equal(recordOf(nested.d, nested.run)?.project, "solo");

  // the run's delivery record: the same fields; a nested unit's names its members
  const { members, ...record } = nested.run.delivery ?? {};
  assert.deepEqual(record, flat.run.delivery);
  assert.equal(flat.run.delivery?.members, undefined);
  assert.deepEqual(
    members?.map((member) => [member.repo, member.change, member.change_url, member.paths]),
    [["o/r", "o/r#1", "https://example.invalid/o/r/changes/1", ["feature.txt"]]],
  );

  // the ledger: the same lines (a step's time aside); a nested unit's add `changes` (its run_started `project`, `repos`)
  const strip = ({ changes: _changes, ms: _ms, ...rest }: Record<string, unknown>): Record<string, unknown> => rest;
  assert.deepEqual(nested.ledger.map(strip), flat.ledger.map(strip));
  assert.equal(line(flat, "delivery").changes, undefined);
  assert.deepEqual(line(nested, "delivery").changes, [{ repo: "o/r", change: "o/r#1", url: "https://example.invalid/o/r/changes/1" }]);
  assert.deepEqual(line(nested, "run_finished").changes, [{ repo: "o/r", change: "o/r#1", url: "https://example.invalid/o/r/changes/1" }]);
  assert.deepEqual(unitLedgerKeys(flat.d.config, flat.run), {});
  assert.deepEqual(unitLedgerKeys(nested.d.config, nested.run), { project: "solo", repos: ["o/r"] });

  // the reply: one link (flat); the member's line (nested)
  assert.equal(flat.replies.length, 1);
  assert.equal(nested.replies.length, 1);
  assert.match(flat.replies[0]!, /https:\/\/example\.invalid\/o\/r\/changes\/1/);
  assert.equal(nested.replies[0], flat.replies[0], "one change: the same reply");
  assert.match(flat.replies[0]!, /^Draft \S+ \[#1\]\(https:\/\/example\.invalid\/o\/r\/changes\/1\) is ready for review\.\n/);
});

test("a correction that pushed the kept work, then blocked on its comment, is retried from its own push", async (t) => {
  for (const nested of [false, true]) {
    const { d, run, p, events } = await deliver(t, nested);
    const head = (): string => git(p.dir, "--git-dir", p.origins["o/r"]!, "rev-parse", BRANCH);
    const first = head();
    const [member] = unitOfRun(d.config, run).members;
    /** A correction of the draft, prepared; `file`: the agent's work. */
    const corrects = async (n: number, file?: string) => {
      const correction = { ...run, run_id: `20261206T120000000Z-run${n}`, phase: "correcting", correction: true, change: "o/r#1", trigger: { item: "", author: "", message: "" }, ...(nested ? { members: [{ repo: "o/r", folder: member!.folder }] } : {}) } as ActiveRun;
      for (const field of ["delivery", "ending"] as const) delete correction[field];
      d.store.save(correction);
      const [prepared] = await prepareRun(d, correction, { correction: true });
      if (file !== undefined) writeFileSync(join(workspaceOfRun(d, correction), member!.folder, file), "done\n");
      return { correction, commit: prepared?.commit };
    };
    const stopped = await corrects(2, "part1.txt");
    await cancelRun(d, stopped.correction, "stopped");
    assert.equal(recordOf(d, run)?.kept?.length, 1);

    const { correction, commit } = await corrects(3, "part2.txt");
    assert.equal(commit, first, "on the kept work");
    Object.assign(events, { reply: async () => { throw new Error("the comment failed"); } });
    await finishDelivery(d, correction, INFO, "did it");
    correction.timeout_at = "2026-12-06T11:59:00.000Z";
    await finishDelivery(d, correction, INFO, "did it");
    assert.equal(recordOf(d, run)?.state, "blocked", `nested ${nested}`);
    assert.notEqual(head(), first, "the code was pushed");
    assert.equal((await corrects(4)).commit, head(), "from abox's own push");
  }
});

/** A correction of `x`'s draft on o/r#1 in flight, not prepared yet; `folders`: a project's members. */
function correctionOf(x: Delivered, n: number, folders: Array<{ repo: string; folder: string }>): ActiveRun {
  const correction = {
    ...x.run, run_id: `20261206T120000000Z-run${n}`, phase: "correcting", correction: true, change: "o/r#1",
    trigger: { item: "", author: "", message: "" }, ...(folders.length > 0 ? { members: folders.map((member) => ({ ...member })) } : {}),
  } as ActiveRun;
  for (const field of ["delivery", "ending"] as const) delete correction[field];
  x.d.store.save(correction);
  return correction;
}

test("a project's run stopped after one member was pushed keeps nothing of that member: its retry goes on from the push", async (t) => {
  const shop = { ...SOLO, name: "shop", repos: ["o/r", "o/site"] };
  const x = await deliver(t, true, shop);
  const { d, p, run } = x;
  const members = [{ repo: "o/r", folder: "r" }, { repo: "o/site", folder: "site" }];
  const head = (): string => git(p.dir, "--git-dir", p.origins["o/r"]!, "rev-parse", BRANCH);
  const first = head();
  const correction = correctionOf(x, 2, members);
  await prepareRun(d, correction, { correction: true });
  for (const { folder } of members) writeFileSync(join(workspaceOfRun(d, correction), folder, "more.txt"), "more\n");
  // o/site refuses pushes: the delivery waits for its next pass, o/r pushed
  writeFileSync(join(p.origins["o/site"]!, "hooks", "pre-receive"), "#!/bin/sh\nexit 1\n", { mode: 0o755 });
  await finishDelivery(d, correction, INFO, "did it");
  assert.notEqual(head(), first, "o/r is pushed");
  assert.notEqual(d.store.get(correction.run_id), null, "the run still delivers");
  await cancelRun(d, d.store.get(correction.run_id)!, "stopped");
  assert.deepEqual(recordOf(d, run)?.kept?.map((entry) => entry.repo), ["o/site"]);

  const prepared = await prepareRun(d, correctionOf(x, 3, members), { correction: true });
  assert.equal(prepared.find((member) => member.repo === "o/r")?.commit, head(), "from abox's own push");
  assert.ok(existsSync(join(workspaceOfRun(d, correction), "site", "more.txt")), "the other member's kept work goes on");
});

test("restored kept work that the agents' clone lost is forgotten at the prepare; lost with no restore, or moved on, it still fails", async (t) => {
  for (const nested of [false, true]) {
    const x = await deliver(t, nested);
    const { d, p, run } = x;
    const [member] = unitOfRun(d.config, run).members;
    const folders = nested ? [{ repo: "o/r", folder: member!.folder }] : [];
    const head = git(p.dir, "--git-dir", p.origins["o/r"]!, "rev-parse", BRANCH);
    const main = git(p.dir, "--git-dir", p.origins["o/r"]!, "rev-parse", "main");
    const lose = (): void => {
      for (const name of readdirSync(p.root)) rmSync(join(p.root, name), { recursive: true, force: true });
    };
    for (const correction of [true, false]) {
      const next = (n: number): ActiveRun => ({ ...correctionOf(x, n, folders), correction });
      const stopped = next(2);
      await prepareRun(d, stopped, { correction });
      writeFileSync(join(workspaceOfRun(d, stopped), member!.folder, "part1.txt"), "done\n");
      await cancelRun(d, stopped, "stopped");
      const record = recordOf(d, run)!;
      assert.equal(record.kept?.length, 1);
      lose();
      await assert.rejects(prepareRun(d, next(3), { correction }), /to resume is missing/, "no restore: the work is lost, and it says so");
      assert.equal(record.kept?.length, 1);

      record.kept![0]!.restored = true;
      // the base branch moved on meanwhile: a build starts from it as it is now
      const moved = git(p.dir, "-c", "user.name=t", "-c", "user.email=t@t", "--git-dir", p.origins["o/r"]!, "commit-tree", "main^{tree}", "-p", "main", "-m", "moved on");
      git(p.dir, "--git-dir", p.origins["o/r"]!, "update-ref", "refs/heads/main", moved);
      const again = next(4);
      const [prepared] = await prepareRun(d, again, { correction });
      assert.deepEqual([prepared?.commit, record.kept], [correction ? head : moved, undefined], `nested ${nested}, correction ${correction}`);
      assert.equal(existsSync(join(workspaceOfRun(d, again), member!.folder, "part1.txt")), false);
    }
    // someone pushed to the branch: refused, restored or not
    recordOf(d, run)!.kept = [{ repo: "o/r", branch: BRANCH, base: main, restored: true }];
    await assert.rejects(prepareRun(d, correctionOf(x, 5, folders), { correction: true }), /has new commits in o\/r since the run stopped/);
  }
});
