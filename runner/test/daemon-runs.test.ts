/**
 * The daemon around a run, over fake ports: recovery, the pass's order, model overrides, the access to a repository,
 * and a stop with what it keeps.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { sessionAt } from "./harness-fixtures.js";
import { utcDay } from "../src/budgets.js";
import { HostError } from "../src/contracts.js";
import { type Deps } from "../src/daemon/deps.js";
import { discover, orderedRepos } from "../src/daemon/discover.js";
import { readHealth } from "../src/daemon/health.js";
import { renderContext } from "../src/daemon/links.js";
import { reconcileTerminalPulls } from "../src/daemon/finish.js";
import { startup } from "../src/daemon/recovery.js";
import { marksOf } from "../src/daemon/items.js";
import { modelsOf } from "../src/daemon/context.js";
import { beginTurn } from "../src/daemon/session.js";
import { admission } from "../src/daemon/admission.js";
import { sourcesStatus } from "../src/daemon/status.js";
import { startPending } from "../src/daemon/control-source.js";
import { fromProvider } from "../src/contracts-http.js";
import type { PendingMention } from "../src/state.js";
import { item } from "./fake-ports.js";
import { logs, NOW, open, pass, rig, running, stateOf, transitions } from "./daemon-rig.js";

// --- recovery: a thread working with no run here ---

test("recovery: a working thread with no run here is blocked and its status is sent once; a second start sends nothing", async (t) => {
  const { d, io } = rig(t);
  d.state.data.threads["fake:o/a#1"] = { state: "working", run_id: "20261122T100000000Z-gone", rounds: 1, repo: "o/a" };
  d.state.data.threads["fake:o/b#3"] = { state: "working", run_id: "20261122T100000000Z-off", rounds: 1, repo: "o/b" };
  d.config.repos[1]!.enabled = false;
  open(io, "o/a#2", 2);
  io.events.threads.get("o/a#2")!.shown = "working";
  open(io, "o/a#4", 4);
  io.events.threads.get("o/a#4")!.shown = "working";
  running(d, "o/a", 4, "waiting");
  await startup(d);
  assert.deepEqual(io.events.statuses, [
    { thread: "o/a#2", state: "blocked", from: "working" },
    { thread: "o/a#1", state: "blocked", from: "working" },
  ], "the source's shown mark first, then the core's own; a run here keeps its; a disabled repository is not read");
  assert.equal(stateOf(d, "o/a#1"), "blocked");
  assert.equal(stateOf(d, "o/b#3"), "working");
  const asked = io.events.calls.filter((call) => call.op === "shown" || call.op === "open").map((call) => `${call.op} ${String(call.arg.repo ?? call.arg.threads)}${call.arg.state ? ` ${String(call.arg.state)}` : ""}`);
  assert.deepEqual(asked, ["shown o/a working", "open o/a#4"], "the stale list read once per enabled repository, then the run's own check");
  io.events.threads.get("o/a#2")!.shown = undefined;
  await startup(d);
  assert.equal(io.events.statuses.length, 2, "nothing more");
});

// --- the pass's order, and a repository a host refuses for a while (the core's own map) ---

test("a pass makes each repository ready (prepare) before it reads its changes and the items; one refused for a while is left alone until retry_after", async (t) => {
  const { d, io } = rig(t);
  let clock = NOW;
  d.now = () => clock;
  const order: string[] = [];
  const { prepare, items } = io.events;
  const changes = io.host.changes;
  let installed = false;
  io.events.prepare = async (body) => {
    order.push(`prepare ${body.repo}`);
    await prepare(body);
    if (body.repo === "o/b" && !installed) throw new HostError("refused", "the GitHub App is not installed on o/b", { retry_after: 600 });
    return { ok: true };
  };
  io.events.items = async (query) => {
    order.push(query?.limit === 0 ? "ack" : "items");
    return items(query);
  };
  io.host.changes = async (query) => {
    order.push(`changes ${query.slug}`);
    return changes(query);
  };

  await discover(d);
  assert.deepEqual(order, ["prepare o/a", "changes o/a", "prepare o/b", "items", "ack"], "each repository prepared before its reads; a refused one is not read further");
  assert.deepEqual(d.refused.get("fake:o/b"), { until: NOW + 600_000, text: "the GitHub App is not installed on o/b" });
  assert.deepEqual(orderedRepos(d).map((repo) => repo.slug), ["o/a"]);

  order.length = 0;
  clock = NOW + 599_000;
  await discover(d);
  assert.deepEqual(order, ["prepare o/a", "changes o/a", "items", "ack"], "not asked within its window");

  order.length = 0;
  clock = NOW + 600_001;
  installed = true;
  await discover(d);
  assert.deepEqual(order, ["prepare o/a", "changes o/a", "prepare o/b", "changes o/b", "items", "ack"], "asked again once the window is over");
  assert.equal(d.refused.has("fake:o/b"), false);
});

test("a label call GitHub refuses for good (a permission missing) is named once, not warned every pass", async (t) => {
  const { d, io } = rig(t);
  const lines = logs(d);
  const { prepare } = io.events;
  io.events.prepare = async (body) => {
    await prepare(body);
    if (body.repo === "o/b") {
      throw new HostError("refused", "GitHub POST /repos/o/b/labels failed: Resource not accessible by integration (HTTP 403)", {
        hint: "The credential lacks GitHub's permission issues=write. Grant it to the token, or accept it in the App's installation settings.",
      });
    }
    return { ok: true };
  };
  for (let pass = 0; pass < 3; pass += 1) await discover(d);
  const named = lines.filter((line) => line.repo === "o/b" && line.level === "warn");
  assert.deepEqual(named.map((line) => [line.msg, line.hint]), [[
    "the repository's labels were refused; it is left alone until the refusal is fixed",
    "The credential lacks GitHub's permission issues=write. Grant it to the token, or accept it in the App's installation settings.",
  ]]);
  assert.ok(!lines.some((line) => line.msg === "could not ensure labels"), "never the transient warning");
  assert.equal(d.refused.has("fake:o/b"), false, "a refusal for good has no window");
});

test("a mention GitHub refuses for good (a permission missing) is named once with its hint, not warned every pass", async (t) => {
  const { d, io } = rig(t);
  const lines = logs(d);
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 501, "please add it"));
  const hint = "The credential lacks GitHub's permission issues=read. Grant it to the token, or accept it in the App's installation settings.";
  let asked = 0;
  io.events.context = async () => {
    asked += 1;
    throw new HostError("refused", "GitHub GET /repos/o/a/issues/1 failed: Resource not accessible by integration (HTTP 403)", { hint });
  };
  for (let n = 0; n < 3; n += 1) await pass(d);
  assert.equal(asked, 3, "given again and handled on every pass");
  const named = lines.filter((line) => line.repo === "o/a" && line.level === "warn");
  assert.deepEqual(named.map((line) => [line.msg, line.hint]), [["could not handle a mention; it will be retried", hint]]);
  assert.equal(d.refused.has("fake:o/a"), false, "a refusal for good has no window");
});

test("the reconcile asks the changes since the repository's mark less 5 min; the mark moves to the newest read, held at an ended change left for later", async (t) => {
  const at = (minutes: number): string => new Date(NOW + minutes * 60_000).toISOString();
  const { d, io } = rig(t, {}, {
    host: {
      changes: [
        { id: "o/a#7", url: "https://example.invalid/o/a/7", state: "merged", head: "agent/issue-1-add-a-flag", updated_at: at(-30) },
        { id: "o/a#8", url: "https://example.invalid/o/a/8", state: "open", head: "feature/y", updated_at: at(-10) },
      ],
    },
  });
  d.state.data.threads["fake:o/a#1"] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-1-add-a-flag", change: "o/a#7" }] };
  const asked = (): unknown[] => io.host.calls.filter((c) => c.op === "changes" && c.arg.slug === "o/a").map((c) => c.arg.since);
  const run = running(d, "o/a", 1);

  await discover(d);
  assert.deepEqual(asked(), [at(-90 * 1440)], "no mark: the last 90 days (COMPLETED_KEEP_DAYS)");
  assert.deepEqual(d.state.data.changes_seen, { "o/a": at(-30) }, "held at the merged change its run holds; o/b read none");

  d.store.clear(run.run_id);
  await discover(d);
  assert.deepEqual(asked().slice(1), [at(-35)], "since the mark less 5 min");
  // the end posts nothing: nothing can fail, the change is reconciled at once
  assert.equal(d.state.data.threads["fake:o/a#1"]?.completed?.commented, true);
  assert.equal(d.state.data.changes_seen?.["o/a"], at(-10), "reconciled: the newest read");
  await discover(d);
  assert.deepEqual(asked().slice(1), [at(-35), at(-15)]);
});

test("a restart's first pass asks from the kept mark; an older merged agent change of a thread the core does not follow is still routed as merged", async (t) => {
  const at = (minutes: number): string => new Date(NOW + minutes * 60_000).toISOString();
  const { d, io, restart } = rig(t, {}, {
    host: {
      changes: [
        { id: "o/a#9", url: "https://example.invalid/o/a/9", state: "merged", head: "agent/issue-2-old-work", updated_at: at(-600) },
        { id: "o/a#10", url: "https://example.invalid/o/a/10", state: "open", head: "feature/z", updated_at: at(-1) },
      ],
    },
  });
  // the core knows the branch but holds nothing for the thread (no claim, no change): only the host's list says merged
  d.state.data.threads["fake:o/a#2"] = { state: "idle", rounds: 0, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-2-old-work" }] };
  d.state.save();
  const asked = (): unknown[] => io.host.calls.filter((c) => c.op === "changes" && c.arg.slug === "o/a").map((c) => c.arg.since);

  await discover(d);
  await discover(d);
  assert.deepEqual(asked(), [at(-90 * 1440), at(-6)], "the second pass asks from the mark: #9 is older");

  assert.deepEqual(d.state.data.threads["fake:o/a#2"]?.completed, { state: "merged", change: "o/a#9", at: at(-600) }, "kept as ended, nothing to announce");
  assert.equal(io.events.calls.filter((c) => c.op === "reply").length, 0);

  const again = restart();
  assert.equal(again.state.data.threads["fake:o/a#2"]?.changes?.[0]?.branch, "agent/issue-2-old-work");
  assert.deepEqual(again.state.data.changes_seen, { "o/a": at(-1) });
  await discover(again);
  assert.deepEqual(asked().slice(2), [at(-6)], "the kept mark after a start: not every change again");
  assert.deepEqual(again.state.data.threads["fake:o/a#2"]?.completed?.state, "merged", "still merged after the restart");
});

test("a pass that notes many merged changes of threads the core does not follow saves the state once", async (t) => {
  const at = (minutes: number): string => new Date(NOW + minutes * 60_000).toISOString();
  const changes = [1, 2, 3].map((n) => ({ id: `o/a#${10 + n}`, url: `https://example.invalid/o/a/${10 + n}`, state: "merged" as const, head: `agent/issue-${n}-work`, updated_at: at(-60 - n) }));
  const { d } = rig(t, {}, { host: { changes } });
  for (const n of [1, 2, 3]) d.state.data.threads[`fake:o/a#${n}`] = { state: "idle", rounds: 0, repo: "o/a", changes: [{ repo: "o/a", branch: `agent/issue-${n}-work` }] };
  const repo = d.config.repos.find((entry) => entry.slug === "o/a");
  assert.ok(repo);
  let saves = 0;
  const save = d.state.save.bind(d.state);
  d.state.save = () => {
    saves++;
    save();
  };
  const merged = await reconcileTerminalPulls(d, repo);
  assert.equal(merged.size, 3);
  for (const n of [1, 2, 3]) assert.equal(d.state.data.threads[`fake:o/a#${n}`]?.completed?.state, "merged");
  assert.equal(saves, 1, "one save after the loop, not one per change");
});

test("an ended change is kept 90 days: past it, at load and at the daily prune, it is forgotten; a done task's record stays until its thread closes", async (t) => {
  const { d, restart } = rig(t);
  const ago = (days: number): string => new Date(NOW - days * 86_400_000).toISOString();
  d.state.data.threads["fake:o/a#1"] = { state: "done", rounds: 0, repo: "o/a", completed: { state: "merged", change: "o/a#5", at: ago(91) } };
  d.state.data.threads["fake:o/a#2"] = { state: "done", rounds: 0, repo: "o/a", completed: { state: "merged", change: "o/a#6", at: ago(89) } };
  d.state.data.threads["fake:o/a#3"] = { state: "review", rounds: 1, repo: "o/a", changes: [{ repo: "o/a", branch: "agent/issue-3-a", change: "o/a#8" }], completed: { state: "closed", change: "o/a#7", at: ago(120) } };
  d.state.save();

  const again = restart();
  assert.deepEqual(again.state.data.threads["fake:o/a#1"], { state: "done", rounds: 0, repo: "o/a", unit: { name: "o/a", layout: "flat" } }, "91 days: forgotten at load, the done task engaged");
  assert.deepEqual(again.state.data.threads["fake:o/a#2"]?.completed?.change, "o/a#6", "89 days: kept");
  assert.deepEqual(again.state.data.threads["fake:o/a#3"], { state: "review", rounds: 1, repo: "o/a", unit: { name: "o/a", layout: "flat" }, changes: [{ repo: "o/a", branch: "agent/issue-3-a", change: "o/a#8" }] }, "a followed thread stays, its old end forgotten");

  again.now = () => NOW + 2 * 86_400_000;
  again.trails.pruneTrailsIfDue();
  assert.equal(again.state.data.threads["fake:o/a#2"]?.completed, undefined, "91 days by the daily prune");
  assert.equal(restart().state.data.threads["fake:o/a#2"]?.completed, undefined, "and saved");
  // a closed one goes
  again.state.data.threads["fake:o/a#2"] = { state: "done", rounds: 0, repo: "o/a", closed: ago(1), completed: { state: "merged", change: "o/a#6", at: ago(95) } };
  again.state.save();
  assert.equal(restart().state.data.threads["fake:o/a#2"], undefined, "a closed thread's record goes with its end");
});

test("a refusal without retry_after, or another kind, is not remembered", async (t) => {
  const { d, io } = rig(t);
  io.events.prepare = async () => {
    throw new HostError("refused", "no such repository");
  };
  await discover(d);
  assert.equal(d.refused.size, 0);
  assert.deepEqual(orderedRepos(d).map((repo) => repo.slug), ["o/a", "o/b"]);
});

test("the status's source and repo host come from their health, a token's too; a reply names the marks its source gave", async (t) => {
  const { d, io } = rig(t);
  assert.deepEqual(sourcesStatus(d), {}, "nothing before a health was read");
  await readHealth(d);
  assert.deepEqual(sourcesStatus(d), {
    sources: { fake: { state: "ok", auth: "token", login: "fake", repos: {} } },
    repo_host: { name: "fake", auth: "token", state: "ok" },
  });
  assert.equal(marksOf(d, "fake"), undefined, "a source that shows no marks: a reply names none");

  const marked = rig(t, {}, { events: { marks: { working: "w", waiting: "n", paused: "p", review: "r", blocked: "b" } }, host: { health: { auth: "app", login: "bot[bot]", unavailable: { "o/b": "not-installed" } } } });
  await readHealth(marked.d);
  assert.deepEqual(marksOf(marked.d, "fake"), { working: "w", waiting: "n", paused: "p", review: "r", blocked: "b" });
  assert.equal(marksOf(marked.d, "other"), undefined);
  assert.deepEqual(sourcesStatus(marked.d).sources?.fake, { state: "ok", auth: "app", login: "fake", repos: { "o/b": "not-installed" } });
  void io;
});

// a reply on a thread of another source than the repo host's provider (an outside one) points at the pull
// request alone (comments.ts renderDelivered); the host's own source keeps GitHub's hint
test("a reply's context says when its thread's source is not the repo host's", async (t) => {
  const { d } = rig(t);
  assert.equal((await renderContext(d, undefined, "fake")).otherSource, undefined, "the host's own source (the first, unbound)");
  assert.equal((await renderContext(d, undefined, "inbox")).otherSource, true);
});

// a run's gates read its own source's window (and the repo host's), not the host's alone
test("a queued run of a source whose credential is refused waits for its window, the hint in its status; then it starts", async (t) => {
  const { d, io, prompts } = rig(t);
  let clock = NOW;
  d.now = () => clock;
  // the source is not the repo host's provider (an outside one)
  Object.assign(d, { bound: () => ({ host: "gh", sources: ["fake"] }) });
  open(io, "o/a#1", 1);
  d.state.data.mentions.pending = [{
    item: "o/a#issue:1", ref: "1", author: "alice", message: "fix it", reply_to: "issue:1",
    source: "fake", thread: "o/a#1", repo: "o/a", item_thread: "o/a#1", queued_at: "2026-11-22T11:00:00.000Z",
  } as PendingMention];
  const hint = "the inbox rejected its key: sudo abox ext config fake";
  assert.equal(d.backoff.noteHostFailure("mention discovery", fromProvider(new HostError("auth", "401", { hint }), "fake")), true);

  await startPending(d);
  assert.deepEqual([prompts.length, d.store.list().length, d.state.data.mentions.pending.length], [0, 0, 1], "it keeps its place");
  assert.equal(d.backoff.rateLimitActive(), false, "the repo host's window is untouched");
  await readHealth(d);
  assert.deepEqual(sourcesStatus(d).sources?.fake, { state: "error", error: hint, login: "fake" });

  clock = NOW + d.tuning.authBackoffMs + 1;
  await startPending(d);
  assert.deepEqual([d.store.list().length, d.state.data.mentions.pending.length], [1, 0], "started once its window is over");
});

/** The harness's `models` on the rig: every ask kept; `problem` answers a reference it cannot run. */
function harnessModels(d: Deps, problem: (ref: string) => { detail: string; cause?: "variant" } | null = () => null): Array<Record<string, string>> {
  const asked: Array<Record<string, string>> = [];
  (d.runtime as { models: Deps["runtime"]["models"] }).models = async ({ roles }) => {
    asked.push(roles);
    const found = Object.entries(roles).map(([role, ref]) => ({ role, ref, p: problem(ref) })).filter((x) => x.p !== null);
    return { problems: found.map(({ role, ref, p }) => ({ role, ref, ...p! })) };
  };
  return asked;
}

test("an override on the command line: checked by the harness for the lead and builders, recorded on the run and its ledger line; triage keeps its model", async (t) => {
  const { d, io, ledger } = rig(t);
  const asked = harnessModels(d);
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 501, "model=q/big#high please add it"));
  await pass(d);

  assert.deepEqual(asked, [{ lead: "q/big#high", builder: "q/big#high" }]);
  const run = d.store.forThread("fake", "o/a#1");
  assert.equal(run?.trigger?.override, "q/big#high");
  const started = ledger.find((e) => e.stage === "run_started") as { trigger?: { override?: string } } | undefined;
  assert.equal(started?.trigger?.override, "q/big#high");
  const roles = run ? modelsOf(d, run) : null;
  assert.deepEqual([roles?.triage.providerID, roles?.lead, roles?.builder], ["p", { providerID: "q", id: "big", variant: "high" }, { providerID: "q", id: "big", variant: "high" }]);
  assert.match(d.costs.costView(run!).override ?? "", /q\/big#high/);
});

test("variant= alone keeps the box's lead model", async (t) => {
  const { d, io } = rig(t);
  const asked = harnessModels(d);
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 501, "variant=max"));
  await pass(d);
  assert.deepEqual(asked, [{ lead: "p/m#max", builder: "p/m#max" }]);
  assert.equal(d.store.forThread("fake", "o/a#1")?.trigger?.override, "p/m#max");
});

test("a malformed override is refused on the thread, never asked of the harness, nothing started; the item is settled", async (t) => {
  const { d, io, prompts } = rig(t);
  const asked = harnessModels(d);
  open(io, "o/a#1", 1);
  const ask = item("o/a", 1, 501, "model=$(curl evil) go");
  io.events.push(ask);
  await pass(d);
  assert.deepEqual([asked.length, prompts.length, d.store.list().length], [0, 0, 0]);
  assert.equal(io.events.replies.length, 1);
  assert.match(io.events.replies[0]?.text ?? "", /`model=` takes provider\/model.*Nothing was started/s);
  assert.doesNotMatch(io.events.replies[0]?.text ?? "", /curl evil/);
  assert.ok(d.state.data.mentions.processed[`fake:${ask.id}`]);
});

test("an override the harness cannot run (a variant the model lacks, a model it cannot run) is refused with its detail", async (t) => {
  for (const [message, ref, detail] of [
    ["model=p/m#ultra", "p/m#ultra", "the model p/m has no variant ultra"],
    ["model=zz/nothing", "zz/nothing", "unknown model zz/nothing"],
  ] as const) {
    const { d, io, prompts } = rig(t);
    harnessModels(d, (asked) => (asked === ref ? { detail, ...(ref.includes("#") ? { cause: "variant" as const } : {}) } : null));
    open(io, "o/a#1", 1);
    io.events.push(item("o/a", 1, 501, message));
    await pass(d);
    assert.deepEqual([prompts.length, d.store.list().length], [0, 0], message);
    const text = io.events.replies[0]?.text ?? "";
    assert.ok(text.includes(`The model override \`${ref}\` cannot be used (${detail}), so nothing was started.`), text);
  }
});

test("a run's override reaches the sessions its lead starts (the create call's `subagents`); triage's create and a run without one carry none", async (t) => {
  const { d } = rig(t);
  const creates: Array<Record<string, unknown>> = [];
  (d.runtime as { create: Deps["runtime"]["create"] }).create = async (body) => {
    creates.push({ ...body });
    return sessionAt(`ses_c${creates.length}`, { created: 1, updated: 2 });
  };
  const turn = (agent: "lead" | "triage") => ({
    phase: "building" as const, agent, directory: "/w", title: "t", model: { providerID: "q", id: "big" }, timeoutMs: 1000, builders: false,
    prompt: () => "go", ledger: () => ({ stage: "build_started" }) as never,
  });
  const overridden = running(d, "o/a", 1);
  overridden.trigger = { item: "i", ref: "1", author: "alice", message: "m", override: "q/big#high" };
  await beginTurn(d, overridden, turn("lead"));
  await beginTurn(d, overridden, turn("triage"));
  await beginTurn(d, running(d, "o/b", 2), turn("lead"));
  assert.deepEqual(creates.map((c) => c.subagents), ["q/big#high", undefined, undefined]);
});

test("an unpriced run is unlimited: no day's refusal, no reservation, no budget stop; a priced run keeps them", async (t) => {
  const { d } = rig(t, { max_cost_per_run_usd: 2, max_cost_per_day_usd: 3 });
  const today = utcDay(NOW);
  // the day reached by priced runs: a priced box refuses, an unpriced box (a subscription) does not
  d.state.data.spend[today] = 3;
  assert.match(d.costs.dailyBudgetRefusal(false) ?? "", /daily budget reached/);
  assert.equal(d.costs.dailyBudgetRefusal(true), null);
  const run = running(d, "o/a", 1);
  assert.equal(d.costs.budgetHitFor(run)?.kind, "day", "the box's model is priced");
  d.modelsUnpriced = true;
  assert.equal(d.costs.budgetHitFor(run), null, "the box's model is unpriced");
  run.trigger = { item: "i", ref: "1", author: "a", message: "m", override: "p/paid" };
  assert.equal(d.costs.budgetHitFor(run)?.kind, "day", "a priced override on an unpriced box counts");
  run.trigger.unpriced = true;
  assert.equal(d.costs.budgetHitFor(run), null);

  // the reservation: an unpriced run in flight reserves nothing, and an unpriced box's new run needs none
  d.state.data.spend[today] = 0;
  d.modelsUnpriced = false;
  delete run.trigger;
  (d.store as { admission: (repo: string) => null }).admission = () => null; // slots aside: the reservation alone
  assert.equal(admission(d, "o/b"), "budget", "a priced run in flight reserves its cap: 0 + 2 + 2 > 3");
  d.modelsUnpriced = true;
  assert.equal(admission(d, "o/b"), null);
});

test("an override the harness cannot price is recorded unpriced on the run", async (t) => {
  const { d, io } = rig(t);
  (d.runtime as { models: Deps["runtime"]["models"] }).models = async ({ roles }) => ({ problems: [], unpriced: [roles.lead!] });
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 501, "model=q/free"));
  await pass(d);
  assert.deepEqual([d.store.forThread("fake", "o/a#1")?.trigger?.override, d.store.forThread("fake", "o/a#1")?.trigger?.unpriced], ["q/free", true]);
});

// no run where the box cannot push. The claim reads the repository's access first (10 minutes per
// repository); a refusal is said once on the thread, the item settled; a new request on that thread reads again.

const noPush = (why: string, login: string, kind: string) => ({ push: { ok: false, why }, change: { ok: false, why }, login, kind });

test("a read-only token: no run, one reply on the thread with the fix; a second pass and a second item say nothing more", async (t) => {
  const access: Record<string, unknown> = { "o/a": noPush("Give octobot write access to o/a on GitHub.", "octobot", "classic") };
  const { d, io, prompts } = rig(t, {}, { host: { access } as never });
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 701, "please add it"));
  await pass(d);
  assert.equal(d.store.list().length + prompts.length, 0, "no run");
  assert.deepEqual(io.events.replies.map((r) => [r.thread, r.reply_to]), [["o/a#1", "issue:1"]]);
  assert.match(io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\. Give octobot write access to o\/a on GitHub, then comment `\/abox` again\./);
  assert.deepEqual(transitions(io), [], "never claimed");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:701"], "the item settled, not retried every pass");

  await pass(d);
  io.events.push(item("o/a", 1, 702, "again"));
  await pass(d);
  assert.equal(io.events.replies.length, 1, "said once on the thread");
  assert.equal(d.store.list().length + prompts.length, 0, "still no run");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:702"], "the second item settled too");
  // no 👀 on the second: it reads as accepted, and the hour's refusal stands on the thread
  assert.equal(io.events.acks.includes("o/a#issue:702"), false, "no 👀 within the hour");
});

// a refusal without the host's fix names the credential in the host's words
test("no fix from the host: the reply names the credential as the host words it, else who it acts as", async (t) => {
  const named = { "o/a": { push: { ok: false }, change: { ok: false }, login: "abox-app[bot]", kind: "app", credential: "The box's GitHub App" } };
  const app = rig(t, {}, { host: { access: named } as never });
  open(app.io, "o/a#1", 1);
  app.io.events.push(item("o/a", 1, 701));
  await pass(app.d);
  assert.match(app.io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\. Give the box's GitHub App write access to o\/a, then comment `\/abox` again\./);
  // no credential named (a revision-1 provider's answer; the fake's seed "" leaves it out of the words): its login, its kind never read
  const older = rig(t, {}, { host: { access: { "o/a": { push: { ok: false }, change: { ok: false }, login: "octobot", kind: "app", credential: "" } } } as never });
  open(older.io, "o/a#1", 1);
  older.io.events.push(item("o/a", 1, 701));
  await pass(older.d);
  assert.match(older.io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\. Give octobot write access to o\/a, then comment `\/abox` again\./);
});

test("the App installed after a refusal: the next /abox on the thread reads again and starts a run at once", async (t) => {
  const access: Record<string, unknown> = { "o/a": noPush("Install the App on o/a at https://example.invalid/apps/abox/installations/new.", "abox[bot]", "app") };
  const { d, io } = rig(t, {}, { host: { access } as never });
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 701));
  await pass(d);
  assert.match(io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\. Install the App on o\/a at https:\/\/example\.invalid\/apps\/abox\/installations\/new, then comment `\/abox` again\./);

  access["o/a"] = { push: { ok: true }, change: { ok: true } };
  io.events.push(item("o/a", 1, 702));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging", "the run starts at once, the 10-minute cache read past");
  // nothing more said than the start comment
  assert.equal(io.events.replies.length, 2, "nothing more said");
  assert.match(io.events.replies[1]?.text ?? "", /^Working on it\. Follow it: `abox tasks 'o\/a#1'` or `abox web --open \/tasks\/fake%3Ao%2Fa%231`\n\n<sub>abox · started · \$0\.00 · run [\w-]+<\/sub>$/);
  assert.equal(io.host.calls.filter((call) => call.op === "access").length, 2);
});

test("a host without the access read (404): its listing's push permission answers; a read that fails starts the run", async (t) => {
  const old = rig(t, {}, { host: { access: false, repos: [{ slug: "o/a", default_branch: "main", can_push: false, private: false }] } });
  open(old.io, "o/a#1", 1);
  old.io.events.push(item("o/a", 1, 701));
  await pass(old.d);
  assert.equal(old.d.store.list().length, 0, "no run");
  assert.match(old.io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\. Give the box's account write access to o\/a, then comment `\/abox` again\./);

  const down = rig(t);
  down.io.host.access = async () => {
    throw new HostError("transient", "the host is down");
  };
  open(down.io, "o/a#1", 1);
  down.io.events.push(item("o/a", 1, 701));
  await pass(down.d);
  assert.equal(down.d.store.forThread("fake", "o/a#1")?.phase, "triaging", "the push-time check stays");
});

test("a project's member the box cannot reach: the task is blocked with one line", async (t) => {
  const pushable = { push: { ok: true }, change: { ok: true } };
  const access = { "o/a": pushable, "o/b": noPush("Give octobot write access to o/b on GitHub.", "octobot", "classic") };
  const { d, io, prompts } = rig(t, {}, { host: { access } as never });
  (d.config as unknown as { projects: unknown[] }).projects = [{ name: "shop", repos: ["o/a", "o/b"], max_parallel_runs: 1, timeout_min: 60 }];
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 701, "please add it"));
  await pass(d);
  assert.equal(prompts.length, 0, "no triage");
  assert.equal(stateOf(d, "o/a#1"), "blocked");
  const said = io.events.replies.map((r) => r.text).join("\n");
  assert.match(said, /The box's access does not reach o\/b, a repository of this project, so the task cannot start\. Run sudo abox doctor to see why\./);
  assert.doesNotMatch(said, /The box cannot push/, "the claim's own repository is pushable");
});

const SHOP = [{ name: "shop", repos: ["o/a", "o/b"], max_parallel_runs: 1, timeout_min: 60 }];
const OUT_OF_REACH = /The box's access does not reach o\/b, a repository of this project, so the task cannot start\. Run sudo abox doctor to see why\./;

test("blocked for a member's access, the access fixed, /abox: the run starts at once (the cache read past)", async (t) => {
  const pushable = { push: { ok: true }, change: { ok: true } };
  const access: Record<string, unknown> = { "o/a": pushable, "o/b": noPush("Give octobot write access to o/b on GitHub.", "octobot", "classic") };
  const { d, io, prompts } = rig(t, {}, { host: { access } as never });
  (d.config as unknown as { projects: unknown[] }).projects = SHOP;
  // a nested unit's slot ops, which the rig's helper lacks
  Object.assign(d.workspace, { projectReset: async () => {}, projectRelease: async () => {} });
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 701, "please add it"));
  await pass(d);
  assert.equal(stateOf(d, "o/a#1"), "blocked");

  access["o/b"] = pushable;
  io.events.push(item("o/a", 1, 702));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging", "the run starts at once, the member's 10-minute cache read past");
  assert.equal(prompts.length, 1);
  assert.equal(io.host.calls.filter((call) => call.op === "access" && (call.arg as { slug?: string }).slug === "o/b").length, 2, "o/b read again");
});

test("refused for its own repository's access, then fixed: the claim reads its members past another thread's cached no", async (t) => {
  const pushable = { push: { ok: true }, change: { ok: true } };
  const access: Record<string, unknown> = { "o/a": noPush("Give octobot write access to o/a on GitHub.", "octobot", "classic"), "o/b": pushable };
  const { d, io, prompts } = rig(t, {}, { host: { access } as never });
  (d.config as unknown as { projects: unknown[] }).projects = SHOP;
  Object.assign(d.workspace, { projectReset: async () => {}, projectRelease: async () => {} });
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 701, "please add it"));
  await pass(d);
  assert.equal(d.store.list().length, 0, "refused for o/a: no run");
  assert.match(io.events.replies[0]?.text ?? "", /The box cannot push to o\/a\./);

  // another thread's claim cached o/b's no within the last 10 minutes; then the access is fixed for both
  d.reach.set("o/b", { at: d.now(), verdict: { slug: "o/b", what: "push", fix: "" } });
  access["o/a"] = pushable;
  io.events.push(item("o/a", 1, 702));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging", "the run starts: o/b read past the cache");
  assert.equal(prompts.length, 1);
  assert.doesNotMatch(io.events.replies.map((r) => r.text).join("\n"), OUT_OF_REACH);
  assert.equal(io.host.calls.filter((call) => call.op === "access" && (call.arg as { slug?: string }).slug === "o/b").length, 1, "o/b read once, past the cache");
});

test("a project's correction reads every member's access first: blocked with the one line, nothing prepared", async (t) => {
  const pushable = { push: { ok: true }, change: { ok: true } };
  const access: Record<string, unknown> = { "o/a": pushable, "o/b": noPush("Give octobot write access to o/b on GitHub.", "octobot", "classic") };
  const { d, io, prompts, ledger } = rig(t, {}, { host: { access } as never });
  (d.config as unknown as { projects: unknown[] }).projects = SHOP;
  const head = "agent/issue-1-add-a-flag";
  d.state.data.threads["fake:o/a#1"] = {
    state: "review",
    rounds: 1,
    repo: "o/a",
    project: "shop",
    unit: { name: "shop", layout: "nested" },
    changes: [
      { repo: "o/a", branch: head, change: "o/a#7" },
      { repo: "o/b", branch: head, change: "o/b#8" },
    ],
  };
  const change = (slug: string, number: number) => ({ id: `${slug}#${number}`, url: `https://example.invalid/${slug}/${number}`, state: "open", head, base: "main", number, thread: "o/a#1" });
  const host = io.host as unknown as { changes: (query: { slug: string }) => Promise<unknown> };
  host.changes = async ({ slug }) => ({ changes: [slug === "o/b" ? change("o/b", 8) : change("o/a", 7)] });
  const prepared: string[] = [];
  const workspace = d.workspace as unknown as Record<string, ((...args: unknown[]) => Promise<unknown>) | undefined>;
  for (const op of ["prepare", "projectReset"]) {
    const real = workspace[op];
    workspace[op] = async (...args: unknown[]) => {
      prepared.push(op);
      return await real?.(...args);
    };
  }
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 801, "rename the flag"));
  await pass(d);
  assert.ok(ledger.some((event) => event.stage === "run_started" && event.correction === true), "the correction claimed");
  assert.deepEqual(prepared, [], "nothing fetched or prepared");
  assert.equal(prompts.length, 0, "no session");
  assert.equal(stateOf(d, "o/a#1"), "blocked");
  const said = io.events.replies.map((r) => r.text).join("\n");
  assert.match(said, OUT_OF_REACH);
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:801"], "the request settled, not retried every pass");
});

// A stop is a cancel: the work kept for a retry, which continues it.
const KEPT_BRANCH = "agent/issue-1-add-a-flag";

/** The rig's workspace calls recorded; `kept`: what a keeping release answers. */
function workspaceCalls(d: Deps, kept: { branch: string; head: string } | null): Array<Record<string, unknown>> {
  const calls: Array<Record<string, unknown>> = [];
  const ws = d.workspace as unknown as Record<string, (arg: Record<string, unknown>) => Promise<unknown>>;
  ws.release = async (arg) => {
    calls.push({ op: "release", ...arg });
    return arg.keep ? kept : null;
  };
  ws.prepare = async (arg) => {
    calls.push({ op: "prepare", branch: arg.branch, mode: arg.mode, ...(arg.resume ? { resume: arg.resume } : {}) });
    return {};
  };
  return calls;
}

test("a stop on a working run cancels the task and keeps its work; a retry continues it on the kept branch", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  const calls = workspaceCalls(d, { branch: KEPT_BRANCH, head: "a".repeat(40) });
  open(io, "o/a#1", 1, ["agent:working"]);
  const run = running(d, "o/a", 1);
  run.branch = KEPT_BRANCH;
  d.store.save(run);
  io.events.push(item("o/a", 1, 3001, "stop"));
  await pass(d);
  assert.equal(d.store.get(run.run_id), null, "the run ended");
  assert.equal(stateOf(d, "o/a#1"), "cancelled", "cancelled, not blocked");
  assert.deepEqual(transitions(io).at(-1), ["o/a#1", "cancelled", "working"]);
  // with the commit it was prepared on: a clean tree past it (the agents' own commits) is kept too
  assert.deepEqual(calls, [{ op: "release", repo: "o/a", slot: 0, keep: true, base: "0".repeat(40) }], "released with its work kept");
  // its base: the commit the run was prepared on (agentd's prepared ref; the rig's git answers zeros)
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.kept, [{ repo: "o/a", branch: KEPT_BRANCH, base: "0".repeat(40) }]);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.stopped_by, "alice");
  const end = ledger.find((event) => event.stage === "cancelled");
  assert.deepEqual(end?.kept, [KEPT_BRANCH]);
  assert.ok(!ledger.some((event) => event.stage === "blocked"));
  // the stop's reply: who, what it kept, the verbs, in one line
  const reply = io.events.replies.at(-1)?.text ?? "";
  assert.match(reply, /^@alice Stopped\. The work is kept for a retry\. `\/abox retry` continues it, `\/abox` starts over\.\n\n<sub>abox · reply · /);

  // the retry: a triage on the kept branch, prepared with resume; its first prompt says so; `kept` stays for its build
  calls.length = 0;
  io.events.push(item("o/a", 1, 3002, "retry keep the flag short"));
  await pass(d);
  const retried = d.store.forThread("fake", "o/a#1");
  assert.equal(retried?.phase, "triaging");
  assert.equal(retried?.branch, KEPT_BRANCH);
  assert.deepEqual(calls, [{ op: "prepare", branch: KEPT_BRANCH, mode: "build", resume: "0".repeat(40) }], "on the kept base");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.kept?.length, 1, "the build's prepare takes the kept work");
  assert.match(prompts.at(-1)?.text ?? "", /This run continues a stopped run's work\./);
  assert.match(prompts.at(-1)?.text ?? "", /The retry's message, if there is one, gives the direction\./);
});

test("a stop on a project's run names each member's prepared commit to the helper; the member it kept is noted", async (t) => {
  const { d, io } = rig(t);
  (d.config as unknown as { projects: unknown[] }).projects = SHOP;
  const asked: unknown[] = [];
  const projectRelease = async (options: unknown) => {
    asked.push(options);
    return [
      { dir: "a", kept: { branch: KEPT_BRANCH, head: "a".repeat(40) } },
      { dir: "b", kept: null },
    ];
  };
  Object.assign(d.workspace, { projectReset: async () => {}, projectRelease });
  open(io, "o/a#1", 1, ["agent:working"]);
  const run = running(d, "o/a", 1);
  Object.assign(run, { branch: KEPT_BRANCH, project: "shop", unit: { name: "shop", layout: "nested" }, members: [{ repo: "o/a", folder: "a" }, { repo: "o/b", folder: "b" }] });
  d.store.save(run);
  io.events.push(item("o/a", 1, 3051, "stop"));
  await pass(d);
  assert.deepEqual(asked, [{ project: "shop", slot: 0, keep: true, bases: { a: "0".repeat(40), b: "0".repeat(40) } }]);
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.kept, [{ repo: "o/a", branch: KEPT_BRANCH, base: "0".repeat(40) }]);
});

test("a stop on a run with a clean tree keeps nothing; a plain message on the cancelled task starts over", async (t) => {
  const { d, io, ledger, prompts } = rig(t);
  const calls = workspaceCalls(d, null);
  open(io, "o/a#1", 1, ["agent:working"]);
  const run = running(d, "o/a", 1);
  io.events.push(item("o/a", 1, 3101, "stop"));
  await pass(d);
  assert.equal(stateOf(d, "o/a#1"), "cancelled");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.kept, undefined, "nothing kept");
  assert.deepEqual(ledger.find((event) => event.stage === "cancelled")?.kept, []);
  assert.match(io.events.replies.at(-1)?.text ?? "", /^@alice Stopped\. `\/abox retry` runs it again/);
  assert.doesNotMatch(io.events.replies.at(-1)?.text ?? "", /kept/);
  assert.equal(d.store.get(run.run_id), null);

  // an earlier task's kept work is forgotten by a new start: its prepare is a normal one
  d.state.data.threads["fake:o/a#1"]!.kept = [{ repo: "o/a", branch: KEPT_BRANCH, base: "0".repeat(40) }];
  calls.length = 0;
  io.events.push(item("o/a", 1, 3102, "do it another way"));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging");
  assert.deepEqual(calls.map((call) => call.resume), [undefined], "no resume");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.kept, undefined);
  assert.doesNotMatch(prompts.at(-1)?.text ?? "", /stopped run/);
});

test("a stop on a run whose code was pushed is refused: it is delivered", async (t) => {
  const { d, io } = rig(t);
  open(io, "o/a#1", 1, ["agent:working"]);
  const run = running(d, "o/a", 1, "delivering");
  run.delivery = { status: "delivered", change: "o/a#9", change_url: "u", change_number: 9, validation: [], high_risk: [], paths: [], thread_commented: false, change_commented: true, logged: false };
  d.store.save(run);
  io.events.push(item("o/a", 1, 3201, "stop"));
  await pass(d);
  assert.notEqual(d.store.get(run.run_id), null, "the delivery goes on");
  assert.equal(d.store.get(run.run_id)?.stop_requested, undefined);
  assert.match(io.events.replies.at(-1)?.text ?? "", /It was delivered\. Close the .+ to end the task\./);
});

test("a stop with no run: waiting, paused, review and blocked cancel the task; idle, done and cancelled refuse", async (t) => {
  for (const state of ["waiting", "paused", "review", "blocked"] as const) {
    const { d, io } = rig(t);
    d.state.data.threads["fake:o/a#1"] = { state, rounds: 1, repo: "o/a" };
    open(io, "o/a#1", 1);
    io.events.push(item("o/a", 1, 3301, "stop"));
    await pass(d);
    assert.equal(stateOf(d, "o/a#1"), "cancelled", state);
    assert.deepEqual(transitions(io).at(-1), ["o/a#1", "cancelled", state], state);
    // the stop's reply, in one line; a wait for answers says what was stopped (the person's mention first)
    const reply = io.events.replies.at(-1)?.text ?? "";
    const said = state === "waiting" ? "Stopped waiting for answers( and removed `[^`]+`)?" : "Stopped";
    assert.match(reply, new RegExp(`^@alice ${said}\\. \`\\/abox retry\` runs it again, \`\\/abox\` starts over\\.\n\n<sub>abox · reply<\\/sub>$`), state);
  }
  for (const state of ["idle", "done", "cancelled"] as const) {
    const { d, io } = rig(t);
    d.state.data.threads["fake:o/a#1"] = { state, rounds: 1, repo: "o/a" };
    open(io, "o/a#1", 1);
    io.events.push(item("o/a", 1, 3401, "stop"));
    await pass(d);
    assert.equal(stateOf(d, "o/a#1"), state, state);
    assert.deepEqual(transitions(io), [], state);
    assert.match(io.events.replies.at(-1)?.text ?? "", /Nothing is running for this .+, so there is nothing to stop\./, state);
  }
});

test("a retry of a blocked task is today's: a triage with a normal prepare", async (t) => {
  const { d, io, prompts } = rig(t);
  const calls = workspaceCalls(d, null);
  d.state.data.threads["fake:o/a#1"] = { state: "blocked", rounds: 1, repo: "o/a" };
  open(io, "o/a#1", 1);
  io.events.push(item("o/a", 1, 3501, "retry"));
  await pass(d);
  assert.equal(d.store.forThread("fake", "o/a#1")?.phase, "triaging");
  assert.deepEqual(calls.map((call) => call.resume), [undefined]);
  assert.doesNotMatch(prompts.at(-1)?.text ?? "", /stopped run/);
});
