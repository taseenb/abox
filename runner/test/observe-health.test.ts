import assert from "node:assert/strict";
import { mkdirSync, readdirSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import { health, parseUnitShow, refusalsOf, trailSize, warningsOf } from "../src/observe/health.js";
import { Index } from "../src/observe/index.js";
import { boxMeta, live, overview, percentile } from "../src/observe/overview.js";
import type { HealthView } from "../src/observe/types.js";
import { NOW, R_DELIVERED, R_RUNNING } from "./ledger-fixture.js";
import { sampleState, type TestState } from "./observe-state.js";


const SHOW = (state: string, sub: string) => `ActiveState=${state}\nSubState=${sub}\nActiveEnterTimestamp=Tue 2026-11-03 09:00:00 UTC\n`;

function writeJson(path: string, value: unknown): void {
  mkdirSync(join(path, ".."), { recursive: true });
  writeFileSync(path, JSON.stringify(value));
}

type BoxFiles = { config: string; instance: string; paused: string };

async function withBox(work: (state: TestState, index: Index, files: BoxFiles) => void | Promise<void>): Promise<void> {
  const state = await sampleState();
  const index = new Index({ stateDir: state.stateDir, dir: state.own, now: () => NOW, minSyncMs: 0 });
  const files = { config: join(state.root, "config.json"), instance: join(state.root, "instance.json"), paused: join(state.root, "STANDBY") };
  writeJson(files.config, {
    schema_version: 4,
    admin_user: "admin",
    repos: [],
    mentions: { prefix: "/abox" },
    limits: { max_fix_loops: 2, max_cost_per_run_usd: 2, max_cost_per_day_usd: 15, trail_retention_days: 30, trail_max_mb: 1024 },
    extensions: { docker: {}, hindsight: { ports: { api: 8899, ui: 9999 } } },
  });
  writeJson(files.instance, { units: ["abox-agentd.service", "abox-opencode.service", "abox-web.service", "abox-hindsight.service"] });
  try {
    await work(state, index, files);
  } finally {
    index.close();
    state.cleanup();
  }
}

test("a systemctl show answer is read as unit state; an odd answer is unknown, not an error", () => {
  assert.deepEqual(parseUnitShow("abox-agentd.service", SHOW("active", "running")), {
    name: "abox-agentd.service",
    active_state: "active",
    sub_state: "running",
    since: "Tue 2026-11-03 09:00:00 UTC",
  });
  assert.equal(parseUnitShow("x", "").active_state, "unknown");
  assert.equal(parseUnitShow("x", "ActiveEnterTimestamp=n/a\nActiveState=inactive\n").since, null);
});

/** The warnings without the real disk's: the state directory is on this machine's disk, which may be nearly full. */
const hostFree = (warnings: string[]): string[] => warnings.filter((line) => !line.startsWith("The state directory's disk has "));

test("health: units from the manifest, pause flag, heartbeat age, phase, queue, models, disk, trails", () =>
  withBox(async (state, _index, files) => {
    writeJson(join(state.stateDir, "status.json"), {
      pid: 1,
      state: "running",
      runs: [
        { run_id: "r1", source: "github", thread: "acme/web#12", repo: "acme/web", phase: "building" },
        { run_id: "r2", source: "github", thread: "acme/api#7", repo: "acme/api", phase: "delivering" },
      ],
      heartbeat: "2026-11-03T11:59:40.000Z",
      queue_len: 2,
      trail_errors: 0,
      server: { url: "http://127.0.0.1:49380", version: "2.4.0", pid: 4242 },
      models: { lead: "deepseek/deepseek-flash" },
      unpriced_models: [],
    });
    const asked: string[] = [];
    const view = await health({
      stateDir: state.stateDir,
      configPath: files.config,
      pausedPath: files.paused,
      instancePath: files.instance,
      now: () => NOW,
      systemctl: async (unit) => {
        asked.push(unit);
        return SHOW("active", "running");
      },
    });
    assert.deepEqual(asked.sort(), ["abox-agentd.service", "abox-hindsight.service", "abox-opencode.service", "abox-web.service"]);
    assert.equal(view.units.length, 4);
    assert.equal(view.paused, false);
    assert.equal("standby_since" in view, false, "off standby: no standby_since");
    assert.equal(view.agentd.heartbeat_age_s, 20);
    assert.deepEqual(view.agentd.runs, [
      { source: "github", thread: "acme/web#12", repo: "acme/web", phase: "building" },
      { source: "github", thread: "acme/api#7", repo: "acme/api", phase: "delivering" },
    ]);
    assert.equal(view.queue_len, 2);
    assert.deepEqual(view.server, { url: "http://127.0.0.1:49380", version: "2.4.0", pid: 4242 });
    assert.ok((view.disk.free_bytes ?? 0) > 0);
    assert.ok(view.trails.files >= 2 && view.trails.bytes > 0);
    assert.equal(view.trails.max_bytes, 1024 * 1024 * 1024);
    assert.deepEqual(hostFree(view.warnings), []);
  }));

test("health: a failing systemctl, a stale heartbeat and the pause flag become warnings; the standby's start", () =>
  withBox(async (state, _index, files) => {
    writeJson(join(state.stateDir, "status.json"), {
      state: "idle",
      heartbeat: "2026-11-03T11:50:00.000Z",
      server: { url: "u", version: "2.4.0", pid: 1 },
      model_problem: "no usable model",
      trail_errors: 3,
      unpriced_models: ["deepseek/flash"],
      rate_limited_until: "2026-11-03T12:30:00.000Z",
      rate_limit_attempts: 2,
    });
    writeFileSync(files.paused, "");
    // when the standby began: the file's time
    utimesSync(files.paused, new Date("2026-11-03T07:00:00.000Z"), new Date("2026-11-03T07:00:00.000Z"));
    const view = await health({
      stateDir: state.stateDir,
      configPath: files.config,
      pausedPath: files.paused,
      instancePath: files.instance,
      now: () => NOW,
      systemctl: async (unit) => {
        if (unit === "abox-web.service") throw new Error("systemctl: not found");
        const failed = unit === "abox-opencode.service";
        return SHOW(failed ? "failed" : "active", failed ? "failed" : "running");
      },
    });
    assert.equal(view.paused, true);
    assert.equal(view.standby_since, "2026-11-03T07:00:00.000Z");
    assert.equal(view.units.find((u) => u.name === "abox-web.service")?.active_state, "unknown");
    const text = view.warnings.join("\n");
    assert.match(text, /abox-opencode\.service is failed/);
    assert.match(text, /abox-web\.service is unknown/);
    assert.match(text, /No usable model: no usable model/);
    assert.ok(!/Memory/.test(text), "the web says nothing of Memory: the doctor does");
    assert.match(text, /3 trail write errors since/);
    assert.match(text, /No price for deepseek\/flash/);
    assert.match(text, /rate limit/);
    assert.match(text, /on standby/);
    assert.ok(!/has not written a heartbeat/.test(text), "a paused daemon has no heartbeat to miss");
    assert.equal(view.rate_limit?.attempts, 2);
  }));

test("health: a paused agentd that has not checked the models shows the configuration's, said unchecked; a check's win", () =>
  withBox(async (state, _index, files) => {
    const harness = process.env.ABOX_HARNESS;
    process.env.ABOX_HARNESS = "opencode";
    try {
      writeJson(files.config, {
        schema_version: 4, admin_user: "admin", repos: [], mentions: { prefix: "/abox" },
        extensions: { opencode: { models: { default: "acme/big", roles: { triage: "acme/small" } } } },
      });
      writeJson(join(state.stateDir, "status.json"), { state: "paused", heartbeat: "2026-11-03T11:59:00.000Z", server: { url: "u", version: "unknown", pid: 0 } });
      const ask = () => health({ stateDir: state.stateDir, configPath: files.config, pausedPath: files.paused, instancePath: files.instance, now: () => NOW, systemctl: async () => SHOW("active", "running") });
      assert.deepEqual([(await ask()).models, (await ask()).models_unchecked], [null, undefined], "running: no check is no model information");
      writeFileSync(files.paused, "");
      const unchecked = await ask();
      assert.deepEqual(unchecked.models, { triage: "acme/small", lead: "acme/big", builder: "acme/big", reviewer: "acme/big", explorer: "acme/big" });
      assert.equal(unchecked.models_unchecked, true);
      writeJson(join(state.stateDir, "status.json"), { state: "paused", server: { url: "u", version: "2.4.1", pid: 9 }, models: { triage: "acme/small", lead: "acme/big", builder: "acme/big", reviewer: "acme/big" }, model_problem: null });
      const checked = await ask();
      assert.equal(checked.models_unchecked, undefined);
      assert.equal(checked.server.version, "2.4.1");
      writeJson(join(state.stateDir, "status.json"), { state: "paused", server: { url: "u", version: "2.4.1", pid: 9 }, model_problem: "model acme/big cannot be used" });
      assert.deepEqual([(await ask()).models, (await ask()).models_unchecked], [null, undefined], "a problem the check found stands alone");
    } finally {
      if (harness === undefined) delete process.env.ABOX_HARNESS;
      else process.env.ABOX_HARNESS = harness;
    }
  }));

test("health: a service its own timer starts rests as inactive (dead): it is neither listed nor a warning", () =>
  // abox-hindsight-backup.service is a oneshot the timer starts, so "inactive (dead)" is its healthy state
  withBox(async (state, _index, files) => {
    writeJson(files.instance, {
      units: ["abox-agentd.service", "abox-hindsight-backup.service", "abox-hindsight-backup.timer", "abox-web.service"],
    });
    const asked: string[] = [];
    const view = await health({
      stateDir: state.stateDir,
      configPath: files.config,
      pausedPath: files.paused,
      instancePath: files.instance,
      now: () => NOW,
      systemctl: async (unit) => {
        asked.push(unit);
        return unit === "abox-hindsight-backup.service" ? SHOW("inactive", "dead") : SHOW("active", "running");
      },
    });
    assert.deepEqual(
      view.units.map((u) => u.name),
      ["abox-agentd.service", "abox-web.service"],
    );
    assert.equal(asked.includes("abox-hindsight-backup.service"), false, "a service with a timer is not even asked about");
    assert.deepEqual(hostFree(view.warnings), []);
  }));

test("health and live: the restarts owed to the runs in flight, agentd's refused reload, and the path unit's oneshot left out like a timer's", () =>
  withBox(async (state, index, files) => {
    writeJson(files.instance, {
      units: ["abox-agentd.service", "abox-restart-owed.path", "abox-restart-owed.service", "abox-web.service"],
    });
    const runs = [
      { run_id: "a", source: "github", thread: "o/r#8", repo: "o/r", phase: "building" },
      { run_id: "b", source: "github", thread: "o/s#2", repo: "o/s", phase: "triaging" },
      { run_id: "c", source: "github", thread: "o/t#4", repo: "o/t", phase: "waiting" },
    ];
    const refused = "reload refused: /etc/abox/capacity.json is not valid JSON";
    const ask = async (owed: boolean): Promise<HealthView> => {
      writeJson(join(state.stateDir, "status.json"), {
        state: "running",
        heartbeat: new Date(NOW).toISOString(),
        runs,
        ...(owed ? { restart_owed: ["abox-opencode.service", "docker (agents)", 7], reload: { at: new Date(NOW).toISOString(), digest: "sha256:0", error: refused } } : {}),
      });
      return health({
        stateDir: state.stateDir,
        configPath: files.config,
        pausedPath: files.paused,
        instancePath: files.instance,
        now: () => NOW,
        systemctl: async (unit) => (unit === "abox-restart-owed.service" ? SHOW("inactive", "dead") : SHOW("active", "running")),
      });
    };
    const owed = await ask(true);
    assert.deepEqual(owed.units.map((u) => u.name), ["abox-agentd.service", "abox-web.service"]);
    assert.deepEqual(owed.restart_owed, ["abox-opencode.service", "docker (agents)"]);
    assert.equal(owed.reload_refused, refused);
    assert.deepEqual(hostFree(owed.warnings), [
      "restart owed: abox-opencode.service, docker (agents) (2 runs running): new runs wait.",
      `agentd: ${refused}; it keeps the values it had.`,
    ]);
    const liveOwed = live({ index, stateDir: state.stateDir }, null, 0);
    assert.deepEqual(liveOwed.restart_owed, ["abox-opencode.service", "docker (agents)"]);
    assert.equal(liveOwed.reload_refused, refused);

    const none = await ask(false);
    assert.equal("restart_owed" in none, false);
    assert.equal("reload_refused" in none, false);
    assert.deepEqual(hostFree(none.warnings), []);
    const liveNone = live({ index, stateDir: state.stateDir }, null, 0);
    assert.equal("restart_owed" in liveNone || "reload_refused" in liveNone, false);
  }));

test("health: agentd's refusals, each checked; none: absent", () => {
  const at = "2026-12-18T10:00:00.000Z";
  const refusals = [
    { at, person: "github:Bob", name: "bob", thread: "o/r#4", repo: "o/r" },
    { at, person: "", name: "x", thread: "o/r#5" },
    "junk",
    { at, person: "slack:U1", name: "u", thread: "C1/2" },
  ];
  assert.deepEqual(refusalsOf({ state: "idle", heartbeat: at, server: { url: null, version: null, pid: null }, refusals } as never), {
    refusals: [
      { at, person: "github:Bob", name: "bob", thread: "o/r#4", repo: "o/r" },
      { at, person: "slack:U1", name: "u", thread: "C1/2" },
    ],
  });
  assert.deepEqual(refusalsOf(null), {});
});

test("health: a service without a timer that is inactive is still a warning", () =>
  withBox(async (state, _index, files) => {
    writeJson(files.instance, { units: ["abox-agentd.service", "abox-hindsight-backup.timer"] });
    const view = await health({
      stateDir: state.stateDir,
      configPath: files.config,
      pausedPath: files.paused,
      instancePath: files.instance,
      now: () => NOW,
      systemctl: async () => SHOW("inactive", "dead"),
    });
    assert.deepEqual(hostFree(view.warnings), ["abox-agentd.service is inactive (dead)."]);
  }));

test("health: a harness at rest (inactive while a TriggeredBy socket listens) is idle, no warning; its socket down, a warning", () =>
  withBox(async (state, _index, files) => {
    let socket = "active";
    const asked: string[] = [];
    const ask = () =>
      health({
        stateDir: state.stateDir,
        configPath: files.config,
        pausedPath: files.paused,
        instancePath: files.instance,
        harnessUnit: "abox-opencode.service",
        now: () => NOW,
        systemctl: async (unit) => {
          asked.push(unit);
          if (unit === "abox-opencode.service") return `${SHOW("inactive", "dead")}TriggeredBy=abox-opencode-agent-harness-1.socket\n`;
          if (unit === "abox-opencode-agent-harness-1.socket") return SHOW(socket, socket === "active" ? "listening" : "dead");
          return SHOW("active", "running");
        },
      });
    const units = (view: HealthView) => view.warnings.filter((w) => w.includes(".service"));
    const idle = await ask();
    assert.deepEqual(idle.units[0], { name: "abox-opencode.service", active_state: "inactive", sub_state: "dead", since: "Tue 2026-11-03 09:00:00 UTC", idle: true });
    assert.deepEqual(units(idle), []);
    assert.ok(asked.includes("abox-opencode-agent-harness-1.socket"), "its socket is asked of systemd");
    socket = "inactive";
    const down = await ask();
    assert.equal(down.units[0]?.idle, undefined);
    assert.deepEqual(hostFree(units(down)), ["abox-opencode.service is inactive (dead)."]);
  }));

test("health: models agentd checks at its idle harness's first run are the configuration's, said unchecked", () =>
  withBox(async (state, _index, files) => {
    writeJson(files.config, {
      schema_version: 4, admin_user: "admin", repos: [], mentions: { prefix: "/abox" },
      extensions: { opencode: { models: { default: "acme/big", roles: { triage: "acme/small" } } } },
    });
    const harness = process.env.ABOX_HARNESS;
    process.env.ABOX_HARNESS = "opencode";
    try {
      const configured = { triage: "acme/small", lead: "acme/big", builder: "acme/big", reviewer: "acme/big", explorer: "acme/big" };
      const ask = () => health({ stateDir: state.stateDir, configPath: files.config, pausedPath: files.paused, instancePath: files.instance, now: () => NOW, systemctl: async () => SHOW("active", "running") });
      writeJson(join(state.stateDir, "status.json"), { state: "running", models_unchecked: true, model_problem: null });
      const view = await ask();
      assert.deepEqual([view.models, view.models_unchecked, view.paused], [configured, true, false]);
      // a reload deferred after a check: the configuration's models, not the last check's
      writeJson(join(state.stateDir, "status.json"), { state: "running", models_unchecked: true, models: { triage: "old/one", lead: "old/one", builder: "old/one", reviewer: "old/one" }, model_problem: null });
      assert.deepEqual([(await ask()).models, (await ask()).models_unchecked], [configured, true]);
    } finally {
      if (harness === undefined) delete process.env.ABOX_HARNESS;
      else process.env.ABOX_HARNESS = harness;
    }
  }));

test("health: no status.json, no manifest and no config is a degraded answer, never an exception", async () => {
  const view = await health({
    stateDir: "/nonexistent/state",
    configPath: "/nonexistent/config.json",
    pausedPath: "/nonexistent/PAUSED",
    instancePath: "/nonexistent/instance.json",
    now: () => NOW,
    systemctl: async () => {
      throw new Error("no systemd");
    },
  });
  assert.equal(view.agentd.state, "unknown");
  assert.equal(view.trails.max_bytes, null);
  assert.equal(view.units.length, 2, "the default units: agentd's and the web's (no harness named)");
});

test("warningsOf: a daemon that is silent while it should not be, and a nearly full disk", () => {
  const base: HealthView = {
    generated_at: "",
    units: [],
    paused: false,
    agentd: { state: "idle", heartbeat: "x", heartbeat_age_s: 200, runs: [], error: null },
    queue_len: null,
    rate_limit: null,
    server: { url: null, version: null, pid: null },
    disk: { free_bytes: 100 * 1024 * 1024, total_bytes: 10 * 1024 ** 3 },
    trails: { files: 0, bytes: 0, errors: null, max_bytes: null, oldest: null },
    models: null,
    model_problem: null,
    unpriced_models: [],
    warnings: [],
  };
  const text = warningsOf(base).join("\n");
  assert.match(text, /heartbeat for 200 seconds/);
  assert.match(text, /0\.1 GiB free/);
});

test("trailSize counts the runs' trails, their diffs' bytes too, and the oldest run as the prune ages it", async () => {
  const state = await sampleState();
  try {
    const dir = join(state.stateDir, "trails");
    writeFileSync(join(dir, "notes.txt"), "x".repeat(1000));
    const before = trailSize(state.stateDir);
    assert.equal(before.files, 2);
    assert.ok(before.bytes > 0 && before.bytes < 500_000);
    const [first, second] = readdirSync(dir).filter((name) => name.endsWith(".jsonl")).sort();
    const at = (iso: string) => new Date(iso);
    utimesSync(join(dir, first as string), at("2026-10-01T00:00:00Z"), at("2026-10-01T00:00:00Z"));
    utimesSync(join(dir, second as string), at("2026-10-05T00:00:00Z"), at("2026-10-05T00:00:00Z"));
    assert.equal(trailSize(state.stateDir).oldest, "2026-10-01T00:00:00.000Z");
    const diff = join(dir, (first as string).replace(/\.jsonl$/, ".diff"));
    writeFileSync(diff, "d".repeat(700));
    utimesSync(diff, at("2026-10-07T00:00:00Z"), at("2026-10-07T00:00:00Z"));
    const after = trailSize(state.stateDir);
    assert.deepEqual([after.files, after.bytes - before.bytes, after.oldest], [2, 700, "2026-10-05T00:00:00.000Z"]);
    writeFileSync(join(dir, "runs.jsonl"), "{}\n");
    assert.equal(trailSize(state.stateDir).files, 2, "the ledger's name is not a trail");
  } finally {
    state.cleanup();
  }
  assert.deepEqual(trailSize("/nonexistent"), { files: 0, bytes: 0, oldest: null });
});

test("percentile: nearest rank, null for nothing", () => {
  assert.equal(percentile([], 50), null);
  assert.equal(percentile([5], 90), 5);
  assert.equal(percentile([1, 2, 3, 4, 5, 6, 7, 8, 9, 10], 50), 5);
  assert.equal(percentile([1, 2, 3, 4, 5, 6, 7, 8, 9, 10], 90), 9);
});

test("overview: a fixed-length series with empty days filled, totals, percentiles, cost per model, classes, today's budget", () =>
  withBox((state, index, files) => {
    const view = overview({ index, stateDir: state.stateDir, configPath: files.config, now: () => NOW }, 7);
    assert.equal(view.days, 7);
    assert.equal(view.from, "2026-10-28");
    assert.equal(view.to, "2026-11-03");
    assert.deepEqual(
      view.series.map((d) => d.day),
      ["2026-10-28", "2026-10-29", "2026-10-30", "2026-10-31", "2026-11-01", "2026-11-02", "2026-11-03"],
    );
    assert.equal(view.series[0]?.runs, 0);
    assert.equal(view.totals.runs, 9);
    assert.equal(view.totals.delivered, 3);
    assert.equal(view.totals.blocked, 2);
    assert.ok(Math.abs(view.totals.cost_usd - (0.31 + 0.22 + 0.4 + 0.12 + 0.5 + 0.05)) < 1e-9);
    assert.equal(view.duration_s.p50, 181);
    assert.equal(view.duration_s.p90, 1200);
    assert.deepEqual(view.blocked_classes, [
      { class: "budget-run", count: 1 },
      { class: "tests", count: 1 },
    ]);
    assert.equal(view.retried, 1);
    const named = view.cost_by_model.filter((m) => m.model !== "(not itemised)");
    assert.deepEqual(named.map((m) => m.model).sort(), ["deepseek/deepseek-flash", "deepseek/flash"]);
    const rest = view.cost_by_model.find((m) => m.model === "(not itemised)");
    assert.ok(rest && rest.cost_usd > 0, "the blocked runs wrote a total and no session list");
    assert.deepEqual(view.today, { day: "2026-11-03", spend_usd: 0, budget_usd: 15 });
  }));

test("overview: today's spend is the daemon's own figure while its day is today", () =>
  withBox((state, index, files) => {
    writeJson(join(state.stateDir, "status.json"), { state: "idle", heartbeat: "x", spend_today_usd: 1.25, spend_day: "2026-11-03", budget_day_usd: 3 });
    assert.deepEqual(overview({ index, stateDir: state.stateDir, configPath: files.config, now: () => NOW }).today, { day: "2026-11-03", spend_usd: 1.25, budget_usd: 3 });
    writeJson(join(state.stateDir, "status.json"), { state: "idle", heartbeat: "x", spend_today_usd: 1.25, spend_day: "2026-11-02", budget_day_usd: 0 });
    const stale = overview({ index, stateDir: state.stateDir, configPath: files.config, now: () => NOW }).today;
    assert.equal(stale.spend_usd, 0, "a figure of another day is ignored");
    assert.equal(stale.budget_usd, null, "a budget of 0 is no cap");
  }));

test("overview: days are clamped to 1..90", () =>
  withBox((state, index, files) => {
    assert.equal(overview({ index, stateDir: state.stateDir, configPath: files.config, now: () => NOW }, 0).days, 1);
    assert.equal(overview({ index, stateDir: state.stateDir, configPath: files.config, now: () => NOW }, 5000).days, 90);
  }));

test("live: a run has its task's words, page, type and repositories, and the queue its next ones; what is no such thing is dropped", () =>
  withBox(async (state, index) => {
    const run = { source: "github", thread: "acme/web#12", repo: "acme/web" };
    writeJson(join(state.stateDir, "status.json"), {
      runs: [
        { ...run, run_id: R_RUNNING, project: "shop", repos: ["acme/web", "acme/api", 7], title: `Fix\u202e the\n  total ${"x".repeat(200)}`, type: "bug" },
        { ...run, run_id: "other", thread: "acme/web#9999", repos: "acme/web", title: "", type: "<b>" },
      ],
      queue: [{ ...run, thread: "acme/web#13", queued_at: "x", project: "shop" }, { source: "github" }, null, ...Array.from({ length: 30 }, () => run)],
    });
    const { runs, queue } = live({ index, stateDir: state.stateDir }, null, 0);
    assert.deepEqual([runs[0]?.repos, runs[0]?.type, runs[0]?.thread_url], [["acme/web", "acme/api"], "bug", "https://github.com/acme/web/issues/12"]);
    assert.match(runs[0]?.title ?? "", /^Fix the total x{65}…$/);
    assert.deepEqual([runs[1]?.repos, runs[1]?.type, runs[1]?.title, runs[1]?.thread_url], [undefined, null, null, null]);
    assert.deepEqual(queue[0], { ...run, thread: "acme/web#13", project: "shop" });
    assert.equal(queue.length, 14, "of the first 16, the two that are no entries are left out");
  }));

test("live: the runs in flight from status.json and the trail records after a sequence number", () =>
  withBox(async (state, index) => {
    assert.deepEqual(live({ index, stateDir: state.stateDir }, null, 0).runs, [], "no status.json: nothing running");
    writeJson(join(state.stateDir, "status.json"), {
      state: "running",
      runs: [
        { run_id: R_RUNNING, source: "github", thread: "acme/web#12", repo: "acme/web", phase: "building", change: null, started_at: "2026-11-03T11:00:00Z", cost_usd: 0.07, step: null },
        { run_id: "20261103T114000000Z-0000cafe", source: "github", thread: "acme/web#13", repo: "acme/web", phase: "triaging", change: null, started_at: "2026-11-03T11:40:00Z", cost_usd: 0.01, step: "starting building" },
        { run_id: "20261103T114500000Z-0000f00d", source: "github", thread: "acme/web#14", repo: "acme/web", phase: "building", change: null, started_at: "2026-11-03T11:45:00Z", cost_usd: 0.02, step: "dancing" },
        { run_id: "20261103T115000000Z-0000beef", source: "github", thread: "acme/api#7", repo: "acme/api", phase: "delivering", change: "acme/api#9", started_at: "2026-11-03T11:50:00Z", last_activity_at: "2026-11-03T11:58:30Z", cost_usd: 0.5, step: "delivering", review_rounds: 2 },
        { source: "github", thread: "acme/docs#3", repo: "acme/docs" },
      ],
      heartbeat: "x",
      updated_at: "2026-11-03T11:59:50.000Z",
    });
    const first = live({ index, stateDir: state.stateDir }, null, 0);
    assert.equal(first.runs.length, 4, "an entry without a run id is left out");
    assert.equal(first.runs[0]?.run_id, R_RUNNING);
    assert.equal(first.runs[0]?.phase, "building");
    assert.equal(first.runs[0]?.cost_usd, 0.07);
    assert.deepEqual(
      first.runs.slice(1, 3).map((run) => run.step),
      ["starting building", null],
      "a step's starting words pass through; a word status.json never says is dropped",
    );
    assert.deepEqual(first.runs[3], {
      run_id: "20261103T115000000Z-0000beef",
      source: "github",
      thread: "acme/api#7",
      repo: "acme/api",
      title: null,
      thread_url: null,
      type: null,
      phase: "delivering",
      change: "acme/api#9",
      started_at: "2026-11-03T11:50:00Z",
      last_activity_at: "2026-11-03T11:58:30Z",
      cost_usd: 0.5,
      step: "delivering",
      review_rounds: 2,
      waiting: null,
      slot: null,
      agents: [],
      agents_more: 0,
    });
    assert.equal(first.updated_at, "2026-11-03T11:59:50.000Z");
    assert.deepEqual(first.records, [], "the running run has no trail yet");

    const all = live({ index, stateDir: state.stateDir }, R_DELIVERED, 0);
    assert.ok(all.records.length > 10);
    assert.equal(all.after, Math.max(...all.records.map((r) => r.n)));
    const none = live({ index, stateDir: state.stateDir }, R_DELIVERED, all.after);
    assert.deepEqual(none.records, []);
    assert.equal(none.after, all.after);
    const some = live({ index, stateDir: state.stateDir }, R_DELIVERED, all.after - 3);
    assert.equal(some.records.length, 3);
  }));

test("box meta: the retention in force and the state of the index (the web adds the version, the port and the UI)", () =>
  withBox((_state, index, files) => {
    const view = boxMeta({ index, configPath: files.config });
    assert.deepEqual(view.retention, { trail_retention_days: 30, trail_max_mb: 1024 });
    assert.deepEqual(Object.keys(view.index).sort(), ["rebuilt", "runs", "trail_records", "version"]);
    assert.equal(view.index.runs, 9);
    assert.deepEqual(boxMeta({ index, configPath: "/nonexistent" }).retention, { trail_retention_days: null, trail_max_mb: null }, "no figure, no failure");
  }));
