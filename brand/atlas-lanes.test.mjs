// atlas-lanes.test.mjs: the lanes, the agents, the tooltip, Memory and the services outside.
import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  areasOf, boxOf, eyeOn, holdsOf, platesOf, projectionOf, recordOf, runAt, sceneOf, tape, tapeOf, worldAt,
} from "./atlas/index.ts";
import { rack, recall } from "./atlas/parts/memory.ts";
import { HOVER } from "./atlas/parts/code.ts";
import { area } from "./atlas/parts/proxy.ts";
import { Drawing } from "./atlas/draw.ts";
import { AREA } from "./atlas/parts/sizes.ts";
import { session } from "./atlas/parts/session.ts";
import { Tooltip } from "./atlas/tooltip.ts";
import { rowsOf } from "./atlas/parts/box.ts";
import { angleOf, EVERY, NARROW, nearOf } from "./atlas/figure.ts";
import { aheadOf } from "./atlas/data.ts";
import { roomOf } from "./atlas/scene.ts";
import { DOCS, WEB_UI, WEBSITE } from "./atlas/figures.ts";
import { AXES, globeLines } from "./atlas/globe.ts";
import { marksOf, skewOf, tiltOf } from "./atlas/plates.ts";
import { DETAIL, LOOK, NAMES, T, alone, ofRun, overlap, read, seen } from "./atlas-fixtures.mjs";

test("a box has a lane for each run and no empty one: a lane opens as its run comes and closes behind it, the others make room, and the computer is as large as they need", () => {
  const STEP = 1 / 30;
  for (const name of ["vm-1", "office-pc", "cloud-1"]) {
    let [was, outside, eye] = [null, null, null];
    const ends = new Set();
    const counts = new Set();
    for (let clock = 0; clock < 240; clock += STEP) {
      const world = worldAt(clock);
      const box = world.boxes.find((one) => one.name === name);
      const { rows, near, end } = rowsOf(box);
      assert.deepEqual(rows.map(({ run }) => run.id).sort(), box.runs.map(({ id }) => id).sort(), "a lane for each run");
      // Side by side, from the far side to the near one, and inside the room.
      rows.forEach((row, n) => { const before = rows[n - 1]; if (before) assert.ok(row.z - row.wide / 2 >= before.z + before.wide / 2 - 1e-9, `${name} at ${clock.toFixed(2)}: two lanes overlap`); });
      if (rows.length) assert.ok(rows.at(-1).z + rows.at(-1).wide / 2 <= near + 1e-9);
      counts.add(rows.filter(({ share }) => share === 1).length);
      const now = { near, end, at: new Map(rows.map(({ id, z, wide }) => [id, [z, wide]])) };
      if (was) {
        assert.ok(Math.abs(now.end - was.end) < 0.5 && Math.abs(now.end - now.near - (was.end - was.near)) < 1e-9, `${name} at ${clock.toFixed(2)}: the computer grows and shrinks with its room`);
        assert.ok(Math.abs(now.near - was.near) < 0.5, `${name} at ${clock.toFixed(2)}: the room jumps`);
        for (const [id, [z, wide]] of now.at) { const [z0, wide0] = was.at.get(id) ?? [z, 0]; assert.ok(Math.abs(z - z0) < 0.5 && Math.abs(wide - wide0) < 0.5, `${name} at ${clock.toFixed(2)}: ${id} jumps`); }
        for (const [id, [, wide]] of was.at) if (!now.at.has(id)) assert.ok(wide < 0.5, `${id} goes at once`);
      }
      was = now;
      if (Math.round(clock / STEP) % 60 === 0) {
        const { scene, p } = seen(world, { box: name, run: null }, 1);
        const still = JSON.stringify(scene.marks.filter((mark) => mark.name === "github" || mark.name === "bot").map(({ at }) => at));
        // The eye stays too, so the computer is seen to shrink and to grow.
        assert.deepEqual(p.at(0, 0, 0).map((v) => +v.toFixed(6)), eye ?? p.at(0, 0, 0).map((v) => +v.toFixed(6)), `${name} at ${clock.toFixed(2)}: the eye moved`);
        eye = p.at(0, 0, 0).map((v) => +v.toFixed(6));
        ends.add(end.toFixed(1));
        assert.equal(still, outside ?? still, `${name} at ${clock.toFixed(2)}: something outside the room moved`);
        outside = still;
      }
    }
    // One that has no more than one run at a time is as large as one lane.
    assert.ok(counts.size > 1 && (ends.size > 1 || name === "vm-1"), `${name}: its lanes come and go, and it is as large as they need`);
    if (name === "office-pc") assert.deepEqual([...counts].sort(), [2, 3, 4]);
  }
  // With nothing to do there is a room and no lane.
  const { rows, near } = rowsOf({ ...worldAt(0).boxes[0], runs: [], sessions: [], deep: undefined });
  assert.ok(rows.length === 0 && Number.isFinite(near));
});

test("the website's two modes are a pair: the same sizes, each with its own lane and no status", () => {
  const { autonomous, direct } = WEBSITE;
  assert.deepEqual(autonomous.sizes, direct.sizes);
  assert.deepEqual([autonomous.status, direct.status], [false, false]);
  assert.ok(autonomous.focus.run && direct.focus.part === "session");
});

test("an agent stays over the middle of its code: only its line goes from file to file, over what is between them, and what it touches lights up as it lands", () => {
  let [moves, lit] = [0, 0];
  for (const name of NAMES) for (let t = 0; t < tape(name).length; t += 0.1) {
    const run = runAt(tape(name), t);
    const { scene } = ofRun(run);
    const cx = scene.spots.find(({ id }) => id === `run-${run.id}`).at[0];
    for (const role of ["triage", "lead", "builder"]) {
      const there = run.agents.filter((one) => one.role === role && one.state === "active" && one.came > 0.6);
      const bodies = scene.glows.filter((one) => one.tone === role);
      if (!there.length || there.length !== bodies.length || aheadOf(run)?.role !== role) continue;
      const row = scene.glows[0].at[2];
      const middle = bodies.reduce((sum, { at }) => sum + at[0], 0) / bodies.length;
      assert.ok(Math.abs(middle - cx) < 1e-6, `${name} at ${t.toFixed(1)}: ${role} is not over the middle`);
      for (const { at } of bodies) assert.ok(Math.abs(at[1] - HOVER) < 1e-6 && at[2] === row, `${name} at ${t.toFixed(1)}: ${role} moves`);
      const lines = scene.lines.filter((line) => line.tone === role && !line.floor);
      assert.equal(lines.length, there.length, `${name} at ${t.toFixed(1)}: a line each`);
      for (const one of there) if (one.file && one.was && one.since < 0.4) moves += 1;
      if (there.some((one) => one.file && one.since > 0.7) && scene.solids.some((one) => one.tone === role && one.mix > 0.5 && one.y < HOVER - 0.6)) lit += 1;
    }
  }
  assert.ok(moves > 20 && lit > 100, `${moves} ${lit}`);
});

test("a tooltip takes its place once and keeps it: straight up over its thing, on a line that touches no word and no icon, whatever goes on in the picture", () => {
  const world = worldAt;
  const view = (t, focus, near, w, h, asked) => { const now = world(t); const eye = eyeOn(holdsOf(now, focus), angleOf(undefined, focus, w, h), w, h, roomOf(focus)); return { scene: sceneOf(now, focus, near, { ...LOOK, brief: w < NARROW, beat: t, asked, zoom: eye.zoom }), p: projectionOf(eye, w, h) }; };
  const focus = { box: "office-pc", run: null };
  let [kept, up, all] = [0, 0, 0];
  for (const [w, h] of [[1120, 530], [720, 520], [350, 560]]) for (const start of [3, 10, 24, 41]) {
    const first = view(start, focus, 1, w, h);
    for (const { id } of first.scene.spots) {
      if (id === "trigger") continue;
      const tip = new Tooltip();
      tip.ask(first.scene.spots.find((spot) => spot.id === id));
      const others = (plates) => plates.filter((plate) => plate.id !== id).map(({ id, x, y }) => `${id} ${x} ${y}`);
      let last = null;
      for (let t = start; t < start + 8; t += 0.25) {
        const { scene, p } = view(t, focus, 1, w, h, id);
        const spot = tip.in(scene);
        if (!spot) break;
        const plates = platesOf(scene, p, new Map(), spot, tip.held);
        // No label makes room for it.
        assert.deepEqual(others(plates), others(platesOf(scene, p)), `${id}: a label moves for the tooltip`);
        const plate = plates.find((one) => one.id === id);
        if (!plate?.held) break;
        tip.keep(plates);
        assert.ok(plate.x >= 0 && plate.y >= 0 && plate.x + plate.w <= w && plate.y + plate.h <= h, `${id} at ${t}, ${w}: out of the picture`);
        const [x, y] = p.at(...(spot.root ?? spot.at).map((v, n) => v + plate.held.at[n]));
        if (last) assert.deepEqual(plate.held.at.map((v) => +v.toFixed(6)), last.plate.held.at.map((v) => +v.toFixed(6)), `${id}: it holds on to another place`);
        if (last) {
          // It goes with its thing and with nothing else; the edge that its line comes to stays where it was when it says more.
          const near = (one) => one.y + (one.held.way[1] < 0 ? one.h : 0);
          const far = (one) => one.x + (one.held.way[0] < 0 ? one.w : 0);
          const jump = Math.hypot(far(plate) - far(last.plate) - (x - last.x), near(plate) - near(last.plate) - (y - last.y));
          assert.ok(jump <= 3 || [plate, last.plate].some((one) => one.x <= 3 || one.y <= 3 || one.x + one.w >= w - 3 || one.y + one.h >= h - 3), `${id} at ${t}, ${w}: it moves by ${jump.toFixed(1)} on its own`);
          assert.ok(plate.w >= last.plate.w, `${id}: it shrinks`);
          kept += 1;
        } else {
          all += 1;
          if (plate.held.way[1] === -1) up += 1;
          const [from, to] = plate.leader ?? [[0, 0], [0, 0]];
          if (plate.held.way[1] === -1) assert.equal(from[0], to[0], `${id}: its line is not straight up`);
          for (const other of plates) if (other !== plate && plate.leader) for (const area of areasOf(other)) assert.ok(from[0] < area.x || from[0] > area.x + area.w || Math.max(from[1], to[1]) < area.y || Math.min(from[1], to[1]) > area.y + area.h || plate.held.way[1] !== -1 || other.of === id, `${id} at ${t}, ${w}: its line is over ${other.id}`);
        }
        last = { plate, x, y };
      }
    }
  }
  assert.ok(kept > 1500 && up / all > 0.85, `${kept} kept, ${up} of ${all} are up`);
});

test("Memory is read and kept as things are: a card that is read comes up and goes down in its place, and one that is kept goes to the next free place and stays there", () => {
  const unit = { name: "acme/web", repos: ["acme/web"] };
  /** The cards and free places of the bank, and what is on its way, at a moment of a use. */
  const at = (memory, stays = 1) => {
    const [bank, way] = [0, 1].map(() => new Drawing({ ...LOOK, detail: "near", beat: 0 }));
    rack(bank, unit, [{ memory: { bank: "acme/web", recalled: 0, last: memory.recalled ?? 0, kept: 0, ...memory }, stays }]);
    recall(way, unit, { bank: "acme/web", recalled: 0, last: memory.recalled ?? 0, kept: 0, ...memory }, 7, -3);
    return { cards: bank.solids.slice(1), free: bank.wires, way: way.solids, dashes: way.lines };
  };
  const still = at({ ago: 99 });
  assert.deepEqual([still.cards.length, still.free.length, still.way.length], [4, 3, 0]);
  let [up, sent] = [0, 0];
  for (let ago = 0; ago < 4; ago += 0.05) {
    const { cards, free, way, dashes } = at({ recalled: 2, ago });
    assert.deepEqual([cards.length, free.length, dashes.length], [4, 3, 0], "a read takes nothing from the bank, and draws no path");
    cards.forEach((card, n) => assert.equal(card.x, still.cards[n].x));
    up = Math.max(up, cards.filter((card, n) => card.y > still.cards[n].y + 0.1).length);
    sent = Math.max(sent, way.length);
  }
  assert.ok(up === 2 && sent >= 4, `${up} up, ${sent} on their way`);
  assert.deepEqual(at({ recalled: 2, ago: 4 }).cards, still.cards, "each card is where it was");
  // A card that is kept: one card all along, from the code to its place. What was on its way is what stands there.
  let last = null;
  for (let ago = 0.1; ago < 4; ago += 1 / 60) {
    const { cards, way } = at({ kept: 1, ago });
    const mine = [...way, ...cards.slice(4)].map((one) => ({ ...one, z: way.length ? one.z + 3 : one.z }));
    assert.equal(mine.length, 1, `${ago.toFixed(2)}: there is one card`);
    if (last) assert.ok(Math.hypot(mine[0].x - last.x, mine[0].y - last.y, mine[0].z - last.z) < 0.4 && Math.abs(mine[0].sy - last.sy) < 0.1, `${ago.toFixed(2)}: it jumps`);
    last = mine[0];
  }
  const kept = at({ kept: 1, ago: 99 });
  assert.deepEqual([kept.cards.length, kept.free.length], [5, 2]);
  assert.equal(kept.cards[4].x, still.free[0].x, "the next free place");
  assert.equal(kept.cards[4].lit, still.cards[0].lit, "it is a card as the others");
  assert.deepEqual([at({ kept: 9, ago: 99 }).free.length, at({ kept: null, recalled: 40, ago: 0.8 }).cards.length], [0, 4]);
  // As its run leaves, the place is free again.
  assert.deepEqual([at({ kept: 1, ago: 99 }, 0).cards.length, at({ kept: 1, ago: 99 }, 0).free.length], [4, 3]);
});

test("the memory bank that the pointer is on is lit, and no other thing changes, near by and in the whole box", () => {
  const world = worldAt(10);
  const { runs } = world.boxes.find(({ name }) => name === "office-pc");
  for (const [focus, near] of [[{ box: "office-pc", run: null }, 1], [{ box: "office-pc", run: runs[0].id }, 2]]) {
    const plain = seen(world, focus, near).scene;
    const banks = plain.spots.filter(({ id }) => id.startsWith("bank-"));
    assert.ok(banks.length > 1);
    for (const { id, at } of banks) {
      const { solids, wires } = seen(world, focus, near, { asked: id }).scene;
      assert.deepEqual([solids.length, wires.length], [plain.solids.length, plain.wires.length]);
      const lit = solids.filter((one, n) => one.lit !== plain.solids[n].lit);
      const free = wires.filter((one, n) => one.alpha !== plain.wires[n].alpha);
      assert.deepEqual([lit.length, free.length], [5, 3], `${id}: its base, its four cards and its three free places`);
      for (const one of lit) assert.ok(Math.abs(one.x - at[0]) < 1.3 && one.lit > 0.5, id);
    }
  }
});

test("a lane is one run: no repository has two at a time in an example, a second one has a border of its own, and a session is in no lane and no group", () => {
  for (let clock = 0; clock < 300; clock += 1) for (const { name, runs } of worldAt(clock).boxes) assert.equal(new Set(runs.map(({ repo }) => repo)).size, runs.length, `${name} at ${clock}: two runs on a repository`);
  // A limit of two: each run has a lane with a border round it alone, and the repository has its name once.
  const [one, two] = [runAt(tape("feature"), 60), { ...runAt(tape("feature"), 40), id: "r-2" }];
  const { scene } = seen({ client: "l", host: "GitHub", boxes: [{ ...boxOf(one), runs: [one, two] }] }, { box: "abox-01", run: null }, 1);
  const lanes = scene.spots.filter((spot) => spot.id.startsWith("repo-"));
  assert.deepEqual([lanes.length, scene.names.filter(({ past }) => !past).length], [2, 1]);
  assert.ok(lanes[0].area[2][2] < lanes[1].area[0][2] || lanes[1].area[2][2] < lanes[0].area[0][2], "the borders are apart");
  // The middle of each is where its run and its requests go.
  for (const run of [one, two]) { const [, , z] = scene.spots.find(({ id }) => id === `run-${run.id}`).at; assert.ok(lanes.some(({ area }) => Math.abs((area[0][2] + area[2][2]) / 2 - z) < 1e-9), "a run is in the middle of its lane"); }
  // A person's session: outside the agents' room, clear of the secrets proxy, and of every project and repository.
  for (const box of worldAt(24).boxes.filter(({ sessions }) => sessions.length)) {
    const { scene: whole } = seen(worldAt(24), { box: box.name, run: null }, 1);
    const [desk] = whole.spots.filter((spot) => spot.id.startsWith("session-"));
    const proxy = whole.wires.find((wire) => wire.sx === AREA && wire.sz > 4);
    assert.ok(desk.area[0][2] > proxy.z + proxy.sz / 2, "outside the room, whose end is the proxy");
    for (const spot of whole.spots.filter((other) => other.area && other !== desk)) assert.ok(spot.area[2][2] < desk.area[0][2], `${spot.id} is apart from it`);
    assert.ok(whole.names.some(({ id, title }) => id === desk.id && title === "direct mode"));
    // It is of no repository's counts.
    for (const spot of whole.spots.filter(({ id }) => /^(repo|project)-/.test(id))) assert.ok(!spot.rows.some(({ text }) => /direct mode/.test(text)), spot.id);
  }
});

test("an icon's caption is tied by a short line to the middle of its square's top", () => {
  const run = runAt(tape("fix"), 99);
  for (const [angle, w, h] of [["corner", 720, 420], ["corner", 1100, 360], ["above", 900, 560]]) {
    const { scene, p } = ofRun(run, {}, { angle, w, h });
    const plate = platesOf(scene, p, new Map(), scene.spots.find(({ id }) => id === "change")).find(({ id }) => id === "change");
    const { middle: [x, y], side } = marksOf(scene, p).find(({ mark }) => mark.name === "draft");
    const [, [dx, dy]] = skewOf(p, side);
    const [from, to] = plate.leader;
    assert.ok(Math.hypot(from[0] - (x - dx / 2), from[1] - (y - dy / 2)) < 1e-6, `${angle} ${w}: from the middle of the top`);
    assert.ok(to[0] === from[0] && from[1] - to[1] <= 18 && from[1] > to[1], `${angle} ${w}: a short line, straight up`);
    assert.ok(Math.abs(plate.y + plate.h - to[1]) <= 1 && plate.x <= to[0] && plate.x + plate.w >= to[0], `${angle} ${w}: to the caption`);
  }
  // Of several drafts each has its icon, and a caption with a line as short, on a phone too.
  const SIZES = [["corner", 720, 420], ["corner", 1100, 360], ["above", 900, 560]];
  for (const [name, sizes] of [["fix", [...SIZES, ["phone", 366, 640]]], ["both", SIZES]]) for (const [angle, w, h] of sizes) {
    const { scene, p } = ofRun(runAt(tape(name), 99), {}, { angle, w, h });
    const drafts = scene.spots.filter(({ id }) => id.startsWith("change"));
    assert.equal(marksOf(scene, p).filter(({ mark }) => mark.name === "draft").length, drafts.length, `${name}, ${angle} ${w}: an icon for each`);
    for (const spot of drafts) {
      const [from, to] = platesOf(scene, p, new Map(), spot).find(({ id }) => id === spot.id).leader;
      assert.ok(Math.hypot(from[0] - to[0], from[1] - to[1]) <= 18.01, `${name}, ${angle} ${w}: ${spot.id} has a long line`);
    }
  }
});

test("the name of a repository with one run opens that run, and with two it opens none", () => {
  const [one, two] = [runAt(tape("feature"), 6), runAt(tape("fix"), 6)];
  const opens = (runs, focus = { box: "abox-01" }) => {
    const { scene } = seen({ client: "l", host: "GitHub", boxes: [{ ...boxOf(one), runs }] }, focus, focus.run ? 2 : 1);
    return scene.names.filter((name) => !name.past).map((name) => scene.spots.find(({ id }) => id === name.id)?.opens ?? null);
  };
  assert.deepEqual(opens([one]), [`run:${one.id}`]);
  assert.deepEqual(opens([one, { ...two, repo: one.repo, project: one.project, members: one.members }]), [null]);
  assert.deepEqual(opens([one], { box: "abox-01", run: one.id }), [null]);
});

test("a run that gave its task back is over: its record is no longer at work", () => {
  const { run, stages } = DETAIL;
  const record = tapeOf(recordOf({ ...DETAIL, run: { ...run, outcome: "released", reason: null, change: null }, stages: [...stages.slice(0, 2), { ts: T(333), stage: "claim_released", fields: {} }] }));
  assert.equal(runAt(record, record.length).state, "done");
});

test("a globe is a ball: its lines are on its near half, inside its edge, and turn without a jump", () => {
  const dot = (a, b) => a.reduce((sum, v, n) => sum + v * b[n], 0);
  AXES.forEach((a, n) => AXES.forEach((b, m) => assert.ok(Math.abs(dot(a, b) - (n === m ? 1 : 0)) < 0.002, "the axes are square to each other")));
  // Which line is which changes as one goes round the edge, so a line is compared with the nearest one before it.
  const gap = (a, b) => Math.max(...a.map(([x, y]) => Math.min(...b.flat().map(([u, v]) => Math.hypot(x - u, y - v)))));
  for (let t = 0, had = globeLines(0); t < 24; t += 1 / 60) {
    const lines = globeLines(t);
    assert.ok(lines.length === 6 && lines.flat().every(([x, y]) => Math.hypot(x, y) < 1.01), `at ${t}`);
    assert.ok(lines.every((line) => gap(line, had) < 0.08), `a line jumps at ${t}`);
    had = lines;
  }
  assert.ok(gap(globeLines(3)[1], globeLines(0)) > 0.1, "it turns");
});

test("a service outside has its name, small and at its globe, for as long as that is there; GitHub's mark needs none", () => {
  const run = (t) => runAt(tape("feature"), t);
  let named = 0;
  for (let t = 0; t < 60; t += 0.5) for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 820, 560], ["above", 1180, 720], ["phone", 390, 640]]) {
    const { scene, p } = ofRun(run(t), {}, { angle, w, h });
    const globes = scene.marks.filter((mark) => mark.name === "globe");
    const names = platesOf(scene, p).filter((plate) => plate.small);
    assert.deepEqual(names.map(({ title }) => title), globes.map(() => "llm.example"), `${angle} at ${w}, ${t}`);
    for (const [n, name] of names.entries()) {
      const [x, y] = p.at(...globes[n].at);
      assert.ok(areasOf(name).some((area) => Math.hypot(Math.max(area.x - x, 0, x - area.x - area.w), Math.max(area.y - y, 0, y - area.y - area.h)) < 36), `${angle} at ${w}: it is far from its globe`);
      assert.ok(Math.abs(name.alpha - globes[n].alpha) < 0.01, "they come and go together");
      named += 1;
    }
  }
  assert.ok(named > 20);
  const chat = ofRun({ ...runAt(tape("question"), 99), source: "slack" });
  assert.deepEqual(platesOf(chat.scene, chat.p).filter((plate) => plate.small).map(({ title }) => title), ["slack", "slack"]);
});

test("the name of a service outside is always under its globe, whole and off its line, and keeps its place while the request goes and comes back", () => {
  let trips = 0;
  for (const [surface, figures] of Object.entries({ WEBSITE, WEB_UI, DOCS })) for (const [key, { world, focus = EVERY, angle, labels = "few", status = true, speed, sizes }] of Object.entries(figures)) for (const [w, h] of Object.values(sizes)) {
    if (speed === 0) continue;
    let [took, last] = [new Map(), new Map()];
    for (let t = 0; t < 62; t += 0.25) {
      const now = world(t);
      const eye = eyeOn(holdsOf(now, focus), angleOf(angle, focus, w, h), w, h, status ? roomOf(focus) : undefined);
      const [scene, p] = [sceneOf(now, focus, nearOf(focus), { ...LOOK, labels, status, brief: w < NARROW, beat: t, zoom: eye.zoom }), projectionOf(eye, w, h)];
      const plates = platesOf(scene, p, took);
      const [[[ax, ay], [bx, by]], here] = [tiltOf(p), new Map()];
      for (const { id, at } of scene.hosts) {
        const [plate, [x, y], what] = [plates.find((one) => one.id === id), p.at(...at), `${surface} ${key} at ${w}, ${id}, ${t}`];
        assert.ok(plate, `${what}: it has no name`);
        const [dx, dy, turned] = [plate.x - x, plate.y - y, ax * by - ay * bx];
        const [left, down] = [(dx * by - dy * bx) / turned, (dy * ax - dx * ay) / turned];
        assert.ok(down > 8 && down < 45 && left <= 1 && left + plate.w >= -1, `${what}: it is not under its globe: ${left.toFixed()}, ${down.toFixed()}`);
        const before = last.get(id);
        // Its lane can move, and take it along; at the picture's edge it stays where it is meanwhile.
        const moved = before && Math.min(Math.hypot(before[0] - left, before[1] - down), Math.hypot(before[2] - plate.x, before[3] - plate.y));
        if (before) assert.ok(moved < 5, `${what}: it jumps by ${moved.toFixed()}`);
        else trips += 1;
        here.set(id, [left, down, plate.x, plate.y]);
      }
      [took, last] = [new Map(plates.map((plate) => [plate.id, plate.took])), here];
    }
  }
  assert.ok(trips > 40, `${trips}`);
});
