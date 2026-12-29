// Every engaged thread is read: past the first 200 names of `follow`, the core asks the source again for each further
// 200, from the same cursor and `follow_only` (their plain messages only), and takes what they give with the page. A
// box with 200 or fewer makes one ask.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import type { ItemsQuery } from "../src/contracts.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions } from "../src/daemon/discover.js";
import { item, ports, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

/** A core with `engaged` done tasks on o/a#1…N (#1 the least recently active) and the source's cursor kept. */
function core(t: { after: (fn: () => void) => void }, events: ReturnType<typeof fakeEvents>, engaged: number): Deps {
  const dir = mkdtempSync(join(tmpdir(), "abox-follow-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const d = makeDeps(testExternal({
    config: { repos: [REPO], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["fake:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(events),
    bound: () => ({ host: "fake", sources: ["fake"] }),
    host: ports().host,
    log: () => {},
    now: () => NOW,
    tuning: makeTuning({ tickMs: 10 }),
  }));
  for (let n = 1; n <= engaged; n++) {
    d.state.data.threads[`fake:o/a#${n}`] = { state: "done", rounds: 0, repo: "o/a", active: new Date(NOW - (engaged - n + 1) * 60_000).toISOString() };
  }
  d.state.data.sources = { fake: { cursor: "0", at: new Date(NOW).toISOString() } };
  return d;
}

/** The fake as a source that filters by `follow` (GitHub's does): a plain message only on a thread an ask follows. */
function following(events: ReturnType<typeof fakeEvents>): Array<ItemsQuery> {
  const asks: ItemsQuery[] = [];
  const items = events.items.bind(events);
  events.items = async (query: ItemsQuery = {}) => {
    if (query.limit !== 0) asks.push(query);
    const page = await items(query as Parameters<typeof items>[0]);
    return { ...page, items: page.items.filter((one) => one.kind !== "message" || (query.follow ?? []).includes(one.thread)) };
  };
  return asks;
}

const message = (issue: number, id: number) => item("o/a", issue, id, "and add a test", { kind: "message" });

test("250 engaged threads: a second ask, follow_only from the same cursor, reads a message on the oldest", async (t) => {
  const events = fakeEvents({ name: "fake", items: [message(1, 11), message(250, 12)] });
  const asks = following(events);
  const d = core(t, events, 250);
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(asks.map((ask) => [ask.after, ask.follow?.length, ask.follow_only]), [["0", 200, undefined], ["0", 50, true]]);
  assert.equal(asks[1]!.follow?.at(-1), "o/a#1", "the least recently active in the last ask");
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.inbox?.map((entry) => entry.item), ["o/a#issue:11"], "the oldest thread's message read");
  assert.deepEqual(d.state.data.threads["fake:o/a#250"]?.inbox?.map((entry) => entry.item), ["o/a#issue:12"]);
});

test("200 engaged threads: one ask", async (t) => {
  const events = fakeEvents({ name: "fake", items: [message(1, 11)] });
  const asks = following(events);
  const d = core(t, events, 200);
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(asks.map((ask) => [ask.after, ask.follow?.length, ask.follow_only]), [["0", 200, undefined]]);
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.inbox?.map((entry) => entry.item), ["o/a#issue:11"]);
});

test("no cursor yet (a first sight, `since` only) and 250 engaged threads: one ask, none follow_only from no cursor", async (t) => {
  const events = fakeEvents({ name: "fake", items: [message(1, 11)] });
  const asks = following(events);
  const d = core(t, events, 250);
  const since = new Date(NOW - 60_000).toISOString();
  d.state.data.sources = { fake: { since } };
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(asks.map((ask) => [ask.after, ask.since, ask.follow?.length, ask.follow_only]), [[undefined, since, 200, undefined]]);
});
