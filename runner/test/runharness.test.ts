/**
 * The run's harness (daemon/runharness.ts): the task's `harness=`, else the repository's, else its project's,
 * else the default; a new run records it and its pricing (another harness's from its check at the admission); a run's
 * models are its harness's, kept across a reload. The whole path on two harness fakes: e2e-contracts-harness.test.ts.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { AgentRuntime } from "../src/contracts.js";
import { modelsOf } from "../src/daemon/context.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { harnessModels, startedOn } from "../src/daemon/harnesses.js";
import { harnessOfWork, installedHarnesses, noteTaskHarness, taskHarness, triggerHarness } from "../src/daemon/runharness.js";
import { validateThreads } from "../src/state-threads.js";
import { modelRefusal } from "../src/modelcheck.js";
import { harnessRefusalText } from "../src/override.js";
import { parseHarness } from "../src/grammar.js";
import type { ActiveRun } from "../src/state.js";
import { sourcesOf, testExternal } from "./fake-ports.js";

const A: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const B: RepoConfig = { ...A, slug: "o/b" };
const C: RepoConfig = { ...A, slug: "o/c" };
const AT = { source: "a", thread: "o/a#1" };

/** A harness answering `health` and `models` (no problem, `unpriced` the refs it cannot price); calls noted. */
function harness(calls: string[], unpriced: string[] = []): AgentRuntime {
  return {
    health: async () => ({ status: "ok", harness: "x", version: "1", instance: "1", ready: true, problems: [] }),
    models: async (body: { roles: Record<string, string> }) => {
      calls.push(Object.values(body.roles).join(" "));
      return { problems: [], unpriced };
    },
  } as unknown as AgentRuntime;
}

/** OpenCode the default (`p/m`), Claude installed (alias `claude`, `q/n`); o/b and o/c a project. */
function rig(t: { after: (fn: () => void) => void }, given: { claude?: Record<string, unknown> | null; unpriced?: string[] } = {}): { d: Deps; calls: string[] } {
  const dir = mkdtempSync(join(tmpdir(), "abox-runharness-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const calls: string[] = [];
  const claude = given.claude === null ? {} : { harnesses: { "claude-code": { model: "q/n", small_model: "q/n", roles: {}, ...given.claude } } };
  const d = makeDeps(
    testExternal({
      config: {
        repos: [A, B, C],
        projects: [{ name: "p", repos: ["o/b", "o/c"], max_parallel_runs: 1, timeout_min: 60, harness: "claude-code" }],
        limits: { max_fix_loops: 3, max_cost_per_run_usd: 0, max_cost_per_day_usd: 0, trail_retention_days: 30, trail_max_mb: 0 },
        mentions: { prefix: "/abox" },
        model: "p/m",
        small_model: "p/m",
        roles: {},
        providerEnv: [],
        ...claude,
      } as unknown as AgentdConfig,
      paths: { stateDir: join(dir, "state"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
      sources: sourcesOf(fakeEvents({ name: "a" })),
      host: fakeRepoHost(),
      runtime: harness(calls),
      defaultHarness: "opencode",
      runtimeOf: (id: string) => (id === "claude-code" ? harness(calls, given.unpriced) : assert.fail(id)),
      installed: [{ id: "opencode", alias: "opencode" }, { id: "claude-code", alias: "claude" }],
      models: { triage: { providerID: "p", id: "m" }, lead: { providerID: "p", id: "m" }, builder: { providerID: "p", id: "m" }, reviewer: { providerID: "p", id: "m" }, explorer: { providerID: "p", id: "m" } },
      modelProblem: null,
      log: () => {},
      now: () => Date.now(),
      tuning: makeTuning({ tickMs: 1 }),
    }),
  );
  return { d, calls };
}

test("harness= on the command's line: an id or alias, once, of a fixed form; text below never counts", () => {
  assert.deepEqual(parseHarness("harness=claude fix it"), { kind: "set", word: "claude" });
  assert.deepEqual(parseHarness("fix it model=p/x harness=claude-code"), { kind: "set", word: "claude-code" });
  assert.deepEqual(parseHarness("fix it\nharness=claude"), { kind: "none" });
  assert.deepEqual(parseHarness("myharness=claude"), { kind: "none" }, "a key is a whole token");
  for (const bad of ["harness=", "harness=Claude", "harness=a_b", "harness=-a", `harness=${"a".repeat(65)}`]) {
    assert.equal(parseHarness(bad).kind, "refused", bad);
  }
  assert.deepEqual(parseHarness("harness=a harness=b"), { kind: "refused", text: "Give `harness=` once." });
  assert.match(harnessRefusalText("Give `harness=` once.", "/abox"), /Nothing was started; comment `\/abox` again/);
});

test("the installed harnesses: ABOX_HARNESSES's, the default always among them", () => {
  assert.deepEqual(installedHarnesses({ defaultHarness: "opencode" }), [{ id: "opencode", alias: "opencode" }]);
  assert.deepEqual(installedHarnesses({ defaultHarness: "opencode", installed: [{ id: "claude-code", alias: "claude" }] }).map((h) => h.id), ["opencode", "claude-code"]);
  assert.deepEqual(installedHarnesses({}), [], "an unnamed default and none installed");
});

test("the task's word, else the repository's, else the project's, else the default", async (t) => {
  const { d, calls } = rig(t);
  const of = async (repo: RepoConfig, message: string | null, at = AT): Promise<string> => {
    const chosen = await harnessOfWork(d, repo, at, message);
    assert.equal(chosen.kind, "ok", JSON.stringify(chosen));
    return chosen.kind === "ok" ? chosen.id : "";
  };
  assert.equal(await of(A, "fix it"), "opencode", "no word: the default");
  assert.deepEqual(calls, [], "the default's models are agentd's own check");
  assert.equal(await of(A, "harness=claude fix it"), "claude-code", "the alias");
  assert.equal(calls.length, 1, "another harness's models asked of it at the admission");
  assert.equal(await of({ ...A, harness: "claude-code" }, "fix it"), "claude-code", "the repository's");
  assert.equal(await of({ ...A, harness: "claude-code" }, "harness=opencode fix it"), "opencode", "the task's word wins");
  assert.equal(await of(B, "fix it", { source: "a", thread: "o/b#1" }), "claude-code", "the project's, for its member");
  assert.equal(await of({ ...B, harness: "opencode" }, "fix it", { source: "a", thread: "o/b#1" }), "opencode", "the repository's wins over its project's");
  assert.equal(await of(A, null), "opencode", "an admin's retry names none");
});

test("refused, with the fix: not installed, no model, the default's model problem only for a run on it", async (t) => {
  const { d } = rig(t, { claude: null });
  const refused = async (repo: RepoConfig, message: string | null): Promise<{ text: string; reason: string }> => {
    const chosen = await harnessOfWork(d, repo, AT, message);
    assert.equal(chosen.kind, "refused");
    return chosen as { text: string; reason: string };
  };
  assert.match((await refused(A, "harness=nope go")).text, /The harness `nope` is not installed on this box, so nothing was started/);
  const gone = await refused({ ...A, harness: "gone" }, "go");
  assert.match(gone.text, /`sudo abox ext add gone`, or names another for the repository/);
  assert.equal(gone.reason, "the harness gone is not installed (sudo abox ext add gone)");
  const none = await refused(A, "harness=claude go");
  assert.match(none.text, /No model is configured for the harness `claude-code`.*`sudo abox model set --harness claude-code default PROVIDER\/MODEL`/s);
  assert.equal(none.reason, "no model is configured for the harness claude-code");
  d.modelProblem = { kind: "no-model" };
  d.models = null;
  assert.equal((await refused(A, "go")).text, modelRefusal({ kind: "no-model" }, "/abox"), "the default's");
  assert.equal((await refused(A, null)).reason, "no model is configured");
});

test("another harness's run: its models, its pricing from its check, recorded on the trigger and the run", async (t) => {
  const { d } = rig(t, { unpriced: ["q/n"] });
  const chosen = await harnessOfWork(d, A, AT, "harness=claude go");
  assert.equal(chosen.kind, "ok");
  if (chosen.kind !== "ok") return;
  assert.deepEqual(chosen.lead, { providerID: "q", id: "n" });
  const trigger = triggerHarness(d, chosen);
  assert.deepEqual(trigger, { harness: "claude-code" });
  assert.deepEqual(startedOn(d, trigger), { harness: "claude-code", models_unpriced: true }, "its check said unpriced");
  assert.deepEqual(startedOn(d, {}), { harness: "opencode" }, "the default's");
  assert.deepEqual(triggerHarness(d, { ...chosen, id: "opencode" }), {}, "the default is not written on the trigger");

  assert.equal(harnessModels(d, "claude-code")?.lead.id, "n");
  assert.equal(harnessModels(d, "opencode")?.lead.id, "m");
  assert.equal(harnessModels(d, "nope"), null);
  const run = { run_id: "r1", harness: "claude-code" } as ActiveRun;
  assert.equal(modelsOf(d, run)?.triage.id, "n", "triage on its harness's models");
  assert.equal(modelsOf(d, { ...run, trigger: { override: "q/big" } as ActiveRun["trigger"] })?.lead.id, "big", "its override's lead");
  assert.equal(modelsOf(d, { run_id: "r2" } as ActiveRun)?.lead.id, "m", "a run that names none: the default's");
});

test("taskHarness: its run's, else the record's, else the repository's, else the project's, else the default", (t) => {
  const { d } = rig(t);
  const PB = { source: "a", thread: "o/b#1" };
  assert.equal(taskHarness(d, AT, A), "opencode", "nothing named: the default");
  assert.equal(taskHarness(d, AT, undefined), "opencode", "no repository known: the default");
  assert.equal(taskHarness(d, PB, B), "claude-code", "the project's, for its member");
  assert.equal(taskHarness(d, PB, { ...B, harness: "opencode" }), "opencode", "the repository's wins over its project's, as for a run");
  assert.equal(taskHarness(d, AT, { ...A, harness: "claude-code" }), "claude-code", "the repository's");
  d.state.data.threads["a:o/a#1"] = { state: "waiting", rounds: 1, harness: "claude-code" };
  assert.equal(taskHarness(d, AT, A), "claude-code", "the record's: the harness its last run started on");
  const run = { run_id: "r1", source: "a", thread: "o/a#1", repo: "o/a" } as ActiveRun;
  const stub = (found: ActiveRun | null) => Object.assign(d.store, { forThread: () => found });
  stub(run);
  assert.equal(taskHarness(d, AT, { ...A, harness: "claude-code" }), "opencode", "a run on the default: the run's, over all");
  stub({ ...run, harness: "claude-code" });
  assert.equal(taskHarness(d, AT, A), "claude-code", "its run's");
  d.state.data.threads["a:o/a#1"] = { state: "working", rounds: 1 };
  noteTaskHarness(d, { ...run, harness: "claude-code" });
  assert.equal(d.state.data.threads["a:o/a#1"]?.harness, "claude-code", "a run's start keeps its harness on the record");
  noteTaskHarness(d, run);
  assert.equal(d.state.data.threads["a:o/a#1"]?.harness, "opencode", "a run on the default records the default");
  stub(null);
  assert.equal(taskHarness(d, AT, { ...A, harness: "claude-code" }), "opencode", "the run ended: the record's, over the repository's");
});

test("the record's harness is read at load when it has a harness's form, else dropped", () => {
  const threads = validateThreads({ "a:o/a#1": { state: "idle", rounds: 0, harness: "claude-code" }, "a:o/a#2": { state: "idle", rounds: 0, harness: "Claude Code" },
    "a:o/a#3": { state: "idle", rounds: 0, harness: 7 }, "a:o/a#4": { state: "idle", rounds: 0 } });
  assert.equal(threads["a:o/a#1"]?.harness, "claude-code");
  for (const key of ["a:o/a#2", "a:o/a#3", "a:o/a#4"]) assert.equal(threads[key]?.harness, undefined, key);
});
