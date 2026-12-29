import type { Options } from "@brand/atlas/player.ts";
import type { World } from "@brand/atlas/data.ts";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { liveAgent, liveRun, runDetail, trailRecord } from "@/test-data";

const player = { set: vi.fn(), go: vi.fn(), seek: vi.fn(), destroy: vi.fn() };
const mount = vi.hoisted(() => vi.fn());
vi.mock("@brand/atlas/player.ts", () => ({ mount }));

import { type Figure, type LiveShown, play, type Replay } from "./atlas";

const NOW = Date.parse("2026-11-10T10:01:00Z");
const answer = (patch: Parameters<typeof liveRun>[0] = {}, more: Partial<LiveShown> = {}): LiveShown => ({ runs: [liveRun(patch)], calls: [], ...more });
const figure = (shows: Figure["shows"], more: Partial<Figure> = {}): Figure => ({ shows, box: "office-pc", standby: false, memory: false, run: null, motion: true, ...more });
const start = (first: Figure) => play(document.createElement("div"), first, () => NOW);
/** The options the player was last given, over the first ones. */
const now = (): Options => Object.assign({}, mount.mock.lastCall?.[1], ...player.set.mock.calls.map(([next]) => next)) as Options;
/** What is drawn at a moment of the figure's clock. */
const at = (clock: number): World => {
  const world = now().world(clock);
  now().onClock?.(clock);
  return world;
};
const box = (clock: number) => at(clock).boxes[0]!;

beforeEach(() => {
  mount.mockReset().mockReturnValue(player);
  for (const one of Object.values(player)) one.mockReset();
});

describe("the live figure", () => {
  it("draws what the box said, as the box's own and nothing more", () => {
    const [run] = answer().runs;
    start(figure(answer({}, { runs: [{ ...run!, title: "Rate-limit the login", thread_url: "https://github.com/acme/api/issues/7" }] }), { memory: true }));
    const one = box(0);
    expect(one).toMatchObject({ name: "office-pc", place: null, state: "on", memory: true, real: true });
    expect(one.runs[0]).toMatchObject({ ref: "#7", title: "Rate-limit the login", url: "https://github.com/acme/api/issues/7", members: [{ url: "https://github.com/acme/api" }], state: "working", at: 2, cost: 0.2, requests: null, checks: null, real: true });
    expect(at(0).example).toBeUndefined();
    start(figure(answer(), { example: true, standby: true }));
    expect([at(0).example, box(0).state]).toEqual([true, "standby"]);
  });

  it("moves only while an agent or agentd is at work, or an answer brings something new", async () => {
    const speed = (shows: Figure["shows"], more: Partial<Figure> = {}) => {
      start(figure(shows, more));
      return mount.mock.lastCall?.[1].speed;
    };
    expect(speed(answer())).toBe(1);
    expect(speed(answer({ agents: [], phase: "delivering", step: "verifying" }))).toBe(1);
    expect(speed({ runs: [], calls: [] })).toBe(0);
    expect(speed(answer({ phase: "waiting", waiting: "a reason", agents: [] }))).toBe(0);
    expect(speed({ detail: runDetail() })).toBe(0);
    expect(speed({ detail: runDetail({ stages: [] }, { outcome: "running" }) })).toBe(0);
    expect(speed(answer(), { motion: false })).toBe(0);
    const one = start(figure({ runs: [], calls: [] }));
    one.set(figure(answer({ phase: "waiting", waiting: "a reason", agents: [] })));
    expect(now().speed).toBe(1);
    at(4);
    await Promise.resolve();
    expect(now().speed).toBe(0);
  });

  it("goes from one answer to the next: the code slides, an agent goes to its next file, and a run that is over makes room", () => {
    const call = (n: number, path: string) => trailRecord(n, { kind: "tool", session: "ses_b1", agent: "builder", name: "read", member: "acme/api", path });
    const agents = [liveAgent("ses_b1", "builder", null, 9)];
    const session = agents[0]!.session;
    const first = figure(answer({ agents }, { calls: [{ ...call(1, "src/a.ts"), session }] }));
    const one = start(first);
    expect(box(5).runs[0]!.agents[0]!.file?.path).toBe("src/a.ts");
    one.set(figure(answer({ agents }, { calls: [{ ...call(1, "src/a.ts"), session }, { ...call(2, "src/b.ts"), session }] })));
    expect(box(5.2).runs[0]!.agents[0]).toMatchObject({ was: { path: "src/a.ts" }, file: { path: "src/b.ts" } });
    expect(box(5.2).runs[0]!.agents[0]!.since).toBeCloseTo(0.2);
    one.set(figure(answer({ agents: [liveAgent("r", "reviewer", null, 12)] })));
    expect(box(5.5).runs[0]!.at).toBeGreaterThan(2);
    expect(box(5.5).runs[0]!.at).toBeLessThan(3);
    expect(box(9).runs[0]!.at).toBe(3);
    one.set(figure({ runs: [], calls: [] }));
    expect(box(9.5).runs[0]!.moves?.cleared).toBeGreaterThan(0);
    expect(box(12).runs).toEqual([]);
  });

  it("with no movement is at once as the box says", () => {
    const one = start(figure(answer(), { motion: false }));
    one.set(figure(answer({ agents: [liveAgent("r", "reviewer", null, 12)] }), { motion: false }));
    expect(box(0).runs[0]!.at).toBe(3);
  });

  it("with movement turned off on the way, is at once at its end", () => {
    const one = start(figure(answer()));
    const next = answer({ agents: [liveAgent("r", "reviewer", null, 12)] });
    one.set(figure(next));
    expect(box(0.3).runs[0]!.at).toBeLessThan(3);
    one.set(figure(next, { motion: false }));
    expect(box(0.3).runs[0]!.at).toBe(3);
  });

  it("says for how long a session is open, when nothing else is new", () => {
    let time = NOW;
    const shows = (): Figure => figure({ runs: [], calls: [], sessions: [{ harness: "Claude", repo: "acme/api", started_at: new Date(NOW).toISOString() }] });
    const one = play(document.createElement("div"), shows(), () => time);
    time += 180_000;
    one.set(shows());
    expect(box(5).sessions[0]!.seconds).toBe(180);
  });

  it("shows a record as the run ended", () => {
    const detail = runDetail();
    const stages = [...detail.stages.slice(0, 2), { ts: "2026-11-10T10:02:39Z", stage: "delivery", fields: {} }, ...detail.stages.slice(2)];
    start(figure({ detail: { ...detail, stages, run: { ...detail.run, change: "acme/api#12" } } }, { run: "run-1" }));
    expect(box(0).runs[0]).toMatchObject({ state: "done", going: 1, members: [{ change: { ref: "#12", what: "draft" } }], real: true });
    expect(mount.mock.lastCall?.[1].focus).toEqual({ box: "office-pc", run: "run-1" });
  });

  it("plays a record when it is asked to, from its start to its end, and goes to a moment of it", async () => {
    const [onReplay, heard] = [vi.fn(), vi.fn()];
    const detail = runDetail();
    const one = start(figure({ detail }, { run: "run-1", onReplay }));
    one.listen(heard);
    const { length, seconds, parts, events } = onReplay.mock.lastCall?.[0] as Replay;
    expect(seconds).toBe(160);
    expect(parts.map(({ who }) => who)).toEqual(["none", "lead", "builder", "none"]);
    expect(parts.reduce((sum, part) => sum + part.seconds, 0)).toBeCloseTo(seconds);
    expect(events[0]).toMatchObject({ seconds: 0, event: { stage: "triage_started" } });
    // it is a still of its end, and never starts by itself
    expect([now().speed, box(4).runs[0]!.state]).toEqual([0, "done"]);
    expect(heard).not.toHaveBeenCalled();
    one.run(true);
    expect([now().speed, box(4).runs[0]!.state]).toEqual([1, "queued"]);
    expect(heard).toHaveBeenLastCalledWith(0, 0);
    const middle = parts[2]!.from + 1;
    const works = (clock: number) => box(clock).runs[0]!.agents.find((agent) => agent.state === "active")?.role;
    expect(works(4 + middle)).toBe("builder");
    one.run(false);
    expect([now().speed, works(4 + middle)]).toEqual([0, "builder"]);
    // on again from where it was held, and a stop at the end
    one.run(true);
    expect(works(4 + middle)).toBe("builder");
    at(4 + length + 1);
    expect(heard).toHaveBeenLastCalledWith(length, seconds);
    await Promise.resolve();
    expect(now().speed).toBe(0);
    // a moment holds it, and Play at the end starts again
    one.seek(events[1]!.at);
    expect([now().speed, box(4 + length + 1).runs[0]!.state]).toEqual([0, "queued"]);
    expect(heard).toHaveBeenLastCalledWith(events[1]!.at, events[1]!.seconds);
    one.seek(length + 9);
    one.run(true);
    at(4 + length + 1);
    expect(heard).toHaveBeenLastCalledWith(0, 0);
    // another record is a still of its own end
    one.set(figure({ detail: runDetail({}, { outcome: "released" }) }, { run: "run-1", onReplay }));
    expect(onReplay).toHaveBeenCalledTimes(2);
    expect(box(4 + length + 1).runs[0]!.state).toBe("done");
  });

  it("a run in flight has nothing to play", () => {
    const one = start(figure(answer(), { run: "run-1" }));
    one.run(true);
    one.seek(3);
    expect(player.seek).not.toHaveBeenCalled();
  });

  it("goes near a run and back, and opens the run that is pressed", () => {
    const onRun = vi.fn();
    const shows = answer();
    const one = start(figure(shows, { onRun }));
    now().onOpen?.("run:run-1");
    now().onOpen?.("box:office-pc");
    expect(onRun.mock.calls).toEqual([["run-1"]]);
    one.set(figure(shows, { onRun, run: "run-1" }));
    expect(player.go).toHaveBeenLastCalledWith({ box: "office-pc", run: "run-1" });
    // the same answer again is nothing new
    expect(now().speed).toBe(1);
    expect(box(0).runs[0]!.moves?.here).toBeUndefined();
  });
});
