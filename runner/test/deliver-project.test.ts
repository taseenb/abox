/**
 * A project run's delivery in agentd: `finishDelivery` takes a project build to every member, the record's `members`,
 * each member's change on the thread, the comment listing every PR, the ledger's `changes`; the project's timeout is
 * the delivery's deadline, past it the task blocks naming each member's state. A project correction: the recorded
 * member pushed, a first-time member's draft, an ended member's change blocking.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";

import { resolveRoleModels, type AgentdConfig } from "../src/config.js";
import { finishDelivery } from "../src/daemon/deliver.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { prepareRun } from "../src/daemon/project-run.js";
import { recordOf } from "../src/daemon/threads.js";
import type { ActiveRun } from "../src/state.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { sourcesOf, testExternal } from "./fake-ports.js";
import { BRANCH, projectRig, type ProjectRig } from "./project-delivery-rig.js";

/** A header line: no reply of the delivery opens with it. */
const STATUS = "🤖 **abox** · ";

const INFO = sessionAt("ses_1", { created: 1, updated: 2, busy: 1 });

interface Rig {
  clock: { now: number };
  d: Deps;
  events: ReturnType<typeof fakeEvents>;
  ledger: Array<Record<string, unknown>>;
}

function deps(r: ProjectRig): Rig {
  const ledger: Array<Record<string, unknown>> = [];
  const clock = { now: Date.parse("2026-12-06T12:00:00Z") };
  const events = fakeEvents();
  const config = {
    repos: r.repos,
    projects: [{ name: "shop", repos: r.repos.map((repo) => repo.slug), max_parallel_runs: 1, timeout_min: 30 }],
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0 },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const external = testExternal({
    config,
    paths: { stateDir: join(r.dir, "state"), statusPath: join(r.dir, "status.json"), workspaceRoot: r.root, reposRoot: r.reposRoot },
    sources: sourcesOf(events, fakeEvents({ name: "outside" })),
    host: r.host,
    git: r.git,
    workspace: r.client,
    runtime: {
      interrupt: async () => ({ interrupted: true }),
      cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
      messages: async () => ({ messages: [], next: null }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => "20261206T120000000Z-run9" },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(r.dir, "trails"), writeDiff: () => false },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels({ model: "p/m", roles: {} }),
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: () => {},
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { clock, d: makeDeps(external), events, ledger };
}

function claim(d: Deps, over: Partial<ActiveRun> = {}): ActiveRun {
  const run = {
    run_id: "20261206T120000000Z-run1",
    source: "fake",
    thread: "o/r#1",
    repo: "o/r",
    project: "shop",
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
    ...over,
  } as ActiveRun;
  d.store.save(run);
  return run;
}

const line = (r: Rig, stage: string): Record<string, unknown> | undefined => r.ledger.find((event) => event.stage === stage);

test("a project build: both members delivered, the comment lists both PRs, the records and the ledger's changes", async (t) => {
  const p = await projectRig(t);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  const r = deps(p);
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");

  const changes = [
    { repo: "o/r", change: "o/r#1", url: "https://example.invalid/o/r/changes/1" },
    { repo: "o/site", change: "o/site#1", url: "https://example.invalid/o/site/changes/1" },
  ];
  const delivery = line(r, "delivery");
  assert.deepEqual([delivery?.status, delivery?.change, delivery?.changes], ["delivered", "o/r#1", changes], JSON.stringify(r.ledger));
  assert.equal(Object.keys(delivery ?? {}).at(-1), "changes", "the project's field last");
  assert.deepEqual(line(r, "run_finished")?.changes, changes);
  // the delivery's reply, the one comment
  const [reply] = r.events.replies;
  assert.equal(r.events.replies.length, 1);
  assert.match(reply?.text ?? "", /^Draft \S+ are ready for review: \[o\/r#1\]\(https:\/\/example\.invalid\/o\/r\/changes\/1\), \[o\/site#1\]\(https:\/\/example\.invalid\/o\/site\/changes\/1\)\.\n/);
  const record = recordOf(r.d, run);
  assert.deepEqual(
    record?.changes?.map((entry) => [entry.repo, entry.branch, entry.change]),
    changes.map((entry) => [entry.repo, BRANCH, entry.change]),
  );
  assert.equal(record !== undefined && "change" in record, false, "the origin's change in changes only");
  assert.equal(r.d.store.get(run.run_id), null, "the run ended");
});

test("the record's members: each member's change, link, validation and paths; the single fields the origin's", async (t) => {
  const p = await projectRig(t);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  const r = deps(p);
  // the reply fails once: the run stays, its saved record readable (the fake's changes carry no number)
  const reply = r.events.reply.bind(r.events);
  let failed = false;
  r.events.reply = async (body) => {
    // the delivery's reply
    if (!failed && !body.text.startsWith(STATUS)) {
      failed = true;
      throw new Error("the source said no");
    }
    return await reply(body);
  };
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");
  const saved = r.d.store.get(run.run_id);
  assert.equal(saved?.change, "o/r#1");
  assert.deepEqual(saved?.delivery?.members, [
    { repo: "o/r", change: "o/r#1", change_url: "https://example.invalid/o/r/changes/1", validation: [], paths: ["feature.txt"], high_risk: [] },
    { repo: "o/site", change: "o/site#1", change_url: "https://example.invalid/o/site/changes/1", validation: [], paths: ["page.html"], high_risk: [] },
  ]);
  assert.equal(saved?.delivery?.change, "o/r#1");
});

test("a push that fails halfway: pending until the project's timeout, then blocked naming each member's state", async (t) => {
  const p = await projectRig(t);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  const r = deps(p);
  renameSync(p.origins["o/site"]!, `${p.origins["o/site"]!}-away`);
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");
  const pending = r.d.store.get(run.run_id);
  assert.equal(pending?.phase, "delivering");
  assert.equal(pending?.timeout_at, new Date(r.clock.now + 30 * 60_000).toISOString(), "the project's timeout_min, not the repository's");
  assert.match(String(line(r, "delivery_pending")?.reason), /^o\/site: push failed: /);
  assert.equal(line(r, "blocked"), undefined);

  r.clock.now += 31 * 60_000;
  await finishDelivery(r.d, pending!, INFO, "did it");
  const blocked = String(line(r, "blocked")?.reason ?? r.events.replies.map((entry) => entry.text).join("\n"));
  assert.match(blocked, /did not complete within the session timeout/);
  assert.match(blocked, /- o\/r: pushed, no change yet\n- o\/site: not pushed/);
  assert.equal(p.originHas("o/r", BRANCH), true, "what was pushed stays");
});

test("a project correction: the recorded member pushed, a first-time member's draft, the reply lists every change", async (t) => {
  const p = await projectRig(t);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  const r = deps(p);
  await finishDelivery(r.d, claim(r.d), INFO, "did it");
  assert.deepEqual(recordOf(r.d, { source: "fake", thread: "o/r#1" })?.changes?.map((entry) => entry.change), ["o/r#1"]);

  const run = claim(r.d, { run_id: "20261206T120000000Z-run2", phase: "correcting", correction: true, change: "o/r#1", trigger: { reply_to: "issue:1" } as never });
  // the slot as the correction prepares it: the recorded member on its branch, the other at its base
  await prepareRun(r.d, run, { correction: true });
  assert.equal(readFileSync(join(p.tree, "r", "feature.txt"), "utf8"), "done\n");
  writeFileSync(join(p.tree, "r", "feature.txt"), "fixed\n");
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  r.events.replies.length = 0;
  await finishDelivery(r.d, run, INFO, "fixed it");

  const delivery = r.ledger.filter((event) => event.stage === "correction_delivery").at(-1);
  assert.deepEqual([delivery?.status, delivery?.change, delivery?.changes], ["delivered", "o/r#1", [{ repo: "o/r", change: "o/r#1", url: "https://example.invalid/o/r/changes/1" }, { repo: "o/site", change: "o/site#1", url: "https://example.invalid/o/site/changes/1" }]], JSON.stringify(r.ledger));
  assert.equal(p.host.calls.filter((call) => call.op === "draft").length, 2, "one draft for the first-time member only");
  // the delivery's reply on the trigger's comment
  const [reply] = r.events.replies.filter((entry) => !entry.text.startsWith(STATUS));
  assert.equal(reply?.reply_to, "issue:1");
  assert.match(reply?.text ?? "", /This correction opened a draft change in o\/site\. The task's changes:\n- o\/r: https:\/\/example\.invalid\/o\/r\/changes\/1\n- o\/site: https:\/\/example\.invalid\/o\/site\/changes\/1/);
  assert.deepEqual(recordOf(r.d, run)?.changes?.map((entry) => [entry.repo, entry.change]), [["o/r", "o/r#1"], ["o/site", "o/site#1"]]);
  assert.equal("change" in (recordOf(r.d, run) ?? {}), false, "the origin's change in changes only");
});

test("a project correction retried after one draft opened: the retry's reply names every draft it opened", async (t) => {
  const p = await projectRig(t, {}, ["o/r", "o/site", "o/docs"]);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  const r = deps(p);
  await finishDelivery(r.d, claim(r.d), INFO, "did it");

  const run = claim(r.d, { run_id: "20261206T120000000Z-run2", phase: "correcting", correction: true, change: "o/r#1", trigger: { reply_to: "issue:1" } as never });
  await prepareRun(r.d, run, { correction: true });
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  writeFileSync(join(p.tree, "docs", "guide.md"), "# Guide\n");
  const draft = p.host.draft.bind(p.host);
  p.host.draft = async (body) => {
    if (body.slug === "o/docs") throw new Error("the host is down");
    return await draft(body);
  };
  r.events.replies.length = 0;
  await finishDelivery(r.d, run, INFO, "fixed it");
  const pending = r.d.store.get(run.run_id);
  assert.equal(pending?.phase, "delivering", "a transient draft failure: pending");
  assert.deepEqual(recordOf(r.d, run)?.changes?.map((entry) => entry.change), ["o/r#1", "o/site#1"], "o/site's draft recorded as it opened");

  p.host.draft = draft;
  await finishDelivery(r.d, pending!, INFO, "fixed it");
  assert.equal(r.d.store.get(run.run_id), null, "delivered: the run ended");
  assert.equal(p.host.calls.filter((call) => call.op === "draft").length, 3, "o/site's draft not asked again (o/docs' failure never reached the journal)");
  const [reply] = r.events.replies.filter((entry) => !entry.text.startsWith(STATUS));
  assert.match(reply?.text ?? "", /This correction opened a draft change in o\/site, o\/docs\. The task's changes:\n- o\/r: \S+\n- o\/site: \S+\n- o\/docs: \S+/);
});

test("a project correction that changes a member whose change merged is blocked, nothing pushed", async (t) => {
  const p = await projectRig(t);
  writeFileSync(join(p.tree, "r", "feature.txt"), "done\n");
  writeFileSync(join(p.tree, "site", "page.html"), "<p>done</p>\n");
  const r = deps(p);
  await finishDelivery(r.d, claim(r.d), INFO, "did it");
  const record = recordOf(r.d, { source: "fake", thread: "o/r#1" })!;
  record.changes![1]!.ended = { state: "merged", at: "2026-12-06T12:30:00Z" };
  const run = claim(r.d, { run_id: "20261206T120000000Z-run2", phase: "correcting", correction: true, change: "o/r#1" });
  await prepareRun(r.d, run, { correction: true });
  writeFileSync(join(p.tree, "site", "page.html"), "<p>again</p>\n");
  await finishDelivery(r.d, run, INFO, "fixed it");
  const blocked = r.ledger.filter((event) => event.stage === "correction_delivery").at(-1);
  assert.equal(blocked?.status, "blocked");
  assert.match(String(blocked?.reason), /o\/site: its change o\/site#1 is merged, and this correction changes o\/site again\. Open a new issue for this work\./);
  assert.equal(p.host.calls.filter((call) => call.op === "draft").length, 2, "no new draft");
});
