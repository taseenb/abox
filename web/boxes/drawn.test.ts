import { glideWorld } from "@brand/atlas/adapt.ts";
import type { World } from "@brand/atlas/data.ts";
import type { Options } from "@brand/atlas/player.ts";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mount = vi.hoisted(() => vi.fn());
vi.mock("@brand/atlas/player.ts", () => ({ mount }));

import { type Drawn, drawn, SETTLES } from "./drawn";
import { type Say, worldOf } from "./says";

const NOW = "2026-12-26T10:10:00Z";
const none = { units: [], runs: [], sessions: [], queue: [] };
const busy = { ...none, units: [{ name: "acme/web", repos: ["acme/web"] }], runs: [{ id: "a", repo: "acme/web", phase: "building", agents: [{ role: "builder", state: "active" as const }] }] };
const world = (...boxes: Say[]): World => worldOf({ now: NOW, boxes });

/** The brand's player in what matters here: `set` draws at once, and a drawing calls `onClock`. */
let [options, clock, draws, shown]: [Options, number, number, World] = [{} as Options, 0, 0, { client: "", boxes: [] }];
const draw = () => {
  if (++draws > 200) throw new Error("it draws for ever");
  shown = options.world(clock);
  options.onClock?.(clock);
};
const pass = async (seconds: number) => {
  for (let n = 0; n < seconds * 10 && options.speed !== 0; n++) {
    clock += 0.1;
    draw();
    await Promise.resolve();
  }
};
beforeEach(() => {
  [clock, draws] = [0, 0];
  mount.mockReset().mockImplementation((_host, first: Options) => {
    options = first;
    draw();
    return { set: (next: Partial<Options>) => { options = { ...options, ...next }; draw(); }, clock: () => clock };
  });
});
const start = (calm = () => false) => {
  drawing = drawn(document.createElement("div"), () => undefined, calm);
  return drawing.show;
};
let drawing: Drawn;

describe("the drawing of all the boxes", () => {
  it("rests where nobody works, and draws no more", async () => {
    const show = start();
    show(world({ name: "a", state: "on", says: none }, { name: "b", state: "unread" }));
    await pass(5);
    expect([options.speed, draws]).toEqual([0, 1]);
    show(world({ name: "a", state: "on", says: none }, { name: "b", state: "away" }));
    expect(options.speed).toBe(1);
    await pass(SETTLES + 2);
    expect(options.speed).toBe(0);
    expect(shown.boxes.map(({ state }) => state)).toEqual(["on", "unreachable"]);
    const settled = draws;
    await pass(5);
    expect(draws).toBe(settled);
  });

  it("goes on while an agent is at work, and rests when it is done", async () => {
    const show = start();
    show(world({ name: "a", state: "on", says: busy }));
    await pass(6);
    expect(options.speed).toBe(1);
    show(world({ name: "a", state: "on", says: { ...busy, runs: [] } }));
    await pass(SETTLES + 2);
    expect([options.speed, shown.boxes[0]?.runs]).toEqual([0, []]);
  });

  it("with less motion asked for, shows what is new at once", () => {
    const show = start(() => true);
    show(world({ name: "a", state: "on", says: none }));
    show(world({ name: "a", state: "on", says: busy }, { name: "b", state: "away" }));
    // the player's clock stands still then
    expect(shown).toEqual(glideWorld(null, world({ name: "a", state: "on", says: busy }, { name: "b", state: "away" }), SETTLES));
  });

  it("is still for an open session: a box does not say what goes on in it", async () => {
    const show = start();
    show(world({ name: "a", state: "on", says: { ...busy, runs: [], sessions: [{ harness: "OpenCode", repo: "acme/web", started_at: NOW }] } }));
    await pass(5);
    expect(options.speed).toBe(0);
  });

  it("stands still, whole, once nobody reads the boxes, and goes on with the next answer", async () => {
    const show = start();
    show(world({ name: "a", state: "on", says: none }));
    show(world({ name: "a", state: "on", says: busy }));
    await pass(1);
    drawing.hold();
    expect(options.speed).toBe(0);
    expect(shown.boxes[0]?.runs[0]?.moves?.lane).toBeUndefined();
    show(world({ name: "a", state: "on", says: busy }));
    expect(options.speed).toBe(1);
  });
});
