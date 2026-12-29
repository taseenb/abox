/**
 * agentd's reload (SIGHUP): what the next tick reads again and swaps, what a run in flight keeps, a
 * refused file, and the digest abox compares (the shared vectors, cli/testdata/reload-digest-vectors.json).
 */
import "./isolate-host.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

import { readCapacity } from "../src/capacity.js";
import { parseConfig, resolveRoleModels, type AgentdConfig } from "../src/config.js";
import { admission } from "../src/daemon/admission.js";
import { models, repoFor } from "../src/daemon/context.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions, orderedRepos } from "../src/daemon/discover.js";
import { startDaemon } from "../src/daemon/loop.js";
import { startPending } from "../src/daemon/control-source.js";
import { storeCursor } from "../src/daemon/cursor.js";
import { reload } from "../src/daemon/reload.js";
import { writeBoxStatus } from "../src/daemon/status.js";
import type { ModelCheck } from "../src/modelcheck.js";
import { providersOf, type AgentdProviders } from "../src/providers.js";
import { readReload, reloadDigest, RELOAD_INPUTS, type ReloadInput, type ReloadPaths } from "../src/reloadinputs.js";
import type { ActiveRun } from "../src/state.js";
import { projectOf } from "../src/units.js";
import { agentdSrc, repoRoot, stopAll, waitFor } from "./e2e-harness.js";
import { sourcesOf, testExternal } from "./fake-ports.js";
import { fakeEvents } from "../../contracts/trigger@1/fake.ts";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const OLD = "2026-11-01T00:00:00.000Z";

interface Box {
  paths: Required<ReloadPaths>;
  d: Deps;
  logs: Array<Record<string, any>>;
  /** The model of each config the server was asked to check. */
  checked: string[];
  answer: (config: AgentdConfig) => ModelCheck;
  paused: boolean;
  /** What the last applied reload handed agentd's `Reloader.hold`; null: none yet. */
  held: AgentdProviders | null;
}

function configText(given: { repos?: string[]; limits?: Record<string, unknown>; model?: string; people?: unknown[] } = {}): string {
  return `${JSON.stringify({
    schema_version: 4,
    admin_user: "admin",
    people: given.people ?? [{ name: "alice", ids: ["fake:u"] }],
    repos: (given.repos ?? ["o/a", "o/b"]).map((slug) => ({ slug, base: "main" })),
    limits: given.limits ?? { max_parallel_runs: 1 },
    extensions: { opencode: { models: { default: given.model ?? "p/m1" } } },
  })}\n`;
}

const usable = (config: AgentdConfig): ModelCheck => ({ server: { version: "2.4.0", pid: 7, instance: "7" }, models: resolveRoleModels(config), problem: null, unpriced: false });

const unusable = (config: AgentdConfig): ModelCheck => ({
  server: { version: "2.4.0", pid: 7, instance: "7" },
  models: null,
  problem: { kind: "unusable", model: config.model, detail: `model mismatch: configured ${config.model}, resolved p/m1` },
  unpriced: false,
});

function scratch(t: { after: (fn: () => void) => void }, prefix: string): string {
  const dir = mkdtempSync(join(tmpdir(), prefix));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function writeInputs(paths: Required<ReloadPaths>): void {
  writeFileSync(paths.config, configText());
  writeFileSync(paths.capacity, JSON.stringify({ slots: 1 }));
  writeFileSync(paths.providerEnv, "ZAI_API_KEY\n");
}

function inputsIn(dir: string): Required<ReloadPaths> {
  return {
    config: join(dir, "config.json"),
    capacity: join(dir, "capacity.json"),
    providerEnv: join(dir, "provider-env"),
    providers: join(dir, "svc"),
  };
}

/** The providers' sockets a listing names (`SLUG/ID.sock` a line), each made as an empty file: the listing reads names. */
function writeProviders(dir: string, listing: string): void {
  for (const line of listing.split("\n").filter((l) => l !== "")) {
    mkdirSync(join(dir, line.split("/")[0]!), { recursive: true });
    writeFileSync(join(dir, line), "");
  }
}

/** A daemon as agentd.ts builds it from the files, with a fake server's model check and no GitHub. */
function box(t: { after: (fn: () => void) => void }): Box {
  const dir = scratch(t, "abox-reload-");
  const paths = inputsIn(dir);
  writeInputs(paths);
  const config = parseConfig(JSON.parse(readFileSync(paths.config, "utf8")));
  const b = { paths, logs: [], checked: [], answer: usable, paused: false, held: null } as unknown as Box;
  b.d = makeDeps(testExternal({
    config,
    paths: { stateDir: join(dir, "state"), workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    ledger: { appendEvent: () => {} },
    server: { url: "http://x", version: "2.4.0", pid: 7 },
    host: new Proxy({}, { get: () => async () => { throw new Error("no GitHub in this test"); } }),
    models: resolveRoleModels(config),
    modelProblem: null,
    modelKeys: [],
    capacity: { info: readCapacity(paths.capacity), headroom: null, refusal: null },
    isPaused: () => b.paused,
    reloader: {
      paths,
      checkModels: async (next: AgentdConfig) => {
        b.checked.push(next.model);
        return b.answer(next);
      },
      headroom: () => null,
      hold: (providers: AgentdProviders) => {
        b.held = providers;
      },
    },
    log: (event: Record<string, unknown>) => b.logs.push(event),
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10, discoveryEveryTicks: 1000 }),
  }));
  return b;
}

function run(runId: string, repo: string, session = `ses-${runId}`): ActiveRun {
  return { run_id: runId, repo, issue: 1, title: "t", phase: "building", slot: 0, session_id: session, cost_usd: 0, started_at: "2026-11-22T11:00:00Z" } as unknown as ActiveRun;
}

function status(d: Deps): Record<string, any> {
  return JSON.parse(readFileSync(join(d.paths.stateDir, "status.json"), "utf8"));
}

test("after SIGHUP the next tick reads the files again: a new max_parallel_runs admits one more at the next admission", async (t) => {
  const b = box(t);
  const { d } = b;
  b.paused = true; // the tick then does nothing else: no reconciliation, no GitHub
  d.store.save(run("r1", "o/a"));
  writeBoxStatus(d);
  assert.equal(status(d).reload, undefined, "before any reload");
  assert.equal(admission(d, "o/b"), "slots", "one slot, held");

  writeFileSync(b.paths.config, configText({ limits: { max_parallel_runs: 2, max_cost_per_day_usd: 30 } }));
  writeFileSync(b.paths.capacity, JSON.stringify({ slots: 2, computed: 4, limited_by: "cpu", override: 2 }));
  writeProviders(b.paths.providers, "repo-host-1/github.sock\ntrigger-1/github.sock\ntrigger-1/slack.sock\n");
  const daemon = startDaemon(d);
  daemon.reload();
  assert.equal(admission(d, "o/b"), "slots", "the signal alone changes nothing: the tick reads");
  await daemon.run({ once: true });

  assert.equal(admission(d, "o/b"), null, "the next admission has the second slot");
  assert.equal(d.config.limits.max_cost_per_day_usd, 30, "the day's cap of the next mention");
  const svc = b.paths.providers;
  assert.deepEqual(b.held, {
    host: { provider: "github", socket: join(svc, "repo-host-1", "github.sock") },
    sources: [
      { provider: "github", socket: join(svc, "trigger-1", "github.sock") },
      { provider: "slack", socket: join(svc, "trigger-1", "slack.sock") },
    ],
  }, "the providers listed at the reload");
  const written = status(d);
  assert.deepEqual(written.reload, { at: new Date(NOW).toISOString(), digest: readReload(b.paths).digest });
  assert.deepEqual(written.capacity.slots, 2);
  assert.ok(b.logs.some((event) => event.level === "info" && event.msg === "reloaded" && event.digest === written.reload.digest && event.slots === 2));
  assert.deepEqual(b.checked, ["p/m1"], "the server checks the models at every reload");
});

test("a contract's providers by id, each with its socket: a file not named ID.sock is left out, a missing folder is none", (t) => {
  const dir = scratch(t, "abox-providers-");
  writeProviders(dir, "trigger-1/slack.sock\ntrigger-1/github.sock\ntrigger-1/.sock\ntrigger-1/notes.txt\nrepo-host-1/github.sock\n");
  mkdirSync(join(dir, "memory-1"));
  assert.deepEqual(providersOf("trigger-1", dir), [
    { provider: "github", socket: join(dir, "trigger-1", "github.sock") },
    { provider: "slack", socket: join(dir, "trigger-1", "slack.sock") },
  ]);
  assert.deepEqual(providersOf("repo-host-1", dir), [{ provider: "github", socket: join(dir, "repo-host-1", "github.sock") }]);
  assert.deepEqual([providersOf("memory-1", dir), providersOf("nothing-1", dir), providersOf("trigger-1", join(dir, "missing"))], [[], [], []]);
});

test("a file that does not parse keeps every value in force and sets reload.error; agentd goes on", async (t) => {
  const b = box(t);
  const { d } = b;
  writeProviders(b.paths.providers, "repo-host-1/github.sock\n");
  await reload(d);
  const config = d.config;
  const held = b.held;
  assert.equal(held?.host?.provider, "github");
  writeProviders(b.paths.providers, "trigger-1/github.sock\n"); // a provider found beside a bad file is not held either
  b.checked.length = 0;
  writeFileSync(b.paths.capacity, JSON.stringify({ slots: 2 })); // a good change beside a bad file is not applied either

  const bad: Array<[keyof ReloadPaths, string, string]> = [
    ["config", '{"schema_version": 4,', `${b.paths.config}: `],
    ["config", configText({ limits: { max_parallel_runs: 99 } }), `${b.paths.config}: limits.max_parallel_runs must be "auto" or a whole number from 1 to 16`],
    ["capacity", "{", `${b.paths.capacity} is not valid JSON`],
  ];
  for (const [input, text, why] of bad) {
    const good = readFileSync(b.paths[input], "utf8");
    writeFileSync(b.paths[input], text);
    await reload(d);
    const line = status(d).reload;
    assert.ok(line.error.startsWith(`reload refused: ${why}`), line.error);
    if (!why.endsWith(": ")) assert.equal(line.error, `reload refused: ${why}`);
    assert.equal(line.digest, readReload(b.paths).digest, `${input}: the digest of the bytes it read`);
    assert.equal(d.config, config, `${input}: the config in force stays`);
    assert.equal(d.store.slots, 1, `${input}: so do the slots`);
    assert.equal(b.held, held, `${input}: and the providers`);
    assert.deepEqual(b.checked, [], `${input}: a refused reload checks nothing`);
    assert.deepEqual(b.logs.at(-1), { level: "error", msg: "reload refused: the values in force stay", error: line.error.slice("reload refused: ".length), digest: line.digest });
    writeFileSync(b.paths[input], good);
  }

  await reload(d);
  assert.equal(status(d).reload.error, undefined, "fixed: applied, and the error is gone");
  assert.equal(d.store.slots, 2);
});

test("a changed model is checked by the server again: one it cannot use is the model problem, one that does not answer holds new runs", async (t) => {
  const b = box(t);
  const { d } = b;
  writeFileSync(b.paths.config, configText({ model: "p/m2" }));
  b.answer = unusable;
  await reload(d);
  assert.deepEqual(b.checked, ["p/m2"]);
  assert.equal(d.models, null);
  assert.deepEqual(d.modelProblem, { kind: "unusable", model: "p/m2", detail: "model mismatch: configured p/m2, resolved p/m1" });
  assert.match(status(d).model_problem, /^model p\/m2 cannot be used \(model mismatch/);
  assert.equal(status(d).reload.error, undefined, "the files were applied: the problem is the model's");
  assert.ok(b.logs.some((event) => event.level === "warn" && event.msg === "the box cannot start model work"));

  // the server does not answer (it may be starting): the models stay as they were, new runs wait, the next tick asks
  b.answer = () => {
    throw new Error("connect ECONNREFUSED 127.0.0.1:49380");
  };
  writeFileSync(b.paths.config, configText({ model: "p/m3" }));
  await reload(d);
  assert.equal(d.reload.checkOwed, true);
  assert.equal(d.modelProblem?.kind, "unusable");
  assert.equal(admission(d, "o/a"), "restart-owed");
  b.answer = usable;
  b.paused = true;
  await startDaemon(d).run({ once: true });
  assert.deepEqual(b.checked, ["p/m2", "p/m3", "p/m3"], "asked again at the next tick, with no reload");
  assert.equal(d.reload.checkOwed, false);
  assert.equal(d.modelProblem, null);
  assert.equal(models(d, { run_id: "new" }).lead.id, "m3");
  assert.equal(admission(d, "o/a"), null);
});

test("a run in flight keeps its session and the models it had; a run after the reload has the new ones", async (t) => {
  const b = box(t);
  const { d } = b;
  const inFlight = run("r1", "o/a", "ses-1");
  d.store.save(inFlight);
  writeFileSync(b.paths.config, configText({ model: "p/m2" }));
  await reload(d);
  assert.equal(d.store.get("r1")?.session_id, "ses-1", "its session stays (the fake has no runtime: nothing was interrupted)");
  assert.equal(d.store.get("r1")?.phase, "building");
  assert.equal(models(d, inFlight).lead.id, "m1", "its next session (the build, a correction) has the models it started with");
  assert.equal(models(d, { run_id: "r2" }).lead.id, "m2");

  // the next model cannot be used: the run in flight still has its models, nothing new has any
  b.answer = unusable;
  writeFileSync(b.paths.config, configText({ model: "p/m3" }));
  await reload(d);
  assert.equal(models(d, inFlight).lead.id, "m1");
  assert.throws(() => models(d, { run_id: "r2" }), /no usable model/);

  d.store.clear("r1");
  await reload(d);
  assert.equal(d.reload.runModels.size, 0, "an ended run's models go at the next reload");
});

test("a run on another harness keeps that harness's models across a reload, not the default's", async (t) => {
  const b = box(t);
  const { d } = b;
  d.defaultHarness = "opencode";
  d.config = { ...d.config, harnesses: { "claude-code": { model: "q/c1", small_model: "q/c1", roles: {} } } };
  const onClaude = { ...run("r1", "o/a", "ses-1"), harness: "claude-code" };
  d.store.save(onClaude);
  assert.equal(models(d, onClaude).lead.id, "c1", "its harness's models");
  // the configuration read again holds no more of Claude's options: the run in flight keeps those it had
  writeFileSync(b.paths.config, configText({ model: "p/m2" }));
  await reload(d);
  assert.equal(models(d, onClaude).lead.id, "c1");
  assert.equal(models(d, { run_id: "r2" }).lead.id, "m2", "a run on the default has its new models");
});

test("an added repository is discovered from its first poll on; a removed one starts nothing new while its run finishes", async (t) => {
  const b = box(t);
  const { d } = b;
  // the core keeps the source's cursor and names the configured repositories at each poll; how a source starts a
  // repository it sees first (GitHub's: from now, an old since dropped) is its own test (extensions/github/test/adapters.test.ts)
  storeCursor(d.state.data, "fake", "3", "2026-11-22T12:00:00.000Z");
  const events = fakeEvents({ name: "fake" });
  d.sources = sourcesOf(events);
  d.bound = () => ({ host: "fake", sources: ["fake"] });
  // what the pass's polls asked (an acknowledgement and a page ask the same), each once
  const polls = (): Array<{ after: unknown; repos: unknown }> => {
    const asked = events.calls.filter((call) => call.op === "items").map((call) => JSON.stringify({ after: call.arg.after, repos: call.arg.repos }));
    events.calls.length = 0;
    return [...new Set(asked)].map((text) => JSON.parse(text) as { after: unknown; repos: unknown });
  };
  await discoverMentions(d, orderedRepos(d));
  assert.deepEqual(polls(), [{ after: "3", repos: ["o/a", "o/b"] }], "before: the core's cursor, its two repositories");
  d.store.save(run("r1", "o/b"));
  d.state.data.mentions.pending = [
    { source: "fake", thread: "o/b#9", repo: "o/b", item: "o/b#issue:90", item_thread: "o/b#9", ref: "90", reply_to: "issue:9", author: "u", message: "", queued_at: OLD },
  ];
  writeFileSync(b.paths.config, configText({ repos: ["o/a", "o/c", "o/d"] }));
  await reload(d);

  assert.deepEqual(orderedRepos(d).map((repo) => repo.slug), ["o/a", "o/c", "o/d"], "o/b is not discovered");
  assert.equal(repoFor(d, "o/b")?.enabled, false, "its run in flight still finds its repository, so it finishes");
  const reloaded = b.logs.find((event) => event.msg === "reloaded");
  assert.deepEqual([reloaded?.repos_added, reloaded?.repos_removed], [["o/c", "o/d"], ["o/b"]]);

  // the next discovery names o/a, o/c and o/d from the same cursor: o/b is no longer configured
  await discoverMentions(d, orderedRepos(d));
  assert.deepEqual(polls(), [{ after: "3", repos: ["o/a", "o/c", "o/d"] }]);
  assert.equal(d.state.data.sources?.fake?.cursor, "3", "the core keeps the cursor the source answered");

  // the removed repository's queued mention never starts: it waits behind the run, then is dropped (no GitHub call)
  await startPending(d);
  assert.equal(d.state.data.mentions.pending.length, 1);
  d.store.clear("r1");
  await startPending(d);
  assert.equal(d.state.data.mentions.pending.length, 0);
  await reload(d);
  assert.equal(repoFor(d, "o/b"), undefined, "gone once its runs ended");
});

test("a removed project's entry and its members' stay while a run of it is in flight, and no new task starts in it", async (t) => {
  const b = box(t);
  const { d } = b;
  const withShop = { ...JSON.parse(configText()), projects: [{ name: "shop", repos: ["o/a", "o/b"] }] };
  writeFileSync(b.paths.config, `${JSON.stringify(withShop)}\n`);
  await reload(d);
  assert.deepEqual(d.config.projects.map((project) => project.name), ["shop"]);
  d.store.save({ ...run("r1", "o/a"), project: "shop" } as ActiveRun);
  writeFileSync(b.paths.config, configText({ repos: ["o/a"] }));
  await reload(d);
  assert.deepEqual(d.config.projects.map((project) => [project.name, project.draining]), [["shop", true]]);
  assert.equal(repoFor(d, "o/b")?.enabled, false, "its member o/b stays for the run, disabled");
  assert.equal(repoFor(d, "o/a")?.enabled, true);
  assert.equal(projectOf(d.config, "o/a"), null, "an issue on o/a starts no task in the draining project");
  d.store.clear("r1");
  await reload(d);
  assert.deepEqual(d.config.projects, [], "gone once its run ended");
  assert.equal(repoFor(d, "o/b"), undefined);
});

test("a person taken off the people list loses the starts and the messages that wait; another's stay", async (t) => {
  const b = box(t);
  const { d } = b;
  const people = (...names: string[]) => names.map((name) => ({ name, ids: [`fake:${name}-id`] }));
  writeFileSync(b.paths.config, configText({ people: people("alice", "bob") }));
  await reload(d);
  const start = (by: string, n: number) => ({ item: `i${n}`, author: by, by: `${by}-id`, message: "go", source: "fake", thread: `o/a#${n}`, repo: "o/a", item_thread: `o/a#${n}`, queued_at: "2026-11-22T11:00:00.000Z" });
  d.state.data.mentions.pending = [start("bob", 1), start("alice", 2)];
  const said = (by: string) => ({ by: `${by}-id`, at: "2026-11-22T11:00:00.000Z", text: "hello", item: by, reply_to: "x", got: "2026-11-22T11:00:00.000Z" });
  Object.assign(d.state.data.threads, {
    "fake:o/a#1": { repo: "o/a", rounds: 0, state: "queued", queued_from: "review" },
    "fake:o/a#2": { repo: "o/a", rounds: 0, state: "queued", queued_from: "idle" },
    "fake:o/a#3": { repo: "o/a", rounds: 0, state: "review", inbox: [said("bob"), said("alice")] },
  });
  await reload(d);
  assert.equal(d.state.data.mentions.pending.length, 2, "both listed: nothing goes");
  writeFileSync(b.paths.config, configText({ people: people("alice") }));
  await reload(d);
  const { threads, mentions } = d.state.data;
  assert.deepEqual(mentions.pending.map((entry) => entry.author), ["alice"]);
  assert.deepEqual([threads["fake:o/a#1"]?.state, threads["fake:o/a#2"]?.state], ["review", "queued"], "back to the state it left");
  assert.deepEqual(threads["fake:o/a#3"]?.inbox?.map((message) => message.by), ["alice-id"]);
  // the list now fixes alice to account 1: what account 2 asked goes; account 1's stays, and one kept with no account
  d.state.data.mentions.pending = [{ ...start("alice", 1), account: "1" }, { ...start("alice", 2), account: "2" }, start("alice", 4)];
  threads["fake:o/a#3"]!.inbox = [{ ...said("alice"), account: "2" }, { ...said("alice"), account: "1" }];
  writeFileSync(b.paths.config, configText({ people: [{ name: "alice", ids: ["fake:alice-id#1"] }] }));
  await reload(d);
  assert.deepEqual(d.state.data.mentions.pending.map((entry) => entry.item), ["i1", "i4"]);
  assert.deepEqual(d.state.data.threads["fake:o/a#3"]?.inbox?.map((message) => message.account), ["1"]);
});

test("a removed project's slots are released at the reload once no run of it is left, never while it drains", async (t) => {
  const b = box(t);
  const { d } = b;
  const released: string[] = [];
  d.workspace = {
    projectSlots: async () => ({ present: released.length > 0 ? [] : [1], usable: [] }),
    projectRelease: async ({ project, slot }: { project: string; slot: number }) => void released.push(`${project}@${slot}`),
  } as unknown as Deps["workspace"];
  const withShop = { ...JSON.parse(configText()), projects: [{ name: "shop", repos: ["o/a", "o/b"] }] };
  writeFileSync(b.paths.config, `${JSON.stringify(withShop)}\n`);
  await reload(d);
  d.store.save({ ...run("r1", "o/a"), project: "shop" } as ActiveRun);
  writeFileSync(b.paths.config, configText({ repos: ["o/a"] }));
  await reload(d);
  assert.deepEqual(released, [], "draining: a run of it is in flight");
  d.store.clear("r1");
  await reload(d);
  assert.deepEqual(released, ["shop@1"]);
});

test("a project changed under a run: a member the run holds keeps its entry, disabled, until the run ends", async (t) => {
  const b = box(t);
  const { d } = b;
  const withShop = { ...JSON.parse(configText()), projects: [{ name: "shop", repos: ["o/a", "o/b"] }] };
  writeFileSync(b.paths.config, `${JSON.stringify(withShop)}\n`);
  await reload(d);
  const members = [
    { repo: "o/a", folder: "a" },
    { repo: "o/b", folder: "b" },
  ];
  d.store.save({ ...run("r1", "o/a"), project: "shop", members } as ActiveRun);
  // o/b leaves the project and the box; the project stays
  const changed = { ...JSON.parse(configText({ repos: ["o/a"] })), projects: [{ name: "shop", repos: ["o/a"] }] };
  writeFileSync(b.paths.config, `${JSON.stringify(changed)}\n`);
  await reload(d);
  assert.deepEqual(d.config.projects.map((project) => [project.name, project.repos, project.draining]), [["shop", ["o/a"], undefined]]);
  assert.equal(repoFor(d, "o/b")?.enabled, false, "the member the run holds stays for it, disabled");
  d.store.clear("r1");
  await reload(d);
  assert.equal(repoFor(d, "o/b"), undefined, "gone once its run ended");
});

const VECTORS_FILE = fileURLToPath(new URL("../../cli/testdata/reload-digest-vectors.json", import.meta.url));

interface Vector {
  name: string;
  files: Partial<Record<ReloadInput, string>>;
  digest: string;
}

test("the digest is the documented byte stream", () => {
  assert.deepEqual([...RELOAD_INPUTS], ["config", "capacity", "provider-env", "providers"]);
  const stream = Buffer.concat([
    Buffer.from("config\n3\né\n\n", "utf8"),
    Buffer.from("capacity\n-\n"),
    Buffer.from("provider-env\n0\n\n"),
    Buffer.from("providers\n-\n"),
  ]);
  const files = { config: Buffer.from("é\n", "utf8"), capacity: null, "provider-env": Buffer.alloc(0), providers: null };
  assert.equal(reloadDigest(files), `sha256:${createHash("sha256").update(stream).digest("hex")}`);
});

test("the shared digest vectors: the files agentd reads hash to the recorded digests (ABOX_GOLDEN_UPDATE=1 rewrites)", (t) => {
  const doc = JSON.parse(readFileSync(VECTORS_FILE, "utf8")) as { about: string; cases: Vector[] };
  assert.ok(doc.cases.length >= 6, `only ${doc.cases.length} vectors`);
  const dir = scratch(t, "abox-reload-vectors-");
  const wrong: string[] = [];
  doc.cases.forEach((vector, n) => {
    const home = join(dir, String(n));
    mkdirSync(home);
    const paths = inputsIn(home);
    const fileOf: Record<Exclude<ReloadInput, "providers">, string> = { config: paths.config, capacity: paths.capacity, "provider-env": paths.providerEnv };
    for (const [input, text] of Object.entries(vector.files)) {
      if (input === "providers") writeProviders(paths.providers, text);
      else writeFileSync(fileOf[input as Exclude<ReloadInput, "providers">], text, "utf8");
    }
    const digest = readReload(paths).digest;
    if (process.env.ABOX_GOLDEN_UPDATE === "1") vector.digest = digest;
    else if (digest !== vector.digest) wrong.push(`${vector.name}: got ${digest}, recorded ${vector.digest}`);
  });
  if (process.env.ABOX_GOLDEN_UPDATE === "1") writeFileSync(VECTORS_FILE, `${JSON.stringify(doc, null, 2)}\n`);
  assert.deepEqual(wrong, []);
  assert.equal(new Set(doc.cases.map((vector) => vector.digest)).size, doc.cases.length, "every case hashes apart");
});

test("SIGHUP through the unit's launcher does not end agentd: paused at its start, it answers each reload with the digest, a refused one too", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-reload-hup-"));
  const paths = inputsIn(dir);
  writeInputs(paths);
  writeFileSync(join(dir, "STANDBY"), "");
  const state = join(dir, "state");
  // the launcher takes agentd.lock with flock, which a Mac has not: a stand-in that holds nothing
  const bin = join(dir, "bin");
  mkdirSync(bin);
  writeFileSync(join(bin, "flock"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  // bin/agentd-wrapper as abox-agentd.service runs it, from another working directory: it execs node with tsx's loader,
  // so the launcher's process is agentd's own (systemd's MAINPID gets the reload's SIGHUP)
  const child = spawn("/bin/sh", [join(repoRoot, "bin", "agentd-wrapper")], {
    cwd: dir,
    env: {
      PATH: `${bin}:${process.env.PATH}`,
      ABOX_TREE: repoRoot,
      ABOX_AGENTD_ENTRY: agentdSrc,
      HOME: dir,
      ABOX_INSTANCE: process.env.ABOX_INSTANCE,
      ABOX_AGENTD_STATE: state,
      ABOX_AGENTD_CONFIG: paths.config,
      ABOX_HARNESS: "opencode",
      ABOX_CAPACITY_FILE: paths.capacity,
      ABOX_PROVIDER_ENV: paths.providerEnv,
      ABOX_SVC_DIR: paths.providers,
      ABOX_AGENTD_STANDBY: join(dir, "STANDBY"),
      ABOX_AGENTD_TICK_MS: "20",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  t.after(async () => {
    await stopAll([child]);
    rmSync(dir, { recursive: true, force: true });
  });
  let out = "";
  child.stdout?.on("data", (chunk) => (out += String(chunk)));
  child.stderr?.on("data", (chunk) => (out += String(chunk)));
  const read = (): Record<string, any> => {
    try {
      return JSON.parse(readFileSync(join(state, "status.json"), "utf8"));
    } catch {
      return {};
    }
  };
  const alive = (): boolean => child.exitCode === null && child.signalCode === null;

  await waitFor(() => read().state === "paused" || !alive(), 30_000);
  assert.ok(alive(), out);
  assert.equal(read().pid, child.pid, "the launcher's process is agentd's own: the signal goes to it");
  assert.equal(read().reload, undefined, "before any reload");

  child.kill("SIGHUP");
  const digest = readReload(paths).digest;
  await waitFor(() => read().reload?.digest === digest || !alive(), 10_000);
  assert.ok(alive(), `agentd ended on SIGHUP: ${out}`);
  assert.equal(read().reload.error, undefined);

  writeFileSync(paths.config, "{");
  child.kill("SIGHUP");
  await waitFor(() => typeof read().reload?.error === "string" || !alive(), 10_000);
  assert.ok(alive(), `agentd ended on a refused reload: ${out}`);
  assert.ok(read().reload.error.startsWith(`reload refused: ${paths.config}: `), read().reload.error);
  assert.equal(read().reload.digest, readReload(paths).digest);
  // the status file can be read before the log line arrives through the pipe
  await waitFor(() => /reload refused/.test(out) || !alive(), 10_000);
  assert.match(out,/"msg":"reload refused: the values in force stay"/);

  const exited = new Promise<number | string | null>((resolve) => child.once("exit", (code, signal) => resolve(code ?? signal)));
  child.kill("SIGTERM");
  assert.equal(await exited, 0, "a stop is still a stop");
});
