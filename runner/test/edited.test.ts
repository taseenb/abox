// An edited message: the source gives a message abox read already again, `edited`; abox does not read it
// again, and on a thread it follows tells a listed person so, once a thread an hour. A plain re-delivery stays silent,
// an edit on a thread it does not follow or a stranger's gets nothing, and an edited message never seen is read as new.
// `edited` is the comment's, not a change since abox read it: only a text other than the one read is told.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { fakeEvents } from "../../contracts/trigger@1/fake.ts";
import type { AgentdConfig, RepoConfig } from "../src/config.js";
import { makeDeps, makeTuning, type Deps } from "../src/daemon/deps.js";
import { discoverMentions, EDIT_MARGIN_MS } from "../src/daemon/discover.js";
import { EDITED_REPLY } from "../src/daemon/edited.js";
import { textHash } from "../src/daemon/mentions.js";
import { item, ports, sourcesOf, testExternal } from "./fake-ports.js";

const NOW = Date.parse("2026-11-22T12:00:00Z");
const REPO: RepoConfig = { slug: "o/a", base: "main", setup: [], test: [], timeout_min: 60, enabled: true, max_parallel_runs: 1 };

function core(t: { after: (fn: () => void) => void }, events: ReturnType<typeof fakeEvents>, clock: { now: number }, logs: object[] = []): Deps {
  const dir = mkdtempSync(join(tmpdir(), "abox-edited-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const io = ports();
  const d = makeDeps(testExternal({
    config: { repos: [REPO], limits: { max_cost_per_day_usd: 0 }, mentions: { prefix: "/abox" }, people: [{ name: "Alice", ids: ["fake:alice"] }] } as unknown as AgentdConfig,
    paths: { stateDir: dir, workspaceRoot: join(dir, "agents"), reposRoot: join(dir, "repos") },
    sources: sourcesOf(events),
    bound: () => ({ host: "fake", sources: ["fake"] }),
    host: io.host,
    log: (event: object) => void logs.push(event),
    now: () => clock.now,
    tuning: makeTuning({ tickMs: 10 }),
  }));
  // #1 engaged (its task in review), #2 not
  d.state.data.threads["fake:o/a#1"] = { state: "review", rounds: 1, repo: "o/a" };
  d.state.data.threads["fake:o/a#2"] = { state: "idle", rounds: 0, repo: "o/a" };
  // read already, as written before the edit
  for (const id of [11, 12, 21, 31]) {
    d.state.data.mentions.processed[`fake:o/a#issue:${id}`] = new Date(NOW).toISOString();
    d.state.data.mentions.read = { ...d.state.data.mentions.read, [`fake:o/a#issue:${id}`]: textHash("use the old cache") };
  }
  return d;
}

const message = (issue: number, id: number, extra: Record<string, unknown> = {}, text = "use the cache") => item("o/a", issue, id, text, { kind: "message", ...extra });

test("an edit of a message read already: told once a thread an hour, nothing read again", async (t) => {
  const clock = { now: NOW };
  const events = fakeEvents({ name: "fake", items: [message(1, 11, { edited: true }), message(1, 12, { edited: true })] });
  const d = core(t, events, clock);
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(events.replies.map((reply) => [reply.thread, reply.reply_to, reply.text.split("\n\n")[0]]), [["o/a#1", "issue:1", EDITED_REPLY]],
    "one reply for the thread's two edits");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.editedHint, new Date(NOW).toISOString());
  assert.equal(d.state.data.threads["fake:o/a#1"]?.inbox, undefined, "the edit is not read");

  events.push(message(1, 11, { edited: true }));
  clock.now = NOW + 30 * 60_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 1, "within the hour: nothing");
  events.push(message(1, 12, { edited: true }));
  clock.now = NOW + 61 * 60_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 2, "past the hour: told again");
});

test("a plain re-delivery, an edit on a thread not followed and a stranger's edit: silent; an unseen edit is read", async (t) => {
  const clock = { now: NOW };
  const events = fakeEvents({ name: "fake", items: [
    message(1, 11),
    message(2, 21, { edited: true }),
    message(1, 31, { edited: true, person: { id: "mallory", name: "mallory" } }),
    message(1, 41, { edited: true }),
  ] });
  const d = core(t, events, clock);
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(events.replies, []);
  assert.equal(d.state.data.threads["fake:o/a#1"]?.editedHint, undefined);
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.inbox?.map((entry) => entry.item), ["o/a#issue:41"], "never seen: read as new");
});

test("an edited message read for the first time, given again unchanged: no reply", async (t) => {
  const clock = { now: NOW };
  // the edit is abox's first read of it: the command was edited before its first poll read it
  const events = fakeEvents({ name: "fake", items: [message(1, 51, { edited: true })] });
  const d = core(t, events, clock);
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.inbox?.map((entry) => entry.item), ["o/a#issue:51"], "read as new");
  // GitHub's inclusive `since` gives it again, still edited, the text the same
  events.push(message(1, 51, { edited: true }));
  clock.now = NOW + 2 * 60 * 60_000;
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(events.replies, [], "the version read: silent");
});

test("edited after it was read: told once an hour; the version told, given again, stays silent", async (t) => {
  const clock = { now: NOW };
  const events = fakeEvents({ name: "fake", items: [message(1, 61)] });
  const d = core(t, events, clock);
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 0);
  events.push(message(1, 61, { edited: true }, "use the new cache"));
  clock.now = NOW + 60_000;
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(events.replies.map((reply) => reply.text.split("\n\n")[0]), [EDITED_REPLY], "a text other than the one read");
  assert.equal(d.state.data.threads["fake:o/a#1"]?.inbox?.length, 1, "the edit is not read");
  events.push(message(1, 61, { edited: true }, "use the new cache"));
  clock.now = NOW + 2 * 60 * 60_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 1, "the version told, given again past the hour: silent");
  events.push(message(1, 61, { edited: true }, "use no cache"));
  clock.now = NOW + 2 * 60 * 60_000 + 60_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 2, "edited again, past the hour: told");
  events.push(message(1, 61, { edited: true }, "use any cache"));
  clock.now = NOW + 2 * 60 * 60_000 + 30 * 60_000;
  await discoverMentions(d, d.config.repos);
  assert.equal(events.replies.length, 2, "edited again within the hour: nothing");
});

// the source was last read a minute ago (its acknowledgement), or a skip's kept time
const READ = NOW - 60_000;
const DAY_MS = 86_400_000;
const iso = (ms: number): string => new Date(ms).toISOString();

test("an edited command written a day before the source's read point, its id not kept: settled, nothing starts", async (t) => {
  const clock = { now: NOW };
  const logs: Array<Record<string, unknown>> = [];
  // a listed person's old command (its settled id pruned at 500 or 90 days), edited: GitHub gives it again
  const events = fakeEvents({ name: "fake", items: [message(3, 71, { kind: "command", edited: true, at: iso(READ - DAY_MS) }, "fix the login")] });
  const d = core(t, events, clock, logs);
  d.state.data.sources = { fake: { cursor: "0", at: iso(READ) } };
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(events.replies, [], "no reply");
  assert.equal(d.state.data.threads["fake:o/a#3"], undefined, "nothing starts");
  assert.deepEqual([d.store.list().length, d.state.data.mentions.pending.length], [0, 0]);
  assert.notEqual(d.state.data.mentions.processed["fake:o/a#issue:71"], undefined, "settled");
  assert.ok(logs.some((event) => event.level === "info" && event.item === "o/a#issue:71"), "an info line names it");
});

test("after a skip: an edit written before its time is settled; one written since, or in the margin, is read as new", async (t) => {
  const clock = { now: NOW };
  const events = fakeEvents({ name: "fake", items: [
    message(1, 81, { edited: true, at: iso(READ + 60_000) }),
    message(1, 82, { edited: true, at: iso(READ - EDIT_MARGIN_MS + 60_000) }),
    message(1, 83, { edited: true, at: iso(READ - EDIT_MARGIN_MS - 60_000) }),
    // not edited (a re-delivery the core left unsettled): read as new, however old
    message(1, 84, { at: iso(READ - DAY_MS) }),
    message(3, 85, { kind: "command", edited: true, at: iso(READ - DAY_MS) }, "fix the login"),
  ] });
  const d = core(t, events, clock);
  d.state.data.sources = { fake: { since: iso(READ) } };
  await discoverMentions(d, d.config.repos);
  assert.deepEqual(d.state.data.threads["fake:o/a#1"]?.inbox?.map((entry) => entry.item), ["o/a#issue:81", "o/a#issue:82", "o/a#issue:84"]);
  assert.notEqual(d.state.data.mentions.processed["fake:o/a#issue:83"], undefined, "past the margin: settled, not read");
  assert.equal(d.state.data.threads["fake:o/a#3"], undefined, "the old command starts nothing");
  assert.deepEqual(events.replies, []);
});
