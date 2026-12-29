// atlas-format.test.mjs: the format and the way of a run: one format holds a story, a live answer and a finished run, and a drawing claims
// nothing its data does not say.
import { strict as assert } from "node:assert";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import {
  glide, partsOf, PHASES, realAt, recordOf, REPOS, runAt, sceneOf, STEPS, STORIES, tape, tapeOf, wordsOf, worldAt,
} from "./atlas/index.ts";
import { rgbOf } from "./atlas/colour.ts";
import { area, ask, legOf } from "./atlas/parts/proxy.ts";
import { Drawing } from "./atlas/draw.ts";
import {
  AREA, CHANGE, GITHUB_IN, GITHUB_OUT, HULL, PORT, PROXY, stationX, TRIGGER, EDGE,
} from "./atlas/parts/sizes.ts";
import { session } from "./atlas/parts/session.ts";
import { rowsOf } from "./atlas/parts/box.ts";
import { mapOf } from "./atlas/scene.ts";
import { lettersOf, LINE } from "./atlas/cipher.ts";
import { BRAND, ROOT } from "./build.mjs";
import { DETAIL, NAMES, T, alone, beyond, ofRun, read, seen } from "./atlas-fixtures.mjs";

test("a request goes along the middle of its lane, from the code to the service, which is straight on; the bot and GitHub are not on that line", () => {
  for (let along = 0; along <= 1; along += 0.01) assert.deepEqual(legOf(along).at.slice(1), [PORT, 0], `at ${along.toFixed(2)}`);
  const world = { ...worldAt(0), boxes: worldAt(0).boxes.map((one) => ({ ...one, runs: one.runs.map((run) => ({ ...run, requests: [{ host: "service.example", secret: null, along: 0.5 }] })) })) };
  const mine = world.boxes.find((one) => one.runs.length > 2);
  for (const [run, near] of [[null, 1], ...mine.runs.map(({ id }) => [id, 2])]) {
    const { marks } = sceneOf(world, { box: mine.name, run }, near, { beat: 0, states: true, dark: true, labels: "all", asked: null });
    const { z: middle } = mapOf(world).boxes.filter(({ box }) => box === mine).map(({ at }) => ({ z: at[2] }))[0];
    const lanes = rowsOf(mine).rows.filter((row) => row.run && (!run || row.run.id === run)).map(({ z }) => middle + z);
    const globes = marks.filter(({ name }) => name === "globe").map(({ at }) => at[2]);
    assert.deepEqual(globes.map((z) => z.toFixed(3)).sort(), lanes.map((z) => z.toFixed(3)).sort(), `${run ?? "the box"}: a service is on its lane's middle line`);
    for (const { name, at } of marks) if (name === "bot" || name === "github") for (const z of lanes) assert.ok(Math.abs(at[2] - z) > 1.5, `${run ?? "the box"}: ${name} is on a lane's line`);
  }
});

test("a colour is the same in each form that a site's build writes it in, and an unknown form is an error", () => {
  const bytes = (text) => rgbOf(text).map((v) => Math.round(v * 255));
  for (const [hex, ...forms] of [
    ["#baff2c", "lab(92.8614% -41.6893 82.0961)", "oklch(0.92 0.228 127.3)", "rgb(186 255 44)"],
    ["#659006", "lab(55.0612% -28.8577 55.9862)", "oklch(60% .155 128)"],
    ["#070707", "lab(1.98454% 0 0)", "oklch(0.13 0 0)"],
    ["#fafafa", "lab(98.26% 0 0)", "oklch(98.5% 0 0)"],
  ]) for (const form of forms) for (const [i, v] of bytes(form).entries()) assert.ok(Math.abs(v - bytes(hex)[i]) <= 1, `${form} is ${bytes(form)}, not ${hex}`);
  assert.throws(() => rgbOf("lch(50% 20 30)"), /do not read/);
});

test("brand/atlas imports only its own files, and only the player and its button touch a page", () => {
  for (const file of readdirSync(join(BRAND, "atlas"), { recursive: true }).filter((name) => name.endsWith(".ts") && !name.startsWith("gallery"))) {
    const src = read(BRAND, "atlas", file);
    for (const [, spec] of src.matchAll(/^\s*(?:import|export)\b[^;]*?\bfrom\s+"([^"]+)"/gm)) assert.match(spec, /^\.{1,2}\/(parts\/)?[a-z]+\.ts$/, `${file} imports ${spec}`);
    // The player times how long a frame takes, for how often it draws and never for what.
    assert.ok(!(file === "player.ts" ? /Math\.random|Date\.now/ : /Math\.random|Date\.now|performance\.now/).test(src), `${file} reads a clock or draws a chance`);
    if (!["player.ts", "pause.ts"].includes(file)) assert.ok(!/\b(document|window|matchMedia)\b[.(]/.test(src), `${file} touches the page`);
  }
});

test("the format has every phase and step agentd has, and its stages are agentd's but for the new facts", () => {
  const state = read(ROOT, "runner", "src", "state.ts");
  const words = (text) => [...text.matchAll(/"([^"]+)"/g)].map((m) => m[1]).sort();
  assert.deepEqual(Object.keys(PHASES).sort(), words(/export type RunPhase = ([^;]+);/.exec(state)[1]), "RunPhase");
  assert.deepEqual(Object.keys(STEPS).sort(), words(/export const STEP_STAGES[^=]*= \[([^\]]+)\]/.exec(state)[1]), "STEP_STAGES");
  const stages = words(/export const LEDGER_STAGES = \[([\s\S]*?)\]/.exec(read(ROOT, "runner", "src", "contracts.ts"))[1]);
  const mine = new Set(NAMES.flatMap((name) => STORIES[name].events.map((event) => event.stage)));
  assert.deepEqual([...mine].filter((stage) => !stages.includes(stage)).sort(), ["agent", "file", "handoff", "look", "memory", "request", "review"]);
});

test("a story goes the way abox runs it, and ends as its state", () => {
  const ends = { feature: "done", both: "done", fix: "done", blocked: "blocked", waiting: "waiting", plan: "done", question: "done", correction: "done", cancelled: "cancelled" };
  for (const name of NAMES) {
    const one = tape(name);
    assert.equal(runAt(one, one.length).state, ends[name], name);
    assert.ok(one.length < 60, `${name} plays for ${one.length.toFixed(0)} s`);
    for (let t = 0, was = 0; t <= one.length; t += 0.1) {
      assert.ok(realAt(one, t) >= was, `${name}: time goes back at ${t.toFixed(1)}`);
      was = realAt(one, t);
      assert.ok(wordsOf(runAt(one, t)), `${name} says nothing at ${t.toFixed(1)}`);
    }
    const parts = partsOf(one);
    assert.ok(parts[0].from === 0 && parts.every((part, n) => n === 0 || Math.abs(part.from - parts[n - 1].to) < 1e-9), `${name}: the bar has a hole`);
    // each file a story names is in its repository, or is made by it
    const inRepo = (event) => `${event.repo ?? STORIES[name].repo}/${event.path}`;
    const made = new Set(STORIES[name].events.filter((event) => event.how === "added").map(inRepo));
    for (const event of STORIES[name].events) if (event.path) assert.ok(REPOS[event.repo ?? STORIES[name].repo].paths.includes(event.path) || made.has(inRepo(event)), `${name}: ${inRepo(event)}`);
  }
  assert.deepEqual(partsOf(tape("feature")).map((part) => part.who), ["none", "triage", "lead", "builder", "reviewer", "builder", "reviewer", "agentd", "none"]);
});

test("a secret is with a request only in the proxy and beyond it, never on the box's side", () => {
  let [inside, outside] = [0, 0];
  for (let along = 0; along <= 1; along += 0.002) {
    const leg = legOf(along, [2, 0.55, 0.9]);
    if (leg.inside) inside += 1;
    if (leg.inside) assert.equal(leg.sealed, 0, `at ${along.toFixed(3)}`);
    if (leg.sealed === 1) outside += 1;
    assert.ok(leg.sealed === 0 || leg.at[0] >= PROXY, `the secret is on the box's side at ${along.toFixed(3)}`);
  }
  assert.ok(inside > 50 && outside > 50);
});

test("in the secrets proxy a request is a string whose letters slide and are swapped, and on the way back it is the same string again", () => {
  const drawn = (along, more = {}) => {
    const d = new Drawing({ detail: "near", states: false, labels: "none", brief: false, beat: 0 });
    ask(d, "x", { host: "api.service.example", secret: "SERVICE_KEY", along, ...more }, [0, PORT, 0]);
    return d;
  };
  const text = (slot) => lettersOf(slot).filter(({ y }) => Math.abs(y) < LINE / 2).sort((a, b) => a.x - b.x).map((one) => one.text).join("");
  let [open, slid] = [0, 0];
  for (let along = 0; along <= 0.5; along += 0.001) {
    const [out, back] = [along, 1 - along].map((at) => drawn(at));
    // There while the request is in the area, in the middle of its lane.
    assert.equal(out.slots.length, back.slots.length);
    for (const [n, slot] of out.slots.entries()) {
      open++;
      assert.deepEqual([slot.at, slot.seed], [[PROXY + AREA / 2, PORT, 0], back.slots[n].seed]);
      const letters = lettersOf(slot);
      assert.ok(letters.length <= 2 * (slot.room + 2) && letters.every((one) => /^[A-Z0-9]$/.test(one.text) && Math.abs(one.y) <= LINE), "a few capitals");
      slid += letters.some(({ y }) => y !== 0) ? 1 : 0;
      assert.equal(text(slot), text(back.slots[n]), `at ${along.toFixed(3)}: the way back is the way out, the other way round`);
      // A name or a value of a secret has no way to it: another one has the same string.
      assert.deepEqual(slot, drawn(along, { secret: "OTHER" }).slots[n]);
    }
  }
  assert.ok(open > 180 && slid > 0.6 * open, `${open} moments, ${slid} with a letter that slides`);
  // The letters that were there and are there again: some are the same, and most are not.
  const one = { seed: 3, room: 40, open: 1, gone: 0 };
  const [before, after] = [0, 1].map((swapped) => text({ ...one, swapped }));
  const same = [...before].filter((letter, n) => letter === after[n]).length;
  assert.ok(same > 8 && same < 26, `${same} of ${before.length} stay`);
  // It goes by smoothly, and one with no secret has nothing swapped.
  for (let along = 0.17; along < 0.36; along += 0.0005) for (const [n, slot] of drawn(along).slots.entries()) { const next = drawn(along + 0.0005).slots[n]; assert.ok(Math.abs((next ?? slot).gone - slot.gone) < 0.05); }
  assert.equal(drawn(0.26, { secret: null }).slots[0].swapped, 0);
});

test("a lead's note for the next session is written over the code, waits there, and goes into the lead that comes for it", () => {
  const one = tape("feature");
  const from = one.plays[one.record.events.findIndex(({ stage }) => stage === "handoff")];
  const notes = (run) => ofRun(run).scene.marks.filter(({ name, tone }) => name === "paper" && tone === "lead");
  let [was, seen] = [undefined, 0];
  for (let t = from - 1; t < from + 9; t += 0.02) {
    const run = runAt(one, t);
    const [note, more] = notes(run);
    assert.equal(more, undefined, "one note");
    if (note) seen += 0.02;
    if (note && !was) assert.ok(note.size < 3 && t >= from, "it is there at once");
    if (was && !note) assert.ok(was.size < 3 && run.agents.filter(({ role }) => role === "lead").map(({ state }) => state).join() !== "active", "it is gone at once");
    if (note && was) assert.ok(Math.hypot(...note.at.map((v, k) => v - was.at[k])) < 0.1, `at ${t.toFixed(2)}: it jumps`);
    was = note;
  }
  assert.ok(seen > 2.4 && !was, `it is there for ${seen.toFixed(1)} s`);
  assert.equal(notes(runAt(tape("fix"), 12)).length, 0);
  // Between two answers of a box: a lead beside the one that there was.
  const lead = (state) => ({ role: "lead", state, file: null, was: null, since: 9, model: null });
  const run = { ...runAt(tape("fix"), 12), moves: undefined, real: true };
  const [before, after] = [{ ...run, agents: [lead("active")] }, { ...run, agents: [lead("done"), lead("active")] }];
  assert.ok(notes(glide(before, after, 0.7)).length === 1 && notes(glide(before, after, 3)).length === 0 && notes(glide(after, after, 0.7)).length === 0);
});

test("a real run's handoffs are played, whether its harness says when a session ended or not", () => {
  const lead = (id, from, to) => ({ id, agent: "lead", parent: null, model: null, started_at: T(from), ended_at: to === null ? null : T(to), cost_usd: 0 });
  const stages = [["run_started", 0], ["build_started", 5], ["rotated", 61, { from: "a", session: "b" }], ["rotated", 121, { from: "b", session: "c" }], ["run_finished", 200]].map(([stage, at, fields = {}]) => ({ ts: T(at), stage, fields }));
  for (const [ended, order] of [[true, [50, 110]], [false, [60, 120]]]) {
    const sessions = [lead("a", 6, ended ? 50 : null), lead("b", 60, ended ? 110 : null), lead("c", 120, ended ? 190 : null)];
    const one = tapeOf(recordOf({ ...DETAIL, stages, sessions, steps: [], paths: null }));
    assert.deepEqual(one.record.events.filter(({ stage }) => stage === "handoff").map(({ at }) => at), order);
    for (const [n, event] of one.record.events.entries()) if (event.stage === "handoff") {
      const after = runAt(one, one.plays[n] + 1);
      assert.ok(after.moves.note > 0.5 && after.moves.note < 1 && after.agents.at(-1).state === "active", "the lead is there while it writes");
    }
    assert.equal(runAt(one, 99).moves.note, 2);
  }
});

test("each review is a sheet of paper: written while the change is read, then at the beginning of the lane with the others, bright while there is something to do", () => {
  const sheets = (run) => ofRun(run).scene.marks.filter(({ name, tone }) => ["paper", "approval"].includes(name) && tone === "reviewer");
  let [before, most] = [[], 0];
  for (let t = 0; t < tape("feature").length; t += 0.02) {
    const run = runAt(tape("feature"), t);
    const now = sheets(run);
    // One for each review, and the one that is written.
    assert.ok(now.length === run.rounds || (now.length === run.rounds + 1 && run.moves.read < 1), `at ${t.toFixed(2)}: ${now.length} for ${run.rounds}`);
    assert.ok(now.every((one) => one.moves));
    // Each moves a little at a time, and none is there or gone at once.
    for (const [n, one] of before.entries()) if (now[n]) assert.ok(Math.hypot(...one.at.map((v, k) => v - now[n].at[k])) < 0.6, `at ${t.toFixed(2)}: a sheet jumps`);
    if (now.length > before.length) assert.ok(now.at(-1).size < 3, `at ${t.toFixed(2)}: a sheet is there at once`);
    [before, most] = [now, Math.max(most, now.length)];
  }
  assert.equal(most, 2);
  const ended = runAt(tape("feature"), 99);
  const [first, last] = sheets(ended);
  const lane = ofRun(ended).scene.spots.find(({ id }) => id === `run-${ended.id}`).at[2];
  assert.deepEqual([first.name, last.name], ["paper", "approval"], "the last one approves");
  assert.ok([first, last].every(({ at }) => at[0] < stationX(0) - 1.4) && Math.abs(first.at[2] + last.at[2] - 2 * lane) < 1e-9 && first.at[2] < last.at[2], "in the middle of the lane, the newest in front");
  // It is bright until what it sent back is made again.
  const at = (so) => { for (let t = 0; ; t += 0.1) { const run = runAt(tape("feature"), t); if (so(run)) return sheets(run)[0].alpha; } };
  const [todo, done] = [at((run) => run.rounds === 1 && run.moves.round > 1.2), at((run) => run.rounds === 2)];
  assert.ok(todo > 0.95 && done < 0.6, `${todo} and then ${done}`);
  // A box that does not say what a review said has sheets with lines, and none is marked as an approval.
  const live = { ...runAt(tape("feature"), 99), rounds: 3, moves: undefined };
  assert.deepEqual(sheets(live).map(({ name }) => name), ["paper", "paper", "paper"]);
});

test("what no one says is not drawn, and is not none", () => {
  const known = runAt(tape("feature"), 22);
  assert.ok(known.members[0].files.length && known.requests && known.memory);
  const blind = { ...known, members: known.members.map((one) => ({ ...one, changed: null, files: null })), requests: null, memory: null, checks: null, rounds: null, agents: known.agents.map((one) => ({ ...one, file: null, was: null })) };
  const none = { ...blind, members: known.members.map((one) => ({ ...one, changed: false, files: [] })), requests: [], checks: [], rounds: 0 };
  assert.deepEqual(ofRun(blind).scene, ofRun(none).scene, "no file, request or check is made up");
  // a repository no one lists is one block, and no path is claimed
  const { scene } = ofRun(blind, { repos: {}, memory: false });
  assert.equal(scene.spots.filter((spot) => !spot.area && spot.title.includes("/")).length, 0);
  const proxy = scene.wires.find((one) => one.sx === AREA);
  const inside = scene.solids.filter((one) => one.x < proxy.x);
  assert.ok(inside.length < 10, `${inside.length} solids in the room`);
  // a box without an answer shows nothing of what it had
  const lost = seen(alone(known, { state: "unreachable", seen: "14:02" }), { box: "abox-01", run: null }, 1).scene;
  assert.equal(lost.notes.filter((note) => note.id.startsWith("run-")).length, 0);
  // nor does one that is not read, among the others or alone: it says so, and what for
  for (const near of [0, 1]) {
    const bare = (more) => seen(alone(known, { runs: [], sessions: [], units: [], ...more }), { box: near ? "abox-01" : null, run: null }, near).scene;
    const unread = seen(alone(known, { state: "unread", why: "press it to log in" }), { box: near ? "abox-01" : null, run: null }, near).scene;
    assert.ok(unread.solids.length <= bare({}).solids.length && !unread.spots.some(({ id }) => id.startsWith("run-") || id.startsWith("unit-")));
    assert.ok(JSON.stringify(unread.panel.rows).includes("not read yet"));
  }
});

test("each state has its own shape, with no colour but an agent's until a surface asks for the states'", () => {
  const shapes = new Map();
  const queued = { ...runAt(tape("feature"), 0), state: "queued", coming: 0 };
  for (const [state, run] of Object.entries({ queued, working: runAt(tape("feature"), 22), waiting: runAt(tape("waiting"), 99), blocked: runAt(tape("blocked"), 99), cancelled: runAt(tape("cancelled"), 99), done: runAt(tape("feature"), 99) })) {
    assert.equal(run.state, state);
    // the same run but for its state's own marks: what stands in the lane, in greys
    const { scene } = ofRun({ ...run, id: "r", title: "", ref: "#1", repo: "acme/web", members: run.members.map((one) => ({ ...one, repo: "acme/web" })) });
    shapes.set(state, JSON.stringify([...scene.solids, ...scene.wires, ...scene.marks, ...scene.signs].map(({ tone: _tone, mix: _mix, ...one }) => one)));
    for (const one of [...scene.solids, ...scene.wires, ...scene.lines, ...scene.marks, ...scene.signs]) assert.ok(!["ok", "warn", "error"].includes(one.tone), `${state} has a state's colour`);
  }
  assert.equal(new Set(shapes.values()).size, 6);
  const coloured = (name, tone) => { const { scene } = ofRun(runAt(tape(name), 99), {}, { states: true }); return [...scene.solids, ...scene.signs].some((one) => one.tone === tone); };
  assert.ok(coloured("blocked", "error") && coloured("waiting", "warn") && coloured("feature", "ok"));
});

test("a run goes one way: from GitHub and its trigger, by the bot and the stations, to its change and GitHub", () => {
  const way = (scene) => scene.marks.filter((one) => !["globe", "paper", "approval"].includes(one.name)).sort((a, b) => a.at[0] - b.at[0]).map((one) => one.name);
  const end = (name) => way(ofRun(runAt(tape(name), 99)).scene);
  assert.deepEqual(end("feature"), ["github", "message", "bot", "bot", "draft", "github"]);
  assert.deepEqual(end("both"), ["github", "message", "bot", "bot", "draft", "draft", "github"], "a draft for each repository");
  assert.deepEqual(end("question"), ["github", "message", "bot", "bot", "comment", "github"]);
  assert.deepEqual(end("correction"), ["github", "message", "bot", "bot", "draft", "github"]);
  assert.deepEqual(end("blocked"), ["github", "message", "bot", "bot", "github"], "nothing is at the end before something lands there");
  assert.deepEqual(way(ofRun(runAt(tape("feature"), 12)).scene), ["github", "message", "bot", "bot", "github"], "and no plate waits for it");
  assert.ok(GITHUB_IN < TRIGGER && TRIGGER < HULL.x0 && HULL.x0 < EDGE && EDGE < HULL.x1 && HULL.x1 < CHANGE && CHANGE < GITHUB_OUT);
  // What moves never turns back.
  for (const name of NAMES) {
    let coming = -Infinity;
    // Several drafts go side by side: each is held to its own way.
    const going = [];
    const drafts = (scene, z) => scene.marks.filter((one) => ["draft", "comment"].includes(one.name) && one.at[2] === z).map((one) => one.at[0]).sort((a, b) => b - a);
    for (let t = 0; t < tape(name).length; t += 0.05) {
      const run = runAt(tape(name), t);
      const moving = (icon) => ofRun(run).scene.marks.filter((one) => one.name === icon && one.moves).map((one) => one.at[0]);
      if (run.coming > 0 && run.coming < 1) for (const x of moving("message")) { assert.ok(x >= coming - 1e-6, name); coming = x; }
      const { scene } = ofRun(run);
      if (run.going > 0) drafts(scene, scene.marks.find(({ name }) => name === "github").at[2]).forEach((x, n) => { assert.ok(x >= (going[n] ?? -Infinity) - 1e-6, name); going[n] = x; });
    }
  }
});
