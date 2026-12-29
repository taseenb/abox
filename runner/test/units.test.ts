/** Units: a repository or a project, the unit of an issue and of a run, its folders, cap and slots. */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { parseConfig, type AgentdConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { recoverSlots, recoverTrees } from "../src/daemon/recovery-slots.js";
import { RunStore } from "../src/daemon/runstore.js";
import { emptyState, StateStore, type ActiveRun, type DaemonState } from "../src/state.js";
import { membersOf, projectKey, projectOf, recordedUnit, repoUnit, unitCap, unitKeyOfRun, unitOf, unitOfRun, unitTimeoutMin, type Unit } from "../src/units.js";
import { cloneTree, projectSlotTree, slotTree } from "../src/workspace-proto.js";
import { testExternal } from "./fake-ports.js";

const config = (): AgentdConfig =>
  parseConfig({
    schema_version: 4,
    repos: [
      { slug: "acme/web", base: "main", max_parallel_runs: 2, timeout_min: 30 },
      { slug: "acme/api", base: "main", timeout_min: 45 },
      { slug: "other/Web", base: "dev" },
      { slug: "solo/tool", base: "main", max_parallel_runs: 3 },
    ],
    projects: [{ name: "shop", repos: ["acme/web", "acme/api", "other/web"], max_parallel_runs: 2 }],
  });

function run(runId: string, repo: string, slot: number, project?: string): ActiveRun {
  return { run_id: runId, source: "fake", thread: `${repo}#${runId}`, repo, phase: "building", slot, ...(project ? { project } : {}) } as unknown as ActiveRun;
}

function store(cfg: AgentdConfig, slots: number): { runs: RunStore; state: DaemonState } {
  const state = emptyState();
  const runs = new RunStore({ data: state, save: () => undefined });
  runs.slots = slots;
  runs.caps = unitCap;
  runs.unitOf = (slug) => unitOf(cfg, slug);
  return { runs, state };
}

// The folder rule's cases, shared with the Go reader (box.Config.MembersOf, sessionfolders_test.go) by
// cli/testdata/member-folders.json.
const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const folderCases = JSON.parse(readFileSync(join(root, "cli", "testdata", "member-folders.json"), "utf8")) as Array<{
  name: string;
  repos: string[];
  members: string[];
  folders: Array<[string, string]>;
}>;

test("a member's folder: the shared cases (cli/testdata/member-folders.json), as the Go reader's", () => {
  assert.ok(folderCases.length > 0);
  for (const entry of folderCases) {
    const cfg = parseConfig({ schema_version: 4, repos: entry.repos.map((slug) => ({ slug, base: "main" })) });
    const members = membersOf(cfg, { name: "p", repos: entry.members, max_parallel_runs: 1, timeout_min: 60 });
    assert.deepEqual(members.map((m) => [m.repo.slug, m.folder]), entry.folders, entry.name);
  }
});

test("a project's member: projectOf finds it in any case; a repository outside every project has none", () => {
  const cfg = config();
  assert.equal(projectOf(cfg, "ACME/web")?.name, "shop");
  assert.equal(projectOf(cfg, "solo/tool"), null);
});

test("a new issue's unit: its project's on a member, its repository's outside a project", () => {
  const cfg = config();
  const own = repoUnit(cfg, "acme/web");
  assert.equal(own.layout, "flat");
  assert.equal(own.key, "acme/web");
  assert.equal(unitCap(own), 2);
  assert.equal(unitTimeoutMin(own), 30);
  const shop = unitOf(cfg, "acme/web");
  assert.equal(shop.layout, "nested");
  assert.equal(shop.key, projectKey("shop"));
  assert.equal(unitCap(shop), 2);
  assert.equal(unitTimeoutMin(shop), 60, "the largest of its members' (other/Web's default)");
  assert.equal(unitOf(cfg, "solo/tool").key, "solo/tool");
  assert.equal(unitOf({ ...cfg, projects: [] }, "acme/web").key, "acme/web");
});

test("a run's unit: its project's when it carries one, else its repository's (a project gone: its own, cap 1)", () => {
  const cfg = config();
  assert.equal(unitOfRun(cfg, { repo: "acme/web" }).key, "acme/web");
  assert.equal(unitOfRun(cfg, { repo: "acme/web", project: "shop" }).key, "project:shop");
  assert.equal(unitKeyOfRun({ repo: "acme/web", project: "shop" }), "project:shop");
  const gone = unitOfRun(cfg, { repo: "acme/web", project: "gone" });
  assert.equal(gone.key, "project:gone");
  assert.equal(unitCap(gone), 1);
  assert.equal(gone.layout, "nested");
  assert.deepEqual(gone.members, []);
});

test("one unit: a lone repository is a flat unit of one, its folder \"\"; a project nested, its members in folders", () => {
  const cfg = config();
  const solo = unitOf(cfg, "solo/tool");
  assert.deepEqual(
    { name: solo.name, layout: solo.layout, key: solo.key, members: solo.members.map((m) => [m.repo.slug, m.folder]), cap: solo.cap },
    { name: "solo/tool", layout: "flat", key: "solo/tool", members: [["solo/tool", ""]], cap: 3 },
  );
  const shop = unitOf(cfg, "acme/api");
  assert.deepEqual(
    { name: shop.name, layout: shop.layout, key: shop.key, members: shop.members.map((m) => [m.repo.slug, m.folder]), cap: shop.cap },
    { name: "shop", layout: "nested", key: "project:shop", members: [["acme/web", "acme__web"], ["acme/api", "api"], ["other/Web", "other__Web"]], cap: 2 },
  );
  // a run's unit reads its recorded unit, else its project; a nested run's members are those its claim recorded
  const recorded = unitOfRun(cfg, { repo: "acme/web", unit: { name: "shop", layout: "nested" }, members: [{ repo: "acme/web", folder: "acme__web" }] });
  assert.equal(recorded.key, "project:shop");
  assert.deepEqual(recorded.members.map((m) => m.repo.slug), ["acme/web"]);
  assert.equal(unitKeyOfRun({ repo: "acme/web", unit: { name: "acme/web", layout: "flat" } }), "acme/web");
  assert.deepEqual(recordedUnit({ repo: "acme/web" }), { name: "acme/web", layout: "flat" });
  assert.deepEqual(recordedUnit({ repo: "acme/web", project: "shop" }), { name: "shop", layout: "nested" });
  assert.equal(recordedUnit({}), undefined);
});

test("slot trees: project.NAME@k and OWNER__REPO@k, slot 0 too; OWNER__REPO is the clone only", () => {
  assert.equal(projectSlotTree("shop", 0), "project.shop@0");
  assert.equal(projectSlotTree("shop", 2), "project.shop@2");
  assert.equal(slotTree("acme/web", 0), "acme__web@0");
  assert.equal(slotTree("acme/web", 1), "acme__web@1");
  assert.equal(cloneTree("acme/web"), "acme__web");
});

test("RunStore per unit: a project and its member admit up to their own caps, the box's slots bind both", () => {
  const cfg = config();
  const { runs } = store(cfg, 4);
  const shop: Unit = unitOf(cfg, "acme/web");
  const web: Unit = repoUnit(cfg, "acme/web");
  assert.equal(runs.freeSlot(shop), 0);
  runs.save(run("p0", "acme/web", 0, "shop"));
  assert.equal(runs.freeSlot(shop), 1, "a project's slot 0 held");
  assert.equal(runs.freeSlot(web), 0, "the repository's slot 0 is its own");
  assert.equal(runs.admission(web), null);
  runs.save(run("r0", "acme/web", 0));
  runs.save(run("p1", "acme/api", 1, "shop"));
  assert.equal(runs.admission(shop), "repo", "the project at its cap");
  assert.equal(runs.freeSlot(shop), null);
  assert.equal(runs.admission(web), null, "the member under its own cap");
  assert.equal(runs.freeSlot(web), 1);
  assert.equal(runs.admission("acme/web"), "repo", "a slug is the unit an issue on it starts in: the project's");
  runs.save(run("r1", "acme/web", 1));
  assert.equal(runs.admission(web), "repo");
  assert.equal(runs.admission("solo/tool"), "slots", "four runs hold the box's four slots");
  assert.deepEqual(runs.inUnit(web).map((r) => r.run_id), ["r0", "r1"]);
  assert.deepEqual(runs.inUnit(shop).map((r) => r.run_id), ["p0", "p1"]);
  assert.equal(runs.inRepo("acme/web").length, 3, "every run on the repository");
});

test("RunStore outside a project: a slug is its repository", () => {
  const cfg = { ...config(), projects: [] };
  const { runs } = store(cfg, 4);
  assert.equal(runs.cap("acme/web"), 2);
  assert.equal(runs.cap("not/configured"), 1);
  runs.save(run("r0", "acme/web", 0));
  runs.save(run("r1", "acme/web", 1));
  assert.equal(runs.admission("acme/web"), "repo");
  assert.equal(runs.admission("acme/api"), null);
});

test("ActiveRun.project round-trips through state.json; a record without it loads with none", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-units-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "state.json");
  const base = {
    run_id: "run-1", source: "github", thread: "acme/web#1", repo: "acme/web", title: "t", phase: "building", session_id: "ses_1",
    branch: "b", base: "main", change: null, started_at: "2026-11-01T10:00:00.000Z", timeout_at: "2026-11-01T11:00:00.000Z",
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false,
    verdict: null, resume_sent: false, wake_at: null,
  } as ActiveRun;
  const saved = new StateStore(file, () => undefined);
  saved.save({ ...emptyState(), runs: [{ ...base, project: "shop" }, { ...base, run_id: "run-2" }] });
  const loaded = new StateStore(file, () => undefined).load();
  assert.equal(loaded.runs[0]?.project, "shop");
  assert.equal("project" in (loaded.runs[1] ?? {}), false);
});

test("agentd's store reads the config live: an issue on a member is the project's task", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "abox-units-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const given = { paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") }, log: () => {}, now: () => 0, tuning: makeTuning() };
  const on = makeDeps(testExternal({ config: config(), ...given }));
  assert.equal(on.store.cap("solo/tool"), 3, "outside a project: the repository's own cap");
  on.store.save(run("p0", "acme/api", 0, "shop"));
  assert.equal(on.store.freeSlot("acme/web"), 1, "an issue on a member: the project's next slot");
  on.config = { ...on.config, projects: [] };
  assert.equal(on.store.freeSlot("acme/web"), 0, "a reload that drops the project: the repository's own");
});

test("a repository's slot recovery leaves a project's runs on it out: their slot k is the project's", async () => {
  const released: number[] = [];
  const runs = [run("p1", "acme/web", 1, "shop"), run("r0", "acme/web", 0)];
  const d = {
    config: config(),
    workspace: { slots: async () => ({ present: [0, 1], usable: [0, 1] }), release: async ({ slot }: { slot: number }) => void released.push(slot) },
    store: { list: () => runs },
    log: () => {},
  } as unknown as Deps;
  await recoverSlots(d, repoUnit(config(), config().repos[0]!.slug));
  assert.deepEqual(released, [1], "no repository run holds its slot 1");
});

test("a repository's slot recovery releases an unheld slot 0 like any (@0 is a worktree, never the clone)", async () => {
  const released: number[] = [];
  const runs = [run("r2", "acme/web", 2)];
  const d = {
    config: config(),
    workspace: { slots: async () => ({ present: [0, 1, 2], usable: [0, 1, 2] }), release: async ({ slot }: { slot: number }) => void released.push(slot) },
    store: { list: () => runs },
    log: () => {},
  } as unknown as Deps;
  await recoverSlots(d, repoUnit(config(), config().repos[0]!.slug));
  assert.deepEqual(released, [0, 1]);
});

test("project slot recovery: a slot no run holds is released and a held one kept", async () => {
  for (const [slot, want] of [
    [1, ["slots shop", "release shop 0", "release shop 2"]],
    [0, ["slots shop", "release shop 1", "release shop 2"]],
  ] as const) {
    const calls: string[] = [];
    const runs = [run("p1", "acme/web", slot, "shop")];
    const d = {
      config: config(),
      watchdog: { mark: () => {} },
      workspace: {
        slots: async () => ({ present: [0], usable: [0] }),
        release: async () => {},
        projectSlots: async ({ project }: { project: string }) => (calls.push(`slots ${project}`), { present: [0, 1, 2], usable: [0, 1, 2] }),
        projectRelease: async ({ project, slot }: { project: string; slot: number }) => void calls.push(`release ${project} ${slot}`),
      },
      store: { list: () => runs },
      log: () => {},
    } as unknown as Deps;
    await recoverTrees(d);
    assert.deepEqual(calls, want);
  }
});

test("a removed project's slots no run holds are released at the start; a held slot stays", async () => {
  const released: string[] = [];
  // gone: no run; held: its run holds slot 1; slots: one slot
  const present: Record<string, number[]> = { shop: [], gone: [0, 2], held: [0, 1], slots: [3] };
  const runs = [run("h1", "acme/web", 1, "held")];
  const d = {
    config: config(),
    watchdog: { mark: () => {} },
    workspace: {
      slots: async () => ({ present: [], usable: [] }),
      release: async () => {},
      projectSlots: async ({ project }: { project: string }) => ({ present: present[project] ?? [], usable: [] }),
      projectRelease: async ({ project, slot }: { project: string; slot: number }) => void released.push(`${project}@${slot}`),
      projectFolders: async () => ["gone", "held", "slots"],
    },
    store: { list: () => runs },
    log: () => {},
  } as unknown as Deps;
  await recoverTrees(d);
  assert.deepEqual(released, ["gone@0", "gone@2", "held@0", "slots@3"]);
});
