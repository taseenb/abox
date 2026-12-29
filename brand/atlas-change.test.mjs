// atlas-change.test.mjs: what a run makes: the change goes one way, through agentd's scan; a secret is only ever in the proxy; nothing jumps.
import { strict as assert } from "node:assert";
import { readdirSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";

import {
  ANGLES, areasOf, asToday, platesOf, projectionOf, REPOS, runAt, playedAt, REST, STORIES, svgFile, tape, tapeOf,
  worldAt,
} from "./atlas/index.ts";
import { ICONS, iconFile } from "./atlas/icons.ts";
import { banksOf } from "./atlas/parts/memory.ts";
import { plotsOf, raisedOf, STILL } from "./atlas/parts/code.ts";
import { leavesOf, parcel, wayOut, WHOLE_AT } from "./atlas/parts/parcel.ts";
import { area } from "./atlas/parts/proxy.ts";
import { Drawing } from "./atlas/draw.ts";
import { AREA, CHANGE, ICON, PORT, PROXY, ROAD_OUT, SCAN, stationX, EDGE } from "./atlas/parts/sizes.ts";
import { driven } from "./atlas/parts/agent.ts";
import { turnOf } from "./atlas/motion.ts";
import { begins } from "./atlas/parts/host.ts";
import { changesOf } from "./atlas/data.ts";
import { panelOf, ROOM } from "./atlas/status.ts";
import { DOCS, WEBSITE } from "./atlas/figures.ts";
import { slotAt } from "./atlas/captions.ts";
import { marksOf } from "./atlas/plates.ts";
import { paint } from "./atlas/paint.ts";
import { BRAND } from "./build.mjs";
import { LOOK, NAMES, PALETTES, VIEWS, alone, beyond, look, ofRun, overlap, read, seen } from "./atlas-fixtures.mjs";

/** The files a run changed in a repository, where they stand over its code. */
const filesOf = (run, repo) => {
  const n = run.members.findIndex((one) => one.repo === repo);
  return run.members[n].files ? raisedOf(REPOS[repo], run.members[n].files, plotsOf(n, run.members.length)) : [];
};

test("a change is one movement: from the code through agentd's scan and the bot to GitHub, whole only past the scan, and not there before it", () => {
  const out = [[ROAD_OUT, PORT, 0], [ROAD_OUT, PORT, 0], [CHANGE, PORT, 0]];
  const tapes = NAMES.flatMap((name) => [[name, tape(name)], [`${name}, as a box keeps it`, tapeOf(asToday(tape(name).record))]]);
  let [crossed, stopped] = [0, 0];
  for (const [name, one] of tapes) {
    const was = [];
    for (let t = 0; t <= one.length; t += 0.02) {
      const run = runAt(one, t);
      if (run.packed <= 0 || run.going >= 1) continue;
      const cx = stationX(run.at);
      const leaves = leavesOf(run);
      const ways = leaves.map((_member, n) => wayOut(run, cx, out, n, leaves.length));
      const ats = ways.map(({ at }) => at);
      const [at] = ats;
      ats.forEach((at, n) => {
        if (was[n]) {
          assert.ok(at[0] >= was[n][0] - 1e-6, `${name}: it turns back at ${t.toFixed(2)}`);
          assert.ok(Math.hypot(...at.map((v, axis) => v - was[n][axis])) < 0.6, `${name}: it jumps at ${t.toFixed(2)}`);
        }
        was[n] = at;
      });
      if (changesOf(run)[0]?.change.what === "answer" || run.state === "cancelled") continue;
      // The bot has them: what comes out of it is a draft (the next test but two).
      if (run.going > 0 && ways.every(({ share }) => share > 1 - 1e-6)) continue;
      const d = new Drawing({ ...LOOK, detail: "near" });
      const files = filesOf(run, leaves[0].repo);
      parcel(d, run, cx, out, (repo) => filesOf(run, repo), { ...STILL, packed: run.packed });
      const past = d.solids.filter((solid) => solid.x > SCAN);
      const before = d.solids.filter((solid) => solid.x < SCAN);
      assert.ok(past.length <= leaves.length * (beyond(ways[0]) < WHOLE_AT ? 8 : 1), `${name}: past the scan each closes into one block`);
      // Where no one says which files, it grows from nothing before the scan.
      if (files.length || run.packed > 0.2) assert.ok(past.length + before.length + d.marks.length + d.wires.length > 0, `${name}: nothing is there at ${t.toFixed(2)}`);
      for (const solid of [...past, ...before]) assert.ok(solid.x - solid.sx / 2 >= SCAN - 1e-6 || solid.x + solid.sx / 2 <= SCAN + 1e-6, `${name}: it is cut where it is scanned`);
      const scan = run.checks?.find((check) => check.name === "scan")?.state;
      if (scan && scan !== "ok" && scan !== "skipped" && run.going === 0) assert.ok(at[0] <= SCAN + 1e-6, `${name}: it is through before its scan, at ${t.toFixed(2)}`);
      if (before.length && past.length) crossed += 1;
      if (run.state === "blocked") stopped += 1;
    }
  }
  assert.ok(crossed > 50 && stopped > 0);
  // Refused by the scan, none of it is out.
  const refused = { ...runAt(tape("blocked"), 99), sent: 0.5, checks: [{ name: "scan", state: "failed" }] };
  const d = new Drawing({ ...LOOK, detail: "near" });
  parcel(d, refused, stationX(refused.at), out, () => [], STILL);
  assert.ok(d.solids.length > 0 && d.solids.every((solid) => solid.x < SCAN));
});

test("agentd scans a change at its own place: the change is whole before the secrets proxy, and lights nothing in it as it crosses it", () => {
  // A push doesn't go through the proxy: only a request opens the slot and lights the floor.
  let [scanned, crosses, asked] = [0, 0, 0];
  for (const name of ["feature", "fix", "both"]) for (let t = 0; t <= tape(name).length; t += 0.05) {
    const run = runAt(tape(name), t);
    const { scene } = ofRun(run);
    const x0 = scene.wires.find((wire) => wire.sx === AREA && wire.sz > 4).x - PROXY - AREA / 2;
    const upright = scene.wires.filter((wire) => wire.sx === 0 && wire.sy > 0 && wire.sz > 0);
    for (const wire of upright) assert.ok(wire.x - x0 <= SCAN + 1e-9, `${name} at ${t.toFixed(2)}: a scan stands at ${wire.x - x0}`);
    if (upright.some(({ x }) => Math.abs(x - x0 - SCAN) < 1e-9)) scanned += 1;
    // The area itself is as long as the room; what lights in it is short.
    const lit = scene.wires.filter((wire) => Math.abs(wire.x - x0 - PROXY - AREA / 2) < 1e-9 && wire.sy === 0 && wire.sz < 2 && wire.alpha > 0.01).length + scene.slots.length;
    if (run.requests.length) asked += lit > 0 ? 1 : 0;
    else assert.equal(lit, 0, `${name} at ${t.toFixed(2)}: the proxy is lit with no request`);
    if (run.requests.length === 0 && run.going === 0 && run.sent > 1 && scene.solids.some((one) => one.x - x0 > PROXY && one.x - x0 < PROXY + AREA && one.sx > 0.6)) crosses += 1;
  }
  assert.ok(scanned > 10 && crosses > 3 && asked > 10, `${scanned} ${crosses} ${asked}`);
});

test("a run that changes two repositories: each has half the code, its own bundle beside the other's, its block past the scan, and its draft", () => {
  const one = tape("both");
  const at = (t) => runAt(one, t);
  const moments = Array.from({ length: Math.ceil(one.length / 0.05) }, (_none, n) => n * 0.05);
  // They are known from the first moment, so the code keeps its place, and no file of one is a file of the other.
  for (const t of moments) assert.deepEqual(at(t).members.map(({ repo }) => repo), ["acme/web", "acme/api"]);
  const end = at(one.length);
  assert.ok(end.members.every(({ files }) => files.some((file) => file.path === "README.md")));
  assert.deepEqual(changesOf(end).map(({ repo, change }) => [repo, change.ref]), [["acme/web", "#164"], ["acme/api", "#92"]]);
  const built = at(moments.find((t) => at(t).packed > 0) - 0.05);
  const [web, api] = built.members.map(({ repo }) => filesOf(built, repo));
  assert.ok(web.every((cell) => cell.at[2] < 0) && api.every((cell) => cell.at[2] > 0));
  // An agent is over the repository whose file it has.
  const inApi = moments.map(at).find((run) => run.agents.some((agent) => agent.state === "active" && agent.file?.repo === "acme/api"));
  assert.ok(inApi);
  // Near by, and in a box where the road turns twice: the two never touch until they are in the bot, on any part of the way.
  for (const gate of [0, -9]) {
    const out = [[ROAD_OUT, PORT, 0], [ROAD_OUT, PORT, gate], [CHANGE, PORT, gate]];
    const seen = { before: 0, past: 0 };
    for (const t of moments) {
      const run = at(t);
      if (run.packed < 1 || run.going > 0) continue;
      const ways = [0, 1].map((n) => wayOut(run, stationX(run.at), out, n, 2));
      const [a, b] = ways.map(({ at }) => at);
      const d = new Drawing({ ...LOOK, detail: "near" });
      parcel(d, run, stationX(run.at), out, (repo) => filesOf(run, repo), { ...STILL, packed: run.packed });
      if (Math.max(a[0], b[0]) < SCAN - 0.5) seen.before = Math.max(seen.before, d.solids.length);
      if (Math.min(...ways.map(beyond)) > WHOLE_AT) seen.past = Math.max(seen.past, d.solids.length);
      if (Math.max(a[0], b[0]) < ROAD_OUT + 0.4) assert.ok(Math.max(Math.abs(a[0] - b[0]), Math.abs(a[2] - b[2])) > 0.7, `they touch at ${t.toFixed(2)}, gate ${gate}: ${a} ${b}`);
    }
    assert.deepEqual(seen, { before: built.members.reduce((sum, { files }) => sum + files.length, 0), past: 2 });
  }
  // Each draft says its number and its repository, and the status how many there are.
  const { scene } = ofRun(end);
  const drafts = scene.spots.filter((spot) => spot.id.startsWith("change-"));
  assert.deepEqual(drafts.map((spot) => [spot.title, spot.rows[0].text]), [["PR draft #164", "acme/web"], ["PR draft #92", "acme/api"]]);
  assert.deepEqual(scene.panel.rows.slice(1, 3).map((row) => row.text), ["delivered as 2 PR drafts", "7 files changed in 2 repositories"]);
  assert.deepEqual(scene.spots.filter((spot) => spot.id.includes(":repo:")).map((spot) => [spot.title, spot.rows[1].branch]), [["acme/web", "abox/163-refunds"], ["acme/api", "abox/163-refunds"]]);
  // The lane's border says both, also where its name is short.
  const border = scene.spots.find((spot) => spot.id === "repo-shop-acme/web");
  assert.deepEqual([border.title, border.rows.slice(0, 2)], ["acme/web + acme/api", ["acme/web", "acme/api"].map((text) => ({ text, branch: "abox/163-refunds" }))]);
  const name = scene.names.find((one) => !one.past);
  assert.deepEqual([name.title, name.short], ["web + api", "web + api"]);
  // One repository has all of the plots; past four, no more are drawn.
  assert.deepEqual([1, 2, 3, 4, 6].map((of) => Array.from({ length: of }, (_none, n) => plotsOf(n, of).length)), [[4], [2, 2], [2, 1, 1], [1, 1, 1, 1], [1, 1, 1, 1, 0, 0]]);
});

const PULLS = ["draft", "comment"];

test("what landed is a queue of things: a new one comes out of the bot and pushes the others on to GitHub, one never lies over another, and none jumps", () => {
  const three = { ...STORIES.both, events: STORIES.both.events.map((event) => (event.stage === "delivery" ? { ...event, changes: [...event.changes, { repo: "acme/docs", change: { ref: "#7", what: "draft", branch: "x", commits: 1 } }] } : event)) };
  const SIZES = [["corner", 640, 400], ["corner", 1120, 530], ["above", 900, 420], ["phone", 350, 580], ["phone", 350, 470]];
  const worlds = [
    ...[tape("both"), tapeOf(three)].map((one) => ({ from: 0, to: one.length + REST, near: 2, step: 0.05, world: (t) => alone(playedAt(one, t)), focus: { box: "abox-01", run: one.record.id }, most: one.drafts.size })),
    ...["office-pc", "cloud-1", "vm-1"].map((box) => ({ from: 0, to: 240, near: 1, step: 0.05, world: worldAt, focus: { box, run: null }, most: 1 })),
  ];
  for (const { from, to, near, step, world, focus, most } of worlds) {
    let [was, together] = [null, 0];
    for (let t = from; t < to; t += step) {
      const now = world(t);
      const { scene } = seen(now, focus, near);
      const [bot, github] = ["bot", "github"].map((name) => scene.marks.filter((one) => one.name === name).at(-1));
      const pulls = scene.marks.filter((one) => PULLS.includes(one.name) && one.at[2] === github.at[2] && one.at[0] >= bot.at[0]).sort((a, b) => b.at[0] - a.at[0]);
      together = Math.max(together, pulls.filter(({ size }) => size === ICON.thread).length);
      // A new one is small and at the bot; every other was near its place a moment ago, and one that is gone was at GitHub.
      const whole = pulls.filter(({ size }) => size > 0.55 * ICON.thread);
      if (was) for (const one of whole) assert.ok(was.some((old) => Math.abs(old.at[0] - one.at[0]) < 0.6), `${focus.box} at ${t.toFixed(2)}: one comes from nowhere`);
      if (was) for (const old of was.filter(({ size }) => size > 0.55 * ICON.thread)) assert.ok(pulls.some((one) => Math.abs(old.at[0] - one.at[0]) < 0.6), `${focus.box} at ${t.toFixed(2)}: one is gone at once`);
      if (pulls.length > 1) for (const [angle, w, h] of SIZES) {
        const { scene: own, p } = seen(now, focus, near, { angle, w, h });
        const all = own.marks.filter((one) => PULLS.includes(one.name) && one.at[2] === github.at[2] && one.at[0] >= bot.at[0] && one.size > 0.55 * ICON.thread);
        all.forEach((a, n) => all.slice(n + 1).forEach((b) => assert.ok(!overlap(p, a, b), `${focus.box} at ${t.toFixed(2)}, ${angle} ${w}: one lies over another`)));
      }
      was = pulls;
    }
    assert.ok(together >= most, `${focus.box}: ${together} of ${most} are seen together`);
  }
});

test("what goes through the harness lights it up and turns it: it is still before and after, and ends each turn as it began", () => {
  const cubeAt = (beat) => { const d = new Drawing({ ...LOOK, detail: "near", beat }); driven(d, [0, 0, 0], [3, 0, 0], turnOf(beat)); return d.solids[0]; };
  const [still, moving] = [[], []];
  for (let t = 0; t < 10.75; t += 0.02) {
    const [turn, next] = [turnOf(t), turnOf(t + 0.02)];
    const turns = next.turned > turn.turned + 1e-9;
    if (turn.through > 0.5) moving.push(cubeAt(t).lit);
    if (turn.through === 0) { still.push(cubeAt(t).lit); assert.ok(!turns || next.through > 0, `it turns with nothing in it at ${t.toFixed(2)}`); }
    assert.ok(next.turned >= turn.turned - 1e-9 || next.turned === 0, `it turns back at ${t.toFixed(2)}`);
    assert.ok(next.turned === 0 || (next.turned - turn.turned) * 90 < 9, `it jumps at ${t.toFixed(2)}`);
  }
  assert.ok(moving.length > 50 && still.length > 50 && Math.min(...moving) > Math.max(...still));
  assert.equal(turnOf(10.74).turned % 1, 0);
  // Turned, it shows its top and the sides that look at the eye, whichever they are.
  const faces = (turn, angle) => {
    const d = new Drawing({ ...LOOK, detail: "near" });
    d.cube([0, 0, 0], 1, "ink", 1, turn);
    const styles = [];
    paint(d, projectionOf({ ...ANGLES[angle].run, at: [0, 0, 0], zoom: 30 }, 200, 200), new Proxy({ fine: true, shape: (_points, _closed, style) => styles.push(style) }, { get: (pen, name) => pen[name] ?? (() => undefined) }));
    return styles.filter((style) => style.startsWith("F")).length;
  };
  assert.deepEqual([0, 0.4, 0.8, 1.2].map((turn) => faces(turn, "corner")), [3, 3, 3, 3]);
  assert.equal(faces(0.4, "above"), 1);
});

test("a run's gate, alone: the secrets proxy, the service and the request in the picture at every moment, tied names, and one line that says what goes through", () => {
  const SIZES = [["corner", 536, 340], ["corner", 720, 400], ["corner", 350, 260], ["corner", 320, 216], ["phone", 358, 520]];
  const said = new Set();
  for (const name of ["fix", "both", "blocked"]) for (let t = 6; t < tape(name).length; t += 0.4) {
    const run = runAt(tape(name), t);
    const focus = { box: "abox-01", run: run.id, part: "gate" };
    for (const [angle, w, h] of SIZES) {
      const { scene, p } = seen(alone(run), focus, 2, { angle, w, h, labels: ["proxy", "service"] });
      const at = `${name} at ${t.toFixed(1)}, ${angle} ${w}`;
      const inPicture = ([x, y]) => x >= 0 && y >= 0 && x <= w && y <= h;
      const [proxy] = scene.wires.filter((wire) => wire.sx === AREA && wire.sz > 4);
      for (const side of [-0.5, 0.5]) assert.ok(inPicture(p.at(proxy.x, 0, proxy.z + side * proxy.sz)), `${at}: the secrets proxy`);
      // The request is a cube, and in the secrets proxy a string: one of the two, or the one as it turns into the other.
      const shells = scene.wires.filter((wire) => wire.sx === 0.52 && wire.sy === 0.52 && wire.tone === "ink");
      assert.equal(Math.min(shells.length + scene.slots.length, 1), run.requests.filter(({ along }) => along > 0.06 && along < 0.94).length, at);
      for (const { middle: [x, y], whole: [a, b], sides: [[ax, ay], [bx, by]] } of scene.slots.map((slot) => slotAt(slot, p))) for (const s of [-1, 1]) for (const t of [-1, 1]) assert.ok(inPicture([x + s * a * ax + t * b * bx, y + s * a * ay + t * b * by]), `${at}: the string`);
      for (const one of shells) assert.ok(inPicture(p.at(one.x, one.y, one.z)), `${at}: the request`);
      // An icon is there whole, or not at all.
      for (const { mark, middle: [x, y], side } of marksOf(scene, p)) assert.ok(mark.moves || (x >= side / 2 && y >= side / 2 && x <= w - side / 2 && y <= h - side / 2), `${at}: ${mark.name}`);
      assert.equal(marksOf(scene, p).filter(({ mark }) => mark.name === "globe").length, run.requests.some(({ along }) => along > 0.01 && along < 0.99) ? 1 : 0, at);
      const plates = platesOf(scene, p);
      assert.deepEqual(plates.map(({ id }) => id.replace(/-.*/, "")).sort(), ["example", "proxy", ...(scene.marks.some((mark) => mark.name === "globe") ? ["service"] : []), "status"], at);
      const all = plates.flatMap((plate) => areasOf(plate).map((area) => ({ ...area, id: plate.id })));
      for (const [n, a] of all.entries()) for (const b of all.slice(n + 1)) assert.ok(a.x >= b.x + b.w || b.x >= a.x + a.w || a.y >= b.y + b.h || b.y >= a.y + a.h, `${at}: ${a.id} is on ${b.id}`);
      const status = plates.find(({ id }) => id === "status");
      assert.ok(status.x + status.w <= ROOM.gate.w && h - status.y <= ROOM.gate.h && status.rows.length === 0, at);
      said.add(status.title);
    }
  }
  assert.deepEqual([...said].sort(), ["An empty place for the secret", "No agent has a secret", "The answer comes back", "The answer has no secret", "The secret joins the request", "The secret stays in the proxy", "The service gets the secret", "agentd scans the change"]);
});

test("each still of the secrets proxy shows the step that its text says", () => {
  const says = (figure) => panelOf(figure.world(figure.still), figure.focus).title;
  assert.deepEqual(["secret-ask", "secret-added", "secret-answer", "secret-clean"].map((name) => says(DOCS[name])),
    ["An empty place for the secret", "The secret joins the request", "The service gets the secret", "The answer has no secret"]);
  assert.equal(says(WEBSITE.control), "The secret joins the request");
});

test("the secrets proxy is an area on the floor, with nothing that stands in it until something comes", () => {
  const d = new Drawing({ ...LOOK, detail: "near" });
  area(d, -4, 4);
  assert.deepEqual([d.solids, d.lines, d.marks, d.signs].map((list) => list.length), [0, 0, 0, 0]);
  assert.deepEqual(d.wires.map(({ x, sx, sy, sz }) => [x, sx, sy, sz]), [[PROXY + AREA / 2, AREA, 0, 8]]);
  // A scan stands there only while there is a thing to scan.
  const scans = (run) => ofRun(run).scene.wires.filter((wire) => wire.sx === 0 && wire.sy > 0).length;
  assert.equal(scans(runAt(tape("feature"), 12)), 0);
  const one = tape("feature");
  assert.ok(Array.from({ length: one.length * 10 }, (_none, n) => scans(runAt(one, n / 10))).filter((many) => many > 0).length > 5);
});

test("nothing jumps: from one frame to the next, no solid and no outline appears, goes, moves or lights by more than a small step", () => {
  const STEP = 1 / 30;
  // What is hardly there may come and go. Past the scan a change's cells are cut from it and close into one.
  const seenOf = ({ scene }) => [
    ...scene.solids.filter((one) => one.lit * Math.min(1, Math.min(one.sx, one.sy, one.sz) * 6.6) > 0.02).map((one) => ({ ...one, light: one.lit, kind: 0, much: one.lit * Math.min(1, Math.min(one.sx, one.sy, one.sz) * 6.6) })),
    ...scene.wires.map((one) => ({ ...one, light: one.alpha, kind: 1, much: one.alpha * Math.min(1, Math.max(one.sx, one.sy, one.sz) * 3.3) })),
  ];
  for (const name of NAMES) {
    const one = tape(name);
    let was = null;
    for (let t = 0; t <= one.length + REST; t += STEP) {
      const { scene, p: _p } = ofRun(playedAt(one, t), {}, { labels: "none" });
      const now = seenOf({ scene });
      const gate = scene.wires.find((wire) => wire.sx === AREA).x - AREA / 2 - (EDGE - SCAN);
      if (was) for (const [these, those, word] of [[now, was, "comes"], [was, now, "goes"]]) for (const a of these) {
        if (a.much < 0.35 || (a.kind === 0 && a.x > gate - 0.4)) continue;
        const like = those.some((b) => b.kind === a.kind
          && Math.hypot(a.x - b.x, a.y - b.y, a.z - b.z) / 0.35 + Math.max(Math.abs(a.sx - b.sx), Math.abs(a.sy - b.sy), Math.abs(a.sz - b.sz)) / 0.25 + Math.abs(a.light - b.light) / 0.25 < 1.5);
        assert.ok(like, `${name} at ${t.toFixed(2)}: ${a.kind ? "an outline" : "a solid"} ${word} in one frame, ${a.tone} at ${a.x.toFixed(1)}, ${a.y.toFixed(1)}, ${a.z.toFixed(1)}`);
      }
      was = now;
    }
    // It ends as it begins: the first frame of the next time finds the lane empty.
    const [last, first] = [one.length + REST, 0].map((t) => ofRun(playedAt(one, t)).scene.solids.length);
    assert.equal(last, first, `${name}: the lane is empty at the end`);
  }
});

test("Memory is a repository's, and a project has one more: never the box's", () => {
  assert.deepEqual(banksOf({ name: "shop", repos: ["acme/web", "acme/api"] }), ["shop", "acme/web", "acme/api"]);
  assert.deepEqual(banksOf({ name: "acme/docs", repos: ["acme/docs"] }), ["acme/docs"]);
  for (const name of NAMES) for (const event of STORIES[name].events) if (event.bank) assert.ok([STORIES[name].project, STORIES[name].repo].includes(event.bank), name);
  const banks = (more) => ofRun(runAt(tape("feature"), 22), more).scene.notes.filter((note) => note.id.startsWith("bank-")).length;
  assert.deepEqual([banks({}), banks({ memory: false })], [3, 0]);
  // In a box each bank says whose it is, and a project's own is told from its repositories' by its height.
  const { scene } = seen(worldAt(10), ...VIEWS[1]);
  const spots = scene.spots.filter((spot) => spot.id.startsWith("bank-shop-"));
  assert.deepEqual(spots.map((spot) => spot.title), ["Memory of project shop", "Memory of acme/web", "Memory of acme/api"]);
  assert.ok(spots[0].at[1] > spots[1].at[1] && spots[1].at[1] === spots[2].at[1]);
});

test("each icon is one path in both pens and in its own file, and GitHub's is only ever in the page's ink", () => {
  for (const [name, icon] of Object.entries(ICONS)) assert.equal(read(BRAND, "atlas", "icons", `${name}.svg`), iconFile(icon), `${name}: run node brand/atlas/gallery/icons.mjs`);
  assert.equal(readdirSync(join(BRAND, "atlas", "icons")).filter((name) => name.endsWith(".svg")).length, Object.keys(ICONS).length);
  for (const states of [false, true]) for (const name of NAMES) for (const one of ofRun(runAt(tape(name), 99), {}, { states }).scene.marks) if (["github", "bot"].includes(one.name)) assert.equal(one.tone, "ink");
});

test("the same moment is the same drawing, byte for byte, and every number in it is one", () => {
  const draw = (clock) => VIEWS.map(([focus, near]) => { const { scene, p } = seen(worldAt(clock), focus, near); return svgFile(scene, p, PALETTES.dark, "abox"); }).join("");
  const first = draw(10);
  for (const clock of [0, 24, 333.3]) assert.ok(!/NaN|Infinity|undefined/.test(draw(clock)), `at ${clock}`);
  assert.equal(draw(10), first, "other moments in between change nothing");
});
