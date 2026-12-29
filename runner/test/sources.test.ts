/**
 * Several event sources, on the contracts' fakes alone: each bound trigger@1 provider is read in its own pass, in
 * provider-id order, with its own cursor, acknowledgement and back-off window; `mentions.processed` and the refusals'
 * throttle are keyed by source. No real wait: the clock is the test's.
 */
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import { fakeRepoHost } from "../../contracts/repo-host@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { HostError, type ItemsQuery } from "../src/contracts.js";
import { fromProvider, httpTriggerSource, providerOf } from "../src/contracts-http.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discover, discoverMentions, pruneClosedThreads } from "../src/daemon/discover.js";
import { checkContexts, type RunContext } from "../src/daemon/contexts.js";
import type { ActiveRun, StatusDoc } from "../src/state.js";
import { wordsOfStatus } from "../src/observe/overview.js";
import { checkedWords, readHealth } from "../src/daemon/health.js";
import { refusedText, seedFailed } from "../src/daemon/refused.js";
import { startDaemon } from "../src/daemon/loop.js";
import { sourcesStatus } from "../src/daemon/status.js";
import { item, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const BASE_MS = 60_000;
const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };
const STRANGER = { person: { id: "m", name: "mallory" } };

/**
 * Two sources, `a` (the repo host's provider too, as GitHub serves both) and `b`, and the order their items are asked;
 * `extra`: the `External` fields a test gives besides (a git port, a log, the secrets).
 */
function rig(t: { after: (fn: () => void) => void }, extra: Record<string, unknown> = {}) {
  const dir = mkdtempSync(join(tmpdir(), "abox-sources-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const a = fakeEvents({ name: "a", login: "a-bot" });
  const b = fakeEvents({ name: "b", login: "b-bot" });
  const host = fakeRepoHost();
  const asked: string[] = [];
  for (const source of [a, b]) {
    const items = source.items;
    source.items = async (query) => {
      asked.push(`${source.name} ${query?.limit === 0 ? "ack" : "items"}`);
      return items(query);
    };
  }
  const clock = { now: NOW };
  const external = testExternal({
    config: { repos: [REPO], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["a:alice", "b:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    // b before a in the map: a pass goes by the providers' id order, not the map's
    sources: sourcesOf(b, a),
    host,
    bound: () => ({ host: "a", sources: ["a", "b"] }),
    isPaused: () => false,
    log: () => {},
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10, rateLimitBaseMs: BASE_MS }),
    // a one-tick run prunes the trails
    trailWriter: { pump: async () => {}, errors: 0, dir: join(dir, "trails") },
    ...extra,
  });
  return { d: makeDeps(external), a, b, host, asked, clock };
}

const pass = async (d: Deps): Promise<void> => {
  await discoverMentions(d, d.config.repos);
};

test("two sources are read in one pass, each acknowledged with its own cursor; the same id and thread in both are two items", async (t) => {
  const { d, a, b, asked } = rig(t);
  // both sources name their item and its thread alike: each is its own source's
  a.push(item("o/a", 1, 7, "hi", STRANGER));
  b.push(item("o/a", 1, 7, "hi", STRANGER));
  b.push(item("o/a", 2, 8, "and", STRANGER));

  await pass(d);

  assert.deepEqual(asked, ["a items", "a ack", "b items", "b ack"], "in provider-id order, each pass whole");
  const at = new Date(NOW).toISOString();
  assert.deepEqual(d.state.data.sources, { a: { cursor: "1", at }, b: { cursor: "2", at } }, "each acknowledgement's answer kept for its source, with its time");
  assert.deepEqual([a.replies.length, b.replies.length], [1, 2], "each refused on its own thread, once per person per source's thread");
  assert.deepEqual(Object.keys(d.state.data.mentions.processed).sort(), ["a:o/a#issue:7", "b:o/a#issue:7", "b:o/a#issue:8"]);
  assert.deepEqual((d.state.data.mentions.told ?? []).map((told) => [told.thread, told.person]).sort(), [["a:o/a#1", "a:m"], ["b:o/a#1", "b:m"], ["b:o/a#2", "b:m"]]);

  // given again (the boundary item): each source's settled id is dropped, the other source's alike id is not its
  a.push(item("o/a", 1, 7, "hi", STRANGER));
  await pass(d);
  assert.equal(a.replies.length, 1, "dropped: settled already");
});

test("a rate limit from source b stops b's pass only: the next pass reads a, and b again once its window is over", async (t) => {
  const { d, a, b, asked, clock } = rig(t);
  const items = b.items;
  let limited = true;
  // as contracts-http.ts names the provider of each error its client builds
  b.items = async (query) => {
    if (limited) {
      asked.push("b items");
      throw fromProvider(new HostError("rate", "slow down"), "b");
    }
    return items(query);
  };
  a.push(item("o/a", 1, 1, "", STRANGER));
  b.push(item("o/a", 1, 1, "", STRANGER));
  await pass(d);
  assert.deepEqual(asked, ["a items", "a ack", "b items"]);
  assert.deepEqual([d.backoff.rateLimitActive(), d.backoff.rateLimitActive("b"), d.backoff.sourceWaits("a")], [false, true, false]);
  await readHealth(d);
  assert.deepEqual(sourcesStatus(d), {
    sources: { a: { state: "ok", auth: "token", login: "a-bot", repos: {} }, b: { state: "rate-limited", login: "b-bot" } },
    repo_host: { name: "a", auth: "token", state: "ok" },
  }, "b's own window; the repo host's and a's untouched");

  asked.length = 0;
  a.push(item("o/a", 3, 3, "", STRANGER));
  clock.now += BASE_MS - 1;
  await pass(d);
  assert.deepEqual(asked, ["a items", "a ack"], "b is not asked within its window");
  assert.equal(a.replies.length, 2, "a's item is settled");

  asked.length = 0;
  limited = false;
  clock.now += 2;
  await pass(d);
  assert.deepEqual(asked, ["a items", "a ack", "b items", "b ack"], "b is asked again once its window is over");
  assert.equal(b.replies.length, 1, "b's item comes again and is settled");
  d.backoff.hostAnswered();
  assert.equal(d.backoff.rateLimitActive("b"), false);
});

test("a page whose items are not a list (the seam's check) fails b's pass alone: logged, no back-off, asked again next pass", async (t) => {
  const { d, a, b, asked } = rig(t);
  const logs: Array<Record<string, unknown>> = [];
  d.log = (event) => void logs.push(event);
  // b's provider answers its page with `items` an object, through agentd's own client (contracts-http.ts)
  const socket = join(mkdtempSync("/tmp/abox-src-"), "b.sock");
  const server = createServer((req, res) => {
    req.resume();
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ items: {}, cursor: "9" }));
  });
  t.after(() => {
    server.close();
    rmSync(join(socket, ".."), { recursive: true, force: true });
  });
  await new Promise<void>((resolve) => server.listen(socket, resolve));
  const client = httpTriggerSource({ name: "b", socket });
  b.items = async (query) => {
    asked.push("b items");
    return client.items(query as ItemsQuery);
  };
  a.push(item("o/a", 1, 1, "", STRANGER));
  await pass(d);
  assert.deepEqual(asked, ["a items", "a ack", "b items"], "a's pass whole, b's ends at its page");
  assert.deepEqual(
    logs.filter((line) => line.msg === "could not read the work items"),
    [{ level: "error", msg: "could not read the work items", source: "b", error: "trigger@1 items: the answer's `items` is not an array" }],
  );
  assert.deepEqual([d.backoff.sourceWaits("b"), d.state.data.sources?.b], [false, undefined], "no window, b's cursor not moved");
  asked.length = 0;
  await pass(d);
  assert.deepEqual(asked, ["a items", "a ack", "b items"], "b is asked again at the next pass");
});

test("a rate limit from the repo host (its provider's, or a git failure's) stops every source's pass", async (t) => {
  const { d, a, b, host, asked, clock } = rig(t);
  const changes = host.changes;
  // a failure no client names (a git command's): the repo host's
  host.changes = async () => {
    throw new HostError("rate", "git fetch failed (exit 128): remote: API rate limit exceeded");
  };
  a.push(item("o/a", 1, 1, "", STRANGER));
  b.push(item("o/a", 1, 1, "", STRANGER));
  await discover(d);
  assert.deepEqual([a.calls.map((c) => c.op), b.calls.map((c) => c.op)], [["prepare"], ["prepare"]], "each channel made ready, then the host's limit: no items read");
  assert.equal(d.backoff.rateLimitActive(), true);
  await pass(d);
  assert.deepEqual(asked, [], "no source is read during the repo host's back-off");

  // its own client's error names its provider, the repo host's: the same window
  host.changes = changes;
  clock.now += BASE_MS + 1;
  d.backoff.hostAnswered();
  const items = a.items;
  a.items = async () => {
    throw fromProvider(new HostError("rate", "slow down"), "a");
  };
  await pass(d);
  assert.equal(d.backoff.rateLimitActive(), true, "a is the repo host's provider: its limit is the host's");
  assert.deepEqual(asked, [], "and b's pass, after a's, is not read");
  a.items = items;
});

test("a refusal for a while from source b leaves the repo host's work on the repository alone; b's own waits for its window", async (t) => {
  const { d, a, b, clock } = rig(t);
  const prepare = b.prepare;
  let refusing = true;
  let asks = 0;
  // as contracts-http.ts names the provider of each error its client builds
  b.prepare = async (body) => {
    asks += 1;
    if (refusing) throw fromProvider(new HostError("refused", "the inbox does not serve o/a", { retry_after: 600 }), "b");
    return prepare(body);
  };
  const reads = (source: typeof a): unknown[] => source.calls.filter((c) => c.op === "items" && c.arg.limit === undefined).map((c) => c.arg.repos);
  a.push(item("o/a", 1, 1, "", STRANGER));
  b.push(item("o/a", 1, 1, "", STRANGER));
  await discover(d);
  assert.deepEqual([...d.refused.keys()], ["b:o/a"], "kept for b alone");
  assert.equal(refusedText(d, "o/a"), null, "the repo host's work on o/a goes on");
  assert.equal(refusedText(d, "o/a", "b"), "the inbox does not serve o/a");
  assert.deepEqual([reads(a), reads(b)], [[["o/a"]], [[]]], "a reads o/a; b is not asked for it");
  assert.deepEqual([a.replies.length, b.replies.length], [1, 0], "a's item settled");

  clock.now += 599_000;
  await discover(d);
  assert.equal(asks, 1, "b not asked to prepare o/a within its window");

  refusing = false;
  clock.now += 2_000;
  await discover(d);
  assert.deepEqual(reads(b).at(-1), ["o/a"], "asked again once the window is over");
  assert.equal(b.replies.length, 1, "b's item comes again and is settled");
  assert.equal(d.refused.size, 0);
});

test("a seed refused for a while is said at info and recorded; any other failure is a warning, recorded nowhere", (t) => {
  const { d } = rig(t);
  const refused = seedFailed(d, "o/a", new HostError("refused", "the App is not installed on o/a", { retry_after: 600 }));
  assert.equal(refused.level, "info");
  assert.match(String(refused.error), /the App is not installed on o\/a/, "the error is still in the log");
  assert.equal(refusedText(d, "o/a"), "the App is not installed on o/a", "recorded for the repo host");
  const other = seedFailed(d, "o/b", new Error("disk full"));
  assert.deepEqual([other.level, other.repo], ["warn", "o/b"]);
  assert.match(String(other.error), /disk full/);
  assert.equal(refusedText(d, "o/b"), null);
});

test("a seed's failure is logged redacted: a credential or a plain value in its error is masked, refused or not", (t) => {
  const credential = "seed-credential-6f1d2a";
  const plain = "seed-plain-value-9c2e4b";
  const { d } = rig(t, { modelKeys: [], daemonSecrets: [credential], values: { env: () => ({}), plain: () => [plain] } });
  const refused = seedFailed(d, "o/a", new HostError("refused", `the App refused ${credential}`, { retry_after: 600 }));
  const other = seedFailed(d, "o/b", new Error(`clone failed near ${plain}`));
  for (const [event, secret] of [[refused, credential], [other, plain]] as const) {
    assert.match(String(event.error), /\[REDACTED\]/, `${String(event.level)}: the secret's place is marked`);
    assert.ok(!String(event.error).includes(secret), `${String(event.level)}: the secret is not in the log`);
  }
});

test("the loop's seed at start: a refusal for a while is said at info and recorded; another failure a warning, recorded nowhere", async (t) => {
  const cases = [
    { error: new HostError("refused", "the App is not installed on o/a", { retry_after: 600 }), level: "info", recorded: "the App is not installed on o/a" },
    { error: new Error("disk full"), level: "warn", recorded: null },
  ];
  for (const { error, level, recorded } of cases) {
    const logs: Array<Record<string, unknown>> = [];
    // no clone yet: the seed's first git command (`init`) fails
    const git = { tryRun: async () => ({ code: 1, stdout: "", stderr: "" }), run: async () => { throw error; } };
    const { d } = rig(t, {
      git: { forRepo: () => git },
      server: { url: "http://x", version: "1", pid: 1 },
      log: (event: Record<string, unknown>) => void logs.push(event),
    });
    await startDaemon(d).run({ once: true });
    const seed = logs.filter((event) => event.repo === "o/a" && /could not seed/.test(String(event.msg)));
    assert.deepEqual(seed.map((event) => event.level), [level], `${error.message}: one line, at ${level}`);
    assert.equal(refusedText(d, "o/a"), recorded, `${error.message}: recorded ${recorded !== null}`);
  }
});

test("the closed-thread prune asks each source per repository for all its followed threads; a failure is handled once", async (t) => {
  const { d, a, b } = rig(t);
  const logged: Array<Record<string, unknown>> = [];
  d.log = (event) => void logged.push(event);
  const follow = (source: string, n: number, repo = "o/a"): void => {
    d.state.data.threads[`${source}:${repo}#${n}`] = { state: "idle", rounds: 1, repo };
  };
  for (const n of [1, 2, 3]) follow("a", n);
  follow("b", 4);
  follow("b", 5);
  follow("a", 9, "o/other");
  for (const [source, n] of [[a, 2], [b, 5]] as const) source.threads.set(`o/a#${n}`, { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false });

  await pruneClosedThreads(d, REPO);
  const opens = (source: typeof a): unknown[] => source.calls.filter((c) => c.op === "open").map((c) => c.arg.threads);
  assert.deepEqual([opens(a), opens(b)], [[["o/a#1", "o/a#2", "o/a#3"]], [["o/a#4", "o/a#5"]]], "one call per source, its threads of o/a only");
  assert.deepEqual(Object.keys(d.state.data.threads).sort(), ["a:o/a#1", "a:o/a#3", "a:o/other#9", "b:o/a#4"], "the closed dropped");
  assert.deepEqual(logged.filter((e) => e.msg === "pruned state for a closed thread").map((e) => e.thread), ["o/a#2", "o/a#5"]);

  // a failure of a's call: one line for its threads, b still asked; a rate limit backs a off and leaves b alone
  const open = a.open;
  a.open = async () => {
    throw fromProvider(new HostError("transient", "GitHub is down"), "a");
  };
  logged.length = 0;
  await pruneClosedThreads(d, REPO);
  assert.deepEqual(logged.map((e) => [e.msg, e.source, e.threads]), [["could not check the threads for idle-close cleanup", "a", 2]]);
  assert.equal(opens(b).length, 2, "b asked again");
  a.open = open;
  let limited = 0;
  b.open = async () => {
    limited += 1;
    throw fromProvider(new HostError("rate", "slow down", { retry_after: 30 }), "b");
  };
  await pruneClosedThreads(d, REPO);
  assert.deepEqual([limited, d.backoff.rateLimitActive("b"), d.backoff.rateLimitActive("a")], [1, true, false]);
  await pruneClosedThreads(d, REPO);
  assert.deepEqual([opens(a).at(-1), limited], [["o/a#1", "o/a#3"], 1], "a asked; b in its window, not asked");
});

test("the closed-thread prune asks open 100 threads at a time: 250 followed threads, three calls, their answers merged", async (t) => {
  const { d, a } = rig(t);
  for (let n = 1; n <= 250; n++) d.state.data.threads[`a:o/a#${n}`] = { state: "idle", rounds: 1, repo: "o/a" };
  for (const n of [7, 150, 250]) a.threads.set(`o/a#${n}`, { title: "", body: "", url: "", author: "", labels: [], comments: [], open: false });
  await pruneClosedThreads(d, REPO);
  const opens = a.calls.filter((c) => c.op === "open").map((c) => (c.arg.threads as string[]).length);
  assert.deepEqual(opens, [100, 100, 50]);
  assert.equal(Object.keys(d.state.data.threads).length, 247, "a closed thread of each call dropped");
  assert.deepEqual([7, 150, 250].filter((n) => `a:o/a#${n}` in d.state.data.threads), []);
});

test("the context pass waits out a run's source's back-off and the repo host's", async (t) => {
  const { d, b, host, clock } = rig(t);
  const change = await host.draft({ slug: "o/a", head: "agent/issue-1", base: "main", title: "A feature", body: "" });
  const run = {
    run_id: "20261122T120000000Z-run1", source: "b", thread: "o/a#1", repo: "o/a", title: "A feature", phase: "waiting", session_id: "pending",
    branch: "agent/issue-1", base: "main", change: change.id, started_at: "2026-11-22T11:00:00.000Z", timeout_at: "2026-11-22T13:00:00.000Z",
    last_idle_ms: 0, baseline_idle: 0, last_busy_ms: null, triage_rounds: 1, correction: false, verdict: null, resume_sent: false, wake_at: null,
  } as ActiveRun;
  d.store.save(run);
  const reads = (): number[] => [host.calls.filter((c) => c.op === "change").length, b.calls.filter((c) => c.op === "open").length];
  const pass = (): Promise<Map<string, RunContext>> => checkContexts(d, [run], true, "run context check");
  d.backoff.noteHostFailure("source b", fromProvider(new HostError("rate", "slow down"), "b"));
  assert.equal((await pass()).get(run.run_id), undefined, "b's window: not asked");
  assert.deepEqual(reads(), [0, 0]);
  clock.now += BASE_MS + 1;
  d.backoff.noteHostFailure("discovery", new HostError("rate", "slow down"));
  assert.equal((await pass()).get(run.run_id), undefined, "the repo host's window: not asked");
  assert.deepEqual(reads(), [0, 0]);
  clock.now += 2 * BASE_MS + 1;
  assert.deepEqual((await pass()).get(run.run_id), { change: { ...change }, closed: false }, "asked again once both are over");
  assert.deepEqual(reads(), [1, 1]);
});

test("a rate limit's retry_after sets its source's window, bounded by the back-off's maximum", async (t) => {
  const { d, clock } = rig(t);
  d.backoff.noteHostFailure("source b", fromProvider(new HostError("rate", "slow down", { retry_after: 120 }), "b"));
  clock.now += 120_000 - 1;
  assert.equal(d.backoff.rateLimitActive("b"), true, "held 120 s, not the 60 s of a first hit");
  clock.now += 2;
  assert.equal(d.backoff.rateLimitActive("b"), false);
  d.backoff.noteHostFailure("source b", fromProvider(new HostError("rate", "slow down", { retry_after: 86_400 }), "b"));
  assert.equal(d.backoff.waitsUntil("b"), clock.now + 30 * 60_000, "the maximum");
});

test("an error names the provider whose client built it, out of its text", () => {
  const error = fromProvider(new HostError("rate", "slow down"), "slack");
  assert.equal(providerOf(error), "slack");
  assert.equal(error.message, "slow down");
  assert.deepEqual(Object.keys(error), Object.keys(new HostError("rate", "slow down")), "no enumerable field added");
  assert.equal(providerOf(new HostError("rate", "slow down")), undefined);
  assert.equal(providerOf(new Error("git failed")), undefined);
});

test("health: a provider's bad word is dropped once with a warning, good words and any auth word kept", () => {
  const logs: Array<Record<string, unknown>> = [];
  const d = { health: { sources: {}, host: null }, log: (entry: Record<string, unknown>) => void logs.push(entry) } as unknown as Parameters<typeof checkedWords>[0];
  const host = { status: "ok" as const, auth: "oauth", login: "bot", author: { name: "a", email: "a@b.c" }, unavailable: {} };
  const good = { ...host, words: { change: "merge request", changes: "merge requests", short: "MR" } };
  assert.deepEqual(checkedWords(d, "repo-host@1 forge", good, ["change", "changes", "short"]), good);
  const source = { status: "ok" as const, login: "bot", words: { thread: "*ticket*", threads: "tickets" } };
  assert.deepEqual(checkedWords(d, "trigger@1 forge", source, ["thread", "threads"]), { status: "ok", login: "bot" });
  assert.deepEqual(checkedWords(d, "trigger@1 forge", source, ["thread", "threads"]), { status: "ok", login: "bot" });
  const short = { ...host, words: { change: "merge request", changes: "merge requests", short: "M\nR" } };
  assert.deepEqual(checkedWords(d, "repo-host@1 forge", short, ["change", "changes", "short"]), host);
  assert.deepEqual(logs.map((entry) => [entry.level, entry.provider]), [["warn", "trigger@1 forge"], ["warn", "repo-host@1 forge"]], "once per provider and answer");
});

test("status: each source's words and the repo host's are said when their providers gave them, for the faces", async (t) => {
  const { d } = rig(t);
  await readHealth(d);
  assert.equal("words" in (sourcesStatus(d).repo_host ?? {}), false, "none given: none said");
  d.health.sources.b = { ...d.health.sources.b!, words: { thread: "ticket", threads: "tickets" } };
  d.health.host = { ...d.health.host!, words: { change: "merge request", changes: "merge requests", short: "MR" } };
  const status = sourcesStatus(d);
  assert.deepEqual(status.sources?.b?.words, { thread: "ticket", threads: "tickets" });
  assert.equal("words" in (status.sources?.a ?? {}), false);
  assert.deepEqual(status.repo_host?.words, { change: "merge request", changes: "merge requests", short: "MR" });
  assert.deepEqual(wordsOfStatus(status as StatusDoc), {
    words: { sources: { b: { thread: "ticket", threads: "tickets" } }, host: { change: "merge request", changes: "merge requests", short: "MR" } },
  });
  const forged = { sources: { a: { words: { thread: "[x](y)", threads: "x" } } }, repo_host: { name: "a", auth: "pat", state: "ok", words: { change: "a\nb", changes: "c" } } };
  assert.deepEqual(wordsOfStatus(forged as unknown as StatusDoc), {}, "a word the web would render as Markdown or a line is not said");
});
