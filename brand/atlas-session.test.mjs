// atlas-session.test.mjs: a person's session, and a view of many boxes.
import { strict as assert } from "node:assert";
import { test } from "node:test";

import {
  ANGLES, boxOf, eyeOn, glideWorld, holdsOf, liveRun, platesOf, projectionOf, recordOf, runAt, sceneOf, STORIES, tape,
  tapeOf, worldAt,
} from "./atlas/index.ts";
import { area, legOf } from "./atlas/parts/proxy.ts";
import { Drawing } from "./atlas/draw.ts";
import { AREA, HULL, PAD, PORT, PROXY, SERVICE, stationX } from "./atlas/parts/sizes.ts";
import { session } from "./atlas/parts/session.ts";
import { turnOf } from "./atlas/motion.ts";
import { link } from "./atlas/parts/link.ts";
import { begins } from "./atlas/parts/host.ts";
import { angleOf, NARROW, nearOf } from "./atlas/figure.ts";
import { tile } from "./atlas/parts/tile.ts";
import { ROOM } from "./atlas/status.ts";
import { WEBSITE } from "./atlas/figures.ts";
import { DETAIL, LOOK, NAMES, alone, read, seen } from "./atlas-fixtures.mjs";

test("the figure of a session has that session alone, on its own piece of the box: no lane, no GitHub and no status, with the proxy always there, and nothing over the string in its slot", () => {
  const { world, focus, labels, status, beat, sizes } = WEBSITE.session;
  assert.equal(status, false);
  for (const [w, h] of Object.values(sizes)) {
    let swaps = 0;
    const eye = eyeOn(holdsOf(world(0), focus), angleOf(undefined, focus, w, h), w, h);
    for (let t = 0; t < 32; t += 0.25) {
      const [scene, p] = [sceneOf(world(t), focus, nearOf(focus), { ...LOOK, labels, status, brief: w < NARROW, beat: t, zoom: eye.zoom }), projectionOf(eye, w, h)];
      assert.equal(scene.panel, null);
      assert.ok(!scene.marks.some(({ name }) => name === "github" || name === "bot"), "no way in or out");
      assert.equal(scene.spots.filter(({ id }) => id.startsWith("run-") || id.startsWith("repo-") || id.startsWith("lane-")).length, 0);
      const plates = platesOf(scene, p);
      const proxy = plates.find(({ id }) => id === "proxy");
      assert.equal(proxy?.title, "Secrets proxy", `${t}, ${w}`);
      if (!scene.slots.length) continue;
      swaps += 1;
      const [x, y] = p.at(...scene.slots[0].at);
      assert.ok(plates.every((one) => x < one.x - 20 || x > one.x + one.w + 20 || y < one.y - 5 || y > one.y + one.h + 5), `a name is over the string at ${t}, ${w}`);
    }
    assert.ok(swaps > 10, `${swaps} at ${w}`);
  }
  // The still has the moment in which the secret joins the request.
  const [w, h] = sizes.wide;
  const eye = eyeOn(holdsOf(world(0), focus), angleOf(undefined, focus, w, h), w, h);
  assert.equal(sceneOf(world(0), focus, 2, { ...LOOK, labels, status, brief: false, beat, zoom: eye.zoom }).slots.length, 1);
});

const blocksOn = (d) => d.solids.filter((one) => one.sx < 0.25 && one.sx === one.sy && one.z === 0);

test("a session is a conversation: a prompt goes to the harness, the harness to the code and back, and the reply streams to both screens; it says nothing of a file, and never jumps", () => {
  const box = worldAt(24).boxes.find((one) => one.sessions.length);
  const drawn = (beat, id = "session-x-0") => { const d = new Drawing({ ...LOOK, detail: "middle", beat }); session(d, { ...box.sessions[0], calls: undefined }, box, id); return d; };
  const LOOP = 10.75;
  // What goes along the line is on it; the code's cells are not.
  const cellsOf = (d) => new Map(d.solids.filter((one) => one.sx === one.sy && one.z !== 0).map((one) => [`${one.x.toFixed(2)} ${one.y.toFixed(2)} ${one.z.toFixed(2)}`, one]));
  const all = cellsOf(drawn(0)).size;
  assert.ok(all > 10);
  let [last, rests, streams, fewest, waved, hues, order] = [drawn(0), 0, 0, all, 0, new Set(), []];
  for (let beat = 1 / 30; beat < LOOP; beat += 1 / 30) {
    const d = drawn(beat);
    const turn = turnOf(beat);
    const [now, was] = [d, last].map(blocksOn);
    // Each block was there a moment before, near by, or it is small: it comes and goes little by little.
    for (const [some, others] of [[now, was], [was, now]]) for (const one of some) assert.ok(one.sx < 0.09 || others.some((other) => Math.abs(other.x - one.x) < 0.75 && Math.abs(other.sx - one.sx) < 0.09), `a block jumps at ${beat.toFixed(2)}`);
    if (!now.length) rests += 1;
    streams = Math.max(streams, turn.stream.length);
    // One after the other: typed, sent, asked, told, and then the reply.
    const step = [turn.typed > 0 && turn.typed < 1, turn.sent > 0 && turn.sent < 1, turn.asks > 0 && turn.asks < 1, turn.made > 0 && turn.made < 1, turn.tells > 0 && turn.tells < 1, turn.stream.length > 0].flatMap((on, n) => (on ? [n] : []));
    assert.ok(step.length <= 1, `two steps at ${beat.toFixed(2)}`);
    if (step.length && order.at(-1) !== step[0]) order.push(step[0]);
    const [cells, before] = [cellsOf(d), cellsOf(last)];
    let changing = 0;
    for (const [at, one] of new Map([...before, ...cells])) {
      const [a, b] = [cells.get(at), before.get(at)];
      assert.ok(Math.abs((a?.sx ?? 0) - (b?.sx ?? 0)) < 0.13, `a cell comes or goes at once at ${beat.toFixed(2)}`);
      if (a && b) assert.ok(Math.abs(a.lit - b.lit) < 0.16, `a light jumps at ${beat.toFixed(2)}`);
      if (Math.abs((a?.sx ?? 0) - (b?.sx ?? 0)) > 0.01) changing += 1;
      if (one.tone !== "ink" && one.mix > 0.5) hues.add(one.tone);
    }
    assert.ok(changing <= all / 2, "one by one, not all at once");
    fewest = Math.min(fewest, cells.size);
    if (turn.made === 0 || turn.made === 1) {
      assert.equal(cells.size, all, "all of the code stands but while it is made");
      const lit = [...cells.values()].map((cell) => cell.lit);
      assert.ok(Math.max(...lit) < 0.5 && [...cells.values()].every((cell) => cell.tone === "ink"), "and its wave is faint, with no colour");
      waved = Math.max(waved, Math.max(...lit));
    }
    last = d;
  }
  assert.deepEqual(order, [0, 1, 2, 3, 4, 5]);
  assert.ok(streams > 5, "a reply is a stream, and a prompt is one block");
  assert.ok(rests > LOOP * 30 * 0.25, "it rests between");
  assert.ok(waved > 0.35, "there is a wave");
  assert.equal(fewest, 0, "the code is taken down, whole, and built again");
  assert.equal(hues.size, 4, "in colour");
  // It ends as it begins, and two do not go together.
  const picture = (d) => d.solids.map((one) => [one.sx, one.lit].map((v) => +v.toFixed(5)));
  assert.deepEqual(picture(drawn(LOOP)), picture(drawn(0)));
  assert.notDeepEqual(picture(drawn(2.6)), picture(drawn(2.6, "session-x-1")));
});

test("the laptop of a session and its terminal show the same at every moment, and a connector lights up as something goes through it", () => {
  const box = worldAt(24).boxes.find((one) => one.sessions.length);
  let [most, least] = [0, 1];
  for (let beat = 0; beat < 10.75; beat += 0.1) {
    const d = new Drawing({ ...LOOK, detail: "middle", beat });
    session(d, box.sessions[0], box, "session-x-0");
    assert.equal(d.standing.length, 2);
    // The lines on each screen, in shares of its width, and how lit they are.
    const [terminal, laptop] = d.standing.map(({ thing: { solids, wires, lines } }) => {
      const { y, sy, sz } = wires.at(-1);
      return { lines: lines.map(({ at, alpha }) => [(at[1] - y) / sy, at[2] / sz, at[5] / sz, alpha].map((v) => +v.toFixed(4))), caret: solids.some((one) => one.sx === 0.04) };
    });
    assert.deepEqual(laptop, terminal, `at ${beat.toFixed(1)}`);
    const ports = d.solids.filter((one) => one.sx === 0.32);
    assert.equal(ports.length, 3);
    const busy = blocksOn(d);
    for (const port of ports) {
      [most, least] = [Math.max(most, port.lit), Math.min(least, port.lit)];
      if (!busy.some(({ x }) => Math.abs(x - port.x) < 2)) assert.ok(port.lit < 0.31, "lit with nothing there");
    }
  }
  assert.ok(most > 0.9 && least < 0.31);
});

test("among many boxes nothing comes, goes or lights in one frame, and over a repository there is one agent at a time", () => {
  const STEP = 1 / 30;
  const drawn = (box, beat) => { const d = new Drawing({ ...LOOK, detail: "far", beat, states: true }); tile(d, box); return d; };
  const things = (d) => [
    ...d.solids.map((one) => [one.tone, one.x, one.y, one.z, one.sx, one.sy, one.lit]), ...d.wires.map((one) => [`wire ${one.tone}`, one.x, one.y, one.z, one.sx, one.sy, one.alpha]),
    ...d.glows.map((one) => ["glow", ...one.at, 0, 0, one.alpha]), ...d.signs.map((one) => [one.name, ...one.at, 0, 0, one.alpha]),
  ];
  const near = (a, b) => a[0] === b[0] && Math.hypot(a[1] - b[1], a[2] - b[2], a[3] - b[3]) < 0.3 && Math.max(Math.abs(a[4] - b[4]), Math.abs(a[5] - b[5])) < 0.35 && Math.abs(a[6] - b[6]) < 0.2;
  // What is as good as not there may come and go: a thing as small, or as faint.
  const slight = ([, , , , wide, high, much]) => much < 0.2 || Math.max(wide, high) < 0.3 && wide > 0;
  const steady = (now, was, at) => {
    for (const [a, b, how] of [[now, was, "comes"], [was, now, "goes"]]) for (const one of a) assert.ok(slight(one) || b.some((other) => near(one, other)), `${at}: ${one[0]} ${how} at once, ${one.slice(1).map((v) => v.toFixed(2))}`);
  };
  const worlds = Array.from({ length: Math.round(130 / STEP) }, (_none, n) => worldAt(n * STEP));
  for (const name of ["vm-1", "office-pc", "cloud-1"]) {
    let was = null;
    for (const [n, world] of worlds.entries()) {
      const d = drawn(world.boxes.find((box) => box.name === name), n * STEP);
      const now = things(d);
      if (was) steady(now, was, `${name} at ${(n * STEP).toFixed(2)}`);
      was = now;
      const places = d.glows.map(({ at }) => `${at[0]} ${at[2]}`);
      assert.equal(new Set(places).size, places.length, `${name} at ${(n * STEP).toFixed(2)}: two agents over one repository`);
    }
  }
  // Between two answers of a live box too: a run comes, its agent hands it on, it is blocked, and it is gone.
  const box = worldAt(24).boxes[2];
  const run = { ...runAt(tape("fix"), 20), moves: {}, agents: [] };
  const agent = (role) => ({ role, state: "active", file: null, was: null, since: 9 });
  const answers = [[], [{ ...run, agents: [agent("lead")] }], [{ ...run, agents: [agent("builder")] }], [{ ...run, state: "blocked", why: "x" }], []].map((runs) => ({ client: "l", host: "GitHub", boxes: [{ ...box, runs }] }));
  let was = null;
  for (const [n, world] of answers.entries()) for (let ago = 0; ago < 3; ago += STEP) {
    const now = things(drawn(glideWorld(answers[n - 1] ?? world, world, ago).boxes[0], 0));
    if (was) steady(now, was, `answer ${n}, ${ago.toFixed(2)} s`);
    was = now;
  }
});

test("the head on the way in is the event listener, near by and from far, and no word says how abox signs in to GitHub", () => {
  for (const detail of ["middle", "near"]) {
    const d = new Drawing({ ...LOOK, detail });
    begins(d, { host: "GitHub", run: null, lands: 1, apart: 0, busy: true }, null);
    const [bot] = d.notes.filter(({ id }) => id === "bot");
    assert.equal(bot.title, "event listener");
    assert.deepEqual(bot.rows, [], "one name, with no more under it");
    assert.ok(!/GitHub App|your account|token|"abox"/.test(JSON.stringify(d.notes)));
  }
});

test("a session is low and straight: the laptop, the terminal, the harness on the floor and the code are in one line, which ends at the border of the code", () => {
  const box = worldAt(24).boxes.find((one) => one.sessions.length);
  for (let beat = 0; beat < 10.75; beat += 0.25) {
    const d = new Drawing({ ...LOOK, detail: "middle", beat });
    session(d, box.sessions[0], box, "session-x-0");
    const frame = d.wires.find((one) => one.sx === one.sy && one.sy === one.sz && one.sx > 0.9);
    assert.ok(frame.y - frame.sy / 2 >= 0 && frame.y - frame.sy / 2 < 0.05, "the harness stands on the floor");
    // Its lines, and what goes along them.
    const way = d.lines.filter(({ at }) => at[2] === frame.z && at[5] === frame.z && at[0] !== at[3]);
    assert.ok(way.length >= 2 && way.every(({ at }) => at[1] === way[0].at[1] && at[4] === at[1] && at[1] < 0.05), "one straight line, on the floor");
    assert.ok(way.some(({ at }) => at[3] < frame.x) && way.some(({ at }) => at[0] > frame.x), "from the laptop, and to the code");
    for (const one of d.solids.filter((solid) => solid.sx === solid.sy && solid.z === 0 && solid.x !== frame.x)) assert.ok(Math.abs(one.y - one.sy / 2 - way[0].at[1]) < 1e-9, "a block slides on the line");
    // It ends at the border of the code's area, and nothing of it is inside.
    const area = d.wires.find((one) => one.sy === 0 && one.sx === one.sz && one.sx > 3);
    const border = area.x - area.sx / 2;
    assert.ok(Math.abs(Math.max(...way.map(({ at }) => Math.max(at[0], at[3]))) - border) < 1e-9, "the line ends at the border");
    for (const { x, sx } of d.solids.filter((one) => one.sx === one.sy && one.z !== 0)) assert.ok(x - sx / 2 >= border, "the code is inside it");
    // As far from the terminal as from the code's area.
    if (beat === 0) {
      const seat = Math.max(...d.solids.filter((one) => one.sx === 0.32).map((one) => one.x));
      const [left, right] = [seat, border];
      assert.ok(Math.min(...way.map(({ at }) => at[0])) < HULL.x0 - 1, "the laptop is outside the box");
      assert.ok(Math.abs((frame.x - left) - (right - frame.x)) < 0.02, `${left} ${frame.x} ${right}`);
    }
    assert.ok(!d.lines.some(({ at }) => at[0] === at[3] && at[2] === at[5] && at[1] !== at[4]), "no line goes up to it");
  }
  // Among many boxes it is on the floor before its block, whoever has the code.
  for (const at of [24, 45]) for (const one of worldAt(at).boxes.filter(({ sessions }) => sessions.length)) {
    const d = new Drawing({ ...LOOK, detail: "far", beat: 1 });
    tile(d, one);
    const frames = d.wires.filter((wire) => wire.tone === "ink" && wire.sx === 0.95 && wire.sy === 0.95);
    assert.equal(frames.length, one.sessions.length);
    for (const frame of frames) assert.ok(frame.y + frame.sy / 2 < 1.4, "low");
  }
});

test("a request of a session goes on in its line: through the secrets proxy, which is there for it alone, to a service, and back; then the reply comes", () => {
  const box = worldAt(24).boxes.find((one) => one.sessions.some(({ calls }) => calls));
  const drawn = (beat) => { const d = new Drawing({ ...LOOK, detail: "middle", beat }); session(d, box.sessions[0], box, "session-x-0"); return d; };
  const LOOP = 15.75;
  assert.ok(Math.abs(turnOf(LOOP, 0, true).typed - turnOf(0, 0, true).typed) < 1e-6 && turnOf(LOOP + 1, 0, true).typed === turnOf(1, 0, true).typed, "the length of a turn");
  let [last, there, sealed] = [drawn(0), 0, 0];
  const seen = [];
  for (let beat = 0; beat < LOOP; beat += 1 / 30) {
    const [d, turn] = [drawn(beat), turnOf(beat, 0, true)];
    const on = turn.calls > 0 && turn.calls < 1;
    const [areas, before] = [d, last].map((one) => one.wires.filter((wire) => wire.sx === AREA && wire.sz > 3));
    assert.ok(areas.length <= (on ? 1 : 0) && (areas.length === 1 || turn.calls < 0.02 || turn.calls > 0.98), "the area is there while a request is");
    assert.ok(Math.abs((areas[0]?.alpha ?? 0) - (before[0]?.alpha ?? 0)) < 0.06, `it comes and goes little by little: ${beat.toFixed(2)}`);
    const globes = d.marks.filter(({ name }) => name === "globe");
    assert.deepEqual(globes.map(({ at }) => at), areas.length ? [[...SERVICE]] : []);
    if (on) {
      there += 1;
      assert.ok(turn.made === 1 && turn.tells === 0 && !turn.stream.length, "nothing else goes on");
      const leg = legOf(turn.calls, [stationX(2) + PAD / 2, PORT, 0]);
      assert.deepEqual(leg.at.slice(1), [PORT, 0], "in the middle");
      // The secret is on it past the area, and never on the box's side.
      if (leg.inside) assert.equal(leg.sealed, 0);
      sealed = Math.max(sealed, leg.sealed);
      seen.push(leg.at[0]);
    }
    last = d;
  }
  assert.ok(there > 100 && sealed === 1);
  assert.ok(Math.max(...seen) > PROXY + AREA + 3 && Math.abs(seen.at(-1) - seen[0]) < 0.5, "it goes there and comes back");
  // Whoever says nothing of a request has none.
  assert.ok(!worldAt(24).boxes.flatMap(({ sessions }) => sessions).every(({ calls }) => calls));
  assert.equal(turnOf(8).calls, 0);
});

test("a service outside in an example has an invented name, never a real company's", () => {
  const hosts = new Set(NAMES.flatMap((name) => { const its = tape(name); return Array.from({ length: Math.ceil(its.length) }, (_none, t) => runAt(its, t)).flatMap((run) => (run.requests ?? []).map(({ host }) => host)); }));
  for (const { calls } of worldAt(24).boxes.flatMap(({ sessions }) => sessions)) if (calls) hosts.add(calls.host);
  assert.deepEqual([...hosts].sort(), ["llm.example", "service.example"]);
});

test("a run's issue, its drafts and its repositories link to their pages: only where a box said them, near by, and whatever the host is", () => {
  const near = (run) => { const world = { client: "", boxes: [boxOf(run)] }; return sceneOf(world, { box: "abox-01", run: run.id }, 2, { states: true, labels: "few", brief: false, beat: 0 }); };
  const pages = { ...DETAIL, change_url: "https://git.example.com/team/acme/web/-/merge_requests/231", run: { ...DETAIL.run, repo: "acme/web", thread: "acme/web#142", change: "acme/web#231", thread_url: "https://git.example.com/team/acme/web/-/issues/142" } };
  const end = (detail) => { const record = tapeOf(recordOf(detail)); return near(runAt(record, record.length)); };
  const scene = end(pages);
  assert.deepEqual(scene.links.map(({ id, to }) => [id, to]), [["trigger", pages.run.thread_url], ["change", pages.change_url]]);
  for (const { at } of scene.links) assert.ok(scene.marks.some((mark) => String(mark.at) === String(at)), "a link is on an icon");
  assert.equal(scene.asks.link, pages.run.thread_url);
  assert.deepEqual(scene.names.at(-1).links, { "acme/web": "https://git.example.com/team/acme/web", web: "https://git.example.com/team/acme/web" });
  // Its caption says where a link goes.
  const eye = eyeOn(holdsOf({ client: "", boxes: [boxOf(runAt(tapeOf(recordOf(pages)), 99))] }, { box: "abox-01", run: DETAIL.run.run_id }), ANGLES.corner.run, 1100, 360, ROOM);
  const plates = platesOf(scene, projectionOf(eye, 1100, 360), new Map(), scene.spots.find(({ id }) => id === "change"));
  assert.deepEqual(plates.find(({ id }) => id === "change").rows.at(-1), { text: "opens git.example.com" });
  // Before there is a draft, there is no link to it.
  assert.deepEqual(near(runAt(tapeOf(recordOf(pages)), 5)).links.map(({ id }) => id), ["trigger"]);
  // An address that is no page of the web, one that nobody said, and one that does not name the repository.
  for (const thread_url of ["javascript:alert(1)", "http://example.com/acme/web/issues/1", null, undefined]) assert.deepEqual(end({ ...pages, change_url: thread_url, run: { ...pages.run, thread_url } }).links, []);
  const other = end({ ...pages, change_url: null, run: { ...pages.run, thread_url: "https://chat.example.com/t/9" } });
  assert.deepEqual([other.links.length, other.names.at(-1).links], [1, {}]);
  for (const story of Object.values(STORIES)) { const record = tapeOf(story); assert.deepEqual(near(runAt(record, record.length)).links, [], "an example has no page"); }

  // A project's run: a page for each change that its ledger has one of, and for each repository.
  const changes = [{ repo: "acme/web", change: "acme/web#231" }, { repo: "acme/api", change: "acme/api#88", url: "https://git.example.com/team/acme/api/-/merge_requests/88" }];
  const both = end({ ...pages, run: { ...pages.run, project: "shop" }, stages: pages.stages.map((one) => (one.stage === "delivery" ? { ...one, fields: { ...one.fields, changes } } : one)) });
  assert.deepEqual(both.links.slice(1).map(({ id, to }) => [id, to]), [["change-acme/web", pages.change_url], ["change-acme/api", changes[1].url]]);
  assert.equal(both.names.find(({ title }) => title.includes(" + ")).links["acme/api"], "https://git.example.com/team/acme/api");

  // A run in flight, once its record was read; and none where the whole box is seen, where a press goes to the run.
  const facts = { run_id: "x", thread: "acme/web#142", thread_url: pages.run.thread_url, title: "Tax", repo: "acme/web", phase: "building", change: null, started_at: null, cost_usd: 0, step: null, review_rounds: 0, waiting: null, agents: [] };
  const live = liveRun(facts, [], 0);
  assert.deepEqual([live.title, live.url, live.members[0].url], ["Tax", pages.run.thread_url, "https://git.example.com/team/acme/web"]);
  const whole = sceneOf({ client: "", boxes: [boxOf(live)] }, { box: "abox-01", run: null }, 1, { states: true, labels: "few", brief: false, beat: 0 });
  assert.deepEqual([whole.links, whole.names.map(({ links }) => links)], [[], whole.names.map(() => ({}))]);
});
