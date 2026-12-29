/**
 * Adaptive polling, on the contracts' fakes and a fake clock (no sleep): each repository is due at the
 * interval its fastest engaged thread asks (15 s for 5 minutes after the thread's clock restarted, 30 s until 15
 * minutes, then the idle rate, 60 s); an abox message a person may answer and a listed person's signal restart the
 * clock; a pass between the discovery's own asks a source only for the repositories due; an answer's `next_ms` holds
 * the source back.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { curveMs, dueRepos, noteAsked, repoIntervalMs } from "../src/daemon/polling.js";
import { dropThread, noteActive } from "../src/daemon/threads.js";
import { item, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-12-17T12:00:00Z");
const MIN = 60_000;
const repo = (slug: string): RepoConfig => ({ slug, base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 });
const A = repo("o/a");
const B = repo("o/b");

function rig(t: { after: (fn: () => void) => void }) {
  const dir = mkdtempSync(join(tmpdir(), "abox-polling-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const events = fakeEvents({ name: "a", login: "a-bot" });
  const clock = { now: NOW };
  const external = testExternal({
    config: { repos: [A, B], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["a:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(events),
    host: fakeRepoHost(),
    bound: () => ({ host: "a", sources: ["a"] }),
    isPaused: () => false,
    log: () => {},
    now: () => clock.now,
    // the production cadence: a 15 s tick, every 4th the discovery's own (60 s, the idle rate)
    tuning: makeTuning({ tickMs: 15_000, discoveryEveryTicks: 4 }),
  });
  const d = makeDeps(external);
  /** The repositories each poll (not an acknowledgement) asked for. */
  const polls = (): string[][] =>
    events.calls.filter((call) => call.op === "items" && (call.arg as { limit?: number }).limit !== 0).map((call) => (call.arg as { repos?: string[] }).repos ?? []);
  return { d, events, clock, polls };
}

/** An engaged thread (waiting) in `slug`, its clock restarted `ago` ms before now. */
function engaged(d: Deps, slug: string, number: number, ago: number | null): { source: string; thread: string } {
  const thread = `${slug}#${number}`;
  d.state.data.threads[`a:${thread}`] = { state: "waiting", rounds: 1, repo: slug, ...(ago !== null ? { active: new Date(d.now() - ago).toISOString() } : {}) };
  return { source: "a", thread };
}

test("the curve: 15 s for 5 minutes, 30 s until 15 minutes, then the idle rate; never slower than the idle rate", () => {
  assert.deepEqual([0, 4 * MIN, 5 * MIN, 14 * MIN, 15 * MIN, 60 * MIN].map((since) => curveMs(60_000, since)), [15_000, 15_000, 30_000, 30_000, 60_000, 60_000]);
  assert.equal(curveMs(25, 0), 25, "a faster idle rate (the tests' tick) is never slowed");
});

test("a repository is due at its fastest engaged thread's interval; an idle one at 60 s; a queued request engages", (t) => {
  const { d, clock } = rig(t);
  engaged(d, "o/a", 1, 0);
  assert.equal(repoIntervalMs(d, "o/a"), 15_000);
  assert.equal(repoIntervalMs(d, "o/b"), 60_000, "no engaged thread: the idle rate");
  clock.now += 5 * MIN;
  assert.equal(repoIntervalMs(d, "o/a"), 30_000);
  clock.now += 10 * MIN;
  assert.equal(repoIntervalMs(d, "o/a"), 60_000);
  // a thread that is not engaged (idle) does not speed its repository up, however recent its clock
  d.state.data.threads["a:o/b#2"] = { state: "idle", rounds: 0, repo: "o/b", active: new Date(clock.now).toISOString() };
  assert.equal(repoIntervalMs(d, "o/b"), 60_000);
  // a queued request engages its thread
  d.state.data.mentions.pending.push({ source: "a", thread: "o/b#2", repo: "o/b", item_thread: "o/b#2", queued_at: new Date(clock.now).toISOString() } as Deps["state"]["data"]["mentions"]["pending"][number]);
  assert.equal(repoIntervalMs(d, "o/b"), 15_000);
});

test("a paused, blocked, done or answering thread is read at the engaged curve; an idle or closed one is not", (t) => {
  const { d } = rig(t);
  const now = new Date(d.now()).toISOString();
  const at = (slug: string, record: Record<string, unknown>): void => {
    d.state.data.threads[`a:${slug}#1`] = { rounds: 0, repo: slug, active: now, ...record } as Deps["state"]["data"]["threads"][string];
  };
  for (const state of ["paused", "blocked", "done"]) {
    const slug = `o/${state}`;
    at(slug, { state });
    assert.equal(repoIntervalMs(d, slug), 15_000, `a ${state} thread engages its repository`);
  }
  at("o/answering", { state: "idle", explore: { state: "queued", repo: "o/answering", asked: [{ by: "alice", at: now, text: "why?" }], at: now, attempts: 0 } });
  assert.equal(repoIntervalMs(d, "o/answering"), 15_000, "a thread the explorer answers engages its repository");
  at("o/idle", { state: "idle" });
  assert.equal(repoIntervalMs(d, "o/idle"), 60_000, "an idle thread does not");
  at("o/closed", { state: "done", closed: now });
  assert.equal(repoIntervalMs(d, "o/closed"), 60_000, "a closed thread does not");
});

test("a reply a person may answer or a listed person's signal restarts the clock; the clock goes with the thread", async (t) => {
  const { d, events, clock } = rig(t);
  const at = engaged(d, "o/a", 1, 20 * MIN);
  assert.equal(repoIntervalMs(d, "o/a"), 60_000);
  noteActive(d, at);
  assert.equal(repoIntervalMs(d, "o/a"), 15_000, "the core's reply (questions) restarts it");
  clock.now += 16 * MIN;
  assert.equal(repoIntervalMs(d, "o/a"), 60_000);
  // a listed person's plain message on the thread (settled without action) restarts it; an unlisted one's does not
  events.push(item("o/a", 1, 9, "any news?", { kind: "message", person: { id: "mallory", name: "mallory" } }));
  await discoverMentions(d, [A, B]);
  assert.equal(repoIntervalMs(d, "o/a"), 60_000, "an unlisted person's message: no restart");
  events.push(item("o/a", 1, 10, "any news?", { kind: "message" }));
  await discoverMentions(d, [A, B]);
  assert.equal(repoIntervalMs(d, "o/a"), 15_000, "a listed person's message restarts it");
  dropThread(d, at);
  assert.equal(d.state.data.threads["a:o/a#1"], undefined, "dropped with the thread");
  // no record: no clock is made for a thread the core does not keep
  noteActive(d, { source: "a", thread: "o/a#5" });
  assert.equal(d.state.data.threads["a:o/a#5"], undefined);
});

test("a listed person's message on the agent's pull request restarts its issue's clock; one on another pull request changes nothing", async (t) => {
  const { d, events } = rig(t);
  const at = engaged(d, "o/a", 1, 20 * MIN);
  d.state.data.threads[`a:${at.thread}`]!.changes = [{ repo: "o/a", branch: "agent/issue-1-fix", change: "o/a#7" }];
  assert.equal(repoIntervalMs(d, "o/a"), 60_000);
  // a pull request no record holds: nothing restarts, no record is made for it
  events.push(item("o/a", 8, 11, "looks good", { kind: "message" }));
  await discoverMentions(d, [A, B]);
  assert.equal(repoIntervalMs(d, "o/a"), 60_000, "an unrelated pull request: no restart");
  assert.equal(d.state.data.threads["a:o/a#8"], undefined);
  // the agent's pull request (its thread the change's id): the issue's clock restarts, no record for the pull request
  events.push(item("o/a", 7, 12, "looks good", { kind: "message" }));
  await discoverMentions(d, [A, B]);
  assert.equal(repoIntervalMs(d, "o/a"), 15_000, "the agent's pull request restarts its issue's clock");
  assert.equal(d.state.data.threads["a:o/a#7"], undefined);
  assert.equal(events.calls.filter((call) => call.op === "context").length, 0, "never a source call for it");
  // a signal naming another repository is not that change's
  const record = d.state.data.threads[`a:${at.thread}`]!;
  delete record.active;
  noteActive(d, { source: "a", thread: "o/a#7", repo: "o/b" });
  assert.equal(record.active, undefined, "another repository: no restart");
});

test("between the discovery's passes a source is asked only for the repositories due; the discovery's own asks every one", async (t) => {
  const { d, clock, polls } = rig(t);
  engaged(d, "o/a", 1, 0);
  // the discovery's own pass: every repository
  assert.equal(await discoverMentions(d, [A, B]), true);
  assert.deepEqual(polls(), [["o/a", "o/b"]]);
  // 10 s on: nothing due (o/a's 15 s not passed, o/b idle): not asked
  clock.now += 10_000;
  assert.equal(await discoverMentions(d, [A, B], false), false);
  // 15 s on: o/a alone
  clock.now += 5_000;
  assert.equal(await discoverMentions(d, [A, B], false), true);
  assert.deepEqual(polls().at(-1), ["o/a"]);
  // an idle repository waits for the discovery's own pass, however long since its last ask
  clock.now += 5 * MIN;
  engaged(d, "o/a", 1, 20 * MIN);
  assert.equal(await discoverMentions(d, [A, B], false), false);
  assert.deepEqual(polls().length, 2);
  // a repository never asked waits for the discovery's own pass too
  assert.equal(dueRepos(d, "a", [repo("o/c")], false), null);
});

test("an answer's next_ms holds the source back, the discovery's own pass too; a read that failed clears it", async (t) => {
  const { d, events, clock, polls } = rig(t);
  const items = events.items;
  events.items = async (query) => ({ ...(await items(query)), ...(query?.limit === 0 ? {} : { next_ms: 40_000 }) });
  await discoverMentions(d, [A, B]);
  assert.deepEqual(dueRepos(d, "a", [A, B], true), null, "held back");
  clock.now += 39_000;
  assert.equal(await discoverMentions(d, [A, B]), false);
  assert.equal(polls().length, 1);
  clock.now += 1_000;
  assert.deepEqual(dueRepos(d, "a", [A, B], true), [A, B]);
  noteAsked(d, "a", ["o/a"], null);
  assert.deepEqual(dueRepos(d, "a", [A, B], true), [A, B], "no answer, no floor");
});
