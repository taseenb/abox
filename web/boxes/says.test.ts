import { describe, expect, it } from "vitest";

import { type Answer, boxOf, worldOf } from "./says";

const NOW = "2026-12-26T10:10:00Z";
const says = {
  units: [{ name: "shop", project: true, repos: ["acme/web", "acme/api"] }, { name: "acme/docs", repos: ["acme/docs"] }],
  runs: [
    { id: "a", repo: "acme/web", project: "shop", type: "feature", phase: "building", started_at: "2026-12-26T10:00:00Z", agents: [{ role: "lead", state: "idle" as const }, { role: "builder", state: "active" as const }] },
    { id: "b", repo: "acme/docs", phase: "building", waiting: true, agents: [] },
  ],
  sessions: [{ harness: "OpenCode", project: "shop", started_at: "2026-12-26T10:09:00Z" }],
  queue: [{ repo: "acme/docs" }],
  today_usd: 1.5,
};
const answer = (...boxes: Answer["boxes"]): Answer => ({ now: NOW, boxes });

describe("the page of all the boxes", () => {
  it("draws what each box says, and invents nothing that it does not", () => {
    const [box] = worldOf(answer({ name: "vm", place: "here", state: "on", says })).boxes;
    expect(box).toMatchObject({ name: "vm", place: "here", state: "on", today: 1.5, real: true, memory: false });
    expect(box?.units?.map((unit) => unit.name)).toEqual(["shop", "acme/docs"]);
    expect(box?.runs.map(({ state, why, title, cost, rounds }) => ({ state, why, title, cost, rounds }))).toEqual([
      { state: "working", why: null, title: null, cost: null, rounds: null },
      { state: "waiting", why: null, title: null, cost: null, rounds: null },
    ]);
    expect(box?.runs[0]?.agents.map(({ role, state }) => `${role} ${state}`)).toEqual(["lead idle", "builder active"]);
    expect(box?.sessions).toHaveLength(1);
    expect(box?.queue).toHaveLength(1);
  });

  it("has a run's type where it is one, and no other word in its place", () => {
    const run = { id: "a", repo: "acme/web", phase: "building", agents: [] };
    const types = ["bug", "press here"].map((type) => boxOf({ name: "vm", state: "on", says: { units: [], runs: [{ ...run, type }], sessions: [], queue: [] } }, 0).runs[0]?.type);
    expect(types).toEqual(["bug", null]);
  });

  it("says of a box that is not read what is known of it, and never how it was", () => {
    const states = worldOf(answer(
      { name: "a", state: "away", seen: "2026-12-26T09:00:00Z" }, { name: "b", state: "away" }, { name: "c", state: "unread" }, { name: "d", state: "old" }, { name: "e", state: "asking" },
      { name: "f", state: "on", says: { ...says, standby: true } }, { name: "g", state: "on", says: { ...says, quiet: true, runs: [] } }, { name: "h", place: "the moon", state: "asking" },
    )).boxes;
    expect(states.map(({ state }) => state)).toEqual(["unreachable", "unreachable", "unread", "unread", "unread", "standby", "unread", "unread"]);
    expect(states[0]?.seen).toMatch(/^\d\d:\d\d$/);
    expect(states[1]?.seen).toBeNull();
    expect(states.map(({ why }) => why)).toEqual([undefined, undefined, "press it to log in", "its abox needs an update", undefined, undefined, "its agents say nothing: see abox status", undefined]);
    expect(states[0]?.runs).toEqual([]);
    expect(states[7]?.place).toBeNull();
  });
});
