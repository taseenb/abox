/**
 * The event source's cursor is the core's: the core passes the one it keeps (state.json's
 * `sources.NAME.cursor`) as `after` and stores the one the acknowledgement answers. On trigger@1's fake source: no item
 * twice, none lost, across a restart; an item the core refused is settled by its id, so the same id given again (a
 * source gives an edited issue body or review its old id) starts nothing. How GitHub's source reads bodies and reviews
 * from the cursor is its own test (extensions/github/test/source-bodies.test.ts). The acknowledgement's time is
 * kept beside the cursor; `skip` drops it, and the next pass asks with none, from the skip's time (`since`). A tick whose step ends on
 * standby reads nothing: the cursor holds for the skip. The skip's ask is made as standby ends, not at the
 * discovery's cadence, and the source's floor holds the asks after it.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { HostError } from "../src/contracts.js";
import { fromProvider } from "../src/contracts-http.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { passControl } from "../src/daemon/controlsock.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { startDaemon } from "../src/daemon/loop.js";
import { item, ports, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");

function scratch(t: { after: (fn: () => void) => void }): string {
  const dir = mkdtempSync(join(tmpdir(), "abox-cursor-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

const REPO = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });

/** An untrusted `/abox` on o/a#ISSUE, comment `id` (the core refuses and settles it: one reply a thread an hour). */
const stranger = (id: number, issue = 1) => item("o/a", issue, id, "please", { person: { id: `mallory${id}`, name: `mallory${id}` } });

function core(dir: string, events: ReturnType<typeof fakeEvents>, now: number | (() => number), paused = (): boolean => false): Deps {
  const io = ports();
  return makeDeps(testExternal({
    config: { repos: [REPO("o/a")], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["fake:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(events),
    bound: () => ({ host: "fake", sources: ["fake"] }),
    host: io.host,
    // what the loop's tick reads besides the source (the last test)
    server: { url: "http://127.0.0.1:1", version: "1", pid: 1 },
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    isPaused: paused,
    log: () => {},
    now: typeof now === "function" ? now : () => now,
    tuning: makeTuning({ tickMs: 10 }),
  }));
}

/** The `after` each poll of the source asked, in order, each once. */
const afters = (events: ReturnType<typeof fakeEvents>): unknown[] => [
  ...new Set(events.calls.filter((call) => call.op === "items").map((call) => call.arg.after)),
];

test("the core keeps the source's cursor: stored at the acknowledgement; a restart gives no item twice and loses none", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });

  const first = core(dir, events, NOW);
  await discoverMentions(first, first.config.repos);
  assert.equal(events.replies.length, 1, "the stranger refused once");
  assert.equal(first.state.data.sources?.fake?.cursor, "1", "stored after the acknowledgement");
  assert.ok(first.state.data.mentions.processed["fake:o/a#issue:11"], "settled");

  // a restart: a new core reads its cursor from state.json and asks from it
  events.push(stranger(12, 2));
  events.calls.length = 0;
  const second = core(dir, events, NOW + 60_000);
  await discoverMentions(second, second.config.repos);
  assert.equal(afters(events)[0], "1", "from the stored cursor");
  assert.equal(events.replies.length, 2, "the new one refused, the old one not again");
  assert.ok(second.state.data.mentions.processed["fake:o/a#issue:12"], "settled");
  assert.equal(second.state.data.sources?.fake?.cursor, "2");
  assert.equal(second.state.data.sources?.fake?.at, "2026-11-22T12:01:00.000Z", "the acknowledgement's time beside it");
});

test("skip: the cursor dropped and saved; the next pass asks with none, the backlog is never read, nothing replayed", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });
  const first = core(dir, events, NOW);
  await discoverMentions(first, first.config.repos);
  assert.deepEqual(first.state.data.sources?.fake, { cursor: "1", at: "2026-11-22T12:00:00.000Z" });
  // the backlog made on standby, then skipped through the control verb
  events.push(stranger(12, 2));
  events.push(stranger(13, 3));
  const skipped = first.control.hand({ verb: "skip", by: { via: "cli" } });
  await passControl(first, "all");
  assert.deepEqual(await skipped, { answer: "done", skipped: [{ source: "fake", at: "2026-11-22T12:00:00.000Z" }] });

  // GitHub's source asked with no `after` starts every repository from now (its baseline, source.ts): the fake from its newest
  const asked: unknown[] = [];
  const since: unknown[] = [];
  const items = events.items.bind(events);
  events.items = async (query: Parameters<typeof items>[0] & { since?: string } = {}) => {
    asked.push(query.after);
    since.push(query.since);
    return items(query.after === undefined ? { ...query, after: "3" } : query);
  };
  const later = core(dir, events, NOW + 60 * 60 * 1000);
  const kept = () => later.state.data.sources;
  assert.deepEqual(kept(), { fake: { since: "2026-11-22T12:00:00.000Z" } }, "saved without a cursor, the skip's time in its place");
  await discoverMentions(later, later.config.repos);
  assert.equal(asked[0], undefined, "asked with no cursor: the source baselines");
  assert.equal(since[0], "2026-11-22T12:00:00.000Z", "from the skip's time, after a restart too, not from the ask");
  assert.equal(events.replies.length, 1, "the backlog never read, the first not replayed");
  assert.deepEqual(kept()?.fake, { cursor: "3", at: "2026-11-22T13:00:00.000Z" }, "the new cursor, its time kept");
  // what comes after the skip is read
  events.push(stranger(14, 4));
  await discoverMentions(later, later.config.repos);
  assert.equal(events.replies.length, 2);
  assert.ok(later.state.data.mentions.processed["fake:o/a#issue:14"]);
  assert.deepEqual(since.slice(1).filter((at) => at !== undefined), [], "once: forgotten once a cursor is kept");
});

test("the skip's time is when it was asked, not when the loop took it: never later than the admin's command", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });
  const clock = { now: NOW };
  const d = core(dir, events, () => clock.now);
  await discoverMentions(d, d.config.repos);
  const skipped = d.control.hand({ verb: "skip", by: { via: "cli" } });
  // the loop takes it 5 s later (a tick's pass in flight)
  clock.now = NOW + 5_000;
  await passControl(d, "all");
  assert.equal((await skipped).answer, "done");
  assert.deepEqual(d.state.data.sources, { fake: { since: "2026-11-22T12:00:00.000Z" } }, "the request's time, not the pass's");
});

test("standby off --skip: the source is asked as standby ends, from the skip's moment; a mention right after is taken; its floor holds the next asks", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });
  let standby = true;
  let clock = NOW;
  const d = core(dir, events, NOW, () => standby);
  d.now = () => clock;
  // a tick every 3 s, the discovery's cadence far off: only the skip's ask reads the source before it
  d.tuning.tickMs = 3_000;
  d.tuning.discoveryEveryTicks = 1_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(d.state.data.sources?.fake?.cursor, "1");
  // the backlog made on standby
  events.push(stranger(12, 2));
  events.push(stranger(13, 3));
  let posted = 3;
  // GitHub's source asked with no `after` starts from now (its baseline, source.ts): the fake from its newest; a floor
  const daemon = startDaemon(d);
  const asks: Array<{ after: unknown; at: number }> = [];
  const items = events.items.bind(events);
  events.items = async (query: Parameters<typeof items>[0] = {}) => {
    if (query.limit !== 0) asks.push({ after: query.after, at: Date.now() });
    if (query.after !== undefined) return items(query);
    daemon.stop();
    return { ...(await items({ ...query, after: String(posted) })), next_ms: 60_000 };
  };
  const bounded = setTimeout(() => daemon.stop(), 8_000);

  const running = daemon.run();
  const skipped = d.control.hand({ verb: "skip", by: { via: "cli" } });
  assert.deepEqual(await skipped, { answer: "done", skipped: [{ source: "fake", at: "2026-11-22T12:00:00.000Z" }] });
  // standby ends a moment after the skip's answer (the CLI's next step), while the loop waits between ticks
  await new Promise((resolve) => setTimeout(resolve, 50));
  standby = false;
  const off = Date.now();
  await running;
  clearTimeout(bounded);
  assert.equal(asks.length, 1, "one ask after the skip");
  assert.equal(asks[0]?.after, undefined, "with no cursor: the source baselines");
  assert.ok(asks[0]!.at - off < 2_000, `asked ${asks[0]!.at - off} ms after standby ended, not a tick (3 s) or the cadence later`);
  assert.deepEqual(d.state.data.sources?.fake, { cursor: "3", at: "2026-11-22T12:00:00.000Z" }, "the ordinary pass: acknowledged, stored");
  assert.equal(events.replies.length, 1, "the backlog never read");

  // a mention posted right after the skip: the source's floor holds the next asks, then it is given and taken
  events.push(stranger(14, 4));
  posted = 4;
  clock = NOW + 30_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(asks.length, 1, "the floor (next_ms) holds the cadence's ask too");
  clock = NOW + 61_000;
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(asks.slice(1).map((ask) => ask.after), ["3"], "from the skip's cursor");
  assert.equal(events.replies.length, 2, "given and answered");
  assert.ok(d.state.data.mentions.processed["fake:o/a#issue:14"], "taken");
});

test("a tick whose step ends on standby stops there: no source read, nothing answered, the cursor holds", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });
  let standby = false;
  const d = core(dir, events, NOW, () => standby);
  // one slot: the tick awaits the run's step; standby goes on while it runs, then the step ends
  let release = (): void => {};
  d.steps.start("run-a", () => new Promise<void>((resolve) => (release = resolve)), "verifying");
  const daemon = startDaemon(d);
  const mark = d.watchdog.mark.bind(d.watchdog);
  d.watchdog.mark = (phase: string) => {
    if (phase === "waiting for a run's step") {
      standby = true;
      release();
    }
    if (phase === "tick 1") daemon.stop();
    mark(phase);
  };
  await daemon.run();
  assert.equal(standby, true, "the step ran across standby's start");
  assert.deepEqual(events.calls.filter((call) => call.op === "items"), [], "no source read");
  assert.equal(events.replies.length, 0, "nothing answered");
  assert.equal(d.state.data.sources?.fake, undefined, "the cursor did not move");
  assert.equal(d.state.data.mentions.processed["fake:o/a#issue:11"], undefined, "nothing settled: the item waits for the resume or the skip");
  assert.equal(JSON.parse(readFileSync(join(dir, "status.json"), "utf8")).state, "paused", "its status, as a paused tick's");
});

test("an item the core could not settle (its reply rate limited) is named again at the acknowledgement, and comes again", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(11)] });
  const d = core(dir, events, NOW);
  // the refusal's reply hits the source's rate limit: the item is not settled; the acknowledgement asks for it again
  const reply = events.reply.bind(events);
  events.reply = async () => {
    throw fromProvider(new HostError("rate", "slow down", { retry_after: 3600 }), "fake");
  };
  await discoverMentions(d, d.config.repos);
  assert.equal(d.backoff.rateLimitActive(), true);
  assert.equal(d.state.data.mentions.processed["fake:o/a#issue:11"], undefined);
  const acks = events.calls.filter((call) => call.op === "items" && call.arg.limit === 0);
  assert.deepEqual(acks.map((call) => call.arg.retry), [["o/a#issue:11"]], "named again (GitHub's source holds its since for it)");

  // after the window, the next pass is given it again and refuses it once
  events.reply = reply;
  const later = core(dir, events, NOW + 2 * 60 * 60 * 1000);
  await discoverMentions(later, later.config.repos);
  assert.equal(events.replies.length, 1, "refused once");
  assert.ok(later.state.data.mentions.processed["fake:o/a#issue:11"], "settled");
});

test("an untrusted author's item is refused once: the same id given again later (an edited body or review) starts nothing", async (t) => {
  const dir = scratch(t);
  const events = fakeEvents({ name: "fake", items: [stranger(7)] });
  const first = core(dir, events, NOW);
  await discoverMentions(first, first.config.repos);
  assert.equal(events.replies.length, 1, "refused once");
  assert.ok(first.state.data.mentions.processed["fake:o/a#issue:7"] !== undefined, "settled under its id");
  // past the refusal's hour, the source gives the same id again, its text edited: no second answer
  events.push({ ...stranger(7), text: "please, now" });
  const later = core(dir, events, NOW + 2 * 60 * 60 * 1000);
  await discoverMentions(later, later.config.repos);
  assert.equal(events.replies.length, 1, "the same id starts nothing");
});
