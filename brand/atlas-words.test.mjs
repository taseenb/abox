// atlas-words.test.mjs: the words: captions never touch and never leave the picture, the status, the borders and the task's card.
import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  ANGLES, areasOf, boxOf, holdsOf, liveBox, liveRun, partsOf, hitOf, platesOf, recordOf, runAt, STEPS, STORIES,
  svgFile, tape, tapeOf, VIEW_AT, worldAt, pictureOf,
} from "./atlas/index.ts";
import { area } from "./atlas/parts/proxy.ts";
import { LANE } from "./atlas/parts/sizes.ts";
import { LAPTOP, session } from "./atlas/parts/session.ts";
import { isExample, TYPES, unitOf } from "./atlas/data.ts";
import { MOST, panelOf, ROOM, runRows, WIDTH } from "./atlas/status.ts";
import { DOCS, README, WEB_UI, WEBSITE } from "./atlas/figures.ts";
import { signsOf } from "./atlas/captions.ts";
import { barOf, linesOf, marksOf, skewOf, toneOfRow } from "./atlas/plates.ts";
import { BRAND } from "./build.mjs";
import { DETAIL, LIVE, NAMES, NOW, PALETTES, VIEWS, alone, look, ofRun, read, seen, wordsIn } from "./atlas-fixtures.mjs";

test("each view holds what it is of, from every angle", () => {
  for (const angle of Object.keys(ANGLES)) for (const [w, h] of angle === "phone" ? [[360, 640]] : [[1180, 720], [420, 300]]) {
    for (const [focus, near] of [...VIEWS, [{ box: "office-pc", run: worldAt(10).boxes[1].runs[0].id }, 2]]) {
      const world = worldAt(10);
      const { p } = seen(world, focus, near, { angle, w, h });
      for (const point of holdsOf(world, focus)) {
        const [x, y] = p.at(...point);
        assert.ok(x >= -1 && y >= -1 && x <= w + 1 && y <= h + 1, `${angle} ${near} at ${w}: ${x.toFixed(0)}, ${y.toFixed(0)}`);
      }
    }
  }
});

test("captions never touch, never leave the picture, and the status and the word for an example are always there", () => {
  const check = (view, name) => {
    placed({ ...view, scene: Object.assign(Object.create(view.scene), { look: { ...view.scene.look, labels: "all" } }) }, `${name}, all`);
    return placed(view, name);
  };
  const placed = ({ scene, p }, name) => {
    const plates = platesOf(scene, p);
    const all = plates.flatMap((plate) => areasOf(plate).map((area) => ({ ...area, id: plate.id })));
    for (const [n, a] of all.entries()) {
      assert.ok(a.x >= 0 && a.y >= 0 && a.x + a.w <= p.width && a.y + a.h <= p.height, `${name}: ${a.id} leaves the picture`);
      for (const b of all.slice(n + 1)) if (a.id !== b.id) assert.ok(a.x >= b.x + b.w || b.x >= a.x + a.w || a.y >= b.y + b.h || b.y >= a.y + a.h, `${name}: ${a.id} is on ${b.id}`);
    }
    return plates;
  };
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 420, 300], ["above", 900, 560], ["phone", 360, 640]]) {
    for (let clock = 0; clock < 60; clock += 6) for (const [focus, near] of VIEWS) check(seen(worldAt(clock), focus, near, { angle, w, h }), `${angle} ${near} at ${clock}`);
    for (const name of NAMES) for (let t = 0.5; t < tape(name).length; t += 4) {
      const run = runAt(tape(name), t);
      assert.ok(check(ofRun(run, {}, { angle, w, h }), `${name}, ${angle}`).filter((plate) => ["status", "example"].includes(plate.id)).length === 2, `${name}, ${angle}`);
    }
  }
});

test("every figure of every surface, at its sizes: no caption touches another or an icon that stands, and the status and the word for an example are there", () => {
  for (const [surface, figures] of Object.entries({ WEBSITE, DOCS, README, WEB_UI })) for (const { name, world, still, focus = { box: null, run: null }, sizes, angle, labels = "few", speed } of Object.values(figures)) for (const [w, h] of Object.values(sizes)) {
    const near = focus.run ? 2 : focus.box ? 1 : 0;
    for (const clock of speed === 0 ? [still] : [still, 3, 12, 26, 41]) {
      const at = `${surface}, ${name}, ${w} by ${h} at ${clock}`;
      const { scene, p } = seen(world(clock), focus, near, { angle: angle ?? (w < 520 && h > w ? "phone" : "corner"), w, h, labels });
      const plates = platesOf(scene, p);
      const areas = plates.flatMap((plate) => areasOf(plate).map((area) => ({ ...area, id: plate.id })));
      const icons = marksOf(scene, p).filter(({ mark }) => !mark.moves).map(({ mark, middle: [x, y], side }) => ({ id: mark.name, x: x - side / 2, y: y - side / 2, w: side, h: side }));
      for (const [n, a] of areas.entries()) for (const b of [...areas.slice(n + 1), ...icons]) assert.ok(a.id === b.id || a.x >= b.x + b.w || b.x >= a.x + a.w || a.y >= b.y + b.h || b.y >= a.y + a.h, `${at}: ${a.id} is on ${b.id}`);
      assert.ok(["status", "example"].every((id) => plates.some((plate) => plate.id === id)), at);
    }
  }
});

test("few captions are there at all times, and every other thing says its own when the pointer is on it", () => {
  const few = ({ scene, p }) => platesOf(scene, p).map((plate) => plate.id).filter((id) => !["status", "example", "card"].includes(id) && !scene.hosts.some((host) => host.id === id));
  assert.deepEqual(few(seen(worldAt(10), ...VIEWS[0])).sort(), worldAt(10).boxes.map((box) => `box-${box.name}`).sort());
  // In a box, and near by: whose the lanes are, a name on each border.
  assert.deepEqual(few(seen(worldAt(10), ...VIEWS[1])).sort(), ["name-project-shop", "name-repo-acme/app-acme/app", "name-repo-acme/cli-acme/cli", "name-repo-shop-acme/api", "name-repo-shop-acme/web", "name-session-office-pc-0"]);
  for (const name of NAMES) for (let t = 0.5; t < tape(name).length; t += 3) {
    const run = runAt(tape(name), t);
    const { scene, p } = ofRun(run);
    const groups = [...(run.project ? [`project-${run.project}`] : []), `repo-${unitOf(run)}-${run.repo}`];
    assert.deepEqual(few({ scene, p }).sort(), groups.map((id) => `name-${id}`));
    const spots = new Map(scene.spots.map((spot) => [spot.id, spot]));
    for (const note of scene.notes) {
      assert.ok(spots.has(note.id), `${name}: nothing to point at for ${note.id}`);
      const [plate] = platesOf(scene, p, new Map(), spots.get(note.id)).filter((one) => one.id === note.id);
      assert.ok(plate && plate.x >= 0 && plate.x + plate.w <= p.width, `${name}: ${note.id} does not say what it is`);
    }
  }
  const named = ofRun(runAt(tape("feature"), 22), {}, { labels: ["proxy", "bot"] });
  assert.deepEqual(few(named).sort(), ["bot", "name-project-shop", "name-repo-shop-acme/web", "proxy"]);
});

test("the status covers nothing of the drawing, and is never larger than the room it has", () => {
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 900, 560], ["corner", 420, 300], ["above", 1180, 720], ["phone", 360, 640]]) for (let clock = 0; clock < 60; clock += 7) {
    const world = worldAt(clock);
    const mine = world.boxes[1];
    for (const [focus, near] of [...VIEWS, ...(mine.runs[0] ? [[{ box: "office-pc", run: mine.runs[0].id }, 2]] : [])]) {
      const { scene, p } = seen(world, focus, near, { angle, w, h });
      const plate = platesOf(scene, p).find((one) => one.id === "status");
      const room = ROOM[VIEW_AT[near]];
      assert.ok(plate.w === WIDTH && plate.h <= MOST && plate.x + plate.w <= room.w && p.height - plate.y <= room.h, `${VIEW_AT[near]}: ${plate.x + plate.w} by ${p.height - plate.y}, room ${room.w} by ${room.h}`);
      for (const one of scene.solids) {
        const [x, y] = p.at(one.x, one.y + one.sy / 2, one.z);
        assert.ok(x > plate.x + plate.w || y < plate.y, `${angle} ${near} at ${w}: a solid at ${x.toFixed(0)}, ${y.toFixed(0)}`);
      }
    }
  }
});

test("the frame of a lane's caption has the colour of its agent at work, or of its wait or its stop, and is neutral for all else", () => {
  const [met, said] = [new Set(), new Set()];
  const want = ({ state, packed, agents }) => {
    if (state === "waiting") return "warn";
    if (state === "blocked") return "error";
    const first = state === "working" && packed <= 0.5 && agents.filter((one) => one.state === "active").sort((a, b) => STEPS.indexOf(b.role) - STEPS.indexOf(a.role))[0];
    return first && first.role !== "explorer" ? first.role : "ink";
  };
  for (const clock of [0, 6, 10, 17, 24, 31, 45, 60, 80]) {
    const world = worldAt(clock);
    for (const [box, near] of [["office-pc", 1], ["cloud-1", 1], [null, 0]]) {
      const { scene, p } = seen(world, { box, run: null }, near, { states: true });
      for (const spot of scene.spots) {
        const plate = platesOf(scene, p, new Map(), spot).find(({ id }) => id === spot.id);
        if (!plate?.rows.length) continue;
        const { runs } = world.boxes.find(({ name }) => name === box) ?? { runs: [] };
        const run = runs.find(({ id, repo }) => spot.id === `run-${id}` || (spot.id.startsWith("repo-") && spot.id.endsWith(`-${repo}`)));
        assert.notEqual(plate.tone, "ok", spot.id);
        // No line about an agent is green: it has the agent's colour, as the agent has.
        for (const row of plate.rows) if (/^(\d+ )?(triager|lead|builder|reviewer)s? |the reviewer$/.test(row.text)) {
          const role = /triager|lead|builder|reviewer/.exec(row.text)[0].replace("triager", "triage");
          assert.equal(toneOfRow(row, true), role, `${box} at ${clock}: ${row.text}`);
          said.add(role);
        }
        if (run) { met.add(plate.tone); if (run.agents.filter((one) => one.state === "active").length < 2) assert.equal(plate.tone, want(run), `${box} at ${clock}: ${spot.id}`); }
        else if (spot.id.startsWith("project-") || spot.id.startsWith("box-") || spot.id.startsWith("session-")) assert.equal(plate.tone, "ink", spot.id);
      }
    }
  }
  for (const tone of ["builder", "reviewer", "warn", "error"]) assert.ok(met.has(tone), tone);
  for (const role of ["lead", "builder", "reviewer"]) assert.ok(said.has(role), role);
  // A still has the same frames.
  assert.match(svgFile(...Object.values(pictureOf({ world: worldAt, still: 10, focus: { box: "office-pc", run: null }, labels: "all" }, 1120, 530)).slice(0, 2), PALETTES.dark, "abox"), /<rect class="p[bwe]"/);
});

test("the status has the colour of each state, one width and a highest height, and what is more than that scrolls", () => {
  const world = worldAt(10);
  const status = (view) => platesOf(view.scene, view.p).find(({ id }) => id === "status");
  const box = { box: "office-pc", run: null };
  // On by default, for a still as for the player.
  const { scene, projection: p } = pictureOf({ world: () => world, still: 0, focus: box }, 820, 560);
  const plate = status({ scene, p });
  assert.deepEqual(plate.rows.filter(({ mark }) => mark !== "dot" && mark).map((row) => [row.text, toneOfRow(row, scene.look.states)]), [["2 active runs", "ok"], ["1 waiting run", "warn"], ["1 blocked run", "error"]]);
  // Its frame is neutral, whatever its lines say.
  const only = (...states) => ({ ...world, boxes: world.boxes.map((one) => ({ ...one, runs: one.runs.filter((run) => states.includes(run.state)) })) });
  assert.deepEqual([["working", "waiting", "blocked"], ["working", "waiting"], ["working"], []].map((states) => status(seen(only(...states), box, 1, { states: true })).tone), ["ink", "ink", "ink", "ink"]);
  // Hidden, it is not there and the drawing has its room.
  const bare = pictureOf({ world: () => world, still: 0, focus: box, status: false }, 820, 560);
  assert.equal(status({ scene: bare.scene, p: bare.projection }), undefined);
  const zoom = (status) => pictureOf({ world: () => world, still: 0, focus: { box: "vm-1", run: null }, status }, 350, 560).projection.zoom;
  assert.ok(zoom(false) > 1.2 * zoom(true) && bare.projection.zoom >= p.zoom);
  // A long reason is read whole, over more lines in the same colour.
  const why = "no changes in the working tree after two rounds of the builder and one of the reviewer";
  const long = status(seen(alone({ ...runAt(tape("blocked"), 99), why }), { box: "abox-01", run: STORIES.blocked.id }, 2, { states: true }));
  const lines = long.rows.filter(({ mark }) => mark === "cross");
  assert.equal(lines.map(({ text }) => text).join(" "), `Blocked: ${why}`);
  assert.deepEqual(lines.map(({ more }) => Boolean(more)), lines.map((_line, n) => n > 0));
  // More than it has room for: it is as high as it can be, and a still has the bar and no line past its edge.
  const lost = { ...world, boxes: [...world.boxes, { ...world.boxes[0], name: "a", state: "standby" }, { ...world.boxes[0], name: "b", state: "unreachable" }] };
  const view = seen(lost, { box: null, run: null }, 0, { states: true });
  const full = status(view);
  assert.ok(full.h === MOST && full.whole > MOST && full.w === WIDTH);
  const file = svgFile(view.scene, view.p, PALETTES.dark, "abox");
  assert.ok(file.includes(">1 blocked run<") && !file.includes("with no answer<"));
  const [top, end] = [0, full.whole - full.h].map((scrolled) => barOf(full.h, full.whole, scrolled));
  assert.ok(top.at === 4 && Math.abs(end.at + end.long - (full.h - 4)) < 1e-9 && top.long < full.h - 8);
  const css = read(BRAND, "atlas", "atlas.css");
  assert.match(css, /\.atlas-body \{[^}]*scrollbar-width: none/);
  assert.match(css, /\.atlas-body::-webkit-scrollbar \{ display: none/);
});

test("the words of a figure are exact: each state by its name, and what holds a run comes first, with its colour only where asked", () => {
  assert.deepEqual(panelOf(worldAt(10), { box: null, run: null }).rows.map((row) => row.text), ["4 active runs", "1 waiting run", "1 blocked run", "2 direct mode sessions", "2 runs in the queue", "$8.91 spent today"]);
  const [blocked, waiting] = ["blocked", "waiting"].map((name) => runAt(tape(name), 99));
  assert.deepEqual([blocked, waiting].map((run) => runRows(run)[0].mark), ["cross", "wait"]);
  assert.ok(runRows(blocked)[0].text.startsWith("Blocked: ") && runRows(waiting)[0].text.startsWith("Waiting: "));
  for (const states of [false, true]) for (const [run, tone] of [[blocked, "error"], [waiting, "warn"]]) {
    // In a box and among many, on what holds it.
    for (const [focus, near] of [[{ box: "abox-01", run: null }, 1], [{ box: null, run: null }, 0]]) {
      const { scene, p } = seen(alone(run), focus, near, { states });
      const plate = platesOf(scene, p, new Map(), scene.spots.find((spot) => spot.id === `run-${run.id}`)).find((one) => one.id === `run-${run.id}`);
      assert.deepEqual([plate.rows[0].text, plate.tone, plate.leader !== null], [runRows(run)[0].text, states ? tone : "ink", true]);
    }
  }
  const figures = [0, 10, 24, 40].flatMap((clock) => VIEWS.map(([focus, near]) => seen(worldAt(clock), focus, near))).concat(NAMES.flatMap((name) => [0, 12, 22, 99].map((t) => ofRun(runAt(tape(name), t)))));
  for (const text of figures.flatMap(wordsIn)) assert.ok(!/\bat work\b|\byours\b|\bheld\b/i.test(text), text);
});

test("a held run is on its box also when another run is active there", () => {
  const [active, blocked, waiting] = [runAt(tape("feature"), 22), { ...runAt(tape("blocked"), 99), repo: "acme/web" }, { ...runAt(tape("waiting"), 99), repo: "acme/web" }];
  assert.equal(active.repo, "acme/web");
  const world = alone(active, { runs: [active, blocked, waiting] });
  const { scene, p } = seen(world, ...VIEWS[0]);
  assert.deepEqual(scene.signs.map((sign) => sign.name).sort(), ["cross", "wait"]);
  assert.ok(scene.solids.some((one) => one.tone === "builder" || one.tone === "lead" || one.tone === "triage"), "the agent is still there");
  const [a, b] = signsOf(scene, p);
  assert.ok(Math.abs(a.middle[0] - b.middle[0]) >= a.side || Math.abs(a.middle[1] - b.middle[1]) >= a.side, "one sign is on the other");
  for (const run of [blocked, waiting]) assert.equal(scene.spots.find((spot) => spot.id === `run-${run.id}`).opens, `run:${run.id}`);
});

test("invented data says that it is an example, in every view and still, and only a box's own data does not", () => {
  const says = ({ scene, p }) => {
    const plate = platesOf(scene, p).find((one) => one.id === "example");
    const file = svgFile(scene, p, PALETTES.dark, "abox");
    assert.equal(file.includes(">Example data</text>"), Boolean(plate));
    assert.equal(file.includes('aria-label="abox (example data)"'), Boolean(plate));
    if (plate) assert.ok(plate.x + plate.w >= p.width - 12 && plate.x + plate.w <= p.width && (p.width < 345 && scene.panel ? plate.y < 8 : plate.y + plate.h >= p.height - 8 && plate.y + plate.h <= p.height), "it is at the bottom right, or over the drawing where the status has no room beside it");
    return Boolean(plate);
  };
  for (const labels of ["none", "few", "all"]) for (const [w, h, angle] of [[1180, 720, "corner"], [300, 160, "corner"], [360, 640, "phone"]]) {
    for (const [focus, near] of VIEWS) assert.ok(says(seen(worldAt(10), focus, near, { labels, w, h, angle })));
    for (const name of NAMES) assert.ok(says(ofRun(runAt(tape(name), 20), {}, { labels, w, h, angle })), name);
  }
  // What came from a box, live or as a record. One invented run in it, or a page that says so, and it is an example again.
  const box = liveBox({ name: "b", place: "network" }, { records: [], runs: [LIVE] }, NOW);
  const world = { client: "your laptop", host: "GitHub", boxes: [box] };
  const record = tapeOf(recordOf(DETAIL));
  assert.deepEqual([world, alone(runAt(record, 9)), { ...world, example: true }, { ...world, boxes: [{ ...box, runs: [...box.runs, runAt(tape("fix"), 9)] }] }, { ...world, boxes: [box, boxOf(runAt(tape("fix"), 9))] }].map(isExample), [false, false, true, true, true]);
  // A box that nobody placed says nothing of where it is.
  const lost = liveBox({ name: "b", place: null }, { records: [], runs: [] }, NOW);
  assert.deepEqual(panelOf({ ...world, boxes: [lost] }, { box: "b", run: null }).rows.map(({ text }) => text), ["no active run"]);
  assert.ok(!says(seen(world, { box: "b", run: null }, 1)) && !says(ofRun(runAt(record, 9))));
});

test("a project and each of its repositories has a border round its lanes and nothing else's, and says whose it is on its line", () => {
  const [sx, sz] = [(one) => [one.x - one.sx / 2, one.x + one.sx / 2], (one) => [one.z - one.sz / 2, one.z + one.sz / 2]];
  for (const clock of [0, 10, 24, 40]) for (const name of ["vm-1", "office-pc", "cloud-1"]) {
    const world = worldAt(clock);
    const box = world.boxes.find((one) => one.name === name);
    const { scene, p } = seen(world, { box: name, run: null }, 1);
    const groups = scene.spots.filter((spot) => spot.area);
    const inside = (spot, at) => at[0] > spot.area[0][0] && at[0] < spot.area[1][0] && at[2] > spot.area[0][2] && at[2] < spot.area[2][2];
    for (const run of box.runs) {
      const { at } = scene.spots.find((spot) => spot.id === `run-${run.id}`);
      const mine = [...(run.project ? [`project-${run.project}`] : []), `repo-${unitOf(run)}-${run.repo}`];
      assert.deepEqual(groups.filter((spot) => inside(spot, at)).map((spot) => spot.id).sort(), mine, `${name} at ${clock}, ${run.ref}`);
    }
    for (const spot of groups) {
      // The middle of its near edge finds it, and its caption is tied to that place.
      const [a, b] = [p.at(...spot.area[2]), p.at(...spot.area[3])];
      const on = [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2];
      const hit = hitOf(scene, p, on);
      assert.equal(hit?.id, spot.id);
      const tie = p.at(...hit.tie);
      assert.ok(Math.hypot(tie[0] - on[0], tie[1] - on[1]) < 1);
      const plate = platesOf(scene, p, new Map(), hit).find((one) => one.id === spot.id);
      assert.deepEqual([plate.rows.length > 1, plate.bare], [true, undefined], "all of it, beside its name");
    }
    // Under the pointer it is lit, and no other is.
    const one = groups[0];
    const borders = (asked) => seen(world, { box: name, run: null }, 1, { asked }).scene.wires.filter((wire) => wire.sy === 0 && wire.bold && wire.alpha === 1).map((wire) => [sx(wire), sz(wire)].flat());
    assert.equal(borders(null).length, 0);
    assert.deepEqual(borders(one.id).map((wire) => wire.map((v) => +v.toFixed(6))), [[one.area[0][0], one.area[1][0], one.area[0][2], one.area[2][2]].map((v) => +v.toFixed(6))]);
  }
  // What it says: the branches it knows, and no branch where no one says it.
  const { scene } = ofRun(runAt(tape("feature"), 99));
  const says = (from, id) => from.spots.find((spot) => spot.id === id).rows;
  assert.deepEqual(says(scene, "repo-shop-acme/web").slice(0, 2), [{ text: "", branch: "main" }, { text: "PR draft #151", branch: "abox/142-gift-cards" }]);
  // Whose it is, the name on the project's border says already.
  assert.ok(says(scene, "repo-shop-acme/web").every(({ text }) => !/project/.test(text)));
  assert.deepEqual(says(scene, "project-shop").slice(0, 2), [{ text: "acme/web", branch: "main" }, { text: "acme/api", branch: "main" }]);
  assert.ok(!says(ofRun(runAt(tape("feature"), 99), { branches: {} }).scene, "project-shop").some((row) => row.branch));
});

test("the names of projects and repositories: a repository's on the line of its lane and turned as that is, with a segment to its border that crosses no other, and a project's across them, on a bracket behind all of its own", () => {
  const crossing = ([a, b], [c, d]) => {
    const side = (p, q, r) => (q[0] - p[0]) * (r[1] - p[1]) - (q[1] - p[1]) * (r[0] - p[0]);
    return side(a, b, c) * side(a, b, d) < -1e-6 && side(c, d, a) * side(c, d, b) < -1e-6;
  };
  const parts = (line) => line.slice(1).map((at, n) => [line[n], at]);
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 820, 560], ["above", 1180, 720], ["phone", 390, 640]]) for (const name of ["vm-1", "office-pc", "cloud-1"]) {
    for (let clock = 0; clock < 80; clock += 2) for (const asked of [null, "project-shop"]) {
      const world = worldAt(clock);
      // A lane that opens or closes has no room for all the names yet.
      if (world.boxes.some((one) => one.name === name && one.runs.some(({ moves }) => (moves?.lane ?? 1) < 1))) continue;
      const { scene, p } = seen(world, { box: name, run: null }, 1, { angle, w, h, asked });
      const plates = platesOf(scene, p, new Map(), scene.spots.find((spot) => spot.id === asked) ?? null).filter((plate) => plate.of && !plate.card);
      // One name for each border.
      const groups = scene.spots.filter((spot) => spot.area);
      assert.deepEqual(plates.map((plate) => plate.of).sort(), groups.map((spot) => spot.id).sort(), `${angle}, ${name} at ${clock}`);
      const [[ox, oy], [ax, ay]] = [p.at(0, 0, 0), p.at(1, 0, 0)];
      for (const { of, large, leader, tilt: [[rx, ry]] } of plates) {
        assert.equal(Boolean(large), of.startsWith("project-"));
        if (large) {
          // Turned across the lanes, and read up the page or from the left.
          const [[ox, oy], [bx, by]] = [p.at(0, 0, 0), p.at(0, 0, -1)];
          assert.ok(Math.abs(rx * (by - oy) - ry * (bx - ox)) < 1e-6 * p.zoom && rx * (bx - ox) + ry * (by - oy) > 0 && rx > -1e-6, `${angle}, ${name} at ${clock}: ${of} is not across the lanes`);
          // Its bracket is behind the names of its repositories, from the first to the last of them, and behind no other.
          const { by: [{ 2: from }, { 2: to }] } = scene.names.find((one) => one.id === of);
          for (const one of scene.names.filter(({ id }) => id.startsWith("repo-"))) assert.equal(one.by[0][2] > from && one.by[0][2] < to, one.id.startsWith(`repo-${of.slice(8)}-`), `${angle}, ${name} at ${clock}: ${one.id} and the bracket of ${of}`);
          continue;
        }
        assert.ok(Math.abs(rx * (ay - oy) - ry * (ax - ox)) < 1e-6 * p.zoom && rx * (ax - ox) + ry * (ay - oy) > 0, `${angle}, ${name} at ${clock}: ${of} is not turned as the lanes are`);
        const { by: [tip, border] } = scene.names.find((one) => one.id === of);
        assert.equal(tip[2], border[2], `${of}'s segment goes straight on to its border`);
        const [from, to] = [0, 3].map((n) => groups.find((spot) => spot.id === of).area[n][2]);
        if (of.startsWith("repo-")) assert.ok(Math.abs(tip[2] - (from + to) / 2) < LANE / 2, `${of} is on its lane`);
        // It ends on its border's side; a session's ends behind its laptop, on the line of the session.
        const { area } = groups.find((spot) => spot.id === of);
        const [end] = leader;
        const [a, b] = of.startsWith("session-") ? [LAPTOP - 3, LAPTOP].map((x) => { const { at: [mx, , mz] } = scene.spots.find(({ id }) => id === `laptop-${of}`); return p.at(mx + x - LAPTOP, 0, mz); }) : [area[0], area[3]].map((at) => p.at(...at));
        assert.ok(Math.abs(Math.hypot(end[0] - a[0], end[1] - a[1]) + Math.hypot(end[0] - b[0], end[1] - b[1]) - Math.hypot(a[0] - b[0], a[1] - b[1])) < 0.01, `${of} ends off its border`);
        for (const other of plates) if (other.of !== of) {
          for (const one of parts(leader)) for (const two of parts(other.leader)) assert.ok(!crossing(one, two), `${angle}, ${name} at ${clock}: ${of} crosses ${other.of}`);
          for (const [from, to] of parts(leader)) for (let k = 0; k <= 1; k += 0.02) {
            const [px, py] = [from[0] + (to[0] - from[0]) * k, from[1] + (to[1] - from[1]) * k];
            assert.ok(areasOf(other).every((area) => px < area.x || px > area.x + area.w || py < area.y || py > area.y + area.h), `${angle}, ${name} at ${clock}: ${of}'s segment is on ${other.of}`);
          }
        }
      }
      for (const plate of plates) for (const { x, y, w: wide, h: high, of } of areasOf(plate).map((area) => ({ ...area, of: plate.of }))) for (const { middle: [mx, my], side, mark } of marksOf(scene, p)) {
        assert.ok(mx + side / 2 <= x || mx - side / 2 >= x + wide || my + side / 2 <= y || my - side / 2 >= y + high, `${angle}, ${name} at ${clock}: ${of} is on ${mark.name}`);
      }
    }
  }
});

test("what starts a run is a bubble on its road and one card that is tied to it, in its plane and in one place, typed letter by letter together, and that touches nothing", () => {
  const all = [];
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 820, 560], ["above", 1180, 720], ["above", 820, 560], ["phone", 390, 640], ["phone", 360, 640]]) {
    const cards = (moments) => {
      const kept = new Map();
      let [before, typing] = ["", null];
      for (const { scene, p, key } of moments) {
        const own = scene.marks.filter((mark) => mark.name === "message" && !mark.moves);
        assert.equal(own.length, scene.asks ? 1 : 0, "one at the most, and none where nothing is asked");
        const plates = platesOf(scene, p);
        const found = plates.filter((plate) => plate.card);
        assert.equal(found.length, own.length, `${angle} at ${w}: ${key} has no card`);
        if (!found.length) continue;
        const [card] = found;
        if (!kept.has(scene.asks.words)) kept.set(scene.asks.words, new Set());
        kept.get(scene.asks.words).add([card.x, card.y, card.w, card.h].join());
        // It stands as the bubble does, and a short line goes from the one to the other.
        const [[x, y], [[ax, ay], [bx, by]], [from, to]] = [p.at(...own[0].at), card.tilt, card.leader];
        const [[rx, ry]] = skewOf(p, 1);
        assert.ok(Math.abs(ax * ry - ay * rx) < 1e-6 && Math.abs(Math.hypot(ax, ay) - 1) < 1e-6 && Math.abs(Math.hypot(bx, by) - 1) < 1e-6, "its letters are as wide and as high as any");
        assert.ok(Math.hypot(from[0] - x, from[1] - y) < 20 && Math.hypot(to[0] - from[0], to[1] - from[1]) < 64, `${angle} at ${w}: ${key} is far from its bubble`);
        const [u, v] = [((to[0] - card.x) * by - (to[1] - card.y) * bx) / (ax * by - ay * bx), ((to[1] - card.y) * ax - (to[0] - card.x) * ay) / (ax * by - ay * bx)];
        assert.ok(u > -1 && u < card.w + 1 && v > -1 && v < card.h + 1 && Math.min(u, card.w - u, v, card.h - v) < 1, "the line ends on its edge");
        if (angle !== "phone") assert.ok(to[1] < from[1] && Math.abs(v - card.h) < 1, `${angle} at ${w}: ${key} is not over its bubble`);
        const mine = [...areasOf(card), { x: Math.min(from[0], to[0]), y: Math.min(from[1], to[1]), w: Math.abs(to[0] - from[0]), h: Math.abs(to[1] - from[1]) }];
        const apart = (a, b) => a.x + a.w <= b.x || a.x >= b.x + b.w || a.y + a.h <= b.y || a.y >= b.y + b.h;
        for (const { mark, middle: [mx, my], side } of marksOf(scene, p)) if (mark !== own[0] && !mark.moves) for (const area of mine) assert.ok(apart(area, { x: mx - side / 2, y: my - side / 2, w: side, h: side }), `${angle} at ${w}: ${key} is on ${mark.name}`);
        for (const other of plates) if (other !== card) for (const area of areasOf(other)) for (const one of mine) assert.ok(apart(one, area), `${angle} at ${w}: ${key} is on ${other.id}`);
        assert.equal(own[0].typed, scene.asks.written, "the bubble's lines are typed with the words");
        const text = card.rows.map((row) => row.text).join("");
        if (scene.asks.words === typing) assert.ok(text.startsWith(before), "what is typed stays");
        [before, typing] = [text, scene.asks.words];
        assert.equal(card.card.caret === null, scene.asks.written >= 1);
        assert.equal(card.card.type, scene.asks.type);
        all.push(card);
      }
      for (const [words, places] of kept) assert.equal(places.size, 1, `${angle} at ${w}: ${words} has ${places.size} places`);
    };
    for (const name of NAMES) cards(Array.from({ length: 40 }, (_none, n) => ({ ...ofRun(runAt(tape(name), n < 30 ? n / 10 : n - 26), {}, { angle, w, h }), key: name })));
    for (const box of ["vm-1", "office-pc", "cloud-1"]) cards(Array.from({ length: 240 }, (_none, n) => ({ ...seen(worldAt(n / 2), { box, run: null }, 1, { angle, w, h }), key: box })));
  }
  assert.ok(all.some((card) => card.card.caret) && all.some((card) => card.card.type === "bug"));
  // A long task has two lines of 28 letters, and its card is as large from the first letter on.
  const long = (asked) => { const { scene, p } = ofRun({ ...runAt(tape("feature"), 1), asked, title: "Gift cards in the cart, with a balance that is shown before the person pays" }); return platesOf(scene, p).find((plate) => plate.card); };
  assert.deepEqual(long(1).rows.map((row) => row.text), ["Gift cards in the cart, with", "a balance that is shown…"]);
  assert.deepEqual([long(0.1).w, long(0.1).h, long(0.1).x], [long(1).w, long(1).h, long(1).x]);
  // A task is read in lines, and one that is too long is cut in its last.
  assert.deepEqual(linesOf("Move to the new payment API", 16, 2), ["Move to the new", "payment API"]);
  assert.deepEqual([linesOf("Refunds are sent twice", 17, 1), linesOf("x".repeat(40), 16, 2)], [["Refunds are sent…"], [`${"x".repeat(15)}…`]]);
  for (const words of ["a", "Refunds are sent twice", "one two three four five six seven eight nine", "y".repeat(90)]) for (const [wide, most] of [[20, 2], [16, 1]]) assert.ok(linesOf(words, wide, most).every((line) => line.length <= wide) && linesOf(words, wide, most).length <= most);
});

test("a task has the type its person asked for, or the triager's once it has read it, and none that nobody said", () => {
  const typeAt = (name, t) => runAt(tape(name), t).type;
  for (const name of ["plan", "question", "correction"]) assert.equal(typeAt(name, 0), name);
  assert.deepEqual([...TYPES], ["bug", "feature", "refactor", "docs", "chore", "question", "plan", "correction"]);
  for (const [name, type] of [["feature", "feature"], ["fix", "bug"]]) {
    const triaged = partsOf(tape(name)).find((part) => part.who === "lead").from;
    assert.deepEqual([typeAt(name, triaged - 2.5), typeAt(name, triaged)], [null, type]);
  }
  // A box says neither the words nor the type today: the card has the thread and the repository.
  const live = liveRun(LIVE, [], NOW);
  const { scene, p } = ofRun(live);
  const card = platesOf(scene, p).find((plate) => plate.card);
  assert.deepEqual([card.title, card.rows.map((row) => row.text), card.card], ["#12", ["acme/web"], { type: null, caret: null }]);
  assert.ok(!scene.spots.find((spot) => spot.id === "trigger").rows.some((row) => /type/.test(row.text)));
  // The card and the message that leaves it are of one task, also where others are in the queue.
  for (let clock = 0; clock < 130; clock += 0.5) {
    const world = worldAt(clock);
    const box = world.boxes[1];
    const { asks } = seen(world, ...VIEWS[1]).scene;
    const starts = box.runs.filter((run) => run.coming < 1).map((run) => run.ref);
    assert.ok((starts.length ? starts : [box.queue[0].ref]).includes(asks.ref), `at ${clock}: ${asks.ref}`);
  }
  // It answers the pointer with all of it.
  const box = seen(worldAt(10), ...VIEWS[1]);
  assert.deepEqual(box.scene.spots.find((spot) => spot.id === "trigger").rows.map((row) => row.text), ["Refunds are sent twice", "acme/api", "1 of 2 in the queue"]);
  for (const [angle, w, h] of [["corner", 1180, 720], ["corner", 820, 560], ["above", 1180, 720], ["phone", 390, 640]]) {
    const { scene: of, p: on } = seen(worldAt(10), ...VIEWS[1], { angle, w, h });
    assert.equal(platesOf(of, on, new Map(), of.spots.find((spot) => spot.id === "trigger")).find((plate) => plate.id === "trigger").rows.length, 3, `${angle} at ${w}`);
  }
  const file = svgFile(box.scene, box.p, PALETTES.dark, "abox");
  // Small capitals where it is painted, in both painters; the data keeps its word.
  assert.match(file, /class="h z8"[^>]*>BUG<\/text>/);
  assert.ok(file.includes(">Refunds are sent twice</text>"));
  assert.match(read(BRAND, "atlas", "atlas.css"), /\.atlas-card b i \{[^}]*font-size: 8px; text-transform: uppercase/);
});

test("the pointer on what starts a run moves nothing: the rest of it is said in one place, clear of the card and of every name, and says the whole title", () => {
  const LONG = "Refund an order from its page, and send the person who paid a message with the day the money is back and the number of the refund";
  const worlds = [
    ...["feature", "both", "question"].map((name) => ({ at: (t) => alone({ ...runAt(tape(name), t), title: LONG }), focus: { box: "abox-01", run: STORIES[name].id }, near: 2, sizes: [["corner", 1120, 400], ["corner", 720, 420], ["above", 900, 420], ["phone", 350, 580]] })),
    { at: worldAt, focus: VIEWS[1][0], near: 1, sizes: [["corner", 1120, 530], ["corner", 720, 480], ["above", 900, 420], ["phone", 350, 560]] },
  ];
  for (const { at, focus, near, sizes } of worlds) for (const [angle, w, h] of sizes) {
    let where = null;
    for (let t = 6; t < 30; t += 3) {
      const { scene, p } = seen(at(t), focus, near, { angle, w, h });
      const all = platesOf(scene, p, new Map(), scene.spots.find((spot) => spot.id === "trigger"));
      const more = all.find((plate) => plate.id === "trigger");
      const said = `${focus.run ?? focus.box}, ${angle} ${w} at ${t}`;
      const still = (plates) => plates.filter((plate) => plate !== more).map(({ lit, ...plate }) => plate);
      assert.deepEqual(still(all), still(platesOf(scene, p)), `${said}: the rest of the drawing moves`);
      for (const plate of all) if (plate !== more && !scene.hosts.some(({ id }) => id === plate.id)) for (const [a, b] of areasOf(plate).flatMap((one) => areasOf(more).map((other) => [one, other]))) assert.ok(a.x >= b.x + b.w || b.x >= a.x + a.w || a.y >= b.y + b.h || b.y >= a.y + a.h, `${said}: it is on ${plate.id}`);
      assert.ok(more.x >= 0 && more.y >= 0 && more.x + more.w <= w && more.y + more.h <= h, `${said}: it leaves the picture`);
      if (focus.run) assert.ok(more.rows.map((row) => row.text).join(" ").startsWith(LONG), `${said}: the title is cut`);
      // Its place is the same for as long as it and the status are as large.
      const { w: wide, h: high } = all.find((plate) => plate.id === "status");
      const status = `${wide} ${high} ${more.h}`;
      if (where?.status === status) assert.deepEqual([more.x, more.y], where.place, `${said}: it moves`);
      where = { status, place: [more.x, more.y] };
    }
  }
});
