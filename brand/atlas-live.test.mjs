// atlas-live.test.mjs: what a box publishes: its live answer, and the record of a finished run.
import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  asToday, filesOfDiff, glide, glideWorld, liveBox, liveRun, partsOf, pathOf, recordOf, runAt, sceneOf, STORIES,
  svgFile, tape, tapeOf, wordsOf,
} from "./atlas/index.ts";
import { recall } from "./atlas/parts/memory.ts";
import { leavesOf } from "./atlas/parts/parcel.ts";
import { Drawing } from "./atlas/draw.ts";
import { session } from "./atlas/parts/session.ts";
import { changesIn, filesAfter, glideFiles, momentsOf, treesIn } from "./atlas/files.ts";
import { rowsOf } from "./atlas/parts/box.ts";
import { panelOf } from "./atlas/status.ts";
import { signsOf } from "./atlas/captions.ts";
import { BRAND } from "./build.mjs";
import { DETAIL, LIVE, LOOK, NAMES, NOW, PALETTES, T, alone, ofRun, read, seen } from "./atlas-fixtures.mjs";

test("a live run stands where the terminal's rows say (cli/internal/lane)", () => {
  for (const { name, run, ...want } of JSON.parse(read(BRAND, "atlas", "standing.test.json"))) {
    const agents = run.agents.map(([agent, state], n) => ({ session: `s${n}`, agent, state, model: null, started_at: null }));
    const one = liveRun({ ...LIVE, ...run, waiting: run.waiting ?? null, agents }, [], NOW);
    assert.equal(one.packed ? 4 : one.at, want.at, name);
    assert.equal(one.state === "waiting", want.held, name);
    assert.equal(wordsOf(one), want.words, name);
  }
});

test("a live answer is drawn with what it says, and an agent points at the file of its last call", () => {
  const records = [
    { ts: "2026-12-25T10:00:50Z", run_id: "a", session: "s", agent: "builder", kind: "tool", name: "read", member: "acme/web", path: "src/cart/store.ts" },
    { ts: "2026-12-25T10:00:58Z", run_id: "a", session: "s", agent: "builder", kind: "tool", name: "edit", member: "acme/web", path: "src/cart/total.ts" },
    { ts: "2026-12-25T10:00:59Z", run_id: "a", session: "s", agent: "builder", kind: "tool", name: "bash" },
  ];
  const live = { records, runs: [{ ...LIVE, agents: [{ session: "s", agent: "builder", model: "m", state: "active", started_at: null }] }] };
  const box = liveBox({ name: "b", place: "network" }, live, NOW);
  const [run] = box.runs;
  const inWeb = (path) => ({ repo: "acme/web", path });
  assert.deepEqual([run.agents[0].was, run.agents[0].file, run.agents[0].since, run.seconds, run.ref], [inWeb("src/cart/store.ts"), inWeb("src/cart/total.ts"), 2, 60, "#12"]);
  assert.deepEqual([run.members, run.requests, run.memory, run.checks], [[{ repo: "acme/web", changed: null, files: null, change: null }], null, null, null]);
  assert.equal(glide({ ...run, at: 1 }, run, 0).at, 1);
  assert.equal(glide({ ...run, at: 1 }, run, 5).at, 2);
  // Who is new comes, who is done or gone goes, and after that the run is as its box says.
  const [builder, lead] = [{ role: "builder", state: "active", file: null, was: null, since: 9, model: null }, { role: "lead", state: "active", file: null, was: null, since: 9, model: null }];
  const [first, then] = [{ ...run, at: 1, agents: [lead] }, { ...run, at: 1, agents: [builder] }];
  const half = glide(first, then, 0.2);
  assert.deepEqual(half.agents.map(({ role, state, came, went }) => [role, state, came, went]), [["builder", "active", 0.2, undefined], ["lead", "done", undefined, 0.2]]);
  assert.deepEqual(glide(first, then, 2), { ...then, agents: [{ ...builder, since: 11 }] });
  assert.deepEqual(glide(first, { ...first, state: "waiting", why: "for you" }, 0.3).moves, { state: 0.3, from: first.state });
  assert.equal(glide(undefined, run, 0.3).moves.here, 0.3);
  // An agent goes to its next file when that was seen, and stays there.
  const on = (path) => ({ ...run, agents: [{ ...run.agents[0], was: null, file: inWeb(path) }] });
  const hop = [0.1, 1, 3].map((ago) => glide(on("a.ts"), on("b.ts"), ago).agents[0]);
  assert.deepEqual(hop.map(({ was, since }) => [was, since]), [0.1, 1, 3].map((ago) => [inWeb("a.ts"), ago]));
  assert.ok(glide(on("a.ts"), on("a.ts"), 0).agents[0].since > 2);
  // A run that its box no longer has makes room, and is gone after that. What a run made leaves in order: scanned, then to the bot, then out.
  const world = (...runs) => ({ client: "", host: "GitHub", boxes: [{ ...box, runs }] });
  const [leaving, empty] = [0.7, 2.4].map((ago) => glideWorld(world(run), world(), ago).boxes[0].runs);
  // Its lane closes once it is gone, and a new one has its lane first; the first answer opens none.
  const laneAt = (from, to, ago) => glideWorld(from, to, ago).boxes[0].runs[0].moves?.lane ?? 1;
  assert.deepEqual([1.3, 1.85, 2.2].map((ago) => laneAt(world(run), world(), ago) > 0.99 ? 1 : +laneAt(world(run), world(), ago).toFixed(2)), [1, 0.5, 0.11]);
  assert.deepEqual([0, 0.45, 1].map((ago) => +laneAt(world(), world(run), ago).toFixed(2)), [0, 0.5, 1]);
  assert.equal(laneAt(null, world(run), 0), 1);
  assert.ok(leaving[0].moves.cleared > 0.4 && leaving[0].agents[0].went === 0.7 && empty.length === 0);
  const made = { ...run, packed: 1 };
  const out = Array.from({ length: 34 }, (_, n) => glide(made, { ...made, state: "done", sent: 2, going: 1, agents: [] }, n / 10));
  out.slice(1).forEach((now, n) => assert.ok(now.sent >= out[n].sent && now.going >= out[n].going && (now.going === 0 || now.sent > 1.5)));
  assert.deepEqual([out[0].sent, out[0].going, out[33].sent, out[33].going], [0, 0, 2, 1]);
});

test("answers that come fast do not start a way again: a run leaves and comes, and a session goes, from where it is", () => {
  const session = { harness: "Claude", repo: "acme/web", started_at: new Date(NOW).toISOString() };
  const world = (runs, sessions = []) => ({ client: "", boxes: [liveBox({ name: "b", place: null }, { runs, sessions, records: [] }, NOW)] });
  const [none, one] = [world([]), world([{ ...LIVE, run_id: "x" }], [session])];
  const often = (from, to, seconds) => Array.from({ length: Math.round(seconds / 0.3) }).reduce((was) => glideWorld(was, to, 0.3), glideWorld(from, to, 0)).boxes[0];
  assert.equal(often(one, none, 1.5).runs[0].moves.cleared, 1);
  assert.deepEqual([often(one, none, 2.7).runs, often(one, none, 1.2).sessions], [[], []]);
  assert.deepEqual([often(none, one, 1.2).runs[0].moves?.lane, often(none, one, 1.2).sessions[0].there], [undefined, undefined]);
  const half = [glideWorld(one, none, 0.6), none, 0.3];
  assert.ok(glideWorld(...half).boxes[0].runs[0].moves.cleared > glideWorld(one, none, 0.6).boxes[0].runs[0].moves.cleared);
  // while its lane closes, it is no active run
  const says = (world) => panelOf(world, { box: "b", run: null }).rows.map(({ text }) => text).join();
  assert.ok(says(one).includes("1 active run") && !says(glideWorld(one, none, 0.6)).includes("active run"), says(glideWorld(one, none, 0.6)));
});

test("a live task has the type that the triager says, and what waits is on its card; a record's type is its verdict's", () => {
  const run = { run_id: "a", source: "github", thread: "acme/web#12", repo: "acme/web", title: "Totals off", phase: "building", change: null, started_at: null, cost_usd: 0, step: null, review_rounds: 0, waiting: null, agents: [] };
  const box = liveBox({ name: "b", place: null }, { runs: [{ ...run, type: "bug" }, run, { ...run, type: "bug", phase: "correcting" }], queue: [{ source: "github", thread: "acme/api#9", repo: "acme/api" }], records: [] }, 0);
  assert.deepEqual(box.runs.map((one) => one.type), ["bug", null, "correction"]);
  assert.deepEqual(box.queue, [{ source: "github", ref: "#9", repo: "acme/api", title: null, type: null }]);
  const stages = (type) => DETAIL.stages.map((one) => (one.stage === "triage_verdict" ? { ...one, fields: { type } } : one));
  assert.equal(recordOf({ ...DETAIL, stages: stages("docs") }).type, "docs");
  for (const nothing of [undefined, "a <b>", 7]) assert.equal("type" in recordOf({ ...DETAIL, stages: stages(nothing) }), false);
});

test("a tool call is on a file of one of the run's repositories, or on nothing", () => {
  const call = (name, member, path, tree = { repo: "acme/web" }, kind = "tool") => pathOf({ ts: "", run_id: "", session: "", agent: null, kind, name, member, path }, tree);
  assert.deepEqual(call("read", "acme/web", "src/a.ts"), { repo: "acme/web", path: "src/a.ts", writes: false });
  assert.deepEqual(call("Edit", "Acme/Web", "src/a.ts"), { repo: "acme/web", path: "src/a.ts", writes: true });
  const SHOP = { repo: "acme/web", project: "shop", repos: ["acme/web", "acme/api"] };
  assert.deepEqual(call("write", "acme/api", "src/a.ts", SHOP), { repo: "acme/api", path: "src/a.ts", writes: true });
  // a repository that nobody names, a call with no file, and what is no call
  for (const nothing of [call("read", "acme/docs", "a.md", SHOP), call("read", "acme/api", "a.ts"), call("bash"), call("read", undefined, "a.ts"), call("read", "acme/web", "a.ts", undefined, "user")]) assert.equal(nothing, null);
});

test("a finished run's page is a record: who worked in which order, its steps, and its files from when they are known", () => {
  const record = recordOf(DETAIL);
  const played = tapeOf(record);
  assert.deepEqual(partsOf(played).map((part) => part.who), ["none", "triage", "lead", "builder", "reviewer", "agentd", "none"]);
  const end = runAt(played, played.length);
  assert.deepEqual([end.state, end.members[0].change.ref, end.rounds, end.members[0].files.length, end.requests, end.memory], ["done", "#9", 1, 2, null, null]);
  assert.deepEqual(end.checks.map((one) => `${one.name} ${one.state}`), ["tests skipped", "scan ok", "push ok"]);
  const building = runAt(played, partsOf(played)[3].from + 1);
  assert.equal(building.members[0].files, null, "while it builds, its files are not known");
  // with the change's text the sizes are there too, and with the trail the files read
  const diff = "diff --git a/src/cart/total.ts b/src/cart/total.ts\n--- a/src/cart/total.ts\n+++ b/src/cart/total.ts\n@@ -1 +1,2 @@\n-a\n+b\n++++c\ndiff --git a/src/cart/new.ts b/src/cart/new.ts\nnew file mode 100644\n@@ -0,0 +1 @@\n+a\n";
  assert.deepEqual(filesOfDiff(diff), [{ path: "src/cart/total.ts", how: "edited", added: 2, removed: 1 }, { path: "src/cart/new.ts", how: "added", added: 1, removed: 0 }]);
  const fuller = tapeOf(recordOf(DETAIL, [{ ts: T(100), run_id: "x", session: "builder", agent: "builder", kind: "tool", name: "read", member: "acme/web", path: "src/cart/tax.ts" }], diff));
  const { from, to } = partsOf(fuller).find((part) => part.who === "builder");
  assert.ok(runAt(fuller, (from + to) / 2).agents.some((one) => one.role === "builder" && one.file?.path === "src/cart/tax.ts"));
  assert.equal(runAt(fuller, fuller.length).members[0].files[0].added, 2);
});

const wrote = (at, files, more = {}) => ({ ts: T(at), run_id: "x", kind: "files", member: "acme/web", files: files.map(([path, added = 1, how = "edited"]) => ({ path, how, added, removed: 0 })), ...more });

test("the files of a live run rise as the box sees them, grow in place, and one that is undone sinks", () => {
  const at = (s) => Date.parse(T(s));
  const LINES = [wrote(10, [["src/a.ts", 4]]), wrote(20, [["src/b.ts", 7, "added"], ["src/a.ts", 9]]), wrote(30, [], { gone: ["src/b.ts"] })];
  const facts = { ...LIVE, run_id: "x", repos: ["acme/web", "acme/api"], project: "shop" };
  const run = (n, s) => liveRun(facts, LINES.slice(0, n), at(s));
  assert.deepEqual(run(0, 5).members.map(({ files, changed }) => [files, changed]), [[null, null], [null, null]], "not known is not none");
  assert.deepEqual(run(2, 21).members[0].files, [{ path: "src/a.ts", how: "edited", added: 9, removed: 0, ago: 1, first: 11, marked: false, before: 4 }, { path: "src/b.ts", how: "added", added: 7, removed: 0, ago: 1, first: 1, marked: false }]);
  assert.deepEqual([run(2, 21).members[1].files, run(3, 31).members[0].files.map(({ path }) => path)], [null, ["src/a.ts"]]);
  // what an answer brings starts when the answer is there, however long ago the box saw it, and is at rest in the end
  const seenAt = (from, to, ago) => new Map(glide(run(from, 25), run(to, 40), ago).members[0].files.map((file) => [file.path, file]));
  for (const ago of [0, 0.3, 2]) {
    assert.deepEqual([seenAt(1, 2, ago).get("src/b.ts").first, seenAt(1, 2, ago).get("src/a.ts").ago, seenAt(1, 2, ago).get("src/a.ts").before], [ago, ago, 4]);
    assert.ok(seenAt(1, 2, ago).get("src/a.ts").first >= 9 && seenAt(2, 2, ago).get("src/a.ts").ago >= 9);
  }
  const sinks = [0, 0.2, 0.4, 0.6].map((ago) => seenAt(2, 3, ago).get("src/b.ts")?.first ?? 0);
  assert.ok(sinks.every((first, n) => n === 0 || first < sinks[n - 1]) && sinks[3] === 0, sinks.join());
  assert.deepEqual(glideFiles([], null, 0), null);
  // what is no list of files says nothing
  for (const files of [undefined, "a", [null, 7, { path: "" }, { path: 5 }]]) assert.deepEqual(changesIn([{ ...LINES[0], files }], "x")[0].files, []);
  assert.deepEqual([changesIn([{ ...LINES[0], member: 7 }], "x"), changesIn(LINES, "y"), filesAfter([], "acme/web", () => 0)], [[], [], null]);
});

test("a repository has its files once a run says them: the plain block gives way, and each stands where it will be changed", () => {
  const tree = (run_id, paths, more = 0) => ({ ts: T(1), run_id, kind: "tree", member: "acme/web", paths, more });
  const PATHS = STORIES.feature.events.flatMap((event) => (event.stage === "file" ? [event.path] : []));
  const lines = [tree("old", ["gone.ts"]), tree("x", PATHS.slice(0, 2), 9), tree("x", PATHS.slice(1), 9)];
  assert.deepEqual(treesIn(lines), { "acme/web": { name: "acme/web", paths: [...new Set(PATHS)], more: 9 } });
  assert.equal(treesIn(lines), treesIn(lines), "worked out once");
  const worldOf = (records) => ({ client: "", boxes: [liveBox({ name: "abox-01", place: null }, { runs: [{ ...LIVE, run_id: "x" }], records }, at)] });
  const at = Date.parse(T(5));
  const [before, after] = [worldOf([]), worldOf(lines)];
  const cells = (ago) => { const { scene, p } = ofRun(glideWorld(before, after, ago).boxes[0].runs[0], { repos: glideWorld(before, after, ago).boxes[0].repos }); return svgFile(scene, p, PALETTES.dark, "abox"); };
  assert.equal(cells(0), svgFile(...Object.values(ofRun(before.boxes[0].runs[0], { repos: {} })).slice(0, 2), PALETTES.dark, "abox"), "at first as it was");
  assert.notEqual(cells(3), cells(0));
});

test("a replay has the files as they changed, at not too many moments, without those that ended as they were", () => {
  const trail = [wrote(60, [["src/cart/total.ts", 2], ["tmp.txt"]]), wrote(200, [["src/cart/total.ts", 5], ["src/cart/new.ts", 1, "added"]], { gone: ["tmp.txt"] })];
  const record = recordOf(DETAIL, trail);
  assert.deepEqual([record.says.files, record.events.filter(({ stage }) => stage === "file").map(({ at, path, added }) => [at, path, added])], ["each", [[60, "src/cart/total.ts", 2], [200, "src/cart/total.ts", 5], [200, "src/cart/new.ts", 1]]]);
  const played = tapeOf(record);
  const { from, to } = partsOf(played).find((part) => part.who === "builder");
  const during = Array.from({ length: 40 }, (_none, n) => runAt(played, from + ((to - from) * n) / 40).members[0].files.length);
  assert.deepEqual([during[0], Math.max(...during)], [0, 2], "they change while the builder writes them");
  // the change says once more only what is not as the trail had it last
  const diff = "diff --git a/src/cart/total.ts b/src/cart/total.ts\n--- a/src/cart/total.ts\n+++ b/src/cart/total.ts\n@@ -0,0 +1,3 @@\n+a\n+b\n+c\ndiff --git a/src/cart/new.ts b/src/cart/new.ts\nnew file mode 100644\n@@ -0,0 +1 @@\n+a\n";
  assert.deepEqual(recordOf(DETAIL, trail, diff).events.filter(({ stage }) => stage === "file").slice(3).map(({ path, added }) => [path, added]), [["src/cart/total.ts", 3]]);
  const many = Array.from({ length: 900 }, (_none, n) => wrote(60 + n / 5, [[`src/f${n % 30}.ts`, n]]));
  const moments = momentsOf(changesIn(many, "x"));
  assert.ok(moments.length <= 12 && moments.at(-1).ts === many.at(-1).ts, String(moments.length));
  assert.deepEqual(new Set(moments.flatMap(({ files }) => files.map(({ path }) => path))).size, 30);
  assert.ok(tapeOf(recordOf(DETAIL, many)).length < tapeOf(recordOf(DETAIL)).length + 40);
});

test("the files that nobody named are counted with the others", () => {
  const says = (run) => panelOf({ client: "", boxes: [{ ...liveBox({ name: "b", place: null }, { runs: [], records: [] }, NOW), runs: [run] }] }, { box: "b", run: run.id }).rows.map(({ text }) => text).join();
  const live = liveRun({ ...LIVE, run_id: "x" }, [wrote(1, [["a.ts"], ["b.ts"]], { more: 7 })], Date.parse(T(5)));
  assert.ok(says(live).includes("9 files changed"), says(live));
  const last = (record) => { const tape = tapeOf(record); return runAt(tape, tape.length); };
  const kept = last(recordOf({ ...DETAIL, paths: { list: ["a.ts", "c.ts"], more: 7 } }, [wrote(60, [["a.ts"], ["b.ts"]], { more: 7 })]));
  assert.ok(says(kept).includes("9 files changed"), says(kept));
  // the ledger's list has an end too
  const listed = last(recordOf({ ...DETAIL, paths: { list: ["a.ts", "b.ts", "c.ts"], more: 200 } }));
  assert.ok(says(listed).includes("203 files changed"), says(listed));
});

test("a name from outside may be that of a thing of the language", () => {
  for (const name of ["constructor", "__proto__", "toString"]) {
    const facts = { runs: [{ ...LIVE, run_id: "x", repo: name, project: name }], sessions: [{ harness: "Claude", project: name, started_at: T(0) }], records: [{ ts: T(1), run_id: "x", kind: "tree", member: name, paths: ["a.ts"], more: 0 }] };
    const box = (more) => liveBox({ name, place: null }, { ...facts, ...more }, NOW);
    assert.deepEqual(treesIn(facts.records)[name]?.paths, ["a.ts"]);
    for (const one of [box({}), box({ records: [] })]) for (const focus of [{ box: null, run: null }, { box: name, run: null }, { box: name, run: "x" }]) {
      const world = { client: "", boxes: [one, { ...one, name: "other" }] };
      assert.doesNotThrow(() => (sceneOf(glideWorld(world, world, 0.2), focus, 0, LOOK), panelOf(world, focus)), `${name} ${JSON.stringify(focus)}`);
    }
  }
});

test("a run that was given what Memory recalled shows how often, as it happens, and nothing of what is kept", () => {
  const recall = (at, source = "memory") => ({ ts: T(at), run_id: "x", session: "lead", agent: "lead", kind: "synthetic", source, chars: 900 });
  const run = (...lines) => liveRun({ ...LIVE, run_id: "x", project: "shop" }, lines, Date.parse(T(50)));
  assert.equal(run(recall(30, "other"), { ...recall(30), run_id: "y" }).memory, null, "not known is not none");
  const [one, two] = [run(recall(30)), run(recall(30), recall(40))];
  assert.deepEqual([one.memory, glide(one, two, 0.4).memory, glide(two, two, 0.4).memory.ago, glide(one, two, 2).memory.ago], [{ recalled: 1, last: 0, kept: null, ago: 99, bank: "shop" }, { recalled: 2, last: 1, kept: null, ago: 0.4, bank: "shop" }, 99, 2]);
  const lines = [30, 100, 200].map((at) => recall(at));
  const { record } = tapeOf(recordOf(DETAIL, lines));
  const end = runAt(tapeOf(record), 999).memory;
  assert.deepEqual([record.says.memory, end.recalled, end.kept, end.bank], [true, 3, null, "acme/web"]);
  const many = recordOf(DETAIL, Array.from({ length: 100 }, (_none, n) => recall(30 + n))).events.filter(({ stage }) => stage === "memory");
  assert.ok(many.length <= 6 && many.reduce((sum, { recalled }) => sum + recalled, 0) === 100);
});

test("a box's requests light its proxy as they are seen, and are of no run: names and a count", () => {
  const row = (minute, count, more = {}) => ({ secret: "SERVICE_KEY", host: "service.example", minute: T(minute), count, ...more });
  const run = { ...LIVE, run_id: "x" };
  const world = (requests) => ({ client: "", boxes: [liveBox({ name: "abox-01", place: null }, { runs: [run], records: [], ...(requests ? { requests } : {}) }, NOW)] });
  assert.equal("requests" in world().boxes[0], false, "not known is not none");
  const [none, one, two] = [world([]), world([row(0, 1)]), world([row(0, 1), row(60, 2), row(60, 1, { secret: "OTHER_KEY" })])];
  const ago = (was, now, at) => glideWorld(was, now, at).boxes[0].requests.ago;
  assert.deepEqual([ago(null, one, 0.5), ago(none, one, 0.5), ago(one, one, 0.5), ago(one, two, 0.5), ago(two, one, 0.5)], [99, 0.5, 99, 0.5, 99]);
  const seenIn = (at, focus, near) => seen(glideWorld(one, two, at), focus, near);
  const whole = [{ box: "abox-01", run: null }, 1];
  const file = ({ scene, p }) => svgFile(scene, p, PALETTES.dark, "abox");
  assert.notEqual(file(seenIn(0.8, ...whole)), file(seenIn(5, ...whole)), "it lights up");
  assert.deepEqual(seenIn(5, ...whole).scene.spots.find(({ id }) => id === "proxy").rows.slice(2).map(({ text }) => text), ["OTHER_KEY to service.example: 1 request", "SERVICE_KEY to service.example: 3 requests"]);
  // near one run nothing says that a request is that run's
  const near = [{ box: "abox-01", run: "x" }, 2];
  assert.equal(file(seenIn(0.8, ...near)), file(seen(glideWorld(one, one, 0.8), ...near)));
  assert.equal(seenIn(0.8, ...near).scene.spots.find(({ id }) => id === "proxy").rows.length, 2);
  assert.equal(two.boxes[0].runs[0].requests, null);
});

test("a real session is there and still, its place opens and closes, and a new one is not taken for the one before it", () => {
  const open = (at, more = {}) => ({ harness: "Claude", repo: "acme/web", started_at: new Date(NOW - at * 1000).toISOString(), ...more });
  const world = (sessions, now = NOW) => ({ client: "", boxes: [liveBox({ name: "abox-01", place: null }, { runs: [], records: [], sessions }, now)] });
  const [none, one, two] = [world([]), world([open(60)]), world([open(60), open(5, { harness: "OpenCode", repo: undefined, project: "shop" })])];
  assert.deepEqual(two.boxes[0].sessions, [{ harness: "Claude", repo: "acme/web", project: null, seconds: 60 }, { harness: "OpenCode", repo: "shop", project: "shop", seconds: 5 }]);
  const places = (was, now, at) => glideWorld(was, now, at).boxes[0].sessions.map(({ harness, there = 1 }) => [harness, there]);
  assert.deepEqual([places(null, one, 0), places(none, one, 0), places(one, two, 9), places(one, one, 0)], [[["Claude", 1]], [["Claude", 0]], [["Claude", 1], ["OpenCode", 1]], [["Claude", 1]]]);
  assert.deepEqual([places(two, one, 0), places(two, one, 9)], [[["Claude", 1], ["OpenCode", 1]], [["Claude", 1]]]);
  assert.deepEqual(places(one, world([open(-2)], NOW + 5000), 0), [["Claude", 1], ["Claude", 0]], "another one of the same");
  // the box grows for it without a jump
  let was = rowsOf(none.boxes[0]).end;
  for (let at = 0; at <= 2; at += 1 / 30) {
    const { end, near } = rowsOf(glideWorld(none, one, at).boxes[0]);
    assert.ok(end >= was - 1e-9 && end - was < 0.6 && near === rowsOf(none.boxes[0]).near, `${at}: ${was} ${end}`);
    was = end;
  }
  assert.equal(was, rowsOf(one.boxes[0]).end);
  // it says that it is there and not that anything goes on in it; an example's is alive
  const draw = (box, beat) => { const d = new Drawing({ ...LOOK, detail: "near", beat }); session(d, box.sessions[0], box, "session-abox-01-0"); return JSON.stringify(d, (key, value) => (key === "look" ? undefined : value)); };
  const blink = 2 * Math.PI / 6;
  assert.equal(draw(one.boxes[0], 1), draw(one.boxes[0], 1 + 4 * blink));
  assert.notEqual(draw({ ...one.boxes[0], real: undefined }, 1), draw({ ...one.boxes[0], real: undefined }, 1 + 4 * blink));
  // and so on the picture of all the boxes, with its cable
  const all = (real, beat) => { const box = { ...one.boxes[0], real }; const { scene, p } = seen({ client: "", boxes: [box, { ...box, name: "abox-02" }] }, { box: null, run: null }, 0, { beat }); return svgFile(scene, p, PALETTES.dark, "abox"); };
  assert.equal(all(true, 1), all(true, 1 + 6 * blink));
  assert.notEqual(all(undefined, 1), all(undefined, 1 + 6 * blink));
});

test("a finished run says what the reviewer said only where its ledger does: the last round's word", () => {
  const said = (last_review_verdict, review_rounds = 1) => {
    const [reviewer] = DETAIL.sessions.filter(({ agent }) => agent === "reviewer");
    const sessions = [...DETAIL.sessions, ...Array.from({ length: review_rounds - 1 }, (_none, n) => ({ ...reviewer, id: `r${n}` }))];
    return recordOf({ ...DETAIL, sessions, run: { ...DETAIL.run, review_rounds, last_review_verdict } }).events.flatMap((event) => (event.stage === "review" ? [event.verdict] : []));
  };
  assert.deepEqual([said("approve"), said("changes_requested"), said("unknown"), said(null)], [["approved"], ["changes_requested"], [null], [null]]);
  assert.deepEqual(said("approve", 2), [null, "approved"]);
});

test("a run of many hours plays in about a minute, whatever its trail and its change hold", () => {
  const calls = Array.from({ length: 3000 }, (_none, n) => ({ ts: T(70 + n / 50), run_id: "x", session: "builder", agent: "builder", kind: "tool", name: "read", member: "acme/web", path: `src/f${n >> 1}.ts` }));
  const files = Array.from({ length: 400 }, (_none, n) => `src/f${n}.ts`);
  const [short, long] = [tapeOf(recordOf(DETAIL)), tapeOf(recordOf({ ...DETAIL, paths: { list: files, more: 0 } }, calls))];
  assert.ok(long.length < short.length + 35, `${short.length} ${long.length}`);
  const looks = long.record.events.filter(({ stage }) => stage === "look");
  assert.equal(looks.length, 48);
  // Some of each part of it, and never the same file twice in a row.
  assert.ok(looks[0].at < 75 && looks.at(-1).at > 125);
  assert.ok(looks.every(({ path }, n) => n === 0 || path !== looks[n - 1].path));
  assert.equal(runAt(long, long.length).members[0].files.length, 400);
});

test("a project's finished run has the changes its ledger names, and the files of the first alone", () => {
  const changes = [{ repo: "acme/web", change: "acme/web#9" }, { repo: "acme/api", change: "acme/api#4" }];
  const detail = { ...DETAIL, run: { ...DETAIL.run, project: "shop", repos: ["acme/web", "acme/api", "acme/docs"] }, stages: DETAIL.stages.map((one) => (["delivery", "run_finished"].includes(one.stage) ? { ...one, fields: { changes } } : one)) };
  const trail = [{ ts: T(100), run_id: "x", session: "builder", agent: "builder", kind: "tool", name: "read", member: "acme/docs", path: "guides/start.md" }];
  const played = tapeOf(recordOf(detail, trail));
  const end = runAt(played, played.length);
  assert.deepEqual(end.members.map(({ repo, changed, files, change }) => [repo, changed, files?.length ?? null, change?.ref ?? null]), [["acme/web", true, 2, "#9"], ["acme/docs", false, 0, null], ["acme/api", true, null, "#4"]]);
  assert.deepEqual(leavesOf(end).map(({ repo }) => repo), ["acme/web", "acme/api"], "what it only read leaves nothing");
  // Before that nobody says which it changes.
  assert.ok(runAt(played, partsOf(played)[3].from + 1).members.every(({ changed, files }) => changed === null && files === null));
});

test("a run that stopped is stopped in its record too, and says why", () => {
  const stopped = (outcome, reason, more = {}) => {
    const { run, stages } = DETAIL;
    const record = tapeOf(recordOf({ ...DETAIL, run: { ...run, outcome, reason, change: null, ...more }, stages: [...stages.slice(0, 5), { ts: T(333), stage: outcome, fields: { reason } }] }));
    return runAt(record, record.length);
  };
  assert.deepEqual([stopped("blocked", "tests failed\nmore").state, stopped("blocked", "tests failed\nmore").why], ["blocked", "tests failed"]);
  assert.deepEqual([stopped("paused", "answers").state, wordsOf(stopped("paused", "answers"))], ["waiting", "waits: for your answer"]);
  assert.equal(stopped("cancelled", "stopped by user").state, "cancelled");
});

test("a story as a box of today keeps it: its files as they change, and no request and no memory", () => {
  for (const name of NAMES) {
    const today = tapeOf(asToday(STORIES[name]));
    const [mine, theirs] = [runAt(today, today.length), runAt(tape(name), tape(name).length)];
    assert.deepEqual([mine.requests, mine.memory, mine.state], [null, null, theirs.state], name);
    for (const [n, member] of mine.members.entries()) assert.deepEqual([member.files?.map(({ path }) => path), member.changed, member.change], [theirs.members[n].files?.map(({ path }) => path), theirs.members[n].changed, theirs.members[n].change], name);
  }
});

test("every check of a run has its sign, on a phone too, and a task with no words is not named twice", () => {
  const run = runAt(tape("feature"), tape("feature").length);
  for (const [w, h, angle] of [[356, 620, "phone"], [390, 640, "phone"], [640, 400, "corner"], [974, 360, "corner"]]) {
    const { scene, p } = ofRun(run, {}, { w, h, angle });
    assert.equal(signsOf(scene, p).length, run.checks.length, `${w} by ${h}`);
  }
  const rows = (more) => panelOf(alone({ ...run, ...more }), { box: "abox-01", run: run.id }).rows[0].text;
  assert.deepEqual([rows({}), rows({ title: null }), rows({ title: null, project: null })], ["acme/web", "delivered as PR draft #151", "delivered as PR draft #151"]);
});
