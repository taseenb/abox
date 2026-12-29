// atlas-marks.test.mjs: the marks, the cables and the paint: a solid in front is painted after the one behind it, and a still keeps its budget.
import { strict as assert } from "node:assert";
import { test } from "node:test";
import { gzipSync } from "node:zlib";

import { ordered, inFront } from "./atlas/order.ts";
import { areasOf, liveRun, hitOf, platesOf, recordOf, runAt, svgFile, tape, tapeOf, worldAt } from "./atlas/index.ts";
import { area } from "./atlas/parts/proxy.ts";
import { Drawing } from "./atlas/draw.ts";
import { session } from "./atlas/parts/session.ts";
import { link, roadTo } from "./atlas/parts/link.ts";
import { TILE } from "./atlas/parts/tile.ts";
import { mapOf } from "./atlas/scene.ts";
import { signsOf } from "./atlas/captions.ts";
import { marksOf, signAt, skewOf } from "./atlas/plates.ts";
import { standingAt } from "./atlas/camera.ts";
import { paint } from "./atlas/paint.ts";
import { DETAIL, LIVE, LOOK, NAMES, NOW, PALETTES, VIEWS, alone, ofRun, read, seen, wordsIn } from "./atlas-fixtures.mjs";

test("the mark at each end is its own: GitHub's is only for GitHub, a question is answered where it came from, and a draft goes to the repositories' host", () => {
  const MARKS = ["github", "globe"];
  const ends = (run, focus = run.id) => {
    const { scene, p } = seen(alone(run), { box: "abox-01", run: focus }, focus ? 2 : 1);
    const plates = platesOf(scene, p, new Map(), scene.spots.find((spot) => spot.id === "trigger"));
    const far = scene.marks.filter((mark) => MARKS.includes(mark.name)).sort((a, b) => a.at[0] - b.at[0]).map((mark) => mark.name);
    return { far, says: plates.find((plate) => plate.id === "trigger")?.title, card: plates.find((plate) => plate.card), words: wordsIn({ scene }) };
  };
  const last = (name) => runAt(tape(name), 999);
  const chat = (name) => ({ ...last(name), source: "slack", ref: "C0123ABC/1718.55" });
  for (const focus of [undefined, null]) {
    assert.deepEqual(ends(last("feature"), focus).far, ["github", "github"]);
    assert.deepEqual(ends(chat("feature"), focus).far, ["globe", "github"]);
  }
  assert.equal(ends(last("feature")).says, "issue #142 on GitHub");
  assert.equal(ends(last("correction")).says, "comment on #151 on GitHub");
  const asked = ends(chat("question"));
  assert.deepEqual([asked.far, asked.says], [["globe", "globe"], "C0123ABC/1718.55 on slack"]);
  assert.ok(asked.words.includes("answered on slack") && !asked.words.some((text) => /GitHub/.test(text)), asked.words.join("; "));
  // A thread of any length leaves the type its room.
  assert.ok(asked.card.title.length * 6 + "question".length * 4.8 + 8 < asked.card.w - 16, asked.card.title);
  // A box says it of a live run, and of a finished one.
  assert.equal(liveRun({ ...LIVE, source: "slack" }, [], NOW).source, "slack");
  assert.equal(runAt(tapeOf(recordOf({ ...DETAIL, run: { ...DETAIL.run, source: "slack" } })), 5).source, "slack");
});

test("a branch has its icon and its name in a caption, never the word, and its line has the room for both", () => {
  for (const name of NAMES) for (const t of [2, 20, 99]) for (const near of [1, 2]) {
    const run = runAt(tape(name), t);
    const { scene, p } = seen(alone(run), { box: "abox-01", run: near === 2 ? run.id : null }, near);
    for (const says of [...scene.notes, ...scene.spots, scene.panel]) assert.ok(![says.title, ...says.rows.map((row) => row.text)].some((text) => /branch/i.test(text)), `${name}: ${says.title}`);
    for (const spot of scene.spots.filter((one) => one.rows.some((row) => row.branch))) {
      const { rows, w } = platesOf(scene, p, new Map(), spot).find((plate) => plate.id === spot.id);
      for (const row of rows) if (row.branch) assert.ok(w >= (row.text.length + (row.text ? 1 : 0) + row.branch.length) * 6.6 + 15 + 16);
    }
  }
  // A long one is cut, and never pushes a caption out of a phone's picture.
  const long = runAt(tape("feature"), 99);
  long.members[0].change = { ...long.members[0].change, branch: "abox/142-".padEnd(120, "gift-cards-") };
  const { scene, p } = ofRun(long, {}, { w: 300, h: 600, angle: "phone" });
  const plate = platesOf(scene, p, new Map(), scene.spots.find((spot) => spot.id === "repo-shop-acme/web")).find((one) => one.id === "repo-shop-acme/web");
  assert.ok(plate.x >= 0 && plate.x + plate.w <= 300 && plate.rows.some((row) => row.branch?.endsWith("…")));
});

test("a finger finds a run anywhere in its lane, and the border and the memory beside it are still found", () => {
  for (const [w, h] of [[366, 640], [320, 568]]) {
    const world = worldAt(10);
    const { scene, p } = seen(world, VIEWS[1][0], 1, { w, h, angle: "phone" });
    const found = new Map();
    for (let y = 0; y < h; y += 2) for (let x = 0; x < w; x += 2) { const id = hitOf(scene, p, [x, y], 16)?.id; found.set(id, (found.get(id) ?? 0) + 4); }
    // Of a finger's 44 by 44 px, what opens a run has the area if not the shape: its lane, and the border round it.
    for (const run of world.boxes.find((one) => one.name === VIEWS[1][0].box).runs) {
      const opens = [...found].filter(([id]) => scene.spots.find((spot) => spot.id === id)?.opens === `run:${run.id}`).reduce((sum, [, px]) => sum + px, 0);
      assert.ok(opens > 44 * 44 && found.get(`run-${run.id}`) > 39 * 39, `${run.ref} at ${w}: ${opens} px`);
    }
    for (const spot of scene.spots.filter((one) => one.area || one.id.startsWith("bank-"))) assert.ok(found.get(spot.id) > 0, spot.id);
    // What is asked for says all of it, also where that covers an icon.
    for (const spot of scene.spots.filter((one) => one.area)) assert.equal(platesOf(scene, p, new Map(), { ...spot, tie: spot.at }).find((plate) => plate.id === spot.id)?.rows.length, spot.rows.length, `${spot.id} at ${w}`);
  }
});

/** How far a caption is turned. */
const turnedBy = ({ tilt: [[x, y]] }) => Math.atan2(y, x);

test("the name of a box is along its near side, from the same corner of each, outside every box and clear of the cables", () => {
  const [one] = worldAt(10).boxes;
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 900, 560], ["above", 1180, 720], ["phone", 390, 700]]) for (let count = 1; count <= 8; count++) {
    const boxes = Array.from({ length: count }, (_none, n) => ({ ...one, place: ["here", "network", "cloud"][n % 3], name: `box-${n}` }));
    const world = { client: "your laptop", host: "GitHub", boxes };
    const { scene, p } = seen(world, ...VIEWS[0], { angle, w, h });
    const plates = platesOf(scene, p);
    // Up to six, each has its name.
    if (count <= 6) assert.equal(plates.filter(({ id }) => id.startsWith("box-")).length, count, `${angle}, ${count}`);
    for (const { at, id } of scene.tags) {
      const plate = plates.find((other) => other.id === id);
      if (!plate) continue;
      const b = 6.25;
      const [[x0, y0], [x1, y1]] = [p.at(at[0] - b, 0, at[2] + b), p.at(at[0] + b, 0, at[2] + b)];
      assert.ok(Math.abs(Math.atan2(y1 - y0, x1 - x0) - turnedBy(plate)) < 0.01, `${angle}, ${count}: ${id} is along another side`);
      assert.ok(Math.hypot(plate.x - x0, plate.y - y0) < 6 || plate.x + plate.w === w - 2, `${angle}, ${count}: ${id} is at another corner`);
      assert.ok(Math.abs(turnedBy(plate)) < Math.PI / 3, "it can be read");
      for (const area of areasOf(plate)) {
        const [x, y] = [area.x + area.w / 2, area.y + area.h / 2];
        for (const other of scene.tags) {
          const c = [[-b, -b], [b, -b], [b, b], [-b, b]].map(([dx, dz]) => p.at(other.at[0] + dx, 0, other.at[2] + dz));
          const turns = c.map(([x0, y0], n) => { const [x1, y1] = c[(n + 1) % 4]; return (x1 - x0) * (y - y0) - (y1 - y0) * (x - x0); });
          assert.ok(!(turns.every((v) => v > 0) || turns.every((v) => v < 0)), `${angle}, ${count}: ${id} is on ${other.id}`);
        }
      }
    }
  }
  // And with up to four boxes, each has its place under its name, on a phone too.
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 820, 560], ["phone", 390, 640], ["phone", 320, 568]]) for (const boxes of [worldAt(10).boxes, [one], [one, one], [one, one, one, one]]) {
    const { scene, p } = seen({ client: "your laptop", host: "GitHub", boxes: boxes.map((box, n) => ({ ...box, name: `box-${n}` })) }, ...VIEWS[0], { angle, w, h });
    assert.deepEqual(platesOf(scene, p).filter((plate) => plate.id.startsWith("box-")).map((plate) => plate.rows.length), boxes.map(() => 1), `${angle} at ${w}, ${boxes.length}`);
  }
  // No cable runs through a name.
  for (let count = 1; count <= 8; count++) for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 900, 560], ["above", 1180, 720], ["phone", 390, 700]]) {
    const { scene, p } = seen({ client: "your laptop", host: "GitHub", boxes: Array.from({ length: count }, (_none, n) => ({ ...one, name: `box-${n}` })) }, ...VIEWS[0], { angle, w, h });
    for (const plate of platesOf(scene, p)) if (plate.id.startsWith("box-")) for (const { at } of scene.tags) for (let k = 0; k <= 1; k += 0.01) {
      const [x, y] = p.at(...roadTo(at).road.point(k));
      const turn = turnedBy(plate);
      const [c, s] = [Math.cos(turn), Math.sin(turn)];
      const [u, v] = [(x - plate.x) * c + (y - plate.y) * s, (y - plate.y) * c - (x - plate.x) * s];
      assert.ok(u < 0 || v < 0 || u > plate.w || v > plate.h, `${angle}, ${count} boxes at ${w}: a cable runs through ${plate.id}`);
    }
  }
});

test("a cable goes from the laptop to each box: with the floor's axes, square into a side, and through no box", () => {
  const [one] = worldAt(10).boxes;
  for (let count = 1; count <= 12; count++) {
    const { boxes } = mapOf({ client: "your laptop", host: "GitHub", boxes: Array.from({ length: count }, (_none, n) => ({ ...one, name: `box-${n}` })) });
    for (const { at, box } of boxes) {
      const { road, into } = roadTo(at);
      assert.deepEqual([road.points[0][0], road.points[0][2]], [0, 0]);
      for (const [n, b] of road.points.slice(1).entries()) assert.ok(road.points[n].filter((v, axis) => Math.abs(v - b[axis]) > 1e-9).length <= 1, `${count}: ${box.name} has a slant`);
      const [x, , z] = road.point(1);
      const [dx, dz] = [at[0] - x, at[2] - z];
      // It ends before the middle of a side, never the near one: the name is there.
      assert.ok(Math.abs(dx * into[2] - dz * into[0]) < 1e-9 && dx * into[0] + dz * into[2] > TILE / 2 && into[2] >= 0, `${count}: ${box.name}`);
      for (const other of boxes) for (let k = 0; k <= 1; k += 0.01) {
        const [px, , pz] = road.point(k);
        assert.ok(Math.max(Math.abs(px - other.at[0]), Math.abs(pz - other.at[2])) > TILE / 2, `${count}: the cable to ${box.name} is on ${other.box.name}`);
      }
    }
  }
});

test("only what a person does goes along a cable, and one that does not answer has none and no port", () => {
  const [one] = worldAt(10).boxes;
  const drawn = (more, beat) => { const d = new Drawing({ ...LOOK, detail: "far", beat }); link(d, { ...one, sessions: [], ...more }, [20, 0, -10], 0); return d; };
  const { sessions } = worldAt(10).boxes.find((box) => box.sessions.length);
  assert.deepEqual([drawn({}, 1), drawn({}, 2)].map((d) => [d.solids.length, d.lines.length]), [[1, 1], [1, 1]]);
  assert.ok(drawn({ sessions }, 1).solids.length === 2 && drawn({ sessions }, 1).lines.length > 2);
  const lost = drawn({ sessions, state: "unreachable" }, 1);
  assert.deepEqual([lost.solids.length, lost.lines.map(({ dash }) => dash)], [0, [true]]);
  // It goes there and comes back, and never jumps.
  let last = null;
  for (let beat = 0; beat < 8; beat += 1 / 60) {
    const cube = drawn({ sessions }, beat).solids[1];
    if (cube && last) assert.ok(Math.hypot(cube.x - last.x, cube.z - last.z) < 0.6, `it jumps at ${beat}`);
    last = cube ?? null;
  }
});

test("each icon and sign stands in the scene, on a plate with a border but for the bot, a globe, a bubble that is its own border, and GitHub's mark, which faces the reader", () => {
  for (const [angle, w, h] of [["corner", 1180, 720], ["above", 1180, 720], ["phone", 390, 640]]) {
    const { scene, p } = seen(worldAt(10), ...VIEWS[1], { angle, w, h });
    const shapes = [];
    const pen = { fine: true, ...Object.fromEntries(["glow", "icon", "letters"].map((name) => [name, () => {}])), shape: (points, closed, style) => { if (closed) shapes.push([points, /^[LB]/.test(style)]); } };
    paint(scene, p, pen);
    const of = ([x, y], [[ax, ay], [bx, by]]) => [[-0.5, -0.5], [0.5, -0.5], [0.5, 0.5], [-0.5, 0.5]].map(([a, b]) => [x + a * ax + b * bx, y + a * ay + b * by]);
    const same = (a, b) => a.every(([x, y], n) => Math.hypot(x - b[n][0], y - b[n][1]) < 0.01);
    const all = [...marksOf(scene, p).map(({ mark, ...at }) => ({ ...at, name: mark.name, bare: mark.bare })), ...signsOf(scene, p).map(({ sign, ...at }) => ({ ...at, name: sign.name, bare: false }))];
    assert.ok(all.length > 4);
    for (const { name, middle, side, bare } of all) {
      assert.equal(bare, ["github", "bot", "globe"].includes(name));
      if (name === "globe") continue;
      const sides = skewOf(p, side, name);
      // Its ground, then its border.
      const drawn = shapes.filter(([shape]) => shape.length === 4 && same(shape, of(middle, sides)));
      if (name === "paper" || name === "approval") {
        assert.ok(shapes.some(([shape, border]) => border && shape.length === 5 && shape.every(([x, y]) => Math.hypot(x - middle[0], y - middle[1]) < side)), `${angle}: a sheet has its own border`);
        continue;
      }
      if (name === "message") {
        const [corner] = of(middle, sides.map((side, n) => (n ? side.map((v) => v * 0.9) : side)));
        const bubble = shapes.filter(([shape]) => shape.length === 7 && Math.hypot(shape[0][0] - corner[0], shape[0][1] - corner[1]) < 0.01);
        assert.deepEqual([drawn.length, bubble.map(([, border]) => border)], [0, [false, true]], `${angle}: a bubble has its own border, and no plate`);
        continue;
      }
      // With no border it has no square of its own colour either: a line behind it goes up to it.
      assert.deepEqual([drawn.length > 1, drawn.some(([, border]) => border)], [!bare, !bare], `${angle}: ${name}`);
      const [[ax, ay], [bx, by]] = sides;
      assert.ok(Math.abs(Math.abs(ax * by - ay * bx) - side * side) < 0.01 && ax > 0 && by > 0, `${angle}: ${name} is turned over, or is not as large`);
      if (name === "github") assert.deepEqual([ay, bx], [0, 0]);
      else if (angle === "corner") assert.ok(Math.abs(ay) > 0.1 * side, `${name} is flat`);
    }
  }
});

test("a state's sign is tied to the thing it is about, and its caption to the sign", () => {
  for (const [name, near] of [["waiting", 2], ["blocked", 2], ["waiting", 1], ["blocked", 1], ["waiting", 0], ["blocked", 0]]) {
    const run = runAt(tape(name), 99);
    const { scene, p } = seen(alone(run), near ? { box: "abox-01", run: near === 2 ? run.id : null } : { box: null, run: null }, near);
    const signs = scene.signs.filter((sign) => sign.tied);
    assert.deepEqual(signs.map((sign) => sign.name), [name === "waiting" ? "wait" : "cross"], `${name} ${near}`);
    const [{ at }] = signs;
    const on = [...scene.solids, ...scene.wires.filter((wire) => (wire.sx * wire.sz > 0 && wire.sy < 0.1) || (wire.sx === 0 && wire.fill > 0.3))].some((one) => Math.abs(one.x - at[0]) <= one.sx / 2 + 0.6 && Math.abs(one.z - at[2]) <= one.sz / 2 + 0.6 && Math.abs(one.y - at[1]) <= one.sy / 2 + 0.7);
    assert.ok(on, `${name} ${near}: the sign is tied to nothing`);
    if (near) assert.ok(scene.spots.some((spot) => spot.id === `run-${run.id}` && spot.tie.every((v, n) => Math.abs(v - at[n]) < 1e-6)));
  }
});

test("icons and signs are sized as type is: readable in a small figure, and not huge near by", () => {
  const sizes = new Map();
  const add = (what, side) => sizes.set(what, [...(sizes.get(what) ?? []), side]);
  for (const [w, h, angle] of [[420, 210, "corner"], [360, 640, "phone"], [1180, 720, "corner"], [1900, 1100, "corner"]]) {
    const run = runAt(tape("blocked"), 99);
    for (const { scene, p } of [ofRun(run, {}, { w, h, angle }), seen(worldAt(10), ...VIEWS[1], { w, h, angle })]) {
      for (const { mark, side } of marksOf(scene, p)) add(mark.name, side);
      for (const sign of scene.signs) if (sign.tied) add("sign", signAt(sign, p).side);
    }
  }
  for (const [what, all] of sizes) assert.ok(Math.min(...all) >= 15 && Math.max(...all) <= 34 && Math.max(...all) / Math.min(...all) < 1.45, `${what}: ${Math.min(...all)} to ${Math.max(...all)} px`);
  // With no room for a whole row, what failed is the one that stays.
  const small = ofRun(runAt(tape("blocked"), 99), {}, { w: 300, h: 160 });
  const [all, there] = [small.scene.signs, signsOf(small.scene, small.p).map(({ sign }) => sign)];
  assert.ok(there.length <= all.length && all.filter((sign) => sign.name === "cross" && sign.tied).every((sign) => there.includes(sign)));
  const row = ofRun(runAt(tape("feature"), 99), {}, { w: 420, h: 210 });
  const boxes = signsOf(row.scene, row.p);
  assert.ok(boxes.length > 0 && boxes.length < row.scene.signs.length);
  assert.deepEqual([...sizes.keys()].sort(), ["approval", "bot", "draft", "github", "globe", "message", "paper", "sign"].filter((what) => sizes.has(what)));
});

test("the laptop and a terminal are seen from the corner, from every angle", () => {
  const shape = (angle) => { const { scene, p } = seen(worldAt(10), ...VIEWS[0], { angle }); assert.equal(scene.standing.length, 1); const q = standingAt(scene.standing[0].at, p); const [a, b] = [q.at(0, 0, 0), q.at(0, 3, 0)]; return [q.sees.x, q.sees.z, (a[1] - b[1]) / q.zoom > 2]; };
  for (const angle of ["corner", "above", "phone"]) assert.deepEqual(shape(angle), [true, true, true], angle);
  // A session has two: its terminal and the laptop.
  assert.equal(seen(worldAt(10), ...VIEWS[1], { angle: "above" }).scene.standing.length, 2 * worldAt(10).boxes.find((box) => box.name === "office-pc").sessions.length);
});

test("a solid in front is painted after the one behind it", () => {
  for (const { scene, p } of [seen(worldAt(10), ...VIEWS[0]), ofRun(runAt(tape("feature"), 30)), ofRun(runAt(tape("blocked"), 99))]) {
    const list = ordered(scene.solids, p);
    assert.equal(list.length, scene.solids.length);
    const flat = list.map((s) => {
      const at = [-0.5, 0.5].flatMap((i) => [-0.5, 0.5].flatMap((j) => [-0.5, 0.5].map((k) => p.at(s.x + i * s.sx, s.y + j * s.sy, s.z + k * s.sz))));
      const [xs, ys] = [at.map(([x]) => x), at.map(([, y]) => y)];
      return [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
    });
    let wrong = 0;
    for (let i = 0; i < list.length; i++) for (let j = i + 1; j < list.length; j++) {
      const [a, b] = [flat[i], flat[j]];
      if (a[0] < b[1] && b[0] < a[1] && a[2] < b[3] && b[2] < a[3] && inFront(list[i], list[j]) > 0) wrong++;
    }
    assert.equal(wrong, 0, `${wrong} pairs of ${list.length} solids`);
  }
});

test("a still is 60 kB at most, 12 kB gzipped, in one theme's colours, and loads nothing", () => {
  const all = [...[0, 10, 24, 40].flatMap((clock) => VIEWS.map(([focus, near]) => seen(worldAt(clock), focus, near, { w: 1180, h: 720 }))), ...NAMES.map((name) => ofRun(runAt(tape(name), tape(name).length * 0.7)))];
  for (const theme of ["dark", "light"]) for (const { scene, p } of all) {
    const file = svgFile(scene, p, PALETTES[theme], "abox");
    assert.ok(file.length <= 60_000 && gzipSync(file).length <= 12_000, `${file.length} bytes, ${gzipSync(file).length} gzipped`);
    assert.ok(!/href|data:|url\((?!#)|<script/.test(file));
  }
});

// --- what a box publishes
