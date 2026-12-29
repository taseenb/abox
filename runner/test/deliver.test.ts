/**
 * One delivery path, two targets (daemon/deliver.ts): a build's draft change and a correction's existing change, each
 * with its own ledger lines (keys in their order), reply and journal line; both wait on the run's source's back-off,
 * as a build's and a triage's start do (daemon/backoff.ts: the deferral names the window that holds it).
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { sessionAt } from "./harness-fixtures.js";

import { resolveRoleModels, type AgentdConfig, type RepoConfig } from "../src/config.js";
import { HarnessError, HostError } from "../src/contracts.js";
import { PrepareCommandError } from "../src/workspace.js";
import { fromProvider } from "../src/contracts-http.js";
import { startBuild } from "../src/daemon/build.js";
import { finishDelivery } from "../src/daemon/deliver.js";
import { writeBoxStatus } from "../src/daemon/status.js";
import { finishQuestion, startTriage } from "../src/daemon/triage.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import type { ActiveRun } from "../src/state.js";
import type { Verdict } from "../src/run/verdict.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import { deliveryRig, type DeliveryRig } from "./delivery-rig.js";
import { sourcesOf, testExternal } from "./fake-ports.js";

const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const KEYS = ["run_id", "source", "thread", "repo", "stage"];
const USAGE = ["cost_usd", "tokens", "cost_total_usd", "sessions"];
const INFO = sessionAt("ses_1", { created: 1, updated: 2, busy: 1 });

interface Rig {
  clock: { now: number };
  d: Deps;
  host: ReturnType<typeof fakeRepoHost>;
  events: ReturnType<typeof fakeEvents>;
  outside: ReturnType<typeof fakeEvents>;
  ledger: Array<Record<string, unknown>>;
  logs: Array<Record<string, unknown>>;
}

function rig(t: { after: (fn: () => void) => void }, git: DeliveryRig | null, repos: RepoConfig[] = [REPO]): Rig {
  const dir = git?.dir ?? mkdtempSync(join(tmpdir(), "abox-deliver-d-"));
  if (!git) t.after(() => rmSync(dir, { recursive: true, force: true }));
  const ledger: Array<Record<string, unknown>> = [];
  const logs: Array<Record<string, unknown>> = [];
  const clock = { now: Date.parse("2026-11-16T12:00:00Z") };
  const host = fakeRepoHost();
  // the first source is the repo host's (bound.ts, unset); `outside` is another provider's
  const events = fakeEvents();
  const outside = fakeEvents({ name: "outside" });
  const config = {
    repos,
    limits: { max_fix_loops: 3, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 0 },
    mentions: { prefix: "/abox" },
    model: "p/m",
    small_model: "p/m",
    roles: {},
    providerEnv: [],
  } as unknown as AgentdConfig;
  const external = testExternal({
    config,
    paths: { stateDir: join(dir, "state"), statusPath: join(dir, "status.json"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(events, outside),
    host,
    git: git?.git() ?? null,
    workspace: git?.access.helper ?? null,
    runtime: {
      interrupt: async () => ({ interrupted: true }),
      cost: async () => ({ totalUSD: 0, sessions: [], unpriced: false }),
      messages: async () => ({ messages: [], next: null }),
    },
    ledger: { appendEvent: (event: Record<string, unknown>) => ledger.push(event), newRunID: () => "20261116T120000000Z-run9" },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails"), writeDiff: () => false },
    server: { url: "http://x", version: "1", pid: 1 },
    models: resolveRoleModels({ model: "p/m", roles: {} }),
    modelProblem: null,
    modelKeys: [],
    isPaused: () => false,
    log: (event: Record<string, unknown>) => logs.push(event),
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  });
  return { clock, d: makeDeps(external), host, events, outside, ledger, logs };
}

function claim(d: Deps, over: Partial<ActiveRun> = {}): ActiveRun {
  const run = {
    run_id: "20261116T120000000Z-run1",
    source: "fake",
    thread: "o/a#1",
    repo: "o/a",
    number: 1,
    title: "A feature",
    phase: "building",
    session_id: "ses_1",
    branch: "agent/issue-1",
    base: "main",
    change: null,
    started_at: "2026-11-16T11:00:00.000Z",
    timeout_at: "2026-11-16T13:00:00.000Z",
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

const correction = (pull = "o/a#2"): Partial<ActiveRun> => ({ phase: "correcting", correction: true, change: pull, trigger: { ref: "9", author: "alice", reply_to: "pull:9", on_change: true } as unknown as ActiveRun["trigger"] });
const line = (r: Rig, stage: string): Record<string, unknown> | undefined => r.ledger.find((event) => event.stage === stage);
const keysOf = (event: Record<string, unknown> | undefined): string[] => Object.keys(event ?? {});

test("a draft: delivered once its tests ran, the change's link replied, the delivery and run_finished lines in their order", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  writeFileSync(join(git.tree, "feature.txt"), "implemented\n");
  const r = rig(t, git);
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");

  assert.deepEqual(keysOf(line(r, "tests")), [...KEYS, "status", "validation"]);
  assert.deepEqual(keysOf(line(r, "delivery")), [...KEYS, "status", "change", "change_url", "validation", "high_risk", "paths", "diff", ...USAGE]);
  const delivery = line(r, "delivery");
  assert.deepEqual([delivery?.status, delivery?.change, delivery?.change_url, delivery?.paths], ["delivered", "o/a#1", "https://example.invalid/o/a/changes/1", ["feature.txt"]]);
  assert.deepEqual(keysOf(line(r, "run_finished")), [...KEYS, "verdict", "change", ...USAGE]);
  assert.equal(line(r, "run_finished")?.verdict, "delivered");
  assert.equal(r.host.calls.filter((call) => call.op === "draft").length, 1, "one draft");
  // the delivery's reply, the one comment
  const [reply] = r.events.replies;
  assert.equal(r.events.replies.length, 1);
  assert.equal(reply?.thread, "o/a#1");
  assert.match(reply?.text ?? "", /example\.invalid\/o\/a\/changes\/1/);
  assert.equal(reply?.reply_to, "", "a draft's reply answers no comment");
  assert.ok(r.logs.some((event) => event.msg === "build delivered" && event.change === "o/a#1"));
  assert.equal(r.d.store.get(run.run_id), null, "the run ended");
});

test("a draft with no change is blocked: its delivery line, then the run's", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  const r = rig(t, git);
  await finishDelivery(r.d, claim(r.d), INFO, "nothing to do");
  assert.deepEqual(keysOf(line(r, "delivery")), [...KEYS, "status", "reason", "validation"]);
  assert.equal(line(r, "delivery")?.status, "blocked");
  assert.ok(line(r, "blocked"), "the run is blocked");
  assert.equal(r.host.calls.filter((call) => call.op === "draft").length, 0);
});

test("a draft whose change could not be made stays pending: delivery_pending holds the change and the reason", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  writeFileSync(join(git.tree, "feature.txt"), "implemented\n");
  const r = rig(t, git);
  r.host.draft = async () => {
    throw new Error("the host said no");
  };
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");
  const pending = line(r, "delivery_pending");
  assert.deepEqual(keysOf(pending), [...KEYS, "change", "reason"]);
  assert.deepEqual([pending?.change, String(pending?.reason)], [null, "the branch was pushed but the draft change could not be created: the host said no"]);
  assert.equal(line(r, "blocked"), undefined);
  assert.equal(r.d.store.get(run.run_id)?.phase, "delivering", "active for a retry");
});

test("a draft the repo host refuses (a permission missing) blocks the run at once, its reason naming the permission", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  writeFileSync(join(git.tree, "feature.txt"), "implemented\n");
  const r = rig(t, git);
  let drafts = 0;
  r.host.draft = async () => {
    drafts += 1;
    // a refusal for good (no retry_after) with its hint, as repo-host@1 answers a permission the credential lacks
    throw new HostError("refused", "the host refused the draft (HTTP 403)", {
      hint: "The credential lacks the host's permission pull_requests=write. Grant it to the token.",
    });
  };
  const run = claim(r.d);
  await finishDelivery(r.d, run, INFO, "did it");
  assert.equal(line(r, "delivery_pending"), undefined, "never retried");
  assert.equal(line(r, "delivery")?.status, "blocked");
  const reason = String(line(r, "blocked")?.reason ?? line(r, "delivery")?.reason);
  assert.match(reason, /^the branch was pushed but the draft change could not be created: the host refused the draft \(HTTP 403\)/);
  assert.match(reason, /permission pull_requests=write/);
  assert.equal(drafts, 1, "one draft, not asked again");
});

test("an existing change: delivered (corrected) and answered, each replying on the trigger's comment", async (t) => {
  for (const changed of [true, false]) {
    const git = await deliveryRig(REPO, { "README.md": "base\n" }, { pr: { "feature.txt": "first\n" }, t });
    if (changed) writeFileSync(join(git.tree, "feature.txt"), "second\n");
    const r = rig(t, git);
    const run = claim(r.d, correction());
    await finishDelivery(r.d, run, INFO, "done");
    const delivery = line(r, "correction_delivery");
    assert.deepEqual(keysOf(delivery), [...KEYS, "status", "change", "validation", "high_risk", "paths", ...(changed ? ["diff"] : []), ...USAGE]);
    assert.deepEqual([delivery?.status, delivery?.change], [changed ? "delivered" : "answered", "o/a#2"]);
    assert.deepEqual(keysOf(line(r, "run_finished")), [...KEYS, "verdict", "change", ...USAGE]);
    assert.equal(line(r, "run_finished")?.verdict, changed ? "corrected" : "answered");
    assert.equal(r.ledger.some((event) => event.stage === "step" && event.step === "change"), false, "no change step");
    assert.equal(r.host.calls.filter((call) => call.op === "draft" || call.op === "changes").length, 0, "no draft, no look-up");
    // the delivery's reply on the trigger's comment, the one comment
    assert.deepEqual(r.events.replies.map((reply) => [reply.thread, reply.reply_to]), [["o/a#1", "pull:9"]]);
    assert.match(r.events.replies[0]?.text ?? "", /\n\n<sub>abox · correction · [^<]*<\/sub>\n\n<!-- abox-delivery:/);
    assert.ok(r.logs.some((event) => event.msg === "correction finished" && event.status === (changed ? "delivered" : "answered")));
  }
});

test("a correction asked on the issue: the full summary on the change first, 5 lines and its link on the issue", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { pr: { "feature.txt": "first\n" }, t });
  writeFileSync(join(git.tree, "feature.txt"), "second\n");
  const r = rig(t, git);
  const run = claim(r.d, { ...correction(), change_url: "https://example.invalid/o/a/changes/2", trigger: { ref: "9", author: "alice", reply_to: "issue:1" } as unknown as ActiveRun["trigger"] });
  const summary = Array.from({ length: 8 }, (_, i) => `line ${i + 1}`).join("\n");
  await finishDelivery(r.d, run, INFO, summary);
  const [full, short] = r.events.replies;
  assert.deepEqual(r.events.replies.map((reply) => [reply.thread, reply.reply_to]), [["o/a#2", ""], ["o/a#1", "issue:1"]]);
  assert.match(full?.text ?? "", /^line 1\n[\s\S]*line 8\n[\s\S]*<sub>abox · correction [^<]*<\/sub>\n\n<!-- abox-summary:/);
  assert.match(short?.text ?? "", /line 5\n\nThe full summary is on \[\S+ #2\]\(https:\/\/example\.invalid\/o\/a\/changes\/2\)\.\n/);
  assert.doesNotMatch(short?.text ?? "", /line 6/);
});

test("an existing change whose tests fail is blocked: correction_delivery holds the change", async (t) => {
  const failing = { ...REPO, test: ["false"] };
  const git = await deliveryRig(failing, { "README.md": "base\n" }, { pr: { "feature.txt": "first\n" }, t });
  writeFileSync(join(git.tree, "feature.txt"), "second\n");
  const r = rig(t, git, [failing]);
  await finishDelivery(r.d, claim(r.d, correction()), INFO, "done");
  const delivery = line(r, "correction_delivery");
  assert.deepEqual(keysOf(delivery), [...KEYS, "status", "change", "reason", "validation"]);
  assert.deepEqual([delivery?.status, delivery?.change], ["blocked", "o/a#2"]);
  assert.ok(line(r, "blocked"));
});

test("a correction blocks without its change, or without its repository at completion", async (t) => {
  const r = rig(t, null);
  await finishDelivery(r.d, claim(r.d, { ...correction(), change: null }), INFO, "done");
  assert.equal(line(r, "blocked")?.reason, "the correction has no change");
  // the reason says the repo host's own change word
  const words = rig(t, null);
  const health = { auth: "token", words: { change: "merge request", changes: "merge requests", short: "MR" } };
  words.d.health.host = health as unknown as NonNullable<typeof words.d.health.host>;
  await finishDelivery(words.d, claim(words.d, { ...correction(), change: null }), INFO, "done");
  assert.equal(line(words, "blocked")?.reason, "the correction has no merge request");

  const gone = rig(t, null, []);
  const delivery: ActiveRun["delivery"] = {
    status: "answered", change: "o/a#2", change_url: null, validation: [], high_risk: [], paths: [], thread_commented: true, change_commented: false, logged: false,
  };
  await finishDelivery(gone.d, claim(gone.d, { ...correction(), phase: "delivering", delivery }), INFO, "done");
  assert.equal(line(gone, "blocked")?.reason, "repository o/a is no longer configured");
  // the block alone answers where the correction was asked
  assert.equal(gone.events.replies.some((reply) => reply.reply_to === "pull:9" && !reply.text.startsWith("abox cannot continue: ")), false, "no correction comment");
});

test("a build waits on its own source's back-off: an outside source rate-limited defers its delivery", async (t) => {
  const r = rig(t, null);
  r.d.backoff.noteHostFailure("source outside", fromProvider(new HostError("rate", "slow down", { retry_after: 30 }), "outside"));
  assert.deepEqual([r.d.backoff.rateLimitActive(), r.d.backoff.sourceWaits("outside")], [false, true]);
  const run = claim(r.d, { source: "outside" });
  await finishDelivery(r.d, run, INFO, "did it");
  assert.equal(r.d.store.get(run.run_id)?.phase, "building", "not delivering yet");
  assert.deepEqual(r.ledger, []);
  assert.ok(r.logs.some((event) => String(event.msg).startsWith("delivery deferred by")));
  // the repo host's source does not wait on another's window
  const own = rig(t, null);
  own.d.backoff.noteHostFailure("source outside", fromProvider(new HostError("rate", "slow down", { retry_after: 30 }), "outside"));
  const ours = claim(own.d, { source: "fake", run_id: "20261116T120000000Z-run2" });
  await finishDelivery(own.d, ours, INFO, "did it");
  assert.ok(line(own, "blocked"), "it delivered (no workspace here: blocked at the export)");
});

test("a run that waited, then delivers, posts its reply: the Waiting notice's run line is not the delivery's marker", async (t) => {
  const run_id = "20261116T120000000Z-run1";
  const r = rig(t, null);
  claim(r.d, { run_id, phase: "waiting" });
  const delivered = (): NonNullable<ActiveRun["delivery"]> => ({
    status: "delivered", change: "o/a#7", change_url: "https://example.invalid/o/a/changes/7", validation: [], high_risk: [], paths: [], thread_commented: false, change_commented: true, logged: false,
  });
  await finishDelivery(r.d, claim(r.d, { run_id, phase: "delivering", change: "o/a#7", delivery: delivered() }), INFO, "did it");
  // the delivery's reply, new (no status comment on the thread)
  assert.equal(r.events.replies.length, 1, "the delivery reply was posted");
  assert.deepEqual([r.events.replies[0]?.thread, r.events.replies[0]?.reply_to], ["o/a#1", ""]);
  assert.match(r.events.replies[0]?.text ?? "", /example\.invalid\/o\/a\/changes\/7[\s\S]*<!-- abox-delivery:20261116T120000000Z-run1 -->$/);
  // posted once: a restart that finds the delivery's notification unsaved finds its marker on the thread
  await finishDelivery(r.d, claim(r.d, { run_id, phase: "delivering", change: "o/a#7", delivery: delivered() }), INFO, "did it");
  assert.equal(r.events.replies.length, 1);
});

test("a draft that keeps failing: one delivery_pending line per run, blocked past the session's timeout naming the branch", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  writeFileSync(join(git.tree, "feature.txt"), "implemented\n");
  const r = rig(t, git);
  r.host.draft = async () => {
    throw new Error("the base branch is gone");
  };
  // the build's turn spent most of its timeout
  const run = claim(r.d, { timeout_at: "2026-11-16T12:01:00.000Z" });
  await finishDelivery(r.d, run, INFO, "did it");
  assert.equal(run.timeout_at, "2026-11-16T13:00:00.000Z", "the delivery's own timeout, from its start");
  r.clock.now += 15_000;
  await finishDelivery(r.d, run, INFO, "did it");
  assert.equal(r.ledger.filter((event) => event.stage === "delivery_pending").length, 1, "written once");
  assert.equal(r.d.store.get(run.run_id)?.phase, "delivering");
  r.clock.now += 60 * 60_000;
  await finishDelivery(r.d, run, INFO, "did it");
  assert.match(String(line(r, "blocked")?.reason), /^delivery did not complete within the session timeout \(the work is on branch agent\/issue-1\): the branch was pushed but the draft change could not be created: the base branch is gone$/);
  assert.equal(r.d.store.get(run.run_id), null);
});

test("a draft rate limited or refused its credential backs off: no pending line, the run waits", async (t) => {
  for (const kind of ["rate", "auth"] as const) {
    const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
    writeFileSync(join(git.tree, "feature.txt"), "implemented\n");
    const r = rig(t, git);
    r.host.draft = async () => {
      throw new HostError(kind, "slow down");
    };
    const run = claim(r.d);
    await finishDelivery(r.d, run, INFO, "did it");
    assert.equal(r.d.backoff.rateLimitActive(), true, `${kind}: the repo host's back-off`);
    assert.deepEqual([line(r, "delivery_pending"), line(r, "blocked"), r.d.store.get(run.run_id)?.phase], [undefined, undefined, "delivering"]);
  }
});

test("a delivery reply that fails: a rate limit backs off; past the session's timeout the run blocks naming the change", async (t) => {
  const r = rig(t, null);
  const delivery: ActiveRun["delivery"] = {
    status: "delivered", change: "o/a#7", change_url: "https://example.invalid/o/a/changes/7", validation: [], high_risk: [], paths: [], thread_commented: false, change_commented: true, logged: false,
  };
  const run = claim(r.d, { phase: "delivering", change: "o/a#7", delivery });
  const reply = r.events.reply;
  r.events.reply = async () => {
    throw fromProvider(new HostError("rate", "slow down"), "fake");
  };
  await finishDelivery(r.d, run, INFO, "did it");
  assert.deepEqual([r.d.backoff.rateLimitActive("fake"), r.d.store.get(run.run_id)?.phase], [true, "delivering"]);
  r.events.reply = async () => {
    throw new HostError("refused", "the issue is locked");
  };
  r.clock.now += 2 * 60 * 60_000;
  await finishDelivery(r.d, run, INFO, "did it");
  r.events.reply = reply;
  assert.match(String(line(r, "blocked")?.reason), /^could not post the delivery's result within the session timeout; the code is pushed \(https:\/\/example\.invalid\/o\/a\/changes\/7\): HostError: the issue is locked$/);
});

test("a saved delivery on an outside source waits out that source's window before its notifications", async (t) => {
  const r = rig(t, null);
  r.d.backoff.noteHostFailure("source outside", fromProvider(new HostError("rate", "slow down", { retry_after: 30 }), "outside"));
  const delivery: ActiveRun["delivery"] = {
    status: "delivered", change: "o/a#7", change_url: "https://example.invalid/o/a/changes/7", validation: [], high_risk: [], paths: [], thread_commented: false, change_commented: true, logged: false,
  };
  const run = claim(r.d, { source: "outside", phase: "delivering", change: "o/a#7", delivery });
  await finishDelivery(r.d, run, INFO, "did it");
  assert.deepEqual([r.ledger, r.d.store.get(run.run_id)?.phase, run.delivery?.thread_commented], [[], "delivering", false]);
  assert.ok(r.logs.some((event) => String(event.msg).startsWith("delivery notifications deferred by")));
  // the window over, the same delivery completes
  r.clock.now += 31_000;
  await finishDelivery(r.d, run, INFO, "did it");
  assert.deepEqual([line(r, "delivery")?.status, r.d.store.get(run.run_id)], ["delivered", null]);
});

test("a completion that stopped after the ledger pair writes it once when it runs again", async (t) => {
  const r = rig(t, null);
  const delivery: ActiveRun["delivery"] = {
    status: "delivered", change: "o/a#7", change_url: "https://example.invalid/o/a/changes/7", validation: [], high_risk: [], paths: [], thread_commented: false, change_commented: true, logged: false,
  };
  const run = claim(r.d, { phase: "delivering", change: "o/a#7", delivery });
  // the first completion stops between the ledger pair and the run's end (a crash, a restart)
  const log = r.d.log;
  r.d.log = (event) => {
    if (event.msg === "build delivered") throw new Error("stopped");
    log(event);
  };
  await assert.rejects(finishDelivery(r.d, run, INFO, "did it"), /stopped/);
  r.d.log = log;
  assert.equal(r.d.store.get(run.run_id)?.delivery?.logged, true);
  await finishDelivery(r.d, run, INFO, "did it");
  assert.deepEqual(["delivery", "run_finished"].map((stage) => r.ledger.filter((event) => event.stage === stage).length), [1, 1]);
  assert.equal(r.d.store.get(run.run_id), null, "the run ended");
});

const VERDICT = { action: "build", questions: [], areas: [] } as unknown as NonNullable<ActiveRun["verdict"]>;
const slowDown = (provider: string): Error => fromProvider(new HostError("rate", "slow down", { retry_after: 30 }), provider);

test("a build start an outside source rate limits: deferred until that source's window, by its name", async (t) => {
  const r = rig(t, null);
  r.outside.context = async () => {
    throw slowDown("outside");
  };
  const run = claim(r.d, { source: "outside", phase: "triaging" });
  await startBuild(r.d, run, VERDICT, null);
  const deferred = r.logs.find((event) => String(event.msg).startsWith("build start deferred by"));
  assert.deepEqual(
    [deferred?.msg, deferred?.until, r.d.store.get(run.run_id)?.phase],
    ["build start deferred by source outside's rate-limit backoff", new Date(r.clock.now + 30_000).toISOString(), "triaging"],
  );
});

test("a tool's or a harness's own 429 blocks its run and opens no window: every other run goes on", async (t) => {
  for (const error of [new PrepareCommandError("mise install", 1, "npm:x 429 Too Many Requests: rate limit exceeded", false), new HarnessError("failed", "the provider answered 429 Too Many Requests")]) {
    const r = rig(t, null);
    r.outside.context = async () => {
      throw error;
    };
    const run = claim(r.d, { source: "outside", phase: "triaging" });
    await startBuild(r.d, run, VERDICT, null);
    assert.deepEqual([r.d.backoff.rateLimitActive(), r.d.backoff.sourceWaits("outside"), r.d.store.get(run.run_id)?.phase], [false, false, undefined], error.name);
    assert.equal(line(r, "blocked") !== undefined, true, error.name);
  }
});

test("a build start waits while its source's window is open: its thread is not read", async (t) => {
  const r = rig(t, null);
  r.d.backoff.noteHostFailure("source outside", slowDown("outside"));
  const run = claim(r.d, { source: "outside", phase: "triaging" });
  await startBuild(r.d, run, VERDICT, null);
  assert.equal(r.outside.calls.filter((call) => call.op === "context").length, 0);
  const deferred = r.logs.find((event) => String(event.msg).startsWith("build start deferred by"));
  assert.deepEqual([deferred?.msg, deferred?.until], ["build start deferred by source outside's rate-limit backoff", new Date(r.clock.now + 30_000).toISOString()]);
  // the repo host's own window keeps the host's words
  const host = rig(t, null);
  host.d.backoff.noteHostFailure("test", new HostError("rate", "slow down", { retry_after: 60 }));
  await startBuild(host.d, claim(host.d, { phase: "triaging" }), VERDICT, null);
  assert.ok(host.logs.some((event) => event.msg === "build start deferred by the repo host's rate-limit backoff"));
});

test("a triage start an outside source rate limits: the claim's release names that source's back-off", async (t) => {
  const git = await deliveryRig(REPO, { "README.md": "base\n" }, { t });
  const r = rig(t, git);
  r.outside.context = async () => {
    throw slowDown("outside");
  };
  const started = await startTriage(r.d, REPO, { source: "outside", thread: "o/a#1", thread_short: "issue-1", number: 1, title: "A feature" });
  assert.equal(started, "retry");
  assert.equal(line(r, "claim_released")?.reason, "triage deferred by source outside's rate-limit backoff");
});

/** status.json's back-off fields as agentd writes them. */
function backoffStatus(d: Deps): Record<string, unknown> {
  writeBoxStatus(d);
  const status = JSON.parse(readFileSync(d.paths.statusPath as string, "utf8")) as Record<string, unknown>;
  const keys = ["error", "rate_limited_until", "rate_limit_attempts", "rate_limit_scope"];
  return Object.fromEntries(Object.entries(status).filter(([key]) => keys.includes(key)));
}

test("status.json's back-off fields are the repo host's window: a rate limit, a rejected credential, none", (t) => {
  const r = rig(t, null);
  assert.deepEqual(backoffStatus(r.d), { error: null });
  r.d.backoff.noteHostFailure("source outside", slowDown("outside"));
  assert.deepEqual(backoffStatus(r.d), { error: null }, "another source's window is not status.json's");
  r.d.backoff.noteHostFailure("discovery", new HostError("rate", "slow down", { retry_after: 60 }));
  assert.deepEqual(backoffStatus(r.d), {
    error: null,
    rate_limited_until: new Date(r.clock.now + 60_000).toISOString(),
    rate_limit_attempts: 1,
    rate_limit_scope: "discovery",
  });
  r.d.backoff.noteHostFailure("label update", new HostError("auth", "bad credentials", { hint: "rotate it" }));
  assert.deepEqual(backoffStatus(r.d), { error: "rotate it" });
});

test("a question's verdict: the triage run ends, the task is done, its status says it answers, the explorer has it", async (t) => {
  const run_id = "20261116T120000000Z-run1";
  const r = rig(t, null);
  const trigger = { item: "fake:c9", ref: "9", author: "alice", message: "/abox What is the first line of hello.txt?", reply_to: "issue:9" };
  const verdict = { actionable: false, confidence: 0.9, summary: "a question", reason: "", questions: [], plan: [], risk: "low", question: true } as Verdict;
  await finishQuestion(r.d, claim(r.d, { run_id, phase: "triaging", trigger } as Partial<ActiveRun>), verdict, { costUSD: 0, input: 0, output: 0 }, INFO);
  assert.equal(r.d.store.get(run_id), null, "the triage run ended: its slot is free");
  const record = r.d.state.data.threads["fake:o/a#1"];
  assert.equal(record?.state, "done");
  assert.equal(record?.explore?.state, "queued");
  // the trigger's 👀 came at the claim: none again
  assert.deepEqual(record?.explore?.asked.map(({ by, text, item, reply_to }) => ({ by, text, item, reply_to })), [{ by: "alice", text: trigger.message, item: undefined, reply_to: "issue:9" }]);
  assert.deepEqual(r.events.acks, []);
  assert.doesNotMatch(r.events.replies.map((reply) => reply.text).join("\n"), /Answering a question/, "no note: the answer is the explorer's");
  assert.equal(line(r, "triage_verdict")?.question, true);
  assert.equal(line(r, "run_finished")?.verdict, "question");
  assert.equal(r.events.replies.some((reply) => reply.text.includes("abox-answer:")), false, "triage posts no answer");
});
